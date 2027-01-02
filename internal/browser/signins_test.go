package browser

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Every site that got a cookie while the sign-in window was open is remembered, whichever of the two cookie files holds it.
func TestSignInsAreRememberedFromBothCookieFiles(t *testing.T) {
	b := New(t.TempDir())
	opened := time.Now()
	for path, host := range map[string]string{"Default/Cookies": "www.example.com", "Default/Network/Cookies": ".login.example.org"} {
		file := filepath.Join(b.profile, path)
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		db, err := sql.Open("sqlite", file)
		if err != nil {
			t.Fatal(err)
		}
		before, after := opened.Add(-time.Hour).UnixMicro()+11644473600e6, opened.Add(time.Minute).UnixMicro()+11644473600e6
		if _, err := db.Exec(`CREATE TABLE cookies (host_key TEXT, creation_utc INTEGER); INSERT INTO cookies VALUES ('old.test.com', ?), (?, ?)`, before, host, after); err != nil {
			t.Fatal(err)
		}
		db.Close()
	}
	if err := b.recordSignIns(opened); err != nil {
		t.Fatal(err)
	}
	got := Logins(b.profile)
	if len(got) != 2 || got["example.com"] != Window || got["example.org"] != Window {
		t.Errorf("remembered %v", got)
	}
}
