// Package hide replaces private values in text with stand-ins such as "Person_1" before background text goes to a hosted model, and puts the real values back into the answer. The table that links the two lives in memory for one call and is never logged.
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

// standIn matches a stand-in exactly as Text writes it, so ordinary words such as "account 2" are never taken for one.
var standIn = regexp.MustCompile(`(?:Secret|Email|Account|Phone|Person|Address|Birthday)_\d+`)

var nameWord = regexp.MustCompile(`[\p{L}\p{M}\p{N}_]+`)

// span is one private value: the bytes from start to end and the kind of its stand-in.
type span struct {
	start, end int
	kind       string
}

// fold drops the invisible format characters of text and writes the digits of every script as 0 to 9. Output: the folded text and, for each of its bytes and its end, the place in text it came from.
func fold(text string) (string, []int) {
	out, at := make([]byte, 0, len(text)), make([]int, 0, len(text)+1)
	for i, r := range text {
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

// Text replaces every private value the rules find in text, the people named, and the spans that find, when it is not nil, returns for the folded text. Output: the text to send and the table of stand-in to real value. The same value always gets the same stand-in, and a stand-in the text already contains is never used.
func Text(text string, people []string, find func(string) ([]span, error)) (string, map[string]string, error) {
	original := text
	text, at := fold(text)
	var spans []span
	if find != nil {
		found, err := find(text)
		if err != nil {
			return "", nil, err
		}
		spans = found
		for _, s := range found {
			if s.kind == "Person" {
				people = append(people, nameWord.FindAllString(text[s.start:s.end], -1)...)
			}
		}
	}
	// One and two letters are too short to be hidden wherever they stand, except in Chinese and Japanese names.
	people = slices.DeleteFunc(slices.Compact(slices.Sorted(slices.Values(people))), func(n string) bool {
		return utf8.RuneCountInString(n) < 3 && !(utf8.RuneCountInString(n) == 2 && len(n) == 6)
	})
	spans = append(spans, anywhere(text, people)...)
	for _, r := range rules {
		for _, m := range r.find.FindAllStringSubmatchIndex(text, -1) {
			spans = append(spans, span{m[len(m)-2], m[len(m)-1], r.kind})
		}
	}
	spans = join(text, spans)
	for i, s := range spans {
		spans[i].start, spans[i].end = at[s.start], at[s.end]
	}
	text = original

	taken := map[string]bool{}
	for _, s := range standIn.FindAllString(text, -1) {
		taken[s] = true
	}
	people = nil
	for _, s := range spans {
		if v := text[s.start:s.end]; s.kind == "Person" && !slices.Contains(people, v) {
			people = append(people, v)
		}
	}
	table, names, count := map[string]string{}, map[string]string{}, map[string]int{}
	var out strings.Builder
	done := 0
	for _, s := range spans {
		value := text[s.start:s.end]
		if s.kind == "Person" {
			value = fullName(value, people)
		}
		name := names[value]
		for name == "" || taken[name] {
			count[s.kind]++
			name = fmt.Sprintf("%s_%d", s.kind, count[s.kind])
		}
		names[value], table[name] = name, value
		out.WriteString(text[done:s.start] + name)
		done = s.end
	}
	return out.String() + text[done:], table, nil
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

// fullName returns the one longer name in people that contains name as whole words, so "Asha" and "Asha Rao" share a stand-in. With no such name, or two people called Asha, it returns name.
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

// Restore puts the real values of table back in place of their stand-ins. Inside a JSON object or list, alone or in the middle of prose, the values are escaped so it still parses.
// A bracket that opens no JSON makes the rest of its line prose, and after 100 of those the rest of the text is, so a text full of brackets costs no more than a plain one.
func Restore(text string, table map[string]string) string {
	var out strings.Builder
	for misses := 0; misses < 100; {
		start := strings.IndexAny(text, "{[")
		if start < 0 {
			break
		}
		out.WriteString(putBack(text[:start], table, false))
		text = text[start:]
		var v json.RawMessage
		dec := json.NewDecoder(strings.NewReader(text))
		inJSON := dec.Decode(&v) == nil
		size := int(dec.InputOffset())
		if !inJSON {
			misses++
			if size = strings.IndexByte(text, '\n'); size < 0 {
				break
			}
		}
		out.WriteString(putBack(text[:size], table, inJSON))
		text = text[size:]
	}
	return out.String() + putBack(text, table, false)
}

// putBack is Restore for a piece of text that is all JSON or all prose.
func putBack(text string, table map[string]string, inJSON bool) string {
	return standIn.ReplaceAllStringFunc(text, func(name string) string {
		value, ok := table[name]
		if !ok {
			return name
		}
		if inJSON {
			quoted, _ := json.Marshal(value)
			value = string(quoted[1 : len(quoted)-1])
		}
		return value
	})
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

// Call sends prompt to a hosted model with its private values hidden and returns the answer with them restored. With the hide_private setting off the prompt goes as it is. While the name-finding model is not installed only the format rules and the people June knows are hidden, which the log says once.
func Call(ctx context.Context, prompt string, send func(string) (string, error)) (string, error) {
	cfg, _ := config.ReadConfig()
	if !cfg.Brain.HidesPrivate() {
		return send(prompt)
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
	hidden, table, err := Text(prompt, people, find)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrNotSent, err)
	}
	answer, err := send(hidden)
	return Restore(answer, table), err
}
