package agent

import (
	"bytes"
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"june/internal/config"

	"github.com/gorilla/websocket"
)

// A voice ask that calls a tool must send the look's picture down the session, wait past the "let me look" turn for the answer that follows the tool result, and count the tokens of every round.
func TestAskVoiceAnswersFromTheToolResult(t *testing.T) {
	shot := flatPNG()
	sawPicture := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		send := func(msgs ...string) {
			for _, m := range msgs {
				if err := conn.WriteMessage(websocket.TextMessage, []byte(m)); err != nil {
					t.Error(err)
				}
			}
		}
		for {
			_, body, err := conn.ReadMessage()
			if err != nil {
				return
			}
			switch text := string(body); {
			case strings.Contains(text, `"setup"`):
				send(`{"setupComplete":{}}`)
			case strings.Contains(text, `"clientContent"`) || strings.Contains(text, `"client_content"`):
				time.Sleep(50 * time.Millisecond) // Longer than one tick of the clock on Windows.
				send(`{"serverContent":{"outputTranscription":{"text":"Let me look."}}}`, `{"toolCall":{"functionCalls":[{"id":"1","name":"look","args":{}}]}}`)
			case strings.Contains(text, "here is the picture"):
				sawPicture = strings.Contains(text, base64.StdEncoding.EncodeToString(shot))
				send(`{"serverContent":{"generationComplete":true}}`, `{"serverContent":{"turnComplete":true},"usageMetadata":{"promptTokenCount":10}}`,
					`{"serverContent":{"outputTranscription":{"text":" It is grey."}}}`, `{"serverContent":{"generationComplete":true}}`,
					`{"serverContent":{"turnComplete":true},"usageMetadata":{"promptTokenCount":20}}`)
			}
		}
	}))
	defer srv.Close()
	t.Setenv("GOOGLE_GEMINI_BASE_URL", "ws"+strings.TrimPrefix(srv.URL, "http"))

	a := desktopAgent(t, &fakeDesktop{app: "Image Viewer", title: "a.png", pixels: bytes.Clone(shot)})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr, err := a.AskWith(ctx, ChannelVoice, config.Live31Model, nil, "What colour is it?")
	if err != nil {
		t.Fatal(err)
	}
	if tr.Answer != "Let me look. It is grey." || tr.Usage.InputTokens != 30 || !sawPicture {
		t.Errorf("answer %q, %d tokens in, picture sent %v; want the whole answer, 30 and true", tr.Answer, tr.Usage.InputTokens, sawPicture)
	}
	if tr.FirstWord <= 0 || tr.LastWord < tr.FirstWord {
		t.Errorf("first word after %s and last after %s", tr.FirstWord, tr.LastWord)
	}
}

// A typed voice ask ends with her end_conversation call, though the model waits for an answer that is not sent. The call is answered when she has not said goodbye yet.
func TestAskVoiceEndsWithTheConversation(t *testing.T) {
	defer func(d time.Duration) { lastWords = d }(lastWords)
	lastWords = 200 * time.Millisecond
	// after is what the server sends behind the call: the end of the turn, a late word, or nothing.
	for _, c := range []struct{ goodbye, after, want string }{
		{"Goodbye.", `{"serverContent":{"turnComplete":true}}`, "Goodbye."},
		{"Goodbye", `{"serverContent":{"outputTranscription":{"text":" now."}}}`, "Goodbye now."},
		{"Goodbye.", "", "Goodbye."},
		{"", "", "Goodbye again."},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
			if err != nil {
				t.Error(err)
				return
			}
			defer conn.Close()
			for {
				_, body, err := conn.ReadMessage()
				if err != nil {
					return
				}
				var msgs []string
				switch text := string(body); {
				case strings.Contains(text, `"setup"`):
					msgs = []string{`{"setupComplete":{}}`}
				case strings.Contains(text, "bye june"):
					msgs = []string{`{"toolCall":{"functionCalls":[{"id":"1","name":"end_conversation","args":{}}]}}`}
					if c.goodbye != "" {
						msgs = append([]string{`{"serverContent":{"outputTranscription":{"text":"` + c.goodbye + `"}}}`}, msgs...)
					}
					if c.after != "" {
						msgs = append(msgs, c.after)
					}
				default:
					msgs = []string{`{"serverContent":{"outputTranscription":{"text":"Goodbye again."}}}`, `{"serverContent":{"turnComplete":true}}`}
				}
				for _, m := range msgs {
					if err := conn.WriteMessage(websocket.TextMessage, []byte(m)); err != nil {
						t.Error(err)
					}
				}
			}
		}))
		defer srv.Close()
		t.Setenv("GOOGLE_GEMINI_BASE_URL", "ws"+strings.TrimPrefix(srv.URL, "http"))

		a := desktopAgent(t, &fakeDesktop{})
		a.AllowEvalWrites()
		a.ending.Store(true)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		tr, err := a.AskWith(ctx, ChannelVoice, config.Live31Model, nil, "bye june")
		if err != nil || ctx.Err() != nil || tr.Answer != c.want || len(tr.ToolHops) != 1 {
			t.Errorf("answer %q, %d calls, error %v; want %q after one call", tr.Answer, len(tr.ToolHops), err, c.want)
		}
		if tr.Duration > time.Second {
			t.Errorf("the ask took %s after %q", tr.Duration, c.goodbye)
		}
	}
}
