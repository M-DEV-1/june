package work

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"june/internal/hide"
)

// claudeLine writes one record as Claude Code does: the owner's message, the harness's own user record, or the tool's reply.
func claudeLine(kind, origin, said string) string {
	content, _ := json.Marshal(said)
	rec := map[string]any{"type": kind, "message": map[string]any{"content": json.RawMessage(content), "stop_reason": "end_turn"}}
	if origin != "" {
		rec["origin"] = map[string]string{"kind": origin}
	}
	line, _ := json.Marshal(rec)
	return string(line) + "\n"
}

// The end of a long session is read whole and in order from the end of its file: lines kept, the harness's text left out, words such as "card" and "password" kept, and only the value of a key taken out.
func TestLastTurnsKeepTheTextAndLoseOnlySecretValues(t *testing.T) {
	key := "sk-" + strings.Repeat("a1B2", 6)
	reply := "This pull request changes the card game's scoring.\n- the password reset page is untouched\n- deploy used " + key + "\n\nShould I merge PR #881?"
	var b strings.Builder
	// A file far longer than what is read, so the read starts inside a record.
	for b.Len() < 3*endBytes {
		b.WriteString(claudeLine("assistant", "", strings.Repeat("old ", 500)))
	}
	b.WriteString(claudeLine("user", "human", "open the PR for the scoring fix\nand tell me when it is ready"))
	b.WriteString(claudeLine("user", "", "<system-reminder>the harness wrote this</system-reminder>"))
	b.WriteString(claudeLine("assistant", "", reply))
	path := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	turns := lastTurns(path, "They wrote:", "The tool replied:")
	t.Logf("read the end of %d MB in %s", b.Len()>>20, time.Since(start))
	if n := len([]rune(turns)); n > endRunes {
		t.Fatalf("%d characters", n)
	}
	if !strings.HasSuffix(turns, "They wrote:\nopen the PR for the scoring fix\nand tell me when it is ready\n\nThe tool replied:\n"+reply) || strings.Contains(turns, "harness") {
		t.Fatalf("turns end with %q", turns[max(0, len(turns)-400):])
	}
	safe := hide.Secrets(turns)
	if strings.Contains(safe, key) || !strings.HasSuffix(safe, strings.Replace(reply, key, hide.SecretGone, 1)) {
		t.Fatalf("after the secrets were taken out: %q", safe[max(0, len(safe)-300):])
	}
}
