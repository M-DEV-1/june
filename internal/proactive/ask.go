// ask.go puts one question to the user on whichever single surface is there to answer it. The microphone watcher's "in a meeting?" goes through it.
package proactive

import (
	"log/slog"
	"time"
)

// BannerAsk posts a question as a desktop notification and blocks until it is answered or dismissed. Input: the title, the body, and the buttons as "key=Label" strings. Output: the key of the button pressed, empty for a dismissal, and an error when the notification could not be posted. NotifySendAsk is the production implementation; the tests pass one that records what it was given.
type BannerAsk func(title, body string, actions []string) (string, error)

// Ask puts n to the user and returns the key of the button they pressed, or "" when nobody answered. Input: the notice with its own Actions, how long the window's card waits, and the banner used when no window is listening, which may be nil.
// The question goes to one surface only, and the waiter is registered before the notice goes out so an instant press has somewhere to land.
func Ask(n Notice, wait time.Duration, banner BannerAsk) string {
	keys := make([]string, 0, len(n.Actions))
	labels := make([]string, 0, len(n.Actions))
	for _, a := range n.Actions {
		keys = append(keys, a.Key)
		labels = append(labels, a.Key+"="+a.Label)
	}

	// The card counts down to this and removes itself at zero, so a question is never left on screen with a button whose waiter has gone.
	// Nano precision rather than the RFC3339 seconds Until uses: a second-precision stamp truncates downwards, which for a short wait can name a moment that has already passed.
	n.Expires = time.Now().Add(wait).Format(time.RFC3339Nano)

	answered, release := awaitAnswer(noticeKey(n), keys)
	if sendNotice(n) {
		defer release()
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case chosen := <-answered:
			return chosen
		case <-timer.C:
			return ""
		}
	}

	// No window took it, so no card can be pressed and the waiter would only sit in the registry until the banner came back.
	release()
	if banner == nil {
		return ""
	}
	chosen, err := banner(n.Title, n.Body, labels)
	if err != nil {
		slog.Debug("could not ask the user a question on the desktop", "kind", n.Kind, "id", n.ID, "error", err)
		return ""
	}
	return chosen
}
