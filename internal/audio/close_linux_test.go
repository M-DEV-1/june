//go:build linux

package audio

import (
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// callbacks calls f from another goroutine, as the audio library does, until the returned function is called.
func callbacks(f func()) (stop func()) {
	var wg sync.WaitGroup
	done := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-done:
				return
			default:
				f()
			}
		}
	}()
	return func() { close(done); wg.Wait() }
}

func TestMic_ClosesWhileTheCallbackRuns(t *testing.T) {
	for range 200 {
		ch := make(chan []byte, 2)
		m := &pulseMic{micChan: ch}
		stop := callbacks(func() { m.writeFn([]int16{1, 2}) })
		time.Sleep(50 * time.Microsecond)
		m.closeChan(ch)
		stop()
	}
}

func TestClockedFile_WritesNothingOnceClosed(t *testing.T) {
	for range 50 {
		out, err := os.Create(filepath.Join(t.TempDir(), "a"))
		if err != nil {
			t.Fatal(err)
		}
		f := &clockedFile{w: out, start: time.Now()}
		stop := callbacks(func() { f.write([]int16{1, 2}) })
		f.close()
		size, _ := out.Seek(0, io.SeekEnd)
		time.Sleep(100 * time.Microsecond)
		if after, _ := out.Seek(0, io.SeekEnd); after != size || f.failed != nil {
			t.Fatalf("wrote after close: %d to %d, %v", size, after, f.failed)
		}
		out.Close()
		stop()
	}
}
