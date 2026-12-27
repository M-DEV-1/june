package agent

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"june/internal/tracker"
	"june/internal/util"
)

// maxWindowsNamed and maxTitleRunes keep the windows named after a look or a listing short.
const (
	maxWindowsNamed = 12
	maxTitleRunes   = 80
)

// askedWindow finds the window a look or observe_screen call is about. Input: the call's context and its arguments. Output: the window, nil for the one in front; what to add to the result, which names the other open windows; and a tool error when no window, or more than one, has the words asked for. A job hears only of the window in front.
func (a *Agent) askedWindow(ctx context.Context, args map[string]any) (*tracker.OpenWindow, string, string) {
	words, _ := args["window"].(string)
	var open []tracker.OpenWindow
	if a.windows != nil && !inJob(ctx) {
		open, _ = a.windows(ctx)
	}
	at := slices.IndexFunc(open, func(w tracker.OpenWindow) bool { return w.Front })
	if len(appWords(words)) > 0 {
		if len(open) == 0 {
			return nil, "", toolError("the open windows cannot be listed here, so only the one in front can be looked at; leave window out")
		}
		fit := matchWindows(open, words)
		if len(fit) == 0 {
			return nil, "", toolError(fmt.Sprintf("no open window is called %q", words)) + windowsNote(open, -1)
		}
		if len(fit) > 1 {
			return nil, "", toolError(fmt.Sprintf("more than one open window is called %q; add more of its title, or its screen", words)) + windowsNote(fit, -1)
		}
		at = slices.IndexFunc(open, func(w tracker.OpenWindow) bool { return w.ID == fit[0].ID })
	}
	if at < 0 || open[at].Front {
		return nil, windowsNote(open, at), ""
	}
	return &open[at], windowsNote(open, at), ""
}

// matchWindows finds the windows that have every word asked for in their title or in the line that names them (see windowLine). Output: those windows, or only the ones whose whole title or application is what was asked for when there are any.
func matchWindows(open []tracker.OpenWindow, words string) []tracker.OpenWindow {
	want := appWords(words)
	var fit, exact []tracker.OpenWindow
	for _, w := range open {
		have := appWords(w.Title + " " + windowLine(w))
		if slices.ContainsFunc(want, func(word string) bool { return !slices.Contains(have, word) }) {
			continue
		}
		fit = append(fit, w)
		if slices.Equal(appWords(w.Title), want) || slices.Equal(appWords(w.App), want) {
			exact = append(exact, w)
		}
	}
	if len(exact) > 0 {
		return exact
	}
	return fit
}

// windowsNote names the window a result is about and the other open ones, fenced because web pages write their own titles. Input: the windows and the place of that one, -1 for none.
func windowsNote(open []tracker.OpenWindow, at int) string {
	if len(open) == 0 {
		return ""
	}
	hint, lines := "", []string{}
	if at >= 0 {
		lines = append(lines, "This window: "+windowLine(open[at]))
		if !open[at].Front && !open[at].Unsure && open[at].Seen < 1 {
			hint = "\nOnly part of this window can be seen, or none; open_app brings a window to the front."
		}
	}
	if open[0].Unsure {
		hint = "\nWhich of the windows can be seen is not known, because June's desktop extension is older than June; logging out and in again updates it."
	}
	others := slices.Clone(open)
	if at >= 0 {
		others = slices.Delete(others, at, at+1)
	}
	if len(others) > 0 {
		lines = append(lines, "Other open windows:")
	}
	for i, w := range others {
		if i == maxWindowsNamed {
			lines = append(lines, fmt.Sprintf("- and %d more", len(others)-i))
			break
		}
		lines = append(lines, "- "+windowLine(w))
	}
	return hint + "\n" + util.Quote(strings.Join(lines, "\n"))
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
	case w.Unsure:
		return line
	case w.Seen >= 1:
		return line + ", in full view"
	case w.Seen > 0:
		return line + fmt.Sprintf(", %d%% in view", max(1, int(w.Seen*100)))
	}
	return line + ", covered, minimised or on another workspace"
}
