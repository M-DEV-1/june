package agent

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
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
	calls := 0
	w.onWords = func() { calls++ }
	now := time.Now()
	w.juneSaid("the tide turns at seven tonight")
	w.show("the tide turns at seven", "", now)
	w.show("", "the tide turns at seven tonight", now)
	w.show("hello there", "", now)
	w.show("hello there how", "", now)
	w.heard()
	w.add(make([]byte, 4800))
	w.show("hello there how are", "", now)
	w.show("", "hello there how are you", now)
	w.show("something else", "", now)
	w.show("", "something else entirely", now)
	var got []string
	for len(out) > 0 {
		got = append(got, (<-out).Text)
	}
	want := []string{"hello there", "hello there how", "something else", "something else entirely"}
	if !slices.Equal(got, want) || calls != 2 {
		t.Fatalf("shown %q with %d calls, want %q with 2", got, calls, want)
	}
}

func TestLiveWordsCallsOnceForASentenceThatArrivesFinished(t *testing.T) {
	w, _ := testWords("", 4)
	calls := 0
	w.onWords = func() { calls++ }
	now := time.Now()
	w.show("", "stop for a second", now)
	w.show("and", "", now)
	w.show("", "and listen", now)
	if calls != 2 {
		t.Fatalf("%d calls for 2 sentences", calls)
	}
}

// The transcriber can hear June's own voice right at first and wrong at the end.
func TestLiveWordsAMisheardEndOfAnEchoStopsNothing(t *testing.T) {
	w, _ := testWords("", 4)
	calls := 0
	w.onWords = func() { calls++ }
	now := time.Now()
	w.june = juneUtterance{text: "No problem at all", end: now}
	w.show("no problem", "", now)
	w.show("", "know the problem tall", now)
	if calls != 0 {
		t.Error("June's own voice counted as theirs")
	}
	w.show("", "hold on", now)
	if calls != 1 {
		t.Error("their next sentence did not count")
	}
}

func TestLiveWordsCountsOpenedConnectionsAndGivesUp(t *testing.T) {
	up := websocket.Upgrader{}
	var dials atomic.Int32
	for _, opens := range []bool{false, true} {
		dials.Store(0)
		srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			dials.Add(1)
			if !opens {
				http.Error(rw, "no", http.StatusServiceUnavailable)
				return
			}
			if ws, err := up.Upgrade(rw, r, nil); err == nil {
				ws.ReadMessage()
				ws.WriteMessage(websocket.TextMessage, []byte(`{"setupComplete":{}}`))
				ws.Close()
			}
		}))
		w, _ := testWords("ws"+strings.TrimPrefix(srv.URL, "http"), 1)
		var counted atomic.Int32
		w.allow = func() error { counted.Add(1); return nil }
		ctx, cancel := context.WithCancel(context.Background())
		w.start(ctx)
		for end := time.Now().Add(5 * time.Second); dials.Load() < wordsMaxFailures && time.Now().Before(end); {
			time.Sleep(5 * time.Millisecond)
		}
		// Long enough for a try too many to show.
		time.Sleep(200 * time.Millisecond)
		cancel()
		srv.Close()
		want := int32(0)
		if opens {
			want = wordsMaxFailures
		}
		if dials.Load() != wordsMaxFailures || counted.Load() != want {
			t.Fatalf("opens=%v: %d tries, %d counted, want %d and %d", opens, dials.Load(), counted.Load(), wordsMaxFailures, want)
		}
	}
}
