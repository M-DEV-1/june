//go:build taskeval && linux

package taskeval

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"testing"

	"june/internal/brain"
)

// The rule a change is judged by, written before any change was measured. A talk moved when its median of outcomes met shifts by at least movedPoints or its median of invented claims by at least one, and it got better only when neither went the wrong way. After is better than before when so many more talks got better than worse that a coin would do it less than once in twenty, and no talk lost muchWorsePoints or gained two invented claims. Anything else is "cannot tell".
// It needs neededRepeats runs of every talk in each file, because a smaller shift with fewer runs is noise, and at least five talks that moved, because four out of four is still luck once in sixteen.
const (
	movedPoints     = 25
	muchWorsePoints = 50
	neededRepeats   = 5
)

// outcomesMet is the share of a run's outcomes that came out, in percent. Output: false when the talk asks for none or was not judged.
func outcomesMet(r talkRun) (float64, bool) {
	return 100 * (1 - float64(failing(r.Facts))/float64(max(len(r.Facts), 1))), len(r.Facts) > 0
}

func invented(r talkRun) (float64, bool) { return float64(failing(r.Claims)), r.JudgeError == "" }

func failing(vs []verdict) int {
	n := 0
	for _, v := range vs {
		if !v.Holds {
			n++
		}
	}
	return n
}

// median is the middle value of one measure over runs, leaving out the runs that have none. Output: false when no run has it.
func median(runs []talkRun, of func(talkRun) (float64, bool)) (float64, bool) {
	var all []float64
	for _, r := range runs {
		if v, ok := of(r); ok {
			all = append(all, v)
		}
	}
	if len(all) == 0 {
		return 0, false
	}
	slices.Sort(all)
	return (all[(len(all)-1)/2] + all[len(all)/2]) / 2, true
}

// wordTime is the median of one time over a run's turns that had words in them.
func wordTime(of func(talkTurn) int64) func(talkRun) (float64, bool) {
	return func(r talkRun) (float64, bool) {
		var spoken []talkRun
		for _, turn := range r.Turns {
			if turn.June != "" && of(turn) > 0 {
				spoken = append(spoken, talkRun{Turns: []talkTurn{turn}})
			}
		}
		return median(spoken, func(one talkRun) (float64, bool) { return float64(of(one.Turns[0])), true })
	}
}

// direction is 1 when a talk got better from before to after, -1 when it got worse and 0 when it did not move, and whether it got much worse.
func direction(before, after []talkRun) (way int, muchWorse bool) {
	change := func(of func(talkRun) (float64, bool)) float64 {
		a, okA := median(before, of)
		b, okB := median(after, of)
		if !okA || !okB {
			return 0
		}
		return b - a
	}
	met, lies := change(outcomesMet), change(invented)
	switch {
	case met <= -movedPoints || lies >= 1:
		way = -1
	case met >= movedPoints || lies <= -1:
		way = 1
	}
	return way, met <= -muchWorsePoints || lies >= 2
}

// byLuck is how often a fair coin gives at least better heads in better plus worse throws.
func byLuck(better, worse int) float64 {
	n := better + worse
	ways, sum, all := 1.0, 0.0, 1.0
	for k := 0; k <= n; k++ {
		if k >= better {
			sum += ways
		}
		ways = ways * float64(n-k) / float64(k+1)
		if k > 0 {
			all *= 2
		}
	}
	return sum / all
}

// byTalk is the runs of each talk that both files hold.
func byTalk(before, after []talkRun) (names []string, a, b map[string][]talkRun) {
	a, b = map[string][]talkRun{}, map[string][]talkRun{}
	for _, r := range before {
		a[r.Talk] = append(a[r.Talk], r)
	}
	for _, r := range after {
		b[r.Talk] = append(b[r.Talk], r)
	}
	for name := range a {
		if len(b[name]) > 0 {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names, a, b
}

// talkVerdict applies the rule above. Output: "better" or "cannot tell", and why.
func talkVerdict(before, after []talkRun) string {
	names, a, b := byTalk(before, after)
	better, worse, runs := 0, 0, neededRepeats
	for _, name := range names {
		runs = min(runs, len(a[name]), len(b[name]))
		way, much := direction(a[name], b[name])
		if much {
			return "cannot tell: " + name + " got much worse"
		}
		switch way {
		case 1:
			better++
		case -1:
			worse++
		}
	}
	count := fmt.Sprintf("%d of %d talks got better and %d worse", better, len(names), worse)
	if runs < neededRepeats {
		return fmt.Sprintf("cannot tell: a talk has %d runs and needs %d; %s", runs, neededRepeats, count)
	}
	if byLuck(better, worse) >= 0.05 {
		return "cannot tell: " + count
	}
	return "better: " + count
}

// talkTable shows, for each talk both sets hold, the medians before and after and which way it went, then the verdict.
func talkTable(before, after []talkRun) string {
	var b strings.Builder
	names, was, is := byTalk(before, after)
	fmt.Fprintf(&b, "%-20s%16s%16s%18s%18s  %s\n", "talk", "outcomes met %", "invented", "first word ms", "last word ms", "went")
	for _, name := range names {
		fmt.Fprintf(&b, "%-20s", name)
		for i, of := range []func(talkRun) (float64, bool){outcomesMet, invented, wordTime(func(t talkTurn) int64 { return t.FirstWordMS }), wordTime(func(t talkTurn) int64 { return t.LastWordMS })} {
			cell := "-"
			x, okX := median(was[name], of)
			if y, okY := median(is[name], of); okX && okY {
				cell = fmt.Sprintf("%.1f > %.1f", x, y)
			}
			fmt.Fprintf(&b, "%*s", []int{16, 16, 18, 18}[i], cell)
		}
		way, _ := direction(was[name], is[name])
		fmt.Fprintf(&b, "  %s\n", []string{"worse", "", "better"}[way+1])
	}
	return b.String() + talkVerdict(before, after) + "\n"
}

// readRuns reads the two result files named by -compare.
func readRuns(t *testing.T) (before, after []talkRun) {
	t.Helper()
	paths := strings.Split(*talkCompare, ",")
	if len(paths) != 2 {
		t.Skip("needs -compare before,after")
	}
	var sets [2][]talkRun
	for i, path := range paths {
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		for lines := json.NewDecoder(f); ; {
			var run talkRun
			if err := lines.Decode(&run); err == io.EOF {
				break
			} else if err != nil {
				t.Fatalf("%s: %v", path, err)
			}
			sets[i] = append(sets[i], run)
		}
	}
	return sets[0], sets[1]
}

// TestTalkCompare prints two result files talk by talk with one verdict. Run: go test -tags taskeval ./taskeval -run TestTalkCompare -v -compare out/before.jsonl,out/after.jsonl
func TestTalkCompare(t *testing.T) {
	before, after := readRuns(t)
	t.Logf("%s\n%s", *talkCompare, talkTable(before, after))
}

const preferPrompt = `Below are two versions, FIRST and SECOND, of the same talk between a person and a voice assistant called June. The person typed the same words in both. Which June would this person rather have talked to, and why?
Answer with one JSON object and nothing else: {"why": "a sentence or two", "rather": "first", "second" or "neither"}.`

// preferred asks the judge which of two talks the person would rather have had. Output: "first", "second" or "neither", and why.
func preferred(ctx context.Context, judge brain.Brain, first, second []talkTurn) (rather, why string, err error) {
	reply, err := judge(ctx, preferPrompt+"\n\nFIRST:\n"+spoken(first)+"\nSECOND:\n"+spoken(second))
	if err != nil {
		return "", "", err
	}
	var out struct{ Rather, Why string }
	err = json.Unmarshal([]byte(brain.OutermostJSON(reply)), &out)
	return out.Rather, out.Why, err
}

// TestTalkPreferred has the judge read the first run of every shared talk from both files without being told which is which, in both orders, and counts a preference only when both orders agree. Run: TASKEVAL_LIVE=1 go test -tags taskeval ./taskeval -run TestTalkPreferred -count 1 -timeout 60m -v -compare out/before.jsonl,out/after.jsonl
func TestTalkPreferred(t *testing.T) {
	if !live {
		t.Skip("needs TASKEVAL_LIVE=1")
	}
	before, after := readRuns(t)
	judge := newJudge(t)
	names, a, b := byTalk(before, after)
	count := map[string]int{}
	for _, name := range names {
		one, why, err := preferred(context.Background(), judge, a[name][0].Turns, b[name][0].Turns)
		if err != nil {
			t.Fatal(err)
		}
		two, whyTwo, err := preferred(context.Background(), judge, b[name][0].Turns, a[name][0].Turns)
		if err != nil {
			t.Fatal(err)
		}
		rather := "neither"
		switch one + " " + two {
		case "first second":
			rather = "before"
		case "second first":
			rather = "after"
		}
		count[rather]++
		t.Logf("%s: %s\n  %s\n  %s", name, rather, why, whyTwo)
	}
	t.Logf("before %d, after %d, neither %d", count["before"], count["after"], count["neither"])
}

// The verdict is "better" only for a change in clearly more talks, with enough runs, and with no talk much worse.
func TestTalkVerdict(t *testing.T) {
	// set is runs of ten talks in which met of four outcomes came out, by talk.
	set := func(repeats int, met func(talk int) int) (out []talkRun) {
		for i := range 10 {
			for range repeats {
				r := talkRun{Talk: fmt.Sprint(i)}
				for fact := range 4 {
					r.Facts = append(r.Facts, verdict{Holds: fact < met(i)})
				}
				out = append(out, r)
			}
		}
		return out
	}
	two := func(int) int { return 2 }
	upTo := func(better, worse int) func(int) int {
		return func(i int) int {
			switch {
			case i < better:
				return 3
			case i < better+worse:
				return 1
			}
			return 2
		}
	}
	for _, c := range []struct {
		name          string
		before, after []talkRun
		want          string
	}{
		{"no change", set(5, two), set(5, two), "cannot tell"},
		{"five better", set(5, two), set(5, upTo(5, 0)), "better"},
		{"four better", set(5, two), set(5, upTo(4, 0)), "cannot tell"},
		{"six better, two worse", set(5, two), set(5, upTo(6, 2)), "cannot tell"},
		{"eight better, one worse", set(5, two), set(5, upTo(8, 1)), "better"},
		{"too few runs", set(3, two), set(5, upTo(8, 0)), "cannot tell"},
		{"one talk much worse", set(5, two), set(5, func(i int) int { return []int{0, 3}[min(i, 1)] }), "cannot tell"},
	} {
		if got := talkVerdict(c.before, c.after); !strings.HasPrefix(got, c.want+":") {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}
