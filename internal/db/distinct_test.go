package db

import (
	"context"
	"fmt"
	"math"
	"math/rand"
	"slices"
	"strings"
	"testing"
	"time"

	"june/internal/memory"
)

// prose is n invented words that no query uses.
func prose(r *rand.Rand, n int) string {
	words := make([]string, n)
	for i := range words {
		words[i] = fmt.Sprintf("w%dx", r.Intn(5000))
	}
	return strings.Join(words, " ")
}

// However many near-copies of a window's title a store holds, a search shows the long capture of that window and what was said in it, whatever its place in the text.
func TestSearch_CopiesDoNotCrowdOutTheCapture(t *testing.T) {
	ctx := context.Background()
	r := rand.New(rand.NewSource(1))
	for _, copies := range []int{0, 5, 40, 150} {
		for _, before := range []int{0, 300, 1500} {
			s, err := New(":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			want := "the kiln opens at half past six"
			id, err := s.LogEpisode(ctx, "Browser", "Mirelle Quade", prose(r, before)+" about the kiln "+prose(r, 25)+" "+want+" "+prose(r, 200))
			if err != nil {
				t.Fatal(err)
			}
			for i := range copies {
				title := fmt.Sprintf("(%d) Mirelle Quade", i)
				if _, err := s.LogEpisode(ctx, "Browser", title, title); err != nil {
					t.Fatal(err)
				}
			}
			var hits []MemoryHit
			for _, query := range []string{"Mirelle Quade", "Mirelle Quade kiln"} {
				if hits, err = s.HybridSearchWindow(ctx, query, "", time.Time{}, time.Time{}, 10); err != nil {
					t.Fatal(err)
				}
				if len(hits) != 1 || hits[0].RefID != id {
					t.Fatalf("%q, %d copies, %d words before: %d hits, want the capture alone", query, copies, before, len(hits))
				}
			}
			if got := FormatHitWithSource(hits[0], ShareRunes(hits, 8000)[0]); !strings.Contains(got, want) {
				t.Errorf("%d copies, %d words before: the passage is missing", copies, before)
			}
		}
	}
}

// Only the newest of several sights of one window is kept, and only when it holds every line of the older ones.
func TestDistinctFirst_KeepsWhatDiffers(t *testing.T) {
	now := time.Now()
	type sight struct{ source, app, title, text string }
	at := func(text string) sight { return sight{"episode", "Browser", "Chat", text} }
	list := "buy clay\nbuy glaze\nbuy cones"
	for _, tc := range []struct {
		name         string
		older, newer sight
		want         []int64
	}{
		{"the same again", at(list), at(list), []int64{2}},
		{"a line added", at(list), at("buy clay\ncall Orla\nbuy glaze\nbuy cones"), []int64{2}},
		{"words put before a line", at("approved"), at("not approved"), []int64{1, 2}},
		{"words put after a line", at("Orla: ok\nsee you"), at("Orla: ok unless it rains\nsee you"), []int64{1, 2}},
		{"other spacing", at("Orla:  ok"), at("Orla: ok \nsee you"), []int64{2}},
		{"a line said twice", at("ok\nok"), at("ok\nsee you"), []int64{1, 2}},
		{"an item finished", at(list), at("buy clay\nbuy cones"), []int64{1, 2}},
		{"other word order", at("Bob owes Alice 20"), at("Alice owes Bob 20"), []int64{1, 2}},
		{"a word dropped", at("the kiln is not safe"), at("the kiln is safe"), []int64{1, 2}},
		{"another number", at("Bob owes Alice 2"), at("Bob owes Alice 20"), []int64{1, 2}},
		{"other line order", at("one\ntwo"), at("two\none"), []int64{1, 2}},
		{"another chat", at("see you"), sight{"episode", "Browser", "Other chat", "see you"}, []int64{1, 2}},
		{"another app", at("see you"), sight{"episode", "Mail", "Chat", "see you"}, []int64{1, 2}},
		{"a count in the title", sight{"episode", "Browser", "(1) Chat", "(1) Chat"}, sight{"episode", "Browser", "(2) Chat", "(2) Chat"}, []int64{2}},
		{"a title number asked for", sight{"episode", "Browser", "Order 114", ""}, sight{"episode", "Browser", "Order 115", ""}, []int64{1, 2}},
		{"a newer bare title", at(list), at("Chat"), []int64{1}},
		{"an older bare title", at(""), at(list), []int64{2}},
		{"two bare titles", at("Chat"), at(""), []int64{2}},
		{"equal facts", sight{"note", "", "", "alpha"}, sight{"note", "", "", "alpha"}, []int64{1, 2}},
		{"equal summaries", sight{"summary", "", "", "alpha"}, sight{"summary", "", "", "alpha"}, []int64{2}},
	} {
		c := func(id int64, s sight, age time.Duration) rrfCandidate {
			return rrfCandidate{passage: passage{source: s.source, refID: id}, app: s.app, title: s.title, window: windowOf(s.source, s.app, s.title), content: s.text, createdAt: now.Add(-age)}
		}
		older, newer := c(1, tc.older, time.Hour), c(2, tc.newer, 0)
		for _, order := range [][]rrfCandidate{{older, newer}, {newer, older}, {older, newer, older}} {
			var got []int64
			for _, k := range distinctFirst(10, []string{"114"}, order) {
				if !slices.Contains(got, k.refID) {
					got = append(got, k.refID)
				}
			}
			slices.Sort(got)
			if !slices.Equal(got, tc.want) {
				t.Errorf("%s: kept %v, want %v", tc.name, got, tc.want)
			}
		}
	}
	// One newer sight takes the places of all the older ones it holds.
	var many []rrfCandidate
	for i := range 5 {
		many = append(many, rrfCandidate{passage: passage{source: "episode", refID: int64(i)}, title: "Chat", window: "Chat", content: strings.Repeat(fmt.Sprintf("line%d\n", i), 1), createdAt: now})
	}
	many = append(many, rrfCandidate{passage: passage{source: "episode", refID: 9}, title: "Chat", window: "Chat", content: "line0\nline1\nline2\nline3\nline4", createdAt: now})
	if got := distinctFirst(10, nil, many); len(got) != 1 || got[0].refID != 9 {
		t.Errorf("kept %d of the sights one newer one holds", len(got))
	}
}

// A capture is found by one word of its title however many other words the query has, after the captures that hold more of it. One word of a text or a note is still a coincidence.
func TestSearch_MatchesOnItsWordsBestFirst(t *testing.T) {
	ctx := context.Background()
	s, err := New(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	r := rand.New(rand.NewSource(4))
	names := []string{"quadrille", "ostler", "vellum", "tansy", "gimlet"}
	titled, both := map[string]int64{}, map[string]int64{}
	for i, name := range names {
		if titled[name], err = s.LogEpisode(ctx, "Browser", name+" window", prose(r, 40)); err != nil {
			t.Fatal(err)
		}
		if both[name], err = s.LogEpisode(ctx, "Browser", fmt.Sprintf("page%c", 'a'+i), prose(r, 900)+" "+name+" topic"+name+" "+prose(r, 900)); err != nil {
			t.Fatal(err)
		}
		if _, err = s.LogEpisode(ctx, "Editor", fmt.Sprintf("draft%c", 'a'+i), prose(r, 20)+" lone"+name); err != nil {
			t.Fatal(err)
		}
		if _, err = s.LogNote(ctx, "a note about lone"+name, "fact"); err != nil {
			t.Fatal(err)
		}
	}
	for range 60 {
		name := names[r.Intn(len(names))]
		words := []string{name}
		for i := range 2 + r.Intn(5) {
			words = append(words, fmt.Sprintf("absent%d", i))
		}
		search := func(words []string) (ids []int64) {
			r.Shuffle(len(words), func(i, j int) { words[i], words[j] = words[j], words[i] })
			hits, err := s.HybridSearch(ctx, strings.Join(words, " "), "", 10)
			if err != nil {
				t.Fatal(err)
			}
			for _, h := range hits {
				ids = append(ids, h.RefID)
			}
			return ids
		}
		if got, want := search(words), []int64{titled[name]}; !slices.Equal(got, want) {
			t.Errorf("%v: found %v, want %v", words, got, want)
		}
		if got, want := search(append(words, "topic"+name)), []int64{both[name], titled[name]}; !slices.Equal(got, want) {
			t.Errorf("%v with its topic: found %v, want %v", words, got, want)
		}
		if got := search([]string{"lone" + name, "absent1", "absent2"}); len(got) != 0 {
			t.Errorf("one word of a text found %v", got)
		}
	}
}

// However many scrolled captures of one chat match, the one page that has the answer is found, and so is an answer in the second or third best capture of the chat while few windows match.
func TestSearch_OneWindowDoesNotCrowdOutTheRest(t *testing.T) {
	ctx := context.Background()
	r := rand.New(rand.NewSource(7))
	for _, scrolled := range []int{3, 12, 60, 150} {
		for _, windows := range []int{0, 1, 4} {
			s := newStore(t)
			log := func(title, text string) int64 {
				id, err := s.LogEpisode(ctx, "Browser", title, text)
				if err != nil {
					t.Fatal(err)
				}
				return id
			}
			// Full-text rank puts the shorter of two texts with the same matches first.
			var chat []int64
			for i := range scrolled {
				chat = append(chat, log("Mirelle Quade", "kiln glaze "+prose(r, 20+20*i)))
			}
			want := chat[:3]
			for i := range windows {
				want = append(want, log(fmt.Sprintf("Mail %c", 'a'+i), "kiln glaze "+prose(r, 4000)))
			}
			for range 30 {
				if _, err := s.LogNote(ctx, "kiln glaze "+prose(r, 5), "fact"); err != nil {
					t.Fatal(err)
				}
			}
			hits, err := s.HybridSearchWindow(ctx, "kiln glaze", "", time.Time{}, time.Time{}, 20)
			if err != nil {
				t.Fatal(err)
			}
			for i, id := range want {
				if !slices.ContainsFunc(hits, func(h MemoryHit) bool { return h.Source == "episode" && h.RefID == id }) {
					t.Errorf("%d scrolled captures, %d other windows: capture %d of %d is missing", scrolled, windows, i+1, len(want))
				}
			}
		}
	}
}

// The second capture of a chat that holds every word of the question is found although many windows hold two of them, by words alone and with the chat also near in meaning.
func TestSearch_BarelyMatchingWindowsComeAfterASecondFullMatch(t *testing.T) {
	ctx := context.Background()
	r := rand.New(rand.NewSource(9))
	for _, vectors := range []bool{false, true} {
		for words := 3; words <= 6; words++ {
			for _, windows := range []int{9, 10, 25, 60} {
				s := newStore(t)
				terms := make([]string, words)
				for i := range terms {
					terms[i] = fmt.Sprintf("term%c", 'a'+i)
				}
				question := strings.Join(terms, " ")
				log := func(title, text string) (id int64) {
					id, err := s.LogEpisode(ctx, "Browser", title, text)
					if err != nil {
						t.Fatal(err)
					}
					return id
				}
				log("Mirelle Quade", question+" chat "+prose(r, 300))
				answer := log("Mirelle Quade", question+" chat "+prose(r, 900))
				for i := range windows {
					two := r.Perm(words)[:2]
					log("page "+string(rune('a'+i%26))+string(rune('a'+i/26)), terms[two[0]]+" "+terms[two[1]]+" "+prose(r, 10))
				}
				if vectors {
					useVectors(t, s, embedFunc(func(text string) []float32 {
						if text == question || strings.Contains(text, " chat ") {
							return []float32{1, 0, 0}
						}
						return []float32{0.6, 0.8, 0}
					}))
				}
				hits, err := s.HybridSearchWindow(ctx, question, "", time.Time{}, time.Time{}, 10)
				if err != nil {
					t.Fatal(err)
				}
				if at := slices.IndexFunc(hits, func(h MemoryHit) bool { return h.RefID == answer }); at < 0 {
					t.Errorf("vectors %v, %d words, %d windows: the second capture is not among %d hits", vectors, words, windows, len(hits))
				}
			}
		}
	}
}

// A capture found by a word and by the meaning of a later passage counts for both, and shows that passage.
func TestSearch_ARowFoundBothWaysCountsForBoth(t *testing.T) {
	r := rand.New(rand.NewSource(12))
	for _, others := range []int{2, 8, 20} {
		for _, before := range []int{0, 300, 900} {
			s := newStore(t)
			id, err := s.LogEpisode(context.Background(), "Browser", "Mirelle Quade", prose(r, before)+" the side door "+prose(r, 1300-before)+" kiln")
			if err != nil {
				t.Fatal(err)
			}
			for i := range others {
				if _, err := s.LogEpisode(context.Background(), "Browser", "page "+string(rune('a'+i)), "kiln "+prose(r, 10)); err != nil {
					t.Fatal(err)
				}
			}
			useVectors(t, s, embedFunc(func(text string) []float32 {
				if text == "kiln" || strings.Contains(text, "the side door") {
					return []float32{1, 0, 0}
				}
				return []float32{0, 1, 0}
			}))
			hits, err := s.HybridSearchWindow(context.Background(), "kiln", "", time.Time{}, time.Time{}, 10)
			if err != nil {
				t.Fatal(err)
			}
			if len(hits) == 0 || hits[0].RefID != id || len(hits[0].Near) == 0 || len(slices.Compact(slices.Sorted(slices.Values(hits[0].Near)))) != len(hits[0].Near) || !strings.Contains(hits[0].Near[0], "the side door") || !strings.Contains(hits[0].Content, hits[0].Near[0]) {
				t.Errorf("%d others, %d words before: the capture is not first with its passage", others, before)
			}
		}
	}
}

// A capture is found by its meaning although a short note scores far above it, and shows each of its passages that is close.
func TestSearch_ACloseNoteDoesNotHideCaptures(t *testing.T) {
	ctx := context.Background()
	for score := float32(0.6); score < 1; score += 0.1 {
		s := newStore(t)
		r := rand.New(rand.NewSource(13))
		if _, err := s.LogNote(ctx, "the old date", "fact"); err != nil {
			t.Fatal(err)
		}
		id, err := s.LogEpisode(ctx, "Browser", "Mirelle Quade", prose(r, 400)+" first door "+prose(r, 600)+" second door "+prose(r, 400))
		if err != nil {
			t.Fatal(err)
		}
		useVectors(t, s, embedFunc(func(text string) []float32 {
			switch {
			case strings.Contains(text, " door "):
				return []float32{score, float32(math.Sqrt(float64(1 - score*score))), 0}
			case strings.Contains(text, "w"), strings.Contains(text, "Quade"):
				return []float32{0, 0, 1}
			}
			return []float32{1, 0, 0}
		}))
		hits, err := s.HybridSearchWindow(ctx, "question", "", time.Time{}, time.Time{}, 10)
		if err != nil {
			t.Fatal(err)
		}
		at := slices.IndexFunc(hits, func(h MemoryHit) bool { return h.Source == "episode" && h.RefID == id })
		if at < 0 {
			t.Errorf("a capture scoring %.1f is not among %d hits", score, len(hits))
		} else if got := hits[at].Excerpt(4000); !strings.Contains(got, "first door") || !strings.Contains(got, "second door") {
			t.Errorf("a capture scoring %.1f does not show both passages", score)
		}
	}
}

// A note that answers the question brings at most the nearest row of each other source with it, and a caller that did not ask for a deep search gets none of them.
func TestSearch_ANoteBringsNoCrowd(t *testing.T) {
	ctx := context.Background()
	r := rand.New(rand.NewSource(14))
	for _, rows := range []int{1, 5, 30} {
		s := newStore(t)
		scores := fakeHybridEmbedder{"question": {1, 0, 0}}
		scored := func(text string, score float64) string {
			scores[text] = []float32{float32(score), float32(math.Sqrt(1 - score*score)), 0}
			return text
		}
		if _, err := s.LogNote(ctx, scored("the answer", 0.84), "fact"); err != nil {
			t.Fatal(err)
		}
		for i := range rows {
			if _, err := s.db.Exec(`INSERT INTO nodes (type, content) VALUES ('summary', ?), ('digest', ?)`, scored(prose(r, 8), 0.56+r.Float64()/20), scored(prose(r, 8), 0.56+r.Float64()/20)); err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec(`INSERT INTO threads (kind, subject) VALUES ('project', ?)`, scored(prose(r, 8), 0.56+r.Float64()/20)); err != nil {
				t.Fatal(err)
			}
			title, text := fmt.Sprintf("page%c", 'a'+i), prose(r, 8)
			if _, err := s.LogEpisode(ctx, "Browser", title, text); err != nil {
				t.Fatal(err)
			}
			scored(sourceRow{source: "episode", app: "Browser", title: title, text: text}.passages()[0], 0.56+r.Float64()/20)
		}
		useVectors(t, s, scores)
		for name, search := range map[string]func() ([]MemoryHit, error){
			"tool": func() ([]MemoryHit, error) {
				return s.HybridSearchWindow(ctx, "question", "", time.Time{}, time.Time{}, 0)
			},
			"others": func() ([]MemoryHit, error) { return s.HybridSearch(ctx, "question", "", 0) },
		} {
			hits, err := search()
			if err != nil {
				t.Fatal(err)
			}
			count := map[string]int{}
			for _, h := range hits {
				count[h.Source]++
			}
			if hits[0].Content != "the answer" || count["note"] != 1 {
				t.Errorf("%s: the note is not first of %d hits", name, len(hits))
			}
			for _, source := range []string{"episode", "summary", "digest", "thread"} {
				if want := map[string]int{"tool": 1}[name]; count[source] != want {
					t.Errorf("%s, %d rows of each source: %d of %s beside the note, want %d", name, rows, count[source], source, want)
				}
			}
		}
	}
}

// The one capture that holds a word of the question is found beside any number of windows close to it in meaning, although it lacks the question's other words and one of those windows holds one too.
func TestSearch_ALoneWordMatchIsFoundBesideManyCloseInMeaning(t *testing.T) {
	ctx := context.Background()
	r := rand.New(rand.NewSource(13))
	for _, question := range []string{"piano", "shift piano", "shift grand piano"} {
		for _, windows := range []int{5, 20, 45} {
			s := newStore(t)
			// A lone word of three or more counts only in a title.
			answer, err := s.LogEpisode(ctx, "Browser", "piano", prose(r, 900))
			if err != nil {
				t.Fatal(err)
			}
			for i := range windows {
				title := fmt.Sprintf("close%c%c", 'a'+i%26, 'a'+i/26)
				if i == 0 {
					title = "shift " + title
				}
				if _, err := s.LogEpisode(ctx, "Browser", title, prose(r, 10)); err != nil {
					t.Fatal(err)
				}
			}
			useVectors(t, s, embedFunc(func(text string) []float32 {
				if text == question || strings.Contains(text, "close") {
					return []float32{1, 0, 0}
				}
				return []float32{0.6, 0.8, 0}
			}))
			hits, err := s.HybridSearchWindow(ctx, question, "", time.Time{}, time.Time{}, 10)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.ContainsFunc(hits, func(h MemoryHit) bool { return h.RefID == answer }) {
				t.Errorf("%q beside %d windows: the capture with the word is not among %d hits", question, windows, len(hits))
			}
		}
	}
}

// Captures that share only common words with the question take one place at most from those close to it in meaning.
func TestSearch_CommonWordsDoNotPushOutMeaning(t *testing.T) {
	ctx := context.Background()
	r := rand.New(rand.NewSource(14))
	question := "what did somebody tell the clinic about moving it"
	for close := 1; close <= 9; close++ {
		for _, common := range []int{1, 12, 40} {
			s := newStore(t)
			var want []int64
			for i := range close {
				id, err := s.LogEpisode(ctx, "Browser", fmt.Sprintf("close%c", 'a'+i), prose(r, 30))
				if err != nil {
					t.Fatal(err)
				}
				want = append(want, id)
			}
			for i := range common {
				if _, err := s.LogEpisode(ctx, "Mail", fmt.Sprintf("mail%c%c", 'a'+i%26, 'a'+i/26), "tell me about moving "+prose(r, 30)); err != nil {
					t.Fatal(err)
				}
			}
			useVectors(t, s, embedFunc(func(text string) []float32 {
				if text == question || strings.Contains(text, "close") {
					return []float32{1, 0, 0}
				}
				return []float32{0, 1, 0}
			}))
			hits, err := s.HybridSearchWindow(ctx, question, "", time.Time{}, time.Time{}, close+1)
			if err != nil {
				t.Fatal(err)
			}
			for i, id := range want {
				if !slices.ContainsFunc(hits, func(h MemoryHit) bool { return h.RefID == id }) {
					t.Errorf("%d close in meaning, %d with common words: number %d of the close ones is not among %d hits", close, common, i+1, len(hits))
				}
			}
		}
	}
}

// A search that fails early stops the search by meaning it had started.
func TestSearch_AnErrorStopsTheSearchByMeaning(t *testing.T) {
	s := newStore(t)
	useVectors(t, s, fakeHybridEmbedder{})
	stopped := make(chan struct{})
	s.SetEmbedder(waitingEmbedder(stopped))
	if _, err := s.db.Exec(`DROP TABLE memory_fts`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.HybridSearch(context.Background(), "kiln", "", 10); err == nil {
		t.Fatal("the search did not fail")
	}
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Error("the embedding went on after the search had failed")
	}
}

// waitingEmbedder works until it is cancelled, and then closes itself.
type waitingEmbedder chan struct{}

func (w waitingEmbedder) Embed(ctx context.Context, _, _ string) ([]float32, error) {
	<-ctx.Done()
	close(w)
	return nil, ctx.Err()
}

// embedFunc makes an embedder of a function.
type embedFunc func(text string) []float32

func (f embedFunc) Embed(_ context.Context, _, text string) ([]float32, error) { return f(text), nil }

// Captures change places only with captures: windows take turns, a missing word costs as much as a turn, and notes stay where they were.
func TestSpreadWindows(t *testing.T) {
	c := func(source string, id int64, window string, missing int) rrfCandidate {
		return rrfCandidate{passage: passage{source: source, refID: id}, window: window, missing: missing}
	}
	var got []int64
	for _, k := range spreadWindows([]rrfCandidate{
		c("episode", 4, "code", 2), c("episode", 9, "page", 1), c("episode", 1, "chat", 0), c("episode", 2, "chat", 0), c("note", 3, "", 0),
		c("note", 5, "", 0), c("episode", 6, "chat", 0), c("episode", 7, "mail", 0), c("episode", 8, "mail", 0),
	}) {
		got = append(got, k.refID)
	}
	if want := []int64{1, 7, 2, 8, 3, 5, 9, 6, 4}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// One word of a longer query finds a title only as a whole word, the rarest word first, and a title also found by its meaning is not held back.
func TestSearch_TitleWords(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	for i := range 30 {
		if _, err := s.LogEpisode(ctx, "Editor", fmt.Sprintf("file%c Visual Studio Code Start", 'a'+i%26), ""); err != nil {
			t.Fatal(err)
		}
	}
	// Full-text rank gives no weight to a word that is in most of a store.
	for i := range 60 {
		if _, err := s.LogEpisode(ctx, "Browser", fmt.Sprintf("other%c", 'a'+i%26), prose(rand.New(rand.NewSource(int64(i))), 10)); err != nil {
			t.Fatal(err)
		}
	}
	id, err := s.LogEpisode(ctx, "Browser", "Tobias Wrenfield", "")
	if err != nil {
		t.Fatal(err)
	}
	if hits, err := s.HybridSearch(ctx, "tobias code absent1 absent2", "", 10); err != nil || len(hits) == 0 || hits[0].RefID != id {
		t.Errorf("the rare word is not first: %+v, %v", hits, err)
	}
	if id, err = s.LogEpisode(ctx, "Browser", "Notes", prose(rand.New(rand.NewSource(8)), 1500)+" tobias code"); err != nil {
		t.Fatal(err)
	}
	if hits, err := s.HybridSearchWindow(ctx, "tobias code absent1 absent2", "", time.Time{}, time.Time{}, 10); err != nil || len(hits) == 0 || hits[0].RefID != id {
		t.Errorf("the capture holding two of the words is not first: %+v, %v", hits, err)
	}
	if _, err := s.LogEpisode(ctx, "Browser", "Start here", "a kiln"); err != nil {
		t.Fatal(err)
	}
	if hits, err := s.HybridSearch(ctx, "art kiln absent1", "", 10); err != nil || len(hits) != 0 {
		t.Errorf("art inside another word found %+v, %v", hits, err)
	}
	weak := rrfCandidate{passage: passage{source: "episode", refID: 1}, missing: 1}
	found := weak
	found.missing = 0
	if out := reciprocalRankFusion(rrfK, []rrfCandidate{weak}, []rrfCandidate{found}); out[0].missing != 0 {
		t.Error("a capture found by its meaning still counts as missing words")
	}
}

// recall by subject shows what query_memory shows, notes included, after the subject's threads.
func TestRecallSubject_ReadsCapturesAsSearchDoes(t *testing.T) {
	ctx := context.Background()
	s, err := New(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	r := rand.New(rand.NewSource(5))
	if _, err := s.UpsertThread(ctx, memory.ThreadUpdate{Subject: "Mirelle Quade", Kind: "project", State: "building a kiln"}); err != nil {
		t.Fatal(err)
	}
	id, err := s.LogEpisode(ctx, "Browser", "Mirelle Quade", prose(r, 1200)+" the kiln opens at six "+prose(r, 100))
	if err != nil {
		t.Fatal(err)
	}
	for i := range 40 {
		if _, err := s.LogEpisode(ctx, "Browser", fmt.Sprintf("(%d) Mirelle Quade", i), ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.LogNote(ctx, "Mirelle Quade is a potter", "fact"); err != nil {
		t.Fatal(err)
	}
	hits, err := s.RecallSubject(ctx, "Mirelle Quade", 6)
	if err != nil {
		t.Fatal(err)
	}
	has := func(source string) bool {
		return slices.ContainsFunc(hits[1:], func(h MemoryHit) bool { return h.Source == source })
	}
	if len(hits) != 3 || has("thread") || !has("note") || hits[0].Source != "thread" || !slices.ContainsFunc(hits, func(h MemoryHit) bool { return h.Source == "episode" && h.RefID == id }) {
		t.Errorf("got %.300q, want the thread, the note and the capture", FormatHits(hits, 8000))
	}
}

// A capture found by meaning is left out when a newer one found by its words holds all of it, not just the passage that was found.
func TestSearch_ComparesWholeCapturesAcrossSearches(t *testing.T) {
	ctx := context.Background()
	for _, tail := range []string{"", "\nonly in the older one"} {
		s := newStore(t)
		older := prose(rand.New(rand.NewSource(6)), 600)
		// LogEpisode stores a capture as one line, so rows of several lines are written as older versions left them.
		for _, text := range []string{older + tail, older + "\nthe kiln is hot"} {
			if _, err := s.db.Exec(`INSERT INTO episodes (app, title, screen_text) VALUES ('Browser', 'Chat', ?)`, text); err != nil {
				t.Fatal(err)
			}
		}
		useVectors(t, s, fakeHybridEmbedder{})
		hits, err := s.HybridSearch(ctx, "kiln", "", 10)
		if err != nil {
			t.Fatal(err)
		}
		want := 1
		if tail != "" {
			want = 2
		}
		if len(hits) != want {
			t.Errorf("tail %q: %d hits, want %d", tail, len(hits), want)
		}
		for _, h := range hits {
			if h.RefID == 1 && h.Content != strings.ReplaceAll(older+tail, "\n", " ") {
				t.Errorf("the older capture is not whole: %d of %d", len(h.Content), len(older+tail))
			}
		}
	}
}

// BenchmarkHybridSearchWindow_LargeStore is one search over 25,000 captures of which a fifth match, without vectors and then with one for each of their 55,000 passages.
func BenchmarkHybridSearchWindow_LargeStore(b *testing.B) {
	s, err := New(b.TempDir() + "/db")
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	r := rand.New(rand.NewSource(1))
	tx, err := s.db.Begin()
	if err != nil {
		b.Fatal(err)
	}
	for i := range 25000 {
		text, title := prose(r, 200), fmt.Sprintf("Window %d", i)
		if i%5 == 0 {
			title = fmt.Sprintf("Mirelle Quade page %d", i)
			text = "kiln " + prose(r, 1300)
		}
		if _, err := tx.Exec(`INSERT INTO episodes (app, title, screen_text) VALUES ('Browser', ?, ?)`, title, text); err != nil {
			b.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}
	for name, search := range map[string]func() ([]MemoryHit, error){
		"tool": func() ([]MemoryHit, error) {
			return s.HybridSearchWindow(context.Background(), "Mirelle Quade kiln", "", time.Time{}, time.Time{}, 10)
		},
		"others": func() ([]MemoryHit, error) { return s.HybridSearch(context.Background(), "Mirelle Quade kiln", "", 10) },
	} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := search(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
	near := nearVector(r, make([]float32, 768), 1)
	s.SetEmbedder(oneVector(near))
	if err := s.SetVectorIndex(context.Background(), len(near), 0.4); err != nil {
		b.Fatal(err)
	}
	for id := range int64(25000) {
		row, err := readSourceRow(context.Background(), s.db, "episode", id+1)
		if err != nil {
			b.Fatal(err)
		}
		vecs := make([][]float32, len(row.passages()))
		for i := range vecs {
			vecs[i] = nearVector(r, near, float64(1+2*min(id%5, 1)))
		}
		if _, err := s.storeVectors(context.Background(), row, vecs, len(near)); err != nil {
			b.Fatal(err)
		}
	}
	b.Run("vectors", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := s.HybridSearchWindow(context.Background(), "Mirelle Quade kiln", "", time.Time{}, time.Time{}, 10); err != nil {
				b.Fatal(err)
			}
		}
	})
}

// oneVector embeds every text as itself.
type oneVector []float32

func (v oneVector) Embed(context.Context, string, string) ([]float32, error) { return v, nil }
