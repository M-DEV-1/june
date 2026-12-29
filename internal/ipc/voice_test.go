package ipc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"june/internal/agent"
	"june/internal/audio"
	"june/internal/db"
	"june/internal/db/dbtest"
)

// voiceFakeMic is a Microphone that hands out a channel nobody writes to and records that it was closed, so a test can assert Stop frees the real device without opening one. Its amplitude is settable under a mutex (sync/atomic has no Float64) so the level-ticker tests can drive what CurrentAmplitude reports without touching real hardware.
type voiceFakeMic struct {
	ch       chan []byte
	captured atomic.Bool
	closed   atomic.Bool
	ampMu    sync.Mutex
	amp      float64
	state    string
}

func (m *voiceFakeMic) MicState() string {
	m.ampMu.Lock()
	defer m.ampMu.Unlock()
	return m.state
}
func (m *voiceFakeMic) setState(s string) {
	m.ampMu.Lock()
	m.state = s
	m.ampMu.Unlock()
}

func (m *voiceFakeMic) StartCapture(ctx context.Context) (<-chan []byte, error) {
	m.captured.Store(true)
	return m.ch, nil
}
func (m *voiceFakeMic) CurrentAmplitude() float64 {
	m.ampMu.Lock()
	defer m.ampMu.Unlock()
	return m.amp
}
func (m *voiceFakeMic) setAmplitude(v float64) {
	m.ampMu.Lock()
	m.amp = v
	m.ampMu.Unlock()
}
func (m *voiceFakeMic) Close() error { m.closed.Store(true); return nil }

// voiceFakeSpeaker is a Speaker that discards audio and records that it was closed. Its amplitude is settable the same way voiceFakeMic's is.
type voiceFakeSpeaker struct {
	closed atomic.Bool
	ampMu  sync.Mutex
	amp    float64
}

func (s *voiceFakeSpeaker) Play(pcm []byte) error { return nil }
func (s *voiceFakeSpeaker) Flush()                {}
func (s *voiceFakeSpeaker) Hold(time.Duration)    {}
func (s *voiceFakeSpeaker) CurrentAmplitude() float64 {
	s.ampMu.Lock()
	defer s.ampMu.Unlock()
	return s.amp
}
func (s *voiceFakeSpeaker) setAmplitude(v float64) {
	s.ampMu.Lock()
	s.amp = v
	s.ampMu.Unlock()
}
func (s *voiceFakeSpeaker) Close() error { s.closed.Store(true); return nil }

// voiceFakeRunner is a voiceRunner that never dials anything: Run blocks until its context is cancelled, and the test drives the session's observable behaviour by writing to the same channels a real agent writes to.
type voiceFakeRunner struct {
	hushed  atomic.Bool
	text    chan agent.ResponseChunk
	tools   chan agent.ToolActivity
	running chan struct{}
	ended   chan struct{}

	// usage is what the fake reports for the turn that just finished, standing in for what a real live session accumulated. Guarded because the test sets it while the session's own goroutine reads it.
	usageMu sync.Mutex
	usage   agent.TokenUsage
}

func (r *voiceFakeRunner) Hushed() bool { return r.hushed.Load() }

func newVoiceFakeRunner() *voiceFakeRunner {
	return &voiceFakeRunner{
		text:    make(chan agent.ResponseChunk, 16),
		tools:   make(chan agent.ToolActivity, 16),
		running: make(chan struct{}, 1),
		ended:   make(chan struct{}, 1),
	}
}

func (f *voiceFakeRunner) Run(ctx context.Context, mic <-chan []byte, opened func()) error {
	f.running <- struct{}{}
	<-ctx.Done()
	f.ended <- struct{}{}
	return ctx.Err()
}
func (f *voiceFakeRunner) Text() <-chan agent.ResponseChunk { return f.text }
func (f *voiceFakeRunner) Tools() <-chan agent.ToolActivity { return f.tools }
func (f *voiceFakeRunner) Usage() agent.TokenUsage {
	f.usageMu.Lock()
	defer f.usageMu.Unlock()
	return f.usage
}

// voiceFailingRunner is a voiceRunner whose Run always fails immediately, standing in for a session that can never connect — a missing or expired API key, say — so dial's backoff-and-give-up behaviour can be tested without waiting out a real Gemini dial on every attempt.
type voiceFailingRunner struct {
	err   error
	calls atomic.Int64
	// goAways is how many runs end on the server's GoAway before err takes over.
	goAways int64
}

func (f *voiceFailingRunner) Run(ctx context.Context, mic <-chan []byte, opened func()) error {
	if f.calls.Add(1) <= f.goAways {
		return agent.ErrGoAway
	}
	return f.err
}
func (f *voiceFailingRunner) Text() <-chan agent.ResponseChunk { return make(chan agent.ResponseChunk) }
func (f *voiceFailingRunner) Tools() <-chan agent.ToolActivity { return make(chan agent.ToolActivity) }
func (f *voiceFailingRunner) Usage() agent.TokenUsage          { return agent.TokenUsage{} }
func (f *voiceFailingRunner) Hushed() bool                     { return false }

// newVoiceServer wires a Server with only the routes a voice test needs — /events plus the three voice routes, under the same names cmd/daemon.go gives them — and a VoiceSession whose audio and agent are the fakes above.
func newVoiceServer(t *testing.T) (*httptest.Server, *VoiceSession, *voiceFakeMic, *voiceFakeSpeaker, *voiceFakeRunner) {
	t.Helper()
	return newVoiceServerStore(t, nil)
}

// newVoiceServerStore is newVoiceServer with a store behind the session, for the tests that read what a finished turn filed. Input: the store, or nil for the sessions that write nothing. Output: the same server, session, audio fakes and runner newVoiceServer returns.
func newVoiceServerStore(t *testing.T, store *db.Store) (*httptest.Server, *VoiceSession, *voiceFakeMic, *voiceFakeSpeaker, *voiceFakeRunner) {
	t.Helper()
	mic := &voiceFakeMic{ch: make(chan []byte)}
	spk := &voiceFakeSpeaker{}
	run := newVoiceFakeRunner()

	s := New(nil, store, nil, nil)
	v := NewVoice(s, store, "", nil)
	v.open = func() (audio.Microphone, audio.Speaker, voiceRunner, error) {
		return mic, spk, run, nil
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/events", s.Events)
	mux.HandleFunc("/voice/start", v.Start)
	mux.HandleFunc("/voice/stop", v.Stop)
	mux.HandleFunc("/voice/status", v.Status)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, v, mic, spk, run
}

func voicePost(t *testing.T, srv *httptest.Server, path string) *http.Response {
	t.Helper()
	resp, err := http.Post(srv.URL+path, "application/json", nil)
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}
	return resp
}

// voiceStatus reads GET /voice/status and returns the decoded body.
func voiceStatus(t *testing.T, srv *httptest.Server) (active bool, id, state string) {
	t.Helper()
	resp, err := http.Get(srv.URL + "/voice/status")
	if err != nil {
		t.Fatalf("GET /voice/status: %v", err)
	}
	defer resp.Body.Close()
	var body struct {
		Active bool   `json:"active"`
		ID     string `json:"id"`
		State  string `json:"state"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	return body.Active, body.ID, body.State
}

// waitState polls /voice/status until it reports want, so a test never races the goroutine that reads the agent's channels.
func waitState(t *testing.T, srv *httptest.Server, want string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, _, state := voiceStatus(t, srv); state == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	_, _, state := voiceStatus(t, srv)
	t.Fatalf("state = %q, want %q", state, want)
}

func TestVoiceStart_ReturnsIDAndGoesActive(t *testing.T) {
	srv, _, mic, _, run := newVoiceServer(t)

	resp := voicePost(t, srv, "/voice/start")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusAccepted)
	}
	var body struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode start: %v", err)
	}
	if body.ID == "" {
		t.Fatalf("expected a non-empty session id")
	}

	select {
	case <-run.running:
	case <-time.After(2 * time.Second):
		t.Fatalf("the session never started running")
	}
	if !mic.captured.Load() {
		t.Fatalf("expected the mic to be capturing")
	}

	active, id, state := voiceStatus(t, srv)
	if !active || id != body.ID || state != "listening" {
		t.Fatalf("status = %v/%q/%q, want true/%q/listening", active, id, state, body.ID)
	}
}

// voiceSlowRunner ends only when it is let go, long after it was cancelled.
type voiceSlowRunner struct {
	*voiceFakeRunner
	letGo chan struct{}
}

func (f *voiceSlowRunner) Run(ctx context.Context, mic <-chan []byte, opened func()) error {
	opened()
	close(f.running)
	<-f.letGo
	return ctx.Err()
}

func TestVoiceStop_ClosesTheMicBeforeASlowRunEnds(t *testing.T) {
	srv, v, mic, spk, fake := newVoiceServer(t)
	run := &voiceSlowRunner{fake, make(chan struct{})}
	v.open = func() (audio.Microphone, audio.Speaker, voiceRunner, error) { return mic, spk, run, nil }
	voicePost(t, srv, "/voice/start").Body.Close()
	<-run.running

	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		v.end()
	}()
	for deadline := time.Now().Add(time.Second); !mic.closed.Load(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Error("the microphone stayed open while the run was ending")
			break
		}
	}
	select {
	case <-stopped:
		t.Error("the stop did not wait for the run")
	default:
	}
	close(run.letGo)
	<-stopped
}

func TestVoiceStop_EndsTheRunAndFreesTheAudio(t *testing.T) {
	srv, _, mic, spk, run := newVoiceServer(t)

	start := voicePost(t, srv, "/voice/start")
	start.Body.Close()
	<-run.running

	stop := voicePost(t, srv, "/voice/stop")
	defer stop.Body.Close()
	if stop.StatusCode != http.StatusOK {
		t.Fatalf("stop status = %d, want %d", stop.StatusCode, http.StatusOK)
	}

	select {
	case <-run.ended:
	case <-time.After(2 * time.Second):
		t.Fatalf("the run never ended")
	}
	if !mic.closed.Load() || !spk.closed.Load() {
		t.Fatalf("mic closed = %v, speaker closed = %v, want both true", mic.closed.Load(), spk.closed.Load())
	}

	active, id, state := voiceStatus(t, srv)
	if active || id != "" || state != "idle" {
		t.Fatalf("status after stop = %v/%q/%q, want false//idle", active, id, state)
	}

	// A second start is allowed once the first has stopped.
	again := voicePost(t, srv, "/voice/start")
	defer again.Body.Close()
	if again.StatusCode != http.StatusAccepted {
		t.Fatalf("restart status = %d, want %d", again.StatusCode, http.StatusAccepted)
	}
}

func TestVoiceEvents_HeardSaidAndStateReachASubscriber(t *testing.T) {
	srv, _, _, _, run := newVoiceServer(t)

	events, closeSSE := readSSE(t, srv)
	defer closeSSE()

	start := voicePost(t, srv, "/voice/start")
	var body struct {
		ID string `json:"id"`
	}
	json.NewDecoder(start.Body).Decode(&body)
	start.Body.Close()
	<-run.running

	run.text <- agent.ResponseChunk{Text: "what was I doing", Sender: agent.SenderYou}
	run.text <- agent.ResponseChunk{Text: "the API doc"}

	want := []struct{ typ, text string }{
		{"state", "listening"},
		{"line", lineConnecting},
		{"heard", "what was I doing"},
		{"state", "speaking"},
		{"said", "the API doc"},
	}
	for _, w := range want {
		ev := mustEvent(t, events)
		// Level readings run on their own 50 ms clock beside these events, so one can land anywhere in the sequence.
		for ev.Type == "level" {
			ev = mustEvent(t, events)
		}
		if ev.Type != w.typ || ev.Text != w.text {
			t.Fatalf("event = %q/%q, want %q/%q", ev.Type, ev.Text, w.typ, w.text)
		}
		if ev.ID != body.ID {
			t.Fatalf("event id = %q, want %q", ev.ID, body.ID)
		}
	}
}

// TestVoiceSaid_SpacesOneReplyFromTheNext verifies the first piece of a reply that follows another carries the space between them, after a finished turn or a cut one, while pieces of one reply are passed on as they come.
func TestVoiceSaid_SpacesOneReplyFromTheNext(t *testing.T) {
	srv, _, _, _, run := newVoiceServer(t)
	events, closeSSE := readSSE(t, srv)
	defer closeSSE()
	voicePost(t, srv, "/voice/start").Body.Close()
	<-run.running

	run.text <- agent.ResponseChunk{Text: "Good"}
	run.text <- agent.ResponseChunk{Text: "bye then."}
	run.text <- agent.ResponseChunk{TurnBoundary: true}
	run.text <- agent.ResponseChunk{Text: "Right, you"}
	run.text <- agent.ResponseChunk{Text: "[connection lost]", Sender: agent.SenderSystem}
	run.text <- agent.ResponseChunk{Text: "Hello there."}

	want := "Goodbye then. Right, you Hello there."
	said := ""
	for len(said) < len(want)-2 {
		if ev := mustEvent(t, events); ev.Type == "said" {
			said += ev.Text
		}
	}
	if said != want {
		t.Errorf("said = %q, want %q", said, want)
	}
	voicePost(t, srv, "/voice/stop").Body.Close()
}

// TestVoiceSession_FilesWhatWasSaidAsVoiceTurns verifies a session's speech lands in one conversation as voice turns: each side's pieces joined into one turn, a turn filed when the other side starts or the turn ends, and whatever is still held filed when the session stops.
func TestVoiceSession_FilesWhatWasSaidAsVoiceTurns(t *testing.T) {
	store := dbtest.Open(t)
	srv, _, _, _, run := newVoiceServerStore(t, store)

	events, closeSSE := readSSE(t, srv)
	defer closeSSE()
	voicePost(t, srv, "/voice/start").Body.Close()
	<-run.running

	run.text <- agent.ResponseChunk{Text: "what was", Sender: agent.SenderYou}
	run.text <- agent.ResponseChunk{Text: "I doing", Sender: agent.SenderYou}
	run.text <- agent.ResponseChunk{Text: "The API"}
	run.text <- agent.ResponseChunk{Text: " doc."}
	run.text <- agent.ResponseChunk{TurnBoundary: true}
	run.text <- agent.ResponseChunk{Text: "thanks", Sender: agent.SenderYou}
	// Stopping before the session has read the last piece would drop it, so wait for it to be broadcast.
	for ev := mustEvent(t, events); ev.Type != "heard" || ev.Text != "thanks"; ev = mustEvent(t, events) {
	}
	voicePost(t, srv, "/voice/stop").Body.Close()

	want := []struct{ role, text string }{{"you", "what was I doing"}, {"june", "The API doc."}, {"you", "thanks"}}
	var turns []db.Turn
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		convs, err := store.ListConversations(context.Background(), 10)
		if err == nil && len(convs) == 1 {
			turns, _ = store.ConversationTurns(context.Background(), convs[0].ID)
			if len(turns) == len(want) {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(turns) != len(want) {
		t.Fatalf("filed %d turns, want %d: %+v", len(turns), len(want), turns)
	}
	for i, w := range want {
		if turns[i].Role != w.role || turns[i].Text != w.text || turns[i].Kind != "voice" {
			t.Errorf("turn %d = %s/%q/%s, want %s/%q/voice", i, turns[i].Role, turns[i].Text, turns[i].Kind, w.role, w.text)
		}
	}
}

// TestVoiceState_FollowsTheSpeakerAfterTheTurnEnds verifies the session stays "speaking" while a finished turn is still being played, through a short pause in it, and is "listening" once the speaker is silent, while the turn itself is filed at once.
func TestVoiceState_FollowsTheSpeakerAfterTheTurnEnds(t *testing.T) {
	store := dbtest.Open(t)
	srv, _, _, spk, run := newVoiceServerStore(t, store)
	voicePost(t, srv, "/voice/start").Body.Close()
	<-run.running

	stillSpeaking := func(during string, wait time.Duration) {
		t.Helper()
		for end := time.Now().Add(wait); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			if _, _, state := voiceStatus(t, srv); state != "speaking" {
				t.Fatalf("state = %q during %s, want speaking", state, during)
			}
		}
	}
	spk.setAmplitude(0.4)
	run.text <- agent.ResponseChunk{Text: "A long answer."}
	waitState(t, srv, "speaking")
	run.text <- agent.ResponseChunk{TurnBoundary: true}
	stillSpeaking("playback", voiceQuietAfter+200*time.Millisecond)
	convs, err := store.ListConversations(context.Background(), 10)
	if err != nil || len(convs) != 1 {
		t.Fatalf("%d conversations filed while the answer was still playing, want 1 (error %v)", len(convs), err)
	}
	spk.setAmplitude(0)
	stillSpeaking("a pause", voiceQuietAfter/3)
	spk.setAmplitude(0.4)
	stillSpeaking("the rest of the answer", voiceQuietAfter)
	spk.setAmplitude(0)
	waitState(t, srv, "listening")
	voicePost(t, srv, "/voice/stop").Body.Close()
}

// TestVoiceState_SpeakingWhileHeardDuringATool verifies a tool June calls while her voice is still playing shows as thinking only once she has fallen silent.
func TestVoiceState_SpeakingWhileHeardDuringATool(t *testing.T) {
	srv, _, _, spk, run := newVoiceServer(t)
	voicePost(t, srv, "/voice/start").Body.Close()
	<-run.running

	spk.setAmplitude(0.4)
	run.text <- agent.ResponseChunk{Text: "Let me look."}
	waitState(t, srv, "speaking")
	run.tools <- agent.ToolActivity{Name: "query_memory", Phase: agent.ToolStarted}
	for end := time.Now().Add(voiceQuietAfter); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if _, _, state := voiceStatus(t, srv); state != "speaking" {
			t.Fatalf("state = %q while June is heard, want speaking", state)
		}
	}
	spk.setAmplitude(0)
	waitState(t, srv, "thinking")
	voicePost(t, srv, "/voice/stop").Body.Close()
}

// TestVoiceHeard_StopEndsTheSession covers the spoken way out: the window can be hidden while a session runs, so "stop" has to end it from the daemon's side rather than from a key the hidden window never sees.
func TestVoiceHeard_StopEndsTheSession(t *testing.T) {
	for _, said := range []string{"stop", "Stop.", "June, stop!", "June STOP"} {
		t.Run(said, func(t *testing.T) {
			srv, _, mic, spk, run := newVoiceServer(t)

			start := voicePost(t, srv, "/voice/start")
			start.Body.Close()
			<-run.running

			run.text <- agent.ResponseChunk{Text: said, Sender: agent.SenderYou}

			select {
			case <-run.ended:
			case <-time.After(2 * time.Second):
				t.Fatalf("the run never ended")
			}
			waitState(t, srv, "idle")
			active, id, _ := voiceStatus(t, srv)
			if active || id != "" {
				t.Fatalf("status after %q = %v/%q, want false/empty", said, active, id)
			}
			if !mic.closed.Load() || !spk.closed.Load() {
				t.Fatalf("mic closed = %v, speaker closed = %v, want both true", mic.closed.Load(), spk.closed.Load())
			}
		})
	}
}

// TestVoiceDial_JuneEndingTheConversationEndsTheSession verifies a run that returns nil is not redialed: the microphone and the speaker are released and the session goes idle.
func TestVoiceDial_JuneEndingTheConversationEndsTheSession(t *testing.T) {
	srv, v, mic, spk, _ := newVoiceServer(t)
	run := &voiceFailingRunner{}
	v.open = func() (audio.Microphone, audio.Speaker, voiceRunner, error) { return mic, spk, run, nil }

	events, closeSSE := readSSE(t, srv)
	defer closeSSE()
	voicePost(t, srv, "/voice/start").Body.Close()
	for ev := mustEvent(t, events); ev.Type != "state" || ev.Text != "idle"; ev = mustEvent(t, events) {
	}

	if active, _, _ := voiceStatus(t, srv); active || !mic.closed.Load() || !spk.closed.Load() {
		t.Errorf("active = %v, mic closed = %v, speaker closed = %v, want false/true/true", active, mic.closed.Load(), spk.closed.Load())
	}
	if n := run.calls.Load(); n != 1 {
		t.Errorf("Run was called %d times, want once", n)
	}
}

// TestVoiceDial_GivesUpAfterConsecutiveFailures covers the other half of the same defect: a run that fails every single time, such as a missing or expired API key, must not be redialed forever. Once it has failed voiceMaxConsecutiveFailures times in a row, dial must stop retrying and tear the session down itself — releasing the microphone and the speaker and going idle — since nobody is going to call stop on a session they don't know is stuck.
func TestVoiceDial_GivesUpAfterConsecutiveFailures(t *testing.T) {
	refused := errors.New("dial gemini: 401 Unauthorized")
	t.Run("key", func(t *testing.T) { givesUp(t, refused, 5, AskSentence(refused)) })
	t.Run("limit", func(t *testing.T) {
		givesUp(t, errors.New("close 1011: You exceeded your current quota"), voiceMaxQuotaFailures, voiceQuotaSentence)
	})
}

// givesUp runs a talk whose every connection fails with err, and checks it ends after tries of them and says says.
func givesUp(t *testing.T, err error, tries int, says string) {
	t.Helper()
	origDelay, origMax, origAttempts := voiceReconnectDelay, voiceMaxReconnectDelay, voiceMaxConsecutiveFailures
	voiceReconnectDelay = time.Millisecond
	voiceMaxReconnectDelay = 2 * time.Millisecond
	voiceMaxConsecutiveFailures = 5
	t.Cleanup(func() {
		voiceReconnectDelay, voiceMaxReconnectDelay, voiceMaxConsecutiveFailures = origDelay, origMax, origAttempts
	})

	mic := &voiceFakeMic{ch: make(chan []byte)}
	spk := &voiceFakeSpeaker{}
	run := &voiceFailingRunner{err: err}

	s := New(nil, nil, nil, nil)
	v := NewVoice(s, nil, "", nil)
	v.open = func() (audio.Microphone, audio.Speaker, voiceRunner, error) {
		return mic, spk, run, nil
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/events", s.Events)
	mux.HandleFunc("/voice/start", v.Start)
	mux.HandleFunc("/voice/status", v.Status)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	events, closeSSE := readSSE(t, srv)
	defer closeSSE()

	start := voicePost(t, srv, "/voice/start")
	start.Body.Close()

	waitState(t, srv, "idle")

	// The idle event that ends the session carries why it ended, since the window otherwise just sees the session vanish.
	idle := mustEvent(t, events)
	for idle.Type != "state" || idle.Text != "idle" {
		idle = mustEvent(t, events)
	}
	if idle.Detail != says {
		t.Errorf("idle event detail = %q, want %q", idle.Detail, says)
	}

	if n := run.calls.Load(); n != int64(tries) {
		t.Fatalf("Run was called %d times before giving up, want %d", n, tries)
	}
	if !mic.closed.Load() || !spk.closed.Load() {
		t.Fatalf("mic closed = %v, speaker closed = %v, want both true once the session gives up", mic.closed.Load(), spk.closed.Load())
	}
	active, id, _ := voiceStatus(t, srv)
	if active || id != "" {
		t.Fatalf("status after giving up = %v/%q, want inactive with no id", active, id)
	}
}

// voiceDroppingRunner is a voiceRunner whose first drops runs each last lived before ending in an error, and whose next run holds until cancelled, standing in for a conversation that keeps working and is cut by the network now and then.
type voiceDroppingRunner struct {
	lived time.Duration
	drops int64
	calls atomic.Int64
}

func (f *voiceDroppingRunner) Run(ctx context.Context, mic <-chan []byte, opened func()) error {
	if f.calls.Add(1) > f.drops {
		<-ctx.Done()
		return ctx.Err()
	}
	select {
	case <-time.After(f.lived):
		return errors.New("read: connection reset by peer")
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (f *voiceDroppingRunner) Text() <-chan agent.ResponseChunk {
	return make(chan agent.ResponseChunk)
}
func (f *voiceDroppingRunner) Tools() <-chan agent.ToolActivity { return make(chan agent.ToolActivity) }
func (f *voiceDroppingRunner) Usage() agent.TokenUsage          { return agent.TokenUsage{} }
func (f *voiceDroppingRunner) Hushed() bool                     { return false }

// TestVoiceDial_HealthyRunsThatDropAreNotConsecutiveFailures verifies a session whose runs each work for a while before dropping is never given up on, however many times it drops, while a run that dies at once still counts (see TestVoiceDial_GivesUpAfterConsecutiveFailures).
func TestVoiceDial_HealthyRunsThatDropAreNotConsecutiveFailures(t *testing.T) {
	origDelay, origMax, origAttempts, origHealthy := voiceReconnectDelay, voiceMaxReconnectDelay, voiceMaxConsecutiveFailures, voiceHealthyRun
	voiceReconnectDelay = time.Millisecond
	voiceMaxReconnectDelay = 2 * time.Millisecond
	voiceMaxConsecutiveFailures = 2
	voiceHealthyRun = 20 * time.Millisecond
	t.Cleanup(func() {
		voiceReconnectDelay, voiceMaxReconnectDelay, voiceMaxConsecutiveFailures, voiceHealthyRun = origDelay, origMax, origAttempts, origHealthy
	})

	run := &voiceDroppingRunner{lived: 40 * time.Millisecond, drops: 5}
	s := New(nil, nil, nil, nil)
	v := NewVoice(s, nil, "", nil)
	v.open = func() (audio.Microphone, audio.Speaker, voiceRunner, error) {
		return &voiceFakeMic{ch: make(chan []byte)}, &voiceFakeSpeaker{}, run, nil
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/voice/start", v.Start)
	mux.HandleFunc("/voice/stop", v.Stop)
	mux.HandleFunc("/voice/status", v.Status)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	voicePost(t, srv, "/voice/start").Body.Close()
	deadline := time.Now().Add(3 * time.Second)
	for run.calls.Load() <= run.drops && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if n := run.calls.Load(); n <= run.drops {
		t.Fatalf("Run was called %d times, want more than the %d drops: the session was given up on", n, run.drops)
	}
	if active, _, _ := voiceStatus(t, srv); !active {
		t.Error("the session is no longer active after runs that each worked before dropping")
	}
	voicePost(t, srv, "/voice/stop").Body.Close()
}

// TestStart_DoesNotHoldTheLockAcrossOpeningHardware checks that Start releases the session mutex before it dials the microphone and the speaker, so GET /voice/status and POST /voice/stop keep answering while that hardware call is in flight — the same shape Dictation.Start already uses. Held across it, a slow (or wedged) device open blocks every other voice route for as long as the open takes.
func TestStart_DoesNotHoldTheLockAcrossOpeningHardware(t *testing.T) {
	srv, v, mic, spk, run := newVoiceServer(t)
	proceed := make(chan struct{})
	v.open = func() (audio.Microphone, audio.Speaker, voiceRunner, error) {
		<-proceed
		return mic, spk, run, nil
	}

	startErr := make(chan error, 1)
	go func() {
		resp, err := http.Post(srv.URL+"/voice/start", "application/json", nil)
		if err != nil {
			startErr <- err
			return
		}
		resp.Body.Close()
		startErr <- nil
	}()

	// Give Start a moment to reach the (currently blocked) hardware open before checking that status still answers.
	time.Sleep(50 * time.Millisecond)

	statusErr := make(chan error, 1)
	go func() {
		resp, err := http.Get(srv.URL + "/voice/status")
		if err == nil {
			resp.Body.Close()
		}
		statusErr <- err
	}()

	select {
	case err := <-statusErr:
		if err != nil {
			t.Fatalf("GET /voice/status: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("GET /voice/status blocked while /voice/start was still opening the microphone — Start must not hold the session lock across the hardware open")
	}

	close(proceed)
	if err := <-startErr; err != nil {
		t.Fatalf("POST /voice/start: %v", err)
	}
}

// levelDetail decodes a "level" event's Detail JSON, so a test can assert on the mic/speaker numbers rather than the raw string.
type levelDetail struct {
	Mic     float64 `json:"mic"`
	Speaker float64 `json:"speaker"`
}

// waitLevelEvent reads events off ch, skipping every type but "level", until one arrives or the wait times out. A running session interleaves "state" events with "level" ones, so a test wanting the latter cannot just take the next event off the stream.
func waitLevelEvent(t *testing.T, ch <-chan Event) (Event, levelDetail) {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatalf("event stream closed before a level event arrived")
			}
			if ev.Type != "level" {
				continue
			}
			var d levelDetail
			if err := json.Unmarshal([]byte(ev.Detail), &d); err != nil {
				t.Fatalf("level detail is not JSON: %v (%q)", err, ev.Detail)
			}
			return ev, d
		case <-deadline:
			t.Fatalf("timed out waiting for a level event")
		}
	}
}

// TestVoiceLevels_EmitsMicAndSpeakerAmplitude covers the shape the window's waveform needs: while a session runs, the mic's and the speaker's amplitude reach the stream as a "level" event carrying both, stamped with the session's own id like every other voice event.
func TestVoiceLevels_EmitsMicAndSpeakerAmplitude(t *testing.T) {
	srv, _, mic, spk, run := newVoiceServer(t)
	events, closeSSE := readSSE(t, srv)
	defer closeSSE()

	mic.setAmplitude(0.6)
	spk.setAmplitude(0.3)

	start := voicePost(t, srv, "/voice/start")
	var body struct {
		ID string `json:"id"`
	}
	json.NewDecoder(start.Body).Decode(&body)
	start.Body.Close()
	<-run.running

	ev, d := waitLevelEvent(t, events)
	if ev.ID != body.ID {
		t.Fatalf("level event id = %q, want %q", ev.ID, body.ID)
	}
	if math.Abs(d.Mic-0.6) > 1e-9 || math.Abs(d.Speaker-0.3) > 1e-9 {
		t.Fatalf("level = %+v, want mic=0.6 speaker=0.3", d)
	}
}

// A run that ended on the server's GoAway is not a failure: the session was closed on purpose so it could be resumed before the server's deadline (measured 2026-09-09, three GoAways in 25 minutes). It is redialed at once and does not count toward giving up, so a long conversation is never abandoned for having lasted.
func TestVoiceDial_AGoAwayRedialsAtOnceAndIsNotAFailure(t *testing.T) {
	origDelay, origMax, origAttempts := voiceReconnectDelay, voiceMaxReconnectDelay, voiceMaxConsecutiveFailures
	voiceReconnectDelay = 200 * time.Millisecond
	voiceMaxReconnectDelay = 400 * time.Millisecond
	voiceMaxConsecutiveFailures = 2
	t.Cleanup(func() {
		voiceReconnectDelay, voiceMaxReconnectDelay, voiceMaxConsecutiveFailures = origDelay, origMax, origAttempts
	})

	mic := &voiceFakeMic{ch: make(chan []byte)}
	spk := &voiceFakeSpeaker{}
	run := &voiceFailingRunner{goAways: 3, err: errors.New("dial gemini: 401 Unauthorized")}

	s := New(nil, nil, nil, nil)
	v := NewVoice(s, nil, "", nil)
	v.open = func() (audio.Microphone, audio.Speaker, voiceRunner, error) { return mic, spk, run, nil }

	mux := http.NewServeMux()
	mux.HandleFunc("/voice/start", v.Start)
	mux.HandleFunc("/voice/status", v.Status)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	started := time.Now()
	voicePost(t, srv, "/voice/start").Body.Close()
	waitState(t, srv, "idle")

	if n := run.calls.Load(); n != 5 {
		t.Fatalf("Run was called %d times, want 5: three GoAway redials that count for nothing, then two failures", n)
	}
	// Three GoAway redials at the ordinary delay would alone take 600ms plus backoff; at once they take almost nothing.
	if took := time.Since(started); took > 700*time.Millisecond {
		t.Errorf("the run took %v, want the GoAway redials not to wait out the backoff", took)
	}
}

// voiceDropOnCueRunner is a voiceFakeRunner whose run opens on a value from up and fails on one from drop.
type voiceDropOnCueRunner struct {
	*voiceFakeRunner
	up   chan struct{}
	drop chan error
}

func (f voiceDropOnCueRunner) Run(ctx context.Context, mic <-chan []byte, opened func()) error {
	for {
		select {
		case <-f.up:
			opened()
		case err := <-f.drop:
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// TestVoiceEvents_SayWhyNothingIsHeard verifies the window is told when the line opens, drops and comes back, when the microphone's state changes, and once when nothing has been heard for a while on an open line only.
func TestVoiceEvents_SayWhyNothingIsHeard(t *testing.T) {
	origDelay := voiceReconnectDelay
	voiceReconnectDelay = time.Millisecond
	t.Cleanup(func() { voiceReconnectDelay = origDelay })

	srv, v, mic, spk, fake := newVoiceServer(t)
	run := voiceDropOnCueRunner{fake, make(chan struct{}), make(chan error)}
	v.quietAfter = 200 * time.Millisecond
	v.open = func() (audio.Microphone, audio.Speaker, voiceRunner, error) { return mic, spk, run, nil }
	events, closeSSE := readSSE(t, srv)
	defer closeSSE()
	want := func(typ, text string) {
		t.Helper()
		for deadline := time.After(3 * time.Second); ; {
			select {
			case ev := <-events:
				if ev.Type != "line" && ev.Type != "mic" && ev.Type != "nothing_heard" {
					continue
				}
				if ev.Type != typ || ev.Text != text {
					t.Fatalf("event = %s %q, want %s %q", ev.Type, ev.Text, typ, text)
				}
				return
			case <-deadline:
				t.Fatalf("no %s %q event", typ, text)
			}
		}
	}

	sound := func() {
		mic.setAmplitude(agent.SpeechLevel * 2)
		time.Sleep(12 * levelTickInterval)
		mic.setAmplitude(0)
	}
	voicePost(t, srv, "/voice/start").Body.Close()
	want("line", lineConnecting)
	time.Sleep(2 * v.quietAfter)
	run.up <- struct{}{}
	want("line", lineOpen)
	sound()
	want("nothing_heard", "")
	mic.setState(audio.MicMuted)
	want("mic", audio.MicMuted)
	run.drop <- errors.New("connection reset by peer")
	want("line", lineReconnecting)
	run.up <- struct{}{}
	want("line", lineOpen)
	sound()
	want("nothing_heard", "")
	voicePost(t, srv, "/voice/stop").Body.Close()
}

// TestVoiceHearing_PartialsThenFinalFileOneLine verifies words still being spoken are shown and not stored, never read as sound without words, and cleared when no final sentence comes.
func TestVoiceHearing_PartialsThenFinalFileOneLine(t *testing.T) {
	store := dbtest.Open(t)
	srv, v, mic, _, run := newVoiceServerStore(t, store)
	v.quietAfter, v.hearingFor = 100*time.Millisecond, 300*time.Millisecond
	events, closeSSE := readSSE(t, srv)
	defer closeSSE()
	next := func() Event {
		t.Helper()
		for deadline := time.After(3 * time.Second); ; {
			select {
			case ev := <-events:
				if ev.Type == "hearing" || ev.Type == "heard" || ev.Type == "nothing_heard" {
					return ev
				}
			case <-deadline:
				t.Fatal("no event")
			}
		}
	}
	voicePost(t, srv, "/voice/start").Body.Close()
	<-run.running
	// Neither silence nor sound still coming in is told as sound without words, so the first event is the first words.
	time.Sleep(4 * v.quietAfter)
	mic.setAmplitude(agent.SpeechLevel * 2)
	time.Sleep(4 * v.quietAfter)
	words := ""
	for i := range 12 {
		words += fmt.Sprintf(" w%d", i)
		run.text <- agent.ResponseChunk{Text: words, Sender: agent.SenderYou, Partial: true}
		if ev := next(); ev.Type != "hearing" || ev.Text != words {
			t.Fatalf("event = %s %q, want hearing %q", ev.Type, ev.Text, words)
		}
		time.Sleep(60 * time.Millisecond)
	}
	mic.setAmplitude(0)
	run.text <- agent.ResponseChunk{Text: words, Sender: agent.SenderYou}
	if ev := next(); ev.Type != "heard" {
		t.Fatalf("event = %s %q, want heard", ev.Type, ev.Text)
	}
	run.text <- agent.ResponseChunk{Text: "lost", Sender: agent.SenderYou, Partial: true}
	next()
	if ev := next(); ev.Type != "hearing" || ev.Text != "" {
		t.Fatalf("event = %s %q, want an empty hearing", ev.Type, ev.Text)
	}
	voicePost(t, srv, "/voice/stop").Body.Close()
	var turns []db.Turn
	for deadline := time.Now().Add(3 * time.Second); len(turns) == 0 && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if convs, err := store.ListConversations(context.Background(), 10); err == nil && len(convs) == 1 {
			turns, _ = store.ConversationTurns(context.Background(), convs[0].ID)
		}
	}
	if len(turns) != 1 || turns[0].Text != strings.TrimSpace(words) {
		t.Fatalf("stored %+v, want one line %q", turns, words)
	}
}

// TestVoiceState_SaysHushedWhileJuneIsQuiet verifies the window is told June is hushed, and listening again after.
func TestVoiceState_SaysHushedWhileJuneIsQuiet(t *testing.T) {
	srv, _, _, _, run := newVoiceServer(t)
	events, closeSSE := readSSE(t, srv)
	defer closeSSE()
	want := func(state string) {
		t.Helper()
		for ev := mustEvent(t, events); ev.Type != "state" || ev.Text != state; ev = mustEvent(t, events) {
		}
	}
	voicePost(t, srv, "/voice/start").Body.Close()
	want("listening")
	run.hushed.Store(true)
	want("hushed")
	run.hushed.Store(false)
	want("listening")
	voicePost(t, srv, "/voice/stop").Body.Close()
}
