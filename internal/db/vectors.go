package db

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"time"
)

// passage names one embedded part of a saved row: the row's source and id, and the place of the part in its text.
type passage struct {
	source string
	refID  int64
	chunk  int
}

func (p passage) String() string { return fmt.Sprintf("%s:%d#%d", p.source, p.refID, p.chunk) }

// match is a passage with its cosine similarity to a query.
type match struct {
	passage
	score float64
}

// SetVectorIndex turns on search by meaning for an embedder producing dim numbers per vector, using only hits whose cosine similarity reaches floor. Vectors of another width came from another model and cannot be compared, so they are deleted here for ReconcileVectors to embed again.
func (s *Store) SetVectorIndex(ctx context.Context, dim int, floor float64) error {
	// storeVectors refuses any other width, so one row speaks for the whole table.
	if _, err := s.db.ExecContext(ctx, `DELETE FROM memory_vectors WHERE (SELECT length(vec) FROM memory_vectors LIMIT 1) <> ?`, dim); err != nil {
		return fmt.Errorf("clear vectors of another width: %w", err)
	}
	s.mu.Lock()
	s.vectorDim, s.vectorFloor = dim, floor
	s.mu.Unlock()
	return nil
}

// quantize scales vec so its largest number becomes peak, and rounds the rest to whole numbers. Cosine ignores scale, so the factor is not kept.
func quantize(vec []float32, peak float64) []int32 {
	var largest float64
	for _, x := range vec {
		largest = max(largest, math.Abs(float64(x)))
	}
	out := make([]int32, len(vec))
	if largest == 0 {
		return out
	}
	for i, x := range vec {
		out[i] = int32(math.Round(float64(x) * peak / largest))
	}
	return out
}

// dotAndNorm multiplies a quantized query with one stored vector of the same width. Output: their dot product, and the sum of the squares of the vector's numbers.
func dotAndNorm(q []int32, vec []byte) (dot, squares int64) {
	vec = vec[:len(q)]
	for i, x := range q {
		n := int64(int8(vec[i]))
		dot += int64(x) * n
		squares += n * n
	}
	return dot, squares
}

// storeVectors saves one vector per passage of r. Output: how many were stored, which is none when the row changed while it was being embedded.
func (s *Store) storeVectors(ctx context.Context, r sourceRow, vecs [][]float32, dim int) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("store vectors: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck — no-op after a successful Commit
	for chunk, vec := range vecs {
		if len(vec) != dim {
			return 0, fmt.Errorf("store vectors: %s %d has %d dimensions, the index holds %d", r.source, r.id, len(vec), dim)
		}
		stored := make([]byte, dim)
		for i, x := range quantize(vec, math.MaxInt8) {
			stored[i] = byte(x)
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO memory_vectors (source, ref_id, chunk, vec) VALUES (?, ?, ?, ?)`, r.source, r.id, chunk, stored); err != nil {
			return 0, fmt.Errorf("store vectors: %w", err)
		}
	}
	// An edit during the embed found no vectors to delete, so the row is read again, now that no one else can write.
	now, err := readSourceRow(ctx, tx, r.source, r.id)
	if err != nil {
		return 0, err
	}
	if now != r {
		return 0, nil
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("store vectors: %w", err)
	}
	return len(vecs), nil
}

// vectorScanners is how many parts of the vector table are read at the same time, each over its own connection. A row embedded again while they read may be missed by that one search.
const vectorScanners = 4

// nearest returns the n passages closest in meaning to query, nearest first, by comparing it with every stored vector. A since or until that is not zero keeps only rows dated inside that range.
func (s *Store) nearest(ctx context.Context, query []float32, n int, domain string, since, until time.Time) ([]match, error) {
	var last int64
	if err := s.db.QueryRowContext(ctx, `SELECT IFNULL(MAX(rowid), 0) FROM memory_vectors`).Scan(&last); err != nil {
		return nil, fmt.Errorf("scan vectors: %w", err)
	}
	// The query is rounded far more finely than the stored vectors, which leaves theirs as the only rounding error.
	q := quantize(query, math.MaxInt16)
	parts, errs := make([][]match, vectorScanners), make([]error, vectorScanners)
	var wg sync.WaitGroup
	for i := range vectorScanners {
		wg.Go(func() {
			parts[i], errs[i] = s.nearestBetween(ctx, q, n, domain, since, until, last*int64(i)/vectorScanners, last*int64(i+1)/vectorScanners)
		})
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	out := slices.Concat(parts...)
	slices.SortStableFunc(out, func(a, b match) int { return cmp.Compare(b.score, a.score) })
	return out[:min(len(out), n)], nil
}

// nearestBetween is nearest over the vectors whose rowid is above after and at most upTo, for a query already quantized.
func (s *Store) nearestBetween(ctx context.Context, q []int32, n int, domain string, since, until time.Time, after, upTo int64) ([]match, error) {
	scan, args := `SELECT source, ref_id, chunk, vec FROM memory_vectors WHERE rowid > ? AND rowid <= ?`, []any{after, upTo}
	var where []string
	if !since.IsZero() {
		where, args = append(where, "created_at >= ?"), append(args, sqliteUTC(since))
	}
	if !until.IsZero() {
		where, args = append(where, "created_at <= ?"), append(args, sqliteUTC(until))
	}
	if domain != "" {
		// Notes and threads have no domain to filter on.
		where, args = append(where, "(source IN ('note', 'thread') OR domain = ?)"), append(args, domain)
	}
	if len(where) > 0 {
		scan += ` AND (source, ref_id) IN (SELECT source, id FROM (` + allSourceRows + `) WHERE ` + strings.Join(where, " AND ") + `)`
	}
	rows, err := s.db.QueryContext(ctx, scan, args...)
	if err != nil {
		return nil, fmt.Errorf("scan vectors: %w", err)
	}
	defer rows.Close()

	var length float64
	for _, x := range q {
		length = math.Hypot(length, float64(x))
	}
	var out []match
	for rows.Next() {
		var m match
		var vec sql.RawBytes
		if err := rows.Scan(&m.source, &m.refID, &m.chunk, &vec); err != nil {
			return nil, fmt.Errorf("scan vector: %w", err)
		}
		if len(vec) != len(q) {
			return nil, fmt.Errorf("scan vectors: the query has %d dimensions, %s has %d", len(q), m.passage, len(vec))
		}
		// An all-zero vector has a dot product of 0 with everything, and so a score of 0.
		if dot, squares := dotAndNorm(q, vec); dot != 0 {
			m.score = float64(dot) / (length * math.Sqrt(float64(squares)))
		}
		if len(out) == n && m.score <= out[n-1].score {
			continue
		}
		at, _ := slices.BinarySearchFunc(out, m.score, func(o match, score float64) int {
			if o.score >= score {
				return -1
			}
			return 1
		})
		out = slices.Insert(out, at, m)
		out = out[:min(len(out), n)]
	}
	return out, rows.Err()
}
