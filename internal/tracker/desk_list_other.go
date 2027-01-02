//go:build !linux && !windows

package tracker

import (
	"context"
	"errors"
	"image"

	"june/internal/act"
	"june/internal/window"
)

func UseWindowList(func(context.Context) ([]window.Window, error)) {}

var deskWindows = func(context.Context) ([]deskWindow, error) {
	return nil, errors.New("there is no list of windows on this platform")
}

var screens = func() []image.Rectangle { return nil }

func readWindow(context.Context, deskWindow) ([]act.Node, error) { return nil, errActUnsupported }
