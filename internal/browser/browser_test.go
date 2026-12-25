package browser

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// A job that waits keeps its page, and a page closed after the long wait leaves behind what was filled in, secrets apart.
func TestWaitingJobKeepsItsPage(t *testing.T) {
	if _, err := exec.LookPath("google-chrome"); err != nil {
		t.Skip("needs Chrome")
	}
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<title>Trip</title><input aria-label=Name><input type=password value=hidden1>`)
	}))
	defer site.Close()
	b := New(t.TempDir())
	defer b.Close()
	tab := b.NewTab(site.URL)
	if err := tab.Open(t.Context(), site.URL); err != nil {
		t.Fatal(err)
	}
	page, err := tab.Read(t.Context())
	if err != nil || len(page.Nodes) == 0 {
		t.Fatal(page, err)
	}
	if err := tab.Type(t.Context(), page.Nodes[0].Ref, "Zed Quill", true); err != nil {
		t.Fatal(err)
	}
	b.used = time.Now().Add(-holdClose / 2)
	b.expire()
	if tab.Gone() {
		t.Fatal("the page was closed while its job waited")
	}
	b.used = time.Now().Add(-holdClose)
	b.expire()
	if !tab.Gone() {
		t.Fatal("the page stayed open past the limit")
	}
	if page, err = tab.Read(t.Context()); err != nil || page.Title != "Trip" {
		t.Fatal(page, err)
	}
	if lost := tab.Lost(); !strings.Contains(lost, "Name: Zed Quill") || strings.Contains(lost, "hidden1") {
		t.Fatalf("lost: %q", lost)
	}
}
