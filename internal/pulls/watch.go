package pulls

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"june/internal/util"
)

const (
	// every is how often the watcher looks.
	every = 10 * time.Minute
	// quiet is how long a pull request must have been left alone, so one that is still being pushed to is not reviewed.
	quiet = 10 * time.Minute
	// firstLook is how far back the first look reaches, so an old backlog is left alone.
	firstLook = 24 * time.Hour
	// within bounds one review.
	within = 30 * time.Minute
	// tellAgain is how long the owner is not told the same reason again.
	tellAgain = 7 * 24 * time.Hour
	// unused is how long a review has stood before it counts as ignored.
	unused = 4 * time.Hour
)

// ErrMoved means the pull request is not as it was reviewed, or the verdict does not allow an approval, and nothing was done.
var ErrMoved = errors.New("the pull request is not ready to approve as it was reviewed")

// Watcher reviews the pull requests that wait on the owner before they ask.
type Watcher struct {
	Store *Store
	// Review reviews the pull request at an address, given the earlier verdict or nil, and reports whether its repository is private.
	Review func(ctx context.Context, url string, before *Verdict) (Verdict, bool, error)
	// Busy reports whether June may start nothing now.
	Busy func() bool
	// PerDay is the most reviews in any 24 hours, 0 while the owner has not asked for any.
	PerDay func() int
	// Press is told when the owner approved a review or left one unused, and Less reports whether June should leave a review out; nil records nothing and leaves nothing out.
	Press func(kind, key, press string)
	Less  func(kind, key string) bool
	// Changed is called when a record was added or removed.
	Changed func()
	// Why says in one sentence what keeps a review from starting, and Tell gives it to the owner, at most once in tellAgain while it stays the same, also when June is started again.
	Why  func(error) string
	Tell func(string)

	// looked is when each pull request had last been touched at the look that dealt with it. It is Look's alone.
	looked map[string]time.Time
	// approving lets one press be acted on at a time.
	approving sync.Mutex
}

// gh runs one gh command without prompts. Output: what it printed.
func gh(ctx context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gh", args...)
	cmd.Env = append(os.Environ(), "GH_PROMPT_DISABLED=1")
	util.HideConsole(cmd)
	return cmd.Output()
}

func ghJSON(ctx context.Context, v any, args ...string) error {
	out, err := gh(ctx, args...)
	if err != nil {
		return err
	}
	return json.Unmarshal(out, v)
}

type login struct{ Login string }

type found struct {
	URL, Title string
	Number     int
	Repository struct{ NameWithOwner string }
	Author     login
	IsDraft    bool
	UpdatedAt  time.Time
}

type seen struct {
	State, HeadRefOid string
	Reviews           []struct {
		Author login
		Commit struct{ Oid string }
	}
}

// reviewedBy is the commit of the newest review the named person left, or "".
func (s seen) reviewedBy(name string) string {
	for _, r := range slices.Backward(s.Reviews) {
		if r.Author.Login == name {
			return r.Commit.Oid
		}
	}
	return ""
}

func view(ctx context.Context, url string) (s seen, err error) {
	return s, ghJSON(ctx, &s, "pr", "view", url, "--json", "state,headRefOid,reviews")
}

// Run looks every so often until ctx ends.
func (w *Watcher) Run(ctx context.Context) {
	for {
		w.Look(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

// Look removes the records that are dealt with and reviews what waits on the owner, one at a time. Requests made to a team the owner is in do not count. It does nothing and calls no gh while PerDay is 0, and says nothing where gh is missing or signed out.
func (w *Watcher) Look(ctx context.Context) {
	if w.PerDay() <= 0 || w.Busy() {
		return
	}
	var me login
	if err := ghJSON(ctx, &me, "api", "user"); err != nil || me.Login == "" {
		slog.Debug("reviews: gh is not signed in", "error", err)
		return
	}
	var since time.Time
	w.Store.change(func(s *state) {
		if s.Since.IsZero() {
			s.Since = time.Now().Add(-firstLook)
		}
		since = s.Since
	})
	// again holds those reviewed before, asked the requests for a review.
	var again, asked []found
	for _, list := range []struct {
		into *[]found
		by   string
	}{{&again, "--reviewed-by=@me"}, {&asked, "user-review-requested:@me"}} {
		if err := ghJSON(ctx, list.into, "search", "prs", list.by, "--state=open", "--sort=updated", "--limit=50", "--json", "url,title,number,repository,author,isDraft,updatedAt"); err != nil {
			slog.Debug("reviews: could not list pull requests", "error", err)
			return
		}
	}
	for _, r := range w.Store.Records() {
		again = append(again, found{URL: r.URL})
	}
	// A record tells that June reviewed it, but only the lists tell its title and when it was last touched.
	listed := map[string]found{}
	for _, p := range slices.Concat(again, asked) {
		if p.Title != "" {
			listed[p.URL] = p
		}
	}
	newest := func(a, b found) int {
		return cmp.Compare(listed[b.URL].UpdatedAt.UnixNano(), listed[a.URL].UpdatedAt.UnixNano())
	}
	slices.SortStableFunc(again, newest)
	slices.SortStableFunc(asked, newest)
	if w.looked == nil {
		w.looked = map[string]time.Time{}
	}
	w.prune(ctx, me.Login, listed)
	done := map[string]bool{}
	for i, p := range slices.Concat(again, asked) {
		p, ok := listed[p.URL]
		moved := i < len(again)
		if !ok || done[p.URL] || p.IsDraft || p.Author.Login == me.Login || p.UpdatedAt.Before(since) || time.Since(p.UpdatedAt) < quiet {
			continue
		}
		if !p.UpdatedAt.After(w.looked[p.URL]) || w.spent() {
			continue
		}
		if w.Less != nil && w.Less("review", p.Repository.NameWithOwner) {
			continue
		}
		now, err := view(ctx, p.URL)
		if err != nil || now.State != "OPEN" {
			continue
		}
		record, kept := w.Store.At(p.URL)
		theirs := now.reviewedBy(me.Login)
		// One reviewed before waits only once its head has moved, and a request that is not one of those comes in the second list.
		if moved && !kept && theirs == "" {
			continue
		}
		done[p.URL] = true
		if theirs == now.HeadRefOid || kept && record.Verdict.Head == now.HeadRefOid {
			w.looked[p.URL] = p.UpdatedAt
			continue
		}
		if ctx.Err() != nil || w.Busy() {
			continue
		}
		started := w.start(p.URL, now.HeadRefOid)
		w.looked[p.URL] = p.UpdatedAt
		if !started {
			continue
		}
		var before *Verdict
		if kept {
			before = &record.Verdict
		}
		// What keeps one from starting keeps the others too, except that a smaller repository can still fit on the disk.
		if err := w.review(ctx, p, me.Login, before); errors.Is(err, ErrCannotStart) && !errors.Is(err, ErrNoRoom) {
			return
		}
	}
}

// lastDay keeps the starts of the last 24 hours.
func lastDay(starts []time.Time) []time.Time {
	return slices.DeleteFunc(slices.Clone(starts), func(at time.Time) bool { return time.Since(at) >= 24*time.Hour })
}

// spent reports whether the last 24 hours have had their share of reviews.
func (w *Watcher) spent() bool {
	w.Store.mu.Lock()
	defer w.Store.mu.Unlock()
	return len(lastDay(w.Store.s.Starts)) >= w.PerDay()
}

// start counts one more review of head, and reports false when it was begun before or the day has had its share.
func (w *Watcher) start(url, head string) (ok bool) {
	w.Store.change(func(s *state) {
		if s.Tried[url] == head {
			return
		}
		s.Starts, s.Tried[url], ok = append(lastDay(s.Starts), time.Now()), head, true
	})
	return ok
}

// review reviews one pull request and keeps the verdict. Output: why there is none.
func (w *Watcher) review(ctx context.Context, p found, me string, before *Verdict) error {
	ctx, cancel := context.WithTimeout(ctx, within)
	defer cancel()
	v, private, err := w.Review(ctx, p.URL, before)
	if errors.Is(err, ErrCannotStart) {
		tell, why := false, w.Why(err)
		delete(w.looked, p.URL)
		w.Store.change(func(s *state) {
			if tell = why != s.Why || time.Since(s.Told) > tellAgain; tell {
				s.Told, s.Why = time.Now(), why
			}
			delete(s.Tried, p.URL)
			s.Starts = s.Starts[:max(len(s.Starts)-1, 0)]
		})
		slog.Warn("reviews: waiting until one can start", "error", err)
		if tell {
			w.Tell(why)
		}
		return err
	}
	if err != nil {
		// A review cut off by June ending is begun again next time.
		if errors.Is(ctx.Err(), context.Canceled) {
			w.Store.change(func(s *state) { delete(s.Tried, p.URL) })
		}
		slog.Warn("reviews: could not review a pull request", "error", err)
		return err
	}
	w.Store.change(func(s *state) {
		s.Records = slices.DeleteFunc(s.Records, func(r Record) bool { return r.URL == p.URL })
		s.LastID++
		s.Records = append(s.Records, Record{ID: s.LastID, Repo: p.Repository.NameWithOwner, Number: p.Number, Title: p.Title, Author: p.Author.Login, By: me, URL: p.URL, Private: private, At: time.Now(), Verdict: v})
	})
	w.Changed()
	return nil
}

// prune removes the records of pull requests that are closed, merged, or reviewed by the owner at the reviewed head. Input: the owner's login and the open pull requests just listed, of which one not touched since it was dealt with is not asked about.
func (w *Watcher) prune(ctx context.Context, me string, listed map[string]found) {
	for _, r := range w.Store.Records() {
		if p, ok := listed[r.URL]; ok && !p.UpdatedAt.After(w.looked[r.URL]) {
			continue
		}
		now, err := view(ctx, r.URL)
		if err == nil && (now.State != "OPEN" || now.reviewedBy(me) == r.Verdict.Head) {
			w.Store.drop(r.URL)
			w.Changed()
			// A pull request others finished soon after June's review says nothing about it.
			if now.reviewedBy(me) != "" {
				w.record(r, "took")
			} else if time.Since(r.At) >= unused {
				w.record(r, "ignored")
			}
		}
	}
}

// Approve approves the reviewed commit of a record, without a text. Output: ErrMoved when there is no such record, the verdict is not ready, the head has moved or gh is signed in as another login than at the review.
func (w *Watcher) Approve(ctx context.Context, id int64) error {
	w.approving.Lock()
	defer w.approving.Unlock()
	r, ok := w.Store.Get(id)
	if !ok || r.Verdict.Verdict != Ready {
		return ErrMoved
	}
	var me login
	if err := ghJSON(ctx, &me, "api", "user"); err != nil {
		return fmt.Errorf("could not ask gh who is signed in: %w", err)
	}
	if me.Login != r.By {
		return ErrMoved
	}
	now, err := view(ctx, r.URL)
	if err != nil {
		return fmt.Errorf("could not ask gh for the head: %w", err)
	}
	if now.State != "OPEN" || !strings.EqualFold(now.HeadRefOid, r.Verdict.Head) {
		return ErrMoved
	}
	// The commit is named, so a push made just now is not approved with it.
	if _, err := gh(ctx, "api", "--method", "POST", fmt.Sprintf("repos/%s/pulls/%d/reviews", r.Repo, r.Number), "-f", "event=APPROVE", "-f", "commit_id="+r.Verdict.Head); err != nil {
		return fmt.Errorf("gh could not approve: %w", err)
	}
	w.Store.drop(r.URL)
	w.Changed()
	w.record(r, "took")
	return nil
}

// record tells Press about a review, counted by its repository.
func (w *Watcher) record(r Record, press string) {
	if w.Press != nil {
		w.Press("review", r.Repo, press)
	}
}
