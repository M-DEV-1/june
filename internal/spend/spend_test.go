package spend

import (
	"context"
	"errors"
	"testing"
)

func TestWrapFilesEveryCallUnderTheOutermostName(t *testing.T) {
	var got Use
	Record = func(u Use) { got = u }
	t.Cleanup(func() { Record = func(Use) {} })
	silent := Wrap("local", "m", func(context.Context, string) (string, error) { return "eight ch", nil })
	counted := Wrap("claude", "", func(ctx context.Context, _ string) (string, error) {
		Report(ctx, "sonnet", 100, 80, 5)
		Report(ctx, "", 10, 0, 1)
		return "", errors.New("cut off")
	})
	refused := Wrap("gemini", "m", func(context.Context, string) (string, error) { return "", errors.New("429") })
	for want, call := range map[Use]func(context.Context, string) (string, error){
		{Purpose: "unnamed", Provider: "local", Model: "m", In: 3, Out: 2, Estimated: true}:  silent,
		{Purpose: "diary", Provider: "claude", Model: "sonnet", In: 110, Cached: 80, Out: 6}: Named("diary", Named("proactive", counted)),
		{}: refused,
	} {
		got = Use{}
		call(t.Context(), "twelve chars")
		if got.Took = 0; got != want {
			t.Errorf("filed %+v, want %+v", got, want)
		}
	}
}
