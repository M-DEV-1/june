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

	// wordsMaxFailures is how many connections in a row may fail or drop within a minute before the talk goes on without live words.
	wordsMaxFailures = 4
)

// liveWords runs a second model beside a voice session that only shows the owner's words as they speak. The voice model's own transcript stays what is saved and acted on.
type liveWords struct {
	url, key string
	allow    func() error
	out      chan<- ResponseChunk
	queue    chan []byte
	once     sync.Once
	retry    time.Duration
	// onWords is called once per sentence, at the first words of it that are not June's own, partial or final.
	onWords func()

	mu sync.Mutex
	// done is the finished sentences the voice model has not reported yet, and at when words last came.
	done string
	at   time.Time
	// open is true while a sentence has had partials and no final, skip while that sentence is one the voice model has already reported, and told once onWords was called for it.
	open, skip, told bool
	// echo is true once words of the open sentence were June's own, whose final can be misheard.
	echo bool
	june juneUtterance
}

// ShowLiveWords makes the next voice talk send the owner's words as they are spoken, as ResponseChunk{Partial: true}.
func (a *Agent) ShowLiveWords() {
	a.words = &liveWords{url: transcribeURL, key: a.apiKey, allow: func() error { return a.allowGemini(transcribeModel) }, out: a.TextResponseChan, queue: make(chan []byte, wordsQueue), retry: time.Second, onWords: func() {
		if a.cutIn.heard(time.Now()) {
			slog.Info("barge-in confirmed by the first words")
			a.speaker.Flush()
		}
	}}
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
	select {
	case w.queue <- pcm:
	default:
	}
}

// heard forgets the words shown so far, since the voice model has reported them, and drops the rest of a sentence still open here.
func (w *liveWords) heard() {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.done, w.skip, w.told = "", w.open, false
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
	delay, failures := w.retry, 0
	for ctx.Err() == nil {
		started := time.Now()
		err := w.session(ctx)
		if ctx.Err() != nil {
			return
		}
		if time.Since(started) >= time.Minute {
			delay, failures = w.retry, 0
		}
		failures++
		if failures == 1 {
			slog.Warn("live words stopped, the talk goes on without them", "error", err)
		}
		// After too many in a row there is no more trying, only dropping the audio until the talk ends.
		var wait <-chan time.Time
		if failures < wordsMaxFailures {
			wait = time.After(delay)
		}
		for waiting := true; waiting; {
			select {
			case <-ctx.Done():
				return
			case <-w.queue:
			case <-wait:
				waiting = false
			}
		}
		delay = min(2*delay, wordsMaxRetry)
	}
}

// session holds one transcriber connection until it fails or ctx ends. Output: why it ended.
func (w *liveWords) session(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ws, _, err := websocket.DefaultDialer.DialContext(ctx, w.url, http.Header{"x-goog-api-key": {w.key}})
	if err != nil {
		return err
	}
	defer ws.Close()
	context.AfterFunc(ctx, func() { ws.Close() })
	setup := map[string]any{"model": "models/" + transcribeModel, "generationConfig": map[string]any{"responseModalities": []string{"TEXT"}}, "inputAudioTranscription": map[string]any{}}
	if err := ws.WriteJSON(map[string]any{"setup": setup}); err != nil {
		return err
	}
	ws.SetReadDeadline(time.Now().Add(10 * time.Second))
	if _, _, err := ws.ReadMessage(); err != nil {
		return err
	}
	ws.SetReadDeadline(time.Time{})
	// A Live session is one request against the day's allowance, like the voice session's, counted once it has opened.
	if err := w.allow(); err != nil {
		return err
	}
	w.mu.Lock()
	w.open, w.skip, w.told = false, false, false
	w.mu.Unlock()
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
			return err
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
	if w.take(interim, final, now) && w.onWords != nil {
		w.onWords()
	}
}

// take does show's work under the lock. Output: whether these are the first words of a sentence that are the owner's.
func (w *liveWords) take(interim, final string, now time.Time) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if now.Sub(w.at) > wordsStale {
		w.done, w.open, w.skip, w.told, w.echo = "", false, false, false, false
	}
	w.at = now
	skip := w.skip
	// A final ends the sentence whose partials came before it.
	w.open = final == ""
	if !w.open {
		w.skip = false
	}
	latest, echo := final+interim, w.echo
	june := matchesRecentJuneSpeech([]juneUtterance{w.june}, latest, now)
	w.echo = w.open && (echo || june)
	if skip || june {
		return false
	}
	text := strings.TrimSpace(w.done + " " + latest)
	first := !w.told && (w.open || !echo)
	w.told = w.open
	if !w.open {
		w.done = text
	}
	select {
	case w.out <- ResponseChunk{Text: text, Sender: SenderYou, Partial: true}:
	default:
	}
	return first
}
