package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"sort"
	"sync"
	"time"
)

// VectorIndex is the semantic half of HybridSearch: the memory_vectors table, with its vectors copied into one block of 8-bit numbers that every search scans in full.
type VectorIndex struct {
	db  *sql.DB
	dim int

	// mu is held across a table write and the matching change to the block, so the two always hold the same entries.
	mu sync.Mutex
	// loaded says the four slices below mirror the table; it stays false until the first search.
	loaded bool
	nums   []int64     // the table's num for each vector in the block
	norms  []float64   // the length of each vector in the block
	times  []time.Time // when each entry was created, zero when unknown
	block  []byte      // the vectors end to end, dim signed 8-bit numbers each
}

// NewVectorIndex returns the index over s's memory_vectors for an embedder producing dim numbers per vector. Vectors of another width came from another model and cannot be compared, so they are deleted here for ReconcileVectors to embed again.
func NewVectorIndex(ctx context.Context, s *Store, dim int) (*VectorIndex, error) {
	// Add refuses any other width, so one row speaks for the whole table.
	if _, err := s.db.ExecContext(ctx, `DELETE FROM memory_vectors WHERE (SELECT length(vec) FROM memory_vectors LIMIT 1) <> ?`, dim); err != nil {
		return nil, fmt.Errorf("clear vectors of another width: %w", err)
	}
	return &VectorIndex{db: s.db, dim: dim}, nil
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

// dot multiplies a quantized query with one stored vector of the same width.
func dot(q []int32, vec []byte) int64 {
	var sum int64
	for i, x := range q {
		sum += int64(x) * int64(int8(vec[i]))
	}
	return sum
}

// norm is a vector's length, or 1 for an all-zero vector so that it scores 0 against everything.
func norm(sumOfSquares float64) float64 {
	if sumOfSquares == 0 {
		return 1
	}
	return math.Sqrt(sumOfSquares)
}

// put copies one stored vector into the block. Input: the position to overwrite, or -1 to append, then the entry's num, creation time and vector. Caller must hold mu.
func (v *VectorIndex) put(at int, num int64, created time.Time, vec []byte) {
	var sum float64
	for _, x := range vec {
		sum += float64(int8(x)) * float64(int8(x))
	}
	if at < 0 {
		v.nums = append(v.nums, num)
		v.norms = append(v.norms, norm(sum))
		v.times = append(v.times, created)
		v.block = append(v.block, vec...)
		return
	}
	v.norms[at], v.times[at] = norm(sum), created
	copy(v.block[at*v.dim:], vec)
}

// load fills the block from the table the first time it is needed. Caller must hold mu.
func (v *VectorIndex) load(ctx context.Context) error {
	if v.loaded {
		return nil
	}
	var n int
	if err := v.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM memory_vectors`).Scan(&n); err != nil {
		return fmt.Errorf("count vectors: %w", err)
	}
	// Room for a sixteenth more, so the first new entry does not copy the whole block to a larger one.
	n += n / 16
	v.nums, v.norms, v.times, v.block = make([]int64, 0, n), make([]float64, 0, n), make([]time.Time, 0, n), make([]byte, 0, n*v.dim)
	rows, err := v.db.QueryContext(ctx, `SELECT num, created_at, vec FROM memory_vectors`)
	if err != nil {
		return fmt.Errorf("load vectors: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var num int64
		var created string
		var vec sql.RawBytes
		if err := rows.Scan(&num, &created, &vec); err != nil {
			return fmt.Errorf("load vector: %w", err)
		}
		v.put(-1, num, parseSQLiteTime(created), vec)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("load vectors: %w", err)
	}
	v.loaded = true
	return nil
}

// Add stores one entry, replacing any entry with the same id.
func (v *VectorIndex) Add(ctx context.Context, id, content string, embedding []float32, metadata map[string]string) error {
	return v.AddBatch(ctx, []string{id}, []string{content}, [][]float32{embedding}, []map[string]string{metadata})
}

// AddBatch stores several entries in one transaction: all of them, or none when it returns an error. Of the metadata only domain and created_at are kept, which is all a search reads.
func (v *VectorIndex) AddBatch(ctx context.Context, ids, contents []string, embeddings [][]float32, metadatas []map[string]string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	tx, err := v.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("add vectors: %w", err)
	}
	defer tx.Rollback()
	nums := make([]int64, len(ids))
	vecs := make([][]byte, len(ids))
	for i, id := range ids {
		if len(embeddings[i]) != v.dim {
			return fmt.Errorf("add vector %s: %d dimensions, the index holds %d", id, len(embeddings[i]), v.dim)
		}
		vecs[i] = make([]byte, v.dim)
		for j, x := range quantize(embeddings[i], math.MaxInt8) {
			vecs[i][j] = byte(x)
		}
		if err := tx.QueryRowContext(ctx, `
			INSERT INTO memory_vectors (id, vec, domain, created_at, content) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET vec = excluded.vec, domain = excluded.domain, created_at = excluded.created_at, content = excluded.content
			RETURNING num`,
			id, vecs[i], metadatas[i]["domain"], metadatas[i]["created_at"], contents[i]).Scan(&nums[i]); err != nil {
			return fmt.Errorf("add vector %s: %w", id, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("add vectors: %w", err)
	}
	if v.loaded {
		for i, num := range nums {
			v.put(slices.Index(v.nums, num), num, parseSQLiteTime(metadatas[i]["created_at"]), vecs[i])
		}
	}
	return nil
}

// Delete removes one entry, and does nothing when there is none with that id.
func (v *VectorIndex) Delete(ctx context.Context, id string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	var num int64
	err := v.db.QueryRowContext(ctx, `DELETE FROM memory_vectors WHERE id = ? RETURNING num`, id).Scan(&num)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("delete vector %s: %w", id, err)
	}
	if at := slices.Index(v.nums, num); at >= 0 {
		// The last vector moves into the gap, so a delete never shifts the whole block.
		last := len(v.nums) - 1
		v.nums[at], v.norms[at], v.times[at] = v.nums[last], v.norms[last], v.times[last]
		copy(v.block[at*v.dim:], v.block[last*v.dim:])
		v.nums, v.norms, v.times, v.block = v.nums[:last], v.norms[:last], v.times[:last], v.block[:last*v.dim]
	}
	return nil
}

// IDs returns the id of every entry, read from the table so that a sweep does not load the vectors.
func (v *VectorIndex) IDs() []string {
	rows, err := v.db.Query(`SELECT id FROM memory_vectors`)
	if err != nil {
		slog.Error("list vector ids failed", "error", err)
		return nil
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			slog.Error("read vector id failed", "error", err)
			return ids
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		slog.Error("list vector ids failed", "error", err)
	}
	return ids
}

// inWindow reports whether an entry created at t falls inside a search's range, where a zero since or until leaves that side open.
func inWindow(t, since, until time.Time) bool {
	if since.IsZero() && until.IsZero() {
		return true
	}
	return !t.IsZero() && !t.Before(since) && (until.IsZero() || !t.After(until))
}

// Search returns the n entries closest in meaning to query, nearest first, each scored by cosine. A since or until that is not zero keeps only entries created inside that range, and drops those with no known time.
func (v *VectorIndex) Search(ctx context.Context, query []float32, n int, since, until time.Time) ([]Result, error) {
	if len(query) != v.dim {
		return nil, fmt.Errorf("vector search: the query has %d dimensions, the index holds %d", len(query), v.dim)
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.load(ctx); err != nil {
		return nil, err
	}
	if n <= 0 {
		return nil, nil
	}

	// The query is rounded far more finely than the stored vectors, which costs nothing here and leaves theirs as the only rounding error.
	q := quantize(query, math.MaxInt16)
	var sum float64
	for _, x := range q {
		sum += float64(x) * float64(x)
	}
	length := norm(sum)

	var nearest []int64
	var scores []float64
	for i, num := range v.nums {
		if !inWindow(v.times[i], since, until) {
			continue
		}
		score := float64(dot(q, v.block[i*v.dim:(i+1)*v.dim])) / (length * v.norms[i])
		if len(scores) == n && score <= scores[n-1] {
			continue
		}
		at := sort.Search(len(scores), func(j int) bool { return scores[j] < score })
		nearest, scores = slices.Insert(nearest, at, num), slices.Insert(scores, at, score)
		if len(scores) > n {
			nearest, scores = nearest[:n], scores[:n]
		}
	}

	if len(nearest) == 0 {
		return nil, nil
	}
	placeholders, args := inPlaceholders(nearest)
	rows, err := v.db.QueryContext(ctx, `SELECT num, id, content, domain, created_at FROM memory_vectors WHERE num IN (`+placeholders+`)`, args...)
	if err != nil {
		return nil, fmt.Errorf("read nearest entries: %w", err)
	}
	defer rows.Close()
	out := make([]Result, len(nearest))
	for rows.Next() {
		var num int64
		var r Result
		var domain, createdAt string
		if err := rows.Scan(&num, &r.ID, &r.Content, &domain, &createdAt); err != nil {
			return nil, fmt.Errorf("read nearest entry: %w", err)
		}
		at := slices.Index(nearest, num)
		r.Similarity = float32(scores[at])
		r.Metadata = map[string]string{"domain": domain, "created_at": createdAt}
		out[at] = r
	}
	return out, rows.Err()
}
