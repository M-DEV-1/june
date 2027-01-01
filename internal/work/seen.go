package work

import (
	"cmp"
	"context"
	"log/slog"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	// seenWords is how many of the last words of what June would announce are looked for on the screen, and seenFewest the fewest that can tell.
	seenWords, seenFewest = 40, 6
	// seenShare is the share of them that has to be there. On 132 past screens of a terminal the shares lay below 0.5 or above 0.8.
	seenShare = 0.6
	// glanceFor is how long after a session spoke the screen is still looked at for it.
	glanceFor = time.Minute
)

var word = regexp.MustCompile(`[\p{L}\p{N}]{3,}`)

// pairs returns the pairs of neighbouring words in text, which survive the line breaks and the odd misread word of a screen.
func pairs(words []string) map[[2]string]bool {
	out := map[[2]string]bool{}
	for i := 1; i < len(words); i++ {
		out[[2]string{words[i-1], words[i]}] = true
	}
	return out
}

// shows reports whether the end of text can be read on screen, whatever program shows it. Too few words to tell is no.
func shows(screen, text string) bool {
	words := word.FindAllString(strings.ToLower(text), -1)
	want := pairs(words[max(0, len(words)-seenWords):])
	if len(want) < seenFewest {
		return false
	}
	have, found := pairs(word.FindAllString(strings.ToLower(screen), -1)), 0
	for p := range want {
		if have[p] {
			found++
		}
	}
	return float64(found) >= seenShare*float64(len(want))
}

// itemOf returns the id of the item a session file stands for.
func itemOf(path string) string {
	name := strings.TrimSuffix(filepath.Base(path), ".jsonl")
	return "session:" + cmp.Or(sessionID.FindString(name), name)
}

// glanced is when a session had last spoken as the screen was looked at for it, and whether its words were there.
type glanced struct {
	at   time.Time
	seen bool
}

// glance looks at the screen once for each session that has just stopped to wait for the owner, so one they read and left before June would announce it counts as seen. It does nothing while another glance runs.
func (s *Service) glance(ctx context.Context) {
	if s.Shown == nil || !s.glancing.TryLock() {
		return
	}
	defer s.glancing.Unlock()
	said := map[string]session{}
	s.mu.Lock()
	// What is too old to be looked for was looked at, or came while nobody listened.
	maps.DeleteFunc(s.glanced, func(_ string, g glanced) bool { return time.Since(g.at) > askedFor })
	for path, f := range s.cache.Files {
		if id := itemOf(path); !f.Open && f.Question != "" && time.Since(f.Last) < glanceFor && !s.glanced[id].at.Equal(f.Last) {
			said[id] = f
		}
	}
	s.mu.Unlock()
	if len(said) == 0 {
		return
	}
	// It ends at the first that is found, since a window rarely shows two.
	var there string
	seen, blind := s.Shown(ctx, func(text string) bool {
		for id, f := range said {
			if shows(text, f.Reply) {
				there = id
				return true
			}
		}
		return false
	})
	// Nothing was seen of the screen, so the next look tries again.
	if blind {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.glanced == nil {
		s.glanced = map[string]glanced{}
	}
	for id, f := range said {
		s.glanced[id] = glanced{f.Last, seen && id == there}
	}
}

// Hush reports whether June should not raise an item by herself: she is paused, so cannot see whether the owner is already there, or they have what it says in front of them now, or had when it came, or the window in front could not be read, so nobody can tell. It waits for a glance that runs, which may have found it. Input: the item's id.
func (s *Service) Hush(ctx context.Context, id string) bool {
	if s.Paused != nil && s.Paused() {
		return true
	}
	list, err := s.build(ctx, DefaultDays)
	i := slices.IndexFunc(list.Items, func(it Item) bool { return it.ID == id })
	if err != nil || i < 0 {
		return false
	}
	it := list.Items[i]
	s.glancing.Lock()
	defer s.glancing.Unlock()
	s.mu.Lock()
	was := s.glanced[id]
	s.mu.Unlock()
	if was.seen && was.at.Equal(it.LastAt) {
		return true
	}
	if s.Shown == nil {
		return false
	}
	shown, blind := s.Shown(ctx, func(text string) bool { return shows(text, it.Message) || shows(text, it.Question) })
	slog.Debug("looked whether the owner has an item in front", "item", id, "shown", shown, "blind", blind)
	return shown || blind
}
