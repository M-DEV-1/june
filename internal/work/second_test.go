package work

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"june/internal/db"
)

// exchanges writes n finished exchanges as Claude Code or Codex would, the answer to the last one being last.
func exchanges(codex bool, n int, last string, at time.Time) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		asked, reply := fmt.Sprintf("words %d", i), fmt.Sprintf("%s\nanswer %d", strings.Repeat("x", 2*pastRunes), i)
		if i == n {
			reply = last
		}
		if codex {
			b.WriteString(line(map[string]any{"type": "event_msg", "timestamp": at, "payload": map[string]any{"item": map[string]any{"type": "UserMessage", "content": []map[string]any{{"text": asked}}}}}))
			b.WriteString(line(map[string]any{"type": "event_msg", "timestamp": at, "payload": map[string]any{"type": "task_complete", "last_agent_message": reply}}))
			continue
		}
		b.WriteString(rec("user", "cli", at, asked, human))
		b.WriteString(rec("assistant", "cli", at, []map[string]any{{"type": "text", "text": "Looking."}}, map[string]any{"stop": "tool_use"}))
		// A tool's result and a note from the harness are not the owner's words, so neither ends an exchange.
		b.WriteString(rec("user", "cli", at, []map[string]any{{"type": "tool_result"}}, nil))
		b.WriteString(rec("user", "cli", at, "A background task has ended.", nil))
		b.WriteString(rec("assistant", "cli", at, []map[string]any{{"type": "text", "text": reply}}, map[string]any{"stop": "end_turn"}))
	}
	return b.String()
}

// A session keeps the newest finished exchanges before the one it stands at, each cut, and the same ones however often the file is read on the way.
func TestPastExchanges(t *testing.T) {
	for _, codex := range []bool{false, true} {
		add := addClaude
		if codex {
			add = addCodex
		}
		for n := 1; n <= pastMost+3; n++ {
			body := exchanges(codex, n, "Ready?", time.Now())
			p := filepath.Join(t.TempDir(), "s.jsonl")
			var whole, pieces session
			for _, end := range []int{len(body) / 3, len(body) / 2, len(body)} {
				if err := os.WriteFile(p, []byte(body[:end]), 0o600); err != nil {
					t.Fatal(err)
				}
				pieces, _ = read(p, int64(end), pieces, add)
			}
			whole, _ = read(p, int64(len(body)), session{}, add)
			if !reflect.DeepEqual(whole, pieces) || len(whole.Past) != min(n-1, pastMost) {
				t.Fatalf("codex %v, %d exchanges: kept %d at once, %d in pieces", codex, n, len(whole.Past), len(pieces.Past))
			}
			for i, e := range whole.Past {
				k := n - len(whole.Past) + i
				if e.Asked != fmt.Sprintf("words %d", k) || !strings.HasSuffix(e.Reply, fmt.Sprintf("answer %d", k)) || len([]rune(e.Reply)) > pastRunes {
					t.Fatalf("codex %v, %d exchanges: %d is %q", codex, n, i, e.Asked)
				}
			}
		}
	}
}

// secondService is a service over one waiting session of n exchanges, whose page June has written with a second look on it, and the file it reads.
func secondService(t *testing.T, n int, ask func(context.Context, string) (string, error)) (s *Service, file, item string) {
	store, err := db.New(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	projects, id := t.TempDir(), "0a1b2c3d-0000-4000-8000-000000000001"
	file, item = filepath.Join(projects, "p", id+".jsonl"), "session:"+id
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(exchanges(false, n, "It fails with password=hunter2horse again. Shall I try once more?", time.Now().Add(-time.Minute))), 0o600); err != nil {
		t.Fatal(err)
	}
	s = New(store, projects, t.TempDir())
	s.Changed = func(Headline, bool) {}
	s.Second = func(tool string) (string, func(context.Context, string) (string, error)) {
		if tool != "claude" {
			t.Errorf("asked for a second model beside %q", tool)
		}
		return "Lantern", ask
	}
	s.Scan(context.Background())
	list, err := s.build(context.Background(), DefaultDays)
	if err != nil || len(list.Items) != 1 {
		t.Fatalf("items: %+v, %v", list.Items, err)
	}
	s.seconds(list.Items)
	answer := `{"lead": "It still fails.", "parts": [{"item": 1, "tier": "now", "text": "The failing build", "offer": {"kind": "second", "label": "Send it all", "goal": "Deploy it."}}]}`
	page, err := check(answer, list, time.Now(), nil, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	s.cache.Page, s.cache.Written = page, factsOf(list.Items)
	// The writer is given the earlier exchanges exactly when the step can be offered.
	if told := strings.Contains(prompt(list, nil, "", time.Now(), nil, nil), `"second_model":"Lantern"`); told != (page.Parts[0].Offer != nil) {
		t.Fatalf("the writer was told of a second model: %v, and the step is %+v", told, page.Parts[0].Offer)
	}
	return s, file, item
}

func press(t *testing.T, s *Service, item, label string) (Ready, error) {
	t.Helper()
	type out struct {
		r   Ready
		err error
	}
	done := make(chan out, 1)
	if err := s.Take(context.Background(), item, label, func(r Ready, err error) { done <- out{r, err} }); err != nil {
		t.Fatal(err)
	}
	o := <-done
	return o.r, o.err
}

// The step says in June's own words who gets what, never the writer's; June never takes it by herself; a press sends the exchanges without secrets; and what comes back goes as soon as the session moves on.
func TestSecondLook(t *testing.T) {
	var sent string
	s, file, item := secondService(t, 3, func(_ context.Context, q string) (string, error) {
		sent = q
		return `{"text": "Look at the clock."}`, nil
	})
	o := s.cache.Page.Parts[0].Offer
	if o == nil || o.Label != "Ask Lantern" || !strings.Contains(o.Goal, "Lantern") || strings.Contains(o.Goal, "Deploy") {
		t.Fatalf("offer: %+v", o)
	}
	s.Ahead, s.Asker = func() bool { return true }, func(context.Context, string) (string, error) { return "", errors.New("June herself was asked") }
	list, _ := s.build(context.Background(), DefaultDays)
	if got := next(s, list.Items); got != "" || sent != "" {
		t.Fatalf("taken ahead: %q, sent %q", got, sent)
	}
	r, err := press(t, s, item, o.Label)
	if err != nil || r.Text != "Look at the clock." || r.Goal != "" {
		t.Fatalf("result: %+v, %v", r, err)
	}
	for _, has := range []string{"words 1", "answer 1", "words 2", "answer 2", "words 3", "Shall I try once more?"} {
		if !strings.Contains(sent, has) {
			t.Errorf("not sent: %q", has)
		}
	}
	if strings.Contains(sent, "hunter2horse") {
		t.Error("a password was sent")
	}
	shown := func() *Ready {
		list, _ := s.build(context.Background(), DefaultDays)
		page, _ := s.served(list.Items, true)
		return page.Parts[0].Ready
	}
	if shown() == nil {
		t.Fatal("the result is not shown")
	}
	f, _ := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0o600)
	_, _ = f.WriteString(rec("user", "cli", time.Now(), "never mind", human))
	f.Close()
	s.Scan(context.Background())
	if r := shown(); r != nil {
		t.Fatalf("still shown after the session moved on: %+v", r)
	}
}

// No step is offered on a session with too little behind it, and nothing is sent when the model on offer is no longer the one the button named. A model that says nothing has failed.
func TestSecondLookRefuses(t *testing.T) {
	calls, answer := 0, `{"text": ""}`
	ask := func(context.Context, string) (string, error) { calls++; return answer, nil }
	for n := 1; n <= pastLeast; n++ {
		if s, _, _ := secondService(t, n, ask); s.cache.Page.Parts[0].Offer != nil {
			t.Fatalf("offered after %d exchanges", n)
		}
	}
	s, _, item := secondService(t, pastLeast+1, ask)
	if _, err := press(t, s, item, "Ask Lantern"); err == nil || calls != 1 {
		t.Fatalf("an empty answer: %v after %d calls", err, calls)
	}
	s.Second = func(string) (string, func(context.Context, string) (string, error)) { return "Harbour", ask }
	if _, err := press(t, s, item, "Ask Lantern"); err == nil || calls != 1 {
		t.Fatalf("another model was asked: %v after %d calls", err, calls)
	}
}

// Wherever a key stands in a long answer, no part of it is kept, and an answer given before a note from the harness stays with the words it answers.
func TestPastKeepsNoHalfKeyAndWholeAnswers(t *testing.T) {
	now, key := time.Now(), "gh"+"p_"+strings.Repeat("aB3dE5", 6)
	said := func(t string) string {
		return rec("assistant", "cli", now, []map[string]any{{"type": "text", "text": t}}, map[string]any{"stop": "end_turn"})
	}
	for after := pastRunes - len(key) - 5; after < pastRunes+5; after++ {
		body := rec("user", "cli", now, "fix it", human) + said("It used "+key+" "+strings.Repeat("y", after)) + rec("user", "cli", now, "again", human)
		if got := parse(t, body, session{}).Past[0].Reply; strings.Contains(got, key[len(key)-4:]) {
			t.Fatalf("part of the key is kept with %d runes after it: %.60q", after, got)
		}
	}
	body := rec("user", "cli", now, "fix it", human) + said("It was the date.") + rec("user", "cli", now, "A build has ended.", nil) + said("The build passed.") + rec("user", "cli", now, "again", human)
	if past := parse(t, body, session{}).Past; len(past) != 1 || past[0] != (exchange{"fix it", "It was the date.\n\nThe build passed."}) {
		t.Fatalf("kept %+v", past)
	}
}
