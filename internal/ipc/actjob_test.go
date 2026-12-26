package ipc

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"june/internal/act"
	"june/internal/actjob"
	"june/internal/agent"
	"june/internal/codejob"
	"june/internal/db/dbtest"
)

// jobExec answers every tool from a script, so the routes can be driven end to end without a screen.
type jobExec struct {
	mu   sync.Mutex
	hold chan struct{}
}

func (e *jobExec) ExecuteAskTool(ctx context.Context, name string, args map[string]any) string {
	e.mu.Lock()
	hold := e.hold
	e.mu.Unlock()
	if hold != nil && name != "observe_screen" {
		select {
		case <-hold:
		case <-ctx.Done():
			return "error: stopped"
		}
	}
	switch name {
	case "observe_screen":
		return "Brave · Netflix\n[1] push button \"Play\" (10,10)"
	case "wait_for":
		return act.WaitPassPrefix + `the title is "S16 E8"`
	}
	return "did " + name
}

// jobServer builds a Server with a job runner wired to its own event hub, and returns the routes, the runner and a reader of the events that went out.
func jobServer(t *testing.T, exec actjob.Executor, replies ...string) (*ActJobs, *actjob.Runner, func() []Event) {
	t.Helper()
	store := dbtest.Open(t)
	s := New(nil, store, nil, nil)

	var i int
	var mu sync.Mutex
	model := func(ctx context.Context, prompt string) (string, actjob.Usage, error) {
		mu.Lock()
		defer mu.Unlock()
		reply := replies[len(replies)-1]
		if i < len(replies) {
			reply = replies[i]
		}
		i++
		return reply, actjob.Usage{Model: "fake", Input: 500}, nil
	}
	runner := actjob.New(store, exec, map[string]actjob.Model{"fake": model}, "fake", ActEmitter(s))

	ch := s.hub.subscribe()
	var evMu sync.Mutex
	var events []Event
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ev := range ch {
			evMu.Lock()
			events = append(events, ev)
			evMu.Unlock()
		}
	}()
	t.Cleanup(func() { s.hub.unsubscribe(ch); <-done })

	return NewActJobs(runner), runner, func() []Event {
		evMu.Lock()
		defer evMu.Unlock()
		return append([]Event(nil), events...)
	}
}

// post drives one route through a mux with the same patterns the daemon registers, so the {id} path values resolve the way they do in production.
func post(t *testing.T, j *ActJobs, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /act", j.Start)
	mux.HandleFunc("GET /act/{id}", j.Get)
	mux.HandleFunc("POST /act/{id}/pause", j.Pause)
	mux.HandleFunc("POST /act/{id}/resume", j.Resume)
	JobRoutes(mux, func(h http.HandlerFunc) http.HandlerFunc { return h }, j, nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
	return w
}

// stepJSON is a decision in the shape the round prompt asks for.
const stepJSON = `{"plan":"press play","next":"click play","tool":"click","args":{"n":1},"expect":{"kind":"title_contains","value":"S16 E8"}}`

// TestActRoutes_StartThenReadThenFinish checks POST /act opens a job and answers with its id, that GET /act/{id} carries the whole record, and that the job's progress went out on the shared event stream as "act" events with the job's id and a readable line.
func TestActRoutes_StartThenReadThenFinish(t *testing.T) {
	j, runner, events := jobServer(t, &jobExec{}, stepJSON, `{"done":true,"say":"It is playing S16 E8."}`)

	w := post(t, j, "POST", "/act", `{"goal":"play S16 E8","window":"Brave"}`)
	if w.Code != http.StatusAccepted {
		t.Fatalf("POST /act = %d (%s), want 202", w.Code, w.Body.String())
	}
	var started struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &started); err != nil || started.ID == "" {
		t.Fatalf("POST /act body = %q, want an id", w.Body.String())
	}

	deadline := time.Now().Add(2 * time.Second)
	var job actjob.Job
	for time.Now().Before(deadline) {
		job, _ = runner.Job(context.Background(), started.ID)
		if job.State == actjob.Done {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	if job.State != actjob.Done {
		t.Fatalf("job state = %q, want done", job.State)
	}
	// The runner publishes the done state a moment before it emits the done event, so wait for the event too.
	for time.Now().Before(deadline) {
		if evs := events(); len(evs) > 0 && strings.Contains(evs[len(evs)-1].Detail, `"kind":"done"`) {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}

	got := post(t, j, "GET", "/act/"+started.ID, "")
	if got.Code != http.StatusOK {
		t.Fatalf("GET /act/{id} = %d, want 200", got.Code)
	}
	var read actjob.Job
	if err := json.Unmarshal(got.Body.Bytes(), &read); err != nil {
		t.Fatalf("GET /act/{id} body: %v", err)
	}
	if read.Goal != "play S16 E8" || read.Say == "" || len(read.Steps) != 1 || read.Spend.Rounds != 2 {
		t.Errorf("GET /act/{id} = %+v, want the goal, the closing words, the step and the spend", read)
	}

	if missing := post(t, j, "GET", "/act/act-404", ""); missing.Code != http.StatusNotFound {
		t.Errorf("GET an unknown job = %d, want 404", missing.Code)
	}

	var kinds []string
	for _, ev := range events() {
		if ev.Type != ActEventType {
			t.Fatalf("event type %q on the stream, want %q", ev.Type, ActEventType)
		}
		if ev.ID != started.ID {
			t.Errorf("event id %q, want the job's id %q", ev.ID, started.ID)
		}
		var parsed actjob.Event
		if err := json.Unmarshal([]byte(ev.Detail), &parsed); err != nil {
			t.Fatalf("event detail is not a job event: %v", err)
		}
		kinds = append(kinds, parsed.Kind)
	}
	if strings.Join(kinds, ",") != "started,plan,step,verified,done" {
		t.Fatalf("event kinds = %v, want started,plan,step,verified,done", kinds)
	}
	for _, ev := range events() {
		if ev.Text == "" {
			t.Errorf("an act event carried no line for the hover to show: %+v", ev)
		}
	}
}

// TestActRoutes_StopPauseResumeAndAnswer checks each control route reaches the runner, and that one addressed to a job that is not running is a 404 rather than a silent success.
func TestActRoutes_StopPauseResumeAndAnswer(t *testing.T) {
	exec := &jobExec{hold: make(chan struct{})}
	j, runner, _ := jobServer(t, exec, stepJSON, `{"done":true,"say":"done"}`)

	w := post(t, j, "POST", "/act", `{"goal":"play S16 E8"}`)
	var started struct {
		ID string `json:"id"`
	}
	json.Unmarshal(w.Body.Bytes(), &started)

	if got := post(t, j, "POST", "/act/"+started.ID+"/pause", ""); got.Code != http.StatusNoContent {
		t.Errorf("pause = %d (%s), want 204", got.Code, got.Body.String())
	}
	if got := post(t, j, "POST", "/act/"+started.ID+"/resume", ""); got.Code != http.StatusNoContent {
		t.Errorf("resume = %d (%s), want 204", got.Code, got.Body.String())
	}
	// The job is mid-step, not stuck on a question, so the answer is refused: buffering it would hand it to whatever the job asks next, about something else entirely.
	if got := post(t, j, "POST", "/jobs/"+started.ID+"/answer", `{"text":"it is under season 16"}`); got.Code != http.StatusNotFound {
		t.Errorf("answer to a job that asked nothing = %d (%s), want 404", got.Code, got.Body.String())
	}
	if got := post(t, j, "POST", "/jobs/"+started.ID+"/answer", `{"text":"  "}`); got.Code != http.StatusBadRequest {
		t.Errorf("an empty answer = %d, want 400", got.Code)
	}
	if got := post(t, j, "POST", "/jobs/"+started.ID+"/stop", ""); got.Code != http.StatusNoContent {
		t.Errorf("stop = %d (%s), want 204", got.Code, got.Body.String())
	}
	close(exec.hold)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if job, _ := runner.Job(context.Background(), started.ID); job.State == actjob.Stopped {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	if job, _ := runner.Job(context.Background(), started.ID); job.State != actjob.Stopped {
		t.Fatalf("job state = %q, want stopped", job.State)
	}
	for _, path := range []string{"/jobs/" + started.ID + "/stop", "/act/" + started.ID + "/pause"} {
		if got := post(t, j, "POST", path, ""); got.Code != http.StatusNotFound {
			t.Errorf("%s on a finished job = %d, want 404", path, got.Code)
		}
	}
}

// A job that asks a spoken request something comes back with its id and question, is listed as waiting, and carries on from the spoken answer.
func TestSpokenJobIsAnsweredByVoice(t *testing.T) {
	jobs, runner, _ := jobServer(t, &jobExec{}, `{"ask":"Which profile?"}`, stepJSON, `{"done":true,"say":"It is playing."}`)
	said, err := jobs.Spoken(t.Context(), agent.JobRequest{Goal: "play it", Window: "player"})
	if err != nil || !strings.Contains(said, "Which profile?") {
		t.Fatal(said, err)
	}
	waiting := runner.Waiting()
	if len(waiting) != 1 || waiting[0].Window != "player" || !strings.Contains(said, waiting[0].ID) {
		t.Fatalf("%q, waiting %+v", said, waiting)
	}
	if said, err = jobs.Spoken(t.Context(), agent.JobRequest{ID: waiting[0].ID, Answer: "the second one"}); err != nil || said != "It is playing." {
		t.Fatal(said, err)
	}
	if left := runner.Waiting(); len(left) != 0 {
		t.Fatalf("still waiting: %+v", left)
	}
}

// An answer written for a question the job no longer asks is refused, and one for the question it asks is taken once.
func TestAnswerMustMatchTheQuestion(t *testing.T) {
	jobs, _, _ := jobServer(t, &jobExec{}, `{"ask":"Which profile?"}`, `{"done":true,"say":"done"}`)
	if _, err := jobs.Spoken(t.Context(), agent.JobRequest{Goal: "play it"}); err != nil {
		t.Fatal(err)
	}
	route := "/jobs/" + jobs.runner.Waiting()[0].ID + "/answer"
	if got := post(t, jobs, "POST", route, `{"text":"yes","question":"Delete it?"}`); got.Code != http.StatusConflict {
		t.Errorf("an answer to another question = %d, want 409", got.Code)
	}
	for _, want := range []int{http.StatusNoContent, http.StatusNotFound} {
		if got := post(t, jobs, "POST", route, `{"text":"yes","question":"Which profile?"}`); got.Code != want {
			t.Errorf("the answer = %d (%s), want %d", got.Code, got.Body, want)
		}
	}
}

// Each job id reaches its own runner, whose sentence comes back.
func TestJobRoutesPickTheRunner(t *testing.T) {
	code, err := codejob.New(dbtest.Open(t), t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(code.Close)
	act, _, _ := jobServer(t, &jobExec{}, stepJSON)
	mux := http.NewServeMux()
	JobRoutes(mux, func(h http.HandlerFunc) http.HandlerFunc { return h }, act, code)
	for id, call := range map[string]func(string) error{"act-7": act.runner.Stop, "code-7": code.Stop} {
		for _, route := range []string{"answer", "stop"} {
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, httptest.NewRequest("POST", "/jobs/"+id+"/"+route, strings.NewReader(`{"text":"yes"}`)))
			if want := call(id).Error(); w.Code != http.StatusNotFound || strings.TrimSpace(w.Body.String()) != want {
				t.Errorf("%s %s = %d %q, want 404 %q", route, id, w.Code, w.Body, want)
			}
		}
	}
}
