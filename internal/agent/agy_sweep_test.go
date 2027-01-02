package agent

import (
	"os"
	"path/filepath"
	"testing"
)

// The sweep removes copies of logins from June's own leftovers, and nothing through a link that another user of the machine left there.
func TestSweepAgyHomes_DoesNotFollowALink(t *testing.T) {
	tmp, own := t.TempDir(), t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("TMP", tmp)
	real := filepath.Join(own, "ipc-token")
	kept, linked := filepath.Join(tmp, agySessionHomePrefix+"a", ".gemini"), filepath.Join(tmp, agySessionHomePrefix+"b")
	for _, dir := range []string{kept, linked} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []string{real, filepath.Join(kept, "oauth_creds.json")} {
		if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(own, filepath.Join(linked, ".gemini")); err != nil {
		t.Skip("no links here:", err)
	}
	SweepAgyHomes()
	if _, err := os.Stat(real); err != nil {
		t.Error("a file behind a link was removed")
	}
	if _, err := os.Stat(filepath.Join(kept, "oauth_creds.json")); err == nil {
		t.Error("a copied login was left")
	}
}
