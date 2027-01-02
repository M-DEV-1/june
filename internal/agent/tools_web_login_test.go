//go:build linux

package agent

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/sha1"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"june/internal/actjob"
	"june/internal/browser"
	"june/internal/db/dbtest"
)

const madeUpSecret = "invented-session-7f3a"

// madeUpBrave writes a Brave profile under a temporary HOME holding one login cookie for each host.
func madeUpBrave(t *testing.T, hosts ...string) {
	t.Setenv("HOME", t.TempDir())
	dir := filepath.Join(os.Getenv("HOME"), ".config/BraveSoftware/Brave-Browser/Default")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	store, err := sql.Open("sqlite", filepath.Join(dir, "Cookies"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	exec := func(query string, args ...any) {
		if _, err := store.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE TABLE meta(key, value)`)
	exec(`INSERT INTO meta VALUES('version','24')`)
	exec(`CREATE TABLE cookies(host_key, top_frame_site_key, name, value, encrypted_value, path, expires_utc, is_secure, is_httponly, samesite)`)
	key, _ := pbkdf2.Key(sha1.New, "peanuts", []byte("saltysalt"), 1, 16)
	block, _ := aes.NewCipher(key)
	for _, host := range hosts {
		sum := sha256.Sum256([]byte(host))
		plain := append(sum[:], madeUpSecret...)
		pad := aes.BlockSize - len(plain)%aes.BlockSize
		plain = append(plain, bytes.Repeat([]byte{byte(pad)}, pad)...)
		cipher.NewCBCEncrypter(block, bytes.Repeat([]byte(" "), aes.BlockSize)).CryptBlocks(plain, plain)
		exec(`INSERT INTO cookies VALUES(?,'','sid','',?,'/',15746918400000000,0,1,1)`, host, append([]byte("v10"), plain...))
	}
}

func TestBraveLoginIsTakenOnlyForTheAgreedSite(t *testing.T) {
	madeUpBrave(t, "127.0.0.1", "localhost")
	a := webAgent(t)
	profile := t.TempDir()
	a.Browser = browser.New(profile)
	t.Cleanup(a.Browser.Close)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		state := "Please sign in"
		if c, err := r.Cookie("sid"); err == nil && c.Value == madeUpSecret {
			state = "Signed in"
		}
		fmt.Fprintf(w, `<title>Account</title><button>%s at %s</button>`, state, r.Host)
	}))
	defer server.Close()
	agreed, other := server.URL, strings.Replace(server.URL, "127.0.0.1", "localhost", 1)
	var seen bytes.Buffer
	log.SetOutput(&seen)
	defer log.SetOutput(os.Stderr)
	shows := func(address, want string) {
		t.Helper()
		tab := a.Browser.NewTab(address)
		defer tab.Close()
		if err := tab.Open(t.Context(), address); err != nil {
			t.Fatal(err)
		}
		page, err := tab.Read(t.Context())
		if got := fmt.Sprint(page.Nodes); err != nil || !strings.Contains(got, want) {
			t.Fatalf("%s: want %q in %s %v", address, want, got, err)
		}
	}
	open := func(expect string) move {
		return move{tool: "open_url", args: map[string]any{"url": agreed}, expect: expect}
	}
	signIn := move{tool: "sign_in", args: map[string]any{"url": agreed}, expect: "sign"}
	for _, task := range []struct {
		answer, then string
		moves        []move
	}{
		{"no", "Please sign in", []move{open("Please sign in"), signIn, {tool: "open_url", args: map[string]any{"url": other}, expect: "localhost"}}},
		{"yes", "Signed in", []move{open("Please sign in"), signIn, signIn, open("Signed in")}},
	} {
		script := scriptedModel(task.moves)
		runner := actjob.New(dbtest.Open(t), a, map[string]actjob.Model{"script": script}, "script", nil)
		id, err := runner.Start(t.Context(), "use the sites at "+agreed+" and "+other, actjob.Opts{})
		if err != nil {
			t.Fatal(err)
		}
		var job actjob.Job
		for start := time.Now(); job.State != actjob.Done; time.Sleep(20 * time.Millisecond) {
			if job, err = runner.Job(t.Context(), id); err != nil || job.State == actjob.Failed || time.Since(start) > 30*time.Second {
				t.Fatal(job, err)
			}
			if job.State == actjob.Stuck {
				if !strings.Contains(job.Question, "Use your Brave login for 127.0.0.1?") {
					t.Fatal(job.Question)
				}
				_ = runner.Answer(id, task.answer, "")
			}
		}
		record, _ := json.Marshal(job)
		// Through the logger, whose lock the job's own late lines also take.
		log.Print(string(record))
		shows(agreed, task.then)
		shows(other, "Please sign in")
	}
	log.SetOutput(os.Stderr)
	if strings.Contains(seen.String(), madeUpSecret) || !strings.Contains(seen.String(), "copied the owner") {
		t.Fatalf("the cookie is in the record or log, or nothing was copied: %s", seen.String())
	}
	if err := browser.SetLogin(profile, "127.0.0.1", browser.Forgotten); err != nil {
		t.Fatal(err)
	}
	shows(agreed, "Please sign in")
	if left := browser.Logins(profile); len(left) != 0 {
		t.Fatal(left)
	}
}
