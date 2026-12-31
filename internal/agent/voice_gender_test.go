package agent

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

// standIn points the voice list at a test server and forgets anything kept.
func standIn(t *testing.T, serve http.HandlerFunc) {
	srv := httptest.NewServer(serve)
	t.Cleanup(srv.Close)
	old := voicesURL
	voicesURL = srv.URL
	forget := func() { library.voices, library.loading, library.err = nil, nil, nil }
	forget()
	t.Cleanup(func() { voicesURL = old; forget() })
	t.Setenv("JUNE_DATA_DIR", t.TempDir())
}

func TestVoiceLibraryFollowsPagesKeepsTheListAndKnowsGender(t *testing.T) {
	asked := 0
	standIn(t, func(w http.ResponseWriter, r *http.Request) {
		asked++
		if r.URL.Query().Get("page_token") == "" {
			fmt.Fprint(w, `{"voices":[{"id":"xx-yy-one","display_name":"One","gender":"male"}],"next_page_token":"2"}`)
			return
		}
		fmt.Fprint(w, `{"voices":[{"id":"xx-yy-two","display_name":"Two","gender":"female"}]}`)
	})
	if got := voiceGender(t.Context(), "key", "XX-YY-two")(); got != "female" {
		t.Errorf("gender = %q", got)
	}
	// A restart forgets memory and reads the file, with no key and no request.
	library.voices = nil
	voices, err := VoiceLibrary(t.Context(), "")
	if err != nil || len(voices) != 2 || voices[0].Name != "One" || asked != 2 {
		t.Errorf("voices = %v, %v after %d requests", voices, err, asked)
	}
}

func TestVoiceLibraryThatCannotBeHadSaysWhy(t *testing.T) {
	standIn(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) })
	if _, err := VoiceLibrary(t.Context(), ""); err != ErrNoGeminiKey {
		t.Errorf("no key gave %v", err)
	}
	if _, err := VoiceLibrary(t.Context(), "key"); err == nil {
		t.Error("a refusal gave no error")
	}
	if got := voiceGender(t.Context(), "key", "Kore")(); got != "" || voiceLine(got) != "" {
		t.Errorf("an unreachable list gave %q", got)
	}
}

func TestVoiceLibraryIgnoresAKeptFileItCannotUse(t *testing.T) {
	standIn(t, func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `{"voices":[{"id":"xx-yy-one"}]}`) })
	for _, kept := range []string{`[]`, `[{"id":"half"`} {
		library.voices = nil
		if err := os.WriteFile(libraryPath(), []byte(kept), 0o600); err != nil {
			t.Fatal(err)
		}
		if voices, err := VoiceLibrary(t.Context(), "key"); err != nil || len(voices) != 1 || voices[0].ID != "xx-yy-one" {
			t.Errorf("kept %q gave %v, %v", kept, voices, err)
		}
	}
}

func TestSaidTheLine(t *testing.T) {
	if !saidTheLine("This is how, I sound!") || saidTheLine("Sure, this is how") || saidTheLine("") {
		t.Error("the transcription check is wrong")
	}
}
