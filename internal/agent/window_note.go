package agent

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"june/internal/tracker"
)

// maxWindowsNamed and maxTitleRunes keep the windows named after a look or a listing short.
const (
	maxWindowsNamed = 12
	maxTitleRunes   = 80
)

// askedWindow finds the window a look or observe_screen call is about. Input: the call's context and its arguments. Output: the window's ID, 0 for the one in front; what to add to the result, which names the other open windows; and a tool error when no open window has the words asked for. A job hears only of the window in front.
func (a *Agent) askedWindow(ctx context.Context, args map[string]any) (int64, string, string) {
	words, _ := args["window"].(string)
	var open []tracker.OpenWindow
	if a.windows != nil && !inJob(ctx) {
		open, _ = a.windows(ctx)
	}
	at := slices.IndexFunc(open, func(w tracker.OpenWindow) bool { return w.Front })
	if strings.TrimSpace(words) != "" {
		if len(open) == 0 {
			return 0, "", toolError("the open windows cannot be listed here, so only the one in front can be looked at; leave window out")
		}
		if at = matchWindow(open, words); at < 0 {
			return 0, "", toolError(fmt.Sprintf("no open window is called %q", words)) + windowsNote(open, -1)
		}
	}
	if at < 0 || open[at].Front {
		return 0, windowsNote(open, at), ""
	}
	return open[at].ID, windowsNote(open, at), ""
}

// matchWindow finds the window whose application and title hold the most of the words asked for, the top one when several do. Output: its place in open, or -1 when none holds at least half of them.
func matchWindow(open []tracker.OpenWindow, words string) int {
	want := appWords(words)
	best, most := -1, 0
	for i, w := range open {
		have, held := appWords(w.App+" "+w.Title), 0
		for _, word := range want {
			if slices.Contains(have, word) {
				held++
			}
		}
		if held > most && 2*held >= len(want) {
			best, most = i, held
		}
	}
	return best
}

// windowsNote names the window a result is about and the other open ones. Input: the windows and the place of that one, -1 for none.
func windowsNote(open []tracker.OpenWindow, at int) string {
	var note strings.Builder
	if at >= 0 {
		note.WriteString("\nThis window: " + windowLine(open[at]))
		if !open[at].Front && open[at].Seen < 1 {
			note.WriteString(". Whatever lies over it hides that part; open_app brings a window to the front")
		}
	}
	others := 0
	for i, w := range open {
		if i == at {
			continue
		}
		if others++; others > maxWindowsNamed {
			continue
		}
		if others == 1 {
			note.WriteString("\nOther open windows:")
		}
		note.WriteString("\n- " + windowLine(w))
	}
	if others > maxWindowsNamed {
		fmt.Fprintf(&note, "\n- and %d more", others-maxWindowsNamed)
	}
	return note.String()
}

// windowLine is one window in a few words: its title, its application, its screen and how much of it can be seen.
func windowLine(w tracker.OpenWindow) string {
	title := strings.Join(strings.Fields(w.Title), " ")
	if r := []rune(title); len(r) > maxTitleRunes {
		title = string(r[:maxTitleRunes]) + "…"
	}
	line := fmt.Sprintf("%q (%s)", title, w.App)
	if w.Screen > 0 {
		line += fmt.Sprintf(", screen %d", w.Screen)
	}
	switch {
	case w.Front:
		return line + ", in front"
	case w.Seen >= 1:
		return line + ", in full view"
	case w.Seen > 0:
		return line + fmt.Sprintf(", %d%% in view", max(1, int(w.Seen*100)))
	}
	return line + ", covered, minimised or on another workspace"
}
