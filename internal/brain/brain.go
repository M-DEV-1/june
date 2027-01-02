// Package brain is June's one-shot text seam: one prompt in, one answer out, with a choice of backend behind it.
// It exists so the duties that only need a prompt answered — the meeting minutes and the personal context updater — can run on the Gemini API or on the Claude Code login the machine already has, without either of them knowing which. The voice assistant is not one of these duties: that is a bidirectional Gemini Live session and stays on genai.
package brain

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"time"

	"june/internal/agent"
	"june/internal/config"
	"june/internal/hide"
	"june/internal/spend"

	"google.golang.org/genai"
)

// ErrNoBackend is what every call to a brain built for a provider this package has no code for comes back with. It exists because the alternative — quietly answering on the Gemini API instead — spends the metered free tier the user picked another brain to avoid and sends the prompt to a provider they did not choose. RoutedFor treats it as a reason to hand the prompt on to the next provider without marking this one as refusing, so a caller that cannot build Codex still gets its duty answered.
var ErrNoBackend = errors.New("this brain has no backend on this machine")

// ErrLocalFailure marks a failure that happened on this machine before a request could have reached the provider, so the daily quota counter knows to hand back the slot it reserved. It is only ever wrapped into another error and matched with errors.Is.
var ErrLocalFailure = errors.New("the call never reached the provider")

// failing returns a Brain that answers every prompt with err and calls nothing. Input: the error to return. Output: that Brain.
func failing(err error) Brain {
	return func(context.Context, string) (string, error) { return "", err }
}

// Brain answers one prompt in one call. It is the exact shape of the recorder's minutes seam, so any of the constructors below can be assigned straight to it.
type Brain func(ctx context.Context, prompt string) (string, error)

// FromConfig returns the backend cfg names, given the Gemini API key for the default path.
// An empty provider is the Gemini API, so a config file written before this block existed keeps working exactly as it did. One June does not know is an error.
// asker is optional and only ever read for config.BrainCodex: it is how a caller that already holds an *agent.Agent (the daemon, wrapping it as agent.CodexBrain) lets this provider answer through the user's ChatGPT login; a caller with no asker to give, such as the meeting-minutes recorder, omits it and gets a brain that fails with ErrNoBackend.
// Every call is filed in the token ledger under the duty its context names.
// Private values are hidden from every provider except one on the owner's own computer or network.
func FromConfig(cfg config.BrainConfig, apiKey string, asker ...CodexAsker) Brain {
	hosted := backend(cfg, apiKey, asker...)
	provider := cmp.Or(agent.RouterID(cfg.Provider), cfg.Provider, agent.ProviderGemini)
	model, _ := GeminiModelFor(cfg)
	return spend.Wrap(provider, cmp.Or(model, cfg.Model), func(ctx context.Context, prompt string) (string, error) {
		if cfg.Provider == config.BrainServer && agent.ConfiguredServer().Near() {
			return hosted(ctx, prompt)
		}
		answer, err := hide.Call(ctx, prompt, func(hidden string) (string, error) { return hosted(ctx, hidden) })
		if errors.Is(err, hide.ErrNotSent) {
			return "", fmt.Errorf("%w: %w", ErrLocalFailure, err)
		}
		return answer, err
	})
}

// backend is FromConfig without the hiding.
func backend(cfg config.BrainConfig, apiKey string, asker ...CodexAsker) Brain {
	timeout := cfg.TimeoutSeconds
	if timeout <= 0 {
		timeout = config.DefaultBrainTimeoutSeconds
	}
	switch cfg.Provider {
	case config.BrainClaudeCLI:
		// cfg.Model rides through to `--model`, so the writing duties can be pinned to a cheaper tier than the login's default.
		return ClaudeCLI(cmp.Or(cfg.Binary, "claude"), cfg.Model, timeout)
	case config.BrainAgyCLI:
		// cfg.Model rides through to --model, the same way it does for claude.
		return AgyCLI(cmp.Or(cfg.Binary, "agy"), timeout, cfg.Model)
	case config.BrainGrokCLI:
		return GrokCLI(cmp.Or(cfg.Binary, "grok"), timeout, cfg.Model)
	case config.BrainCodex:
		if len(asker) > 0 && asker[0] != nil {
			return FromAsker(asker[0])
		}
		return failing(fmt.Errorf("%w: the codex brain answers through a ChatGPT asker and this caller supplied none", ErrNoBackend))
	case config.BrainServer:
		return func(ctx context.Context, prompt string) (string, error) {
			ctx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
			defer cancel()
			s := agent.ConfiguredServer()
			s.Model = cmp.Or(cfg.Model, s.Model)
			return s.Text(ctx, prompt, nil)
		}
	case "", config.BrainGeminiAPI:
	default:
		return failing(fmt.Errorf("%w: june-config.json names %q", ErrNoBackend, cfg.Provider))
	}
	return GeminiAPI(apiKey, cmp.Or(cfg.Model, config.TextModel), timeout)
}

// GeminiAPI answers with one non-streaming GenerateContent call, the same shape memory.GeminiSummarizer uses for its background summaries. This is what June has always done and stays the default.
// Input: the API key, the model name, and a hard timeout in seconds — passed to the SDK as HTTPOptions.Timeout, which is what it puts on the request's own context. Output: the answer text.
// The timeout is not optional comfort: the caller's context is the daemon's root context, which never ends, and the SDK's own http.Client has no timeout, so a connection that dies silently (a suspend, a Wi-Fi drop mid-TLS) used to block the proactive scheduler's single goroutine until the daemon was restarted.
func GeminiAPI(apiKey, model string, timeoutSeconds int) Brain {
	if timeoutSeconds <= 0 {
		timeoutSeconds = config.DefaultBrainTimeoutSeconds
	}
	timeout := time.Duration(timeoutSeconds) * time.Second
	return func(ctx context.Context, prompt string) (string, error) {
		if apiKey == "" {
			return "", fmt.Errorf("%w: no GEMINI_API_KEY, cannot generate text (whatever was to be summarised is still on disk)", ErrLocalFailure)
		}
		client, err := genai.NewClient(ctx, &genai.ClientConfig{
			APIKey:      apiKey,
			Backend:     genai.BackendGeminiAPI,
			HTTPOptions: genai.HTTPOptions{Timeout: &timeout},
		})
		if err != nil {
			return "", fmt.Errorf("%w: gemini client: %v", ErrLocalFailure, err)
		}
		resp, err := client.Models.GenerateContent(ctx, model, genai.Text(prompt), nil)
		if err != nil {
			return "", fmt.Errorf("generate: %w", err)
		}
		spend.ReportGemini(ctx, resp.UsageMetadata)
		text := resp.Text()
		if text == "" {
			return "", fmt.Errorf("gemini returned no text")
		}
		return text, nil
	}
}

// GeminiModelFor says whether cfg is answered by the Gemini API, and by which model, so WithDailyQuota never counts a call that went elsewhere. Input: the BrainConfig FromConfig would build a brain from. Output: the model, and false for any other provider.
func GeminiModelFor(cfg config.BrainConfig) (model string, ok bool) {
	if cfg.Provider != "" && cfg.Provider != config.BrainGeminiAPI {
		return "", false
	}
	return cmp.Or(cfg.Model, config.TextModel), true
}
