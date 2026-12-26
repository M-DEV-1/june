package agent

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"google.golang.org/genai"
)

// TestSessionOver_SpeechNobodyTranscribed verifies the next session is sent the sound of a question again, and sent it once more if that session drops too, only when the microphone heard speech, not her own voice, a quiet room or a noisy one, shortly before the drop, and the server had shown no sign of hearing it.
func TestSessionOver_SpeechNobodyTranscribed(t *testing.T) {
	const chunk = 50 * time.Millisecond
	loud, quiet := bytes.Repeat([]byte{0, 8}, 1200), bytes.Repeat([]byte{30, 0}, 1200)
	for _, tc := range []struct {
		name string
		// pcm is what the microphone hears for spoken, ending ended before the drop.
		pcm           []byte
		spoken, ended time.Duration
		// every is how many chunks there are to each loud one, 0 when all are.
		every  int
		june   bool
		server *genai.LiveServerContent
		missed bool
	}{
		{name: "question just before the drop", pcm: loud, spoken: time.Second, ended: 150 * time.Millisecond, missed: true},
		{name: "the longest question", pcm: loud, spoken: 7 * time.Second, missed: true},
		{name: "music since long before the drop", pcm: loud, spoken: time.Minute},
		{name: "typing", pcm: loud, spoken: 6 * time.Second, every: 3},
		{name: "typing for a minute", pcm: loud, spoken: time.Minute, every: 3},
		{name: "quiet room", pcm: quiet, spoken: 10 * time.Second},
		{name: "a cough", pcm: loud, spoken: 200 * time.Millisecond},
		{name: "June's own voice", pcm: loud, spoken: 3 * time.Second, june: true},
		{name: "speech the server let pass", pcm: loud, spoken: time.Second, ended: 2 * unheardWindow},
		{name: "speech the server transcribed", pcm: loud, spoken: time.Second, server: &genai.LiveServerContent{InputTranscription: &genai.Transcription{Text: "<noise>"}}},
		{name: "speech June had begun to answer", pcm: loud, spoken: time.Second, server: &genai.LiveServerContent{OutputTranscription: &genai.Transcription{Text: "On Friday."}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := NewAgent(nil, nil, nil, nil, "")
			for i, left := 0, tc.spoken; left > 0; i, left = i+1, left-chunk {
				pcm := tc.pcm
				if tc.every > 0 && i%tc.every > 0 {
					pcm = quiet
				}
				a.unheard.add(pcm, tc.june, time.Now().Add(-tc.ended-left))
			}
			fs := &fakeLiveSession{msgCh: make(chan *genai.LiveServerMessage, 1), closeErr: errors.New("close 1006"), sentContent: make(chan genai.LiveSendClientContentParameters, 1)}
			if tc.server != nil {
				fs.msgCh <- &genai.LiveServerMessage{ServerContent: tc.server}
			}
			close(fs.msgCh)
			errChan := make(chan error, 1)
			a.receiveLoop(context.Background(), fs, "test-model", errChan)
			if err := a.sessionOver(context.Background(), <-errChan); err == nil {
				t.Fatal("the lost session was not handed back to be redialed")
			}

			for range 2 {
				if lost := a.lostQuestion(time.Now()); lost.missed != tc.missed {
					t.Fatalf("missed = %v, want %v", lost.missed, tc.missed)
				}
				question := a.unheard.question()
				if got, want := len(question)*int(chunk), int(tc.spoken); tc.missed && got != want || !tc.missed && got != 0 {
					t.Fatalf("%v of sound is sent again, want %v only if missed", time.Duration(got), tc.spoken)
				}
				mic := make(chan []byte)
				close(mic)
				a.audioSendLoop(context.Background(), fs, question, mic, errChan)
				a.sessionOver(context.Background(), <-errChan)
			}
		})
	}
}

// TestSessionOver_StoppingForgetsWhatWasSaid verifies a question a drop cut off is not kept once the conversation is stopped.
func TestSessionOver_StoppingForgetsWhatWasSaid(t *testing.T) {
	a := NewAgent(nil, nil, nil, nil, "")
	ctx, stop := context.WithCancel(context.Background())
	for range 20 {
		a.unheard.add(bytes.Repeat([]byte{0, 8}, 1200), false, time.Now())
	}
	a.sessionOver(ctx, errors.New("close 1006"))
	if !a.lostQuestion(time.Now()).missed {
		t.Fatal("the question was not kept for the redial")
	}
	stop()
	for deadline := time.Now().Add(2 * time.Second); a.lostQuestion(time.Now()).missed; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the question outlived the conversation")
		}
	}
	if q := a.unheard.question(); q != nil {
		t.Fatalf("%d chunks of sound outlived the conversation", len(q))
	}
}
