package memory

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"google.golang.org/genai"

	"june/internal/tracker"
)

func TestAttributeThreadsReadsAnAnswerInParts(t *testing.T) {
	var asked string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		asked = string(body)
		const answer = `{"threads":[{"id":3,"subject":"garden plan","kind":"project"}],"identity":[]}`
		var parts []*genai.Part
		for i := 0; i < len(answer); i += 20 {
			parts = append(parts, &genai.Part{Text: answer[i:min(i+20, len(answer))]})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(genai.GenerateContentResponse{Candidates: []*genai.Candidate{{Content: &genai.Content{Parts: parts}}}})
	}))
	defer srv.Close()
	client, err := genai.NewClient(context.Background(), &genai.ClientConfig{APIKey: "test", Backend: genai.BackendGeminiAPI, HTTPOptions: genai.HTTPOptions{BaseURL: srv.URL}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := (&GeminiSummarizer{client: client}).AttributeThreads(context.Background(), []tracker.Activity{{App: "Editor", Title: "plan"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Threads) != 1 || got.Threads[0].ID != 3 {
		t.Errorf("threads = %+v", got.Threads)
	}
	if !strings.Contains(asked, "responseSchema") {
		t.Error("the model was not told the shape to answer in")
	}
}
