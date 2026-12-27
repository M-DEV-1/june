package db

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"go.opentelemetry.io/otel/attribute"

	"june/internal/obs"
	"june/internal/util"
)

// MemoryHit is one FTS5 row — either a summary or a note.
type MemoryHit struct {
	Content   string
	Source    string // "episode" | "summary" | "digest" | "note" | "thread"
	RefID     int64
	Domain    string    // work | personal | "" — set when known
	CreatedAt time.Time // zero if unknown
	App       string    // episode framing; empty for non-episodes
	Title     string
	ImagePath string // relative path of the picture an older version stored, "" for none
	Query     string // the search this hit answers, which Excerpt centres on; empty for a hit no search found
	Length    int    // runes in the row's whole text, 0 when Content is all of it
}

// passageRunes is the least one passage of an excerpt holds when there is room for more than one, and maxPassages is the most passages one excerpt shows.
const (
	passageRunes = 500
	maxPassages  = 4
)

// Excerpt is the part of the hit's content that best answers its query. Input: the most runes to show, or 0 for the source's own budget. Output: the content when it fits, else the passages holding the most query terms in the order they stand in the text, with "…" where text before one was cut.
func (h MemoryHit) Excerpt(maxRunes int) string {
	if maxRunes <= 0 {
		maxRunes = excerptBudget(h.Source)
	}
	text, terms := []rune(h.Content), tokenizeQuery(h.Query)
	if len(text) <= maxRunes {
		return h.Content
	}
	// Fewer places that match leave each of them more room.
	var starts []int
	size := maxRunes
	for n := min(max(maxRunes/passageRunes, 1), maxPassages); n > 0; n-- {
		size = maxRunes / n
		if starts = bestPassages(text, terms, size, n); len(starts) == n {
			break
		}
	}
	if len(starts) == 0 {
		return string(text[:maxRunes])
	}
	var b strings.Builder
	end := 0
	for _, start := range starts {
		if start > end {
			b.WriteString("…")
		}
		end = start + size
		b.WriteString(string(text[start:end]))
	}
	return b.String()
}

// bestPassages finds where the query terms are. Input: the text, the terms, and the size and most passages wanted. Output: the starts of up to n passages that hold a term and do not overlap, in text order.
func bestPassages(text []rune, terms []string, size, n int) []int {
	// Overlapping windows are scored, and the middle of a run of equally good ones has the matched terms at its centre. The last such run wins, since the top of a page mostly repeats its title and the foot of a chat or terminal is the newest part.
	step := max(size/4, 1)
	var scores []int
	for at := step - size; at < len(text); at += step {
		scores = append(scores, lexicalTermOverlap(string(text[max(at, 0):min(at+size, len(text))]), terms))
	}
	var starts []int
	for len(starts) < n {
		best, start := 0, 0
		for i := 0; i < len(scores); {
			first := i
			for i++; i < len(scores) && scores[i] == scores[first]; i++ {
			}
			at := max(0, min((step-size)+(first+i-1)*step/2, len(text)-size))
			free := !slices.ContainsFunc(starts, func(s int) bool { return at < s+size && s < at+size })
			if scores[first] > 0 && scores[first] >= best && free {
				best, start = scores[first], at
			}
		}
		if best == 0 {
			break
		}
		starts = append(starts, start)
	}
	slices.Sort(starts)
	return starts
}

// ShareRunes divides one budget over the hits of a result. Input: the hits and the most runes all their text may take. Output: the runes each hit may show, where what a short hit leaves over goes to the longer ones.
func ShareRunes(hits []MemoryHit, total int) []int {
	lengths, order := make([]int, len(hits)), make([]int, len(hits))
	for i, h := range hits {
		lengths[i], order[i] = utf8.RuneCountInString(h.Content), i
	}
	slices.SortFunc(order, func(a, b int) int { return lengths[a] - lengths[b] })
	for i, at := range order {
		lengths[at] = max(min(lengths[at], total/(len(order)-i)), 1)
		total -= lengths[at]
	}
	return lengths
}

// FormatHit renders a hit for the model in the established tool/inject shape:
//
//	[note] …
//	[summary] …
//	[episode] App — Title: …
//
// Episode hits name the window they came from, so the model can tell captures of different projects apart.
// The content is cut to maxRunes around the matched words (see Excerpt).
func FormatHit(h MemoryHit, maxRunes int) string {
	label, body := hitParts(h, maxRunes)
	return label + body
}

// hitParts is a hit's line in two: the label the model reads and the row's own words.
func hitParts(h MemoryHit, maxRunes int) (label, body string) {
	content := h.Excerpt(maxRunes)
	if h.Source == "note" {
		return "[note] " + noteDate(h), content
	}
	src := h.Source
	if src == "" {
		src = "unknown"
	}
	// The ref is what query_memory opens and revise changes.
	if h.RefID > 0 {
		src = fmt.Sprintf("%s#%d", src, h.RefID)
	}
	label = src
	if age := formatRelativeAge(h.CreatedAt); age != "" {
		label = fmt.Sprintf("%s (%s, %s)", src, h.CreatedAt.Local().Format(SeenLayout), age)
	}
	// Content leads and the window follows in brackets, so the model reads what was said before where.
	if h.Source == "episode" && (h.App != "" || h.Title != "") {
		// A window that gave no text is stored with its title as its text, which would read as something said there.
		if strings.Contains(h.Title, strings.TrimSpace(content)) {
			label += ", only a window title"
			content = ""
		}
		content = strings.TrimSpace(fmt.Sprintf("%s (%s — %s)", content, h.App, h.Title))
		if h.ImagePath != "" {
			content += " [img]"
		}
	}
	return "[" + label + "] ", content
}

// SeenLayout is how every hit and timeline line writes when it was seen, so that "tomorrow" in an old message can be worked out.
const SeenLayout = "Mon Jan 2 15:04 2006"

// formatRelativeAge renders how long ago t was, in the coarsest unit that's still informative ("3d ago", "5h ago", "2m ago") — "" for a zero/unknown time, so FormatHit can skip the suffix entirely rather than print a meaningless age.
func formatRelativeAge(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	age := time.Since(t)
	if age < 0 {
		age = 0
	}
	switch {
	case age < time.Hour:
		m := int(age.Minutes())
		if m < 1 {
			m = 1
		}
		return fmt.Sprintf("%dm ago", m)
	case age < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(age.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(age.Hours()/24))
	}
}

// EvidenceSource is a stable pointer back to the stored row one hit line came from: which kind of row (mirrors MemoryHit.Source — "note", "episode", "summary", "thread", …), its own row id, a title when the row has one, and when it happened (RFC3339, "" if unknown). A caller can show this to the user as the evidence behind an answer, or use it to look the row back up.
type EvidenceSource struct {
	Kind  string `json:"kind"`
	ID    int64  `json:"id"`
	Title string `json:"title"`
	When  string `json:"when"`
	// Body is how many bytes at the end of the hit's text are the row's own words, after the label the model reads.
	Body int `json:"body"`
}

// titleMarks are what a title cannot hold inside a source tag, whose end is found by its braces.
var titleMarks = strings.NewReplacer("{", "", "}", "")

// headingOf is the heading a note opens with, "" for a note that opens with its text.
func headingOf(content string) string {
	first, _, _ := strings.Cut(strings.TrimSpace(content), "\n")
	if !strings.HasPrefix(first, "#") {
		return ""
	}
	return strings.Trim(first, "#* \r")
}

// evidenceSourceOf builds the EvidenceSource for one hit straight from its own fields. A note has no title of its own, so its heading is taken.
func evidenceSourceOf(h MemoryHit) EvidenceSource {
	when := ""
	if !h.CreatedAt.IsZero() {
		when = h.CreatedAt.Format(time.RFC3339)
	}
	title := h.Title
	if title == "" && h.Source == "note" {
		title = titleMarks.Replace(headingOf(h.Content))
	}
	return EvidenceSource{Kind: h.Source, ID: h.RefID, Title: title, When: when}
}

// withSourceTag appends a machine-parseable `{"source":{...}}` suffix to an already-rendered hit line, so a caller can trace the line back to the stored row it came from without re-querying. Falls back to the line unchanged if marshalling somehow fails — the tag is provenance, not the content, so its absence must not break the line it was decorating.
// A row shown only in part says how long the whole of it is.
func withSourceTag(label, body string, h MemoryHit) string {
	held := utf8.RuneCountInString(h.Content)
	if h.Length > held || !strings.Contains(body, strings.TrimSpace(h.Content)) {
		label += fmt.Sprintf("(part of %d characters) ", max(h.Length, held))
	}
	source := evidenceSourceOf(h)
	source.Body = len(body)
	tag, err := json.Marshal(struct {
		Source EvidenceSource `json:"source"`
	}{source})
	if err != nil {
		return label + body
	}
	return label + body + " " + string(tag)
}

// FormatHits renders a search or recall result for the model. Input: the hits and the most runes of stored text to show, shared between them. Output: one entry per hit, each with its reference and source tag.
func FormatHits(hits []MemoryHit, total int) []string {
	lines := make([]string, len(hits))
	for i, runes := range ShareRunes(hits, total) {
		if hits[i].Source == "note" {
			lines[i] = FormatNoteHitWithSource(hits[i], runes)
		} else {
			lines[i] = FormatHitWithSource(hits[i], runes)
		}
	}
	return lines
}

// FormatHitWithSource is FormatHit plus a source tag (see withSourceTag) — used by tool results that feed the caller's Evidence trail (query_memory, recall). Plain FormatHit stays untouched for context that can reach a spoken reply (handshake inject, focus lookup), which must never carry raw JSON into what gets read aloud.
func FormatHitWithSource(h MemoryHit, maxRunes int) string {
	label, body := hitParts(h, maxRunes)
	return withSourceTag(label, body, h)
}

// FormatNoteHitWithSource is FormatNoteHit plus a source tag (see withSourceTag), for the same reason FormatHitWithSource exists.
func FormatNoteHitWithSource(h MemoryHit, maxRunes int) string {
	return withSourceTag(noteLabel(h), h.Excerpt(maxRunes), h)
}

// FormatNoteHit renders a note hit as "[note#N] …", because revise needs the id. The content is excerpted as in FormatHit.
func FormatNoteHit(h MemoryHit, maxRunes int) string {
	return noteLabel(h) + h.Excerpt(maxRunes)
}

// noteLabel is what the model reads before a note's own words: its id and its date.
func noteLabel(h MemoryHit) string { return fmt.Sprintf("[note#%d] %s", h.RefID, noteDate(h)) }

// noteDate tells the model how old a note is: when a fact was last confirmed, or when anything else was filed. It is "" when unknown.
func noteDate(h MemoryHit) string {
	if h.CreatedAt.IsZero() {
		return ""
	}
	return "(as of " + h.CreatedAt.Local().Format(SeenLayout) + ") "
}

// ftsStopwords are short function words dropped when tokenizing a query for buildFTSMatch — they carry no retrieval signal and just add noise to the OR-matched term set.
var ftsStopwords = map[string]bool{
	"a": true, "an": true, "the": true, "is": true, "are": true, "was": true,
	"were": true, "what": true, "when": true, "where": true, "did": true,
	"do": true, "does": true, "i": true, "you": true, "my": true, "your": true,
	"it": true, "its": true, "and": true, "or": true, "of": true, "to": true,
	"in": true, "on": true, "for": true, "that": true, "this": true,
}

// ftsQuotePhrase wraps a single FTS5 phrase in quotes, doubling any embedded quotes so it can't break out of the phrase.
func ftsQuotePhrase(phrase string) string {
	return `"` + strings.ReplaceAll(phrase, `"`, `""`) + `"`
}

// tokenizeQuery splits query into significant terms: whitespace/punctuation-separated, lowercased, deduped, with short function words (ftsStopwords) dropped — they carry no retrieval signal. Shared by buildFTSMatch (which ORs the terms into an FTS5 MATCH expression) and HybridSearch's lexical relevance floor (which counts how many of them a candidate's content actually contains).
func tokenizeQuery(query string) []string {
	raw := strings.FieldsFunc(query, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	})
	seen := make(map[string]bool, len(raw))
	var terms []string
	for _, term := range raw {
		term = strings.ToLower(term)
		if term == "" || ftsStopwords[term] || seen[term] {
			continue
		}
		seen[term] = true
		terms = append(terms, term)
	}
	return terms
}

// buildFTSMatch tokenizes query (see tokenizeQuery) and joins the terms into an FTS5 OR-of-terms MATCH expression (e.g. `"foo" OR "bar"`). Natural-language questions rarely share a verbatim contiguous phrase with stored prose, so matching on any significant term recalls far better than treating the whole query as one phrase.
// Falls back to the original whole-query phrase when tokenization leaves no terms (e.g. an all-stopword query), so the call never MATCHes on an empty/invalid expression.
func buildFTSMatch(query string) string {
	terms := tokenizeQuery(query)
	if len(terms) == 0 {
		return ftsQuotePhrase(query)
	}
	parts := make([]string, len(terms))
	for i, term := range terms {
		parts[i] = ftsQuotePhrase(term)
	}
	return strings.Join(parts, " OR ")
}

// SearchMemory runs FTS5 over summaries + notes. Returns top 10 by rank.
// Empty query -> empty result, no error.
func (s *Store) SearchMemory(ctx context.Context, query string) ([]MemoryHit, error) {
	return s.searchMemoryWindow(ctx, query, "", time.Time{}, time.Time{}, 10)
}

// sqliteUTC renders t the way every timestamp column in this store is written (UTC "YYYY-MM-DD HH:MM:SS"), so bound parameters compare correctly against stored values.
func sqliteUTC(t time.Time) string {
	return t.UTC().Format("2006-01-02 15:04:05")
}

// noteDateColumn is the SQL expression for a note's date: a fact's is when it was last confirmed, and every other note's is when it was filed.
const noteDateColumn = `(CASE kind WHEN 'fact' THEN updated_at ELSE created_at END)`

// ftsRowTime is the SQL expression for a memory_fts row's timestamp — the fts table itself carries none, so it is looked up in the row's source table: noteDateColumn, threads.last_seen_at (a thread's meaningful time is when it was last touched — same choice hitCreatedAt makes), or nodes.created_at for summary/digest. NULL for a dangling ref, which any comparison then excludes.
const ftsRowTime = `(CASE source
	WHEN 'note' THEN (SELECT ` + noteDateColumn + ` FROM notes WHERE id = ref_id)
	WHEN 'thread' THEN (SELECT last_seen_at FROM threads WHERE id = ref_id)
	WHEN 'diary' THEN (SELECT updated_at FROM diary WHERE id = ref_id)
	ELSE (SELECT created_at FROM nodes WHERE id = ref_id)
END)`

// searchMemoryWindow is SearchMemory constrained to rows whose timestamp falls in [since, until] and, when source is not "", to that one source; limit caps the rows returned. Both the window and the source are part of the WHERE clause, before the LIMIT, so a sparse window or a single-source caller still yields its rows instead of being crowded out by rows that rank higher — filtering after a cross-source LIMIT 10 returned nothing whenever ten other rows outranked the best note.
func (s *Store) searchMemoryWindow(ctx context.Context, query, source string, since, until time.Time, limit int) ([]MemoryHit, error) {
	tracer := obs.GetTracer(ctx, "june.db")
	ctx, span := tracer.Start(ctx, "DB.SearchMemory")
	defer span.End()

	query = strings.TrimSpace(query)
	if query == "" {
		return nil, nil
	}

	// MATCH wants tokens, not one whole-query phrase; OR the significant terms.
	safe := buildFTSMatch(query)

	where := "memory_fts MATCH ?"
	args := []any{safe}
	if source != "" {
		where += " AND source = ?"
		args = append(args, source)
	}
	if !since.IsZero() {
		where += " AND " + ftsRowTime + " >= ?"
		args = append(args, sqliteUTC(since))
	}
	if !until.IsZero() {
		where += " AND " + ftsRowTime + " <= ?"
		args = append(args, sqliteUTC(until))
	}

	// Summary rows carry the whole marshalled TaskSummary in content (see LogSemanticNode), so the plain summary text is pulled back out here — the model reads a hit's Content verbatim and a raw JSON blob is unreadable. Digest rows and any summary whose content isn't JSON fall through unchanged.
	rows, err := s.db.QueryContext(ctx, `
		SELECT
			CASE WHEN source IN ('summary','digest') AND json_valid(content)
				THEN IFNULL(NULLIF(json_extract(content, '$.summary'), ''), content)
				ELSE content
			END,
			source, ref_id
		FROM memory_fts
		WHERE `+where+`
		ORDER BY rank
		LIMIT ?
	`, append(args, limit)...)
	if err != nil {
		span.RecordError(err)
		return nil, fmt.Errorf("fts5 search: %w", err)
	}
	defer rows.Close()

	var out []MemoryHit
	for rows.Next() {
		var h MemoryHit
		if err := rows.Scan(&h.Content, &h.Source, &h.RefID); err != nil {
			span.RecordError(err)
			return nil, fmt.Errorf("scan fts5 row: %w", err)
		}
		h.Query = query
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		span.RecordError(err)
		return nil, fmt.Errorf("iterate fts5 rows: %w", err)
	}
	rows.Close()

	// A second pass, after the FTS cursor above is fully closed — a follow-up query issued while it's still open can silently fail depending on connection-pool state, leaving CreatedAt at its zero value.
	for i := range out {
		out[i].CreatedAt = s.hitCreatedAt(ctx, out[i].Source, out[i].RefID)
	}

	span.SetAttributes(attribute.Int("db.search_results", len(out)))
	return out, nil
}

// hitCreatedAt looks up when a memory_fts-backed hit's row was created — memory_fts itself carries no timestamp column, so this is a follow-up query per row (bounded: SearchMemory caps at 10 rows). "thread" and any other unrecognized source return the zero value; FormatHit already treats a zero CreatedAt as "no age known."
func (s *Store) hitCreatedAt(ctx context.Context, source string, refID int64) time.Time {
	var created string
	switch source {
	case "summary", "digest":
		_ = s.db.QueryRowContext(ctx, `SELECT created_at FROM nodes WHERE id = ?`, refID).Scan(&created)
	case "note":
		_ = s.db.QueryRowContext(ctx, `SELECT `+noteDateColumn+` FROM notes WHERE id = ?`, refID).Scan(&created)
	case "thread":
		// last_seen_at, not created_at: a thread's age that matters is when it was last touched, which is also what MemoryAsOf reports for one.
		_ = s.db.QueryRowContext(ctx, `SELECT last_seen_at FROM threads WHERE id = ?`, refID).Scan(&created)
	case "diary":
		// updated_at, not created_at: the understanding doc is one row rewritten in place, and its meaningful age is the last rewrite.
		_ = s.db.QueryRowContext(ctx, `SELECT updated_at FROM diary WHERE id = ?`, refID).Scan(&created)
	default:
		return time.Time{}
	}
	return parseSQLiteTime(created)
}

// maxEpisodeExcerpt caps how much of an episode's screen_text one hit shows the model.
const maxEpisodeExcerpt = 200

// A hit's excerpt is budgeted by what kind of thing it is, because these sources differ in length by more than an order of magnitude and one cap cannot serve them all.
// maxNoteExcerpt covers a document. Meeting minutes average 4,400 characters and run to 7,300; the cap that used to apply to them was 200, which showed the model a heading and the first two attendees while the answer sat in the body — a question about a demo failed on every model arm with the right document retrieved three times, because the word never crossed into view.
// maxSummaryExcerpt covers a paragraph. Task summaries average about 350 characters, so 200 was cutting roughly two fifths off a typical one, and threads run to 330.
const (
	maxNoteExcerpt    = 4000
	maxSummaryExcerpt = 700
)

// excerptBudget is how many runes one hit of this source shows when the caller has no opinion.
// query_memory divides one budget over its whole result instead (see ShareRunes).
func excerptBudget(source string) int {
	switch source {
	case "note", "diary":
		return maxNoteExcerpt
	case "summary", "digest", "thread":
		return maxSummaryExcerpt
	default:
		return maxEpisodeExcerpt
	}
}

// Ranking weights for RankedEpisodes. All three terms are min-max normalized to [0,1] across the candidate set before weighting, so these are directly comparable "how much each signal counts" knobs. Equal by default (combined score ranges [0,3]) — tune here if one signal should dominate.
const (
	rankWeightRecency    = 1.0
	rankWeightImportance = 1.0
	rankWeightRelevance  = 1.0
)

// recencyHalfLifeFactor is the per-hour exponential decay base for recency scoring: recency = recencyHalfLifeFactor^hoursSinceCreated. Closer to 1.0 means slower decay (0.995 ≈ half over ~138 hours / ~5.75 days).
const recencyHalfLifeFactor = 0.995

// rankCandidatePoolSize bounds how many FTS matches are pulled from episodes_fts before re-ranking in Go — wider than the final `limit` so the weighted formula, not raw FTS rank alone, decides the final order.
const rankCandidatePoolSize = 50

// rankedEpisodeCandidate holds the raw per-episode signals needed to compute a combined ranking score before normalization.
type rankedEpisodeCandidate struct {
	id         int64
	content    string
	createdAt  time.Time
	importance float64
	bm25       float64 // raw FTS5 bm25 score; more negative = better match
}

// RankedEpisodes scores episodes matching focus by a weighted blend of recency, importance, and FTS relevance, and returns the top `limit` as MemoryHit (Source="episode"). Each term is min-max normalized to [0,1] across the candidate pool before weighting:
//
//	score = rankWeightRecency*recency + rankWeightImportance*importance + rankWeightRelevance*relevance
//
// recency = recencyHalfLifeFactor^hoursSinceCreated (higher = more recent), importance is the stored episodes.importance column, and relevance is the FTS5 bm25 score inverted (bm25 is "lower is better") then normalized so the best match in the pool scores 1.0.
func (s *Store) RankedEpisodes(ctx context.Context, focus string, limit int) ([]MemoryHit, error) {
	tracer := obs.GetTracer(ctx, "june.db")
	ctx, span := tracer.Start(ctx, "DB.RankedEpisodes")
	defer span.End()

	focus = strings.TrimSpace(focus)
	if focus == "" || limit <= 0 {
		return nil, nil
	}
	// Tokenised and ORed like every other query in this file, not quoted as one contiguous phrase: a natural-language subject rarely appears verbatim in stored prose, so "Riddler project" found nothing while "Riddler" found the episode.
	safe := buildFTSMatch(focus)

	rows, err := s.db.QueryContext(ctx, `
		SELECT episodes.id, episodes.screen_text, episodes.created_at, episodes.importance,
		       episodes.app, episodes.title, episodes.domain, bm25(episodes_fts)
		FROM episodes_fts
		JOIN episodes ON episodes.id = episodes_fts.rowid
		WHERE episodes_fts MATCH ?
		ORDER BY rank
		LIMIT ?
	`, safe, rankCandidatePoolSize)
	if err != nil {
		span.RecordError(err)
		return nil, fmt.Errorf("fts5 ranked episode candidates: %w", err)
	}
	defer rows.Close()

	type rankedRow struct {
		rankedEpisodeCandidate
		app, title, domain string
	}
	var candidates []rankedRow
	for rows.Next() {
		var c rankedRow
		if err := rows.Scan(&c.id, &c.content, &c.createdAt, &c.importance, &c.app, &c.title, &c.domain, &c.bm25); err != nil {
			span.RecordError(err)
			return nil, fmt.Errorf("scan ranked episode candidate: %w", err)
		}
		candidates = append(candidates, c)
	}
	if err := rows.Err(); err != nil {
		span.RecordError(err)
		return nil, fmt.Errorf("iterate ranked episode candidates: %w", err)
	}
	if len(candidates) == 0 {
		return nil, nil
	}

	now := time.Now()
	recencyRaw := make([]float64, len(candidates))
	relevanceRaw := make([]float64, len(candidates))
	for i, c := range candidates {
		hours := now.Sub(c.createdAt).Hours()
		if hours < 0 {
			hours = 0
		}
		recencyRaw[i] = math.Pow(recencyHalfLifeFactor, hours)
		relevanceRaw[i] = -c.bm25 // invert: higher = more relevant
	}

	recencyNorm := minMaxNormalize(recencyRaw)
	relevanceNorm := minMaxNormalize(relevanceRaw)
	importanceRaw := make([]float64, len(candidates))
	for i, c := range candidates {
		importanceRaw[i] = c.importance
	}
	importanceNorm := minMaxNormalize(importanceRaw)

	type scored struct {
		hit   MemoryHit
		score float64
	}
	results := make([]scored, len(candidates))
	for i, c := range candidates {
		results[i] = scored{
			hit: MemoryHit{
				Content:   c.content,
				Source:    "episode",
				RefID:     c.id,
				App:       c.app,
				Title:     c.title,
				Domain:    c.domain,
				CreatedAt: c.createdAt,
				Query:     focus,
			},
			score: rankWeightRecency*recencyNorm[i] + rankWeightImportance*importanceNorm[i] + rankWeightRelevance*relevanceNorm[i],
		}
	}

	sort.SliceStable(results, func(i, j int) bool {
		return results[i].score > results[j].score
	})

	if limit < len(results) {
		results = results[:limit]
	}

	out := make([]MemoryHit, len(results))
	for i, r := range results {
		out[i] = r.hit
	}
	span.SetAttributes(attribute.Int("db.ranked_episode_count", len(out)))
	return out, nil
}

// minMaxNormalize scales vals to [0,1]. When all values are equal (max==min), every element normalizes to 1.0 so that term contributes its full weight uniformly rather than collapsing the whole score to 0.
func minMaxNormalize(vals []float64) []float64 {
	out := make([]float64, len(vals))
	if len(vals) == 0 {
		return out
	}
	min, max := vals[0], vals[0]
	for _, v := range vals {
		if v < min {
			min = v
		}
		if v > max {
			max = v
		}
	}
	if max == min {
		for i := range out {
			out[i] = 1.0
		}
		return out
	}
	for i, v := range vals {
		out[i] = (v - min) / (max - min)
	}
	return out
}

// RetrieveRelevant returns up to maxItems relevance-ranked lines for unsolicited inject. Uses HybridSearch so moments get recency decay, facts/periods do not, and every line is FormatHit (content + context).
// If maxItems <= 0, defaults to 4 (stingy inject budget). An empty focus returns nil directly — there's no real query to run relevance search against, and substituting a placeholder phrase would just search for those literal words.
func (s *Store) RetrieveRelevant(ctx context.Context, focus string, maxItems int) ([]string, error) {
	ctx, span := obs.StartSpan(ctx, "DB.RetrieveRelevant")
	defer span.End()
	focus = strings.TrimSpace(focus)
	if focus == "" {
		return nil, nil
	}
	if maxItems <= 0 {
		maxItems = 4
	}
	hits, err := s.HybridSearch(ctx, focus, "", maxItems)
	if err != nil {
		return nil, err
	}
	if len(hits) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(hits))
	for _, h := range hits {
		// Budget 0 means "let excerptBudget decide per source", the same call formatFocusHits and query_memory make. Passing maxEpisodeExcerpt here cut a note to 200 runes on the path that injects memory into every turn, which showed the model a heading where the answer was in the body.
		out = append(out, FormatHit(h, 0))
	}
	return out, nil
}

// UnderstandingContextCap bounds how much of the standing understanding doc reaches a live session's context block, in runes. The nightly rewrite asks for about 300 words, roughly 1800 characters, so this is the guard against a night that ignored the instruction rather than the working size.
const UnderstandingContextCap = 2000

// leadWithUnderstanding puts the night's standing understanding of the user at the head of a context block. This is the only place the overnight run's conclusions reach a live session: the dream rewrites the doc while the user is away (internal/dream/diary.go), and without this line a session started the next morning knows nothing the night worked out. Input: the context lines as built. Output: the same lines with one "[understanding] ..." line in front, or unchanged when there is no doc yet or the read failed. Newlines are collapsed because the caller indents each line by two spaces, and the text is cut to UnderstandingContextCap runes.
func (s *Store) leadWithUnderstanding(ctx context.Context, branch []string) []string {
	doc, err := s.DiaryEntry(ctx, "", "understanding")
	if err != nil {
		slog.Warn("implicit context: reading the standing understanding failed", "error", err)
		return branch
	}
	flat := util.OneLine(doc)
	if flat == "" {
		return branch
	}
	return append([]string{"[understanding] " + util.RunesEllipsis(flat, UnderstandingContextCap)}, branch...)
}

// ContextReadAt is when the working state was last read into a prompt, which the daemon's refresh rule uses.
func (s *Store) ContextReadAt() time.Time {
	return time.Unix(0, s.contextReadAt.Load())
}

func (s *Store) GetImplicitContext(ctx context.Context) ([]string, error) {
	s.contextReadAt.Store(time.Now().UnixNano())
	// init tracer to db module
	tracer := obs.GetTracer(ctx, "june.db")

	// starts the span, and will inherit a trace id from context
	ctx, span := tracer.Start(ctx, "GetImplicitContext")
	defer span.End()

	// recursive common table expression, kind of like a while loop
	// we grab the last 5 summaries and walk them up to the root (user/day/session)
	query := `WITH RECURSIVE branch AS (
		-- Anchor: The last 5 summaries under the current session
		SELECT * FROM (
			SELECT id, parent_id, type, content 
			FROM nodes 
			WHERE type = 'summary' AND parent_id IN (
				SELECT id FROM nodes WHERE parent_id = ? AND type = 'task'
			)
			ORDER BY id DESC LIMIT 5
		)
		
		UNION ALL	
		
		-- recursively walk up the tree
		SELECT n.id, n.parent_id, n.type, n.content 
		FROM nodes n
		JOIN branch b ON n.id = b.parent_id
	)
	-- DISTINCT to avoid repeating common ancestors (Session, Day, User)
	SELECT DISTINCT type, content FROM branch ORDER BY id ASC`

	s.mu.RLock()
	parentID := s.currentParentID
	s.mu.RUnlock()

	var branch []string
	// Identity notes are NOT dumped unconditionally anymore — a wall of generic "[about] user likes X" facts buried the useful live threads. Notes now surface only through relevance retrieval below, gated by what the user is actually doing now: build a focus signal from working state + recent task nodes, then surface only the notes/summaries/threads that match it.
	workingState, workingStateErr := s.GetWorkingState(ctx)
	var focusSignal string
	if workingStateErr == nil && workingState != "" {
		focusSignal = workingState
	}
	// Bounded by recency, not just by id: an old task is still "last 2 by id" in a lightly-used store, and folding its name into focusSignal would self-match its own summary back into context indefinitely regardless of whether it's actually current.
	recentSince := time.Now().Add(-recentTaskWindow).UTC().Format("2006-01-02 15:04:05")
	if trows, err := s.db.QueryContext(ctx, `SELECT content FROM nodes WHERE type='task' AND created_at >= ? ORDER BY id DESC LIMIT 2`, recentSince); err == nil && trows != nil {
		for trows.Next() {
			var tsk string
			_ = trows.Scan(&tsk)
			if tsk != "" {
				focusSignal += " " + tsk
			}
		}
		trows.Close()
	}
	// A cold-start store (no working state yet, no recent task) has no real focus signal — skip relevance search entirely instead of running it against a placeholder phrase (RetrieveRelevant now also returns nil on empty focus, but the point here is to never construct a fake non-empty one in the first place).
	if focusSignal = strings.TrimSpace(focusSignal); focusSignal != "" {
		const maxRel = 6
		if rel, rerr := s.RetrieveRelevant(ctx, focusSignal, maxRel); rerr == nil {
			branch = append(branch, rel...)
		}
	}
	// live threads: what's going on in their life right now (recency = relevance). Concurrent threads coexist here — watching + coding both surface.
	threads, terr := s.GetLiveThreads(ctx, 6)
	if terr == nil {
		for _, t := range threads {
			if t.State != "" {
				branch = append(branch, fmt.Sprintf("[thread:%s] %s — %s", t.Kind, t.Subject, t.State))
			} else {
				branch = append(branch, fmt.Sprintf("[thread:%s] %s", t.Kind, t.Subject))
			}
		}
	}
	// synthesized "right now" (reuses the working-state fetched above for focusSignal — nothing between there and here mutates it).
	if workingStateErr == nil && workingState != "" {
		branch = append(branch, fmt.Sprintf("[now] %s", workingState))
	}
	if len(branch) > 0 {
		span.SetAttributes(attribute.Int("db.node_count", len(branch)))
		return s.leadWithUnderstanding(ctx, branch), nil
	}

	// fallback (cold start, nothing synthesized yet): existing recursive summary walk.
	rows, err := s.db.QueryContext(ctx, query, parentID)

	if err != nil {
		span.RecordError(err)
		return nil, fmt.Errorf("failed to query context: %w", err)
	}

	defer rows.Close()

	for rows.Next() {
		var nodeType, content string

		if err := rows.Scan(&nodeType, &content); err != nil {
			span.RecordError(err)
			return nil, fmt.Errorf("failed to scan row: %w", err)
		}

		nodeString := fmt.Sprintf("[%s] %s", nodeType, content)
		branch = append(branch, nodeString)
	}

	if err := rows.Err(); err != nil {
		span.RecordError(err)
		return nil, fmt.Errorf("error iterating rows: %w", err)
	}

	span.SetAttributes(attribute.Int("db.node_count", len(branch)))
	return s.leadWithUnderstanding(ctx, branch), nil
}
