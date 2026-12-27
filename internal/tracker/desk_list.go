package tracker

import (
	"context"
	"errors"
	"image"
	"slices"

	"june/internal/act"
)

// OpenWindow is one window June may be told about.
type OpenWindow struct {
	ID         int64
	App, Title string
	Front      bool
	// Screen is the screen most of the window is on, counted from 1, or 0 when nothing says.
	Screen int
	// Seen is the share of the window that can be seen now, 0 for one that is covered, minimised or on another workspace.
	Seen float64
}

// OpenWindows lists the windows on every screen, the top one first, without June's own and without any that is off limits.
func OpenWindows(ctx context.Context) ([]OpenWindow, error) {
	all, err := readableDesk(ctx)
	if err != nil {
		return nil, err
	}
	mons := screens()
	var out []OpenWindow
	for i, w := range all {
		if w.helper || w.name == "" || IsJuneWindow(w.app, w.name) || offLimits(w.app, w.name) != "" {
			continue
		}
		out = append(out, OpenWindow{ID: int64(w.id), App: w.app, Title: w.name, Front: w.front, Screen: screenOf(w.rect, mons), Seen: seenShare(all, i)})
	}
	return out, nil
}

// readableDesk is deskWindows when June may look at all.
func readableDesk(ctx context.Context) ([]deskWindow, error) {
	if Paused() {
		return nil, ErrPaused
	}
	if SessionLocked() {
		return nil, errors.New("the screen is locked")
	}
	return deskWindows(ctx)
}

// errWindowGone answers for a window that closed and for one that is off limits, so that neither is told from the other.
var errWindowGone = errors.New("that window is not open any more")

// findOpen finds a window from OpenWindows again. Output: every window, the top one first, and the place of this one among them, or errWindowGone.
func findOpen(ctx context.Context, id int64) ([]deskWindow, int, error) {
	all, err := readableDesk(ctx)
	if err != nil {
		return nil, 0, err
	}
	i := slices.IndexFunc(all, func(w deskWindow) bool { return int64(w.id) == id })
	if i < 0 || offLimits(all[i].app, all[i].name) != "" {
		return nil, 0, errWindowGone
	}
	return all, i, nil
}

// CaptureWindow is CaptureFront for a window from OpenWindows, which stays where it is. It is refused when nothing of the window can be seen or a window that is off limits lies over it.
func CaptureWindow(ctx context.Context, id int64) (Capture, error) {
	return captureAt(ctx, func(ctx context.Context) (string, image.Rectangle, error) {
		all, i, err := findOpen(ctx, id)
		if err != nil {
			return "", image.Rectangle{}, err
		}
		w := all[i]
		if seenShare(all, i) == 0 {
			return "", image.Rectangle{}, errors.New("nothing of that window can be seen now: it is covered, minimised or on another workspace")
		}
		showing := slices.DeleteFunc(slices.Clone(all), func(w deskWindow) bool { return w.hidden })
		if blockedOver(w, showing) != "" {
			return "", image.Rectangle{}, errors.New("something I don't look at lies over part of that window")
		}
		return mayPicture(w, showing)
	})
}

// ObserveWindow is Observe for a window from OpenWindows, in front or not.
func ObserveWindow(ctx context.Context, id int64) (app, title string, nodes []act.Node, err error) {
	all, i, err := findOpen(ctx, id)
	if err != nil {
		return "", "", nil, err
	}
	nodes, err = readWindow(ctx, all[i])
	return all[i].app, all[i].name, nodes, err
}

// seenShare is the share of the i-th window that no window above it covers. Input: the windows, the top one first. June's own are left out because she draws on a clear one over every screen.
func seenShare(all []deskWindow, i int) float64 {
	w := all[i]
	if w.hidden || w.rect.Empty() {
		return 0
	}
	left := []image.Rectangle{w.rect}
	for _, over := range all[:i] {
		if over.hidden || IsJuneWindow(over.app, over.name) {
			continue
		}
		var rest []image.Rectangle
		for _, r := range left {
			rest = append(rest, without(r, over.rect)...)
		}
		left = rest
	}
	area := 0
	for _, r := range left {
		area += r.Dx() * r.Dy()
	}
	return float64(area) / float64(w.rect.Dx()*w.rect.Dy())
}

// without is what is left of r once cut is taken out of it, in up to four pieces.
func without(r, cut image.Rectangle) []image.Rectangle {
	c := r.Intersect(cut)
	if c.Empty() {
		return []image.Rectangle{r}
	}
	return slices.DeleteFunc([]image.Rectangle{
		image.Rect(r.Min.X, r.Min.Y, r.Max.X, c.Min.Y),
		image.Rect(r.Min.X, c.Max.Y, r.Max.X, r.Max.Y),
		image.Rect(r.Min.X, c.Min.Y, c.Min.X, c.Max.Y),
		image.Rect(c.Max.X, c.Min.Y, r.Max.X, c.Max.Y),
	}, image.Rectangle.Empty)
}

// screenOf numbers the screen that holds most of r, counted from 1, or 0 when none does.
func screenOf(r image.Rectangle, mons []image.Rectangle) int {
	best, area := 0, 0
	for i, m := range mons {
		if in := r.Intersect(m); in.Dx()*in.Dy() > area {
			best, area = i+1, in.Dx()*in.Dy()
		}
	}
	return best
}
