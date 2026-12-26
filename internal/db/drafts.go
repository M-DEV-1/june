package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// The states of a draft. Only a ready one can be changed or sent, and a dismissed one was replaced by a newer request or settled. The last three are of a row for the question whether June may read a chat, which holds the chat's newest lines until the owner answers.
const (
	DraftQueued    = "queued"
	DraftReady     = "ready"
	DraftSending   = "sending"
	DraftSent      = "sent"
	DraftDismissed = "dismissed"
	ChatAsked      = "asked"
	ChatYes        = "yes"
	ChatNo         = "no"
)

// ErrMoved is returned when a draft is not in the state a change was meant for.
var ErrMoved = errors.New("this draft has changed, look at it again")

// Draft is what June prepared for something a person asked the owner in a chat. Place is the site the chat is on, Chat its ChatPath, and Message the newest lines of the request.
type Draft struct {
	ID       int64     `json:"id"`
	Place    string    `json:"place"`
	Chat     string    `json:"chat"`
	Message  string    `json:"message"`
	Want     string    `json:"want"`
	Prepared string    `json:"prepared"`
	Reply    string    `json:"reply"`
	State    string    `json:"state"`
	Note     string    `json:"note"`
	Job      string    `json:"-"`
	Updated  time.Time `json:"updated_at"`
}

// ChatPath joins the names of a place on a page into the one name a chat is kept under, innermost first. The whole path counts, because a message can put a name of its own in front.
func ChatPath(path []string) string {
	names := make([]string, len(path))
	for i, name := range path {
		names[i] = strings.Join(strings.Fields(strings.ReplaceAll(name, pathMark, " ")), " ")
	}
	return strings.Join(names, " "+pathMark+" ")
}

const pathMark = "›"

// Name is the innermost name of the draft's chat, which is what the chat is called.
func (d Draft) Name() string {
	name, _, _ := strings.Cut(d.Chat, " "+pathMark+" ")
	return name
}

// Last is the newest line of the request, by which the right conversation is known.
func (d Draft) Last() string { return d.Message[strings.LastIndex(d.Message, "\n")+1:] }

// AddDraft stores a new request.
func (s *Store) AddDraft(ctx context.Context, d Draft) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO drafts (place, chat, message, want, state, updated_at) VALUES (?, ?, ?, ?, ?, ?)`, d.Place, d.Chat, d.Message, d.Want, d.State, time.Now().UTC())
	if err != nil {
		return fmt.Errorf("add draft: %w", err)
	}
	return nil
}

// Drafts returns the drafts that match where, newest first. where is written by the caller in SQL and takes its values from args.
func (s *Store) Drafts(ctx context.Context, where string, args ...any) ([]Draft, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, place, chat, message, want, prepared, reply, state, note, job, updated_at FROM drafts WHERE `+where+` ORDER BY id DESC`, args...)
	if err != nil {
		return nil, fmt.Errorf("drafts: %w", err)
	}
	defer rows.Close()
	var out []Draft
	for rows.Next() {
		var d Draft
		if err := rows.Scan(&d.ID, &d.Place, &d.Chat, &d.Message, &d.Want, &d.Prepared, &d.Reply, &d.State, &d.Note, &d.Job, &d.Updated); err != nil {
			return nil, fmt.Errorf("drafts: %w", err)
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// MoveDraft saves d, with a new time when its state changes, if its stored state is still from, and else returns ErrMoved, so that of two presses only one counts.
func (s *Store) MoveDraft(ctx context.Context, d Draft, from string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE drafts SET message = ?, prepared = ?, reply = ?, updated_at = CASE state WHEN ? THEN updated_at ELSE ? END, state = ?, note = ?, job = ? WHERE id = ? AND state = ?`, d.Message, d.Prepared, d.Reply, d.State, time.Now().UTC(), d.State, d.Note, d.Job, d.ID, from)
	if err != nil {
		return fmt.Errorf("move draft: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return errors.Join(err, ErrMoved)
	}
	return nil
}

// DropAsked deletes the unanswered questions about chats that are older than before, and the oldest of those above most, with the lines they hold.
func (s *Store) DropAsked(ctx context.Context, before time.Time, most int) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM drafts WHERE state = ? AND (updated_at < ? OR id NOT IN (SELECT id FROM drafts WHERE state = ? ORDER BY id DESC LIMIT ?))`, ChatAsked, before.UTC(), ChatAsked, most)
	if err != nil {
		return fmt.Errorf("drop asked chats: %w", err)
	}
	return nil
}
