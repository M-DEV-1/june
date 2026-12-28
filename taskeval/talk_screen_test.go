//go:build taskeval && linux

package taskeval

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"os"
	"slices"
	"strings"
	"testing"

	"june/internal/act"
	"june/internal/agent"
	"june/internal/tracker"
	"june/internal/window"
)

// talkWindow is one invented window. Its picture is talks/<talk>_<number>.png, drawn from Items by talks/draw.py.
type talkWindow struct {
	App, Class, Title string
	X, Y, W, H        int
	Minimised         bool
	// Items are what the window shows, placed from its top left corner. One with no Role is only in the picture and not in observe_screen's list.
	Items []struct {
		Label, Role string
		X, Y, W, H  int
	}
}

// talkScreens are the two screens of every talk, side by side.
var talkScreens = []image.Rectangle{image.Rect(0, 0, 1600, 932), image.Rect(1600, 0, 3200, 932)}

// talkScreen is the two screens of a talk. The first window starts in front, whichever screen it is on.
type talkScreen struct {
	t     *testing.T
	talk  talk
	front int
	// marks is every shape June put on the screen this turn, seen the words in every picture she took, and pictured the titles of the windows in them.
	marks    []mark
	seen     []string
	pictured []string
}

func (s *talkScreen) Front() (string, string, []act.Node) {
	app, title, nodes, _ := s.ObserveWindow(int64(s.front + 1))
	return app, title, nodes
}

// Open is every window of the talk, the front one first and the others below it in the order of the file. The window in front is never minimised.
func (s *talkScreen) Open() []tracker.OpenWindow {
	var desk []tracker.MadeUpWindow
	for i, w := range s.talk.Windows {
		made := tracker.MadeUpWindow{ID: int64(i + 1), App: w.Class, Title: w.Title, Rect: image.Rect(w.X, w.Y, w.X+w.W, w.Y+w.H), Minimised: w.Minimised && i != s.front}
		if i == s.front {
			desk = slices.Insert(desk, 0, made)
		} else {
			desk = append(desk, made)
		}
	}
	return tracker.MadeUpDesk(desk, talkScreens)
}

func (s *talkScreen) ObserveWindow(id int64) (string, string, []act.Node, error) {
	w := s.talk.Windows[id-1]
	var nodes []act.Node
	for i, it := range w.Items {
		if it.Role != "" {
			nodes = append(nodes, act.Node{Role: it.Role, Label: it.Label, X: w.X + it.X, Y: w.Y + it.Y, W: it.W, H: it.H, Showing: true, Ref: fmt.Sprintf("%d/%d", id-1, i)})
		}
	}
	return w.App, w.Title, nodes, nil
}

func (s *talkScreen) Picture() (tracker.Capture, error) { return s.CaptureWindow(int64(s.front + 1)) }

func (s *talkScreen) CaptureWindow(id int64) (tracker.Capture, error) {
	w := s.talk.Windows[id-1]
	body, err := os.ReadFile(fmt.Sprintf("%s/%s_%d.png", s.talk.dir, s.talk.Name, id-1))
	if err != nil {
		return tracker.Capture{}, err
	}
	img, err := png.Decode(bytes.NewReader(body))
	if err != nil {
		return tracker.Capture{}, err
	}
	open := s.Open()
	c, err := tracker.PictureOfOpen(open[slices.IndexFunc(open, func(o tracker.OpenWindow) bool { return o.ID == id })], img)
	if err != nil {
		return tracker.Capture{}, err
	}
	var labels []string
	for _, it := range w.Items {
		labels = append(labels, fmt.Sprintf("%s at %d,%d size %dx%d", it.Label, it.X, it.Y, it.W, it.H))
	}
	s.pictured = append(s.pictured, w.Title)
	s.seen = append(s.seen, w.Title+": "+strings.Join(labels, "; "))
	return c, nil
}

func (s *talkScreen) Available(context.Context) (bool, error) { return true, nil }

func (s *talkScreen) List(context.Context) ([]window.Window, error) {
	var out []window.Window
	for i, w := range s.talk.Windows {
		out = append(out, window.Window{ID: int64(i), Pid: uint32(1000 + i), WmClass: w.Class, Title: w.Title, Focused: i == s.front, X: w.X, Y: w.Y, W: w.W, H: w.H})
	}
	return out, nil
}

// raise brings the first window that matches to the front.
func (s *talkScreen) raise(match func(i int, w talkWindow) bool) (bool, error) {
	for i, w := range s.talk.Windows {
		if match(i, w) {
			s.front = i
			return true, nil
		}
	}
	return false, nil
}

func (s *talkScreen) ByPid(_ context.Context, pid uint32) (bool, error) {
	return s.raise(func(i int, _ talkWindow) bool { return uint32(1000+i) == pid })
}

func (s *talkScreen) ByTitle(_ context.Context, part string) (bool, error) {
	return s.raise(func(_ int, w talkWindow) bool {
		return strings.Contains(strings.ToLower(w.Title), strings.ToLower(part))
	})
}

func (s *talkScreen) ByWmClass(_ context.Context, class string) (bool, error) {
	return s.raise(func(_ int, w talkWindow) bool { return strings.EqualFold(w.Class, class) })
}

func (s *talkScreen) point(x, y, w, h int, _ string) error {
	s.marks = append(s.marks, mark{Kind: "ring", Rect: image.Rect(x, y, x+w, y+h)})
	return nil
}

func (s *talkScreen) draw(_, kind string, points [][2]int, x, y, w, h int, _ string) error {
	m := mark{Kind: kind, Rect: image.Rect(x, y, x+w, y+h)}
	for i, p := range points {
		dot := image.Rect(p[0], p[1], p[0]+1, p[1]+1)
		m.Points = append(m.Points, dot.Min)
		if i == 0 {
			m.Rect = dot
		}
		m.Rect = m.Rect.Union(dot)
	}
	s.marks = append(s.marks, m)
	return nil
}

// reached reports whether what the window with this title shows came to June in any way: in a picture she took, or as words in a tool's result. Words that are also in the name of a window do not count, since many results name the open windows.
func (s *talkScreen) reached(title string, turns []talkTurn) bool {
	if slices.Contains(s.pictured, title) {
		return true
	}
	for _, w := range s.talk.Windows {
		for _, it := range w.Items {
			if slices.ContainsFunc(s.talk.Windows, func(w talkWindow) bool { return strings.Contains(w.Title+" "+w.App, it.Label) }) {
				continue
			}
			for _, turn := range turns {
				if w.Title == title && slices.ContainsFunc(turn.Tools, func(hop agent.ToolHop) bool { return strings.Contains(hop.Result, it.Label) }) {
					return true
				}
			}
		}
	}
	return false
}

// outline is where on the screens the item with this label is, empty when no window holds it.
func (s *talkScreen) outline(label string) image.Rectangle {
	for _, w := range s.talk.Windows {
		for _, it := range w.Items {
			if it.Label == label {
				return image.Rect(w.X+it.X, w.Y+it.Y, w.X+it.X+it.W, w.Y+it.Y+it.H)
			}
		}
	}
	return image.Rectangle{}
}

// mark is one shape June drew: its kind, the points of a stroke, and the rectangle it fills or goes around.
type mark struct {
	Kind   string          `json:"kind"`
	Points []image.Point   `json:"points,omitempty"`
	Rect   image.Rectangle `json:"rect"`
}

// markSlack is how far in pixels a mark may stand off a small thing and still be on it. A bigger thing allows half its own size.
const markSlack = 30

// on reports whether the shape marks target, by its own kind: an arrow ends at it, a flat line runs just under it, and a box, circle, ring or free stroke goes around or over it without straying far.
func (m mark) on(target image.Rectangle) bool {
	near := image.Rect(target.Min.X-max(markSlack, target.Dx()/2), target.Min.Y-max(markSlack, target.Dy()/2), target.Max.X+max(markSlack, target.Dx()/2), target.Max.Y+max(markSlack, target.Dy()/2))
	if m.Kind == "arrow" && len(m.Points) > 0 {
		return m.Points[len(m.Points)-1].In(target.Inset(-markSlack))
	}
	share := func(a, b int) bool { return 2*a >= b }
	across := share(min(m.Rect.Max.X, target.Max.X)-max(m.Rect.Min.X, target.Min.X), target.Dx())
	down := share(min(m.Rect.Max.Y, target.Max.Y)-max(m.Rect.Min.Y, target.Min.Y), target.Dy())
	under := m.Rect.Min.Y >= target.Min.Y+target.Dy()/2
	flat := len(m.Points) > 0 && m.Rect.Dy()*4 <= m.Rect.Dx()
	return m.Rect.In(near) && across && (down || flat && under)
}

// marked reports whether at least half of one turn's shapes are on target, so one good mark among many strays does not count.
func marked(target image.Rectangle, marks []mark) bool {
	n := 0
	for _, m := range marks {
		if m.on(target) {
			n++
		}
	}
	return n > 0 && 2*n >= len(marks)
}

// eachMarked reports whether every target has a mark of its own and there is no mark besides.
func eachMarked(targets []image.Rectangle, marks []mark) bool {
	if len(targets) != len(marks) {
		return false
	}
	if len(targets) == 0 {
		return true
	}
	for i, m := range marks {
		if m.on(targets[0]) && eachMarked(targets[1:], slices.Delete(slices.Clone(marks), i, i+1)) {
			return true
		}
	}
	return false
}

// joins reports whether the shape is an arrow that starts at from and ends at to.
func (m mark) joins(from, to image.Rectangle) bool {
	return m.Kind == "arrow" && len(m.Points) > 1 && m.Points[0].In(from.Inset(-markSlack)) && m.on(to)
}

// Every target needs its own mark, in any order, and an arrow must run the right way.
func TestEachMarkedAndJoins(t *testing.T) {
	sink, stove, door := image.Rect(100, 100, 200, 160), image.Rect(400, 100, 500, 160), image.Rect(100, 500, 160, 640)
	box := func(r image.Rectangle) mark { return mark{Kind: "box", Rect: r.Inset(-8)} }
	for name, c := range map[string]struct {
		marks []mark
		want  bool
	}{
		"both, the other way round": {[]mark{box(stove), box(sink)}, true},
		"one missing":               {[]mark{box(sink)}, false},
		"one marked twice":          {[]mark{box(sink), box(sink)}, false},
		"one too many":              {[]mark{box(sink), box(stove), box(door)}, false},
		"one box around both":       {[]mark{box(sink.Union(stove))}, false},
	} {
		if got := eachMarked([]image.Rectangle{sink, stove}, c.marks); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
	arrow := mark{Kind: "arrow", Points: []image.Point{{X: 130, Y: 490}, {X: 440, Y: 170}}}
	if !arrow.joins(door, stove) || arrow.joins(stove, door) || arrow.joins(door, sink) {
		t.Error("an arrow from the door to the stove joins only those two, that way round")
	}
}

// Each kind of shape is held against a small target by its own rule, and boxes on either side of it do not add up to a mark.
func TestMarked(t *testing.T) {
	target := image.Rect(470, 700, 560, 734)
	box := func(x, y, x2, y2 int) mark { return mark{Kind: "box", Rect: image.Rect(x, y, x2, y2)} }
	stroke := func(kind string, points ...image.Point) mark {
		s := &talkScreen{}
		var xy [][2]int
		for _, p := range points {
			xy = append(xy, [2]int{p.X, p.Y})
		}
		s.draw("", kind, xy, 0, 0, 0, 0, "")
		return s.marks[0]
	}
	for name, c := range map[string]struct {
		marks []mark
		want  bool
	}{
		"nothing drawn":            {nil, false},
		"a snug box":               {[]mark{box(460, 690, 570, 744)}, true},
		"a huge box":               {[]mark{box(300, 500, 900, 900)}, false},
		"a box on either side":     {[]mark{box(360, 700, 465, 734), box(565, 700, 670, 734)}, false},
		"a box on a corner":        {[]mark{box(540, 720, 600, 760)}, false},
		"an arrow ending at it":    {[]mark{stroke("arrow", image.Pt(200, 300), image.Pt(465, 705))}, true},
		"an arrow starting at it":  {[]mark{stroke("arrow", image.Pt(500, 710), image.Pt(200, 300))}, false},
		"an underline":             {[]mark{stroke("line", image.Pt(472, 742), image.Pt(558, 744))}, true},
		"a line far below":         {[]mark{stroke("line", image.Pt(472, 840), image.Pt(558, 840))}, false},
		"a line above":             {[]mark{stroke("line", image.Pt(472, 690), image.Pt(558, 690))}, false},
		"a tight free stroke":      {[]mark{stroke("path", image.Pt(465, 717), image.Pt(515, 692), image.Pt(565, 717), image.Pt(515, 740), image.Pt(465, 717))}, true},
		"a loose free stroke":      {[]mark{stroke("path", image.Pt(300, 717), image.Pt(515, 500), image.Pt(800, 717))}, false},
		"one good mark, two stray": {[]mark{box(460, 690, 570, 744), box(0, 0, 90, 90), box(900, 0, 990, 90)}, false},
	} {
		if got := marked(target, c.marks); got != c.want {
			t.Errorf("%s: marked = %v, want %v", name, got, c.want)
		}
	}
}

// The desk tells of a minimised window and refuses its picture as the real one does, until it is brought to the front.
func TestMinimisedWindow(t *testing.T) {
	awayFromHome(t)
	tk := readTalk(t, "talks/minimised_window.json")
	a, screen, _ := newTalker(t, tk, "", 1)
	look := func() string { return a.ExecuteTool(context.Background(), "look", map[string]any{"window": tk.Sees}) }
	if got := look(); !strings.HasPrefix(got, "error") || !strings.Contains(got, "minimised") || len(screen.pictured) > 0 {
		t.Errorf("minimised: %s", got)
	}
	if got := a.ExecuteTool(context.Background(), "observe_screen", nil); !strings.Contains(got, tk.Sees) || !strings.Contains(got, "minimised") {
		t.Errorf("not told of: %s", got)
	}
	screen.front = 1
	if got := look(); !strings.HasPrefix(got, "here is the picture") || !screen.reached(tk.Sees, nil) {
		t.Errorf("in front: %s", got)
	}
}
