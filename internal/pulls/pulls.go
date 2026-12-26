// Package pulls holds what June's reviews of pull requests found, watches for the ones that wait on the owner, and approves one when the owner presses.
package pulls

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"june/internal/util"
)

// Ready is the verdict that allows an approval.
const Ready = "ready"

// Offer is the sentence that asks the owner whether June may review pull requests ahead, and the instruction in a habit that makes her.
const Offer = "Review the pull requests that wait for you."

// Reads reports whether pull requests can be read from a place, given as an address without its scheme.
func Reads(place string) bool {
	host, _, _ := strings.Cut(place, "/")
	return host == "github.com"
}

// Verdicts are the verdicts a review can give.
var Verdicts = []string{Ready, "not_ready", "unfinished"}

// Verdict is what one review of a pull request found. Head is the commit June fetched and had reviewed.
type Verdict struct {
	Head    string   `json:"head"`
	Verdict string   `json:"verdict"`
	Why     string   `json:"why"`
	MustFix []Fault  `json:"must_fix"`
	Note    string   `json:"note"`
	Done    []string `json:"done"`
	// Summary says what the change does.
	Summary string `json:"summary"`
}

// Fault is one thing the author must fix.
type Fault struct {
	Breaks  string `json:"breaks"`
	Where   string `json:"where"`
	Fix     string `json:"fix"`
	Checked string `json:"checked"`
}

// String is the verdict as an account for a person or a model to read.
func (v Verdict) String() string {
	b := &strings.Builder{}
	fmt.Fprintf(b, "%s\nVerdict on commit %.12s: %s. %s", v.Summary, v.Head, strings.ReplaceAll(v.Verdict, "_", " "), v.Why)
	for i, f := range v.MustFix {
		fmt.Fprintf(b, "\n%d. %s (%s) Fix: %s Checked: %s", i+1, f.Breaks, f.Where, f.Fix, f.Checked)
	}
	for _, d := range v.Done {
		fmt.Fprintf(b, "\nDone since the last review: %s", d)
	}
	if v.Note != "" {
		fmt.Fprintf(b, "\nNote to the author: %s", v.Note)
	}
	return b.String()
}

// Record is one pull request the watcher reviewed and the owner has not dealt with yet.
type Record struct {
	ID     int64  `json:"id"`
	Repo   string `json:"repo"`
	Number int    `json:"number"`
	Title  string `json:"title"`
	// Author is the login of who opened it, and By the login gh was signed in as at the review.
	Author  string    `json:"author"`
	By      string    `json:"by"`
	URL     string    `json:"url"`
	Private bool      `json:"private"`
	At      time.Time `json:"at"`
	Verdict Verdict   `json:"verdict"`
}

// ErrCannotStart means something about this computer keeps every review from starting for now, so the one asked for is not counted and is tried again.
var ErrCannotStart = errors.New("no review can start now")

// ErrNoRoom means the disk is too full to start a review.
var ErrNoRoom = fmt.Errorf("%w: too little free disk space", ErrCannotStart)

// state is the file's content. Since is how far back the first look reached, Starts when the reviews of the last day began, Tried the head last started on for each address, so a review that failed is not begun again, and Told when the owner last heard why none can start, with Why the sentence they heard.
type state struct {
	Since   time.Time         `json:"since"`
	LastID  int64             `json:"last_id"`
	Starts  []time.Time       `json:"starts"`
	Tried   map[string]string `json:"tried"`
	Records []Record          `json:"records"`
	Told    time.Time         `json:"told,omitzero"`
	Why     string            `json:"why,omitempty"`
}

// Store keeps the watcher's state in a private file.
type Store struct {
	path string
	mu   sync.Mutex
	s    state
}

// Open reads the store at path, which need not exist yet. A file that cannot be understood is kept aside, and ids then start from the time, so that an old id never names another pull request.
func Open(path string) *Store {
	st := &Store{path: path}
	if b, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(b, &st.s); err != nil {
			aside := fmt.Sprintf("%s.damaged-%d", path, time.Now().Unix())
			slog.Warn("reviews: could not read what was kept", "kept_as", aside, "error", errors.Join(err, os.Rename(path, aside)))
			st.s = state{LastID: time.Now().Unix()}
		}
	}
	if st.s.Tried == nil {
		st.s.Tried = map[string]string{}
	}
	return st
}

// change applies fn under the lock and writes the file.
func (st *Store) change(fn func(*state)) {
	st.mu.Lock()
	defer st.mu.Unlock()
	fn(&st.s)
	b, err := json.Marshal(st.s)
	if err == nil {
		err = util.WriteFileAtomic(st.path, b, 0o600)
	}
	if err != nil {
		slog.Warn("reviews: could not keep a review", "error", err)
	}
}

// Records returns the reviews the owner has not dealt with.
func (st *Store) Records() []Record {
	st.mu.Lock()
	defer st.mu.Unlock()
	return slices.Clone(st.s.Records)
}

// find returns the first record that match accepts.
func (st *Store) find(match func(Record) bool) (Record, bool) {
	records := st.Records()
	if i := slices.IndexFunc(records, match); i >= 0 {
		return records[i], true
	}
	return Record{}, false
}

// Get returns the record with an id.
func (st *Store) Get(id int64) (Record, bool) {
	return st.find(func(r Record) bool { return r.ID == id })
}

// At returns the record of the pull request at an address.
func (st *Store) At(url string) (Record, bool) {
	return st.find(func(r Record) bool { return strings.EqualFold(r.URL, url) })
}

func (st *Store) drop(url string) {
	st.change(func(s *state) {
		s.Records = slices.DeleteFunc(s.Records, func(r Record) bool { return r.URL == url })
	})
}
