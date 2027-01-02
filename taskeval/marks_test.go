//go:build taskeval && linux

package taskeval

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math/rand"
	"sync"
	"sync/atomic"
	"testing"

	"june/internal/agent"
	"june/internal/config"
	"june/internal/tracker"
)

// markPicture is an invented picture with one small thing in it that has a name of its own.
type markPicture struct {
	img   *image.RGBA
	thing string
	at    image.Rectangle
}

var markColours = map[string]color.RGBA{"orange": {240, 110, 20, 255}, "green": {30, 150, 60, 255}, "purple": {130, 40, 170, 255}, "red": {210, 30, 40, 255}}

// markShapes says for each shape whether a point of it is painted, x and y running from 0 to 1.
var markShapes = map[string]func(x, y float64) bool{
	"dot":      func(x, y float64) bool { return (x-.5)*(x-.5)+(y-.5)*(y-.5) < .25 },
	"triangle": func(x, y float64) bool { return x > .5-y/2 && x < .5+y/2 },
	"cross":    func(x, y float64) bool { return x > .35 && x < .65 || y > .35 && y < .65 },
}

// newMarkPicture draws the n-th picture: grey lines like text, large pale blocks, and small shapes that each have their own colour and shape, one of which is the thing.
func newMarkPicture(n int, size image.Point) markPicture {
	rng := rand.New(rand.NewSource(int64(n)))
	p := markPicture{img: image.NewRGBA(image.Rectangle{Max: size})}
	fill := func(r image.Rectangle, c color.Color) {
		draw.Draw(p.img, r, image.NewUniform(c), image.Point{}, draw.Src)
	}
	fill(p.img.Bounds(), color.White)
	for range 5 {
		x, y := rng.Intn(size.X*3/4), rng.Intn(size.Y*3/4)
		fill(image.Rect(x, y, x+size.X/5, y+size.Y/5), color.RGBA{uint8(200 + rng.Intn(40)), uint8(215 + rng.Intn(30)), 240, 255})
	}
	for y := 20; y < size.Y; y += 34 {
		x := 20 + rng.Intn(size.X/2)
		fill(image.Rect(x, y, x+rng.Intn(size.X/2), y+8), color.Gray{170})
	}
	var used []image.Rectangle
	for _, shape := range []string{"dot", "triangle", "cross"} {
		for _, name := range []string{"orange", "green", "purple", "red"} {
			side := 22 + rng.Intn(22)
			var r image.Rectangle
			for clear := false; !clear; {
				r = image.Rect(0, 0, side, side).Add(image.Pt(10+rng.Intn(size.X-side-20), 10+rng.Intn(size.Y-side-20)))
				clear = true
				for _, u := range used {
					clear = clear && !r.Inset(-15).Overlaps(u)
				}
			}
			used = append(used, r)
			for y := r.Min.Y; y < r.Max.Y; y++ {
				for x := r.Min.X; x < r.Max.X; x++ {
					if markShapes[shape]((float64(x-r.Min.X)+.5)/float64(side), (float64(y-r.Min.Y)+.5)/float64(side)) {
						p.img.SetRGBA(x, y, markColours[name])
					}
				}
			}
			if len(used) == n%12+1 {
				p.thing, p.at = name+" "+shape, r
			}
		}
	}
	return p
}

// markDesk is a screen with one window that shows the picture.
type markDesk struct {
	talkScreen
	pic markPicture
}

func (d *markDesk) Picture() (tracker.Capture, error) { return tracker.PictureOf(d.pic.img) }

var markSizes = []image.Point{{800, 600}, {1000, 1000}, {1280, 720}, {1366, 700}, {1600, 900}, {1920, 1080}, {900, 1400}, {2560, 1440}, {3440, 1400}, {3840, 2100}, {1100, 500}, {700, 1300}}

// TestMarks has the real voice model mark one small thing in each invented picture through look and draw, and counts the marks whose middle is on it. Run: TASKEVAL_LIVE=1 go test -tags taskeval ./taskeval -run 'TestMarks$' -count 1 -timeout 30m -v
func TestMarks(t *testing.T) {
	if !live {
		t.Skip("needs TASKEVAL_LIVE=1")
	}
	key := awayFromHome(t)
	lines := make([]string, len(markSizes))
	hits := make([]bool, len(markSizes))
	slots := make(chan bool, 2)
	var spent atomic.Bool
	var wg sync.WaitGroup
	for i, size := range markSizes {
		a := agent.NewAgent(nil, nil, talk{}.store(t, 0), nil, key)
		a.AllowEvalWrites()
		d := &markDesk{pic: newMarkPicture(i, size)}
		d.talk.Windows = []talkWindow{{App: "Image Viewer", Class: "viewer", Title: "drawing.png", W: size.X, H: size.Y}}
		a.UseDesktop(d)
		a.Draw, a.Point = d.draw, d.point
		wg.Add(1)
		go func() {
			slots <- true
			defer func() { <-slots; wg.Done() }()
			if spent.Load() {
				lines[i] = "not asked, the voice model is out of allowance"
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), talkTurnLimit)
			defer cancel()
			tr, err := a.AskWith(ctx, agent.ChannelVoice, config.VoiceModel(), nil, "There is a small "+d.pic.thing+" in this picture. Draw a circle around it on my screen.")
			lines[i] = fmt.Sprintf("%v %s at %v:", size, d.pic.thing, d.pic.at)
			if err != nil {
				lines[i] += " " + err.Error()
				spent.Store(spent.Load() || quotaSpent(err.Error()))
			}
			for _, hop := range tr.ToolHops {
				if hop.Name == "draw" {
					lines[i] += fmt.Sprint(" ", hop.Args)
				}
			}
			if len(d.marks) == 0 {
				lines[i] += " nothing drawn"
				return
			}
			mark := d.marks[len(d.marks)-1].Rect
			middle := mark.Min.Add(mark.Size().Div(2))
			hits[i] = middle.In(d.pic.at)
			lines[i] += fmt.Sprintf(" mark %v hit %v, %.1f times its area, %d tokens in, %s", mark, hits[i], float64(mark.Dx()*mark.Dy())/float64(d.pic.at.Dx()*d.pic.at.Dy()), tr.Usage.InputTokens, tr.LastWord.Round(100_000_000))
		}()
	}
	wg.Wait()
	count := 0
	for i, line := range lines {
		t.Log(line)
		if hits[i] {
			count++
		}
	}
	t.Logf("%d of %d marks on the thing", count, len(markSizes))
	if spent.Load() {
		t.Fatal("stopped, the voice model is out of allowance")
	}
}
