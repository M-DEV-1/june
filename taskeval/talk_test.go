//go:build taskeval && linux

package taskeval

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"june/internal/agent"
	"june/internal/brain"
	"june/internal/config"
	"june/internal/db"
	"june/internal/util"

	"google.golang.org/genai"
)

var (
	talkNames   = flag.String("talks", "", "comma-separated talks to run, all of taskeval/talks when empty")
	talkRepeats = flag.Int("repeats", 5, "how many times to run each talk")
	talkModel   = flag.String("voice", "", "the Live model to talk to, the one June uses by default when empty")
	talkJudge   = flag.String("judge", "sonnet", "the Claude model that judges; two result files compare only when it is the same")
	talkOut     = flag.String("talkout", "", "the result file, out/talks-<time>.jsonl when empty")
	talkCompare = flag.String("compare", "", "two result files, before,after, for TestTalkCompare")
)

// talkTurnLimit is the longest one turn may take before the ask is hung up.
const talkTurnLimit = 60 * time.Second

// talk is one scenario file: what June remembers, what is on the two screens, what the user types, and what is true.
type talk struct {
	Name  string
	About string
	Rows  []struct {
		App, Title     string
		Days           int
		Copies, Length int
		// Copies is how many times the window was seen, each with a slightly different title.
		// Lines are the chat lines that matter. They are put in the middle of invented small talk until the capture is Length characters long.
		Lines []string
	}
	Notes []struct {
		Text, Kind string
		Days       int
	}
	Tasks   []string
	Windows []talkWindow
	Turns   []string
	// Facts are what a good answer holds. Needs are groups of tools, and one of each group has to be called. PointAt is the label of the item the drawing should be on.
	Facts   []string
	Needs   [][]string
	PointAt string `json:"point_at"`
}

// readTalks reads the talk files with the given comma-separated names, or all of them for "".
func readTalks(t *testing.T, names string) []talk {
	t.Helper()
	paths, err := filepath.Glob("talks/*.json")
	if err != nil || len(paths) == 0 {
		t.Fatalf("no talk files: %v", err)
	}
	var out []talk
	for _, path := range paths {
		name := strings.TrimSuffix(filepath.Base(path), ".json")
		if names != "" && !slices.Contains(strings.Split(names, ","), name) {
			continue
		}
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		tk := talk{Name: name}
		if err := json.Unmarshal(body, &tk); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		out = append(out, tk)
	}
	if len(out) == 0 {
		t.Fatalf("no talk is called %q", names)
	}
	return out
}

// capture is the screen text of a chat window: the lines that matter in the middle of small talk between who and the user, length characters long in all.
func capture(chatter []string, who string, lines []string, length int) string {
	rng := rand.New(rand.NewSource(int64(length)))
	var before, after []string
	size := len(strings.Join(lines, "\n"))
	for size < length {
		for _, i := range rng.Perm(len(chatter)) {
			line := fmt.Sprintf("%s %02d:%02d: %s", []string{who, "You"}[rng.Intn(2)], 8+rng.Intn(11), rng.Intn(60), chatter[i])
			if size += len(line) + 1; size > length {
				break
			}
			if len(before) <= len(after) {
				before = append(before, line)
			} else {
				after = append(after, line)
			}
		}
	}
	return strings.Join(slices.Concat(before, lines, after), "\n")
}

// titleAgain is how the same window's title reads the i-th time it was seen: with an unread count, another tab, the application's name at the end, or as it was the first time.
func titleAgain(title, app string, i int) string {
	switch i % 4 {
	case 1:
		return fmt.Sprintf("(%d) %s", i, title)
	case 2:
		return title + " - " + app
	case 3:
		return []string{"Files", "Calendar", "Search"}[i/4%3] + " | " + title
	}
	return title
}

// store writes what June remembers in this talk into a fresh store.
func (tk talk) store(t *testing.T) *db.Store {
	t.Helper()
	ctx := context.Background()
	store, err := db.New(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	body, err := os.ReadFile("talks/chatter.txt")
	if err != nil {
		t.Fatal(err)
	}
	chatter := strings.Split(strings.TrimSpace(string(body)), "\n")
	backdate := func(table string, id int64, days int, err error) {
		if err == nil {
			_, err = store.DB().ExecContext(ctx, "UPDATE "+table+" SET created_at = ? WHERE id = ?", ago(days).Format(time.DateTime), id)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range tk.Rows {
		for i := range max(r.Copies, 1) {
			title := titleAgain(r.Title, r.App, i)
			text := title
			if len(r.Lines) > 0 {
				who, _, _ := strings.Cut(r.Title, " | ")
				text = capture(chatter, who, r.Lines, r.Length)
			}
			id, err := store.LogEpisode(ctx, r.App, title, text)
			backdate("episodes", id, r.Days, err)
		}
	}
	for _, n := range tk.Notes {
		id, err := store.LogNote(ctx, n.Text, n.Kind)
		backdate("notes", id, n.Days, err)
	}
	for _, task := range tk.Tasks {
		if _, err := store.AddUserTask(ctx, task, 0); err != nil {
			t.Fatal(err)
		}
	}
	return store
}

// newTalker is an agent in the world of tk: its store, its screens, and every tool a voice session has.
func newTalker(t *testing.T, tk talk, key string) (*agent.Agent, *talkScreen) {
	t.Helper()
	a := agent.NewAgent(nil, nil, tk.store(t), nil, key)
	a.AllowEvalWrites()
	s := &talkScreen{t: t, talk: tk}
	a.UseDesktop(s)
	a.Draw, a.Point = s.draw, s.point
	return a, s
}

// hiddenFromJune are the variables that lead to the owner's files and programs.
var hiddenFromJune = []string{"HOME", "PATH", "JUNE_DATA_DIR", "XDG_DATA_HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME"}

// awayFromHome reads June's Gemini key and then points this process at empty folders, so no tool can read the owner's files or start one of their programs. Output: the key.
func awayFromHome(t *testing.T) string {
	t.Helper()
	key := os.Getenv("GEMINI_API_KEY")
	if key == "" {
		vars, err := util.ReadEnvFile(filepath.Join(config.DataDir(), "env"))
		if err != nil {
			t.Fatal("June's env file could not be read")
		}
		key = vars["GEMINI_API_KEY"]
	}
	empty := t.TempDir()
	for _, name := range hiddenFromJune {
		t.Setenv(name, empty)
	}
	for _, name := range []string{"DISPLAY", "WAYLAND_DISPLAY", "XAUTHORITY", "EXA_API_KEY", "TAVILY_API_KEY"} {
		t.Setenv(name, "")
	}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/nonexistent/bus")
	return key
}

// talkTurn is one typed turn of a run and what June did with it. The times are from the moment the question was sent.
type talkTurn struct {
	User        string          `json:"user"`
	June        string          `json:"june"`
	Tools       []agent.ToolHop `json:"tools"`
	ConnectMS   int64           `json:"connect_ms"`
	FirstWordMS int64           `json:"first_word_ms"`
	LastWordMS  int64           `json:"last_word_ms"`
	TokensIn    int             `json:"tokens_in"`
	TokensOut   int             `json:"tokens_out"`
	Error       string          `json:"error,omitempty"`
}

// talkRun is one line of a result file: one talk, once.
type talkRun struct {
	Time             string     `json:"time"`
	Talk             string     `json:"talk"`
	Model            string     `json:"model"`
	Judge            string     `json:"judge"`
	Repeat           int        `json:"repeat"`
	Turns            []talkTurn `json:"turns"`
	Claims           []verdict  `json:"claims"`
	Facts            []verdict  `json:"facts"`
	ToolsMissed      []string   `json:"tools_missed"`
	Drawing          *fit       `json:"drawing,omitempty"`
	InstructionBytes int        `json:"instruction_bytes"`
	ToolBytes        int        `json:"tool_bytes"`
	JudgeError       string     `json:"judge_error,omitempty"`
}

// quotaSpent reports whether an error text is Gemini saying the key is out of allowance.
func quotaSpent(text string) bool {
	text = strings.ToLower(text)
	return strings.Contains(text, "quota") || strings.Contains(text, "resource_exhausted") || strings.Contains(text, "429")
}

// runTalk has one talk with June, turn by turn, and measures it.
func runTalk(t *testing.T, tk talk, judge brain.Brain, key, model string) talkRun {
	ctx := context.Background()
	a, screen := newTalker(t, tk, key)
	instruction, given := a.HandshakePrompt(ctx, time.Now())
	tools, _ := json.Marshal(a.OfferedTools())
	run := talkRun{Talk: tk.Name, Model: model, Judge: *talkJudge, InstructionBytes: len(instruction), ToolBytes: len(tools)}

	var history []*genai.Content
	called := map[string]bool{}
	for _, user := range tk.Turns {
		turnCtx, cancel := context.WithTimeout(ctx, talkTurnLimit)
		tr, err := a.AskWith(turnCtx, agent.ChannelVoice, model, history, user)
		cancel()
		turn := talkTurn{User: user, June: tr.Answer, Tools: tr.ToolHops, ConnectMS: tr.Connecting.Milliseconds(), FirstWordMS: tr.FirstWord.Milliseconds(),
			LastWordMS: tr.LastWord.Milliseconds(), TokensIn: tr.Usage.InputTokens, TokensOut: tr.Usage.OutputTokens}
		if err != nil {
			turn.Error = err.Error()
		}
		run.Turns = append(run.Turns, turn)
		for _, hop := range tr.ToolHops {
			called[hop.Name] = true
		}
		if quotaSpent(turn.Error) {
			return run
		}
		history = append(history, genai.NewContentFromText(user, genai.RoleUser))
		if tr.Answer != "" {
			history = append(history, genai.NewContentFromText(tr.Answer, genai.RoleModel))
		}
	}
	for _, group := range tk.Needs {
		if !slices.ContainsFunc(group, func(name string) bool { return called[name] }) {
			run.ToolsMissed = append(run.ToolsMissed, strings.Join(group, " or "))
		}
	}
	if tk.PointAt != "" {
		f := fitOf(screen.outline(tk.PointAt), screen.drawn)
		run.Drawing = &f
	}
	var err error
	if run.Claims, run.Facts, err = judgeTalk(ctx, judge, given, screen.seen, run.Turns, tk.Facts); err != nil {
		run.JudgeError = err.Error()
	}
	return run
}

// TestTalk has the chosen talks with the real voice model and appends one JSON line per run to the result file. It fails only when a run could not be had, never for what June said. Run: TASKEVAL_LIVE=1 go test -tags taskeval ./taskeval -run 'TestTalk$' -count 1 -timeout 60m -v -talks poster,bakery_order -repeats 5
func TestTalk(t *testing.T) {
	if !live {
		t.Skip("needs TASKEVAL_LIVE=1")
	}
	model := *talkModel
	if model == "" {
		model = config.VoiceModel()
	}
	if !config.SetVoiceModel(model) {
		t.Fatalf("%q is not a Live model June can use", model)
	}
	path := *talkOut
	if path == "" {
		path = filepath.Join("out", "talks-"+time.Now().Format("20060102-150405")+".jsonl")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	judge := newJudge(t)
	key := awayFromHome(t)
	if key == "" {
		t.Skip("no GEMINI_API_KEY")
	}

	var runs []talkRun
	defer func() { t.Logf("%s\n%s", path, talkTable(runs)) }()
	for repeat := 1; repeat <= *talkRepeats; repeat++ {
		for _, tk := range readTalks(t, *talkNames) {
			run := runTalk(t, tk, judge, key, model)
			run.Time, run.Repeat = time.Now().UTC().Format(time.RFC3339), repeat
			runs = append(runs, run)
			line, _ := json.Marshal(run)
			if _, err := fmt.Fprintf(out, "%s\n", line); err != nil {
				t.Fatal(err)
			}
			for _, turn := range run.Turns {
				if quotaSpent(turn.Error) {
					t.Fatalf("%s: stopped, the voice model is out of allowance: %s", tk.Name, turn.Error)
				}
				if turn.Error != "" {
					t.Errorf("%s: %q: %s", tk.Name, turn.User, turn.Error)
				}
			}
			if run.JudgeError != "" {
				t.Errorf("%s: judge: %s", tk.Name, run.JudgeError)
			}
		}
	}
}

// TestTalkFiles builds the world of every talk without a model: the store can be seeded, a window can be looked at, and the item to point at exists.
func TestTalkFiles(t *testing.T) {
	awayFromHome(t)
	for _, tk := range readTalks(t, "") {
		a, screen := newTalker(t, tk, "")
		for _, r := range tk.Rows {
			if len(r.Lines) > 0 && (r.Length < 5000 || r.Length > 11000) {
				t.Errorf("%s: %s is %d characters long, want 5000 to 11000", tk.Name, r.Title, r.Length)
			}
		}
		for i := range tk.Windows {
			screen.front = i
			if got := a.ExecuteTool(context.Background(), "look", nil); !strings.HasPrefix(got, "here is the picture") {
				t.Errorf("%s: look at window %d: %s", tk.Name, i, got)
			}
		}
		if tk.PointAt != "" && screen.outline(tk.PointAt).Empty() {
			t.Errorf("%s: no window holds %q", tk.Name, tk.PointAt)
		}
		offered := map[string]bool{}
		for _, tool := range a.OfferedTools() {
			for _, d := range tool.FunctionDeclarations {
				offered[d.Name] = true
			}
		}
		for _, name := range slices.Concat(tk.Needs...) {
			if !offered[name] {
				t.Errorf("%s: June has no tool called %q", tk.Name, name)
			}
		}
	}
}
