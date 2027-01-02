package ipc

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"june/internal/pulls"
)

func TestReviews_RefusesAndGivesTheNote(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kept")
	if err := os.WriteFile(path, []byte(`{"records":[{"id":3,"verdict":{"verdict":"not_ready","note":"please fix"}}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /reviews/{id}/{action}", Reviews(&pulls.Reviewer{Store: pulls.Open(path)}))
	for url, want := range map[string]string{"/reviews/3/approve": "409", "/reviews/3/note": `200 {"note":"please fix"}`, "/reviews/4/approve": "404", "/reviews/3/merge": "400"} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("POST", url, nil))
		code, body, _ := strings.Cut(want, " ")
		if !strings.HasPrefix(w.Result().Status, code) || !strings.Contains(w.Body.String(), body) {
			t.Errorf("%s answered %d %s", url, w.Code, w.Body)
		}
	}
}
