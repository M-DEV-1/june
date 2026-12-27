package db

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"june/internal/memory"
	"june/internal/obs"
)

// rrfK is Reciprocal Rank Fusion's smoothing constant. June's small corpus (thousands, not millions, of items) favors a lower k (~40-60) than the textbook default (60-100) — sharpens the gap between an item both retrievers agree on and one only a single retriever found. See the worked example in docs/june-memory-deck.html §02.
const rrfK = 50

// domainBoostFactor multiplies the fused score of a candidate whose domain matches the inferred current domain, applied only when the caller didn't pass an explicit domain filter. A mis-tagged/unset item still surfaces, just lower — boost, not a wall.
const domainBoostFactor = 1.15

// momentRecencyHalfLife is the half-life of the part of a moment's score that fades with age, and momentRecencyFloor is the part that never does. Facts, arcs and periods do not fade at all.
// The tenth item of a list scores 85% of its first, so a lower floor hides an old capture behind ten matching notes, and a floor near 1 lets it outrank a new capture with the same words.
const (
	momentRecencyHalfLife = 7 * 24 * time.Hour
	momentRecencyFloor    = 0.9
)

// rrfCandidate is one row in a pre-ranked list going into fusion. Its source and id are its identity across lists, so its passage always has chunk 0.
type rrfCandidate struct {
	passage
	content    string
	domain     string // "" if untagged
	app, title string
	createdAt  time.Time
	clean      string   // the text its passages were cut from, "" when it was not found by its meaning
	near       []string // the passages of clean close to the query in meaning, the closest first
	window     string   // see windowOf
	missing    int      // how many of the query's words it lacks, 0 when it was found by its meaning or is the fullest match found by words alone
	score      float64  // set by reciprocalRankFusion
}

// reciprocalRankFusion merges any number of pre-ranked lists (rank 1 = best within that list) into one ranking. A candidate scores the sum of 1/(k+rank) over the lists it appears in, and keeps the fields of the first of them.
func reciprocalRankFusion(k int, lists ...[]rrfCandidate) []rrfCandidate {
	var out []rrfCandidate
	at := map[passage]int{}
	for _, list := range lists {
		for i, c := range list {
			j, ok := at[c.passage]
			if !ok {
				j = len(out)
				at[c.passage] = j
				c.score = 0
				out = append(out, c)
			} else {
				out[j].missing = min(out[j].missing, c.missing)
				out[j].near = append(out[j].near, c.near...)
				out[j].clean = cmp.Or(out[j].clean, c.clean)
			}
			out[j].score += 1.0 / float64(k+i+1)
		}
	}
	sortByScore(out)
	return out
}

// sortByScore puts the best candidate first, and breaks ties by name so the order is always the same.
func sortByScore(cands []rrfCandidate) {
	slices.SortFunc(cands, func(a, b rrfCandidate) int {
		return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(a.String(), b.String()))
	})
}

// embedder is what Store needs to turn text into vectors, kept as an interface so tests can supply fakes.
type embedder interface {
	Embed(ctx context.Context, task string, text string) ([]float32, error)
}

// SetEmbedder sets what embeds saved text and queries. It is optional, as SetVectorIndex is: a Store without both runs lexical-only.
func (s *Store) SetEmbedder(e embedder) {
	s.mu.Lock()
	s.embedder = e
	s.mu.Unlock()
}

// hybridVectorPoolSize bounds how many nearest-neighbor results are pulled from the vector index before fusion — wider than the final `limit` so RRF, not raw vector similarity alone, decides the final order.
const hybridVectorPoolSize = 50

// lexicalPoolSize is the most rows a deep search reads from each full-text index, and lexicalListSize is how many different ones of them enter fusion.
const (
	lexicalPoolSize = 200
	lexicalListSize = 10
)

// vectorSimilarityBand is how far below the best hit's cosine similarity a vector hit may sit and still enter fusion. Captures that answer a question score 0.54-0.64 and captures that do not 0.51-0.61, so no floor tells them apart. Tune against real queries.
const vectorSimilarityBand = 0.06

// inPlaceholders renders the "?, ?, ?" list and the matching argument slice for an IN clause over n ids. Input: the ids. Output: the placeholder text and the ids as query arguments, so one query can replace a lookup run once per candidate.
func inPlaceholders(ids []int64) (string, []any) {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	return strings.TrimSuffix(strings.Repeat("?,", len(ids)), ","), args
}

// nodeDomains looks up the domain tag of every node named in ids with one query. Input: the node ids of the summary and digest candidates in one fused result. Output: a map from id to domain, holding only the nodes that exist and carry a non-empty domain; an empty id list runs no query at all.
// This replaces a SELECT run once per candidate: a search filling both FTS limits carries up to twenty lexical candidates, so the per-candidate form issued up to twenty round trips where one now serves.
func (s *Store) nodeDomains(ctx context.Context, ids []int64) map[int64]string {
	out := map[int64]string{}
	if len(ids) == 0 {
		return out
	}
	placeholders, args := inPlaceholders(ids)
	rows, err := s.db.QueryContext(ctx, `SELECT id, domain FROM nodes WHERE id IN (`+placeholders+`) AND domain <> ''`, args...)
	if err != nil {
		slog.Warn("hybrid search: looking up candidate domains failed, candidates stay untagged", "error", err)
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var domain string
		if err := rows.Scan(&id, &domain); err != nil {
			continue
		}
		out[id] = domain
	}
	return out
}

// currentDomain returns the domain tag of the most recently logged episode — the store's best guess at "what domain is the user in right now", used to boost (not filter) fused results when the caller didn't pass an explicit domainFilter.
func (s *Store) currentDomain(ctx context.Context) string {
	var domain string
	_ = s.db.QueryRowContext(ctx, `SELECT domain FROM episodes ORDER BY id DESC LIMIT 1`).Scan(&domain)
	return domain
}

// lexicalTermOverlap counts how many of the lowercase terms begin a word of content, so "kiln" is in "Kilns" and "art" is not in "Start".
func lexicalTermOverlap(content string, terms []string) int {
	lower := strings.ToLower(content)
	n := 0
	for _, term := range terms {
		for from := 0; ; {
			at := strings.Index(lower[from:], term)
			if at < 0 {
				break
			}
			before, _ := utf8.DecodeLastRuneInString(lower[:from+at])
			if !unicode.IsLetter(before) && !unicode.IsNumber(before) {
				n++
				break
			}
			from += at + len(term)
		}
	}
	return n
}

// domainTaggedSources are the hit sources whose backing table has a domain column, so a domain filter can genuinely narrow them. A note, thread or diary row has no domain at all, and filtering those on exact equality drops every one of them rather than narrowing them.
var domainTaggedSources = map[string]bool{"episode": true, "summary": true, "digest": true}

// domainMatches reports whether a candidate survives a domain filter. Input: the candidate's source and domain, and the requested domain. Output: true when the source carries no domain to filter on, or when its domain is the requested one.
func domainMatches(source, domain, filter string) bool {
	if !domainTaggedSources[source] {
		return true
	}
	return domain == filter
}

// HybridSearch fuses lexical (FTS5) and vector search over episodes, summaries, notes, and threads via reciprocalRankFusion, and returns the top `limit` as MemoryHit.
// If domainFilter is "work" or "personal", results are hard-filtered to that domain (both the lexical SQL query and the vector search's `where` clause). If domainFilter is "", no hard filter is applied, but candidates matching the store's inferred current domain (see currentDomain) get domainBoostFactor applied to their fused score before the final sort.
// If the Store has no embedder/vector index configured (both nil — the default for a bare db.New(":memory:")), HybridSearch degrades gracefully to lexical-only fusion rather than erroring.
func (s *Store) HybridSearch(ctx context.Context, query, domainFilter string, limit int) ([]MemoryHit, error) {
	return s.hybridSearch(ctx, query, domainFilter, time.Time{}, time.Time{}, limit, false)
}

// HybridSearchWindow is HybridSearch constrained to items whose timestamp falls in [since, until]; a zero bound is open on that side.
// The window is applied before each candidate list is cut to size, so a sparse window still yields its rows and an empty one yields nothing.
// Under a window, a vector candidate with no readable created_at is dropped.
// It backs June's memory tools and reads deeper than HybridSearch, past the near-copies of one window.
func (s *Store) HybridSearchWindow(ctx context.Context, query, domainFilter string, since, until time.Time, limit int) ([]MemoryHit, error) {
	return s.hybridSearch(ctx, query, domainFilter, since, until, limit, true)
}

// hybridSearch is HybridSearchWindow when deep, and otherwise reads only the best few rows of each full-text index and keeps by meaning only what is close to the best hit.
func (s *Store) hybridSearch(ctx context.Context, query, domainFilter string, since, until time.Time, limit int, deep bool) ([]MemoryHit, error) {
	ctx, span := obs.StartSpan(ctx, "DB.HybridSearchWindow")
	defer span.End()
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, nil
	}

	pool := lexicalListSize
	if deep {
		pool = lexicalPoolSize
	}

	// The search by meaning takes the longest, so it runs beside the full-text ones, and stops when this function returns without it.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var vector []rrfCandidate
	var vectorErr error
	vectorDone := make(chan struct{})
	go func() {
		defer close(vectorDone)
		vector, vectorErr = s.vectorCandidates(ctx, query, since, until, deep)
	}()

	// lexical candidates: reuse the existing FTS5 paths, don't reimplement.
	memHits, err := s.searchMemoryWindow(ctx, query, "", since, until, pool)
	if err != nil {
		return nil, err
	}
	// Both the domain filter and the same-domain boost need each candidate's domain, and only summary and digest hits come back without one.
	var nodeIDs []int64
	for _, h := range memHits {
		if h.Domain == "" && (h.Source == "summary" || h.Source == "digest") {
			nodeIDs = append(nodeIDs, h.RefID)
		}
	}
	domains := s.nodeDomains(ctx, nodeIDs)

	// Notes, summaries and threads are one ranked list and episodes another, so fusion interleaves them instead of putting every episode last.
	lexical := make([]rrfCandidate, 0, len(memHits))
	for _, h := range memHits {
		domain := h.Domain
		if domain == "" {
			domain = domains[h.RefID]
		}
		lexical = append(lexical, rrfCandidate{
			passage:   passage{source: h.Source, refID: h.RefID},
			content:   h.Content,
			window:    windowOf(h.Source, "", ""),
			domain:    domain,
			createdAt: h.CreatedAt,
		})
	}
	otherDomain := func(c rrfCandidate) bool {
		return domainFilter != "" && !domainMatches(c.source, c.domain, domainFilter)
	}
	// buildFTSMatch ORs the query's terms, so once the query has three or more, a hit holding only one of them is a coincidence unless that one is in its title, which says what the capture is of.
	queryTerms := tokenizeQuery(query)
	coincidence := func(held int) bool { return len(queryTerms) >= 3 && held < 2 }
	lexical = slices.DeleteFunc(lexical, func(c rrfCandidate) bool {
		return otherDomain(c) || coincidence(lexicalTermOverlap(c.content, queryTerms))
	})
	lexical = distinctFirst(lexicalListSize, queryTerms, lexical)

	// Full-text rank favours a short title over a long capture that holds more of the query, and many captures of one window over the one of another. So reading goes on until enough windows have a match that holds all of the query.
	var episodes []rrfCandidate
	fullWindows := map[string]bool{}
	err = s.eachEpisode(ctx, query, since, until, pool, func(h MemoryHit) bool {
		c := rrfCandidate{
			passage:   passage{source: h.Source, refID: h.RefID},
			content:   h.Content,
			window:    windowOf(h.Source, h.App, h.Title),
			domain:    h.Domain,
			app:       h.App,
			title:     h.Title,
			createdAt: h.CreatedAt,
		}
		held := lexicalTermOverlap(c.title+" "+c.content, queryTerms)
		c.missing = len(queryTerms) - held
		if otherDomain(c) || coincidence(held) && lexicalTermOverlap(c.title, queryTerms) == 0 {
			return true
		}
		if c.missing <= 0 {
			fullWindows[c.window] = true
		}
		episodes = addDistinct(episodes, c, queryTerms)
		// Comparing each capture with every other of its window is slow, and no more of one window can be shown than the list has places.
		alike := 0
		for _, e := range episodes {
			if e.window == c.window {
				alike++
			}
		}
		if alike > lexicalListSize {
			episodes = episodes[:len(episodes)-1]
		}
		return len(fullWindows) < lexicalListSize
	})
	if err != nil {
		return nil, err
	}
	episodes = distinctFirst(lexicalListSize, queryTerms, episodes)

	<-vectorDone
	if vectorErr != nil {
		slog.Warn("hybrid search: vector search failed, degrading to lexical-only", "error", vectorErr)
	}
	vector = slices.DeleteFunc(vector, otherDomain)

	// What is found by its meaning counts as lacking no word. So the fullest match found by words alone does too, or a capture that holds one word of two would come after all of those. Only one does, since common words match many captures.
	fullest := -1
	for i, c := range episodes {
		byMeaning := slices.ContainsFunc(vector, func(v rrfCandidate) bool { return v.passage == c.passage })
		if !byMeaning && (fullest < 0 || c.missing < episodes[fullest].missing) {
			fullest = i
		}
	}
	if fullest >= 0 {
		episodes[fullest].missing = 0
	}

	fused := reciprocalRankFusion(rrfK, lexical, episodes, vector)
	// A summary whose digest is also in the results would count the same day twice.
	fused = s.dropSummariesShadowedByDigest(ctx, fused)

	current := ""
	if domainFilter == "" {
		current = s.currentDomain(ctx)
	}
	shapeScores(fused, current, time.Now())

	if limit <= 0 {
		limit = len(fused)
	}
	fused = distinctFirst(limit, queryTerms, fused)
	s.recordVectorContribution(fused, vector)

	out := make([]MemoryHit, len(fused))
	for i, c := range fused {
		// Older versions stored a capture as it was read, and its passages are found only in the text without its line breaks and junk.
		if slices.ContainsFunc(c.near, func(near string) bool { return !strings.Contains(c.content, near) }) {
			c.content = c.clean
		}
		out[i] = MemoryHit{
			Content:   c.content,
			Source:    c.source,
			RefID:     c.refID,
			Domain:    c.domain,
			App:       c.app,
			Title:     c.title,
			CreatedAt: c.createdAt,
			Query:     query,
			Near:      c.near,
		}
	}
	return out, nil
}

// vectorCandidates returns the rows with the passages closest in meaning to query, nearest first, with what they say now. A deep search has the nearest row of every source among them, however much closer another source is. Output: nothing when the Store has no embedder or vector index.
func (s *Store) vectorCandidates(ctx context.Context, query string, since, until time.Time, deep bool) ([]rrfCandidate, error) {
	s.mu.RLock()
	emb, dim, floor := s.embedder, s.vectorDim, s.vectorFloor
	s.mu.RUnlock()
	if emb == nil || dim == 0 {
		return nil, nil
	}
	vec, err := emb.Embed(ctx, "RETRIEVAL_QUERY", query)
	if err != nil {
		return nil, fmt.Errorf("embed query: %w", err)
	}
	ctx, span := obs.StartSpan(ctx, "DB.VectorSearch")
	defer span.End()
	matches, err := s.nearest(ctx, vec, hybridVectorPoolSize, since, until)
	if err != nil {
		return nil, err
	}
	var out []rrfCandidate
	type found struct {
		row   sourceRow
		clean string
		texts []string
		at    int
	}
	seen := map[passage]found{}
	nearestOf := map[string]match{}
	for _, m := range matches {
		if _, ok := nearestOf[m.source]; !ok {
			nearestOf[m.source] = m
		}
		// A short note scores far above any long capture, so the nearest row of a source is held against itself.
		best := matches[0].score
		if own := nearestOf[m.source]; deep && own.refID == m.refID {
			best = own.score
		}
		if m.score < max(floor, best-vectorSimilarityBand) {
			continue
		}
		id := passage{source: m.source, refID: m.refID}
		f, ok := seen[id]
		if !ok {
			row, err := readSourceRow(ctx, s.db, m.source, m.refID)
			if err != nil {
				return nil, err
			}
			clean, texts := row.cut()
			f = found{row, clean, texts, -1}
		}
		// A row edited or deleted since the scan no longer has this passage.
		if m.chunk < len(f.texts) {
			if f.at < 0 {
				f.at = len(out)
				out = append(out, rrfCandidate{
					passage:   id,
					content:   f.row.whole(),
					clean:     f.clean,
					window:    windowOf(f.row.source, f.row.app, f.row.title),
					domain:    f.row.domain,
					app:       f.row.app,
					title:     f.row.title,
					createdAt: f.row.created,
				})
			}
			// A passage opens with lines that name its window, which the text it was cut from does not have.
			near, more := f.texts[m.chunk], true
			for more && !strings.Contains(f.clean, near) {
				_, near, more = strings.Cut(near, "\n")
			}
			out[f.at].near = append(out[f.at].near, near)
		}
		seen[id] = f
	}
	return out, nil
}

// shapeScores raises candidates from the current domain, fades moments with age, and sorts again. Facts, arcs and periods do not fade. A current of "" raises nothing.
func shapeScores(cands []rrfCandidate, current string, now time.Time) {
	for i := range cands {
		c := &cands[i]
		if current != "" && c.domain == current {
			c.score *= domainBoostFactor
		}
		if memory.KindOf(c.source) == memory.KindMoment && !c.createdAt.IsZero() {
			age := max(now.Sub(c.createdAt), 0)
			c.score *= momentRecencyFloor + (1-momentRecencyFloor)*math.Exp2(-age.Hours()/momentRecencyHalfLife.Hours())
		}
	}
	sortByScore(cands)
}

// dropSummariesShadowedByDigest removes a "summary" candidate from cands when its parent node is a "digest" that is also present in cands — the reparenting in ReplaceSummariesWithDigest keeps a compacted day's summaries alive as children of their digest, so both can otherwise reach the same fused result and describe the same day twice. A summary whose parent digest isn't in this result set is left alone.
func (s *Store) dropSummariesShadowedByDigest(ctx context.Context, cands []rrfCandidate) []rrfCandidate {
	digestIDs := make(map[int64]bool)
	for _, c := range cands {
		if c.source == "digest" {
			digestIDs[c.refID] = true
		}
	}
	if len(digestIDs) == 0 {
		return cands
	}

	var summaryIDs []int64
	for _, c := range cands {
		if c.source == "summary" {
			summaryIDs = append(summaryIDs, c.refID)
		}
	}
	parents := s.summaryParents(ctx, summaryIDs)

	out := cands[:0:0]
	for _, c := range cands {
		if c.source == "summary" {
			if parent, ok := parents[c.refID]; ok && digestIDs[parent] {
				continue
			}
		}
		out = append(out, c)
	}
	return out
}

// summaryParents looks up the parent node of every summary named in ids with one query. Input: the node ids of the summary candidates in one fused result. Output: a map from summary id to parent id, holding only the summaries that have a parent; an empty id list runs no query at all.
// This replaces a SELECT run once per summary candidate, which on a fused result made mostly of summaries was one round trip per row returned.
func (s *Store) summaryParents(ctx context.Context, ids []int64) map[int64]int64 {
	out := map[int64]int64{}
	if len(ids) == 0 {
		return out
	}
	placeholders, args := inPlaceholders(ids)
	rows, err := s.db.QueryContext(ctx, `SELECT id, parent_id FROM nodes WHERE id IN (`+placeholders+`) AND parent_id IS NOT NULL`, args...)
	if err != nil {
		slog.Warn("hybrid search: looking up summary parents failed, no summary is dropped as shadowed", "error", err)
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var parent sql.NullInt64
		if err := rows.Scan(&id, &parent); err != nil {
			continue
		}
		if parent.Valid {
			out[id] = parent.Int64
		}
	}
	return out
}

// recordVectorContribution is the vector-arm contribution counter: for one HybridSearchWindow call, did any of the vector-search candidates survive fusion into the final (post-limit) top-k, and how many. Recorded into the tally table (see db.go's schema comment) as two rows dated today (local): "vector-queries" ticks once per call regardless of outcome, and "vector-hits" ticks once, with the survivor count folded into its total_ms column, only when at least one did. Best-effort — a tally write failure is logged and never surfaces to the caller, same discipline every other accounting write in this package follows.
func (s *Store) recordVectorContribution(fused, vector []rrfCandidate) {
	day := time.Now().Format(tallyDayFormat)
	if err := s.bumpTally(day, "vector-queries", 1, 0, 0); err != nil {
		slog.Warn("tally: recording vector-queries failed", "error", err)
	}
	if len(vector) == 0 {
		return
	}
	fromVector := make(map[passage]bool, len(vector))
	for _, c := range vector {
		fromVector[c.passage] = true
	}
	survivors := 0
	for _, c := range fused {
		if fromVector[c.passage] {
			survivors++
		}
	}
	if survivors == 0 {
		return
	}
	if err := s.bumpTally(day, "vector-hits", 1, 0, int64(survivors)); err != nil {
		slog.Warn("tally: recording vector-hits failed", "error", err)
	}
}
