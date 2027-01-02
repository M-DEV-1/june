//go:build !linux && !windows

package tracker

import (
	"context"
	"errors"
	"image"
)

// frontOnScreen has no window list to ask on this platform, so every picture is refused with a reason.
var frontOnScreen = func(context.Context) (string, image.Rectangle, error) {
	return "", image.Rectangle{}, errors.New("looking at the screen is not supported on this platform")
}

// grabDesktop has no screenshot path on this platform.
var grabDesktop = func(context.Context) (image.Image, image.Point, float64, error) {
	return nil, image.Point{}, 0, errors.New("looking at the screen is not supported on this platform")
}
