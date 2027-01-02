package agent

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"june/internal/config"
)

// A tool call goes through June's own loop and its result goes back paired by id, with the key on every request.
func TestModelServer_RunsTheToolLoop(t *testing.T) {
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(raw))
		if r.Header.Get("Authorization") != "Bearer k-1" || r.URL.Path != "/v1/chat/completions" {
			t.Errorf("asked %s with %q", r.URL.Path, r.Header.Get("Authorization"))
		}
		if len(bodies) == 1 {
			io.WriteString(w, `{"choices":[{"message":{"content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"shell_exec","arguments":"{\"command\":\"ls\"}"}},{"id":"c2","function":{"name":"shell_exec","arguments":"{}"}}]}}]}`)
			return
		}
		io.WriteString(w, `{"choices":[{"message":{"content":" Done. "}}],"usage":{"total_tokens":7}}`)
	}))
	defer srv.Close()
	a := NewAgent(nil, nil, &toolTestBrain{}, nil, "")
	s := ModelServer{Address: srv.URL + "/v1", Model: "m", Key: "k-1"}
	tr, err := a.askWithTools(t.Context(), toolModel{ProviderServer, s.Model, s.round}, nil, "list my files")
	if err != nil {
		t.Fatal(err)
	}
	if tr.Answer != "Done." || len(tr.ToolHops) != 1 || tr.Model != "server/m" || tr.Usage.Provider != ProviderServer || tr.Usage.TotalTokens != 7 {
		t.Errorf("trace = %+v", tr)
	}
	var second struct {
		Messages []struct {
			Role       string         `json:"role"`
			ToolCallID string         `json:"tool_call_id"`
			ToolCalls  []chatToolCall `json:"tool_calls"`
		} `json:"messages"`
	}
	if err := json.Unmarshal([]byte(bodies[1]), &second); err != nil {
		t.Fatal(err)
	}
	last := second.Messages[len(second.Messages)-2:]
	if last[0].Role != "assistant" || len(last[0].ToolCalls) != 1 || last[0].ToolCalls[0].ID != "c1" || last[1].Role != "tool" || last[1].ToolCallID != "c1" {
		t.Errorf("the call and its result went back as %+v", last)
	}
}

// A refusal says what the server said and never the key, no redirect is followed, an endless answer is cut, and a server that is off fails at once.
func TestModelServer_FailuresSayWhatToDo(t *testing.T) {
	for _, tt := range []struct {
		code       int
		body, want string
	}{
		{400, `{"error":{"message":"gemma does not support tools"}}`, "gemma does not support tools"},
		{401, "bad key k-secret", "refused the key"},
		{307, "", "model server: HTTP 307"},
		{200, `{"model":"` + strings.Repeat("x", serverReplyLimit), "could not read the answer"},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", "http://127.0.0.1:1/elsewhere")
			w.WriteHeader(tt.code)
			io.WriteString(w, tt.body)
		}))
		_, err := ModelServer{Address: srv.URL, Key: "k-secret"}.Text(t.Context(), "hi", nil)
		srv.Close()
		if err == nil || !strings.Contains(err.Error(), tt.want) || strings.Contains(err.Error(), "k-secret") {
			t.Errorf("%d: %v, want %q", tt.code, err, tt.want)
		}
	}
	start := time.Now()
	_, err := ModelServer{Address: "http://127.0.0.1:1/v1"}.Text(t.Context(), "hi", nil)
	var said *OwnerError
	if !errors.As(err, &said) || !strings.Contains(said.Say, "is not answering") || time.Since(start) > 4*time.Second {
		t.Errorf("a server that is off: %v after %s", err, time.Since(start))
	}
}

// An address with no scheme is encrypted unless it is on the owner's own network, and a key is never sent in clear text beyond it.
func TestServerAddress(t *testing.T) {
	for _, tt := range []struct{ typed, key, want string }{
		{"openrouter.ai/api/v1", "k", "https://openrouter.ai/api/v1"},
		{"localhost:11434", "k", "http://localhost:11434/v1"},
		{"192.168.1.9:8000/v1/", "k", "http://192.168.1.9:8000/v1"},
		{"[::1]:8080", "", "http://[::1]:8080/v1"},
		{"8.8.8.8:8000", "", "https://8.8.8.8:8000/v1"},
		{"http://example.com/v1", "k", ""},
		{"http://me:pw@localhost/v1", "", ""},
	} {
		if got, err := ServerAddress(tt.typed, tt.key); got != tt.want || (err == nil) != (tt.want != "") {
			t.Errorf("%s with key %q: %q, %v", tt.typed, tt.key, got, err)
		}
	}
}

// Nothing is asked after the owner's own server, a web lookup included, and a brain they picked themselves still goes ahead of it.
func TestRoute_StopsAtTheOwnersServer(t *testing.T) {
	readyAll(t)
	SetProviderReady(ProviderServer, true)
	if got := Route(Need{}); !slices.Equal(got, []string{ProviderServer}) {
		t.Errorf("nothing picked: %v", got)
	}
	if got := Route(Need{Web: true}); len(got) != 0 {
		t.Errorf("a web lookup: %v", got)
	}
	SetPreferredProvider(config.BrainClaudeCLI)
	if got := Route(Need{}); !slices.Equal(got, []string{ProviderClaude, ProviderServer}) {
		t.Errorf("Claude picked: %v", got)
	}
}

// A brain name June does not know is asked nowhere.
func TestRoute_RefusesAnUnknownBrain(t *testing.T) {
	readyAll(t)
	SetPreferredProvider("made-up")
	if asks, duties := Route(Need{}), RouteDuty(Need{}); len(asks)+len(duties) != 0 {
		t.Errorf("an unknown brain is answered by %v and %v", asks, duties)
	}
}

// A server that refuses a picture is asked the same round once more with words in its place.
func TestModelServer_AsksAgainWithoutAPicture(t *testing.T) {
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		asked = append(asked, string(raw))
		if strings.Contains(string(raw), "image_url") {
			http.Error(w, "image input is not supported", http.StatusBadRequest)
			return
		}
		io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	}))
	defer srv.Close()
	picture := map[string]any{"type": "message", "role": "user", "content": []map[string]any{{"image_url": "data:image/png;base64,AA=="}}}
	round, err := ModelServer{Address: srv.URL}.round(t.Context(), "", []any{picture}, nil, "", nil)
	if err != nil || round.Text != "ok" || len(asked) != 2 || !strings.Contains(asked[1], "cannot see") {
		t.Errorf("%q, %v after %v", round.Text, err, asked)
	}
}
