package agent

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"june/internal/config"
)

// The card tool proposes with the ask's own item and question whatever the model passes, only the buttons that kind of card has, and never calls a send; with no card in front, as in voice, it proposes nothing.
func TestCardProposesAndSendsNothing(t *testing.T) {
	a := &Agent{AnswerJob: func(id, text, question string) error {
		t.Fatalf("an answer was sent to %s: %q", id, text)
		return nil
	}}
	var got []Proposal
	under := func(item string) context.Context {
		return WithProposer(WithUnderItem(WithShownItem(t.Context(), item, "Ship it?")), func(p Proposal) { got = append(got, p) })
	}
	takes := map[string]string{"session:": "answer later", "job:": "answer later", "draft:": "reword later", "review:": "later", "task:": "later"}
	for kind, dos := range takes {
		for _, do := range []string{"answer", "reword", "later", "send"} {
			got = nil
			item := kind + "7"
			out := a.card(under(item), map[string]any{"do": do, "text": " yes ", "item": "session:other", "question": "made up", "id": "other"})
			if !strings.Contains(dos, do) {
				if !strings.HasPrefix(out, "error") || len(got) != 0 {
					t.Errorf("%s on %s proposed %v: %s", do, item, got, out)
				}
				continue
			}
			want := Proposal{Do: do, Item: item, Question: "Ship it?", Text: "yes"}
			if do == "later" {
				want.Text = ""
			}
			if strings.HasPrefix(out, "error") || len(got) != 1 || got[0] != want {
				t.Errorf("%s on %s: got %v, want %v: %s", do, item, got, want, out)
			}
		}
	}
	for _, text := range []string{" ", strings.Repeat("a\n", cardTextMax)} {
		if out := a.card(under("job:7"), map[string]any{"do": "answer", "text": text}); !strings.HasPrefix(out, "error") || len(got) != 0 {
			t.Errorf("an empty or overlong answer was proposed: %s", out)
		}
	}
	for name, ctx := range map[string]context.Context{
		"a voice turn":          WithProposer(WithShownItem(t.Context(), "", ""), func(p Proposal) { got = append(got, p) }),
		"a box with no card":    WithProposer(WithUnderItem(WithShownItem(t.Context(), "", "")), func(p Proposal) { got = append(got, p) }),
		"an ask with no window": WithUnderItem(WithShownItem(t.Context(), "job:7", "Ship it?")),
	} {
		if out := a.card(ctx, map[string]any{"do": "later"}); !strings.HasPrefix(out, "error") || len(got) != 0 {
			t.Errorf("%s proposed %v: %s", name, got, out)
		}
	}
}

// Only the first proposal of an ask reaches the window, whatever the later ones ask for.
func TestCardProposesOncePerAsk(t *testing.T) {
	var got []Proposal
	ctx := WithProposer(WithUnderItem(WithShownItem(t.Context(), "job:7", "Ship it?")), func(p Proposal) { got = append(got, p) })
	a := &Agent{}
	if out := a.card(ctx, map[string]any{"do": "answer", "text": "yes"}); strings.HasPrefix(out, "error") {
		t.Fatalf("the first proposal was refused: %s", out)
	}
	for _, do := range []string{"later", "answer"} {
		if out := a.card(ctx, map[string]any{"do": do, "text": "no"}); !strings.HasPrefix(out, "error") {
			t.Errorf("a second proposal (%s) was taken: %s", do, out)
		}
	}
	if len(got) != 1 || got[0].Text != "yes" {
		t.Errorf("proposed %+v", got)
	}
}

// The card tool is offered only to an ask typed under a card, through the one list every typed brain reads, and never to a voice session.
func TestCardIsOfferedOnlyUnderACard(t *testing.T) {
	a := &Agent{}
	names := func(ctx context.Context) string { return strings.Join(declNames(a.offered(ctx)), " ") + " " }
	under := WithUnderItem(WithShownItem(t.Context(), "session:7", "Go on?"))
	if !strings.Contains(names(under), " card ") {
		t.Errorf("an ask under a card is not offered the card tool: %s", names(under))
	}
	for name, ctx := range map[string]context.Context{"no box": WithShownItem(t.Context(), "", ""), "a box with no card": WithUnderItem(WithShownItem(t.Context(), "", "")), "an unattended ask": t.Context()} {
		if strings.Contains(names(ctx), " card ") {
			t.Errorf("%s is offered the card tool", name)
		}
	}
	for _, tool := range liveTools() {
		if strings.Contains(" "+strings.Join(declNames(tool.FunctionDeclarations), " ")+" ", " card ") {
			t.Error("a voice session is offered the card tool")
		}
	}
}

// Under a card, the Gemini loop and the loop a local server and Codex share both tell the model of the card tool and run its call, which proposes with the ask's own item; with no card neither names it.
func TestCardReachesTheGeminiLoopAndALocalServer(t *testing.T) {
	var bodies []string
	replies := func(call, words string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			bodies = append(bodies, string(raw))
			w.Header().Set("Content-Type", "application/json")
			if len(bodies) == 1 {
				io.WriteString(w, call)
				return
			}
			io.WriteString(w, words)
		}))
	}
	gemini := replies(`{"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"name":"card","args":{"do":"later","item":"job:other"}}}]}}]}`, `{"candidates":[{"content":{"role":"model","parts":[{"text":"Put off."}]}}]}`)
	defer gemini.Close()
	server := replies(`{"choices":[{"message":{"content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"card","arguments":"{\"do\":\"later\",\"item\":\"job:other\"}"}}]}}]}`, `{"choices":[{"message":{"content":"Put off."}}]}`)
	defer server.Close()
	geminiBaseURL = gemini.URL
	t.Cleanup(func() { geminiBaseURL = "" })
	s := ModelServer{Address: server.URL + "/v1", Model: "m"}
	asks := map[string]func(ctx context.Context) error{
		"gemini": func(ctx context.Context) error {
			_, err := NewAgent(nil, nil, &toolTestBrain{}, nil, "test-key").askText(ctx, config.TextModel, nil, "not now")
			return err
		},
		"a local server": func(ctx context.Context) error {
			_, err := NewAgent(nil, nil, &toolTestBrain{}, nil, "").askWithTools(ctx, toolModel{ProviderServer, s.Model, s.round}, nil, "not now")
			return err
		},
	}
	for name, ask := range asks {
		var got []Proposal
		propose := func(p Proposal) { got = append(got, p) }
		bodies = nil
		if err := ask(WithProposer(WithUnderItem(WithShownItem(t.Context(), "session:7", "Go on?")), propose)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if want := (Proposal{Do: "later", Item: "session:7", Question: "Go on?"}); !strings.Contains(bodies[0], `"card"`) || len(got) != 1 || got[0] != want {
			t.Errorf("%s under a card: proposed %v, told of card %v", name, got, strings.Contains(bodies[0], `"card"`))
		}
		bodies = nil
		if err := ask(WithProposer(WithShownItem(t.Context(), "", ""), propose)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if strings.Contains(bodies[0], `"card"`) || len(got) != 1 {
			t.Errorf("%s under no card: proposed %v, told of card %v", name, got, strings.Contains(bodies[0], `"card"`))
		}
	}
}
