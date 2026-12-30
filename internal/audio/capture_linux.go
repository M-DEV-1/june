//go:build linux

package audio

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"os"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jfreymuth/pulse"
	"github.com/jfreymuth/pulse/proto"
)

type pulseMic struct {
	mu          sync.Mutex
	isCapturing bool
	client      *pulse.Client
	stream      *pulse.RecordStream
	micChan     chan []byte
	cancel      context.CancelFunc
	currentAmp  atomic.Uint64
	// voice marks the voice session's mic, which gets a fresh echoGuard on every StartCapture. Dictation and the mic test leave guard nil: the user starts speaking right after the key press, which the open-time mute would cut.
	voice bool
	guard *echoGuard
	// echoCancelled is whether the sound comes from EchoCancelSource, where what is left of June's own voice is far fainter than the user's.
	echoCancelled atomic.Bool
	// gain raises a quiet microphone. nil wherever guard is.
	gain *micGain
	// lastSound is when a chunk last held any sound, in Unix nanoseconds, and quiet whether the voice is being raised a lot.
	lastSound atomic.Int64
	quiet     atomic.Bool
	// micMuted and speakerMuted are the switches in the computer's sound settings, read by watchMutes.
	micMuted, speakerMuted atomic.Bool
	// done is closed once the capture's stream and channel are closed.
	done chan struct{}
	// releaseEchoCancel unloads the echo canceller the voice session loaded. nil on every other mic.
	releaseEchoCancel func()
}

// micQueue is how many chunks of about 50 ms wait for a reader, so 15 s of speech is kept while a voice session is dialling or its line is down.
const micQueue = 300

// micSilentAfter is how long a microphone may give no sound at all before it counts as silent.
const micSilentAfter = 5 * time.Second

// micCloseWait is the longest Close waits for the capture's stream to close.
const micCloseWait = 500 * time.Millisecond

// muteCheckEvery is how often a voice session reads the mute switches.
const muteCheckEvery = time.Second

// NewMic returns an uninitialised mic; hardware is connected lazily in StartCapture.
// EchoCancelSource and EchoCancelSink name the virtual source and sink PipeWire's echo-cancel module creates when loaded with June's config. The mic records from the source and the speaker plays through the sink, which is what gives the canceller its reference signal.
const (
	EchoCancelSource = "june_ec_source"
	EchoCancelSink   = "june_ec_sink"
)

func NewMic() (Microphone, error) {
	return &pulseMic{}, nil
}

// NewVoiceMic is NewMic for the voice session: each StartCapture also mutes the first second and silences chunks that are only June's own voice coming back (see echoGuard). It also loads the audio server's echo canceller when it has none, before the session opens its speaker, and Close unloads it again if it was loaded here.
func NewVoiceMic() (Microphone, error) {
	return &pulseMic{voice: true, releaseEchoCancel: startEchoCancel()}, nil
}

func (m *pulseMic) StartCapture(ctx context.Context) (<-chan []byte, error) {
	m.mu.Lock()
	if m.isCapturing {
		m.mu.Unlock()
		return nil, fmt.Errorf("microphone is already capturing")
	}
	m.isCapturing = true
	m.mu.Unlock()

	// Named so the stream says whose it is. Left unnamed, the audio library falls back to the binary's own name, and June's meeting watcher — which asks whether to record whenever something takes the microphone — could not tell the assistant listening from a call starting.
	c, err := pulse.NewClient(pulse.ClientApplicationName("June voice"))
	if err != nil {
		m.mu.Lock()
		m.isCapturing = false
		m.mu.Unlock()
		return nil, err
	}

	captureCtx, cancel := context.WithCancel(ctx)
	micChan := make(chan []byte, micQueue)

	m.mu.Lock()
	if m.voice {
		m.guard = newEchoGuard()
		m.gain = &micGain{}
		m.lastSound.Store(time.Now().UnixNano())
		m.readMutes(c)
	}
	m.client = c
	m.cancel = cancel
	m.micChan = micChan
	m.mu.Unlock()

	// RecordLatency is required: PipeWire's pulse server delivers no data to a record stream that leaves buffer attributes unset (fragment/latency).
	opts := []pulse.RecordOption{
		pulse.RecordSampleRate(24000),
		pulse.RecordChannels(proto.ChannelMap{proto.ChannelMono}),
		pulse.RecordLatency(0.05),
	}
	// The echo-cancelled source, when the audio server has one (the voice session loads it, see NewVoiceMic). It subtracts whatever is played through EchoCancelSink and suppresses room noise, so the mic stops hearing June's own replies and answering them. Absent, the default mic is used.
	source := "default"
	if src, err := c.SourceByID(EchoCancelSource); err == nil {
		opts = append(opts, pulse.RecordSource(src))
		source = EchoCancelSource
	}
	m.echoCancelled.Store(source == EchoCancelSource)
	slog.Info("microphone opened", "source", source, "voice", m.voice)
	stream, err := c.NewRecord(pulse.Int16Writer(m.writeFn), opts...)
	if err != nil {
		cancel()
		c.Close()
		m.mu.Lock()
		m.isCapturing = false
		m.mu.Unlock()
		return nil, err
	}

	m.mu.Lock()
	m.stream = stream
	done := make(chan struct{})
	m.done = done
	m.mu.Unlock()

	stream.Start()
	if m.voice {
		go m.watchMutes(captureCtx, c)
	}

	// goroutine tears down the stream when the caller cancels the context
	go func() {
		<-captureCtx.Done()
		stream.Stop()
		stream.Close()
		c.Close()
		m.closeChan(micChan)
		m.mu.Lock()
		m.isCapturing = false
		m.mu.Unlock()
		close(done)
	}()

	return micChan, nil
}

// writeFn is called by the pulse library with each captured batch of samples.
// Silences echo and raises a quiet voice when the mic has a guard, converts to s16le bytes, stores amplitude, and forwards non-blocking.
func (m *pulseMic) writeFn(in []int16) (int, error) {
	if len(in) == 0 {
		return 0, nil
	}
	if m.guard != nil {
		if sampleRMS(in) > 0 {
			m.lastSound.Store(time.Now().UnixNano())
		}
		playback := takePlaybackPeak()
		if m.speakerMuted.Load() {
			// Muted speakers give no echo, so nothing the user says over June is mistaken for one.
			playback = 0
		}
		// The guard compares the sound as the microphone gave it with what June played, so it comes before the raising.
		voice := 0.0
		if m.echoCancelled.Load() {
			voice = m.gain.voice
		}
		if !m.guard.process(in, playback, voice) {
			m.gain.process(in, !m.guard.active())
		}
		m.quiet.Store(m.gain.gain() >= quietMicGain)
	}

	buf := make([]byte, len(in)*2)
	for i, s := range in {
		buf[i*2] = byte(s)
		buf[i*2+1] = byte(s >> 8)
	}

	m.storeAmp(in)

	m.mu.Lock()
	defer m.mu.Unlock()
	select {
	case m.micChan <- buf:
	default:
		// Nobody has read for the whole queue, so the oldest chunk makes room: what the user said last matters most.
		select {
		case <-m.micChan:
		default:
		}
		select {
		case m.micChan <- buf:
		default:
		}
	}
	return len(in), nil
}

// closeChan closes a capture's channel, which writeFn may still be called for, since the audio library does not wait for its callback when a stream closes.
func (m *pulseMic) closeChan(ch chan []byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.micChan == ch {
		// A send on a nil channel is never ready, so a late callback drops its chunk.
		m.micChan = nil
	}
	close(ch)
}

// watchMutes keeps the mute switches up to date until ctx ends.
func (m *pulseMic) watchMutes(ctx context.Context, c audioServer) {
	tick := time.NewTicker(muteCheckEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			m.readMutes(c)
		}
	}
}

// readMutes reads whether the microphone is muted, on the device the user chose or on the echo canceller's, and whether June's voice ends in muted speakers. It only reads. What cannot be read counts as not muted.
func (m *pulseMic) readMutes(c audioServer) {
	var mic bool
	for _, name := range []string{"@DEFAULT_SOURCE@", EchoCancelSource} {
		var info proto.GetSourceInfoReply
		if c.RawRequest(&proto.GetSourceInfo{SourceIndex: proto.Undefined, SourceName: name}, &info) == nil {
			mic = mic || info.Mute
		}
	}
	m.micMuted.Store(mic)

	var streams proto.GetSinkInputInfoListReply
	var sinks proto.GetSinkInfoListReply
	known := c.RawRequest(&proto.GetSinkInputInfoList{}, &streams) == nil && c.RawRequest(&proto.GetSinkInfoList{}, &sinks) == nil
	m.speakerMuted.Store(known && endsMuted(streams, sinks, "application.process.id", strconv.Itoa(os.Getpid()), 3))
}

// endsMuted reports whether everything played by the streams whose property key is value ends in a muted device. The echo canceller's sink passes June's voice on through a stream of its own, which shares the sink's link group and is followed for up to hops more sinks. Output: false when any of it may be heard or there is no such stream.
func endsMuted(streams proto.GetSinkInputInfoListReply, sinks proto.GetSinkInfoListReply, key, value string, hops int) bool {
	found := false
	for _, st := range streams {
		if st.Properties[key].String() != value {
			continue
		}
		found = true
		i := slices.IndexFunc(sinks, func(s *proto.GetSinkInfoReply) bool { return s.SinkIndex == st.SinkIndex })
		if st.Muted || i >= 0 && sinks[i].Mute {
			continue
		}
		if i < 0 || hops == 0 {
			return false
		}
		const group = "node.link-group"
		next, ok := sinks[i].Properties[group]
		if !ok || !endsMuted(streams, sinks, group, next.String(), hops-1) {
			return false
		}
	}
	return found
}

// MicState says why the microphone may not be hearing the user.
func (m *pulseMic) MicState() string {
	switch {
	case m.micMuted.Load():
		return MicMuted
	case time.Since(time.Unix(0, m.lastSound.Load())) > micSilentAfter:
		return MicSilent
	case m.quiet.Load():
		return MicQuiet
	}
	return MicOK
}

func (m *pulseMic) storeAmp(samples []int16) {
	if len(samples) == 0 {
		return
	}
	m.currentAmp.Store(math.Float64bits(LevelFromRMS(sampleRMS(samples))))
}

func (m *pulseMic) CurrentAmplitude() float64 {
	return math.Float64frombits(m.currentAmp.Load())
}

func (m *pulseMic) Close() error {
	m.mu.Lock()
	if m.cancel != nil {
		m.cancel()
	}
	release, done := m.releaseEchoCancel, m.done
	m.mu.Unlock()
	// The stream closes in a few round trips to the audio server; the limit is for a server that has stopped answering.
	if done != nil {
		select {
		case <-done:
		case <-time.After(micCloseWait):
		}
	}
	if release != nil {
		release()
	}
	return nil
}
