//go:build linux

package tracker

import (
	"context"
	"errors"
	"image"
	"strings"
	"testing"
)

// A look sends the brain a picture of the window in front, and CaptureFront filtered nothing at all: with KeePassXC or 1Password in front the picture is of the open vault. The blocklist the capture loop applies has to reach this path too, and it has to refuse before the screen is grabbed rather than after, since the fallback region when a window reports no rectangle is the whole screen.
func TestCaptureFront_RefusesABlocklistedApplication(t *testing.T) {
	restore := frontOnScreen
	frontOnScreen = func(context.Context) (string, image.Rectangle, error) { return "KeePassXC", image.Rectangle{}, nil }
	SetBlocklist([]string{"keepassxc"})
	t.Cleanup(func() { frontOnScreen = restore; SetBlocklist(nil) })

	_, err := CaptureFront(context.Background())
	if err == nil || !strings.Contains(err.Error(), "blocklist") {
		t.Errorf("CaptureFront on a blocked application = %v, want a refusal naming the blocklist", err)
	}
}

// TestCaptureFront_RefusesWhenNothingNamesTheWindow checks that no picture is taken of a window that could be a blocked one.
func TestCaptureFront_RefusesWhenNothingNamesTheWindow(t *testing.T) {
	restore := frontOnScreen
	frontOnScreen = func(context.Context) (string, image.Rectangle, error) {
		return "", image.Rectangle{}, errors.New("cannot tell which window")
	}
	t.Cleanup(func() { frontOnScreen = restore })
	if _, err := CaptureFront(context.Background()); err == nil || !strings.Contains(err.Error(), "cannot tell which window") {
		t.Errorf("CaptureFront = %v, want a refusal saying the window in front is not known", err)
	}
}
