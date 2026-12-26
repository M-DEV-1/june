package tracker

import (
	"bytes"
	"image"
	"image/jpeg"
)

// Stored frames keep the window at its own resolution, because screen text is 12-16px and stops being readable — to the vision model and to anyone reading the memory later — below roughly 0.75x scale. Only a window wider than this cap gets scaled down.
const jpegMaxWidth = 2560
const jpegQuality = 75

// encodeFrame returns the region r of img as JPEG bytes, at native resolution unless r is wider than jpegMaxWidth. Returns nil for an empty region or an encode failure.
func encodeFrame(img image.Image, r image.Rectangle) []byte {
	if r.Empty() {
		return nil
	}
	w, h := r.Dx(), r.Dy()
	nw, nh := w, h
	if w > jpegMaxWidth {
		nw, nh = jpegMaxWidth, h*jpegMaxWidth/w
	}

	// Area-averaged like a look's picture (see shrink): a window wider than the cap fills a 4K monitor, and is scaled by 2/3, where nearest-neighbour sampling drops a third of every thin stroke of the text these frames are kept to show.
	dst := shrink(img, r, nw, nh)

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: jpegQuality}); err != nil {
		return nil
	}
	return buf.Bytes()
}
