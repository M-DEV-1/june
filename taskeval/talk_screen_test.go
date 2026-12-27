//go:build taskeval && linux

package taskeval

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"strings"
	"testing"

	"june/internal/act"
	"june/internal/tracker"
	"june/internal/window"
)

// talkWindow is one invented window. Its picture is talks/<talk>_<number>.png, drawn from Items by talks/draw.py.
type talkWindow struct {
	App, Class, Title string
	X, Y, W, H        int
	// Items are what the window shows, placed from its top left corner. One with no Role is only in the picture and not in observe_screen's list.
	Items []struct {
		Label, Role string
		X, Y, W, H  int
	}
}

// talkScreen is the two screens of a talk. The first window starts in front, whichever screen it is on.
type talkScreen struct {
	t     *testing.T
	talk  talk
	front int
	// drawn is every shape June put on the screen, and seen the words in every picture she took.
	drawn []image.Rectangle
	seen  []string
}

func (s *talkScreen) Front() (string, string, []act.Node) {
	w := s.talk.Windows[s.front]
	var nodes []act.Node
	for i, it := range w.Items {
		if it.Role != "" {
			nodes = append(nodes, act.Node{Role: it.Role, Label: it.Label, X: w.X + it.X, Y: w.Y + it.Y, W: it.W, H: it.H, Showing: true, Ref: fmt.Sprintf("%d/%d", s.front, i)})
		}
	}
	return w.App, w.Title, nodes
}

func (s *talkScreen) Picture() (tracker.Capture, error) {
	w := s.talk.Windows[s.front]
	body, err := os.ReadFile(fmt.Sprintf("talks/%s_%d.png", s.talk.Name, s.front))
	if err != nil {
		return tracker.Capture{}, err
	}
	img, err := png.Decode(bytes.NewReader(body))
	if err != nil {
		return tracker.Capture{}, err
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: 85}); err != nil {
		return tracker.Capture{}, err
	}
	var labels []string
	for _, it := range w.Items {
		labels = append(labels, fmt.Sprintf("%s at %d,%d size %dx%d", it.Label, it.X, it.Y, it.W, it.H))
	}
	s.seen = append(s.seen, w.Title+": "+strings.Join(labels, "; "))
	return tracker.Capture{Data: out.Bytes(), Mime: "image/jpeg", X: w.X, Y: w.Y, W: img.Bounds().Dx(), H: img.Bounds().Dy(), Scale: 1}, nil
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
	s.drawn = append(s.drawn, image.Rect(x, y, x+w, y+h))
	return nil
}

func (s *talkScreen) draw(_, _ string, points [][2]int, x, y, w, h int, _ string) error {
	r := image.Rect(x, y, x+w, y+h)
	for i, p := range points {
		dot := image.Rect(p[0], p[1], p[0]+1, p[1]+1)
		if i == 0 {
			r = dot
		} else {
			r = r.Union(dot)
		}
	}
	s.drawn = append(s.drawn, r)
	return nil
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

// fit is how a drawing sits on the thing it should mark: how many shapes were drawn, the share of the thing they cover together, and how many times its area they take up together.
type fit struct {
	Shapes    int     `json:"shapes"`
	Covers    float64 `json:"covers"`
	TimesSize float64 `json:"times_size"`
}

// ponytail: an arrow counts as the rectangle around its line, so a good arrow covers little of what it points at; measure its tip when talks start to draw arrows.
func fitOf(target image.Rectangle, drawn []image.Rectangle) fit {
	area := func(r image.Rectangle) float64 { return float64(r.Dx() * r.Dy()) }
	var all image.Rectangle
	for _, r := range drawn {
		all = all.Union(r)
	}
	return fit{Shapes: len(drawn), Covers: area(all.Intersect(target)) / area(target), TimesSize: area(all) / area(target)}
}

// The share covered and the size are measured over every shape together, so three boxes around one thing count as one big one.
func TestFitOf(t *testing.T) {
	target := image.Rect(100, 100, 200, 150)
	for _, c := range []struct {
		drawn []image.Rectangle
		want  fit
	}{
		{nil, fit{}},
		{[]image.Rectangle{target}, fit{1, 1, 1}},
		{[]image.Rectangle{image.Rect(150, 100, 250, 150)}, fit{1, 0.5, 1}},
		{[]image.Rectangle{image.Rect(0, 100, 100, 150), image.Rect(200, 100, 300, 150)}, fit{2, 1, 3}},
	} {
		if got := fitOf(target, c.drawn); got != c.want {
			t.Errorf("fitOf(%v) = %+v, want %+v", c.drawn, got, c.want)
		}
	}
}
