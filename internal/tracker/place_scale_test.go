package tracker

import (
	"image"
	"testing"
)

// Every place in a picture is a point of the window it shows, the far edges too, whatever the window's size and the desktop's scale.
func TestToScreen_StaysInsideTheWindow(t *testing.T) {
	desk := image.NewRGBA(image.Rect(0, 0, 4200, 2600))
	for _, size := range []image.Point{{1, 1}, {333, 217}, {800, 600}, {1281, 700}, {1366, 700}, {900, 1401}, {3440, 1400}, {3839, 2159}} {
		at := image.Rectangle{Max: size}.Add(image.Pt(301, 47))
		shot, err := encodeCapture(desk, at)
		if err != nil {
			t.Fatal(err)
		}
		for _, ratio := range []float64{1, 1.25, 1.5, 2} {
			c := toLogical(shot, ratio)
			for _, x := range []float64{0, 0.5, 250, 999.9, PlaceScale} {
				for _, y := range []float64{0, 0.5, 250, 999.9, PlaceScale} {
					sx, sy := c.ToScreen(x, y)
					if sx < c.X || sy < c.Y || float64(sx) >= max(float64(at.Max.X)/ratio, float64(c.X+1)) || float64(sy) >= max(float64(at.Max.Y)/ratio, float64(c.Y+1)) {
						t.Errorf("%v at ratio %v: place %v,%v is point %d,%d, outside the window", at, ratio, x, y, sx, sy)
					}
				}
			}
		}
	}
}
