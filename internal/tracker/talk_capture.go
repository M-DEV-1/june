//go:build taskeval

package tracker

import "image"

// PictureOf is what a look sends of a window that shows img, with its corner at the desktop's.
func PictureOf(img image.Image) (Capture, error) { return encodeCapture(img, img.Bounds()) }
