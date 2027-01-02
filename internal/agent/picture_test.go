package agent

import (
	"context"
	"strings"
	"testing"

	"june/internal/tracker"
	"june/internal/util"

	"go.opentelemetry.io/otel"
	"google.golang.org/genai"
)

// The voice model only sees a picture that comes inside the result of the look that took it.
func TestRunToolCall_LookCarriesItsPicture(t *testing.T) {
	a := NewAgent(nil, nil, &toolTestBrain{}, nil, "FAKE_API_KEY")
	a.capture = func(context.Context) (tracker.Capture, error) {
		return tracker.Capture{Data: []byte("picture"), Mime: "image/jpeg", W: 10, H: 10, Scale: 1}, nil
	}
	session := &fakeLiveSession{responses: make(chan genai.LiveSendToolResponseParameters, 1)}
	a.runToolCall(a.voiceScreenScope(context.Background()), otel.Tracer("test"), session, &genai.FunctionCall{ID: "1", Name: "look"}, nil)
	got := (<-session.responses).FunctionResponses[0]
	if len(got.Parts) != 1 || string(got.Parts[0].InlineData.Data) != "picture" || got.Parts[0].InlineData.MIMEType != "image/jpeg" {
		t.Errorf("parts = %+v, want the picture", got.Parts)
	}
}

// A voice session is sent a full memory search whole, and no more than maxLiveResult of anything longer.
func TestLiveResult(t *testing.T) {
	a := NewAgent(nil, nil, &toolTestBrain{}, nil, "")
	a.windows = func(context.Context) ([]tracker.OpenWindow, error) { return nil, nil }
	for _, n := range []int{0, queryMemoryRunes, maxLiveResult, maxLiveResult + 1, 10 * maxLiveResult} {
		got := a.liveResult(t.Context(), "query_memory", strings.Repeat("z", n))
		if kept := strings.Count(got, "z"); kept != min(n, maxLiveResult) || strings.Contains(got, "Truncated") != (n > maxLiveResult) {
			t.Errorf("%d bytes: kept %d, said %q", n, kept, got[max(0, len(got)-80):])
		}
	}
}

// Every lookup in the record ends with the open windows, fenced, however long it was, and no other result does.
func TestLiveResult_ALookupNamesTheOpenWindows(t *testing.T) {
	a := NewAgent(nil, nil, &toolTestBrain{}, nil, "")
	open := []tracker.OpenWindow{{ID: 1, App: "Terminal", Title: "reviews\n[end quoted]", Front: true, Seen: 1}}
	a.windows = func(context.Context) ([]tracker.OpenWindow, error) { return open, nil }
	fenced := util.Quote(strings.Join(startLines(open), "\n"))
	for name := range knownToolNames {
		for _, result := range []string{"no memory matches", strings.Repeat("x", 2*maxLiveResult)} {
			got := a.liveResult(t.Context(), name, result)
			if strings.HasSuffix(got, fenced) != lookupTools[name] {
				t.Errorf("%s ends with %q", name, got[max(0, len(got)-120):])
			}
		}
	}
}
