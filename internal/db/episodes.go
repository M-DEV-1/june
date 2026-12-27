package db

import (
	"context"
	"fmt"
	"go.opentelemetry.io/otel/attribute"
	"june/internal/memory"
	"june/internal/obs"
	"june/internal/util"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
)

// richnessWordCap is the word count at which screen_text richness saturates to 1.0 in computeImportance — beyond this point more words don't add signal.
const richnessWordCap = 150

// revisitLookbackWindow bounds how far back computeImportance looks for prior visits to the same app+title when scoring revisitation.
const revisitLookbackWindow = 7 * 24 * time.Hour

// revisitSaturationCount is the number of recent same-app+title episodes at which the revisitation term saturates to 1.0.
const revisitSaturationCount = 5

// computeImportance scores a new episode in [0,1] from two cheap, write-time signals, weighted equally (0.5 each):
//   - richness: word count of screen_text, normalized against richnessWordCap (capped at 1.0) — a fuller capture carries more information than a near-empty one.
//   - revisitation: how many of the last revisitSaturationCount episodes with the same app+title already exist within revisitLookbackWindow, normalized against revisitSaturationCount (capped at 1.0) — a place the user keeps coming back to is more likely to matter later.
func (s *Store) computeImportance(ctx context.Context, app, title, screenText string) (float64, error) {
	richness := float64(memory.CountWords(screenText)) / float64(richnessWordCap)
	if richness > 1 {
		richness = 1
	}

	var priorVisits int
	secs := int64(revisitLookbackWindow.Seconds())
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM episodes WHERE app = ? AND title = ? AND created_at >= datetime('now', '-' || ? || ' seconds')`,
		app, title, secs).Scan(&priorVisits)
	if err != nil {
		return 0, fmt.Errorf("count prior visits: %w", err)
	}
	revisitation := float64(priorVisits) / float64(revisitSaturationCount)
	if revisitation > 1 {
		revisitation = 1
	}

	return 0.5*richness + 0.5*revisitation, nil
}

// maxCaptureRunes is the most text one capture may store, a guard against a window that reads out a whole document.
const maxCaptureRunes = 12000

// cleanFallback prepares a capture that is nothing but window chrome for storage. Input: the raw screen text. Output: the text on one line, without object-replacement and control characters.
func cleanFallback(raw string) string {
	cleaned := strings.Map(func(r rune) rune {
		if r == '￼' || r == '�' {
			return -1
		}
		if unicode.IsControl(r) && !unicode.IsSpace(r) {
			return -1
		}
		return r
	}, raw)
	return util.OneLine(cleaned)
}

// EpisodeWrite is one capture to persist. LogEpisode fills only App/Title/ScreenText.
type EpisodeWrite struct {
	App, Title, ScreenText string
	// FromPicture is whether OCR read ScreenText, which is then cut at its start when it is too long.
	FromPicture bool
	// URL is the address of the web page the window showed, already stripped of query string and fragment by the tracker, or "".
	URL string
}

// LogEpisode appends one dwell-confirmed capture to the episodes time series — a plain append, not a dedup: repeat visits to the same app+title MUST create distinct rows because screen_text differs between visits and is the whole point of capturing it.
func (s *Store) LogEpisode(ctx context.Context, app, title, screenText string) (int64, error) {
	return s.WriteEpisode(ctx, EpisodeWrite{App: app, Title: title, ScreenText: screenText})
}

// WriteEpisode is LogEpisode with the page address as well.
func (s *Store) WriteEpisode(ctx context.Context, w EpisodeWrite) (int64, error) {
	tracer := obs.GetTracer(ctx, "june.db")
	ctx, span := tracer.Start(ctx, "DB.LogEpisode")
	defer span.End()

	obs := memory.NormalizeFull(w.App, w.Title, w.ScreenText)
	// A capture of nothing but chrome keeps its raw text, so a real observation is never stored empty.
	content := obs.Content
	if content == "" {
		content = cleanFallback(w.ScreenText)
	}
	if w.FromPicture {
		content = util.LastRunes(content, maxCaptureRunes)
	} else {
		content = util.Runes(content, maxCaptureRunes)
	}

	// The title stays off the span: a window title is often the subject line of a mail or the name of a document, and traces are kept in a less guarded place than the store.
	span.SetAttributes(
		attribute.String("db.app", obs.Context.App),
		attribute.String("db.signal_kind", string(obs.Context.SignalKind)),
	)

	importance, err := s.computeImportance(ctx, obs.Context.App, obs.Context.Title, content)
	if err != nil {
		span.RecordError(err)
		return 0, fmt.Errorf("compute importance: %w", err)
	}

	domain := obs.Context.Domain

	res, err := s.db.ExecContext(ctx,
		`INSERT INTO episodes (app, title, screen_text, importance, domain, url) VALUES (?, ?, ?, ?, ?, ?)`,
		obs.Context.App, obs.Context.Title, content, importance, string(domain), strings.TrimSpace(w.URL))
	if err != nil {
		span.RecordError(err)
		return 0, fmt.Errorf("insert episode: %w", err)
	}

	id, err := res.LastInsertId()
	if err != nil {
		span.RecordError(err)
		return 0, fmt.Errorf("episode last insert id: %w", err)
	}
	span.SetAttributes(
		attribute.Int64("db.episode_id", id),
		attribute.Float64("db.episode_importance", importance),
		attribute.String("db.episode_domain", string(domain)),
	)

	return id, nil
}

// Episode is one row of the episodes time series, exported for retrieval layers (the consolidation package) that need the full struct rather than just the MemoryHit projection.
type Episode struct {
	ID           int64
	CreatedAt    time.Time
	App          string
	Title        string
	ScreenText   string
	Importance   float64
	Domain       string
	UserActivity string
	VisibleText  string
	ImagePath    string
	URL          string // the page address, "" for a capture that showed no web page
}

// EpisodeQuery is the filter for ListEpisodes. Zero Since/Until means unbounded on that side. App is a case-insensitive substring of episodes.app.
type EpisodeQuery struct {
	Since, Until time.Time
	App          string
	Limit        int
	NewestFirst  bool
}

// EpisodesInWindow returns episodes with created_at in [since, until], ordered chronologically (created_at ASC) and capped at limit. Each capture carries only its opening words, because the callers put a whole window of captures into one prompt; ListEpisodes returns the full text.
func (s *Store) EpisodesInWindow(ctx context.Context, since, until time.Time, limit int) ([]Episode, error) {
	eps, err := s.ListEpisodes(ctx, EpisodeQuery{Since: since, Until: until, Limit: limit})
	for i := range eps {
		eps[i].ScreenText = memory.Opening(eps[i].ScreenText)
	}
	return eps, err
}

// ListEpisodes returns moments matching q. This is the SQL payload filter: app + time range + recency, without going through either search index.
func (s *Store) ListEpisodes(ctx context.Context, q EpisodeQuery) ([]Episode, error) {
	tracer := obs.GetTracer(ctx, "june.db")
	ctx, span := tracer.Start(ctx, "DB.ListEpisodes")
	defer span.End()

	if q.Limit <= 0 {
		return nil, nil
	}

	var clauses []string
	var args []any
	if !q.Since.IsZero() {
		clauses = append(clauses, "created_at >= ?")
		args = append(args, sqliteUTC(q.Since))
	}
	if !q.Until.IsZero() {
		clauses = append(clauses, "created_at <= ?")
		args = append(args, sqliteUTC(q.Until))
	}
	if app := strings.TrimSpace(q.App); app != "" {
		// instr rather than LIKE: the filter reaches this from the query tool, so a model can put a '%' or '_' in it, and under LIKE those are wildcards rather than the characters the caller typed.
		clauses = append(clauses, "instr(LOWER(app), LOWER(?)) > 0")
		args = append(args, app)
	}
	where := ""
	if len(clauses) > 0 {
		where = "WHERE " + strings.Join(clauses, " AND ")
	}
	order := "created_at ASC"
	if q.NewestFirst {
		order = "created_at DESC"
	}
	args = append(args, q.Limit)

	rows, err := s.db.QueryContext(ctx, `
		SELECT id, created_at, app, title, screen_text, importance, domain,
		       user_activity, visible_text, image_path, url
		FROM episodes
		`+where+`
		ORDER BY `+order+`
		LIMIT ?`, args...)
	if err != nil {
		span.RecordError(err)
		return nil, fmt.Errorf("list episodes: %w", err)
	}
	defer rows.Close()

	var out []Episode
	for rows.Next() {
		var e Episode
		if err := rows.Scan(&e.ID, &e.CreatedAt, &e.App, &e.Title, &e.ScreenText, &e.Importance, &e.Domain, &e.UserActivity, &e.VisibleText, &e.ImagePath, &e.URL); err != nil {
			span.RecordError(err)
			return nil, fmt.Errorf("scan episode: %w", err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		span.RecordError(err)
		return nil, fmt.Errorf("iterate episodes in window: %w", err)
	}
	span.SetAttributes(attribute.Int("db.episodes_in_window", len(out)))
	return out, nil
}

// RecallSubject answers "what do you know about X". Input: the subject and the most of each kind to return. Output: the matching threads, then the captures HybridSearchWindow finds for the subject.
func (s *Store) RecallSubject(ctx context.Context, subject string, limit int) ([]MemoryHit, error) {
	ctx, span := obs.StartSpan(ctx, "DB.RecallSubject")
	defer span.End()

	subject = strings.TrimSpace(subject)
	if subject == "" || limit <= 0 {
		return nil, nil
	}
	out, err := s.searchMemoryWindow(ctx, subject, "thread", time.Time{}, time.Time{}, limit)
	if err != nil {
		return nil, err
	}
	hits, err := s.HybridSearchWindow(ctx, subject, "", time.Time{}, time.Time{}, 0)
	if err != nil {
		return nil, err
	}
	hits = slices.DeleteFunc(hits, func(h MemoryHit) bool { return h.Source != "episode" })
	out = append(out, hits[:min(len(hits), limit)]...)
	span.SetAttributes(attribute.Int("db.recall_subject_lines", len(out)))
	return out, nil
}

// SearchEpisodes runs FTS5 MATCH over the window title and screen text in episodes_fts, returning the matching episodes' screen_text as MemoryHit.Content (Source="episode"), ordered by rank. Empty query -> empty result, no error, mirroring SearchMemory.
func (s *Store) SearchEpisodes(ctx context.Context, query string) ([]MemoryHit, error) {
	return s.searchEpisodes(ctx, query, time.Time{})
}

// SearchEpisodesSince is SearchEpisodes over the episodes captured at or after since: the screen moments that could show a piece of work being finished after it was asked for.
func (s *Store) SearchEpisodesSince(ctx context.Context, query string, since time.Time) ([]MemoryHit, error) {
	return s.searchEpisodes(ctx, query, since)
}

// searchEpisodes collects the first ten episodes eachEpisode gives.
func (s *Store) searchEpisodes(ctx context.Context, query string, since time.Time) ([]MemoryHit, error) {
	var out []MemoryHit
	err := s.eachEpisode(ctx, query, since, time.Time{}, 10, func(h MemoryHit) bool {
		out = append(out, h)
		return true
	})
	return out, err
}

// eachEpisode gives use the episodes matching query, best first, one at a time so that their texts are not all in memory, until use returns false. It is SearchEpisodes constrained to episodes whose created_at falls in [since, until]; a zero bound is open on that side, and limit caps the rows returned. The window sits in the WHERE clause, before the LIMIT — see searchMemoryWindow for why.
func (s *Store) eachEpisode(ctx context.Context, query string, since, until time.Time, limit int, use func(MemoryHit) bool) error {
	tracer := obs.GetTracer(ctx, "june.db")
	ctx, span := tracer.Start(ctx, "DB.SearchEpisodes")
	defer span.End()

	query = strings.TrimSpace(query)
	if query == "" {
		return nil
	}

	safe := buildFTSMatch(query)

	where := "episodes_fts MATCH ?"
	args := []any{safe}
	if !since.IsZero() {
		where += " AND episodes.created_at >= ?"
		args = append(args, sqliteUTC(since))
	}
	if !until.IsZero() {
		where += " AND episodes.created_at <= ?"
		args = append(args, sqliteUTC(until))
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT episodes.screen_text, episodes.id, episodes.app, episodes.title,
		       episodes.domain, episodes.created_at, episodes.image_path
		FROM episodes_fts
		JOIN episodes ON episodes.id = episodes_fts.rowid
		WHERE `+where+`
		ORDER BY rank
		LIMIT ?
	`, append(args, limit)...)
	if err != nil {
		span.RecordError(err)
		return fmt.Errorf("fts5 episode search: %w", err)
	}
	defer rows.Close()

	read := 0
	for rows.Next() {
		var h MemoryHit
		var created string
		if err := rows.Scan(&h.Content, &h.RefID, &h.App, &h.Title, &h.Domain, &created, &h.ImagePath); err != nil {
			span.RecordError(err)
			return fmt.Errorf("scan episode fts5 row: %w", err)
		}
		h.Source = "episode"
		h.Query = query
		h.CreatedAt = parseSQLiteTime(created)
		read++
		if !use(h) {
			break
		}
	}
	span.SetAttributes(attribute.Int("db.episode_search_results", read))
	return rows.Err()
}

// parseSQLiteTime accepts formats SQLite datetime('now') and RFC3339 commonly produce for episodes.created_at. Zero time on failure.
func parseSQLiteTime(s string) time.Time {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}
	}
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05Z",
		"2006-01-02T15:04:05",
	} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
		if t, err := time.ParseInLocation(layout, s, time.UTC); err == nil {
			return t
		}
	}
	return time.Time{}
}

// AgeEpisodeImages deletes the window pictures older versions stored, those older than keepFor and clears image_path. Descriptions, app/title, and the row stay. This is the storage cap for screenshots — 14 days of thumbnails, not a year of them.
func (s *Store) AgeEpisodeImages(ctx context.Context, keepFor time.Duration) (int64, error) {
	tracer := obs.GetTracer(ctx, "june.db")
	ctx, span := tracer.Start(ctx, "DB.AgeEpisodeImages")
	defer span.End()

	if keepFor <= 0 {
		return 0, nil
	}
	// One cutoff computed here and bound to both statements, rather than datetime('now') evaluated twice: a row that crossed the boundary between the two would otherwise have its image_path cleared without its JPEG being deleted, leaving the file on disk with nothing left pointing at it.
	cutoff := sqliteUTC(time.Now().Add(-keepFor))
	idRows, err := s.db.QueryContext(ctx,
		`SELECT id FROM episodes
		 WHERE created_at < ?
		   AND image_path != ''`,
		cutoff)
	if err != nil {
		span.RecordError(err)
		return 0, fmt.Errorf("age episode images: select: %w", err)
	}
	var ids []int64
	for idRows.Next() {
		var id int64
		if err := idRows.Scan(&id); err != nil {
			idRows.Close()
			span.RecordError(err)
			return 0, fmt.Errorf("age episode images: scan: %w", err)
		}
		ids = append(ids, id)
	}
	idRows.Close()
	if err := idRows.Err(); err != nil {
		span.RecordError(err)
		return 0, fmt.Errorf("age episode images: iterate: %w", err)
	}
	if len(ids) == 0 {
		return 0, nil
	}

	// The UPDATE repeats the SELECT's own WHERE clause rather than naming each id: one bound parameter per aged row runs into SQLITE_MAX_VARIABLE_NUMBER (32766 by default) on a store that missed several aging runs, and after that no image is ever aged again. The ids are still needed, but only to delete the files.
	res, err := s.db.ExecContext(ctx,
		`UPDATE episodes SET image_path = ''
		 WHERE created_at < ?
		   AND image_path != ''`,
		cutoff)
	if err != nil {
		span.RecordError(err)
		return 0, fmt.Errorf("age episode images: update: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		span.RecordError(err)
		return 0, fmt.Errorf("age episode images: rows: %w", err)
	}
	for _, id := range ids {
		s.removeEpisodeJPEG(id)
	}
	span.SetAttributes(attribute.Int64("db.aged_images", n))
	return n, nil
}

// maxExtraFrames caps how many non-primary monitors get a frame on disk, because the suffix letters run b..z. Nobody has 26 screens, and a bad caller must not be able to fill the frames dir.
const maxExtraFrames = 25

// extraFrameName is the file name for the i-th extra monitor of an episode: 0 -> "{id}-b.jpg", 1 -> "{id}-c.jpg", and so on. The primary monitor stays "{id}.jpg", so the whole set for an episode is derivable from its id alone and needs no column of its own.
func extraFrameName(id int64, i int) string {
	return fmt.Sprintf("%d-%c.jpg", id, 'b'+rune(i))
}

// removeEpisodeJPEG deletes an episode's frame, and the {id}-b.jpg, {id}-c.jpg frames of other monitors that older versions stored beside it. Every path that ages or prunes an episode goes through here, so none of those can outlive it.
func (s *Store) removeEpisodeJPEG(id int64) {
	if s.framesDir == "" {
		return
	}
	_ = os.Remove(filepath.Join(s.framesDir, fmt.Sprintf("%d.jpg", id)))
	for i := 0; i < maxExtraFrames; i++ {
		if err := os.Remove(filepath.Join(s.framesDir, extraFrameName(id, i))); err != nil {
			break
		}
	}
}

// DistinctTitles returns the distinct window titles the tracker has recorded, most recently seen first.
//
// Input: how many to return. Output: one entry per distinct title.
//
// This is what tells an identifying word in a window title from the furniture around it. A browser writes its own state into the title bar — the app's name, "Microphone recording", "High memory usage" — and those phrases recur across hundreds of unrelated titles, while the words naming an actual meeting appear in one or two. Counting titles is what separates them, and it needs no list of which words a browser uses.
func (s *Store) DistinctTitles(ctx context.Context, limit int) ([]string, error) {
	if limit <= 0 {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT title FROM episodes
		WHERE title != ''
		GROUP BY title
		ORDER BY MAX(created_at) DESC
		LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var titles []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		titles = append(titles, t)
	}
	return titles, rows.Err()
}
