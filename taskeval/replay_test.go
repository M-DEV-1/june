//go:build taskeval && linux

package taskeval

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"june/taskeval/fixture"
)

// replayFile holds one JSON line per seed and memory task: everything June handed the model for that question. TASKEVAL_RECORD=1 rewrites it.
const replayFile = "replay.jsonl"

type replayEntry struct {
	Question string   `json:"question"`
	Lines    []string `json:"lines"`
}

// changing matches the text that differs from run to run: timestamps, the current-time line, row dates, relative ages, ports and temporary paths.
var changing = []struct {
	re   *regexp.Regexp
	with string
}{
	{regexp.MustCompile(`\d{4}-\d\d-\d\d[T ]\d\d:\d\d(:\d\d(\.\d+)?)?(Z|[+-]\d\d:?\d\d)?`), "<time>"},
	{regexp.MustCompile(`(Mon|Tue|Wed|Thu|Fri|Sat|Sun)[a-z]*,? (\d{1,2} [A-Z][a-z]+ \d{4}|[A-Z][a-z]{2} \d{1,2}),? \d\d:\d\d( ([A-Z]{2,5}\b|[+-]\d{2,4}))?`), "<time>"},
	{regexp.MustCompile(`\(as of \d{1,2} [A-Z][a-z]{2} \d{4}\)`), "(as of <date>)"},
	{regexp.MustCompile(`\b\d+[smhdw] ago\b`), "<age> ago"},
	{regexp.MustCompile(`(127\.0\.0\.1|localhost):\d+`), "$1:<port>"},
	{regexp.MustCompile(regexp.QuoteMeta(os.TempDir()) + `/[^\s"')]*`), "<tmp>"},
}

var isoDate = regexp.MustCompile(`\d{4}-\d\d-\d\d`)

// normalise replaces run-dependent text in s. A bare date is replaced only when it is within two days of now, so the fixture's own dates are still compared.
func normalise(s string) string {
	for _, c := range changing {
		s = c.re.ReplaceAllString(s, c.with)
	}
	return isoDate.ReplaceAllStringFunc(s, func(d string) string {
		if at, err := time.Parse(time.DateOnly, d); err == nil && time.Since(at).Abs() < 48*time.Hour {
			return "<date>"
		}
		return d
	})
}

// replayLines asks one question of a fresh daemon and returns the first prompt, each tool call and each tool result as normalised lines. A repeated line gets a counter so every line is unique.
func replayLines(t *testing.T, world fixture.World, task memoryTask) []string {
	d := startDaemon(t, world)
	steps, err := readScript(task.name, task.vars(world))
	if err != nil {
		t.Fatal(err)
	}
	model.load(steps)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if _, err := d.ask(ctx, task.question(world)); err != nil {
		t.Fatal(err)
	}
	prompt := model.firstPrompt()
	tools, _, problems := model.finish()
	if len(problems) > 0 {
		t.Fatalf("scripted model: %s", strings.Join(problems, "; "))
	}

	var lines []string
	seen := map[string]int{}
	add := func(section, text string) {
		for _, l := range strings.Split(text, "\n") {
			l = section + ": " + normalise(l)
			if seen[l]++; seen[l] > 1 {
				l += fmt.Sprintf(" (copy %d)", seen[l])
			}
			lines = append(lines, l)
		}
	}
	add("prompt", prompt)
	for i, tool := range tools {
		args, _ := json.Marshal(steps[i].Args)
		add(fmt.Sprintf("call %d", i+1), tool.Name+" "+string(args))
		add(fmt.Sprintf("result %d", i+1), tool.Output)
	}
	return lines
}

// lineDiff lists the lines lost, added, and moved relative to the other lines both sides have. It is empty when old and new are equal.
func lineDiff(old, new []string) string {
	var out, kept, now []string
	for _, l := range old {
		if slices.Contains(new, l) {
			kept = append(kept, l)
		} else {
			out = append(out, "  lost  "+l)
		}
	}
	for _, l := range new {
		if slices.Contains(old, l) {
			now = append(now, l)
		} else {
			out = append(out, "  added "+l)
		}
	}
	for i, l := range now {
		if was := slices.Index(kept, l); was != i {
			out = append(out, fmt.Sprintf("  moved %+d places (down is +) %s", i-was, l))
		}
	}
	return strings.Join(out, "\n")
}

// TestReplay compares what June gives the model for each memory question with replayFile, so a search or ranking change shows exactly what it changed.
func TestReplay(t *testing.T) {
	if live {
		t.Skip("scripted mode only")
	}
	recording := os.Getenv("TASKEVAL_RECORD") == "1"
	recorded := map[string][]string{}
	if !recording {
		raw, err := os.ReadFile(replayFile)
		if err != nil {
			t.Fatalf("%v (record with TASKEVAL_RECORD=1)", err)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
			var e replayEntry
			if err := json.Unmarshal([]byte(line), &e); err != nil {
				t.Fatalf("%s: %v", replayFile, err)
			}
			recorded[e.Question] = e.Lines
		}
	}

	var file strings.Builder
	enc := json.NewEncoder(&file)
	enc.SetEscapeHTML(false)
	asked, ran := map[string]bool{}, 0
	for _, seed := range devSeeds {
		world := fixture.Build(seed)
		for _, task := range memoryTasks {
			name := fmt.Sprintf("seed=%d/%s", seed, task.name)
			asked[name] = true
			t.Run(name, func(t *testing.T) {
				lines := replayLines(t, world, task)
				ran++
				if recording {
					enc.Encode(replayEntry{name, lines})
				} else if old, ok := recorded[name]; !ok {
					t.Errorf("not in %s, re-record", replayFile)
				} else if diff := lineDiff(old, lines); diff != "" {
					t.Errorf("%q differs:\n%s", task.question(world), diff)
				}
			})
		}
	}
	for name := range recorded {
		if !asked[name] {
			t.Errorf("%s is in %s but is no longer asked, re-record", name, replayFile)
		}
	}
	if recording {
		if t.Failed() || ran != len(asked) {
			t.Fatalf("%s not written: %d of %d questions ran cleanly", replayFile, ran, len(asked))
		}
		if err := os.WriteFile(replayFile, []byte(file.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
