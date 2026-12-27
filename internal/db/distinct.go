package db

import (
	"slices"
	"strings"
	"unicode"

	"june/internal/memory"
)

// momentWords is one candidate with the words it holds, lowercased. Numbers in a title are left out, also where the text repeats the title, since a window counts things there.
type momentWords struct {
	rrfCandidate
	words map[string]bool
}

func wordsOf(c rrfCandidate) momentWords {
	w := momentWords{c, map[string]bool{}}
	split := func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) }
	for _, word := range strings.FieldsFunc(strings.ToLower(c.title), split) {
		if strings.ContainsFunc(word, unicode.IsLetter) {
			w.words[word] = true
		}
	}
	text := c.content
	if c.title != "" {
		text = strings.ReplaceAll(text, c.title, " ")
	}
	for _, word := range strings.FieldsFunc(strings.ToLower(text), split) {
		w.words[word] = true
	}
	return w
}

// covers reports whether showing a makes showing b pointless: both come from the same source and app, and a holds every word of b. A newer a may lack one word in twenty, but never a query term b has.
func (a momentWords) covers(b momentWords, terms []string) bool {
	if a.source != b.source || a.app != b.app {
		return false
	}
	spare := 0
	if a.createdAt.After(b.createdAt) {
		spare = len(b.words) / 20
	}
	if len(b.words)-spare > len(a.words) || slices.ContainsFunc(terms, func(t string) bool { return b.words[t] && !a.words[t] }) {
		return false
	}
	for word := range b.words {
		if !a.words[word] {
			if spare--; spare < 0 {
				return false
			}
		}
	}
	return true
}

// distinctMoments counts near-identical captures and summaries once. Input: candidates best first, the query's terms, and the most to return. Output: the first limit different ones, where a candidate that covers better-ranked ones takes the best of their places.
// Facts and threads are always kept, because each is corrected by its own reference.
func distinctMoments(cands []rrfCandidate, terms []string, limit int) []rrfCandidate {
	var kept []momentWords
	for _, c := range cands {
		w := momentWords{rrfCandidate: c}
		if kind := memory.KindOf(c.source); kind == memory.KindMoment || kind == memory.KindPeriod {
			w = wordsOf(c)
			place := slices.IndexFunc(kept, func(k momentWords) bool { return w.covers(k, terms) })
			if place >= 0 {
				w.score = kept[place].score
				kept[place] = w
				rest := slices.DeleteFunc(kept[place+1:], func(k momentWords) bool { return w.covers(k, terms) })
				kept = kept[:place+1+len(rest)]
				continue
			}
			if slices.ContainsFunc(kept, func(k momentWords) bool { return k.covers(w, terms) }) {
				continue
			}
		}
		if len(kept) < limit {
			kept = append(kept, w)
		}
	}
	out := make([]rrfCandidate, len(kept))
	for i, k := range kept {
		out[i] = k.rrfCandidate
	}
	return out
}
