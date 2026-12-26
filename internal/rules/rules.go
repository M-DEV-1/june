// Package rules counts what the owner does with the things June shows, and makes June do less of a kind that is put off or ignored time after time.
package rules

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"june/internal/db"
)

// The presses June counts: something of hers was used, was put off, or was prepared and left unused. Back is a put-off that was undone, which takes the last one away again.
const (
	Took    = "took"
	Later   = "later"
	Ignored = "ignored"
	Back    = "back"
)

// does says what a rule makes June leave out, with {} for the key. The first three are kinds of work items, the others of notices. A kind that is not here is not counted: leaving out a chat could hide a message, and the morning brief is read and dismissed.
var does = map[string]string{
	"session": "{}: June no longer gets ahead on the coding sessions there.",
	"job":     "{}: June no longer gets ahead on her jobs there.",
	"review":  "{}: June no longer reviews its pull requests ahead.",
	"task":    "New tasks from calls: June no longer alerts you.",
	"card":    "What a call led to: June no longer alerts you.",
}

// A rule needs minPresses on its key since anything of it was last used, and lasts db.PressWindow, which is also how far back presses count.
const minPresses = 5

// ErrNotFound is returned by Set and Forget for a rule id that is not there.
var ErrNotFound = db.ErrNoRule

// Rule is a rule as the owner sees it.
type Rule struct {
	ID   int64  `json:"id"`
	Says string `json:"says"`
	On   bool   `json:"on"`
}

// Rules counts presses and keeps the rules made from them.
type Rules struct {
	store *db.Store
	told  func(says string)
	now   func() time.Time
	// mu keeps one press's counting from overlapping another's, so a rule is not made from presses a newer "took" has cancelled.
	mu sync.Mutex
}

// New returns the rules kept in store. told is called with the sentence of each new rule.
func New(store *db.Store, told func(says string)) *Rules {
	return &Rules{store: store, told: told, now: time.Now}
}

// Press records what the owner did and makes or drops rules from it. An error is logged.
func (r *Rules) Press(kind, key, press string) {
	made, err := r.press(context.Background(), kind, key, press)
	if err != nil {
		slog.Warn("could not count a press", "kind", kind, "press", press, "error", err)
	}
	if made != nil {
		r.told(says(*made))
	}
}

// press does the work of Press. Output: the rule it made, or nil.
func (r *Rules) press(ctx context.Context, kind, key, press string) (*db.Rule, error) {
	if does[kind] == "" || key == "" {
		return nil, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	since := now.Add(-db.PressWindow)
	if press == Ignored {
		if on, err := r.store.HasRule(ctx, kind, key, since); err != nil || on {
			return nil, err
		}
	}
	if press == Back {
		if err := r.store.DropLastPress(ctx, kind, key, Later); err != nil {
			return nil, err
		}
	} else if err := r.store.AddPress(ctx, kind, key, press, now); err != nil {
		return nil, err
	}
	if press == Took {
		return nil, r.store.DropRule(ctx, kind, key)
	}
	last, err := r.store.RuleMade(ctx, kind, key)
	if err != nil {
		return nil, err
	}
	// Presses from before a rule lapsed count no more.
	if lapsed := last.Add(db.PressWindow); !last.IsZero() && lapsed.Before(now) && lapsed.After(since) {
		since = lapsed
	}
	count, err := r.store.CountPresses(ctx, kind, key, since)
	if err == nil && press == Back && count < minPresses {
		err = r.store.DropRule(ctx, kind, key)
	}
	if err != nil || press == Back || count < minPresses {
		return nil, err
	}
	rule := db.Rule{Kind: kind, Key: key, Made: now, Count: count}
	added, err := r.store.AddRule(ctx, rule, now.Add(-db.PressWindow))
	if err != nil || !added {
		return nil, err
	}
	return &rule, nil
}

// Less says whether June should do less of this kind and key. It says false on an error.
func (r *Rules) Less(kind, key string) bool {
	on, err := r.store.HasRule(context.Background(), kind, key, r.now().Add(-db.PressWindow))
	if err != nil {
		slog.Warn("could not read the rules", "kind", kind, "error", err)
	}
	return on
}

// List returns the rules that are on or that the owner turned off, newest first.
func (r *Rules) List(ctx context.Context) ([]Rule, error) {
	stored, err := r.store.Rules(ctx, r.now().Add(-db.PressWindow))
	if err != nil {
		return nil, err
	}
	out := make([]Rule, len(stored))
	for i, s := range stored {
		out[i] = Rule{ID: s.ID, Says: says(s), On: s.On}
	}
	return out, nil
}

// Set turns a rule on or off.
func (r *Rules) Set(ctx context.Context, id int64, on bool) error {
	return r.store.SetRule(ctx, id, on, r.now())
}

// Forget deletes a rule and the presses behind it.
func (r *Rules) Forget(ctx context.Context, id int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.store.ForgetRule(ctx, id)
}

// says is the sentence a rule is shown and announced with. A folder is named by its last part.
func says(r db.Rule) string {
	label := r.Key
	if filepath.IsAbs(label) {
		label = filepath.Base(label)
	}
	return fmt.Sprintf("%s You put off or left the last %d.", strings.ReplaceAll(does[r.Kind], "{}", label), r.Count)
}
