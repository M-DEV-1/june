package work

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"june/internal/db"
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

// Stretch is ten minutes of a day in which the owner was seen at work: the local clock time it began, how many captures fell in it and the goal most of them belong to, "" when that is not known.
type Stretch struct {
	At   time.Time `json:"at"`
	Seen int       `json:"seen"`
	Goal string    `json:"goal"`
}

// Day is one day's stretches, oldest first, with its date as 2006-01-02.
type Day struct {
	Date      string    `json:"date"`
	Stretches []Stretch `json:"stretches"`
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

// ready reports whether an item is something June has prepared for the owner: a reply she drafted or a job of hers that is done.
func ready(it Item) bool {
	return it.Source == "draft" && it.Draft != "" || it.Source == "job" && it.State == Done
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

// goals checks the goals the writer drew against the last page's. Input: her goals, the last page's, the list, the threads she was told and the highest number an id has had. Output: at most goalsMost goals and the new highest number. The goals the owner named come first, with their names and ids as they are, and are never dropped. The rest keep an id of the last page when she reused it and get a new one otherwise, so no id is given twice. Only items and threads that exist are kept, and an item stands in the first goal that names it.
func goals(drawn []drawnGoal, current []Goal, list List, threads []Thread, seq int) ([]Goal, int) {
	for _, g := range current {
		if n, err := strconv.Atoi(strings.TrimPrefix(g.ID, "g")); err == nil && n > seq {
			seq = n
		}
	}
	taken := map[string]bool{}
	fill := func(g Goal, d drawnGoal) Goal {
		g.Items, g.Threads = []string{}, []int64{}
		for _, n := range d.Items {
			if n >= 1 && n <= len(list.Items) && !taken[list.Items[n-1].ID] {
				taken[list.Items[n-1].ID] = true
				g.Items = append(g.Items, list.Items[n-1].ID)
			}
		}
		for _, id := range d.Threads {
			if slices.ContainsFunc(threads, func(t Thread) bool { return t.ID == id }) && !slices.Contains(g.Threads, id) {
				g.Threads = append(g.Threads, id)
			}
		}
		return g
	}
	out := []Goal{}
	used := map[int]bool{}
	for _, c := range current {
		if !c.Named {
			continue
		}
		d := slices.IndexFunc(drawn, func(d drawnGoal) bool { return d.ID == c.ID })
		if d < 0 {
			out = append(out, fill(c, drawnGoal{}))
			continue
		}
		used[d] = true
		out = append(out, fill(c, drawn[d]))
	}
	for i, d := range drawn {
		if len(out) >= goalsMost {
			break
		}
		g := Goal{ID: d.ID, Name: plain(d.Name, goalNameRunes)}
		if n := len(strings.Fields(g.Name)); used[i] || n == 0 || n > goalWords {
			continue
		}
		if !slices.ContainsFunc(current, func(c Goal) bool { return c.ID == d.ID }) || slices.ContainsFunc(out, func(o Goal) bool { return o.ID == d.ID }) {
			seq++
			g.ID = fmt.Sprintf("g%d", seq)
		}
		out = append(out, fill(g, d))
	}
	return out, seq
}

// NameGoal gives a goal the owner's own name, which June keeps from then on, or with an empty name gives the naming back to June. Input: the goal's id and the name. Output: ErrNoGoal when the page has no such goal.
func (s *Service) NameGoal(id, name string) error {
	name = plain(name, goalNameRunes)
	s.mu.Lock()
	i := -1
	if s.cache.Page != nil {
		i = slices.IndexFunc(s.cache.Page.Goals, func(g Goal) bool { return g.ID == id })
	}
	if i < 0 {
		s.mu.Unlock()
		return ErrNoGoal
	}
	if g := &s.cache.Page.Goals[i]; name == "" {
		g.Named = false
	} else {
		g.Name, g.Named = name, true
	}
	s.mu.Unlock()
	s.save()
	return nil
}

// goalKinds are the kinds of thread a goal can be about.
var goalKinds = []string{"work", "project", "learning"}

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
		// Only threads the compiler filed as work reach the writer; one about a person, a routine or entertainment may come from a private chat, which the store cannot tell apart.
		if slices.Contains(goalKinds, t.Kind) {
			out = append(out, Thread{t.ID, t.Subject})
		}
	}
	return out
}

// dayBack is how far back the last earlier day with captures is looked for.
const dayBack = 7

// seenDays returns today's stretches and those of the last earlier day within dayBack on which the owner was seen, the earlier day first. Input: when each capture was made with its threads, the goals and the time now. Output: for each of the two days that has captures, one Stretch for every ten minutes of the local clock with a capture; no app or title is in it.
func seenDays(moments []db.EpisodeMoment, goals []Goal, now time.Time) []Day {
	type tally struct {
		seen  int
		goals map[string]int
	}
	at := map[time.Time]*tally{}
	for _, m := range moments {
		l := m.At.In(now.Location())
		if l.After(now) || now.Sub(l) > dayBack*24*time.Hour {
			continue
		}
		// The local clock is cut, since a zone may sit 45 minutes off the hour.
		k := time.Date(l.Year(), l.Month(), l.Day(), l.Hour(), l.Minute()-l.Minute()%int(stretch/time.Minute), 0, 0, l.Location())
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
	byDate := map[string][]Stretch{}
	for k, t := range at {
		st := Stretch{At: k, Seen: t.seen}
		// The goal with the most captures names the stretch, and the first of the page's goals on a tie.
		for _, g := range goals {
			if t.goals[g.ID] > t.goals[st.Goal] {
				st.Goal = g.ID
			}
		}
		byDate[k.Format(time.DateOnly)] = append(byDate[k.Format(time.DateOnly)], st)
	}
	dates := slices.Sorted(maps.Keys(byDate))
	today := now.Format(time.DateOnly)
	// Today and the one day before it that has captures.
	if i := slices.Index(dates, today); i >= 0 {
		dates = dates[max(0, i-1):]
	} else if len(dates) > 0 {
		dates = dates[len(dates)-1:]
	}
	out := []Day{}
	for _, d := range dates {
		slices.SortFunc(byDate[d], func(a, b Stretch) int { return a.At.Compare(b.At) })
		out = append(out, Day{d, byDate[d]})
	}
	return out
}
