//go:build linux

package audio

import (
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jfreymuth/pulse"
	"github.com/jfreymuth/pulse/proto"
)

// MeetingCapture is a pair of live PulseAudio record streams: the default source (the user's microphone) and the monitor of the sink the call plays into (everyone else).
// MicStart and SystemStart are the wall-clock instants each file begins, so transcripts of the two can be lined up on one clock.
type MeetingCapture struct {
	MicStart    time.Time
	SystemStart time.Time

	client *pulse.Client
	events net.Conn
	// changed gets a value when the server reports a change, and is nil when June could not ask it to.
	changed <-chan struct{}
	mic     side
	call    side
	// sink is the sink whose monitor is being recorded, and otherSink the one that would replace it if it keeps playing until otherSince plus steadyPlay.
	sink       uint32
	otherSink  uint32
	otherSince time.Time

	lost     atomic.Bool // a stream has ended and could not be opened again
	done     chan struct{}
	finished chan struct{}
}

// side is one of the two files and the stream recording into it now.
type side struct {
	name   string
	file   *clockedFile
	stream *pulse.RecordStream
	source uint32 // the source the server says the stream is on
}

const (
	micStreamName  = "June meeting (microphone)"
	callStreamName = "June meeting (system audio)"

	// steadyPlay is how long another sink must keep playing before the recording moves to it, when nothing shows that the sound is the call; a notification is shorter.
	steadyPlay = 3 * time.Second
	// reopenEvery is how often a stream that could not be opened again is retried.
	reopenEvery = time.Second
)

// StartMeetingCapture opens both streams on their own PulseAudio connection and writes 16 kHz mono s16le samples into mic and system until Stop is called.
// Sharing the microphone with the voice agent needs no special handling: PulseAudio and PipeWire both fan one source out to every record stream attached to it, and this opens its own client rather than borrowing the agent's.
// Input: two writers, one per stream. Output: a running capture, or an error if either stream could not be opened.
func StartMeetingCapture(mic, system io.Writer) (*MeetingCapture, error) {
	client, err := newMeetingClient()
	if err != nil {
		return nil, fmt.Errorf("connect to pulse: %w", err)
	}
	now := time.Now()
	c := &MeetingCapture{
		MicStart: now, SystemStart: now, client: client,
		mic:  side{name: micStreamName, source: proto.Undefined, file: &clockedFile{w: mic, start: now}},
		call: side{name: callStreamName, source: proto.Undefined, file: &clockedFile{w: system, start: now}},
		sink: proto.Undefined, done: make(chan struct{}), finished: make(chan struct{}),
	}
	if _, err := c.check(); err != nil {
		c.client.Close()
		return nil, fmt.Errorf("open the meeting streams: %w", err)
	}
	c.watch()
	go c.follow()
	return c, nil
}

func newMeetingClient() (*pulse.Client, error) {
	return pulse.NewClient(pulse.ClientApplicationName("June meeting recorder"))
}

// watch asks to be told of changes; when that fails, follow looks every reopenEvery instead.
func (c *MeetingCapture) watch() {
	changed, err := c.subscribe()
	if err != nil {
		slog.Warn("the recording cannot be told of device changes, so it looks for them itself", "error", err)
	}
	c.changed = changed
}

// reconnect replaces a connection the server has dropped, as a restart of the sound server does. Both streams went with it, so check records them again.
func (c *MeetingCapture) reconnect() error {
	client, err := newMeetingClient()
	if err != nil {
		return err
	}
	c.client.Close()
	c.client = client
	if c.events != nil {
		c.events.Close()
		c.events = nil
	}
	c.sink, c.otherSink = proto.Undefined, proto.Undefined
	c.watch()
	return nil
}

// subscribe asks the server, on a connection of its own because the client keeps its events to itself, to report every change to streams and devices. Output: a channel that gets a value after one or more changes.
func (c *MeetingCapture) subscribe() (<-chan struct{}, error) {
	client, conn, err := proto.Connect("")
	if err != nil {
		return nil, err
	}
	changed := make(chan struct{}, 1)
	client.Callback = func(any) {
		select {
		case changed <- struct{}{}:
		default:
		}
	}
	props := proto.PropList{"application.name": proto.PropListString("June meeting recorder")}
	err = client.Request(&proto.SetClientName{Props: props}, &proto.SetClientNameReply{})
	if err == nil {
		err = client.Request(&proto.Subscribe{Mask: proto.SubscriptionMaskSinkInput | proto.SubscriptionMaskSourceInput | proto.SubscriptionMaskSink | proto.SubscriptionMaskSource}, nil)
	}
	if err != nil {
		conn.Close()
		return nil, err
	}
	c.events = conn
	return changed, nil
}

// follow keeps both streams recording the right device until Stop, looking again after every change.
func (c *MeetingCapture) follow() {
	defer close(c.finished)
	again := time.NewTimer(0)
	for {
		select {
		case <-c.done:
			return
		case <-c.changed:
		case <-again.C:
		}
		wait, err := c.check()
		if err != nil {
			wait = reopenEvery
		}
		if lost := c.lost.Swap(err != nil); err != nil && !lost {
			slog.Warn("a meeting stream ended and could not be opened again yet", "error", err)
		}
		if c.changed == nil && (wait == 0 || wait > reopenEvery) {
			wait = reopenEvery
		}
		if wait > 0 {
			again.Reset(wait)
		}
	}
}

// check opens again a stream that has ended and moves the call's stream when the call plays somewhere else. Output: how long until it must look again even if nothing changes, 0 for never.
func (c *MeetingCapture) check() (time.Duration, error) {
	var outputs proto.GetSourceOutputInfoListReply
	if err := c.client.RawRequest(&proto.GetSourceOutputInfoList{}, &outputs); err != nil {
		if err := c.reconnect(); err != nil {
			return 0, err
		}
		if err := c.client.RawRequest(&proto.GetSourceOutputInfoList{}, &outputs); err != nil {
			return 0, err
		}
	}
	if !c.mic.alive(outputs) {
		if err := c.record(&c.mic); err != nil {
			return 0, fmt.Errorf("microphone: %w", err)
		}
	}
	var inputs proto.GetSinkInputInfoListReply
	if err := c.client.RawRequest(&proto.GetSinkInputInfoList{}, &inputs); err != nil {
		return 0, err
	}
	if !c.call.alive(outputs) {
		return 0, c.recordCall(inputs, outputs)
	}
	sink, isCall := callSink(inputs, outputs, c.sink, ownPID())
	if sink == c.sink {
		c.otherSink = c.sink
		return 0, nil
	}
	if sink != c.otherSink {
		c.otherSink, c.otherSince = sink, time.Now()
	}
	if left := steadyPlay - time.Since(c.otherSince); !isCall && left > 0 {
		return left, nil
	}
	return 0, c.recordCall(inputs, outputs)
}

// alive reports whether the server still has this side's stream, and lines the file up with the clock again when the server has moved the stream to another source.
func (s *side) alive(outputs []*proto.GetSourceOutputInfoReply) bool {
	if s.stream == nil {
		return false
	}
	for _, out := range outputs {
		if out.Properties["media.name"].String() != s.name || out.Properties["application.process.id"].String() != ownPID() {
			continue
		}
		if s.source != proto.Undefined && s.source != out.SourceIndex {
			s.file.lineUp()
		}
		s.source = out.SourceIndex
		return true
	}
	return false
}

// recordCall points the call's stream at the sink the call plays into: the one callSink picks, or the default sink when nothing plays.
func (c *MeetingCapture) recordCall(inputs []*proto.GetSinkInputInfoReply, outputs []*proto.GetSourceOutputInfoReply) error {
	sink, err := c.client.DefaultSink()
	if err != nil {
		return fmt.Errorf("find default sink: %w", err)
	}
	sinks, err := c.client.ListSinks()
	if err != nil {
		slog.Warn("could not list sinks, recording the default sink", "error", err)
	}
	index, _ := callSink(inputs, outputs, sink.SinkIndex(), ownPID())
	for _, s := range sinks {
		if s.SinkIndex() == index {
			sink = s
		}
	}
	// NoMove ends the stream when its sink goes away, as headphones do; the audio server would otherwise carry on recording the microphone into the call's file.
	stay := pulse.RecordRawOption(func(r *proto.CreateRecordStream) { r.NoMove = true })
	if err := c.record(&c.call, pulse.RecordMonitor(sink), stay); err != nil {
		return fmt.Errorf("monitor of sink %q: %w", sink.ID(), err)
	}
	c.sink, c.otherSink = sink.SinkIndex(), sink.SinkIndex()
	slog.Info("recording the call from an output device", "sink", sink.ID())
	return nil
}

func ownPID() string { return strconv.Itoa(os.Getpid()) }

// callSink returns the sink the call is playing into. An application that plays while it holds the microphone is taken to be the call; without one, any application that plays will do. June's own streams never count.
// Input: everything the server is playing and recording, the sink recorded now, and this process's PID. Output: that sink, which stays the current one while the call still plays there or nothing plays at all, and whether the sound is known to be the call's.
func callSink(inputs []*proto.GetSinkInputInfoReply, outputs []*proto.GetSourceOutputInfoReply, current uint32, ownPID string) (sink uint32, isCall bool) {
	listening := map[string]bool{}
	for _, out := range outputs {
		if app := appOf(out.Properties, ownPID); app != "" && !out.Corked {
			listening[app] = true
		}
	}
	var calls, others []uint32
	for _, in := range inputs {
		if in.Corked || in.SinkIndex == proto.Undefined || in.Properties["application.process.id"].String() == ownPID {
			continue
		}
		others = append(others, in.SinkIndex)
		if listening[appOf(in.Properties, ownPID)] {
			calls = append(calls, in.SinkIndex)
		}
	}
	sinks := calls
	if len(calls) == 0 {
		sinks = others
	}
	if len(sinks) == 0 || slices.Contains(sinks, current) {
		return current, len(calls) > 0
	}
	return sinks[0], len(calls) > 0
}

// appOf names the application a stream belongs to by its program, or by its own name when the server does not know the program. It is empty for June's streams and for ones no application owns.
func appOf(props proto.PropList, ownPID string) string {
	if props["application.process.id"].String() == ownPID {
		return ""
	}
	if binary, ok := props["application.process.binary"]; ok {
		return binary.String()
	}
	if name, ok := props["application.name"]; ok {
		return name.String()
	}
	return ""
}

// record opens a 16 kHz mono stream for one side and starts it in place of the one it had. Any time that passed without a stream becomes silence in the file.
func (c *MeetingCapture) record(s *side, extra ...pulse.RecordOption) error {
	opts := []pulse.RecordOption{
		pulse.RecordSampleRate(sampleRate16k),
		pulse.RecordChannels(proto.ChannelMap{proto.ChannelMono}),
		// RecordLatency is required: PipeWire's pulse server delivers no data to a record stream that leaves buffer attributes unset (fragment/latency).
		pulse.RecordLatency(0.2),
		pulse.RecordMediaName(s.name),
	}
	// The old stream is closed first because the server gives its number to the next one.
	if s.stream != nil {
		s.stream.Close()
	}
	stream, err := c.client.NewRecord(pulse.Int16Writer(s.file.write), append(opts, extra...)...)
	if err != nil {
		return err
	}
	s.stream, s.source = stream, proto.Undefined
	s.file.lineUp()
	stream.Start()
	return nil
}

// sampleRate16k is what whisper wants, and capturing at it avoids a resample step later.
const sampleRate16k = 16000

// clockedFile writes samples to a file that begins at start, so that a sample's place in the file is the time it was heard.
type clockedFile struct {
	mu      sync.Mutex
	w       io.Writer
	start   time.Time
	samples int64
	aligned bool
	closed  bool
	failed  error
}

// close waits for a write in progress and drops every later one, so that the caller may close the writer.
func (f *clockedFile) close() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
}

// lineUp makes the next samples go in at the time they arrive, with silence before them.
func (f *clockedFile) lineUp() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.aligned = false
}

func (f *clockedFile) write(in []int16) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return len(in), nil
	}
	return len(in), f.writeAt(in, time.Now())
}

// writeAt appends samples that arrived at the given moment, after the silence that is missing if the file has to be lined up or has fallen more than a second behind.
func (f *clockedFile) writeAt(in []int16, arrived time.Time) error {
	if len(in) == 0 {
		return nil
	}
	missing := int64(arrived.Sub(f.start)*sampleRate16k/time.Second) - f.samples - int64(len(in))
	if !f.aligned || missing > sampleRate16k {
		f.aligned = true
		silence := make([]int16, sampleRate16k)
		for ; missing > 0; missing -= sampleRate16k {
			if err := f.append(silence[:min(missing, sampleRate16k)]); err != nil {
				return err
			}
		}
	}
	return f.append(in)
}

func (f *clockedFile) append(in []int16) error {
	buf := make([]byte, len(in)*2)
	for i, s := range in {
		buf[i*2] = byte(s)
		buf[i*2+1] = byte(s >> 8)
	}
	f.samples += int64(len(in))
	_, f.failed = f.w.Write(buf)
	return f.failed
}

// Dropped reports whether a side is not being recorded: its stream has ended and cannot be opened again, or its file cannot be written.
func (c *MeetingCapture) Dropped() bool {
	for _, f := range []*clockedFile{c.mic.file, c.call.file} {
		f.mu.Lock()
		failed := f.failed
		f.mu.Unlock()
		if failed != nil {
			return true
		}
	}
	return c.lost.Load()
}

// Stop halts both streams and closes the PulseAudio connections. Safe to call once; the caller closes the writers afterwards.
func (c *MeetingCapture) Stop() {
	close(c.done)
	<-c.finished
	if c.events != nil {
		c.events.Close()
	}
	c.mic.stream.Close()
	c.call.stream.Close()
	c.client.Close()
	// The audio library does not wait for a callback when a stream closes, and the caller closes the writers next.
	c.mic.file.close()
	c.call.file.close()
}
