// Package spend files what each model call June makes on her own costs, under the name of the duty behind it, and never the words of a prompt.
package spend

import (
	"cmp"
	"context"
	"time"
	"unicode/utf8"

	"google.golang.org/genai"
)

// Use is what one call cost. In includes Cached. Estimated means the provider gave no numbers, so they come from the length of the text.
type Use struct {
	Purpose, Provider, Model string
	In, Cached, Out          int
	Estimated                bool
	Took                     time.Duration
}

// Record files one call. The daemon sets it before any duty starts.
var Record = func(Use) {}

type purposeKey struct{}
type useKey struct{}

// For names the duty behind the calls made with the returned context. The first name stays, so a duty wins over the brain it was handed.
func For(ctx context.Context, purpose string) context.Context {
	if ctx.Value(purposeKey{}) != nil {
		return ctx
	}
	return context.WithValue(ctx, purposeKey{}, purpose)
}

// Named is ask with its calls filed under purpose.
func Named[F ~func(context.Context, string) (string, error)](purpose string, ask F) F {
	return func(ctx context.Context, prompt string) (string, error) { return ask(For(ctx, purpose), prompt) }
}

// Report adds what a provider said one request cost to the call ctx belongs to. Zeros are no report, and an empty model keeps the one Wrap was given.
func Report(ctx context.Context, model string, in, cached, out int) {
	if u, ok := ctx.Value(useKey{}).(*Use); ok && in+out > 0 {
		u.In, u.Cached, u.Out, u.Estimated = u.In+in, u.Cached+cached, u.Out+out, false
		if model != "" {
			u.Model = model
		}
	}
}

// ReportGemini is Report for the Gemini API, which bills thinking as output.
func ReportGemini(ctx context.Context, md *genai.GenerateContentResponseUsageMetadata) {
	md = cmp.Or(md, &genai.GenerateContentResponseUsageMetadata{})
	Report(ctx, "", int(md.PromptTokenCount), int(md.CachedContentTokenCount), int(md.CandidatesTokenCount+md.ThoughtsTokenCount))
}

// Wrap is ask with every call filed, except one that failed and reported nothing.
func Wrap[F ~func(context.Context, string) (string, error)](provider, model string, ask F) F {
	return func(ctx context.Context, prompt string) (string, error) {
		u := &Use{Purpose: "unnamed", Provider: provider, Model: model, Estimated: true}
		if purpose, ok := ctx.Value(purposeKey{}).(string); ok {
			u.Purpose = purpose
		}
		start := time.Now()
		answer, err := ask(context.WithValue(ctx, useKey{}, u), prompt)
		u.Took = time.Since(start)
		if u.Estimated && err != nil {
			return answer, err
		}
		if u.Estimated {
			u.In, u.Out = utf8.RuneCountInString(prompt)/4, utf8.RuneCountInString(answer)/4
		}
		Record(*u)
		return answer, err
	}
}
