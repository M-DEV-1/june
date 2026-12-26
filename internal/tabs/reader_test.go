package tabs

import (
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// read runs reader.js on a page in a headless browser with an empty profile, and returns what it sent. Input: the page's body, and a script that runs after the reader has had its first look.
func read(t *testing.T, body, script string) string {
	t.Helper()
	browser, err := exec.LookPath("google-chrome")
	if err != nil {
		if browser, err = exec.LookPath("chromium"); err != nil {
			t.Skip("no browser to run reader.js in")
		}
	}
	reader, err := extension.ReadFile("extension/reader.js")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	page := filepath.Join(dir, "page.html")
	html := `<!doctype html><meta charset="utf-8"><body>` + body + `<script>
const sent = [];
window.chrome = { runtime: { sendMessage: async (m) => (sent.push(m), "taken") } };
</script><script>` + string(reader) + `</script><script>` + script + `
setTimeout(() => { const out = document.createElement("pre"); out.textContent = "SENT" + btoa(unescape(encodeURIComponent(JSON.stringify(sent)))) + "END"; document.documentElement.append(out); }, 60000);
</script>`
	if err := os.WriteFile(page, []byte(html), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), browser, "--headless", "--disable-gpu", "--no-first-run", "--user-data-dir="+dir, "--virtual-time-budget=120000", "--dump-dom", "file://"+page)
	cmd.Env = append(os.Environ(), "HOME="+dir, "XDG_CONFIG_HOME="+dir, "XDG_CACHE_HOME="+dir)
	out, err := cmd.Output()
	if err != nil {
		t.Skipf("the browser did not run: %v", err)
	}
	_, after, _ := strings.Cut(string(out), "<pre>SENT")
	encoded, _, ok := strings.Cut(after, "END</pre>")
	if !ok {
		t.Fatalf("no result in %s", out)
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestReader_GivesTheAddressOfALink(t *testing.T) {
	got := read(t, `<p>review <a href="https://code.example/acme/api/pull/7">this <b>PR</b></a> please</p><p><a href="https://code.example/">https://code.example</a></p><p><a href="#m1">at noon</a></p><p><a href="https://code.example/`+strings.Repeat("a", 300)+`">a long one</a></p>`, "")
	// JSON.stringify in the browser leaves angle brackets as they are.
	if !strings.Contains(got, "review this PR \u2063<https://code.example/acme/api/pull/7> please") {
		t.Errorf("the address did not travel with its words: %s", got)
	}
	if strings.Count(got, "https://") != 2 || strings.Contains(got, "#m1") {
		t.Errorf("an address was added that says nothing new: %s", got)
	}
}

func TestReader_AClickDoesNotTakeAMessageForHistory(t *testing.T) {
	// The page was opened long ago when the message arrives, and the owner clicks it before the reader has sent it.
	got := read(t, `<ul><li id="chat"><h3>Ines</h3></li></ul>`, `
const real = Date.now;
setTimeout(() => {
  Date.now = () => real() + 100000;
  document.getElementById("chat").insertAdjacentHTML("beforeend", "<p>are the tide tables ready?</p>");
  setTimeout(() => dispatchEvent(new Event("pointerdown")), 1000);
}, 100);`)
	if !strings.Contains(got, `"opened":false,"items":[{"path":["Ines"],"old":false,"text":"\nare the tide tables ready?"}]`) {
		t.Errorf("the message was sent as text of a page just opened: %s", got)
	}
}
