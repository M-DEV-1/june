package work

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	goalsMost, goalWords, goalNameRunes = 6, 3, 40
	// leadWords and aheadWords are the most words the page's two sentences may have.
	leadWords, aheadWords = 14, 20
	// threadsTold is how many of the store's threads the writer hears of, about 12 tokens each.
	threadsTold = 12
	// stretch is the length of one piece of the day.
	stretch = 10 * time.Minute
)

// Goal is one thing the owner is trying to get done, as June groups the items: an id that stays while the goal is the same, a name of one to three everyday words, whether the owner chose that name, the items that belong to it and the store's threads it covers.
type Goal struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Named   bool     `json:"named_by_owner"`
	Items   []string `json:"items"`
	Threads []int64  `json:"threads"`
}

// Stretch is ten minutes of a day in which the owner was seen at work: when it began, its length in minutes, how many captures fell in it and the goal most of them belong to, "" when that is not known.
type Stretch struct {
	At   time.Time `json:"at"`
	Mins int       `json:"mins"`
	Seen int       `json:"seen"`
	Goal string    `json:"goal"`
}

// ErrNoGoal means no goal has the id that was named.
var ErrNoGoal = errors.New("no such goal")

// fitWords cuts text to whole sentences that fit most words, or returns "" when even the first does not.
func fitWords(text string, most int) string {
	text = strings.TrimSpace(text)
	for len(strings.Fields(text)) > most {
		cut := strings.LastIndexAny(strings.TrimRight(text, ".!? "), ".!?")
		if cut < 0 {
			return ""
		}
		text = text[:cut+1]
	}
	return text
}

// prepared reports whether June has something ready for the owner: a reply she drafted or a job of hers that is done.
func prepared(items []Item) bool {
	return slices.ContainsFunc(items, func(it Item) bool {
		return it.Source == "draft" && it.Draft != "" || it.Source == "job" && it.State == Done
	})
}

// goalsLine tells the writer the goals of the last page and the store's threads, as one JSON line each, for her to reuse the ids.
func goalsLine(current []Goal, threads []Thread) string {
	type told struct {
		ID    string `json:"id"`
		Name  string `json:"name"`
		Named bool   `json:"named_by_owner,omitempty"`
	}
	var b strings.Builder
	for _, g := range current {
		j, _ := json.Marshal(told{g.ID, g.Name, g.Named})
		b.WriteString("goal " + string(j) + "\n")
	}
	for _, t := range threads {
		j, _ := json.Marshal(t)
		b.WriteString("thread " + string(j) + "\n")
	}
	return b.String()
}

// Thread is one of the store's ongoing pieces of work as the writer hears of it.
type Thread struct {
	ID      int64  `json:"id"`
	Subject string `json:"subject"`
}

// drawnGoal is a goal as the writer answers it, with items by their "n".
type drawnGoal struct {
	ID, Name string
	Items    []int
	Threads  []int64
}

// goals checks the goals the writer drew against the last page's. Input: her goals, the last page's, the list and the threads she was told. Output: at most goalsMost goals, each with an id of the last page when she reused one and a new one otherwise, a name the owner chose kept as it is, and only items and threads that exist. A goal the owner named stays though she left it out.
func goals(drawn []drawnGoal, current []Goal, list List, threads []Thread) []Goal {
	next := 1
	for _, g := range current {
		if n, err := strconv.Atoi(strings.TrimPrefix(g.ID, "g")); err == nil && n >= next {
			next = n + 1
		}
	}
	out := []Goal{}
	for _, d := range drawn {
		if len(out) == goalsMost {
			break
		}
		g := Goal{ID: d.ID, Name: plain(d.Name, goalNameRunes), Items: []string{}, Threads: []int64{}}
		old := slices.IndexFunc(current, func(c Goal) bool { return c.ID == d.ID })
		if old >= 0 && current[old].Named {
			g.Name, g.Named = current[old].Name, true
		}
		if n := len(strings.Fields(g.Name)); n == 0 || n > goalWords && !g.Named {
			continue
		}
		if old < 0 || slices.ContainsFunc(out, func(o Goal) bool { return o.ID == g.ID }) {
			g.ID, next = fmt.Sprintf("g%d", next), next+1
		}
		for _, n := range d.Items {
			if n >= 1 && n <= len(list.Items) && !slices.Contains(g.Items, list.Items[n-1].ID) {
				g.Items = append(g.Items, list.Items[n-1].ID)
			}
		}
		for _, id := range d.Threads {
			if slices.ContainsFunc(threads, func(t Thread) bool { return t.ID == id }) && !slices.Contains(g.Threads, id) {
				g.Threads = append(g.Threads, id)
			}
		}
		out = append(out, g)
	}
	for _, c := range current {
		if c.Named && len(out) < goalsMost && !slices.ContainsFunc(out, func(o Goal) bool { return o.ID == c.ID }) {
			out = append(out, c)
		}
	}
	return out
}

// NameGoal gives a goal the owner's own name, which June keeps from then on. Input: the goal's id and the name. Output: ErrNoGoal when the page has no such goal, or an error for an empty name.
func (s *Service) NameGoal(id, name string) error {
	name = plain(name, goalNameRunes)
	if name == "" {
		return errors.New("a goal needs a name")
	}
	s.mu.Lock()
	var i int
	if i = -1; s.cache.Page != nil {
		i = slices.IndexFunc(s.cache.Page.Goals, func(g Goal) bool { return g.ID == id })
	}
	if i < 0 {
		s.mu.Unlock()
		return ErrNoGoal
	}
	s.cache.Page.Goals[i].Name, s.cache.Page.Goals[i].Named = name, true
	s.mu.Unlock()
	s.save()
	return nil
}

// threadsNow returns the store's active threads for the writer, newest first, or none when the store cannot be read.
func (s *Service) threadsNow(ctx context.Context) []Thread {
	if s.store == nil {
		return nil
	}
	active, err := s.store.ActiveThreads(ctx, threadsTold)
	if err != nil {
		return nil
	}
	var out []Thread
	for _, t := range active {
		out = append(out, Thread{t.ID, t.Subject})
	}
	return out
}

// day returns yesterday's and today's stretches in which the owner was seen, oldest first. Input: when each capture was made with the threads it belongs to, the goals and the time now. Output: one Stretch for every ten minutes with a capture; no app or title is in it.
func day(moments []Moment, goals []Goal, now time.Time) []Stretch {
	from := time.Date(now.Year(), now.Month(), now.Day()-1, 0, 0, 0, 0, now.Location())
	type tally struct {
		seen  int
		goals map[string]int
	}
	at := map[time.Time]*tally{}
	for _, m := range moments {
		if m.At.Before(from) || m.At.After(now) {
			continue
		}
		k := m.At.In(now.Location()).Truncate(stretch)
		if at[k] == nil {
			at[k] = &tally{goals: map[string]int{}}
		}
		at[k].seen++
		for _, g := range goals {
			if slices.ContainsFunc(m.Threads, func(id int64) bool { return slices.Contains(g.Threads, id) }) {
				at[k].goals[g.ID]++
			}
		}
	}
	out := []Stretch{}
	for k, t := range at {
		st := Stretch{At: k, Mins: int(stretch / time.Minute), Seen: t.seen}
		// The goal with the most captures names the stretch, and the first of the page's goals on a tie.
		for _, g := range goals {
			if t.goals[g.ID] > t.goals[st.Goal] {
				st.Goal = g.ID
			}
		}
		out = append(out, st)
	}
	slices.SortFunc(out, func(a, b Stretch) int { return a.At.Compare(b.At) })
	return out
}

// Moment is when one capture was made and the store's threads it belongs to.
type Moment struct {
	At      time.Time
	Threads []int64
}
