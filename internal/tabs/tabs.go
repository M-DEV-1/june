// Package tabs takes the text of web pages the owner allowed June to read in their own browser and finds what is new in it.
package tabs

import (
	"embed"
	"encoding/json"
	"hash/maphash"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"

	"june/internal/ipctoken"
	"june/internal/util"
)

//go:embed extension
var extension embed.FS

// Dir is where the browser loads the extension from. It is a plain folder in the home folder because a browser installed as a snap cannot read hidden ones.
func Dir() (string, error) {
	home, err := os.UserHomeDir()
	return filepath.Join(home, "june-tabs"), err
}

// TokenPath is the extension's own secret, which opens POST /tabs and nothing else.
func TokenPath(dir string) string { return filepath.Join(dir, "token") }

// Install writes the extension into dir, which only the owner may open, and a token when there is none yet.
func Install(dir string) error {
	if err := util.MkdirPrivate(dir); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0700); err != nil {
		return err
	}
	if token, _ := ipctoken.Read(TokenPath(dir)); token == "" {
		if _, err := ipctoken.Generate(TokenPath(dir)); err != nil {
			return err
		}
	}
	for _, name := range []string{"manifest.json", "reader.js", "worker.js"} {
		data, err := extension.ReadFile("extension/" + name)
		if err != nil {
			return err
		}
		if err := util.WriteFileAtomic(filepath.Join(dir, name), data, 0600); err != nil {
			return err
		}
	}
	return nil
}

const (
	placesMost = 1000
	seenMost   = 500
	linesMost  = 40
	lineRunes  = 1000
)

// News is what appeared in one place of a page. Site comes from the browser. Path names the place, innermost first, such as the entry of a list and the list's section, and is empty when the page does not tell.
// Path and New are the page's own words, which anyone who can write to the owner can choose. A message can hold a heading and so put a name of its own in front, so the whole Path tells two chats apart and its first name alone does not.
type News struct {
	Site      string
	Path, New []string
}

// page is what changed in one tab, as POST /tabs receives it. Opened says the owner just opened or touched the page, and Old marks text that was put in above what was there.
type page struct {
	Site   string
	Opened bool
	Items  []struct {
		Path []string
		Old  bool
		Text string
	}
}

// Handler answers POST /tabs, with 403 while June may not see the site. Input: excluded reports such a site, and found takes what is new and returns at once. Only hashes of what was seen are kept, in memory.
func Handler(excluded func(site string) bool, found func(News)) http.HandlerFunc {
	var mu sync.Mutex
	seed, seen := maphash.MakeSeed(), map[string][]uint64{}
	return func(w http.ResponseWriter, r *http.Request) {
		var p page
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil || p.Site == "" {
			http.Error(w, "the body must be a page with its site", http.StatusBadRequest)
			return
		}
		if excluded(p.Site) {
			http.Error(w, "June does not look at this site now", http.StatusForbidden)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		for _, item := range p.Items {
			n := News{Site: p.Site}
			for _, name := range item.Path {
				n.Path = append(n.Path, clean(name))
			}
			place := strings.Join(append([]string{p.Site}, n.Path...), "\x00")
			before, known := seen[place]
			if !known && len(seen) >= placesMost {
				clear(seen)
			}
			for l := range strings.Lines(item.Text) {
				l = clean(l)
				h := maphash.String(seed, steady(l))
				if !strings.ContainsFunc(l, unicode.IsLetter) || slices.Contains(n.Path, l) || slices.Contains(before, h) {
					continue
				}
				before = append(before, h)
				if !item.Old && (known || !p.Opened) {
					n.New = append(n.New, l)
				}
			}
			seen[place] = util.LastN(before, seenMost)
			if n.New = util.LastN(n.New, linesMost); len(n.New) > 0 {
				found(n)
			}
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// counts matches the words of a line that change by themselves, such as the 5 in "5 minutes ago" and a time of day. Longer numbers stay, since they tell two pull requests or codes apart.
var counts = regexp.MustCompile(`(^|\s)\(?(\d{1,2}|\d{1,2}:\d\d)\)?(\s|$)`)

// Mark is the invisible character reader.js puts before an address it adds, and nothing else on a page can hold it.
const Mark = "\u2063"

// added matches a link's address that reader.js put after the link's words, marked by an invisible separator so that an address somebody typed never matches. A line that was cut may end inside it.
var added = regexp.MustCompile(` ?` + Mark + `<https?://[^\s<>]*>?`)

// Words is a line as the screen shows it, without the addresses added to it.
func Words(line string) string { return added.ReplaceAllString(line, "") }

// signed matches what follows the path in an added address, which can change each time a page is loaded.
var signed = regexp.MustCompile(`(` + Mark + `<https?://[^\s<>?#]+)[?#][^\s<>]*>`)

// steady is a line without its counts and the changing ends of its links, by which it is known again.
func steady(line string) string {
	return counts.ReplaceAllString(signed.ReplaceAllString(line, "$1>"), " ")
}

// clean makes one line of page text safe to show and to hand to a model: no control or invisible characters, except the two joiners some scripts and emoji need and the mark of an added address, and no more than lineRunes.
func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) && r != '\u200c' && r != '\u200d' && string(r) != Mark {
			return -1
		}
		return r
	}, s)
	return util.Runes(strings.TrimSpace(s), lineRunes)
}
