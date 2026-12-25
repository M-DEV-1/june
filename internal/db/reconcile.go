package db

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"

	"june/internal/memory"
)

// vectorSource is one table whose rows are searched by meaning: query selects (id, vector id, text, domain, created_at, app, title) and ends inside its WHERE clause.
type vectorSource struct{ name, vectorID, query string }

var vectorSources = []vectorSource{
	{"note", `'note:' || notes.id`, `SELECT id, 'note:' || id, content, '', COALESCE(updated_at, created_at), '', '' FROM notes WHERE 1`},
	{"node", `nodes.type || ':' || nodes.id`, `SELECT id, type || ':' || id, content, IFNULL(domain, ''), created_at, '', '' FROM nodes WHERE type IN ('summary', 'digest')`},
	{"thread", `'thread:' || threads.id`, `SELECT id, 'thread:' || id, subject || CASE WHEN IFNULL(state, '') <> '' THEN ' — ' || state ELSE '' END, '', last_seen_at, '', '' FROM threads WHERE 1`},
	{"episode", `'episode:' || episodes.id`, `SELECT id, 'episode:' || id, screen_text, IFNULL(domain, ''), created_at, app, title FROM episodes WHERE screen_text <> ''`},
}

// vectorRow is one row as its source query returns it.
type vectorRow struct {
	id                                          int64
	vectorID, text, domain, created, app, title string
}

// passages is the text to embed for r, one string per vector.
func (r vectorRow) passages(source string) []string {
	switch source {
	case "episode":
		doc := memory.NormalizeFull(r.app, r.title, r.text).Document()
		if strings.TrimSpace(doc) == "" {
			doc = r.text
		}
		return chunkText(doc, chunkRunes, chunkOverlap)
	case "node":
		r.text = SummaryText(r.text)
	}
	if strings.TrimSpace(r.text) == "" {
		return nil
	}
	return []string{r.text}
}

// sweepPage is how many rows the sweep holds in memory at once.
const sweepPage = 200

// ReconcileVectors is the one place rows are embedded: it embeds every row with no vector, newest first, and returns how many vectors it stored. A Store with no embedder or vector index does nothing.
func (s *Store) ReconcileVectors(ctx context.Context) (int, error) {
	stored := 0
	s.vectorSweep.Lock()
	defer s.vectorSweep.Unlock()

	s.mu.RLock()
	emb, vidx := s.embedder, s.vectorIndex
	s.mu.RUnlock()
	if emb == nil || vidx == nil {
		return stored, nil
	}

	for _, src := range vectorSources {
		missing := src.query + ` AND NOT EXISTS (SELECT 1 FROM memory_vectors v WHERE v.id = ` + src.vectorID + `) AND id < ? ORDER BY id DESC LIMIT ?`
		for before := int64(math.MaxInt64); ; {
			rows, err := s.vectorRows(ctx, missing, before, sweepPage)
			if err != nil {
				return stored, fmt.Errorf("reconcile: find %ss without vectors: %w", src.name, err)
			}
			for _, r := range rows {
				before = r.id
				added, err := s.indexRow(ctx, emb, vidx, src, r)
				stored += added
				if err == nil {
					continue
				}
				if engineGone(ctx, err) {
					slog.Warn("reconcile: backfill stopped, the embedding engine is gone", "backfilled", stored, "error", err)
					return stored, err
				}
				slog.Error("reconcile: backfill failed", "id", r.vectorID, "error", err)
			}
			if len(rows) < sweepPage {
				break
			}
		}
	}
	return stored, nil
}

// indexRow stores all of a row's vectors in one transaction, so a row with its first vector has them all. Output: how many were stored.
func (s *Store) indexRow(ctx context.Context, emb embedder, vidx vectorIndex, src vectorSource, r vectorRow) (int, error) {
	passages := r.passages(src.name)
	if len(passages) == 0 {
		return 0, nil
	}
	ids := make([]string, len(passages))
	vecs := make([][]float32, len(passages))
	metas := make([]map[string]string, len(passages))
	for i, p := range passages {
		vec, err := emb.Embed(ctx, "RETRIEVAL_DOCUMENT", p)
		if err != nil {
			return 0, err
		}
		ids[i], vecs[i] = chunkVectorID(r.vectorID, i), vec
		metas[i] = map[string]string{"domain": r.domain, "created_at": r.created}
	}
	if err := vidx.AddBatch(ctx, ids, passages, vecs, metas); err != nil {
		return 0, err
	}
	// A write during the embed found no vectors to delete, so the row is read again and stale vectors are removed here.
	now, err := s.vectorRows(ctx, src.query+` AND id = ?`, r.id)
	if err != nil {
		return len(ids), err
	}
	if len(now) == 1 && now[0] == r {
		return len(ids), nil
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM memory_vectors WHERE id = ? OR (id >= ? AND id < ?)`, r.vectorID, r.vectorID+"#", r.vectorID+"$")
	return 0, err
}

func (s *Store) vectorRows(ctx context.Context, query string, args ...any) ([]vectorRow, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []vectorRow
	for rows.Next() {
		var r vectorRow
		if err := rows.Scan(&r.id, &r.vectorID, &r.text, &r.domain, &r.created, &r.app, &r.title); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// engineGone reports whether an embed failure means the engine itself has stopped answering, as against one document it could not embed. Input: the sweep's context and the error the embedder returned. Output: true when carrying on would only repeat the same failure for every remaining candidate.
// The shapes are the ways the engine stops answering every caller at once: a shutdown cancels the root context first, so calls fail on the way out to the server, and closes the engine a few steps later, after which it refuses in memory; a whisper decode takes the GPU for its whole run, and the engine refuses in memory for that whole time too. All three refuse instantly, which is what turns "keep going" into thousands of log lines a second.
func engineGone(ctx context.Context, err error) bool {
	if ctx.Err() != nil || errors.Is(err, context.Canceled) {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, ": closed") || strings.Contains(msg, "the GPU is held")
}
