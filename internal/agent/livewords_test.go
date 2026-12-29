package agent

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// testWords builds a transcriber against url, with room for n events.
func testWords(url string, n int) (*liveWords, chan ResponseChunk) {
	out := make(chan ResponseChunk, n)
	return &liveWords{url: url, allow: func() error { return nil }, out: out, queue: make(chan []byte, 4), retry: time.Millisecond}, out
}

func TestLiveWordsSendsTheWholeSentenceAndReconnects(t *testing.T) {
	up := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		ws, err := up.Upgrade(rw, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		ws.ReadMessage()
		for _, m := range []string{`{"setupComplete":{}}`, `{"serverContent":{"interimInputTranscription":{"text":"one"}}}`, `{"serverContent":{"inputTranscription":{"text":"one two"}}}`, `{"serverContent":{"interimInputTranscription":{"text":"three"}}}`} {
			ws.WriteMessage(websocket.TextMessage, []byte(m))
		}
	}))
	defer srv.Close()
	w, out := testWords("ws"+strings.TrimPrefix(srv.URL, "http"), 16)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w.start(ctx)
	// The server hangs up after each script, so the fourth event comes from a second connection.
	for _, want := range []string{"one", "one two", "one two three", "one two one"} {
		select {
		case c := <-out:
			if c.Text != want || !c.Partial || c.Sender != SenderYou {
				t.Fatalf("got %+v, want partial %q", c, want)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("no %q", want)
		}
	}
}

func TestLiveWordsNeverBlocksTheVoicePath(t *testing.T) {
	for _, refused := range []error{nil, fmt.Errorf("429")} {
		w, _ := testWords("ws://127.0.0.1:1", 1)
		w.allow = func() error { return refused }
		ctx, cancel := context.WithCancel(context.Background())
		w.start(ctx)
		done := make(chan struct{})
		go func() {
			for range 1000 {
				w.add(make([]byte, 4800))
			}
			w.show("a", "", time.Now())
			w.show("b", "", time.Now())
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("the transcriber blocked its caller")
		}
		cancel()
	}
}

func TestLiveWordsHidesEchoAndReportedSentences(t *testing.T) {
	w, out := testWords("", 16)
	w.juneSaid("the tide turns at seven tonight")
	w.show("the tide turns at seven", "", time.Now())
	w.heard()
	w.show("", "late words of the reported sentence", time.Now())
	w.add(loudChunk())
	w.show("something else entirely", "", time.Now())
	if len(out) != 1 || (<-out).Text != "something else entirely" {
		t.Fatal("want only the owner's new words")
	}
}

// loudChunk is 100 ms of audio at a level that counts as speech.
func loudChunk() []byte {
	pcm := make([]byte, 4800)
	for i := 1; i < len(pcm); i += 2 {
		pcm[i] = 0x20
	}
	return pcm
}
