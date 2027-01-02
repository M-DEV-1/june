//go:build taskeval

package tracker

import "image"

// PictureOf is what a look sends of a window that shows img, with its corner at the desktop's.
func PictureOf(img image.Image) (Capture, error) { return encodeCapture(img, img.Bounds()) }

// MadeUpWindow is one window of an invented desk. Its ID is counted from 1.
type MadeUpWindow struct {
	ID         int64
	App, Title string
	Rect       image.Rectangle
	Minimised  bool
}

// MadeUpDesk lists an invented desk as OpenWindows lists the real one. Input: its windows, the one in front first, and its screens.
func MadeUpDesk(windows []MadeUpWindow, mons []image.Rectangle) []OpenWindow {
	var all []deskWindow
	for i, w := range windows {
		all = append(all, deskWindow{id: uintptr(w.ID), app: w.App, name: w.Title, rect: w.Rect, front: i == 0, hidden: w.Minimised})
	}
	return listed(all, mons)
}

// PictureOfOpen is the picture of a window MadeUpDesk listed that shows img, refused as CaptureWindow refuses one of which nothing shows.
func PictureOfOpen(w OpenWindow, img image.Image) (Capture, error) {
	if w.Seen == 0 {
		return Capture{}, errNotSeen
	}
	c, err := PictureOf(img)
	c.X, c.Y = w.desk[w.at].rect.Min.X, w.desk[w.at].rect.Min.Y
	return c, err
}
