package db

import (
	"cmp"
	"slices"
	"strings"
	"unicode"

	"june/internal/memory"
	"june/internal/util"
)

// windowOf names the window a row is from: its source, app and title. Numbers in a title are left out, since a window counts things there.
func windowOf(source, app, title string) string {
	return strings.Join(append([]string{source, app}, titleWords(title)...), "\x00")
}

// titleOnly reports whether a capture's text says no more than its title.
func titleOnly(title, text string) bool {
	text = strings.TrimSpace(text)
	return text == "" || text == strings.TrimSpace(title)
}

func titleWords(title string) []string {
	words := strings.FieldsFunc(title, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
	return slices.DeleteFunc(words, func(w string) bool { return !strings.ContainsFunc(w, unicode.IsLetter) })
}

// holds reports whether showing a makes showing b pointless: a is a newer sight of the same window, and every line of b is a line of a, in the same order. A b that is only a title is held by any sight that has text, however old. A title number the query asks for keeps b.
func holds(a, b rrfCandidate, terms []string) bool {
	older := a.createdAt.Before(b.createdAt) || a.createdAt.Equal(b.createdAt) && a.refID <= b.refID
	if a.window != b.window || older && (!titleOnly(b.title, b.content) || titleOnly(a.title, a.content)) {
		return false
	}
	titleA, titleB := tokenizeQuery(a.title), tokenizeQuery(b.title)
	if slices.ContainsFunc(terms, func(t string) bool { return slices.Contains(titleB, t) && !slices.Contains(titleA, t) }) {
		return false
	}
	// Most different texts part at one word, which is cheap to find.
	for word := range strings.FieldsSeq(b.content) {
		if !strings.Contains(a.content, word) && !strings.Contains(b.title, word) {
			return false
		}
	}
	left := strings.Split(a.content, "\n")
	for line := range strings.Lines(b.content) {
		line = util.OneLine(line)
		if line == "" || line == util.OneLine(b.title) {
			continue
		}
		at := slices.IndexFunc(left, func(l string) bool { return util.OneLine(l) == line })
		if at < 0 {
			return false
		}
		left = left[at+1:]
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

// distinctFirst returns the first limit different candidates of a list that is best first, taking windows in turn.
func distinctFirst(limit int, terms []string, cands []rrfCandidate) []rrfCandidate {
	var kept []rrfCandidate
	for _, c := range cands {
		kept = addDistinct(kept, c, terms)
	}
	return spreadWindows(kept)[:min(limit, len(kept))]
}

// spreadWindows makes room for other windows when many captures of one match. Input: candidates best first. Output: the same ones, with the captures reordered among their own places: a capture comes later by one step for each better one of its window and for each word of the query it lacks, so that windows take turns but a bare match does not pass a second full one.
func spreadWindows(cands []rrfCandidate) []rrfCandidate {
	type capture struct {
		rrfCandidate
		steps int
	}
	var captures []capture
	var places []int
	seen := map[string]int{}
	for i, c := range cands {
		if memory.KindOf(c.source) == memory.KindMoment {
			captures, places = append(captures, capture{c, seen[c.window] + c.missing}), append(places, i)
			seen[c.window]++
		}
	}
	slices.SortStableFunc(captures, func(a, b capture) int {
		return cmp.Or(a.steps-b.steps, a.missing-b.missing)
	})
	for i, place := range places {
		cands[place] = captures[i].rrfCandidate
	}
	return cands
}
