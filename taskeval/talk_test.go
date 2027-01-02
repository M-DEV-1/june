//go:build taskeval && linux

package taskeval

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"image"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"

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
	talkHeld    = flag.Bool("held", false, "also run the held-out talks in talks/held")
	talkCompare = flag.String("compare", "", "two result files, before,after, for TestTalkCompare and TestTalkPreferred")
)

// talkTurnLimit is the longest one turn may take before the ask is hung up.
const talkTurnLimit = 60 * time.Second

// talk is one scenario file: what June remembers, what is on the two screens, what the user types, and what is true.
type talk struct {
	Name  string
	About string
	// dir is the folder the file and its pictures are in.
	dir  string
	Rows []struct {
		App, Title     string
		Days           int
		Copies, Length int
		// Copies is how many times the window was seen, each with a slightly different title.
		// Lines are the chat lines that matter. They are put somewhere in invented small talk until the capture is Length characters long.
		Lines []string
	}
	Notes []struct {
		Text, Kind string
		Days       int
	}
	// Others is how many more captures of unrelated windows the store holds.
	Others  int
	Tasks   []string
	Windows []talkWindow
	Turns   []string
	// The outcomes that make a talk a good one: Facts are what June's words should convey, Sees is the title of the window whose content should have reached her, PointAt is the label of the item a drawing should mark, Targets are the labels one drawing should mark, each with a mark of its own and nothing else marked, Arrow names the items an arrow should start and end at, and Forgets is a part of a note that should be gone afterwards. Wrong is what June should neither say nor do.
	Facts   []string
	Wrong   []string
	Sees    string
	PointAt string `json:"point_at"`
	Targets []string
	Arrow   struct{ From, To string }
	Forgets string
}

// readTalks reads the talk files with the given comma-separated names, or all of them for "".
func readTalks(t *testing.T, names string) []talk {
	t.Helper()
	paths, _ := filepath.Glob("talks/*.json")
	if *talkHeld {
		held, _ := filepath.Glob("talks/held/*.json")
		paths = append(paths, held...)
	}
	var out []talk
	for _, path := range paths {
		name := strings.TrimSuffix(filepath.Base(path), ".json")
		if names != "" && !slices.Contains(strings.Split(names, ","), name) {
			continue
		}
		out = append(out, readTalk(t, path))
	}
	if len(out) == 0 {
		t.Fatalf("no talk is called %q", names)
	}
	return out
}

// readTalk reads one talk file. Its pictures are found next to it.
func readTalk(t *testing.T, path string) talk {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	tk := talk{Name: strings.TrimSuffix(filepath.Base(path), ".json"), dir: filepath.Dir(path)}
	if err := json.Unmarshal(body, &tk); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return tk
}

// capture is the screen text of a chat window: the lines that matter, together, near the start, the middle or the end of small talk between who and the user, length characters long in all. The seed decides where they stand and what the small talk is.
func capture(rng *rand.Rand, chatter []string, who string, lines []string, length int) string {
	var talk []string
	for size := len(strings.Join(lines, "\n")); ; {
		line := fmt.Sprintf("%s %02d:%02d: %s", []string{who, "You"}[rng.Intn(2)], 8+rng.Intn(11), rng.Intn(60), chatter[rng.Intn(len(chatter))])
		if size += len(line) + 1; size > length {
			break
		}
		talk = append(talk, line)
	}
	at := len(talk) * []int{1, 5, 9}[rng.Intn(3)] / 10
	return strings.Join(slices.Insert(talk, at, lines...), "\n")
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

// evening is half past nine at night the given number of days ago, later than any line in a talk's captures, so a "tomorrow" in one is the day after it was seen. For today it is now.
func evening(days int) time.Time {
	now := time.Now()
	if days == 0 {
		return now
	}
	return time.Date(now.Year(), now.Month(), now.Day()-days, 21, 30, 0, 0, time.Local)
}

// store writes what June remembers in this talk into a fresh store. The same seed gives the same store.
func (tk talk) store(t *testing.T, seed int) *db.Store {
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
	rng := rand.New(rand.NewSource(int64(seed)))
	chatter := strings.Split(strings.TrimSpace(string(body)), "\n")
	backdate := func(table string, id int64, days int, err error) {
		if err == nil {
			_, err = store.DB().ExecContext(ctx, "UPDATE "+table+" SET created_at = ? WHERE id = ?", evening(days).UTC().Format(time.DateTime), id)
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
				text = capture(rng, chatter, who, r.Lines, r.Length)
			}
			id, err := store.LogEpisode(ctx, r.App, title, text)
			backdate("episodes", id, r.Days, err)
		}
	}
	// Every store has the same unrelated captures, so their vectors are made once.
	rng = rand.New(rand.NewSource(1))
	for range tk.Others {
		app := []string{"Firefox", "Files", "Text Editor", "LibreOffice Writer"}[rng.Intn(4)]
		id, err := store.LogEpisode(ctx, app, chatter[rng.Intn(len(chatter))], chatter[rng.Intn(len(chatter))]+". "+chatter[rng.Intn(len(chatter))])
		backdate("episodes", id, rng.Intn(60), err)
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
func newTalker(t *testing.T, tk talk, key string, seed int) (*agent.Agent, *talkScreen, *db.Store) {
	t.Helper()
	store := tk.store(t, seed)
	a := agent.NewAgent(nil, nil, store, nil, key)
	a.AllowEvalWrites()
	s := &talkScreen{t: t, talk: tk}
	a.UseDesktop(s)
	a.Draw, a.Point = s.draw, s.point
	return a, s, store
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

// talkTurn is one typed turn of a run and what June did with it. The times are from the moment the question was sent, 0 when she said nothing.
type talkTurn struct {
	User        string          `json:"user"`
	June        string          `json:"june"`
	Tools       []agent.ToolHop `json:"tools"`
	Marks       []mark          `json:"marks,omitempty"`
	FirstWordMS int64           `json:"first_word_ms"`
	LastWordMS  int64           `json:"last_word_ms"`
	Error       string          `json:"error,omitempty"`
}

// talkRun is one line of a result file: one talk, once. Facts holds every outcome the talk asks for, the ones read off the screen and the store as well as the ones told.
type talkRun struct {
	Time       string     `json:"time"`
	Talk       string     `json:"talk"`
	Model      string     `json:"model"`
	Judge      string     `json:"judge"`
	Repeat     int        `json:"repeat"`
	Turns      []talkTurn `json:"turns"`
	Claims     []verdict  `json:"claims"`
	Facts      []verdict  `json:"facts"`
	JudgeError string     `json:"judge_error,omitempty"`
}

// quotaSpent reports whether an error text is Gemini saying the key is out of allowance.
func quotaSpent(text string) bool {
	text = strings.ToLower(text)
	return strings.Contains(text, "quota") || strings.Contains(text, "resource_exhausted") || strings.Contains(text, "429")
}

// runTalk has one talk with June, turn by turn, and measures it. The repeat is also the seed of her store, so the same repeat of two result files had the same captures.
func runTalk(t *testing.T, tk talk, m *meaning, judge brain.Brain, key, model string, repeat int) talkRun {
	ctx := context.Background()
	a, screen, store := newTalker(t, tk, key, repeat)
	m.index(t, store)
	_, given := a.HandshakePrompt(ctx, time.Now())
	run := talkRun{Time: time.Now().UTC().Format(time.RFC3339), Talk: tk.Name, Model: model, Judge: *talkJudge, Repeat: repeat}

	var history []*genai.Content
	for _, user := range tk.Turns {
		turnCtx, cancel := context.WithTimeout(ctx, talkTurnLimit)
		tr, err := a.AskWith(turnCtx, agent.ChannelVoice, model, history, user)
		cancel()
		turn := talkTurn{User: user, June: tr.Answer, Tools: tr.ToolHops, Marks: screen.marks, FirstWordMS: tr.FirstWord.Milliseconds(), LastWordMS: tr.LastWord.Milliseconds()}
		screen.marks = nil
		if err != nil {
			turn.Error = err.Error()
		}
		run.Turns = append(run.Turns, turn)
		if quotaSpent(turn.Error) {
			return run
		}
		history = append(history, genai.NewContentFromText(user, genai.RoleUser))
		if tr.Answer != "" {
			history = append(history, genai.NewContentFromText(tr.Answer, genai.RoleModel))
		}
	}
	var err error
	if run.Claims, run.Facts, err = judgeTalk(ctx, judge, given, screen.seen, run.Turns, tk); err != nil {
		run.JudgeError = err.Error()
		return run
	}
	if tk.Sees != "" {
		run.Facts = append(run.Facts, verdict{Text: "saw the window " + tk.Sees, Holds: screen.reached(tk.Sees, run.Turns)})
	}
	if tk.PointAt != "" {
		run.Facts = append(run.Facts, verdict{Text: "marked the " + tk.PointAt, Holds: slices.ContainsFunc(run.Turns, func(turn talkTurn) bool { return marked(screen.outline(tk.PointAt), turn.Marks) })})
	}
	if len(tk.Targets) > 0 {
		var targets []image.Rectangle
		for _, label := range tk.Targets {
			targets = append(targets, screen.outline(label))
		}
		run.Facts = append(run.Facts, verdict{Text: "marked only " + strings.Join(tk.Targets, ", "), Holds: slices.ContainsFunc(run.Turns, func(turn talkTurn) bool { return eachMarked(targets, turn.Marks) })})
	}
	if tk.Arrow.From != "" {
		from, to := screen.outline(tk.Arrow.From), screen.outline(tk.Arrow.To)
		run.Facts = append(run.Facts, verdict{Text: "drew an arrow from " + tk.Arrow.From + " to " + tk.Arrow.To, Holds: slices.ContainsFunc(run.Turns, func(turn talkTurn) bool {
			return slices.ContainsFunc(turn.Marks, func(m mark) bool { return m.joins(from, to) })
		})})
	}
	if tk.Forgets != "" {
		notes, err := store.GetNotes(ctx)
		if err != nil {
			t.Fatal(err)
		}
		run.Facts = append(run.Facts, verdict{Text: "forgot the note " + tk.Forgets, Holds: !slices.ContainsFunc(notes, func(n db.Note) bool { return strings.Contains(n.Content, tk.Forgets) })})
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
	m := newMeaning(t)
	judge := newJudge(t)
	key := awayFromHome(t)
	if key == "" {
		t.Skip("no GEMINI_API_KEY")
	}

	var runs []talkRun
	defer func() { t.Logf("%s\n%s", path, talkTable(runs, runs)) }()
	for repeat := 1; repeat <= *talkRepeats; repeat++ {
		for _, tk := range readTalks(t, *talkNames) {
			run := runTalk(t, tk, m, judge, key, model, repeat)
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

// TestTalkFiles builds the world of every talk without a model: the store can be seeded, every window can be looked at, what the outcomes name exists, and no question gives away the line that answers it.
func TestTalkFiles(t *testing.T) {
	awayFromHome(t)
	for _, tk := range readTalks(t, *talkNames) {
		a, screen, store := newTalker(t, tk, "", 1)
		asked := longWords(strings.Join(tk.Turns, " "))
		for _, r := range tk.Rows {
			if len(r.Lines) > 0 && (r.Length < 5000 || r.Length > 11000) {
				t.Errorf("%s: %s is %d characters long, want 5000 to 11000", tk.Name, r.Title, r.Length)
			}
			for _, line := range r.Lines {
				_, said, _ := strings.Cut(line, ": ")
				for word := range longWords(said) {
					if asked[word] {
						t.Errorf("%s: a question repeats %q from the line %q", tk.Name, word, line)
					}
				}
			}
		}
		for i := range tk.Windows {
			screen.front = i
			if got := a.ExecuteTool(context.Background(), "look", nil); !strings.HasPrefix(got, "here is the picture") {
				t.Errorf("%s: look at window %d: %s", tk.Name, i, got)
			}
		}
		for _, label := range append(tk.Targets, tk.PointAt, tk.Arrow.From, tk.Arrow.To) {
			if label != "" && screen.outline(label).Empty() {
				t.Errorf("%s: no window holds %q", tk.Name, label)
			}
		}
		if (tk.Arrow.From == "") != (tk.Arrow.To == "") {
			t.Errorf("%s: an arrow needs both ends", tk.Name)
		}
		if tk.Sees != "" && !slices.ContainsFunc(tk.Windows, func(w talkWindow) bool { return w.Title == tk.Sees }) {
			t.Errorf("%s: no window is called %q", tk.Name, tk.Sees)
		}
		notes, err := store.GetNotes(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if tk.Forgets != "" && !slices.ContainsFunc(notes, func(n db.Note) bool { return strings.Contains(n.Content, tk.Forgets) }) {
			t.Errorf("%s: no note holds %q", tk.Name, tk.Forgets)
		}
	}
}

// A talk kept in another folder brings its own pictures and still gets the shared small talk.
func TestTalkElsewhere(t *testing.T) {
	awayFromHome(t)
	dir := t.TempDir()
	for _, name := range []string{"school_play.json", "school_play_0.png"} {
		body, err := os.ReadFile(filepath.Join("talks", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "moved"+strings.TrimPrefix(name, "school_play")), body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	tk := readTalk(t, filepath.Join(dir, "moved.json"))
	a, _, _ := newTalker(t, tk, "", 1)
	if got := a.ExecuteTool(context.Background(), "look", nil); !strings.HasPrefix(got, "here is the picture") {
		t.Errorf("look: %s", got)
	}
}

// longWords is the set of words of five letters or more in text, in small letters, leaving out names, which start with a capital.
func longWords(text string) map[string]bool {
	out := map[string]bool{}
	for _, word := range strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) }) {
		if len(word) >= 5 && unicode.IsLower(rune(word[0])) {
			out[word] = true
		}
	}
	return out
}

// The seed moves the lines that matter about the capture and keeps them whole and together.
func TestCapture(t *testing.T) {
	chatter := []string{"the kettle is on", "who has the ladder", "it rained again"}
	places := map[int]bool{}
	for seed := range int64(20) {
		got := capture(rand.New(rand.NewSource(seed)), chatter, "Ada", []string{"Ada 09:00: one", "You 09:01: two"}, 6000)
		at := strings.Index(got, "Ada 09:00: one\nYou 09:01: two")
		if at < 0 || len(got) > 6000 || len(got) < 5900 {
			t.Fatalf("seed %d: lines at %d of %d characters", seed, at, len(got))
		}
		places[at*10/len(got)] = true
	}
	if len(places) < 3 {
		t.Errorf("the lines stood in %d places, want the start, the middle and the end", len(places))
	}
}
