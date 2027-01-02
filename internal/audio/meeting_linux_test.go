package audio

import (
	"bytes"
	"testing"
	"time"

	"github.com/jfreymuth/pulse/proto"
)

// The recording stays with the call, whatever else makes a sound, and leaves a sink only for one that something plays into.
func TestCallSink(t *testing.T) {
	const (
		headphones, speakers = 1, 2
		own                  = "42"
	)
	app := func(program, pid string) proto.PropList {
		return proto.PropList{"application.process.binary": proto.PropListString(program), "application.process.id": proto.PropListString(pid)}
	}
	plays := func(program, pid string, sink uint32) *proto.GetSinkInputInfoReply {
		return &proto.GetSinkInputInfoReply{Properties: app(program, pid), SinkIndex: sink}
	}
	paused := plays("browser", "7", headphones)
	paused.Corked = true
	browserListens := []*proto.GetSourceOutputInfoReply{{Properties: app("browser", "7")}, {Properties: app("june", own)}}
	for name, c := range map[string]struct {
		playing   []*proto.GetSinkInputInfoReply
		listening []*proto.GetSourceOutputInfoReply
		sink      uint32
		isCall    bool
	}{
		"nothing plays":                    {nil, browserListens, headphones, false},
		"the call and a notification":      {[]*proto.GetSinkInputInfoReply{plays("chat", "8", speakers), plays("browser", "7", headphones)}, browserListens, headphones, true},
		"the call moved":                   {[]*proto.GetSinkInputInfoReply{plays("player", "8", headphones), plays("browser", "7", speakers)}, browserListens, speakers, true},
		"a paused call and a notification": {[]*proto.GetSinkInputInfoReply{paused, plays("chat", "8", speakers)}, browserListens, speakers, false},
		"nobody holds the microphone":      {[]*proto.GetSinkInputInfoReply{plays("browser", "7", speakers), plays("chat", "8", headphones)}, nil, headphones, false},
		"June speaks":                      {[]*proto.GetSinkInputInfoReply{plays("june", own, speakers)}, browserListens, headphones, false},
	} {
		if sink, isCall := callSink(c.playing, c.listening, headphones, own); sink != c.sink || isCall != c.isCall {
			t.Errorf("%s: sink %d, call %v, want %d, %v", name, sink, isCall, c.sink, c.isCall)
		}
	}
}

// After a gap of any length, a sample's place in the file is the time it arrived, and samples that merely come late add nothing.
func TestClockedFile(t *testing.T) {
	start := time.Now()
	packet := make([]int16, sampleRate16k/5)
	for i := range packet {
		packet[i] = 1000
	}
	for _, gap := range []time.Duration{0, 30 * time.Millisecond, time.Second, 95 * time.Second} {
		var out bytes.Buffer
		f := &clockedFile{w: &out, start: start}
		at := func(d time.Duration) {
			if err := f.writeAt(packet, start.Add(d)); err != nil {
				t.Fatal(err)
			}
		}
		at(200 * time.Millisecond)
		at(900 * time.Millisecond) // held up, not missing
		if want := 2 * 2 * len(packet); out.Len() != want {
			t.Fatalf("a late packet: %d bytes, want %d", out.Len(), want)
		}
		f.lineUp()
		end := 600*time.Millisecond + gap
		at(end)
		if want := 2 * int(end*sampleRate16k/time.Second); out.Len() != want {
			t.Errorf("gap %s: %d bytes, want %d", gap, out.Len(), want)
		}
		if b := out.Bytes(); gap > 0 && (b[4*len(packet)] != 0 || b[len(b)-2*len(packet)] == 0) {
			t.Errorf("gap %s: the silence is not where the gap was", gap)
		}
	}
	// A stream that stayed alive but delivered nothing is filled in too.
	var out bytes.Buffer
	f := &clockedFile{w: &out, start: start}
	for _, d := range []time.Duration{200 * time.Millisecond, 10 * time.Second} {
		if err := f.writeAt(packet, start.Add(d)); err != nil {
			t.Fatal(err)
		}
	}
	if want := 2 * 10 * sampleRate16k; out.Len() != want {
		t.Errorf("a silent stretch: %d bytes, want %d", out.Len(), want)
	}
}
