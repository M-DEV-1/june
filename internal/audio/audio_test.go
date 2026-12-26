package audio_test

import (
	"context"
	"os"
	"testing"
	"time"

	"june/internal/audio"
	_ "june/internal/util" // keeps the tests off the real desktop
)

// Needs a real input device: the mic must deliver PCM on the channel and the channel must close when the context is cancelled.
func TestMicrophone_Capture(t *testing.T) {
	if os.Getenv("JUNE_REAL_DESKTOP") != "1" {
		t.Skip("set JUNE_REAL_DESKTOP=1 to record from the real microphone")
	}
	mic, err := audio.NewMic()
	if err != nil {
		t.Fatalf("Failed to init mic: %+v", err)
	}
	defer mic.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Second)
	defer cancel()

	micChan, err := mic.StartCapture(ctx)
	if err != nil {
		t.Fatalf("Failed to start capture: %+v", err)
	}

	var bytesCaptured int
	for pcm := range micChan {
		bytesCaptured += len(pcm)
	}
	if bytesCaptured == 0 {
		t.Error("Expected to capture audio bytes, got 0")
	}
}
