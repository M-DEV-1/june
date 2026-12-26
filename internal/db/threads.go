package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"june/internal/memory"
	"june/internal/obs"
	"log/slog"
	"strconv"
	"strings"
	"time"
)

// Thread and ThreadUpdate are the thread row and the compiler's attribution of a buffer slice to one. Aliases, not new types: they are defined in internal/memory, which owns the attribution logic that produces them, but they come back out of this package's own queries — so a caller reading db's API can name them db.Thread without importing memory for a type it only wants to spell. When these rows eventually move to their own vocabulary package, the alias absorbs the move and no caller changes.
type Thread = memory.Thread

// ThreadUpdate is one attributed slice, the input side of UpsertThread. See Thread above for why this is an alias.
type ThreadUpdate = memory.ThreadUpdate

// UpsertThread creates or refreshes a thread, returning its id. For an existing id it bumps salience/recency in place; for a new one it upserts on (subject, kind) so the same throughline is recognized over time.
func (s *Store) UpsertThread(ctx context.Context, u memory.ThreadUpdate) (int64, error) {
	tracer := obs.GetTracer(ctx, "june.db")
	ctx, span := tracer.Start(ctx, "DB.UpsertThread")
	defer span.End()

	if u.ID > 0 {
		res, err := s.db.ExecContext(ctx,
			`UPDATE threads SET state=?, last_seen_at=CURRENT_TIMESTAMP, times_seen=times_seen+1, salience=MIN(1.0, salience+0.05), status='active' WHERE id=?`,
			u.State, u.ID)
		if err != nil {
			span.RecordError(err)
			return 0, fmt.Errorf("update thread: %w", err)
		}
		// The id comes from the model, which can name a thread that never existed or one since deleted. Returning it anyway makes the caller link this flush's episodes and file its summary against nothing, so an id that matched no row falls through to the insert-by-subject path below.
		if n, rerr := res.RowsAffected(); rerr == nil && n == 1 {
			span.SetAttributes(attribute.Int64("db.thread_id", u.ID))
			return u.ID, nil
		}
		slog.Warn("thread id from attribution matched no row, creating by subject instead", "thread_id", u.ID, "subject", u.Subject)
	}

	// new throughline: bias salience up slightly when the model flags it novel.
	salience := 0.5
	if u.Novel {
		salience = 0.6
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO threads(subject,kind,state,salience,times_seen) VALUES(?,?,?,?,1)
		 ON CONFLICT(subject,kind) DO UPDATE SET state=excluded.state, last_seen_at=CURRENT_TIMESTAMP, times_seen=threads.times_seen+1, salience=MIN(1.0, threads.salience+0.05), status='active'`,
		u.Subject, u.Kind, u.State, salience); err != nil {
		span.RecordError(err)
		return 0, fmt.Errorf("insert thread: %w", err)
	}

	var id int64
	if err := s.db.QueryRowContext(ctx,
		`SELECT id FROM threads WHERE subject=? AND kind=?`,
		u.Subject, u.Kind).Scan(&id); err != nil {
		span.RecordError(err)
		return 0, fmt.Errorf("read thread id: %w", err)
	}
	span.SetAttributes(attribute.Int64("db.thread_id", id))
	return id, nil
}

// UpdateThreadState overwrites an existing thread's state — the one-line summary of where that throughline stands — leaving its subject and kind alone. This is the repair path for a thread whose summary merged two unrelated things or recorded a wrong fact; the model can see that from a "[thread#N]" hit but had no way to act on it, since revise's note path only reaches the notes table.
// The FTS5 mirror is kept in sync by the threads_au trigger.
// Input: the thread's id and the corrected state. Output: an error if no thread carries that id.
func (s *Store) UpdateThreadState(ctx context.Context, id int64, state string) error {
	tracer := obs.GetTracer(ctx, "june.db")
	ctx, span := tracer.Start(ctx, "DB.UpdateThreadState")
	defer span.End()
	span.SetAttributes(attribute.Int64("db.thread_id", id))

	res, err := s.db.ExecContext(ctx,
		`UPDATE threads SET state = ?, last_seen_at = CURRENT_TIMESTAMP WHERE id = ?`, state, id)
	if err != nil {
		span.RecordError(err)
		return fmt.Errorf("update thread state: %w", err)
	}
	// A no-op UPDATE is not success: the model can hand us an id it invented.
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("update thread state: %w", err)
	} else if n == 0 {
		return fmt.Errorf("no thread with id %d", id)
	}

	return nil
}

// GetLiveThreads returns threads touched in the last 2 days, newest-first. This is the "what's going on in their life right now" view; concurrent threads coexist here.
func (s *Store) GetLiveThreads(ctx context.Context, limit int) ([]memory.Thread, error) {
	tracer := obs.GetTracer(ctx, "june.db")
	ctx, span := tracer.Start(ctx, "DB.GetLiveThreads")
	defer span.End()

	return s.queryThreads(ctx, span,
		`SELECT id,subject,kind,IFNULL(state,''),salience,times_seen,last_seen_at,status FROM threads WHERE last_seen_at >= datetime('now','-2 days') ORDER BY last_seen_at DESC LIMIT ?`,
		limit)
}

// ActiveThreads returns up to limit status='active' threads, most recently seen first. No recency window on purpose: the dreaming loop wants the standing picture of what is going on in the user's life, not just the last two days of it.
func (s *Store) ActiveThreads(ctx context.Context, limit int) ([]memory.Thread, error) {
	tracer := obs.GetTracer(ctx, "june.db")
	ctx, span := tracer.Start(ctx, "DB.ActiveThreads")
	defer span.End()

	return s.queryThreads(ctx, span,
		`SELECT id,subject,kind,IFNULL(state,''),salience,times_seen,last_seen_at,status FROM threads WHERE status = 'active' ORDER BY last_seen_at DESC LIMIT ?`,
		limit)
}

// WorkThreads returns up to limit active threads the compiler filed as work, most recently seen first, for the writer of the main page's goals. A thread with more than half of its captures from personal apps, such as a private chat, is left out.
func (s *Store) WorkThreads(ctx context.Context, limit int) ([]memory.Thread, error) {
	ctx, span := obs.GetTracer(ctx, "june.db").Start(ctx, "DB.WorkThreads")
	defer span.End()

	return s.queryThreads(ctx, span,
		`SELECT id,subject,kind,IFNULL(state,''),salience,times_seen,last_seen_at,status FROM threads WHERE status = 'active' AND kind IN ('work','project','learning')
		 AND IFNULL((SELECT AVG(IFNULL(e.domain,'') = 'personal') FROM episode_threads et JOIN episodes e ON e.id = et.episode_id WHERE et.thread_id = threads.id), 0) <= 0.5
		 ORDER BY last_seen_at DESC LIMIT ?`,
		limit)
}

// ThreadsForAttribution returns threads touched in the last 14 days, newest-first. Wider window than GetLiveThreads so the compiler can reattach to a throughline the user picked back up after a few days away.
func (s *Store) ThreadsForAttribution(ctx context.Context, limit int) ([]memory.Thread, error) {
	tracer := obs.GetTracer(ctx, "june.db")
	ctx, span := tracer.Start(ctx, "DB.ThreadsForAttribution")
	defer span.End()

	return s.queryThreads(ctx, span,
		`SELECT id,subject,kind,IFNULL(state,''),salience,times_seen,last_seen_at,status FROM threads WHERE last_seen_at >= datetime('now','-14 days') ORDER BY last_seen_at DESC LIMIT ?`,
		limit)
}

// queryThreads runs a thread SELECT and scans rows. last_seen_at scans into a time.Time, matching how GetNotes scans Note.CreatedAt.
func (s *Store) queryThreads(ctx context.Context, span trace.Span, query string, limit int) ([]memory.Thread, error) {
	rows, err := s.db.QueryContext(ctx, query, limit)
	if err != nil {
		span.RecordError(err)
		return nil, fmt.Errorf("query threads: %w", err)
	}
	defer rows.Close()

	var out []memory.Thread
	for rows.Next() {
		var t memory.Thread
		if err := rows.Scan(&t.ID, &t.Subject, &t.Kind, &t.State, &t.Salience, &t.TimesSeen, &t.LastSeen, &t.Status); err != nil {
			span.RecordError(err)
			return nil, fmt.Errorf("scan thread: %w", err)
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		span.RecordError(err)
		return nil, fmt.Errorf("iterate threads: %w", err)
	}
	span.SetAttributes(attribute.Int("db.thread_count", len(out)))
	return out, nil
}

// LinkEpisodesToThread records that every episode captured between since and until belongs to one ongoing thread. The compiler calls it after attributing a flushed buffer, which is the moment — and the only moment — that the connection is known.
// The window is used rather than a list of ids because the compiler buffers activities before they have ids, and the buffer's own span is already exactly the stretch the attribution covered. Re-linking the same pair is a no-op, so a re-run or an overlapping window costs nothing.
// ponytail: every episode in the window is linked to every thread the flush produced. When one stretch of work genuinely covered two threads at once, both get all of it — truthful at the level the attribution was made, but coarser than tagging each episode individually. Per-episode precision means carrying episode ids through the compiler's buffer; do that if the joined evidence turns out to be too noisy to read.
func (s *Store) LinkEpisodesToThread(ctx context.Context, threadID int64, since, until time.Time) error {
	if threadID <= 0 {
		return fmt.Errorf("link episodes: thread id must be positive, got %d", threadID)
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT OR IGNORE INTO episode_threads(episode_id, thread_id)
		SELECT id, ? FROM episodes WHERE created_at >= ? AND created_at <= ?`,
		threadID, sqliteUTC(since), sqliteUTC(until))
	if err != nil {
		return fmt.Errorf("link episodes to thread %d: %w", threadID, err)
	}
	return nil
}

// EpisodesForThread returns the captures behind one thread, newest first. This is the walk a thread's summary could never support on its own: "reviewed the code, eleven findings" leads here, to the screens the findings were actually on.
func (s *Store) EpisodesForThread(ctx context.Context, threadID int64, limit int) ([]Episode, error) {
	if limit <= 0 {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT e.id, e.created_at, e.app, e.title, e.screen_text, e.importance, e.domain,
		       e.user_activity, e.visible_text, e.image_path, e.url
		FROM episodes e
		JOIN episode_threads et ON et.episode_id = e.id
		WHERE et.thread_id = ?
		ORDER BY e.created_at DESC
		LIMIT ?`, threadID, limit)
	if err != nil {
		return nil, fmt.Errorf("episodes for thread %d: %w", threadID, err)
	}
	defer rows.Close()

	var out []Episode
	for rows.Next() {
		var e Episode
		if err := rows.Scan(&e.ID, &e.CreatedAt, &e.App, &e.Title, &e.ScreenText, &e.Importance,
			&e.Domain, &e.UserActivity, &e.VisibleText, &e.ImagePath, &e.URL); err != nil {
			return nil, fmt.Errorf("scan episode for thread: %w", err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// BackfillThreadEdges rebuilds the episode-to-thread links for flushes that happened before the edge was recorded. Returns how many links were made.
// It is not a heuristic. The compiler writes one summary node per thread per flush, carrying that thread's subject and the moment of the flush, so the node timestamps are the flush boundaries the compiler actually used: every episode between one flush and the next belongs to the threads that flush produced. That is the same rule the live path applies, applied to history.
// Episodes captured before the oldest summary node stay unlinked — there is no record of what they were attributed to, and inventing one would be worse than leaving the gap visible.
func (s *Store) BackfillThreadEdges(ctx context.Context) (int, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT n.created_at, n.content
		FROM nodes n
		WHERE n.type = 'summary' AND n.content <> ''
		ORDER BY n.created_at`)
	if err != nil {
		return 0, fmt.Errorf("read summary nodes: %w", err)
	}
	type flush struct {
		at      time.Time
		subject string
	}
	var flushes []flush
	for rows.Next() {
		var at time.Time
		var content string
		if err := rows.Scan(&at, &content); err != nil {
			rows.Close()
			return 0, fmt.Errorf("scan summary node: %w", err)
		}
		var ts struct {
			TaskName string `json:"task_name"`
		}
		// A node whose content is not the marshalled summary shape names no thread and is skipped rather than guessed at.
		if err := json.Unmarshal([]byte(content), &ts); err != nil || strings.TrimSpace(ts.TaskName) == "" {
			continue
		}
		flushes = append(flushes, flush{at, ts.TaskName})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("iterate summary nodes: %w", err)
	}

	linked := 0
	// prev is the previous flush's moment, which is where this flush's window opens. The first node has no predecessor, so its window opens at the oldest episode — that stretch was attributed to it and nothing earlier competes for it.
	var prev time.Time
	for _, f := range flushes {
		var id int64
		err := s.db.QueryRowContext(ctx, `SELECT id FROM threads WHERE subject = ?`, f.subject).Scan(&id)
		if err == sql.ErrNoRows {
			prev = f.at
			continue // the thread was renamed or deleted since; nothing to link to
		}
		if err != nil {
			return linked, fmt.Errorf("look up thread %q: %w", f.subject, err)
		}
		if err := s.LinkEpisodesToThread(ctx, id, prev, f.at); err != nil {
			return linked, err
		}
		linked++
		prev = f.at
	}
	return linked, nil
}

// CountThreadEdges reports how many episode-to-thread links exist, so a backfill can say what it changed.
func (s *Store) CountThreadEdges(ctx context.Context) (int, error) {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM episode_threads`).Scan(&n); err != nil {
		return 0, fmt.Errorf("count thread edges: %w", err)
	}
	return n, nil
}

// EpisodeMoment is when one capture was made and the threads it belongs to.
type EpisodeMoment struct {
	At      time.Time
	Threads []int64
}

// episodeMomentsQuery walks the captures by the index on their time and looks up each one's threads by the link table's key.
const episodeMomentsQuery = `SELECT e.created_at, IFNULL((SELECT GROUP_CONCAT(thread_id) FROM episode_threads WHERE episode_id = e.id), '') FROM episodes e WHERE e.created_at >= ? AND e.created_at <= ? ORDER BY e.created_at`

// EpisodeMoments returns when each capture in [from, to] was made and the threads the compiler filed it under, oldest first. It reads no app, title or text.
func (s *Store) EpisodeMoments(ctx context.Context, from, to time.Time) ([]EpisodeMoment, error) {
	rows, err := s.db.QueryContext(ctx, episodeMomentsQuery, sqliteUTC(from), sqliteUTC(to))
	if err != nil {
		return nil, fmt.Errorf("episode moments: %w", err)
	}
	defer rows.Close()
	var out []EpisodeMoment
	for rows.Next() {
		var at, ids string
		if err := rows.Scan(&at, &ids); err != nil {
			return nil, fmt.Errorf("episode moments: %w", err)
		}
		m := EpisodeMoment{At: parseSQLiteTime(at)}
		for _, id := range strings.Split(ids, ",") {
			if n, err := strconv.ParseInt(id, 10, 64); err == nil {
				m.Threads = append(m.Threads, n)
			}
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
