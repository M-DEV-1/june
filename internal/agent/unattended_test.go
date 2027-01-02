package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"june/internal/config"
	"june/internal/db"
	"june/internal/hide"
	"june/internal/tracker"
)

// hideNames makes the given names known to the hiding, in a data folder of its own.
func hideNames(t *testing.T, names ...string) {
	t.Setenv("JUNE_DATA_DIR", t.TempDir())
	hide.Use(hide.Local{
		Begin:  func(context.Context, string, string) (string, func(), error) { return "", nil, errors.New("no model") },
		People: func(context.Context) []string { return names },
	})
	t.Cleanup(func() { hide.Use(hide.Local{People: func(context.Context) []string { return nil }}) })
}

// An unattended ask sends stand-ins at every round, runs its tools with the real values, takes no picture, and answers with the real values.
func TestUnattendedAsk_SendsNothingPrivate(t *testing.T) {
	hideNames(t, "Marisol", "Quint", "Tobias", "Wren")
	readyAll(t)
	reply := func(part string) string {
		return `{"candidates":[{"content":{"role":"model","parts":[` + part + `]}}]}`
	}
	rounds := []string{
		reply(`{"functionCall":{"name":"save_note","args":{"content":"Person_1 asked about Person_2"}}},{"functionCall":{"name":"save_note","args":{"content":"Person_77"}}}`),
		reply(`{"functionCall":{"name":"query_memory","args":{"query":"Person_2"}}},{"functionCall":{"name":"look","args":{}}}`),
		reply(`{"text":"Tell Person_1 to call Person_2 on Phone_1."}`),
	}
	var sent []string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		sent = append(sent, string(body))
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, rounds[len(sent)-1])
	}))
	defer backend.Close()
	geminiBaseURL = backend.URL
	t.Cleanup(func() { geminiBaseURL = "" })

	brain := &toolTestBrain{
		understanding:          "Works with Tobias Wren.",
		retrieveRelevantResult: []string{"Marisol Quint moved in May"},
		hybridHits:             []db.MemoryHit{{Source: "summary", Content: "Tobias Wren has the number +91 98450 12345"}},
	}
	a := NewAgent(nil, nil, brain, nil, "test-key")
	a.capture = func(context.Context) (tracker.Capture, error) {
		t.Error("a picture was taken")
		return tracker.Capture{}, nil
	}
	tr, err := a.AskUnattended(t.Context(), "Marisol Quint asks where Tobias Wren is")
	if err != nil || len(sent) != len(rounds) {
		t.Fatalf("%d requests, error %v", len(sent), err)
	}
	for i, body := range sent {
		for _, private := range []string{"Marisol", "Quint", "Tobias", "Wren", "98450"} {
			if strings.Contains(body, private) {
				t.Errorf("round %d sent %q", i, private)
			}
		}
	}
	if !strings.Contains(sent[2], "Phone_1") {
		t.Error("the tool result did not reach the model")
	}
	if want := "Tell Marisol Quint to call Tobias Wren on +91 98450 12345."; tr.Answer != want {
		t.Errorf("answered %q, want %q", tr.Answer, want)
	}
	if want := "Marisol Quint asked about Tobias Wren"; brain.loggedNoteContent != want {
		t.Errorf("the tool got %q, want %q", brain.loggedNoteContent, want)
	}
	if !strings.Contains(brain.capturedRetrieveFocus, "Tobias Wren") {
		t.Errorf("memory was asked for %q", brain.capturedRetrieveFocus)
	}
}

// A web search inside an unattended ask gets the stand-ins, and what it finds about them comes back under the same ones.
func TestUnattendedAsk_SearchesWithoutNames(t *testing.T) {
	hideNames(t, "Marisol")
	a := NewAgent(nil, nil, &toolTestBrain{}, nil, "")
	a.AllowEvalWrites()
	a.webSearch = func(_ context.Context, task string) (string, error) { return "found " + task + " and Marisol", nil }
	_, err := askHidden(t.Context(), "news on Marisol", func(ctx context.Context, _ string) (TurnTrace, error) {
		if got := a.evalExecute(ctx, "branch", map[string]any{"task": "Person_1", "where": "world"}); got != "found Person_1 and Person_1" {
			t.Errorf("the search gave %q", got)
		}
		return TurnTrace{}, nil
	})
	if err != nil {
		t.Error(err)
	}
}

// A tool result that cannot be hidden ends the ask, and neither it nor anything after it is sent.
func TestUnattendedAsk_StopsWhenHidingFails(t *testing.T) {
	hideNames(t)
	for _, name := range []string{"models/smart-pii-redactor-v1-q8_0.gguf", "llama.cpp/llama-server"} {
		path := filepath.Join(os.Getenv("JUNE_DATA_DIR"), name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, nil, 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	a := NewAgent(nil, nil, &toolTestBrain{}, nil, "")
	_, err := askHidden(t.Context(), "", func(ctx context.Context, _ string) (TurnTrace, error) {
		if got := a.evalExecute(ctx, "query_memory", map[string]any{"query": "rent"}); got != "" || ctx.Err() == nil {
			t.Errorf("the model would read %q, and the ask goes on: %v", got, ctx.Err() == nil)
		}
		return TurnTrace{}, ctx.Err()
	})
	if !errors.Is(err, hide.ErrNotSent) {
		t.Errorf("the ask failed with %v", err)
	}
}

// The owner's own server on this machine gets an unattended ask as it is.
func TestUnattendedAsk_IsNotHiddenFromTheOwnersServer(t *testing.T) {
	hideNames(t, "Marisol")
	sent := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		sent += string(body)
		fmt.Fprint(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	}))
	defer srv.Close()
	UseConfig(config.JuneConfig{ModelServer: srv.URL, BrainModels: map[string]string{ProviderServer: "m"}})
	t.Cleanup(func() { UseConfig(config.JuneConfig{}); ResetRouter() })
	if _, err := NewAgent(nil, nil, &toolTestBrain{}, nil, "").AskUnattended(t.Context(), "where is Marisol"); err != nil || !strings.Contains(sent, "Marisol") {
		t.Errorf("sent %q, error %v", sent, err)
	}
}
