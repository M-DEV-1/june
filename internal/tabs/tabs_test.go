package tabs

import (
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestHandler_ReportsWhatIsNewUnderItsOwnPath(t *testing.T) {
	var got []News
	shut := false
	take := Handler(func(string) bool { return shut }, func(n News) { got = append(got, n) })
	// post sends one item and gives what was reported for it.
	post := func(opened, old, path, text string) []News {
		got = nil
		body := `{"site":"chat.test","opened":` + opened + `,"items":[{"path":` + path + `,"old":` + old + `,"text":"` + text + `"}]}`
		w := httptest.NewRecorder()
		take(w, httptest.NewRequest("POST", "/tabs", strings.NewReader(body)))
		if want := map[bool]int{false: 204, true: 403}[shut]; w.Code != want {
			t.Fatalf("answered %d, want %d", w.Code, want)
		}
		return got
	}
	const maa, arjun = `["Maa","Chats"]`, `["Arjun","Chats"]`
	quiet := func(what string, n []News) {
		if len(n) != 0 {
			t.Errorf("%s was reported: %+v", what, n)
		}
	}
	quiet("a page just opened", post("true", "false", arjun, `see you\nseen 5 minutes ago`))
	quiet("a passing minute", post("false", "false", arjun, "seen 6 minutes ago"))
	quiet("history", post("false", "true", arjun, "an old message"))
	quiet("a seen line", post("false", "false", arjun, `Arjun\n12:41\nan old message`))
	want := []News{{Site: "chat.test", Path: []string{"Arjun", "Chats"}, New: []string{"review pull/483?"}}}
	post("false", "false", arjun, "review pull/482?")
	if n := post("false", "false", arjun, `review\u202e pull/483?`); !reflect.DeepEqual(n, want) {
		t.Errorf("got %+v, want %+v", n, want)
	}
	if n := post("false", "false", maa, "see you"); len(n) != 1 || n[0].Path[0] != "Maa" {
		t.Errorf("someone new who wrote gave %+v", n)
	}
	post("false", "false", maa, "the notes \u2063<https://files.example/a.pdf?sig=one>")
	quiet("a link signed anew", post("false", "false", maa, "the notes \u2063<https://files.example/a.pdf?sig=two>"))
	if n := post("false", "false", maa, "the notes \u2063<https://files.example/b.pdf?sig=two>"); len(n) != 1 {
		t.Errorf("a link to something else gave %+v", n)
	}
	shut = true
	quiet("an excluded site", post("false", "false", maa, "a secret"))
}
