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
	// Unsure is set when nothing says whether the window is minimised, so Seen says nothing either.
	Unsure bool
	// desk is every window as it was when this one was listed, and at is its place there.
	desk []deskWindow
	at   int
}

// OpenWindows lists the windows on every screen, the top one first, without June's own and without any that is off limits.
func OpenWindows(ctx context.Context) ([]OpenWindow, error) {
	all, err := readableDesk(ctx)
	if err != nil {
		return nil, err
	}
	return listed(all, screens()), nil
}

// listed is what OpenWindows says of a desk. Input: every window, the top one first, and the screens.
func listed(all []deskWindow, mons []image.Rectangle) []OpenWindow {
	var out []OpenWindow
	for i, w := range all {
		if w.helper || w.name == "" || IsJuneWindow(w.app, w.name) || offLimits(w.app, w.name) != "" {
			continue
		}
		out = append(out, OpenWindow{ID: int64(w.id), App: w.app, Title: w.name, Front: w.front, Screen: screenOf(w.rect, mons), Seen: seenShare(all, i, mons), Unsure: w.unsure, desk: all, at: i})
	}
	return out
}

var errLocked = errors.New("the screen is locked")

// readableDesk is deskWindows when June may look at all.
func readableDesk(ctx context.Context) ([]deskWindow, error) {
	if Paused() {
		return nil, ErrPaused
	}
	if SessionLocked() {
		return nil, errLocked
	}
	return deskWindows(ctx)
}

// errWindowGone answers for a window that closed and for one that is off limits, so that neither is told from the other.
var errWindowGone = errors.New("that window is not open any more")

// CaptureWindow is CaptureFront for a window OpenWindows just listed, which stays where it is. It is refused when nothing of the window can be seen or a window that is off limits lies over it. That is judged on the list the window came with before the picture, and on a fresh one after it.
func CaptureWindow(ctx context.Context, w OpenWindow) (Capture, error) {
	all, i := w.desk, w.at
	return captureAt(ctx, func(ctx context.Context) (string, image.Rectangle, error) {
		if all == nil {
			var err error
			if all, err = readableDesk(ctx); err != nil {
				return "", image.Rectangle{}, err
			}
			i = slices.IndexFunc(all, func(now deskWindow) bool { return int64(now.id) == w.ID })
		}
		desk := all
		all = nil
		return mayPictureOpen(desk, i)
	})
}

var errNotSeen = errors.New("nothing of that window can be seen now: it is covered, minimised or on another workspace")

// mayPictureOpen is mayPicture for the i-th window of the desktop, -1 for one that has closed.
func mayPictureOpen(all []deskWindow, i int) (string, image.Rectangle, error) {
	if i < 0 || offLimits(all[i].app, all[i].name) != "" {
		return "", image.Rectangle{}, errWindowGone
	}
	if all[i].unsure {
		return "", image.Rectangle{}, errors.New("nothing says whether that window shows")
	}
	if seenShare(all, i, screens()) == 0 {
		return "", image.Rectangle{}, errNotSeen
	}
	return mayPicture(all[i], slices.DeleteFunc(slices.Clone(all), func(w deskWindow) bool { return w.hidden }))
}

// ObserveWindow is Observe for a window OpenWindows just listed, in front or not.
func ObserveWindow(ctx context.Context, w OpenWindow) (app, title string, nodes []act.Node, err error) {
	if Paused() {
		return "", "", nil, ErrPaused
	}
	if SessionLocked() {
		return "", "", nil, errLocked
	}
	if w.desk == nil || offLimits(w.App, w.Title) != "" {
		return "", "", nil, errWindowGone
	}
	nodes, err = readWindow(ctx, w.desk[w.at])
	return w.App, w.Title, nodes, err
}

// seenShare is the share of the i-th window that is on a screen and not covered by a window above it. Input: the windows, the top one first, and the screens, none when nothing says where they are. The window June draws on is clear, so it covers nothing.
func seenShare(all []deskWindow, i int, mons []image.Rectangle) float64 {
	w := all[i]
	if w.hidden || w.unsure || w.rect.Empty() {
		return 0
	}
	left := []image.Rectangle{w.rect}
	if len(mons) > 0 {
		left = nil
	}
	for k, m := range mons {
		// Two screens may show the same place, which counts once.
		left = append(left, uncovered([]image.Rectangle{w.rect.Intersect(m)}, mons[:k])...)
	}
	var over []image.Rectangle
	for _, o := range all[:i] {
		if !o.hidden && !o.overlay {
			over = append(over, o.rect)
		}
	}
	area := 0
	for _, r := range uncovered(left, over) {
		area += r.Dx() * r.Dy()
	}
	return float64(area) / float64(w.rect.Dx()*w.rect.Dy())
}

// uncovered is what is left of some rectangles once others are taken out of them.
func uncovered(left, over []image.Rectangle) []image.Rectangle {
	for _, cut := range over {
		var rest []image.Rectangle
		for _, r := range left {
			rest = append(rest, without(r, cut)...)
		}
		left = rest
	}
	return left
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
