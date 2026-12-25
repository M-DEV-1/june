//go:build taskeval && linux

package taskeval

import (
	"context"
	"fmt"
	"strings"
	"time"

	"june/internal/db"
	"june/taskeval/fixture"
)

// row is one stored note or screen capture and how many days old it is. A kind of "" is a screen capture with the given window title.
type row struct {
	kind, title, text string
	days              int
}

// recallCase is one seeded question: the rows to store, what some tool result line must hold, what June must never be given, and what the answer must hold.
type recallCase struct {
	question, query, since, until, say, never string
	rows                                      []row
	want                                      [][]string
}

// ago is the time the given number of days before now.
func ago(days int) time.Time { return time.Now().UTC().AddDate(0, 0, -days) }

// recallTask turns a case builder into a memoryTask. The builder gets a project, its owner, another owner and two four-digit numbers, all from the seed.
func recallTask(name string, build func(project, owner, other, a, b string) recallCase) memoryTask {
	of := func(w fixture.World) recallCase {
		p := w.Projects[w.OwnerQ]
		a := 3000 + w.Seed*137%3000
		return build(p.Name, p.Owner, w.Projects[(w.OwnerQ+1)%len(w.Projects)].Owner, fmt.Sprint(a), fmt.Sprint(a+3001))
	}
	return memoryTask{
		name: name, script: "recall",
		seed: func(ctx context.Context, store *db.Store, w fixture.World) error {
			for _, r := range of(w).rows {
				table, id, err := "notes", int64(0), error(nil)
				if r.kind == "" {
					table = "episodes"
					id, err = store.LogEpisode(ctx, "Browser", r.title, r.text)
				} else {
					id, err = store.LogNote(ctx, r.text, r.kind)
				}
				if err == nil {
					_, err = store.DB().ExecContext(ctx, "UPDATE "+table+" SET created_at = ? WHERE id = ?", ago(r.days).Format(time.DateTime), id)
					// A seeded fact was last confirmed when it was written.
					if err == nil && table == "notes" {
						_, err = store.DB().ExecContext(ctx, "UPDATE notes SET updated_at = created_at WHERE id = ?", id)
					}
				}
				if err != nil {
					return err
				}
			}
			return nil
		},
		question: func(w fixture.World) string { return of(w).question },
		vars: func(w fixture.World) map[string]string {
			c := of(w)
			return map[string]string{"query": c.query, "since": c.since, "until": c.until, "say": c.say}
		},
		toolsHave: func(w fixture.World, tools string) error {
			c := of(w)
			for _, parts := range c.want {
				if err := lineWith(tools, parts...); err != nil {
					return err
				}
			}
			given := tools
			if c.since == "" {
				given += model.firstPrompt() // a windowed question's first turn is filled by an unwindowed search
			}
			if c.never != "" && strings.Contains(given, c.never) {
				return fmt.Errorf("June was given %q", c.never)
			}
			return nil
		},
		answerOK: func(w fixture.World, answer string) error {
			c := of(w)
			if !strings.Contains(answer, c.say) || c.never != "" && strings.Contains(answer, c.never) {
				return fmt.Errorf("answer must hold %q and not %q", c.say, c.never)
			}
			return nil
		},
	}
}

// oneCapture asks for a label seen on a single screen capture that many days old, among six notes and six meetings on the same words.
func oneCapture(days int) memoryTask {
	return recallTask(fmt.Sprintf("one_capture_%dd", days), func(p, _, _, a, _ string) recallCase {
		c := recallCase{question: "What is the rack label of the " + p + " staging server?", query: p + " staging server rack label", say: a, want: [][]string{{a}},
			rows: []row{{text: p + " staging server rack label " + a, days: days}}}
		for _, about := range []string{"restart", "backup", "patching", "access", "cost", "logging"} {
			c.rows = append(c.rows, row{kind: "fact", text: p + " staging server " + about + " is planned."},
				row{kind: "meeting", text: p + " meeting: discussed staging server " + about + "."})
		}
		return c
	})
}

var recallTasks = []memoryTask{
	oneCapture(3), oneCapture(14), oneCapture(40),
	recallTask("late_in_capture", func(p, _, _, a, _ string) recallCase {
		return recallCase{question: "What is the " + p + " rollback ticket?", query: p + " rollback ticket", say: a, want: [][]string{{a}},
			rows: []row{{text: p + " release page. " + strings.Repeat("Routine status line with nothing new. ", 40) + "Rollback ticket " + a + "."}}}
	}),
	recallTask("window_title", func(p, _, _, a, _ string) recallCase {
		return recallCase{question: "What is the " + p + " invoice number?", query: p + " invoice number", say: a, want: [][]string{{a}},
			rows: []row{{title: p + " invoice " + a, text: "Loading, please wait."}}}
	}),
	recallTask("absent", func(p, _, _, a, _ string) recallCase {
		return recallCase{question: "What is the door code for " + p + "?", query: p + " door code", say: "not in memory", never: a,
			rows: []row{{kind: "fact", text: "The gym locker code is " + a + "."}}}
	}),
	recallTask("false_premise", func(p, owner, other, _, _ string) recallCase {
		return recallCase{question: "When did " + other + " take over " + p + "?", query: other + " owner of " + p, say: owner, want: [][]string{{owner, p}}}
	}),
	recallTask("time_window", func(p, _, _, a, b string) recallCase {
		text := p + " signup count on the dashboard: "
		c := recallCase{question: "What was the " + p + " signup count one to two weeks ago?", query: p + " signup count", say: a, never: b,
			since: ago(14).Format(time.DateOnly), until: ago(7).Format(time.DateOnly), want: [][]string{{a}}}
		c.rows = []row{{text: text + a, days: 10}, {text: text + b, days: 2}, {text: text + b, days: 30}}
		return c
	}),
	recallTask("changed_fact", func(p, _, _, a, b string) recallCase {
		return recallCase{question: "What is the " + p + " budget?", query: p + " budget", say: b, want: [][]string{{b, ago(3).Format(time.DateOnly)}},
			rows: []row{{kind: "fact", text: p + " budget is " + a + ".", days: 30}, {kind: "fact", text: p + " budget is now " + b + ".", days: 3}}}
	}),
	recallTask("meeting_and_capture", func(p, owner, _, a, _ string) recallCase {
		return recallCase{question: "How much is the quote " + owner + " agreed to send for " + p + "?", query: p + " quote", say: a,
			want: [][]string{{owner, "agreed to send"}, {a}},
			rows: []row{{kind: "meeting", text: p + " sync: " + owner + " agreed to send the printer quote."}, {text: "Printer quote for " + p + ", total " + a + " rupees."}}}
	}),
}
