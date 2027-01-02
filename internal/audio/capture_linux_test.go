//go:build linux

package audio

import (
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/jfreymuth/pulse/proto"
)

// muteServer is an audio server with a microphone, June's stream into the echo canceller's sink, the canceller's own stream into the speakers, and a default sink June is not heard on.
type muteServer struct {
	fakeServer
	mic, canceller, speakers, other bool
}

func (f *muteServer) RawRequest(_ proto.RequestArgs, rpl proto.Reply) error {
	link := proto.PropList{"node.link-group": proto.PropListString("echo-cancel")}
	switch r := rpl.(type) {
	case *proto.GetSourceInfoReply:
		r.Mute = f.mic
	case *proto.GetSinkInfoListReply:
		*r = proto.GetSinkInfoListReply{{SinkIndex: 1, Mute: f.canceller, Properties: link}, {SinkIndex: 2, Mute: f.speakers}, {SinkIndex: 3, Mute: f.other}}
	case *proto.GetSinkInputInfoListReply:
		*r = proto.GetSinkInputInfoListReply{
			{SinkIndex: 1, Properties: proto.PropList{"application.process.id": proto.PropListString(strconv.Itoa(os.Getpid()))}},
			{SinkIndex: 2, Properties: link},
			{SinkIndex: 3, Muted: true},
		}
	}
	return nil
}

func TestReadMutes_FollowsJunesVoiceToTheSpeakers(t *testing.T) {
	for _, tc := range []struct {
		name   string
		server audioServer
		want   bool
	}{
		{"nothing muted", &muteServer{}, false},
		{"the speakers she ends in", &muteServer{speakers: true}, true},
		{"the canceller's sink", &muteServer{canceller: true}, true},
		{"another device", &muteServer{other: true}, false},
		{"a server that says nothing", &fakeServer{}, false},
	} {
		m := &pulseMic{}
		m.readMutes(tc.server)
		if got := m.speakerMuted.Load(); got != tc.want {
			t.Errorf("%s muted: June counts as unheard = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// openVoiceMic is a voice microphone past its opening mute, with no device behind it, that has learned a voice at the given RMS.
func openVoiceMic(voice float64) *pulseMic {
	takePlaybackPeak()
	m := &pulseMic{voice: true, guard: &echoGuard{}, gain: &micGain{voice: voice}, micChan: make(chan []byte, micQueue)}
	m.lastSound.Store(time.Now().UnixNano())
	return m
}

func TestVoiceMic_JunesEchoNeverPassesAtAnyGain(t *testing.T) {
	const playback = 3000.0
	for _, voice := range []float64{0, speechTarget, 400, 125, 1} {
		m := openVoiceMic(voice)
		learned := m.gain.gain()
		for range 40 {
			notePlayback(playback)
			// 24 dB under the playback, where the canceller's leftover was measured.
			m.writeFn(voiceTone(playback / 16))
			if got := m.CurrentAmplitude(); got != 0 {
				t.Fatalf("at a gain of %.1f June's echo passed at level %v", learned, got)
			}
		}
		if m.gain.gain() != learned {
			t.Errorf("June's echo moved the gain from %.1f to %.1f", learned, m.gain.gain())
		}
	}
}

func TestVoiceMic_HearsAQuietVoiceOverMutedSpeakers(t *testing.T) {
	m := openVoiceMic(0)
	m.readMutes(&muteServer{speakers: true})
	for i := range 16 {
		notePlayback(3000)
		m.writeFn(voiceTone([]float64{3, 200}[min(i%8/2, 1)]))
	}
	if got, want := m.CurrentAmplitude(), LevelFromRMS(speechTarget); got < 0.9*want {
		t.Errorf("level = %v, want the voice raised to about %v", got, want)
	}
	if m.MicState() != MicQuiet {
		t.Errorf("state = %q, want %q", m.MicState(), MicQuiet)
	}
}

func TestVoiceMic_SaysMutedAndSilent(t *testing.T) {
	m := openVoiceMic(0)
	if m.MicState() != MicOK {
		t.Errorf("state = %q, want %q", m.MicState(), MicOK)
	}
	m.lastSound.Store(time.Now().Add(-2 * micSilentAfter).UnixNano())
	m.writeFn(make([]int16, 1200))
	if m.MicState() != MicSilent {
		t.Errorf("state = %q after nothing but zeros, want %q", m.MicState(), MicSilent)
	}
	m.readMutes(&muteServer{mic: true})
	if m.MicState() != MicMuted {
		t.Errorf("state = %q, want %q", m.MicState(), MicMuted)
	}
}

func TestMic_KeepsTheNewestSpeechWhenNobodyReads(t *testing.T) {
	m := &pulseMic{micChan: make(chan []byte, 3)}
	for i := range 5 {
		m.writeFn([]int16{int16(i)})
	}
	for want := 2; want < 5; want++ {
		if got := <-m.micChan; int(got[0]) != want {
			t.Fatalf("chunk %d came out, want %d", got[0], want)
		}
	}
}
