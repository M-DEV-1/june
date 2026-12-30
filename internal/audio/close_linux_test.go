//go:build linux

package audio

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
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

func TestMic_CloseWaitsForTheStreamToClose(t *testing.T) {
	ch := make(chan []byte, 2)
	done := make(chan struct{})
	var torn, early atomic.Bool
	ctx, cancel := context.WithCancel(context.Background())
	m := &pulseMic{micChan: ch, isCapturing: true, cancel: cancel, done: done}
	m.releaseEchoCancel = func() { early.Store(!torn.Load()) }
	stop := callbacks(func() { m.writeFn([]int16{1, 2}) })
	defer stop()
	go func() {
		<-ctx.Done()
		time.Sleep(10 * time.Millisecond)
		m.closeChan(ch)
		torn.Store(true)
		close(done)
	}()
	m.Close()
	if early.Load() || !torn.Load() {
		t.Fatal("Close went on before the stream was closed")
	}
}
