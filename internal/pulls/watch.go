package pulls

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"june/internal/util"
)

// ErrMoved means the pull request is not as it was reviewed, or the verdict does not allow an approval, and nothing was done.
var ErrMoved = errors.New("the pull request is not ready to approve as it was reviewed")

// Watcher approves the reviewed pull requests the owner presses on.
type Watcher struct {
	Store *Store
	// Press is told when the owner approved a review; nil records nothing.
	Press func(kind, key, press string)
	// Changed is called when a record was removed.
	Changed func()

	// approving lets one press be acted on at a time.
	approving sync.Mutex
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
	if _, err := GH(ctx, "api", "--method", "POST", fmt.Sprintf("repos/%s/pulls/%d/reviews", r.Repo, r.Number), "-f", "event=APPROVE", "-f", "commit_id="+r.Verdict.Head); err != nil {
		return fmt.Errorf("gh could not approve: %w", err)
	}
	w.Store.drop(r.URL)
	w.Changed()
	if w.Press != nil {
		w.Press("review", r.Repo, "took")
	}
	return nil
}
