// Package hide replaces private values in text with stand-ins such as "Person_1" before background text goes to a hosted model, and puts the real values back into the answer. The table that links the two lives in memory for one call or ask and is never logged.
package hide

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
	"unicode/utf8"

	"june/internal/config"
	"june/internal/util"
)

// rules find private values by format. A rule with a group hides only the group, and where two rules overlap the match that starts first names the stand-in.
var rules = []struct {
	kind string
	find *regexp.Regexp
}{
	{"Secret", regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z ]*PRIVATE KEY-----`)},
	{"Secret", regexp.MustCompile(`\b(?:sk-|gh[pousr]_|github_pat_|glpat-|xox[abprs]-|AKIA|AIza)[\w-]{12,}|\beyJ[\w-]+\.[\w-]+\.[\w-]*`)},
	{"Secret", regexp.MustCompile(`://[^\s:/@]*:([^\s/@]+)@`)},
	{"Secret", regexp.MustCompile(`(?i)(?:\b|_)(?:password|passcode|passwd|pwd|secret|token|api[_ -]?key|access[_ -]?key)["']?\s*[:=]\s*["']?([^\s"',;]{4,})`)},
	{"Secret", regexp.MustCompile(`\b(?:[A-Z0-9]+_)*(?:KEY|PASS|SECRET|TOKEN|CREDENTIALS?)(?:_[A-Z0-9]+)*["']?\s*[:=]\s*["']?([^\s"',;]{4,})`)},
	{"Secret", regexp.MustCompile(`(?i)\bbearer\s+([\w.~+/=-]*\d[\w.~+/=-]*|[\w.~+/=-]{16,})`)},
	{"Secret", regexp.MustCompile(`(?i)\b(?:password|passcode|pwd|secret|token|api key|otp|pin|cvv|cvc)\b\s*(?:is\b|hai\b|[:=])?\s*([^\s"',;]*\d[^\s"',;]*)`)},
	{"Email", regexp.MustCompile(`[\w.+-]+@[A-Za-z][\w-]*(?:\.[\w-]+)*`)},
	{"Account", regexp.MustCompile(`\b[A-Z]{2}\d{2}(?: ?[A-Z0-9]{4}){3,7}(?: ?[A-Z0-9]{1,3})?\b`)},
	{"Account", regexp.MustCompile(`\b(?:\d{4}[ -]?){3}\d{1,7}\b|\b\d{4} \d{4} \d{4}\b|\b[A-Z]{5}\d{4}[A-Z]\b|\b[A-Z]{4}0[A-Z0-9]{6}\b|\b\d{3}-\d{2}-\d{4}\b`)},
	{"Account", regexp.MustCompile(`(?i)(?:\b|_)(?:a/c|account|acct|ssn|aadhaa?r|passport)\D{0,12}(\d(?:[ -]?\d){5,18})\b`)},
	{"Account", regexp.MustCompile(`\b\d(?: \d){8,}\b`)},
	{"Phone", regexp.MustCompile(`\+\d[\d ()-]{8,16}\d|\(?\b\d{3}\)?[ -]\d{3}-\d{4}\b|\b[6-9]\d{4}[ .]?\d{5}\b`)},
	{"Person", regexp.MustCompile(`\b(?:TODO|FIXME|HACK|XXX)\(@?([\p{L}\w.-]+)\)`)},
}

// SecretGone stands where Secrets took a value out.
const SecretGone = "[secret removed]"

// Secrets takes the secret values out of text and leaves every other word: keys, tokens, passwords with a value and account or card numbers, as the format rules find them. Input: any text. Output: the text with SecretGone in place of each value. It is for text the owner asked June to read, where names stay.
func Secrets(text string) string {
	for _, r := range rules {
		if r.kind != "Secret" && r.kind != "Account" {
			continue
		}
		found := r.find.FindAllStringSubmatchIndex(text, -1)
		// From the last to the first, so that what is still to be taken out keeps its place.
		for _, m := range slices.Backward(found) {
			text = text[:m[len(m)-2]] + SecretGone + text[m[len(m)-1]:]
		}
	}
	return text
}

// standIn matches a stand-in as Hide writes it, so ordinary words such as "account 2" are never taken for one. The letter tells the spellings of one person apart.
var standIn = regexp.MustCompile(`(?:Secret|Email|Account|Phone|Person|Address|Birthday)_\d+[a-z]*`)

// unsafe matches what JSON writes with a backslash. It is never part of a value, so that values fit into JSON and prose alike.
var unsafe = regexp.MustCompile(`\\(?:u[0-9A-Fa-f]{4}|["\\/bfnrt])?|["\x00-\x1f]`)

// escapes are the characters JSON writes in a longer form that would hide the start of a word.
var escapes = map[string]rune{`\n`: '\n', `\r`: '\r', `\t`: '\t', `\u0026`: '&'}

var wordRun = regexp.MustCompile(`^[0-9A-Za-z]*`)

var nameWord = regexp.MustCompile(`[\p{L}\p{M}\p{N}_]+`)

// span is one private value: the bytes from start to end and the kind of its stand-in.
type span struct {
	start, end int
	kind       string
}

// fold drops the invisible format characters of text, writes the digits of every script as 0 to 9 and undoes escapes. Output: the folded text and, for each of its bytes and its end, the place in text it came from.
func fold(text string) (string, []int) {
	out, at := make([]byte, 0, len(text)), make([]int, 0, len(text)+1)
	for i, size := 0, 0; i < len(text); i += size {
		var r rune
		r, size = utf8.DecodeRuneInString(text[i:])
		if r == '\\' {
			for long, short := range escapes {
				if strings.HasPrefix(text[i:], long) {
					r, size = short, len(long)
				}
			}
		}
		if unicode.Is(unicode.Cf, r) {
			continue
		}
		if r > unicode.MaxASCII && unicode.IsDigit(r) {
			r = asciiDigit(r)
		}
		out = utf8.AppendRune(out, r)
		for len(at) < len(out) {
			at = append(at, i)
		}
	}
	return string(out), append(at, len(text))
}

// asciiDigit turns a decimal digit of any script into 0 to 9. Unicode lists the digits of a script in order, so a digit is worth its distance from the start of its range.
func asciiDigit(r rune) rune {
	for _, b := range unicode.Nd.R16 {
		if rune(b.Lo) <= r && r <= rune(b.Hi) {
			return '0' + (r-rune(b.Lo))%10
		}
	}
	for _, b := range unicode.Nd.R32 {
		if rune(b.Lo) <= r && r <= rune(b.Hi) {
			return '0' + (r-rune(b.Lo))%10
		}
	}
	return r
}

// anywhere finds every place one of names stands, with its own capitals, so "Mark" does not hide "mark my words". A name with letters outside ASCII is found inside longer words too.
func anywhere(text string, names []string) []span {
	var parts []string
	for _, n := range names {
		if quoted := regexp.QuoteMeta(n); len(n) == utf8.RuneCountInString(n) {
			parts = append(parts, `\b`+quoted+`\b`)
		} else {
			parts = append(parts, quoted)
		}
	}
	if len(parts) == 0 {
		return nil
	}
	var spans []span
	for _, m := range regexp.MustCompile(strings.Join(parts, "|")).FindAllStringIndex(text, -1) {
		spans = append(spans, span{m[0], m[1], "Person"})
	}
	return spans
}

// Table hides the texts of one call or ask and restores what comes back. Each spelling of a value has its own stand-in in all of them, so a restored text is exactly what was hidden. A nil Table changes nothing.
type Table struct {
	mu sync.Mutex
	// find returns the private spans of a folded text. It is nil without the name-finding model.
	find func(string) ([]span, error)
	// words are hidden wherever they stand, and people are the names hidden so far.
	words, people []string
	// values holds the real value of each stand-in, names the stand-in of each value, and persons the first stand-in of each person by full name.
	values, names, persons map[string]string
	count                  map[string]int
}

func newTable(words []string, find func(string) ([]span, error)) *Table {
	return &Table{find: find, words: words, values: map[string]string{}, names: map[string]string{}, persons: map[string]string{}, count: map[string]int{}}
}

// Hide replaces every private value the rules find in text, the names of people known or found earlier, and what find returns. Output: the text to send, or ErrNotSent.
func (t *Table) Hide(text string) (string, error) {
	if t == nil || text == "" {
		return text, nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	original := text
	text, at := fold(text)
	var spans []span
	if t.find != nil {
		var err error
		if spans, err = t.find(text); err != nil {
			return "", fmt.Errorf("%w: %w", ErrNotSent, err)
		}
	}
	people := t.words
	for _, s := range spans {
		if s.kind == "Person" {
			people = append(people, nameWord.FindAllString(text[s.start:s.end], -1)...)
		}
	}
	// One and two letters are too short to be hidden wherever they stand, except in Chinese and Japanese names.
	people = slices.DeleteFunc(slices.Compact(slices.Sorted(slices.Values(people))), func(n string) bool {
		return utf8.RuneCountInString(n) < 3 && !(utf8.RuneCountInString(n) == 2 && len(n) == 6)
	})
	t.words = people
	spans = append(spans, anywhere(text, people)...)
	for _, r := range rules {
		for _, m := range r.find.FindAllStringSubmatchIndex(text, -1) {
			spans = append(spans, span{m[len(m)-2], m[len(m)-1], r.kind})
		}
	}
	// Words that already look like a stand-in are hidden themselves, so they come back as they were.
	for _, m := range standIn.FindAllStringIndex(text, -1) {
		kind, _, _ := strings.Cut(text[m[0]:m[1]], "_")
		spans = append(spans, span{m[0], m[1], kind})
	}
	// Each span is widened to the end of its run of letters and digits, so that no stand-in runs into the text after it.
	for i, s := range spans {
		spans[i].start, spans[i].end = at[s.start], at[s.end+len(wordRun.FindString(text[s.end:]))]
	}
	text = original
	spans = pieces(text, spans)
	for _, s := range spans {
		if v := text[s.start:s.end]; s.kind == "Person" && !slices.Contains(t.people, v) {
			t.people = append(t.people, v)
		}
	}
	// A person first met by a short name is still the same one when the full name turns up.
	for _, short := range t.people {
		if full := fullName(short, t.people); t.persons[full] == "" && t.persons[short] != "" {
			t.persons[full] = t.persons[short]
		}
	}
	var out strings.Builder
	done := 0
	for _, s := range spans {
		out.WriteString(text[done:s.start] + t.name(s.kind, text[s.start:s.end]))
		done = s.end
	}
	return out.String() + text[done:], nil
}

// spellings tells the model about stand-ins that mark one person.
const spellings = "Names were replaced by stand-ins. Those with the same number, with or without a letter behind it, are one person, so name them once."

// letters mark the further spellings of a person. There is no "s", which a model adds for a plural.
const letters = "bcdefghijklmnopqrtuvwxyz"

// name returns the stand-in of value. A new spelling of a known person gets that person's stand-in with the next free letter.
func (t *Table) name(kind, value string) string {
	name, full := t.names[value], ""
	if name != "" {
		return name
	}
	if kind == "Person" {
		full = fullName(value, t.people)
		if first := t.persons[full]; first != "" {
			for _, l := range letters {
				if n := first + string(l); name == "" && t.values[n] == "" {
					name = n
				}
			}
		}
	}
	if name == "" {
		t.count[kind]++
		name = fmt.Sprintf("%s_%d", kind, t.count[kind])
	}
	if full != "" && t.persons[full] == "" {
		t.persons[full] = name
	}
	t.names[value], t.values[name] = name, value
	return name
}

// pieces joins spans and leaves out what is unsafe.
func pieces(text string, spans []span) []span {
	var out []span
	for _, s := range join(text, spans) {
		from := s.start
		for _, m := range append(unsafe.FindAllStringIndex(text[s.start:s.end], -1), []int{s.end - s.start, 0}) {
			if s.start+m[0] > from {
				out = append(out, span{from, s.start + m[0], s.kind})
			}
			from = s.start + m[1]
		}
	}
	return out
}

// Restore puts the real values back into what a model wrote, and a plural "s" stays. The error names a stand-in that the model made up.
func (t *Table) Restore(text string) (string, error) {
	if t == nil {
		return text, nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	var err error
	text = standIn.ReplaceAllStringFunc(text, func(name string) string {
		if value := t.values[name]; value != "" {
			return value
		}
		if one := strings.TrimSuffix(name, "s"); t.values[one] != "" {
			return t.values[one] + "s"
		}
		err = fmt.Errorf("%s does not exist", name)
		return name
	})
	return text, err
}

// RestoreArgs is Restore for the arguments of a tool call.
func (t *Table) RestoreArgs(args map[string]any) (map[string]any, error) {
	if t == nil {
		return args, nil
	}
	written, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	text, err := t.Restore(string(written))
	if err != nil {
		return nil, err
	}
	var restored map[string]any
	return restored, json.Unmarshal([]byte(text), &restored)
}

// join sorts spans and merges those that overlap, and those of one kind with only spaces between them.
func join(text string, spans []span) []span {
	slices.SortStableFunc(spans, func(a, b span) int { return cmp.Compare(a.start, b.start) })
	var out []span
	for _, s := range spans {
		if n := len(out) - 1; n >= 0 && (s.start < out[n].end || s.kind == out[n].kind && strings.Trim(text[out[n].end:s.start], " ") == "") {
			out[n].end = max(out[n].end, s.end)
			continue
		}
		out = append(out, s)
	}
	return out
}

// fullName returns the one longer name in people that contains name as whole words, so "Asha" and "Asha Rao" count as one person. With no such name, or two people called Asha, it returns name.
func fullName(name string, people []string) string {
	full := name
	for _, p := range people {
		if len(p) > len(name) && strings.Contains(" "+strings.ToLower(p)+" ", " "+strings.ToLower(name)+" ") {
			if full != name {
				return name
			}
			full = p
		}
	}
	return full
}

// Local is what the daemon lends this package: the server of the name-finding model, and the people June already knows.
type Local struct {
	Begin  func(ctx context.Context, binary, model string) (url string, end func(), err error)
	People func(ctx context.Context) []string
}

var (
	local  atomic.Pointer[Local]
	warned atomic.Bool
	// ErrNotSent marks a prompt that was not sent because its names could not be hidden. Another provider would fail the same way.
	ErrNotSent = errors.New("the local model that hides names could not run, so nothing was sent")
)

// Use hands over the daemon's Local. Without it only the format rules run.
func Use(l Local) { local.Store(&l) }

// installed returns the llama-server program and the name-finding model, and whether both are there. The model is Mozilla's smart-pii-redactor-v1 without its last layer, converted for llama.cpp.
func installed(cfg config.JuneConfig) (binary, model string, ok bool) {
	model = filepath.Join(config.DataDir(), "models", "smart-pii-redactor-v1-q8_0.gguf")
	for _, binary = range []string{cfg.Embed.LlamaServer, cfg.LocalText.LlamaServer, filepath.Join(config.DataDir(), "llama.cpp", "llama-server"), filepath.Join(config.DataDir(), "llama.cpp", "llama-server.exe")} {
		if binary != "" && util.Exists(binary) {
			return binary, model, util.Exists(model)
		}
	}
	return "", model, false
}

// Ready reports whether names can be hidden on this machine.
func Ready(cfg config.JuneConfig) bool {
	_, _, ok := installed(cfg)
	return ok
}

// NewTable returns an empty table, or nil with the hide_private setting off. While the name-finding model is not installed only the format rules and the people June knows are hidden, which the log says once.
func NewTable(ctx context.Context) *Table {
	cfg, _ := config.ReadConfig()
	if !cfg.Brain.HidesPrivate() {
		return nil
	}
	var people []string
	var find func(string) ([]span, error)
	if l := local.Load(); l != nil {
		people = l.People(ctx)
		if binary, model, ok := installed(cfg); ok {
			find = func(text string) ([]span, error) {
				url, end, err := l.Begin(ctx, binary, model)
				if err != nil {
					return nil, err
				}
				defer end()
				return classify(ctx, url, text)
			}
		}
	}
	if find == nil && !warned.Swap(true) {
		slog.Warn("the model that finds names is not installed, so names and addresses leave with background text")
	}
	return newTable(people, find)
}

// Call sends prompt to a hosted model with its private values hidden and returns the answer with them restored.
func Call(ctx context.Context, prompt string, send func(string) (string, error)) (string, error) {
	table := NewTable(ctx)
	hidden, err := table.Hide(prompt)
	if err != nil {
		return "", err
	}
	if hidden != prompt {
		hidden = spellings + "\n\n" + hidden
	}
	answer, err := send(hidden)
	answer, _ = table.Restore(answer)
	return answer, err
}
