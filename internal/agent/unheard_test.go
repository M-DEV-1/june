package agent

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"google.golang.org/genai"
)

// TestSessionOver_SpeechNobodyTranscribed verifies June is told to say she missed the user only when the microphone heard speech, not her own voice, a quiet room or a noisy one, shortly before the drop, and the server had shown no sign of hearing it.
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

			a.redeliverQuestion(fs, a.lostQuestion(time.Now()))
			if told := len(fs.sentContent) == 1; told != tc.missed {
				t.Fatalf("the next session was told = %v, want %v", told, tc.missed)
			}
			if tc.missed {
				if text := (<-fs.sentContent).Turns[0].Parts[0].Text; !strings.Contains(text, "missed") {
					t.Errorf("the next session was told %q, want that June missed it", text)
				}
			}
		})
	}
}
