package ipc

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"june/internal/agent"
	"june/internal/db"
)

// toolAsker stands for a brain: it calls the tools it is told to through the ask's own gate, then answers in words.
type toolAsker struct {
	agent *agent.Agent
	calls []map[string]any
	asked string
}

func (a *toolAsker) AskText(ctx context.Context, question string) (agent.TurnTrace, error) {
	a.asked = question
	for _, args := range a.calls {
		a.agent.ExecuteAskTool(ctx, args["tool"].(string), args)
	}
	return agent.TurnTrace{Answer: "in words"}, nil
}

// An ask typed under a card sends nothing whatever its brain does: the card tool's event carries the ask's own item and question, not the model's, code_job answers no job, and an answer in words proposes nothing. With no card there is no event either.
func TestAsk_UnderACardProposesAndNeverSends(t *testing.T) {
	store, err := db.New(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	brain := &toolAsker{agent: &agent.Agent{AnswerJob: func(id, text, _ string) error {
		t.Errorf("an answer was sent to job %s: %q", id, text)
		return nil
	}}}
	s := New(brain, store, nil, nil)
	ch := s.hub.subscribe()
	defer s.hub.unsubscribe(ch)
	// proposed runs one ask and returns its propose events, read up to its answer.
	proposed := func(body string, calls ...map[string]any) []Event {
		brain.calls = calls
		rec := httptest.NewRecorder()
		s.Ask(rec, httptest.NewRequest(http.MethodPost, "/ask", strings.NewReader(body)))
		if rec.Code != http.StatusAccepted {
			t.Fatalf("status %d", rec.Code)
		}
		var got []Event
		for deadline := time.After(2 * time.Second); ; {
			select {
			case ev := <-ch:
				if ev.Type == "propose" {
					got = append(got, ev)
				}
				if ev.Type == "answer" {
					return got
				}
			case <-deadline:
				t.Fatal("no answer event")
			}
		}
	}
	// The item's last turns go to the brain with the box, with secrets taken out.
	s.ItemEnd = func(item string) string { return "said by " + item }
	under := `{"question":"yes","shown":"Question: Ship it?","item":"job:code-1","item_question":"Ship it?","proposes":true}`
	card := map[string]any{"tool": "card", "do": "answer", "text": "yes", "item": "session:other", "question": "made up"}
	job := map[string]any{"tool": "code_job", "action": "answer", "id": "code-1", "text": "yes", "question": "Ship it?"}
	got := proposed(under, card, job)
	if len(got) != 1 || got[0].Text != "yes" || got[0].Detail != `{"do":"answer","item":"job:code-1","question":"Ship it?"}` {
		t.Errorf("proposed %+v", got)
	}
	if !strings.Contains(brain.asked, agent.ShownEnd+"\nsaid by job:code-1") {
		t.Errorf("the item's last turns did not go with the ask: %q", brain.asked)
	}
	if got := proposed(under); len(got) != 0 {
		t.Errorf("an answer in words proposed %+v", got)
	}
	// With no card, and from a window that shows no proposals, nothing is proposed and the job is still not answered.
	for _, body := range []string{`{"question":"yes"}`, strings.Replace(under, `,"proposes":true`, "", 1)} {
		if got := proposed(body, card, job); len(got) != 0 {
			t.Errorf("the ask %s proposed %+v", body, got)
		}
	}
}
