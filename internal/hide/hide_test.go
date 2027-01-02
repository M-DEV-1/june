package hide

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"june/internal/config"
)

// hidden returns what a fresh table sends for text, and the table.
func hidden(text string, words []string, find func(string) ([]span, error)) (string, *Table) {
	table := newTable(words, find)
	sent, _ := table.Hide(text)
	return sent, table
}

// TestText checks that each kind of value is gone from the sent text and comes back whole, and that text with nothing private is sent unchanged.
func TestText(t *testing.T) {
	private := map[string]string{
		"mail %s today":                       "asha.k+bills@example.co.in",
		"UPI %s pe bhej do":                   "asha.k@okbank",
		"call %s after six":                   "+91 98450 12345",
		"mera number %s hai":                  "98765 43210",
		"ring %s, please":                     "(415) 555-0137",
		"card %s expires soon":                "4111 1111 1111 1111",
		"transfer to a/c %s now":              "50100234567",
		"mail %s now":                         "a@b.co",
		"Authorization: Bearer %s":            "abc123.def-456",
		`{"ssn":"%s"}`:                        "123456789",
		"ssn %s":                              "123 45 6789",
		"code %s end":                         "9 8 7 6 5 4 3 2 1 0",
		"फोन %s है":                           "९८७६५ ४३२१०",
		"dial %s today":                       "98765.43210",
		"ring %s at noon":                     "98765\u200b43210",
		"// TODO(%s): fix":                    "tomasz",
		"PAN %s":                              "ABCPK1234F",
		"IBAN %s, thanks":                     "GB29 NWBK 6016 1331 9268 19",
		"export OPENAI_API_KEY=%s":            "sk-proj-Ab12Cd34Ef56Gh78",
		"DB_PASSWORD=%s":                      "correct-horse",
		"SECRET_KEY_BASE=%s":                  "plainwords",
		"DB_PASS=%s":                          "plainwords",
		"the wifi password is %s":             "mango-tree-77",
		"Your OTP is %s. Do not share it":     "483920",
		"postgres://admin:%s@db.internal:543": "s3cret",
	}
	for format, value := range private {
		text := strings.Replace(format, "%s", value, 1)
		sent, table := hidden(text, nil, nil)
		if strings.Contains(sent, value) || len(table.values) != 1 {
			t.Errorf("%q was sent as %q with table %v", text, sent, table.values)
		}
		if got, _ := table.Restore(sent); got != text {
			t.Errorf("%q came back as %q", text, got)
		}
	}
	for _, text := range []string{
		"2026-11-02 14:03:22 INFO server listening on 127.0.0.1:8080",
		"Accuracy went from 0.8123 to 0.8457 after 120000 steps",
		"npm warn deprecated inflight@1.0.6: this module is not supported",
		"The password is wrong and the token expired",
		"MAX_TOKENS=4096 TESTS_PASSED: 2140 BYPASS_CACHE=true KEYWORDS=alpha",
		"The card game keeps a key: value list and reads 1500 tokens: enough to pass",
	} {
		if sent, _ := hidden(text, nil, nil); sent != text {
			t.Errorf("%q was changed to %q", text, sent)
		}
	}
}

// TestStandIns checks that a repeated value keeps one stand-in, that a word that looks like a stand-in is kept apart, and that ten or more stand-ins do not mix.
func TestStandIns(t *testing.T) {
	text := "Phone_1 is the old handset. "
	for i := range 12 {
		text += "+91 98450 123" + string(rune('0'+i/10)) + string(rune('0'+i%10)) + ", "
	}
	text += "again +91 98450 12300"
	sent, table := hidden(text, nil, nil)
	if table.values["Phone_1"] != "Phone_1" || len(table.values) != 13 || strings.Count(sent, "Phone_2,") != 1 || !strings.HasSuffix(sent, "again Phone_2") {
		t.Errorf("sent %q with table %v", sent, table.values)
	}
	if got, _ := table.Restore(sent); got != text {
		t.Errorf("came back as %q", got)
	}
}

// known is a finder that reports the places of names in the text, as the model would.
func known(names ...string) func(string) ([]span, error) {
	return func(text string) ([]span, error) {
		var spans []span
		for _, n := range names {
			i := strings.Index(text, n)
			spans = append(spans, span{i, i + len(n), "Person"})
		}
		return spans, nil
	}
}

// TestPeople checks that the spellings of one person share a number, that a name found once or known to June is hidden everywhere in any case and script, and how a stand-in may come back.
func TestPeople(t *testing.T) {
	text := "Asha Rao called Ravi Nair and Ravi Shah. Asha paid, Ravi did not mark asha. 王伟说 Иван"
	sent, table := hidden(text, []string{"王伟", "Иван"}, known("Asha Rao", "Ravi Nair", "Ravi Shah"))
	if want := "Person_1 called Person_2 and Person_3. Person_1b paid, Person_4 did not mark asha. Person_5说 Person_6"; sent != want {
		t.Errorf("sent %q, want %q", sent, want)
	}
	if got, _ := table.Restore("Person_2 said person 1 and Person 3; call_Person_1_v2 Person_9"); got != "Ravi Nair said person 1 and Person 3; call_Asha Rao_v2 Person_9" {
		t.Errorf("restored %q", got)
	}
}

// TestTable checks that a person keeps the stand-in from one text to the next, that JSON around a web address stays JSON, that a name behind an escaped line break is found, and that a stand-in nobody was given is reported.
func TestTable(t *testing.T) {
	table := newTable([]string{"Asha", "asha"}, known())
	address := "https://files.example/asha/lease?token=ab12cd34&v=2"
	quoted, _ := json.Marshal([]string{"Hi\nAsha here", address})
	first, _ := table.Hide(string(quoted))
	table.find = known("Asha Rao")
	second, _ := table.Hide("Asha Rao wrote Person_1 and Person_8")
	if strings.Contains(first, "sha") || strings.Contains(first, "ab12cd34") || second != "Person_1b wrote Person_3 and Person_4" {
		t.Fatalf("sent %q and %q", first, second)
	}
	var sent []string
	json.Unmarshal([]byte(first), &sent)
	args, err := table.RestoreArgs(map[string]any{"url": sent[1], "query": "Person_1b, Person_3, Person_4"})
	if err != nil || args["url"] != address || args["query"] != "Asha Rao, Person_1, Person_8" {
		t.Errorf("restored %v: %v", args, err)
	}
	for text, want := range map[string]string{"both Person_1s, Person_1's": "both Ashas, Asha's", "ask Person_9": "", "Person_1x": "", "Person_1bc": ""} {
		if got, err := table.Restore(text); (err == nil) != (want != "") || err == nil && got != want {
			t.Errorf("%q was restored as %q: %v", text, got, err)
		}
	}
}

// TestRoundTrip checks that whatever the texts, the people and the places the model reports, each text of a table comes back exactly, and that JSON stays JSON.
func TestRoundTrip(t *testing.T) {
	names := []string{"Asha", "asha", "Asha Rao", "Rao", "ASHA", "Ravi Nair", "Ravi", "Иван", "王伟", "World", "Hello World"}
	parts := append([]string{" ", " ", "-", "/", "_", ".", "\n", "\\", "\"", "'", "<", "&", "\u200b", "\u2028", "\xff", "{", "}", "[", "x", "7", "९", "\\n", "\\u0026", "b", "s ",
		"https://files.example/", "?token=ab12cd34&v=2", "/home/asha/Hello-World.txt", "C:\\Users\\asha\\new", "asha.rao@example.com", "+91 98450 12345", "password: ", "12 Elm Row, ",
		"Person_1", "Person_1b", "Person_2", "Person_\u200b1", "Person_１", "Secret_१", "Per\u200bson_1b", "Person_", "Phone_1s", "func Asha() { return \"x\" }", "4111 1111 1111 1111", "TODO(ravi)"}, names...)
	kinds := []string{"Person", "Address", "Secret"}
	for seed := range uint64(20_000) {
		r := rand.New(rand.NewPCG(seed, 0))
		table := newTable(names[:r.IntN(len(names))], func(text string) ([]span, error) {
			var spans []span
			for n := r.IntN(4); n > 0 && text != ""; n-- {
				if from := r.IntN(len(text)); utf8.RuneStart(text[from]) {
					to := from + r.IntN(min(len(text)-from, 20)) + 1
					for to < len(text) && !utf8.RuneStart(text[to]) {
						to++
					}
					spans = append(spans, span{from, to, kinds[r.IntN(len(kinds))]})
				}
			}
			return spans, nil
		})
		var texts, sent []string
		for range 3 {
			text := ""
			for range 1 + r.IntN(12) {
				text += parts[r.IntN(len(parts))]
			}
			if r.IntN(2) == 0 {
				quoted, _ := json.Marshal([]string{text})
				text = string(quoted)
			}
			hidden, _ := table.Hide(text)
			texts, sent = append(texts, text), append(sent, hidden)
		}
		for i, text := range texts {
			if folded, _ := fold(sent[i]); slices.ContainsFunc(standIn.FindAllString(folded, -1), func(name string) bool { return !strings.Contains(sent[i], name) }) {
				t.Fatalf("seed %d: %q was sent as %q, with a look-alike in it", seed, text, sent[i])
			}
			got, err := table.Restore(sent[i])
			if got != text || err != nil {
				t.Fatalf("seed %d: %q was sent as %q and came back as %q: %v", seed, text, sent[i], got, err)
			}
		}
		for name, value := range table.values {
			var back []string
			if text, _ := table.Restore(`["` + name + `"]`); json.Unmarshal([]byte(text), &back) != nil {
				t.Fatalf("seed %d: %q does not fit into JSON", seed, value)
			}
		}
	}
}

// TestCall checks that nothing is sent when the installed model cannot run, and that the setting turns hiding off.
func TestCall(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("JUNE_DATA_DIR", dir)
	for name, data := range map[string]string{"models/smart-pii-redactor-v1-q8_0.gguf": "", "llama.cpp/llama-server": "", "june-config.json": "{}"} {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755)
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	Use(Local{
		Begin:  func(context.Context, string, string) (string, func(), error) { return "", nil, errors.New("no") },
		People: func(context.Context) []string { return nil },
	})
	defer local.Store(nil)
	sent := ""
	send := func(p string) (string, error) { sent = p; return p, nil }
	if _, err := Call(t.Context(), "call Asha", send); !errors.Is(err, ErrNotSent) || sent != "" {
		t.Errorf("sent %q, error %v", sent, err)
	}
	if err := os.WriteFile(config.ConfigPath(), []byte(`{"brain":{"hide_private":false}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if Call(t.Context(), "call Asha", send); sent != "call Asha" {
		t.Errorf("with the setting off, sent %q", sent)
	}
}

// TestClassifyTimeout checks that a model that does not answer ends the call with nothing sent.
func TestClassifyTimeout(t *testing.T) {
	stuck := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	}))
	defer stuck.Close()
	defer func(d time.Duration) { classifyWithin = d }(classifyWithin)
	classifyWithin = 20 * time.Millisecond
	table := newTable(nil, func(text string) ([]span, error) { return classify(t.Context(), stuck.URL, text) })
	if sent, err := table.Hide("call Asha"); !errors.Is(err, ErrNotSent) || sent != "" {
		t.Errorf("sent %q: %v", sent, err)
	}
}

// TestFold checks that the decimal digits of every script become 0 to 9 in order.
func TestFold(t *testing.T) {
	n := 0
	for r := rune(0); r <= unicode.MaxRune; r++ {
		if unicode.IsDigit(r) {
			if got, _ := fold(string(r)); got != string(rune('0'+n%10)) {
				t.Errorf("%U became %q", r, got)
			}
			n++
		}
	}
}

// A value that stands earlier in the same match is not taken for the secret itself.
func TestSecretsTakesOutTheValueAndNotItsTwin(t *testing.T) {
	for text, want := range map[string]string{
		"postgres://admin:admin@db.example/x":       "postgres://admin:" + SecretGone + "@db.example/x",
		"password: password1 and token=password123": "password: " + SecretGone + " and token=" + SecretGone,
	} {
		if got := Secrets(text); got != want {
			t.Errorf("%q became %q, want %q", text, got, want)
		}
	}
}
