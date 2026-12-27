package db

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"june/internal/memory"
)

// sourceQueries read the tables whose rows are searched by meaning, one query per table, each giving the columns of sourceRow. The date is the one a time range is matched against.
var sourceQueries = []string{
	`SELECT 'note' AS source, id, content AS text, '' AS domain, ` + noteDateColumn + ` AS created_at, '' AS app, '' AS title FROM notes`,
	`SELECT type AS source, id, content, IFNULL(domain, ''), created_at, '', '' FROM nodes WHERE type IN ('summary', 'digest')`,
	`SELECT 'thread' AS source, id, subject || CASE WHEN IFNULL(state, '') <> '' THEN ' — ' || state ELSE '' END, '', last_seen_at AS created_at, '', '' FROM threads`,
	`SELECT 'episode' AS source, id, screen_text, IFNULL(domain, ''), created_at, app, title FROM episodes WHERE screen_text <> ''`,
}

// allSourceRows is every row of every source.
var allSourceRows = strings.Join(sourceQueries, " UNION ALL ")

// sourceRow is one row that is searched by meaning.
type sourceRow struct {
	source                   string
	id                       int64
	text, domain, app, title string
	created                  time.Time
}

// passages is the text to embed for r, one string per vector. A search cuts the row again to show the passage it found.
func (r sourceRow) passages() []string {
	_, texts := r.cut()
	return texts
}

// cut returns r's text without line breaks and junk, and the passages cut from it, the first of which opens with the name of its window.
func (r sourceRow) cut() (clean string, passages []string) {
	if r.source == "episode" {
		seen := memory.NormalizeFull(r.app, r.title, r.text)
		if doc := seen.Document(); strings.TrimSpace(doc) != "" {
			return seen.Content, chunkText(doc, chunkRunes, chunkOverlap)
		}
		return r.text, chunkText(r.text, chunkRunes, chunkOverlap)
	}
	if strings.TrimSpace(r.whole()) == "" {
		return "", nil
	}
	return r.whole(), []string{r.whole()}
}

// whole is all of r's text as it is shown.
func (r sourceRow) whole() string {
	if r.source == "summary" || r.source == "digest" {
		return SummaryText(r.text)
	}
	return r.text
}

// MemoryPart is how many runes ReadMemory returns at a time.
const MemoryPart = 8000

// ReadMemory opens one stored row. Input: the row's source and id as a hit names them, and which part of its text to return, counted from 1. Output: the row with that part as its Content, and how many parts it has, which is 0 for a row that does not exist.
func (s *Store) ReadMemory(ctx context.Context, source string, id int64, part int) (MemoryHit, int, error) {
	rows, err := readSourceRows(ctx, s.db, `SELECT * FROM (`+allSourceRows+` UNION ALL SELECT 'diary', id, content, '', updated_at, '', '' FROM diary) WHERE source = ? AND id = ?`, source, id)
	if err != nil || len(rows) == 0 {
		return MemoryHit{}, 0, err
	}
	r := rows[0]
	h := MemoryHit{Source: r.source, RefID: r.id, Domain: r.domain, App: r.app, Title: r.title, CreatedAt: r.created, Length: utf8.RuneCountInString(r.whole())}
	parts := chunkText(r.whole(), MemoryPart, chunkOverlap)
	if part >= 1 && part <= len(parts) {
		h.Content = parts[part-1]
	}
	return h, len(parts), nil
}

// querier is a database or a transaction in it.
type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func readSourceRows(ctx context.Context, q querier, query string, args ...any) ([]sourceRow, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("read source rows: %w", err)
	}
	defer rows.Close()
	var out []sourceRow
	for rows.Next() {
		var r sourceRow
		var created string
		if err := rows.Scan(&r.source, &r.id, &r.text, &r.domain, &created, &r.app, &r.title); err != nil {
			return nil, fmt.Errorf("read source row: %w", err)
		}
		r.created = parseSQLiteTime(created)
		out = append(out, r)
	}
	return out, rows.Err()
}

// readSourceRow returns one row, or an empty one when it is gone.
func readSourceRow(ctx context.Context, q querier, source string, id int64) (sourceRow, error) {
	rows, err := readSourceRows(ctx, q, `SELECT * FROM (`+allSourceRows+`) WHERE source = ? AND id = ?`, source, id)
	if err != nil || len(rows) == 0 {
		return sourceRow{}, err
	}
	return rows[0], nil
}

// sweepBudget is how long one sweep may keep the machine busy. A store that has no vectors yet is done over several sweeps, the newest rows of each source first.
const sweepBudget = 2 * time.Minute

// sweepPage is how many rows the sweep holds in memory at once.
const sweepPage = 200

// ReconcileVectors is the one place rows are embedded: it embeds every row with no vector, newest first, and returns how many vectors it stored. A Store with no embedder or vector index does nothing.
func (s *Store) ReconcileVectors(ctx context.Context) (int, error) {
	stored, until := 0, time.Now().Add(sweepBudget)
	s.vectorSweep.Lock()
	defer s.vectorSweep.Unlock()

	s.mu.RLock()
	emb, dim := s.embedder, s.vectorDim
	s.mu.RUnlock()
	if emb == nil || dim == 0 {
		return stored, nil
	}

	for _, source := range sourceQueries {
		missing := `SELECT * FROM (` + source + `) r WHERE NOT EXISTS (SELECT 1 FROM memory_vectors v WHERE v.source = r.source AND v.ref_id = r.id) AND id < ? ORDER BY id DESC LIMIT ?`
		for before := int64(math.MaxInt64); ; {
			rows, err := readSourceRows(ctx, s.db, missing, before, sweepPage)
			if err != nil {
				return stored, err
			}
			for _, r := range rows {
				if time.Now().After(until) {
					return stored, nil
				}
				before = r.id
				vecs, err := embedPassages(ctx, emb, r)
				if err != nil {
					// A text the engine cannot embed is skipped, but an engine that cannot embed one plain word has stopped.
					if _, stopped := emb.Embed(ctx, "RETRIEVAL_DOCUMENT", "word"); stopped != nil {
						return stored, fmt.Errorf("the embedding engine has stopped: %w", stopped)
					}
					slog.Error("reconcile: a row could not be embedded", "source", r.source, "id", r.id, "error", err)
					continue
				}
				added, err := s.storeVectors(ctx, r, vecs, dim)
				if err != nil {
					return stored, err
				}
				stored += added
			}
			if len(rows) < sweepPage {
				break
			}
		}
	}
	return stored, nil
}

func embedPassages(ctx context.Context, emb embedder, r sourceRow) ([][]float32, error) {
	var vecs [][]float32
	for _, text := range r.passages() {
		vec, err := emb.Embed(ctx, "RETRIEVAL_DOCUMENT", text)
		if err != nil {
			return nil, err
		}
		vecs = append(vecs, vec)
	}
	return vecs, nil
}
