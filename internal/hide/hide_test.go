package hide

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode"

	"june/internal/config"
)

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
		"the wifi password is %s":             "mango-tree-77",
		"Your OTP is %s. Do not share it":     "483920",
		"postgres://admin:%s@db.internal:543": "s3cret",
	}
	for format, value := range private {
		text := strings.Replace(format, "%s", value, 1)
		sent, table, _ := Text(text, nil, nil)
		if strings.Contains(sent, value) || len(table) != 1 {
			t.Errorf("%q was sent as %q with table %v", text, sent, table)
		}
		if got := Restore(sent, table); got != text {
			t.Errorf("%q came back as %q", text, got)
		}
	}
	for _, text := range []string{
		"2026-11-02 14:03:22 INFO server listening on 127.0.0.1:8080",
		"Accuracy went from 0.8123 to 0.8457 after 120000 steps",
		"npm warn deprecated inflight@1.0.6: this module is not supported",
		"The password is wrong and the token expired",
	} {
		if sent, _, _ := Text(text, nil, nil); sent != text {
			t.Errorf("%q was changed to %q", text, sent)
		}
	}
}

// TestStandIns checks that a repeated value keeps one stand-in, that a stand-in already in the text is left alone, and that ten or more stand-ins do not mix.
func TestStandIns(t *testing.T) {
	text := "Phone_1 is the old handset. "
	for i := range 12 {
		text += "+91 98450 123" + string(rune('0'+i/10)) + string(rune('0'+i%10)) + ", "
	}
	text += "again +91 98450 12300"
	sent, table, _ := Text(text, nil, nil)
	if table["Phone_1"] != "" || len(table) != 12 || strings.Count(sent, "Phone_2,") != 1 || !strings.HasSuffix(sent, "again Phone_2") {
		t.Errorf("sent %q with table %v", sent, table)
	}
	if got := Restore(sent, table); got != text {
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

// TestPeople checks which names share a stand-in, that a name found once or known to June is hidden everywhere in any case and script, and how a stand-in may come back.
func TestPeople(t *testing.T) {
	text := "Asha Rao called Ravi Nair and Ravi Shah. Asha paid, Ravi did not mark asha. 王伟说 Иван"
	sent, table, _ := Text(text, []string{"王伟", "Иван"}, known("Asha Rao", "Ravi Nair", "Ravi Shah"))
	if want := "Person_1 called Person_2 and Person_3. Person_1 paid, Person_4 did not mark asha. Person_5说 Person_6"; sent != want {
		t.Errorf("sent %q, want %q", sent, want)
	}
	if got := Restore("Person_2 said person 1 and Person 3; call_Person_1_v2 Person_9", table); got != "Ravi Nair said person 1 and Person 3; call_Asha Rao_v2 Person_9" {
		t.Errorf("restored %q", got)
	}
}

// TestRestoreJSON checks that JSON inside prose or a fence still parses when a value holds a quote, a backslash or a line break.
func TestRestoreJSON(t *testing.T) {
	table := map[string]string{"Secret_1": "a\"b\\c\nd"}
	got := Restore("See [Secret_1]:\n```json\n{\"a\":[\"x Secret_1\"]}\n``` ok", table)
	var v struct{ A []string }
	body := got[strings.Index(got, "{") : strings.LastIndex(got, "}")+1]
	if err := json.Unmarshal([]byte(body), &v); err != nil || v.A[0] != "x "+table["Secret_1"] || !strings.HasPrefix(got, "See ["+table["Secret_1"]+"]") {
		t.Errorf("restored %q: %v", got, err)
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

// TestRestoreBrackets checks that a long text of brackets that open no JSON is restored in little time.
func TestRestoreBrackets(t *testing.T) {
	for _, line := range []string{"[", "[\n", "{\"a\":[\n"} {
		text := strings.Repeat(line, 100_000) + "Person_1"
		start := time.Now()
		got := Restore(text, map[string]string{"Person_1": "Asha"})
		if !strings.HasSuffix(got, "Asha") || time.Since(start) > 5*time.Second {
			t.Errorf("%q repeated took %v and ended in %q", line, time.Since(start), got[len(got)-8:])
		}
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
