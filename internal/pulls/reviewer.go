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
	"strconv"
	"strings"
	"sync"
	"time"

	"june/internal/util"
)

// within bounds one review, and so how long anyone waits for it.
const within = 30 * time.Minute

// recheck is how long a waiting card's pull request is not looked up again.
const recheck = 10 * time.Minute

// ErrSettled means the pull request was merged or closed, so its record is gone and nothing was approved.
var ErrSettled = errors.New("this pull request is already merged or closed, so nothing was approved")

// ErrNothingToReview means a review was asked for of a pull request that is merged or closed.
var ErrNothingToReview = errors.New("this pull request is already merged or closed, so there is nothing to review")

// ErrApproved means the owner has approved the pull request's newest commit.
var ErrApproved = errors.New("you have already approved this pull request at its newest commit")

// failed is the verdict of a review that could not be done, which can never be approved.
const failed = "failed"

// ErrMoved means the pull request is not as it was reviewed, or the verdict does not allow an approval, and nothing was done.
var ErrMoved = errors.New("the pull request is not ready to approve as it was reviewed")

// Reviewer reviews pull requests when asked, keeps each verdict as a record for a card, and approves one on the owner's press.
type Reviewer struct {
	Store *Store
	// Review reviews the pull request at an address, given the earlier verdict or nil, and reports whether its repository is private.
	Review func(ctx context.Context, url string, before *Verdict) (Verdict, bool, error)
	// Why says in one sentence why a review could not be done.
	Why func(error) string
	// Changed is called when a record was added or removed.
	Changed func()

	mu      sync.Mutex
	running map[string]*Run
	// checked is when each waiting pull request was last looked up, by address.
	checked map[string]time.Time
	// approving lets one press be acted on at a time.
	approving sync.Mutex
}

// Run is one review, under way or done.
type Run struct {
	done    chan struct{}
	verdict Verdict
	private bool
	err     error
}

// Wait returns what the review found, or ctx's error when ctx ends first, and the review goes on.
func (r *Run) Wait(ctx context.Context) (Verdict, bool, error) {
	select {
	case <-r.done:
		return r.verdict, r.private, r.err
	case <-ctx.Done():
		return Verdict{}, false, ctx.Err()
	}
}

// Start reviews the pull request at an address, or joins the review of it that is already running. ctx bounds the review itself.
func (w *Reviewer) Start(ctx context.Context, url string) *Run {
	key := strings.ToLower(url)
	w.mu.Lock()
	defer w.mu.Unlock()
	if r := w.running[key]; r != nil {
		return r
	}
	if w.running == nil {
		w.running = map[string]*Run{}
	}
	r := &Run{done: make(chan struct{})}
	w.running[key] = r
	go func() {
		ctx, cancel := context.WithTimeout(ctx, within)
		defer cancel()
		r.verdict, r.private, r.err = w.review(ctx, url)
		w.mu.Lock()
		delete(w.running, key)
		w.mu.Unlock()
		close(r.done)
	}()
	return r
}

// Check looks up, in the background, each of the waiting pull requests at urls not looked up for recheck, and removes the records of those merged or closed.
func (w *Reviewer) Check(ctx context.Context, urls []string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	// Only what is waiting now is remembered.
	checked := map[string]time.Time{}
	var due []string
	for _, url := range urls {
		at := w.checked[url]
		if time.Since(at) >= recheck {
			at = time.Now()
			due = append(due, url)
		}
		checked[url] = at
	}
	w.checked = checked
	if len(due) == 0 {
		return
	}
	go func() {
		for _, url := range due {
			if now, err := view(ctx, url); err == nil && now.State != "OPEN" {
				w.settle(url)
			}
		}
	}()
}

func (w *Reviewer) settle(url string) {
	w.Store.settled(url)
	w.Changed()
}

// Refused says why no review of the pull request at an address is to be started: ErrNothingToReview, ErrApproved with whether its repository is private, or nil, also when gh cannot tell.
func (w *Reviewer) Refused(ctx context.Context, url string) (private bool, err error) {
	now, err := view(ctx, url)
	if err != nil {
		return false, nil
	}
	if now.State != "OPEN" {
		w.settle(url)
		return false, ErrNothingToReview
	}
	if a, ok := w.Store.approvedAt(url); ok && strings.EqualFold(now.HeadRefOid, a.Head) {
		return a.Private, ErrApproved
	}
	return false, nil
}

// review reviews one pull request and keeps the verdict, or why there is none, unless June is ending. A review of the commit already kept keeps the record's id.
func (w *Reviewer) review(ctx context.Context, url string) (Verdict, bool, error) {
	var before *Verdict
	kept, ok := w.Store.At(url)
	if ok && kept.Verdict.Head != "" {
		before = &kept.Verdict
	}
	v, private, err := w.Review(ctx, url, before)
	if errors.Is(ctx.Err(), context.Canceled) {
		return v, private, ctx.Err()
	}
	shown := v
	if err != nil {
		slog.Warn("reviews: could not review a pull request", "error", err)
		shown = Verdict{Verdict: failed, Why: w.Why(err)}
		// A try that failed keeps the earlier verdict and says so beside it.
		if before != nil {
			w.Store.unfinished(url, shown.Why)
			w.Changed()
			return v, private, err
		}
	}
	// gh may be missing or signed out, and the card then has no title and cannot approve.
	record := about(context.WithoutCancel(ctx), url)
	record.Private, record.At, record.Verdict = private, time.Now(), shown
	w.Store.change(func(s *state) {
		i := slices.IndexFunc(s.Records, func(r Record) bool { return strings.EqualFold(r.URL, url) })
		if i >= 0 && shown.Head != "" && s.Records[i].Verdict.Head == shown.Head {
			record.ID = s.Records[i].ID
		} else {
			s.LastID++
			record.ID = s.LastID
		}
		if i >= 0 {
			s.Records = slices.Delete(s.Records, i, i+1)
		}
		s.Records = append(s.Records, record)
	})
	w.Changed()
	return v, private, err
}

// about is a record of the pull request at an address of the form https://github.com/owner/name/pull/number, with what gh tells of it.
func about(ctx context.Context, url string) Record {
	parts := strings.Split(url, "/")
	r := Record{URL: url, Repo: parts[3] + "/" + parts[4]}
	r.Number, _ = strconv.Atoi(parts[6])
	var got struct {
		Title  string
		Author login
	}
	var me login
	if err := errors.Join(ghJSON(ctx, &got, "pr", "view", url, "--json", "title,author"), ghJSON(ctx, &me, "api", "user")); err != nil {
		slog.Debug("reviews: gh could not tell about a pull request", "error", err)
	}
	r.Title, r.Author, r.By = cmp.Or(got.Title, fmt.Sprintf("%s #%d", r.Repo, r.Number)), got.Author.Login, me.Login
	return r
}

// GH runs one gh command without prompts. Output: what it printed.
func GH(ctx context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gh", args...)
	cmd.Env = append(os.Environ(), "GH_PROMPT_DISABLED=1")
	util.HideConsole(cmd)
	return cmd.Output()
}

func ghJSON(ctx context.Context, v any, args ...string) error {
	out, err := GH(ctx, args...)
	if err != nil {
		return err
	}
	return json.Unmarshal(out, v)
}

type login struct{ Login string }

type seen struct {
	State, HeadRefOid string
}

func view(ctx context.Context, url string) (s seen, err error) {
	return s, ghJSON(ctx, &s, "pr", "view", url, "--json", "state,headRefOid")
}

// Approve approves the reviewed commit of a record, without a text. Output: ErrMoved when there is no such record, the verdict is not ready, the head has moved or gh is signed in as another login than at the review.
func (w *Reviewer) Approve(ctx context.Context, id int64) error {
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
	if now.State != "OPEN" {
		w.settle(r.URL)
		return ErrSettled
	}
	if !strings.EqualFold(now.HeadRefOid, r.Verdict.Head) {
		return ErrMoved
	}
	// The commit is named, so a push made just now is not approved with it.
	if _, err := GH(ctx, "api", "--method", "POST", fmt.Sprintf("repos/%s/pulls/%d/reviews", r.Repo, r.Number), "-f", "event=APPROVE", "-f", "commit_id="+r.Verdict.Head); err != nil {
		return fmt.Errorf("gh could not approve: %w", err)
	}
	w.Store.approve(r)
	w.Changed()
	return nil
}
