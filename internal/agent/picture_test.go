package agent

import (
	"context"
	"testing"

	"june/internal/tracker"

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
