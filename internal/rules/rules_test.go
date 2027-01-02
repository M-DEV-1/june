package rules

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"june/internal/db"
	"june/internal/db/dbtest"
)

// step is n presses of one sort, ago days before now.
type step struct {
	press string
	n     int
	ago   int
	// keys spreads the presses over this many keys, one when zero.
	keys int
}

func newRules(t *testing.T) (*Rules, *[]string) {
	var mu sync.Mutex
	told := &[]string{}
	return New(dbtest.Open(t), func(says string) {
		mu.Lock()
		defer mu.Unlock()
		*told = append(*told, says)
	}), told
}

func run(r *Rules, steps []step) {
	for _, s := range steps {
		at := time.Now().AddDate(0, 0, -s.ago)
		r.now = func() time.Time { return at }
		for i := range s.n {
			r.Press("job", fmt.Sprintf("key%d", i%max(s.keys, 1)), s.press)
		}
	}
	r.now = time.Now
}

func TestRulesFromPresses(t *testing.T) {
	for name, c := range map[string]struct {
		steps []step
		// key0 is whether June does less for the key pressed on.
		key0 bool
		told int
	}{
		"one later":                     {steps: []step{{press: Later, n: 1}}},
		"four later and one ignored":    {steps: []step{{press: Later, n: 4}, {press: Ignored, n: 1}}, key0: true, told: 1},
		"took starts over":              {steps: []step{{press: Later, n: 4}, {press: Took, n: 1}, {press: Later, n: 4}}},
		"later of 31 days ago":          {steps: []step{{press: Later, n: 5, ago: 31}}, told: 1},
		"a took after a rule":           {steps: []step{{press: Later, n: 5}, {press: Took, n: 1}, {press: Later, n: 4}}, told: 1},
		"twelve later on three keys":    {steps: []step{{press: Later, n: 12, keys: 3}}},
		"ten later on one key":          {steps: []step{{press: Later, n: 10}}, key0: true, told: 1},
		"one of five undone":            {steps: []step{{press: Later, n: 4}, {press: Back, n: 1}, {press: Later, n: 1}}},
		"the fifth undone":              {steps: []step{{press: Later, n: 5}, {press: Back, n: 1}}, told: 1},
		"undone after a sixth":          {steps: []step{{press: Later, n: 5, ago: 1}, {press: Later, n: 1}, {press: Back, n: 1}}, key0: true, told: 1},
		"undone when old ones are gone": {steps: []step{{press: Later, n: 4, ago: 29}, {press: Later, n: 1, ago: 20}, {press: Later, n: 1, ago: -5}, {press: Back, n: 1, ago: -5}}, key0: true, told: 1},
		"a lapsed rule":                 {steps: []step{{press: Later, n: 5, ago: 31}, {press: Later, n: 4}}, told: 1},
		"a lapsed rule made again":      {steps: []step{{press: Later, n: 5, ago: 31}, {press: Later, n: 5}}, key0: true, told: 2},
		"presses during a lapsed rule":  {steps: []step{{press: Later, n: 5, ago: 45}, {press: Later, n: 5, ago: 20}, {press: Later, n: 4}}, told: 1},
	} {
		t.Run(name, func(t *testing.T) {
			r, told := newRules(t)
			run(r, c.steps)
			if key0, other := r.Less("job", "key0"), r.Less("job", "unseen"); key0 != c.key0 || other {
				t.Errorf("less for the pressed key %v and another %v, want %v and false", key0, other, c.key0)
			}
			if len(*told) != c.told {
				t.Errorf("told %q, want %d", *told, c.told)
			}
		})
	}
}

// A chat, the morning brief and anything without a key make no rule, however often they are put off.
func TestWhatIsNotCounted(t *testing.T) {
	r, told := newRules(t)
	for range 20 {
		r.Press("draft", "chat/Somebody", Later)
		r.Press("brief", "tasks", Later)
		r.Press("job", "", Later)
	}
	if len(*told) != 0 || r.Less("draft", "chat/Somebody") || r.Less("brief", "tasks") || r.Less("job", "") {
		t.Fatalf("told %q", *told)
	}
}

func TestOffAndForget(t *testing.T) {
	ctx := context.Background()
	r, told := newRules(t)
	run(r, []step{{press: Later, n: 5}})
	list, err := r.List(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("list: %v %v", list, err)
	}
	for _, rule := range list {
		if !strings.Contains(strings.ToLower(rule.Says), "key0: june no longer gets ahead on her jobs there.") || !strings.Contains(rule.Says, "the last 5") {
			t.Errorf("says %q", rule.Says)
		}
		if err := r.Set(ctx, rule.ID, false); err != nil {
			t.Fatal(err)
		}
	}
	run(r, []step{{press: Later, n: 10}, {press: Took, n: 1}, {press: Later, n: 5}})
	after, _ := r.List(ctx)
	if len(after) != 1 || after[0].On || r.Less("job", "key0") || len(*told) != 1 {
		t.Fatalf("off rules changed: %v, told %q", after, *told)
	}
	for _, rule := range after {
		if err := r.Forget(ctx, rule.ID); err != nil {
			t.Fatal(err)
		}
	}
	run(r, []step{{press: Later, n: 4}})
	if list, _ := r.List(ctx); len(list) != 0 {
		t.Fatalf("forgotten presses still count: %v", list)
	}
	if !errors.Is(r.Forget(ctx, 999), ErrNotFound) || !errors.Is(r.Set(ctx, 999, true), ErrNotFound) {
		t.Fatal("unknown id")
	}
}

func TestPressesAtOnce(t *testing.T) {
	r, told := newRules(t)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			for range 10 {
				r.Press("job", "key0", Later)
				r.Less("job", "key0")
			}
		})
	}
	wg.Wait()
	if len(*told) != 1 {
		t.Fatalf("told %q, want it once", *told)
	}
}

func TestARuleOfAKindNoLongerCountedIsNotListed(t *testing.T) {
	store := dbtest.Open(t)
	now := time.Now()
	if _, err := store.AddRule(t.Context(), db.Rule{Kind: "gone", Key: "acme/api", Made: now, Count: 5}, now.Add(-db.PressWindow)); err != nil {
		t.Fatal(err)
	}
	if list, err := New(store, func(string) {}).List(t.Context()); err != nil || len(list) != 0 {
		t.Errorf("%+v, %v", list, err)
	}
}
