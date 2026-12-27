package db

import (
	"slices"
	"strings"
	"unicode"

	"june/internal/memory"
)

// sameWindow reports whether two candidates come from one source, app and title. Numbers in a title are ignored, since a window counts things there.
func sameWindow(a, b rrfCandidate) bool {
	return a.source == b.source && a.app == b.app && slices.Equal(titleWords(a.title), titleWords(b.title))
}

func titleWords(title string) []string {
	words := strings.FieldsFunc(title, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
	return slices.DeleteFunc(words, func(w string) bool { return !strings.ContainsFunc(w, unicode.IsLetter) })
}

// holds reports whether showing a makes showing b pointless: a is a newer sight of the same window, and every line of b stands in a, whole and in the same order. A title number the query asks for keeps b.
func holds(a, b rrfCandidate, terms []string) bool {
	if a.createdAt.Before(b.createdAt) || a.createdAt.Equal(b.createdAt) && a.refID <= b.refID || !sameWindow(a, b) {
		return false
	}
	titleA, titleB := tokenizeQuery(a.title), tokenizeQuery(b.title)
	if slices.ContainsFunc(terms, func(t string) bool { return slices.Contains(titleB, t) && !slices.Contains(titleA, t) }) {
		return false
	}
	// Most different texts part at one word, which is cheap to find.
	for word := range strings.FieldsSeq(b.whole) {
		if !strings.Contains(a.whole, word) && !strings.Contains(b.title, word) {
			return false
		}
	}
	// Spaces around each line keep a match on whole words.
	var text strings.Builder
	for line := range strings.Lines(a.whole) {
		text.WriteString(" " + strings.Join(strings.Fields(line), " ") + " \n")
	}
	left := text.String()
	for line := range strings.Lines(b.whole) {
		line = strings.Join(strings.Fields(line), " ")
		if line == "" || line == strings.TrimSpace(b.title) {
			continue
		}
		at := strings.Index(left, " "+line+" ")
		if at < 0 {
			return false
		}
		left = left[at+len(line)+1:]
	}
	return true
}

// addDistinct adds a candidate to a list, best first, that counts near-identical captures and summaries once. A newer one takes the best place of those it holds, and one that a newer one holds is left out.
// Facts and threads are always added, because each is corrected by its own reference.
func addDistinct(kept []rrfCandidate, c rrfCandidate, terms []string) []rrfCandidate {
	if kind := memory.KindOf(c.source); kind != memory.KindMoment && kind != memory.KindPeriod {
		return append(kept, c)
	}
	if slices.ContainsFunc(kept, func(k rrfCandidate) bool { return holds(k, c, terms) }) {
		return kept
	}
	held := func(k rrfCandidate) bool { return holds(c, k, terms) }
	place := slices.IndexFunc(kept, held)
	if place < 0 {
		return append(kept, c)
	}
	c.score = kept[place].score
	kept[place] = c
	return append(kept[:place+1], slices.DeleteFunc(kept[place+1:], held)...)
}

// distinctFirst joins lists, each best first, into their first limit different candidates.
func distinctFirst(limit int, terms []string, lists ...[]rrfCandidate) []rrfCandidate {
	var kept []rrfCandidate
	for _, c := range slices.Concat(lists...) {
		kept = addDistinct(kept, c, terms)
	}
	return kept[:min(limit, len(kept))]
}
