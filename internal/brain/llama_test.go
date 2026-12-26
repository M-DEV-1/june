package brain

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"june/internal/agent"
	"june/internal/config"
)

// The happy path: the server's OpenAI-shaped reply is read off its message content, and the request carries the shadow's required shape — a single user message, and thinking left enabled so the reasoning trace comes back too.
func TestLlamaServer_HappyPath(t *testing.T) {
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Fatalf("server could not decode the request body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"<thought>reasoning</thought>the answer"}}]}`))
	}))
	defer srv.Close()

	got, err := LlamaServer(srv.URL, 5)(context.Background(), "what happened tonight?")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "<thought>reasoning</thought>the answer" {
		t.Errorf("got %q, want the message content verbatim", got)
	}

	messages, _ := gotBody["messages"].([]any)
	if len(messages) != 1 {
		t.Fatalf("messages = %v, want exactly one", gotBody["messages"])
	}
	msg := messages[0].(map[string]any)
	if msg["role"] != "user" || msg["content"] != "what happened tonight?" {
		t.Errorf("message = %v, want the prompt as a single user message", msg)
	}
	kwargs, _ := gotBody["chat_template_kwargs"].(map[string]any)
	if kwargs["enable_thinking"] != true {
		t.Errorf("chat_template_kwargs = %v, want enable_thinking:true so the shadow's reasoning trace comes back", gotBody["chat_template_kwargs"])
	}
}

// A failed or empty reply is an error carrying the reason, never a silent empty answer.
func TestLlamaServer_FailuresAreErrors(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		wantErr string
	}{
		{"a non-2xx status names the status", http.StatusInternalServerError, "context size exceeded", "500"},
		{"no choices", http.StatusOK, `{"choices":[]}`, "no choices"},
		{"blank content", http.StatusOK, `{"choices":[{"message":{"content":"   "}}]}`, "no text"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.status)
				w.Write([]byte(tt.body))
			}))
			defer srv.Close()
			if _, err := LlamaServer(srv.URL, 5)(context.Background(), "x"); err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

// Background work meant for the owner's own server is never handed on to a hosted one, a duty pinned elsewhere included once the server is their choice.
func TestRoutedFor_StopsAtTheOwnersServer(t *testing.T) {
	agent.ResetRouter()
	t.Cleanup(agent.ResetRouter)
	for _, id := range []string{agent.ProviderServer, agent.ProviderClaude, agent.ProviderCodex, agent.ProviderGemini} {
		agent.SetProviderReady(id, true)
	}
	for _, tt := range []struct {
		picked, pinned string
		want           []string
	}{
		{"", "", []string{config.BrainServer}},
		{config.BrainClaudeCLI, config.BrainServer, []string{config.BrainServer}},
		{config.BrainServer, config.BrainClaudeCLI, []string{config.BrainServer}},
	} {
		agent.SetPreferredProvider(tt.picked)
		var asked []string
		RoutedFor(tt.pinned, func(provider string) Brain {
			asked = append(asked, provider)
			return failing(agent.ErrNoAnswer)
		})(t.Context(), "x")
		if !slices.Equal(asked, tt.want) {
			t.Errorf("picked %q, pinned %q: asked %v, want %v", tt.picked, tt.pinned, asked, tt.want)
		}
	}
}
