//go:build taskeval && linux

package taskeval

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
)

// talkMeasures are the columns of the table, each averaged over runs. A run that has nothing to measure is left out of the average.
var talkMeasures = []struct {
	name string
	of   func(talkRun) (float64, bool)
}{
	{"claims", func(r talkRun) (float64, bool) { return float64(len(r.Claims)), r.JudgeError == "" }},
	{"invented", func(r talkRun) (float64, bool) { return float64(failing(r.Claims)), r.JudgeError == "" }},
	{"facts told %", func(r talkRun) (float64, bool) {
		return 100 * (1 - float64(failing(r.Facts))/float64(max(len(r.Facts), 1))), len(r.Facts) > 0
	}},
	{"tools called", func(r talkRun) (float64, bool) {
		return overTurns(r, func(t talkTurn) float64 { return float64(len(t.Tools)) }), true
	}},
	{"tools missed", func(r talkRun) (float64, bool) { return float64(len(r.ToolsMissed)), true }},
	{"shapes", func(r talkRun) (float64, bool) {
		if r.Drawing == nil {
			return 0, false
		}
		return float64(r.Drawing.Shapes), true
	}},
	{"covers %", func(r talkRun) (float64, bool) {
		if r.Drawing == nil {
			return 0, false
		}
		return 100 * r.Drawing.Covers, true
	}},
	{"times size", func(r talkRun) (float64, bool) {
		if r.Drawing == nil {
			return 0, false
		}
		return r.Drawing.TimesSize, true
	}},
	{"first word ms", func(r talkRun) (float64, bool) {
		return overTurns(r, func(t talkTurn) float64 { return float64(t.FirstWordMS) }) / float64(len(r.Turns)), true
	}},
	{"last word ms", func(r talkRun) (float64, bool) {
		return overTurns(r, func(t talkTurn) float64 { return float64(t.LastWordMS) }) / float64(len(r.Turns)), true
	}},
	{"tokens in", func(r talkRun) (float64, bool) {
		return overTurns(r, func(t talkTurn) float64 { return float64(t.TokensIn) }), true
	}},
	{"tokens out", func(r talkRun) (float64, bool) {
		return overTurns(r, func(t talkTurn) float64 { return float64(t.TokensOut) }), true
	}},
	{"ends in ? %", func(r talkRun) (float64, bool) {
		return 100 * overTurns(r, func(t talkTurn) float64 {
			if strings.HasSuffix(strings.TrimSpace(t.June), "?") {
				return 1
			}
			return 0
		}) / float64(len(r.Turns)), true
	}},
	{"instruction bytes", func(r talkRun) (float64, bool) { return float64(r.InstructionBytes), true }},
	{"tool bytes", func(r talkRun) (float64, bool) { return float64(r.ToolBytes), true }},
}

func failing(vs []verdict) int {
	n := 0
	for _, v := range vs {
		if !v.Holds {
			n++
		}
	}
	return n
}

func overTurns(r talkRun, of func(talkTurn) float64) float64 {
	sum := 0.0
	for _, turn := range r.Turns {
		sum += of(turn)
	}
	return sum
}

// average is one measure's mean over runs as text, "-" when no run has it.
func average(runs []talkRun, of func(talkRun) (float64, bool)) string {
	sum, n := 0.0, 0
	for _, r := range runs {
		if v, ok := of(r); ok {
			sum, n = sum+v, n+1
		}
	}
	if n == 0 {
		return "-"
	}
	return fmt.Sprintf("%.1f", sum/float64(n))
}

// talkTable is one row per measure over all talks, then what was invented in each talk, with a column for each set of runs.
func talkTable(sets ...[]talkRun) string {
	var b strings.Builder
	row := func(name string, of func(talkRun) (float64, bool), keep func(talkRun) bool) {
		fmt.Fprintf(&b, "%-32s", name)
		for _, runs := range sets {
			kept := slices.DeleteFunc(slices.Clone(runs), func(r talkRun) bool { return !keep(r) })
			fmt.Fprintf(&b, "%12s", average(kept, of))
		}
		b.WriteString("\n")
	}
	for _, m := range talkMeasures {
		row(m.name, m.of, func(talkRun) bool { return true })
	}
	var names []string
	for _, r := range slices.Concat(sets...) {
		names = append(names, r.Talk)
	}
	slices.Sort(names)
	for _, name := range slices.Compact(names) {
		row("invented in "+name, talkMeasures[1].of, func(r talkRun) bool { return r.Talk == name })
	}
	return b.String()
}

// TestTalkCompare prints two result files side by side. Run: go test -tags taskeval ./taskeval -run TestTalkCompare -v -compare out/before.jsonl,out/after.jsonl
func TestTalkCompare(t *testing.T) {
	if *talkCompare == "" {
		t.Skip("needs -compare before,after")
	}
	var sets [][]talkRun
	for _, path := range strings.Split(*talkCompare, ",") {
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		var runs []talkRun
		for lines := json.NewDecoder(f); ; {
			var run talkRun
			if err := lines.Decode(&run); err == io.EOF {
				break
			} else if err != nil {
				t.Fatalf("%s: %v", path, err)
			}
			runs = append(runs, run)
		}
		sets = append(sets, runs)
	}
	t.Logf("%s\n%s", *talkCompare, talkTable(sets...))
}
