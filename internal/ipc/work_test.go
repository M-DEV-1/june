package ipc

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
