//go:build !windows && !linux

package tracker

import (
	"context"
)

// extractText is a no-op on non-Windows/Linux platforms.
// macOS: not planned (no dev access -> would not ship tastefully).

func extractText() (screenRead, error) {
	return screenRead{}, nil
}

// extractMeetingWindow has no unfocused-window reader on this platform, so a call is only ever captured when it happens to have focus.
func extractMeetingWindow() (app, title, text string, ok bool) {
	return "", "", "", false
}

// WindowTitleFor has no window reader on this platform and always reports nothing, which callers treat the same as a desktop with no window open for that application.
func WindowTitleFor(ctx context.Context, app string) string { return "" }
