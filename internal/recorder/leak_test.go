package recorder

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"
)

// Call speech heard again by the microphone goes, even misheard in places and cut differently, and what the user says themselves stays, over the call or right after it.
func TestDropLeakedCall(t *testing.T) {
	const at = time.Second
	for seed := range int64(20) {
		rng := rand.New(rand.NewSource(seed))
		line := func(speaker string, n int) string {
			words := make([]string, n)
			for i := range words {
				words[i] = fmt.Sprintf("%s%d", speaker, rng.Intn(400))
			}
			return strings.Join(words, " ")
		}
		var mine, theirs []Segment
		own := map[string]bool{}
		for i := range 40 {
			start := time.Duration(i*10) * at
			said := line("call", 14)
			theirs = append(theirs, Segment{Start: start, End: start + 6*at, Speaker: speakerCall, Text: said + "."})
			if rng.Intn(2) == 0 {
				heard := strings.Fields(strings.ToUpper(said))[2:12]
				heard[rng.Intn(len(heard))] = "misheard"
				shift := time.Duration(rng.Intn(3)-1) * at
				mine = append(mine, Segment{Start: start + shift, End: start + shift + 5*at, Speaker: speakerMe, Text: strings.Join(heard, ", ")})
			}
			reply := line("me", 1+rng.Intn(12))
			own[reply] = true
			mine = append(mine, Segment{Start: start + 5*at, End: start + 9*at, Speaker: speakerMe, Text: reply})
		}
		kept := dropLeakedCall(mine, theirs)
		if len(kept) != 40 {
			t.Fatalf("seed %d: kept %d lines, want the user's own 40", seed, len(kept))
		}
		for _, s := range kept {
			if !own[s.Text] {
				t.Fatalf("seed %d: kept a leaked line: %s", seed, s.Text)
			}
		}
	}
}
