package ipc

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"june/internal/db"
	"june/internal/db/dbtest"
	"june/internal/memory"
	"june/internal/tracker"
)

// getJSON performs a GET against the test server and decodes the body into out, failing the test on any status other than 200.
func getJSON(t *testing.T, srv *httptest.Server, path string, out any) {
	t.Helper()
	resp, err := http.Get(srv.URL + path)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: status = %d, want 200", path, resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		t.Fatalf("GET %s: decode: %v", path, err)
	}
}

// sampleMinutes is one meeting's minutes in the shape internal/recorder's prompt asks for: a title line, an attendee section split into who was really there and who was only mentioned, and one attendee the recogniser only heard.
const sampleMinutes = `# Lodestone sync
**Lodestone sync — Wed 3 Sep 2026 10:00 to 10:30**

## What the meeting covered
- The route planning demo.

## Attendees
**In the meeting**
- **Zemna Braxen (recording)** — ran the demo
- **Vexil Quorin** — asked about shipping factors
- a contact (heard as "Oshveln") — spoke twice near the end

**Mentioned or on screen only**
- Sorrek — owns the TDL task
`

// TestContext_WindowInFrontWithItsOwnText covers what a question is told about the screen: the window in front with that window's text and its age, or nothing at all.
func TestContext_WindowInFrontWithItsOwnText(t *testing.T) {
	store := dbtest.Open(t)
	for _, e := range []db.EpisodeWrite{
		{App: "Ghostty", Title: "logs", ScreenText: strings.Repeat("x", 900)},
		{App: "Ghostty", Title: "notes", ScreenText: "another window of the same app"},
		{App: "Brave", Title: "docs", ScreenText: "doc text"},
		{App: "Ghostty", Title: "build", ScreenText: strings.Repeat("x", 900) + "newest"},
	} {
		if _, err := store.WriteEpisode(context.Background(), e); err != nil {
			t.Fatalf("seed episode: %v", err)
		}
	}
	cases := []struct {
		name  string
		front *tracker.Activity
		want  ContextView
	}{
		{"its own text goes along, trimmed", &tracker.Activity{App: "Ghostty", Title: "logs"}, ContextView{App: "Ghostty", Title: "logs", Text: strings.Repeat("x", 600)}},
		{"text read off a picture keeps its end", &tracker.Activity{App: "Ghostty", Title: "build", FromPicture: true}, ContextView{App: "Ghostty", Title: "build", Text: strings.Repeat("x", 594) + "newest"}},
		{"a window nothing captured goes without text", &tracker.Activity{App: "Ghostty", Title: "new"}, ContextView{App: "Ghostty", Title: "new"}},
		{"no window known sends nothing, whatever is stored", nil, ContextView{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := newTestServer(t, &fakeAsker{}, store, nil, func(context.Context) (tracker.Activity, bool) {
				if c.front == nil {
					return tracker.Activity{}, false
				}
				return *c.front, true
			})
			var got ContextView
			getJSON(t, srv, "/context", &got)
			if c.want.Text != "" {
				age, text, _ := strings.Cut(got.Text, "\n")
				if !strings.HasPrefix(age, "(read ") || !strings.HasSuffix(age, " seconds ago)") {
					t.Errorf("first line = %q, want how long ago the text was read", age)
				}
				got.Text = text
			}
			if got != c.want {
				t.Errorf("got %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestMatters_ActionsThenThreadsThenMeetings(t *testing.T) {
	store := dbtest.Open(t)
	ctx := context.Background()

	if _, err := store.AddActionItems(ctx, []memory.ActionItem{
		{Owner: "Me", Text: "send the invoice", Status: memory.StatusOpen, Priority: memory.PriorityNormal, Source: "Lodestone sync", Raised: time.Now().Add(-24 * time.Hour)},
		{Owner: "Me", Text: "share the deck", Status: memory.StatusOpen, Priority: memory.PriorityNormal},
	}); err != nil {
		t.Fatalf("seed action items: %v", err)
	}
	for _, subject := range []string{"route planning", "june window"} {
		if _, err := store.UpsertThread(ctx, memory.ThreadUpdate{Subject: subject, Kind: "work", State: "in flight"}); err != nil {
			t.Fatalf("seed thread: %v", err)
		}
	}
	if _, err := store.LogNote(ctx, sampleMinutes, "meeting"); err != nil {
		t.Fatalf("seed meeting: %v", err)
	}

	srv := newTestServer(t, &fakeAsker{}, store, nil, nil)
	var got struct {
		Matters []Matter `json:"matters"`
	}
	getJSON(t, srv, "/matters", &got)

	var kinds []string
	for _, m := range got.Matters {
		kinds = append(kinds, m.Kind)
		if m.ID == "" || m.Title == "" {
			t.Errorf("matter with an empty id or title: %+v", m)
		}
	}
	want := []string{"action", "action", "thread", "thread", "meeting"}
	if strings.Join(kinds, ",") != strings.Join(want, ",") {
		t.Fatalf("kinds = %v, want %v", kinds, want)
	}
	if got.Matters[0].Status != "open" || got.Matters[2].Status != "watching" || got.Matters[4].Status != "done" {
		t.Errorf("statuses = %q/%q/%q, want open/watching/done", got.Matters[0].Status, got.Matters[2].Status, got.Matters[4].Status)
	}
	if got.Matters[4].Title != "Lodestone sync" {
		t.Errorf("meeting title = %q, want %q", got.Matters[4].Title, "Lodestone sync")
	}
}

func TestToday_BriefAndTimelineOldestFirst(t *testing.T) {
	store := dbtest.Open(t)
	ctx := context.Background()
	day := time.Now().Format("2006-01-02")

	if err := store.SetDiaryEntry(ctx, day, "brief", "Two things are waiting on you."); err != nil {
		t.Fatalf("seed brief: %v", err)
	}
	if err := store.LogSemanticNode(ctx, memory.TaskSummary{TaskName: "GitHub mail", Summary: "read the review comments"}); err != nil {
		t.Fatalf("seed summary: %v", err)
	}
	if _, err := store.LogNote(ctx, sampleMinutes, "meeting"); err != nil {
		t.Fatalf("seed meeting: %v", err)
	}
	if _, err := store.LogNote(ctx, "The user prefers short answers", "fact"); err != nil {
		t.Fatalf("seed note: %v", err)
	}
	id, err := store.LogNote(ctx, memory.ActionItem{Owner: "Zemna", Text: "send the invoice", Status: memory.StatusOpen, Priority: memory.PriorityNormal}.Note(), memory.ActionNoteKind)
	if err != nil {
		t.Fatalf("seed action: %v", err)
	}
	if err := store.SetActionStatus(ctx, id, memory.StatusDone); err != nil {
		t.Fatalf("close action: %v", err)
	}

	srv := newTestServer(t, &fakeAsker{}, store, nil, nil)
	var got TodayView
	getJSON(t, srv, "/today", &got)

	if got.Brief != "Two things are waiting on you." {
		t.Errorf("brief = %q, want today's morning brief", got.Brief)
	}
	seen := map[string]bool{}
	var last time.Time
	for _, e := range got.Timeline {
		seen[e.Kind] = true
		when, err := time.Parse(time.RFC3339, e.When)
		if err != nil {
			t.Fatalf("entry when = %q, not RFC3339: %v", e.When, err)
		}
		if when.Before(last) {
			t.Errorf("timeline is not oldest first: %s came after %s", e.When, last.Format(time.RFC3339))
		}
		last = when
		if len([]rune(e.Text)) > 200 {
			t.Errorf("entry text is %d runes, want at most 200", len([]rune(e.Text)))
		}
	}
	for _, kind := range []string{"seen", "heard", "memory", "task"} {
		if !seen[kind] {
			t.Errorf("timeline has no %q entry: %+v", kind, got.Timeline)
		}
	}
}

func TestMeetings_NewestFirstWithAttendees(t *testing.T) {
	store := dbtest.Open(t)
	ctx := context.Background()
	if _, err := store.LogNote(ctx, "# Older meeting\n**Older meeting — Tue 2 Sep 2026 09:00 to 09:20**\n", "meeting"); err != nil {
		t.Fatalf("seed older meeting: %v", err)
	}
	if _, err := store.LogNote(ctx, sampleMinutes, "meeting"); err != nil {
		t.Fatalf("seed meeting: %v", err)
	}

	srv := newTestServer(t, &fakeAsker{}, store, nil, nil)
	var got struct {
		Meetings []Meeting `json:"meetings"`
	}
	getJSON(t, srv, "/meetings", &got)

	if len(got.Meetings) != 2 {
		t.Fatalf("got %d meetings, want 2", len(got.Meetings))
	}
	if got.Meetings[0].Title != "Lodestone sync" || got.Meetings[1].Title != "Older meeting" {
		t.Fatalf("titles = %q, %q; want the newest meeting first", got.Meetings[0].Title, got.Meetings[1].Title)
	}
	if got.Meetings[1].Attendees == nil {
		t.Errorf("a meeting with no attendee section must still carry an empty list, not null")
	}
	want := []Attendee{
		{Name: "Zemna Braxen", HeardOnly: false},
		{Name: "Vexil Quorin", HeardOnly: false},
		{Name: "Oshveln", HeardOnly: true},
	}
	if len(got.Meetings[0].Attendees) != len(want) {
		t.Fatalf("attendees = %+v, want %+v", got.Meetings[0].Attendees, want)
	}
	for i := range want {
		if got.Meetings[0].Attendees[i] != want[i] {
			t.Errorf("attendee %d = %+v, want %+v", i, got.Meetings[0].Attendees[i], want[i])
		}
	}
	if got.Meetings[0].Minutes != sampleMinutes {
		t.Errorf("minutes were not returned verbatim")
	}
	// Neither note carries a duration marker (internal/recorder didn't exist to write one when these were filed), so both must read as 0 rather than error.
	if got.Meetings[0].DurationS != 0 || got.Meetings[1].DurationS != 0 {
		t.Errorf("duration_s = %d, %d; want 0 for notes filed with no marker", got.Meetings[0].DurationS, got.Meetings[1].DurationS)
	}
}

func TestMemorySearch(t *testing.T) {
	store := dbtest.Open(t)
	ctx := context.Background()
	if _, err := store.LogNote(ctx, "Vexil wants the invoice before Friday", "fact"); err != nil {
		t.Fatalf("seed note: %v", err)
	}
	if _, err := store.DB().Exec(`INSERT INTO notes_archive(note_id, content, kind, created_at, archived_at) VALUES(7, 'the invoice was raised in July', 'fact', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`); err != nil {
		t.Fatalf("seed archived note: %v", err)
	}
	srv := newTestServer(t, &fakeAsker{}, store, nil, nil)

	var got struct {
		Facts []Fact `json:"facts"`
	}
	getJSON(t, srv, "/memory/search?q=invoice", &got)

	var live, archived int
	for _, f := range got.Facts {
		if f.ID == "" || f.Text == "" {
			t.Errorf("fact with an empty id or text: %+v", f)
		}
		if f.Archived {
			archived++
		} else {
			live++
		}
	}
	if live == 0 {
		t.Errorf("no live hit for %q: %+v", "invoice", got.Facts)
	}
	if archived != 1 {
		t.Errorf("archived hits = %d, want 1: %+v", archived, got.Facts)
	}
}

func TestPeople_PersonalEntriesThenHeardOnlyNames(t *testing.T) {
	store := dbtest.Open(t)
	ctx := context.Background()
	for _, e := range [][2]string{
		{"identity", "The user is Zemna Braxen."},
		{"vexil-quorin", "Leads the route planning work."},
		{"preferences-communication", "Prefers short answers."},
	} {
		if err := store.SetPersonalContext(ctx, e[0], e[1]); err != nil {
			t.Fatalf("seed personal context: %v", err)
		}
	}
	if _, err := store.LogNote(ctx, sampleMinutes, "meeting"); err != nil {
		t.Fatalf("seed meeting: %v", err)
	}
	if _, err := store.LogNote(ctx, "Vexil Quorin is reviewing the deck", "fact"); err != nil {
		t.Fatalf("seed note: %v", err)
	}

	srv := newTestServer(t, &fakeAsker{}, store, nil, nil)
	var got struct {
		People []Person `json:"people"`
	}
	getJSON(t, srv, "/people", &got)

	if len(got.People) != 2 {
		t.Fatalf("people = %+v, want the one stored person and the one heard-only name", got.People)
	}
	first, second := got.People[0], got.People[1]
	if first.Name != "Vexil Quorin" || !first.Seen || first.HeardOnly {
		t.Errorf("first person = %+v, want a seen Vexil Quorin", first)
	}
	if first.Count != 2 {
		t.Errorf("Vexil Quorin count = %d, want 2 (the meeting and the fact note)", first.Count)
	}
	if first.Note == "" {
		t.Errorf("a stored person should carry their personal-context entry as the note")
	}
	if second.Name != "Oshveln" || second.Seen || !second.HeardOnly {
		t.Errorf("second person = %+v, want a heard-only Oshveln", second)
	}
}

// A meeting whose write-up is not worth keeping is deleted from the list it appears in, and the note behind it goes with it.
func TestMeeting_DeleteRemovesTheWriteUp(t *testing.T) {
	store := dbtest.Open(t)
	ctx := context.Background()
	id, err := store.LogNote(ctx, sampleMinutes, "meeting")
	if err != nil {
		t.Fatalf("seed meeting: %v", err)
	}
	srv := newTestServer(t, &fakeAsker{}, store, nil, nil)

	req, _ := http.NewRequest(http.MethodDelete, srv.URL+"/meetings/"+strconv.FormatInt(id, 10), nil)
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE answered %d, want 204", resp.StatusCode)
	}

	var got struct {
		Meetings []Meeting `json:"meetings"`
	}
	getJSON(t, srv, "/meetings", &got)
	if len(got.Meetings) != 0 {
		t.Errorf("%d meetings left, want the deleted one gone", len(got.Meetings))
	}
}

// Only a meeting can be deleted through this route. Notes share one id space, so an id that names a diary entry or a memory note must not be removed by a request the meetings screen made.
func TestMeeting_DeleteRefusesANoteThatIsNotAMeeting(t *testing.T) {
	store := dbtest.Open(t)
	ctx := context.Background()
	id, err := store.LogNote(ctx, "Yendric's daughter is called Omvex.", "memory")
	if err != nil {
		t.Fatalf("seed note: %v", err)
	}
	srv := newTestServer(t, &fakeAsker{}, store, nil, nil)

	req, _ := http.NewRequest(http.MethodDelete, srv.URL+"/meetings/"+strconv.FormatInt(id, 10), nil)
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("DELETE of a note that is not a meeting answered %d, want 404", resp.StatusCode)
	}
	notes, err := store.GetNotes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) != 1 {
		t.Errorf("%d notes left, want the note that is not a meeting untouched", len(notes))
	}
}

func TestPresence(t *testing.T) {
	for _, tc := range []struct {
		path string
		err  error
		code int
		body string
	}{
		{"/presence", nil, http.StatusOK, `{"full_screen":true,"hush":false,"idle_ms":1500}`},
		{"/presence?item=job:1", nil, http.StatusOK, `{"full_screen":true,"hush":true,"idle_ms":1500}`},
		{"/presence", errors.New("no probe"), http.StatusNoContent, ""},
	} {
		w := httptest.NewRecorder()
		Presence(func() (time.Duration, error) { return 1500 * time.Millisecond, tc.err }, func() bool { return true }, func(context.Context, string) bool { return true })(w, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if w.Code != tc.code || strings.TrimSpace(w.Body.String()) != tc.body {
			t.Errorf("err %v: got %d %q", tc.err, w.Code, w.Body.String())
		}
	}
}
