package ipc

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"june/internal/db/dbtest"
	"june/internal/recorder"
)

// A recording is in the list once, with its minutes when it has them and with how it stands when it does not, and one whose minutes the owner deleted stays away.
func TestMeetings_ListRecordingsWithoutMinutes(t *testing.T) {
	store := dbtest.Open(t)
	written, err := store.LogNote(context.Background(), sampleMinutes, "meeting")
	if err != nil {
		t.Fatal(err)
	}
	gaveUp, err := store.LogNote(context.Background(), "# Meeting\n\n**Could not be summarised**\n\nLast error: 404\n", "meeting")
	if err != nil {
		t.Fatal(err)
	}
	s := New(&fakeAsker{}, store, nil, nil)
	s.Recordings = func() []recorder.Recording {
		return []recorder.Recording{
			{Name: "a", NoteID: written, HasTranscript: true},
			{Name: "b", NoteID: gaveUp, State: recorder.StateNoMinutes, Failure: "summarise meeting: 429 RESOURCE_EXHAUSTED", HasTranscript: true, CanRetry: true},
			{Name: "c", State: recorder.StateSilent, StartedAt: time.Now(), HasSound: true},
			{Name: "deleted", NoteID: gaveUp + 100, HasTranscript: true},
			{Name: "deleted after it failed", NoteID: gaveUp + 101, State: recorder.StateNoMinutes, HasTranscript: true},
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(s.Meetings))
	defer srv.Close()
	var got struct{ Meetings []Meeting }
	getJSON(t, srv, "/", &got)
	byName := map[string]Meeting{}
	for _, m := range got.Meetings {
		byName[m.Recording] = m
	}
	if len(got.Meetings) != 3 || len(byName) != 3 {
		t.Fatalf("got %+v, want the three recordings once each", got.Meetings)
	}
	if m := byName["a"]; m.State != "" || m.Minutes != sampleMinutes || !m.HasTranscript {
		t.Errorf("the written one came as %+v", m)
	}
	if m := byName["b"]; m.State != recorder.StateNoMinutes || m.Minutes != "" || !m.CanRetry || m.Why == "" || strings.Contains(m.Why, "429") {
		t.Errorf("the failed one came as %+v, want its state and none of the note's words", m)
	}
	if m := byName["c"]; m.ID != "c" || !m.HasSound || m.Attendees == nil {
		t.Errorf("the silent one came as %+v", m)
	}
}

func TestRecordingRoutes(t *testing.T) {
	data := t.TempDir()
	dir := filepath.Join(data, "recordings", "2026-01-02T03-04-05")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"transcript.md": "[00:01:05] [call:S2] friday works\n", "minutes.md": "# Minutes"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mux := http.NewServeMux()
	output := true
	RecordingRoutes(t.Context(), mux, func(h http.HandlerFunc) http.HandlerFunc { return h }, recorder.New(t.Context(), data, dbtest.Open(t), ""), func() bool { return output })
	srv := httptest.NewServer(mux)
	defer srv.Close()

	var got struct{ Lines []TranscriptLine }
	getJSON(t, srv, "/recordings/2026-01-02T03-04-05/transcript", &got)
	if len(got.Lines) != 1 || got.Lines[0] != (TranscriptLine{AtS: 65, Speaker: "call:S2", Text: "friday works"}) {
		t.Errorf("lines = %+v", got.Lines)
	}
	for _, c := range []struct {
		method, path string
		want         int
	}{
		{"GET", "/recordings/2026-01-02T03-04-05/sound?from=0", 404},
		{"GET", "/recordings/2026-01-02T03-04-05/sound?from=-1", 400},
		{"GET", "/recordings/..%2F..%2Fjune.db/transcript", 404},
		{"POST", "/recordings/2026-01-02T03-04-05/retry", 409},
		{"POST", "/recordings/2026-01-02T03-04-09/retry", 404},
	} {
		req, _ := http.NewRequest(c.method, srv.URL+c.path, nil)
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != c.want {
			t.Errorf("%s %s answered %d, want %d", c.method, c.path, resp.StatusCode, c.want)
		}
	}
	// With nothing to play through, the window is told so when a play starts, and the pieces after it are not asked about again.
	output = false
	for query, want := range map[string]int{"start=1&from=30": http.StatusServiceUnavailable, "from=40": http.StatusNotFound} {
		resp, err := srv.Client().Get(srv.URL + "/recordings/2026-01-02T03-04-05/sound?" + query)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("%s with no output answered %d, want %d", query, resp.StatusCode, want)
		}
	}
}
