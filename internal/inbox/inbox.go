// Package inbox takes in what people write to the owner, prepares an answer while they are away, and sends it only when they press.
package inbox

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"june/internal/db"
	"june/internal/tabs"
	"june/internal/util"
)

const (
	// settle is how long a chat gathers lines before they are judged.
	settle = 45 * time.Second
	// linesMost is how many of a chat's newest lines are kept for one request.
	linesMost = 40
	// judgedMost is how many judgements one hour may cost over all chats. Beyond it, lines wait for the next hour.
	judgedMost = 40
	// askedFor is how long a question about a chat waits for an answer, and askedMost how many can wait.
	askedFor  = 7 * 24 * time.Hour
	askedMost = 20
)

// Service turns the news of web pages into drafts.
type Service struct {
	Store *db.Store
	// Brain answers one prompt without tools or memory.
	Brain func(ctx context.Context, prompt string) (string, error)
	// Prepare answers a question with tools that only read, and may open only the given links.
	Prepare func(ctx context.Context, question string, links []string) (string, error)
	// Review gives an account of the pull request behind a link, and reports whether its repository is private. It sets its own time limit, so that no draft gives up on a review that still runs.
	Review func(ctx context.Context, link string) (account string, private bool, err error)
	// Paused reports whether June may start nothing of her own. Judging and preparing wait for its end, sending does not.
	Paused func() bool
	// Changed is called when a draft or a question about a chat was added or moved.
	Changed func()
	// Start begins the job that sends a draft, and Stop ends it and reports whether the approval to send was used.
	Start func(ctx context.Context, d db.Draft) (job string, err error)
	Stop  func(d db.Draft) (used bool)

	// ctx is the one Run got, and ends all work in the background.
	ctx context.Context
	mu  sync.Mutex
	// gathering holds the lines of each chat that has a timer running. Its key is a draft with only a place and a chat.
	gathering map[db.Draft][]string
	// judging lets one chat be judged at a time, and guards the hour being counted and its count.
	judging sync.Mutex
	hour    time.Time
	judged  int
	// turns lets one review and one other draft be prepared at a time.
	turns [2]chan struct{}
	// sending keeps a job's events from being read before its id is stored.
	sending sync.Mutex
}

// Run takes up what an earlier run left halfway. Call it before Add.
func (s *Service) Run(ctx context.Context) {
	s.ctx, s.gathering = ctx, map[db.Draft][]string{}
	for i := range s.turns {
		s.turns[i] = make(chan struct{}, 1)
	}
	half, _ := s.Store.Drafts(ctx, "state = ?", db.DraftSending)
	for _, d := range half {
		d.State, d.Note = db.DraftReady, "I was stopped while sending this. Look at the chat before you send it again."
		_ = s.Store.MoveDraft(ctx, d, db.DraftSending)
	}
	s.prepareQueued(ctx)
	go func() {
		for ctx.Err() == nil {
			s.dropAsked(ctx)
			select {
			case <-ctx.Done():
			case <-time.After(time.Hour):
			}
		}
	}()
}

func (s *Service) dropAsked(ctx context.Context) {
	if err := s.Store.DropAsked(ctx, time.Now().Add(-askedFor), askedMost); err != nil {
		slog.Warn("inbox: could not delete old questions about chats", "error", err)
	}
}

// Add takes in what is new on a page. Lines of a chat the owner has not decided on stay in the store with the question about it, and are dropped after a no. News whose place the page does not tell is not used.
func (s *Service) Add(ctx context.Context, n tabs.News) {
	if len(n.Path) == 0 || n.Path[0] == "" || len(n.New) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c := db.Draft{Place: n.Site, Chat: db.ChatPath(n.Path)}
	found, err := s.Store.Drafts(ctx, "place = ? AND chat = ? AND state IN (?, ?, ?)", c.Place, c.Chat, db.ChatAsked, db.ChatYes, db.ChatNo)
	if err == nil && len(found) == 0 {
		asked := c
		asked.State, asked.Message = db.ChatAsked, strings.Join(util.LastN(n.New, linesMost), "\n")
		err = s.Store.AddDraft(ctx, asked)
		s.dropAsked(ctx)
		s.Changed()
	} else if err == nil && found[0].State == db.ChatAsked {
		asked := found[0]
		asked.Message = strings.Join(util.LastN(append(strings.Split(asked.Message, "\n"), n.New...), linesMost), "\n")
		err = s.Store.MoveDraft(ctx, asked, db.ChatAsked)
	}
	if err != nil {
		slog.Warn("inbox: could not look up a chat or keep its lines", "error", err)
	}
	if len(found) == 0 || found[0].State != db.ChatYes {
		return
	}
	had, waiting := s.gathering[c]
	s.gathering[c] = util.LastN(append(had, n.New...), linesMost)
	if !waiting {
		time.AfterFunc(settle, func() { s.request(ctx, c) })
	}
}

// awake waits until June is not paused. Output: false when ctx ended first.
func (s *Service) awake(ctx context.Context) bool {
	for s.Paused != nil && s.Paused() && ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case <-time.After(settle):
		}
	}
	return ctx.Err() == nil
}

// request judges what a chat gathered, and drops, renews or adds its draft. d has only a place and a chat.
func (s *Service) request(ctx context.Context, d db.Draft) {
	if !s.awake(ctx) {
		return
	}
	s.judging.Lock()
	defer s.judging.Unlock()
	if time.Since(s.hour) >= time.Hour {
		s.hour, s.judged = time.Now(), 0
	}
	if s.judged == judgedMost {
		time.AfterFunc(time.Until(s.hour.Add(time.Hour)), func() { s.request(ctx, d) })
		return
	}
	s.mu.Lock()
	lines := s.gathering[d]
	delete(s.gathering, d)
	s.mu.Unlock()
	before, err := s.Store.Drafts(ctx, "place = ? AND state IN (?, ?, ?)", d.Place, db.DraftQueued, db.DraftReady, db.DraftSent)
	if err != nil {
		slog.Warn("inbox: could not read the drafts", "error", err)
		return
	}
	var open db.Draft
	for _, b := range before {
		if b.Name() != d.Name() {
			continue
		}
		// A page can show the reply just sent, or the lines of an open request again, also in another place, such as the list beside the conversation.
		had := []string{b.Reply}
		if b.State != db.DraftSent {
			had = strings.Split(b.Message, "\n")
			if b.Chat == d.Chat {
				open = b
			}
		}
		lines = slices.DeleteFunc(lines, func(l string) bool {
			return slices.ContainsFunc(had, func(h string) bool { return tabs.Words(h) == tabs.Words(l) })
		})
	}
	if len(lines) == 0 {
		return
	}
	s.judged++
	v, err := s.judge(ctx, d, lines, open.Want)
	if err != nil {
		slog.Warn("inbox: could not judge a message", "error", err)
		return
	}
	asks := v.Request && v.Can && !v.Own && v.Want != ""
	if open.ID != 0 && (asks || v.Settled) {
		was := open.State
		open.State = db.DraftDismissed
		_ = s.Store.MoveDraft(ctx, open, was)
		s.Changed()
	}
	if !asks {
		return
	}
	if open.ID != 0 {
		lines = append(strings.Split(open.Message, "\n"), lines...)
	}
	d.Message, d.Want, d.State = strings.Join(util.LastN(lines, linesMost), "\n"), util.Runes(util.OneLine(v.Want), wantRunes), db.DraftQueued
	if err := s.Store.AddDraft(ctx, d); err != nil {
		slog.Warn("inbox: could not keep a request", "error", err)
	}
	s.Changed()
	s.prepareQueued(ctx)
}

// prepareQueued prepares every queued draft in the background, oldest first, those with a pull request beside the others. A draft stays queued until it is ready, so a restart begins it again.
func (s *Service) prepareQueued(ctx context.Context) {
	for i := range s.turns {
		go func() {
			s.turns[i] <- struct{}{}
			defer func() { <-s.turns[i] }()
			for s.awake(ctx) {
				queue, err := s.Store.Drafts(ctx, "state = ?", db.DraftQueued)
				queue = slices.DeleteFunc(queue, func(d db.Draft) bool {
					return slices.ContainsFunc(linksIn(d.Message), PullLink.MatchString) != (i == 0)
				})
				if err != nil || len(queue) == 0 {
					return
				}
				d := queue[len(queue)-1]
				s.prepare(ctx, &d)
				if ctx.Err() != nil {
					return
				}
				d.State = db.DraftReady
				if err := s.Store.MoveDraft(ctx, d, db.DraftQueued); err != nil && !errors.Is(err, db.ErrMoved) {
					slog.Warn("inbox: could not keep what was prepared", "error", err)
					return
				}
				s.Changed()
			}
		}()
	}
}

// Act does what the owner pressed. On a ready draft, "reply" keeps their wording and "send" sends it when reply is the text that is stored. On a question about a chat, "yes" or "no" is the answer.
func (s *Service) Act(ctx context.Context, id int64, action, reply string) error {
	if action == db.ChatYes || action == db.ChatNo {
		return s.decide(ctx, id, action)
	}
	s.sending.Lock()
	defer s.sending.Unlock()
	defer s.Changed()
	found, err := s.Store.Drafts(ctx, "id = ? AND state = ?", id, db.DraftReady)
	if err != nil {
		return err
	}
	if len(found) == 0 || action == "send" && (reply == "" || reply != found[0].Reply) {
		return db.ErrMoved
	}
	d := found[0]
	switch action {
	case "reply":
		// A line break would send a chat message early.
		d.Reply = util.OneLine(reply)
	case "send":
		d.State, d.Note = db.DraftSending, ""
	}
	if err := s.Store.MoveDraft(ctx, d, db.DraftReady); err != nil || action != "send" {
		return err
	}
	if d.Job, err = s.Start(ctx, d); err != nil {
		slog.Warn("inbox: could not start sending a draft", "error", err)
		d.State, d.Note = db.DraftReady, "I could not start sending this. Press send to try again."
	}
	return errors.Join(err, s.Store.MoveDraft(ctx, d, db.DraftSending))
}

// decide keeps the owner's answer about a chat. The lines that waited for it leave the store, and are judged at once after a yes.
func (s *Service) decide(ctx context.Context, id int64, answer string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.Changed()
	found, err := s.Store.Drafts(ctx, "id = ? AND state = ?", id, db.ChatAsked)
	if err != nil {
		return err
	}
	if len(found) == 0 {
		return db.ErrMoved
	}
	d, lines := found[0], strings.Split(found[0].Message, "\n")
	d.State, d.Message = answer, ""
	if err := s.Store.MoveDraft(ctx, d, db.ChatAsked); err != nil || answer == db.ChatNo {
		return err
	}
	c := db.Draft{Place: d.Place, Chat: d.Chat}
	s.gathering[c] = lines
	go s.request(s.ctx, c)
	return nil
}

// JobMoved is told that a job ended, was paused, or stopped with a question, and the words for it. A pause and a question end a sending job, because only a new press of the owner may allow anything.
func (s *Service) JobMoved(ctx context.Context, job string, done bool, words string) {
	s.sending.Lock()
	defer s.sending.Unlock()
	found, err := s.Store.Drafts(ctx, "job = ? AND state = ?", job, db.DraftSending)
	if err != nil || len(found) == 0 {
		return
	}
	d := found[0]
	used := s.Stop(d)
	d.State = db.DraftReady
	switch {
	case used && done:
		d.State = db.DraftSent
	case used:
		d.Note = "I may have sent this already. Look at the chat before you send it again."
	default:
		d.Note = "I did not send this, and the text is ready to copy. " + words
	}
	_ = s.Store.MoveDraft(ctx, d, db.DraftSending)
	s.Changed()
}
