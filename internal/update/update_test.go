//go:build !windows

package update

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const oldProgram, newProgram = "the June that is installed", "the June in the new release"

// served is what the fake GitHub answers with; each bad case changes one thing about a good release.
type served struct {
	tag, sums, digest, instURL string
	body                       string
	size                       int
	noSums, unwritable         bool
}

// loopback sends every request the updater makes to the test server, so nothing leaves the machine.
type loopback struct{ host string }

func (l loopback) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.URL = &url.URL{Scheme: "http", Host: l.host, Path: r.URL.Path, RawQuery: r.URL.RawQuery}
	return http.DefaultTransport.RoundTrip(r)
}

// update asks a June at version 1.0.0 to update itself from s. It returns the installed program afterwards, whether an installer was started, and what POST /update and the update's events said.
func update(t *testing.T, s served) (program string, started bool, said string) {
	download := "https://github.com/o/r/releases/download/" + s.tag + "/"
	if s.instURL == "" {
		s.instURL = download + installerAsset
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch filepath.Base(r.URL.Path) {
		case "latest":
			assets := fmt.Sprintf(`{"name":%q,"browser_download_url":%q,"size":%d,"digest":%q}`, installerAsset, s.instURL, s.size, s.digest)
			if !s.noSums {
				assets += fmt.Sprintf(`,{"name":%q,"browser_download_url":%q}`, sumsAsset, download+sumsAsset)
			}
			fmt.Fprintf(w, `{"tag_name":%q,"assets":[%s]}`, s.tag, assets)
		case sumsAsset:
			fmt.Fprint(w, s.sums)
		case installerAsset:
			w.Write([]byte(s.body))
		}
	}))
	t.Cleanup(srv.Close)

	exeDir, dataDir := t.TempDir(), t.TempDir()
	installed := filepath.Join(exeDir, "june.exe")
	if err := os.WriteFile(installed, []byte(oldProgram), 0o755); err != nil {
		t.Fatal(err)
	}
	if s.unwritable {
		// A file where the download folder belongs fails the same way for every user, root included.
		os.WriteFile(filepath.Join(dataDir, "update"), nil, 0o444)
	}

	oldTransport, oldCan, oldStart := client.Transport, canSelfInstall, startInstaller
	t.Cleanup(func() { client.Transport, canSelfInstall, startInstaller = oldTransport, oldCan, oldStart })
	client.Transport = loopback{strings.TrimPrefix(srv.URL, "http://")}
	canSelfInstall = func(string) bool { return true }
	done := make(chan string, 1)
	startInstaller = func(path, _ string) (func() error, error) {
		data, err := os.ReadFile(path)
		if err == nil {
			err = os.WriteFile(installed, data, 0o755)
		}
		started = true
		done <- "started"
		// The real installer stops June before this wait returns.
		return func() error { <-t.Context().Done(); select {} }, err
	}
	c := New(Options{DataDir: dataDir, ExeDir: exeDir, Version: "1.0.0", Repo: "o/r", Publish: func(_, _, text, detail string, failed bool) {
		if failed {
			done <- detail
		}
	}})

	c.Routes()["GET /update"](httptest.NewRecorder(), httptest.NewRequest("GET", "/update?refresh=1", nil))
	rec := httptest.NewRecorder()
	c.Routes()["POST /update"](rec, httptest.NewRequest("POST", "/update", nil))
	said = strconv.Itoa(rec.Code) + " " + rec.Body.String()
	if rec.Code == http.StatusAccepted {
		select {
		case said = <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("the update neither started an installer nor failed")
		}
	}
	got, err := os.ReadFile(installed)
	if err != nil {
		t.Fatal(err)
	}
	if left, _ := filepath.Glob(filepath.Join(dataDir, "update", "*.exe")); !started && len(left) > 0 {
		t.Errorf("a refused installer was left on disk: %v", left)
	}
	return string(got), started, said
}

func goodRelease() served {
	sum := fmt.Sprintf("%x", sha256.Sum256([]byte(newProgram)))
	return served{tag: "v1.1.0", body: newProgram, size: len(newProgram), digest: "sha256:" + sum, sums: sum + "  " + installerAsset + "\n"}
}

func TestGoodReleaseIsInstalled(t *testing.T) {
	if program, started, said := update(t, goodRelease()); !started || program != newProgram {
		t.Fatalf("started=%v program=%q said=%s", started, program, said)
	}
}

func TestBadReleaseLeavesTheInstalledProgramAlone(t *testing.T) {
	other := fmt.Sprintf("%x", sha256.Sum256([]byte("something else")))
	for name, c := range map[string]struct {
		spoil func(*served)
		want  string
	}{
		"wrong checksum":            {func(s *served) { s.sums, s.digest = other+"  "+installerAsset, "" }, "didn't match"},
		"altered download":          {func(s *served) { s.body = strings.ToUpper(s.body) }, "didn't match"},
		"no checksums file":         {func(s *served) { s.noSums = true }, "cannot_install"},
		"no checksum line":          {func(s *served) { s.sums = other + "  another.exe" }, "no line for"},
		"GitHub digest differs":     {func(s *served) { s.digest = "sha256:" + other }, "disagree"},
		"truncated download":        {func(s *served) { s.body = s.body[:5] }, "bytes"},
		"oversized download":        {func(s *served) { s.body += "more" }, "bytes"},
		"download from elsewhere":   {func(s *served) { s.instURL = "https://example.com/" + installerAsset }, "release page"},
		"equal version":             {func(s *served) { s.tag = "v1.0.0" }, "no_update"},
		"older version":             {func(s *served) { s.tag = "v0.9.0" }, "no_update"},
		"tag that is a path":        {func(s *served) { s.tag = "v9.0.0-../.." }, "no_update"},
		"no permission to download": {func(s *served) { s.unwritable = true }, "folder"},
	} {
		t.Run(name, func(t *testing.T) {
			s := goodRelease()
			c.spoil(&s)
			program, started, said := update(t, s)
			if started || program != oldProgram || !strings.Contains(said, c.want) {
				t.Fatalf("started=%v program=%q said=%s, want %q", started, program, said, c.want)
			}
		})
	}
}
