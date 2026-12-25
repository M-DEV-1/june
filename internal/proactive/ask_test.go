package proactive

import (
	"testing"
	"time"
)

// A question the window took is answered on the card, and no desktop banner is posted at all. This is the rule the whole notice surface is built on: one surface, not two, or the user is asked the same thing twice.
func TestAsk_AnsweredOnTheCardPostsNoBanner(t *testing.T) {
	n := Notice{Title: "In a meeting?", Body: "Brave is using your microphone.", Kind: "meeting", ID: "1", Actions: []Action{{Key: "record", Label: "Start recording"}}}
	SetNoticeSender(func(Notice) bool { return true })
	defer SetNoticeSender(nil)

	bannered := false
	banner := func(title, body string, actions []string) (string, error) {
		bannered = true
		return "", nil
	}

	// The card is pressed once the waiter is registered, which Ask does before it offers the notice.
	go func() {
		for i := 0; i < 200; i++ {
			if deliverAnswer(noticeKey(n), "record") {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()

	if got := Ask(n, time.Second, banner); got != "record" {
		t.Errorf("Ask returned %q, want the key pressed on the card", got)
	}
	if bannered {
		t.Error("a desktop banner was posted for a question the window already took")
	}
}

// With no window listening the question falls back to the desktop banner, carrying its own buttons as notify-send spells them.
func TestAsk_FallsBackToTheBannerWithNoWindow(t *testing.T) {
	n := Notice{Title: "In a meeting?", Body: "Brave is using your microphone.", Kind: "meeting", ID: "2", Actions: []Action{{Key: "record", Label: "Start recording"}}}
	SetNoticeSender(func(Notice) bool { return false })
	defer SetNoticeSender(nil)

	var gotActions []string
	banner := func(title, body string, actions []string) (string, error) {
		gotActions = actions
		return "record", nil
	}

	if got := Ask(n, time.Second, banner); got != "record" {
		t.Errorf("Ask returned %q, want the banner's answer", got)
	}
	if len(gotActions) != 1 || gotActions[0] != "record=Start recording" {
		t.Errorf("banner actions = %v, want one \"record=Start recording\"", gotActions)
	}
}
