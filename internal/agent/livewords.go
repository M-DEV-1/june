package agent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"june/internal/audio"

	"github.com/gorilla/websocket"
)

const (
	// transcribeModel is the Live model that sends the words of a sentence while it is still being spoken.
	transcribeModel = "gemini-transcribe-live-1"
	transcribeURL   = "wss://generativelanguage.googleapis.com/ws/google.ai.generativelanguage.v1alpha.GenerativeService.BidiGenerateContent"

	// wordsQueue is how many microphone chunks may wait for the transcriber before new ones are dropped.
	wordsQueue = 50

	// wordsStale is how long after its last words a sentence the voice model never reported is forgotten.
	wordsStale = 6 * time.Second

	// wordsMaxRetry is the longest wait between two tries to reach the transcriber.
	wordsMaxRetry = time.Minute
)

// liveWords runs a second model beside a voice session that only shows the owner's words as they speak. The voice model's own transcript stays what is saved and acted on.
type liveWords struct {
	url, key string
	allow    func() error
	out      chan<- ResponseChunk
	queue    chan []byte
	once     sync.Once
	retry    time.Duration

	mu sync.Mutex
	// done is the finished sentences the voice model has not reported yet, and at when words last came.
	done string
	at   time.Time
	// reported is true from the voice model's report until the owner makes a sound again, so late words of the same sentence are not shown twice.
	reported bool
	june     juneUtterance
}

// ShowLiveWords makes the next voice talk send the owner's words as they are spoken, as ResponseChunk{Partial: true}.
func (a *Agent) ShowLiveWords() {
	a.words = &liveWords{url: transcribeURL, key: a.apiKey, allow: func() error { return a.allowGemini(transcribeModel) }, out: a.TextResponseChan, queue: make(chan []byte, wordsQueue), retry: time.Second}
}

// start runs the transcriber until ctx, the talk's, ends. Later calls and a nil receiver do nothing.
func (w *liveWords) start(ctx context.Context) {
	if w != nil {
		w.once.Do(func() { go w.run(ctx) })
	}
}

// add queues one chunk of 24 kHz 16-bit microphone audio, or drops it when the transcriber is behind.
func (w *liveWords) add(pcm []byte) {
	if w == nil {
		return
	}
	if audio.PCMLevel(pcm) >= SpeechLevel {
		w.mu.Lock()
		w.reported = false
		w.mu.Unlock()
	}
	select {
	case w.queue <- pcm:
	default:
	}
}

// heard forgets the words shown so far, since the voice model has reported them.
func (w *liveWords) heard() {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.done, w.reported = "", true
}

// juneSaid keeps what June is saying, so her own voice coming back through the microphone is not shown as the owner's words.
func (w *liveWords) juneSaid(text string) {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.june = juneUtterance{text: text, end: time.Now()}
}

func (w *liveWords) run(ctx context.Context) {
	defer func() {
		for len(w.queue) > 0 {
			<-w.queue
		}
	}()
	delay, failing := w.retry, false
	for ctx.Err() == nil {
		started := time.Now()
		connected, err := w.session(ctx)
		if ctx.Err() != nil {
			return
		}
		if connected {
			failing = false
		}
		if time.Since(started) >= time.Minute {
			delay = w.retry
		}
		if !failing {
			slog.Warn("live words stopped, the talk goes on without them", "error", err)
			failing = true
		}
		for wait := time.After(delay); wait != nil; {
			select {
			case <-ctx.Done():
				return
			case <-w.queue:
			case <-wait:
				wait = nil
			}
		}
		delay = min(2*delay, wordsMaxRetry)
	}
}

// session holds one transcriber connection until it fails or ctx ends. Output: whether it got as far as being set up, and why it ended.
func (w *liveWords) session(ctx context.Context) (bool, error) {
	// A Live session is one request against the day's allowance, like the voice session's.
	if err := w.allow(); err != nil {
		return false, err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ws, _, err := websocket.DefaultDialer.DialContext(ctx, w.url, http.Header{"x-goog-api-key": {w.key}})
	if err != nil {
		return false, err
	}
	defer ws.Close()
	context.AfterFunc(ctx, func() { ws.Close() })
	setup := map[string]any{"model": "models/" + transcribeModel, "generationConfig": map[string]any{"responseModalities": []string{"TEXT"}}, "inputAudioTranscription": map[string]any{}}
	if err := ws.WriteJSON(map[string]any{"setup": setup}); err != nil {
		return false, err
	}
	ws.SetReadDeadline(time.Now().Add(10 * time.Second))
	if _, _, err := ws.ReadMessage(); err != nil {
		return false, err
	}
	ws.SetReadDeadline(time.Time{})
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case pcm := <-w.queue:
				ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
				if ws.WriteJSON(map[string]any{"realtimeInput": map[string]any{"audio": map[string]any{"mimeType": "audio/pcm;rate=24000", "data": base64.StdEncoding.EncodeToString(pcm)}}}) != nil {
					ws.Close()
					return
				}
			}
		}
	}()
	for {
		_, b, err := ws.ReadMessage()
		if err != nil {
			return true, err
		}
		var msg struct {
			ServerContent struct {
				Interim struct{ Text string } `json:"interimInputTranscription"`
				Final   struct{ Text string } `json:"inputTranscription"`
			} `json:"serverContent"`
		}
		if json.Unmarshal(b, &msg) == nil {
			w.show(msg.ServerContent.Interim.Text, msg.ServerContent.Final.Text, time.Now())
		}
	}
}

// show sends on all the words not yet reported. Input: the sentence being spoken as heard so far, or the finished one, and now.
func (w *liveWords) show(interim, final string, now time.Time) {
	interim, final = strings.TrimSpace(interim), strings.TrimSpace(final)
	if interim == "" && final == "" {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if now.Sub(w.at) > wordsStale {
		w.done = ""
	}
	latest := final + interim
	if w.reported || matchesRecentJuneSpeech([]juneUtterance{w.june}, latest, now) {
		return
	}
	text := strings.TrimSpace(w.done + " " + latest)
	if final != "" {
		w.done = text
	}
	w.at = now
	select {
	case w.out <- ResponseChunk{Text: text, Sender: SenderYou, Partial: true}:
	default:
	}
}
