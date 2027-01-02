package ipc

import (
	"slices"
	"testing"

	"june/internal/agent"
	"june/internal/config"
)

// Whatever is signed in, the second brain is never the tool's own, never Grok unless it was picked, and is found whenever another one is there.
func TestSecondBrain(t *testing.T) {
	t.Cleanup(agent.ResetRouter)
	ids := []string{agent.ProviderGemini, agent.ProviderCodex, agent.ProviderAgy, agent.ProviderClaude, agent.ProviderGrok}
	cfg := config.JuneConfig{BrainModels: map[string]string{"gemini": "g", "antigravity": "a", "codex": "c", "claude": "l"}}
	for set := range 1 << len(ids) {
		for _, picked := range []string{"", config.BrainGrokCLI} {
			agent.ResetRouter()
			agent.SetProviderReady(agent.ProviderServer, false)
			agent.SetPreferredProvider(picked)
			var in []string
			for i, id := range ids {
				agent.SetProviderReady(id, set>>i&1 == 1)
				if set>>i&1 == 1 && (id != agent.ProviderGrok || picked != "") {
					in = append(in, id)
				}
			}
			for _, tool := range []string{"claude", "codex"} {
				c, name := SecondBrain(cfg, tool)
				others := slices.DeleteFunc(slices.Clone(in), func(id string) bool { return id == tool })
				id := agent.RouterID(c.Provider)
				if (name == "") != (len(others) == 0) || name != "" && (!slices.Contains(others, id) || c.Model != cfg.BrainModels[defaultBrainID(c.Provider)]) {
					t.Fatalf("signed in %v, picked %q, beside %s: %q on %+v", in, picked, tool, name, c)
				}
			}
		}
	}
	// Another service set to one of the tool's own models is no second opinion.
	agent.ResetRouter()
	for _, id := range append(ids, agent.ProviderServer) {
		agent.SetProviderReady(id, id == agent.ProviderAgy)
	}
	cfg.BrainModels["antigravity"] = "claude-large"
	if _, name := SecondBrain(cfg, "claude"); name != "" {
		t.Fatalf("beside claude: %q", name)
	}
	if _, name := SecondBrain(cfg, "codex"); name == "" {
		t.Fatal("beside codex: none")
	}
}
