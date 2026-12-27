package ipc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"june/internal/agent"
	"june/internal/codejob"
	"june/internal/db"
	"june/internal/work"
)

// The naming route gives a goal the owner's name and keeps it in the page's file, takes an empty name as giving it back to June, and answers 404 for a goal the page does not have.
func TestWorkGoalName(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "work-sessions.json")
	if err := os.WriteFile(file, []byte(`{"files":{},"prs":{},"page":{"goals":[{"id":"g1","name":"Lantern"}]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /work/goals/{id}/name", WorkGoalName(work.New(nil, filepath.Join(dir, "projects"), dir)))
	post := func(id, body string) int {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/work/goals/"+id+"/name", strings.NewReader(body)))
		return rec.Code
	}
	kept := func() string { b, _ := os.ReadFile(file); return string(b) }
	if code := post("g1", `{"name":"Guesthouse"}`); code != http.StatusNoContent || !strings.Contains(kept(), `"name":"Guesthouse","named_by_owner":true`) {
		t.Fatalf("status %d, file %s", code, kept())
	}
	if code := post("g1", `{"name":""}`); code != http.StatusNoContent || !strings.Contains(kept(), `"name":"Guesthouse","named_by_owner":false`) {
		t.Fatalf("status %d, file %s", code, kept())
	}
	if code := post("g7", `{"name":"x"}`); code != http.StatusNotFound {
		t.Fatalf("status %d", code)
	}
}

// The step route answers 202 when it starts the item's step, 409 while it runs, and 404 for an item the page names no step for.
func TestWorkStep(t *testing.T) {
	dir := t.TempDir()
	page := `{"files":{},"prs":{},"page":{"parts":[{"item":"owed:7","tier":"next","offer":{"kind":"ask","label":"Draft the message","goal":"Write it."}}]}}`
	if err := os.WriteFile(filepath.Join(dir, "work-sessions.json"), []byte(page), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := db.New(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	svc := work.New(store, filepath.Join(dir, "projects"), dir)
	svc.Changed = func(work.Headline, bool) {}
	// The step never ends, so nothing is written while the test's folder is taken away.
	svc.Asker = func(context.Context, string) (string, error) { select {} }
	mux := http.NewServeMux()
	mux.HandleFunc("POST /work/{id}/step", WorkStep(svc))
	post := func(id string) int {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/work/"+id+"/step", nil))
		return rec.Code
	}
	if a, b, c := post("owed:7"), post("owed:7"), post("owed:9"); a != http.StatusAccepted || b != http.StatusConflict || c != http.StatusNotFound {
		t.Fatalf("statuses %d %d %d", a, b, c)
	}
}

// With told, the step route runs a step again whose result asked the owner for something: 202 when it starts, 409 while it runs or when the result has a text, 422 when the words hold a secret, and 404 when there is no result to answer.
func TestWorkStepTold(t *testing.T) {
	dir := t.TempDir()
	page := `{"files":{},"prs":{},"page":{"parts":[{"item":"owed:7","tier":"next"},{"item":"owed:8","tier":"next"}]},"ready":{"owed:7":{"label":"Draft the message","note":"Where are the numbers?","goal":"Write it."},"owed:8":{"label":"Draft","text":"Hi.","goal":"Write it."}}}`
	if err := os.WriteFile(filepath.Join(dir, "work-sessions.json"), []byte(page), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := db.New(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	svc := work.New(store, filepath.Join(dir, "projects"), dir)
	svc.Changed = func(work.Headline, bool) {}
	// The step never ends, so nothing is written while the test's folder is taken away.
	svc.Asker = func(context.Context, string) (string, error) { select {} }
	mux := http.NewServeMux()
	mux.HandleFunc("POST /work/{id}/step", WorkStep(svc))
	post := func(id, told string) (int, string) {
		rec := httptest.NewRecorder()
		body, _ := json.Marshal(map[string]string{"told": told})
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/work/"+id+"/step", bytes.NewReader(body)))
		return rec.Code, strings.TrimSpace(rec.Body.String())
	}
	if code, said := post("owed:7", "password=hunter2345"); code != http.StatusUnprocessableEntity || said != "That looks like a secret, so June did not take it." {
		t.Fatalf("a secret: %d %q", code, said)
	}
	for _, c := range []struct {
		id, told string
		want     int
	}{{"owed:7", "they are in the March note", http.StatusAccepted}, {"owed:7", "again", http.StatusConflict}, {"owed:8", "more", http.StatusConflict}, {"owed:9", "x", http.StatusNotFound}} {
		if code, _ := post(c.id, c.told); code != c.want {
			t.Fatalf("%s %q: %d, want %d", c.id, c.told, code, c.want)
		}
	}
}

// A failed step is named by the kind of failure and never by the error's own words: a machine with no model is not a used-up allowance, a model server on this computer that is down is not the internet, a missing coding tool is not a bad folder, and an unknown failure gives no sentence at all.
func TestStepSentenceNamesTheKindOfFailure(t *testing.T) {
	raw := "raw-cause-9f3"
	wrap := func(errs ...error) error {
		err := errors.New(raw)
		for _, e := range errs {
			err = fmt.Errorf("%w: %w", e, err)
		}
		return err
	}
	local := &net.OpError{Op: "dial", Net: "tcp", Addr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 8080}, Err: errors.New("refused")}
	far := &net.OpError{Op: "dial", Net: "tcp", Addr: &net.TCPAddr{IP: net.IPv4(203, 0, 113, 9), Port: 443}, Err: errors.New("refused")}
	cases := []struct {
		err  error
		want string
	}{
		{wrap(agent.ErrNoProvider), askNoBrain},
		{wrap(local), askLocalDown},
		{wrap(far), askNoNetwork},
		{wrap(agent.ErrLoggedOut), askLoggedOut},
		{wrap(context.DeadlineExceeded), askTooLong},
		{wrap(codejob.ErrBadRequest), stepNoRepo},
		{wrap(codejob.ErrNoSandbox, codejob.ErrBadRequest), stepNoSandbox},
		{wrap(exec.ErrNotFound, codejob.ErrBadRequest), stepNoTool},
		{wrap(codejob.ErrTool, codejob.ErrBadRequest), stepBadTool},
		{errors.New(raw), ""},
		{nil, ""},
	}
	for _, c := range cases {
		if got := StepSentence(c.err); got != c.want || strings.Contains(got, raw) {
			t.Errorf("%v: %q, want %q", c.err, got, c.want)
		}
	}
	// An ask gains the same: a server on this computer that is down is not told as no internet.
	if got := AskSentence(wrap(local)); got != askLocalDown {
		t.Errorf("an ask to a local server that is down: %q", got)
	}
}

// Words that cannot be sent to a session are a 409 with the reason.
func TestWorkSayRefuses(t *testing.T) {
	dir := t.TempDir()
	store, err := db.New(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	mux := http.NewServeMux()
	svc := work.New(store, filepath.Join(dir, "projects"), dir)
	mux.HandleFunc("POST /work/{id}/say", WorkSay(svc))
	mux.HandleFunc("POST /work/{id}/allow", WorkAllow(svc))
	rec := httptest.NewRecorder()
	if mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/work/session:none/allow", strings.NewReader(`{"question":"Go?"}`))); rec.Code != http.StatusConflict {
		t.Errorf("allowing what nothing asks: status %d", rec.Code)
	}
	for body, want := range map[string]int{`{"text":"yes","question":"Go?"}`: http.StatusConflict, `{"text":"/clear","question":"Go?"}`: http.StatusConflict, `{`: http.StatusBadRequest} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/work/session:none/say", strings.NewReader(body)))
		if rec.Code != want {
			t.Errorf("%s: status %d, want %d", body, rec.Code, want)
		}
	}
}
