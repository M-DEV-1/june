//go:build linux

package audio

import (
	"context"
	"log/slog"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jfreymuth/pulse"
	"github.com/jfreymuth/pulse/proto"
)

// The voice preview finds Drain by a type assertion, so a Drain that drifts from Drainer would compile and leave the preview cut off; this makes it fail to build instead.
var _ Drainer = (*pulseSpeaker)(nil)

type pulseSpeaker struct {
	client     *pulse.Client
	stream     *pulse.PlaybackStream
	mu         sync.Mutex
	buffer     []byte
	chunks     chan []byte
	currentAmp atomic.Uint64
	closeOnce  sync.Once
	// heldUntil is when a Hold ends.
	heldUntil time.Time
}

func NewSpeaker() (Speaker, error) {
	c, err := pulse.NewClient()
	if err != nil {
		return nil, err
	}

	s := &pulseSpeaker{
		client: c,
		chunks: make(chan []byte, 10000),
	}

	opts := []pulse.PlaybackOption{
		pulse.PlaybackSampleRate(24000),
		pulse.PlaybackChannels(proto.ChannelMap{proto.ChannelMono}),
		pulse.PlaybackLatency(0.05),
	}
	// Played through the echo-cancel sink when there is one, so the canceller on EchoCancelSource knows what June said and can take it back out of the mic (see capture_linux.go).
	sinkName := "default"
	if sink, err := c.SinkByID(EchoCancelSink); err == nil {
		opts = append(opts, pulse.PlaybackSink(sink))
		sinkName = EchoCancelSink
	}
	slog.Info("speaker opened", "sink", sinkName)
	stream, err := c.NewPlayback(pulse.Int16Reader(s.readFn), opts...)
	if err != nil {
		c.Close()
		return nil, err
	}
	s.stream = stream
	stream.Start()
	return s, nil
}

// readFn is called by the pulse library to pull samples for playback.
// It drains the internal buffer first, then tries to refill from chunks without blocking — silence fills any gap so the stream stays alive (mirrors audioStreamer.Read).
func (s *pulseSpeaker) readFn(out []int16) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if time.Now().Before(s.heldUntil) {
		clear(out)
		s.storeAmp(out)
		return len(out), nil
	}
	filled := 0
	for filled < len(out) {
		if len(s.buffer) < 2 {
			select {
			case chunk, ok := <-s.chunks:
				if !ok {
					break
				}
				if len(s.buffer) == 1 {
					s.buffer = append(s.buffer, chunk...)
				} else {
					s.buffer = chunk
				}
			default:
				// no chunk ready — fill remainder with silence
				for i := filled; i < len(out); i++ {
					out[i] = 0
				}
				filled = len(out)
				break
			}
		}
		if len(s.buffer) < 2 {
			break
		}
		// consume two bytes per sample (s16le)
		for filled < len(out) && len(s.buffer) >= 2 {
			out[filled] = int16(s.buffer[0]) | int16(s.buffer[1])<<8
			s.buffer = s.buffer[2:]
			filled++
		}
	}

	if filled > 0 {
		s.storeAmp(out[:filled])
	}
	return len(out), nil
}

// storeAmp keeps the level the waveform shows and tells the mic's echo guard how loud the audio just written is.
func (s *pulseSpeaker) storeAmp(samples []int16) {
	if len(samples) == 0 {
		return
	}
	rms := sampleRMS(samples)
	notePlayback(rms)
	s.currentAmp.Store(math.Float64bits(math.Min(rms/32768.0*3.0, 1.0)))
}

func (s *pulseSpeaker) Play(pcm []byte) error {
	select {
	case s.chunks <- pcm:
	default:
	}
	return nil
}

// Flush clears buffered audio immediately for barge-in interrupts.
// The ~50ms PlaybackLatency residual in the server buffer is acceptable.
func (s *pulseSpeaker) Flush() {
	s.mu.Lock()
	s.buffer = nil
	s.heldUntil = time.Time{}
	s.mu.Unlock()
drain:
	for {
		select {
		case <-s.chunks:
		default:
			break drain
		}
	}
}

// Hold makes readFn answer with silence for d, leaving what is queued in place.
func (s *pulseSpeaker) Hold(d time.Duration) {
	s.mu.Lock()
	s.heldUntil = time.Now().Add(d)
	s.mu.Unlock()
}

// Drain waits until readFn has handed everything queued to the server, then for as long as the server's buffer takes to play it out, or until ctx ends. The library's own Drain would wait for an underrun that never comes, since readFn answers every request, with silence when nothing is queued.
func (s *pulseSpeaker) Drain(ctx context.Context) error {
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		s.mu.Lock()
		empty := len(s.buffer) < 2 && len(s.chunks) == 0
		s.mu.Unlock()
		if empty {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
	// The server holds up to twice the latency asked for (PlaybackLatency sets the most it keeps at double the target), and the last of the audio is somewhere in it.
	tail := 2 * time.Duration(s.stream.BufferSizeBytes()) * time.Second / (24000 * 2)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(tail):
		return nil
	}
}

func (s *pulseSpeaker) CurrentAmplitude() float64 {
	return math.Float64frombits(s.currentAmp.Load())
}

func (s *pulseSpeaker) Close() error {
	s.closeOnce.Do(func() {
		s.stream.Stop()
		s.stream.Close()
		s.client.Close()
	})
	return nil
}
