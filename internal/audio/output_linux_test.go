package audio

import "testing"

func TestOutputIsAssumedWhenNoSoundServerAnswers(t *testing.T) {
	t.Setenv("PULSE_SERVER", "unix:"+t.TempDir()+"/none")
	if !HasOutput() {
		t.Error("June says nothing can be heard, though no sound server said so")
	}
}
