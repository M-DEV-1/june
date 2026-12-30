package agent

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestVoiceGenderIsLookedUpOnceAndNeverHoldsACall(t *testing.T) {
	asked, language := 0, ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		language = r.URL.Query().Get("language_code")
		fmt.Fprint(w, `{"voices":[{"id":"xx-yy-one","gender":"male"},{"id":"xx-yy-two","gender":"female"}]}`)
	}))
	defer srv.Close()
	defer func(u string) { voicesURL = u }(voicesURL)
	voicesURL = srv.URL
	for range 2 {
		if got := voiceGender(t.Context(), "key", "xx-yy-two", "xx-YY")(); got != "female" {
			t.Errorf("gender = %q", got)
		}
	}
	if asked != 1 || language != "xx-YY" {
		t.Errorf("asked %d times, for %q", asked, language)
	}
	voicesURL = "http://127.0.0.1:1"
	if got := voiceGender(t.Context(), "key", "Unknown", "")(); got != "" || voiceLine(got) != "" {
		t.Errorf("an unreachable list gave %q", got)
	}
}
