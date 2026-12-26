package db

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// A week of captures is found through the index on their time, in a store with 100,000 of them, and each comes back with its threads.
func TestEpisodeMomentsUsesTheTimeIndex(t *testing.T) {
	s, err := New(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	now := time.Now().UTC()
	tx, _ := s.db.Begin()
	tx.Exec(`INSERT INTO threads (id, subject) VALUES (1, 'a'), (2, 'b')`)
	for i := range 100000 {
		// One capture a minute, going back about seventy days.
		tx.Exec(`INSERT INTO episodes (id, created_at, app, title) VALUES (?, ?, 'x', 'y')`, i+1, sqliteUTC(now.Add(-time.Duration(i)*time.Minute)))
		if i%2 == 0 {
			tx.Exec(`INSERT INTO episode_threads (episode_id, thread_id) VALUES (?, ?)`, i+1, 1+i%4/2)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	got, err := s.EpisodeMoments(ctx, now.AddDate(0, 0, -7), now)
	took := time.Since(start)
	if err != nil || len(got) < 10000 || len(got) > 10081 || len(got[len(got)-1].Threads) != 1 {
		t.Fatalf("%d moments, %v", len(got), err)
	}
	rows, err := s.db.Query("EXPLAIN QUERY PLAN "+episodeMomentsQuery, sqliteUTC(now.AddDate(0, 0, -7)), sqliteUTC(now))
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan strings.Builder
	for rows.Next() {
		var a, b, c int
		var detail string
		rows.Scan(&a, &b, &c, &detail)
		plan.WriteString(detail + "; ")
	}
	t.Logf("%d captures of a week in %s: %s", len(got), took, plan.String())
	if !strings.Contains(plan.String(), "idx_episodes_created_at") || !strings.Contains(plan.String(), "sqlite_autoindex_episode_threads_1") || strings.Contains(plan.String(), "SCAN") {
		t.Fatalf("plan = %s", plan.String())
	}
}

// Work threads leave out other kinds, ended ones and those whose captures are mostly personal, and the limit counts only what is left.
func TestWorkThreadsLeavesOutPersonalOnes(t *testing.T) {
	s, err := New(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for i, th := range []struct {
		kind, status string
		personal     int
	}{{"work", "active", 4}, {"project", "active", 5}, {"learning", "active", 6}, {"work", "active", 10}, {"routine", "active", 0}, {"work", "dormant", 0}} {
		id := i + 1
		if _, err := s.db.Exec(`INSERT INTO threads (id, subject, kind, status, last_seen_at) VALUES (?, ?, ?, ?, datetime('now', ?))`, id, fmt.Sprint(id), th.kind, th.status, fmt.Sprintf("+%d minutes", id)); err != nil {
			t.Fatal(err)
		}
		for n := range 10 {
			domain := "work"
			if n < th.personal {
				domain = "personal"
			}
			episode := id*100 + n
			if _, err := s.db.Exec(`INSERT INTO episodes (id, app, title, domain) VALUES (?, 'x', 'y', ?)`, episode, domain); err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec(`INSERT INTO episode_threads (episode_id, thread_id) VALUES (?, ?)`, episode, id); err != nil {
				t.Fatal(err)
			}
		}
	}
	got, err := s.WorkThreads(t.Context(), 2)
	if err != nil || len(got) != 2 || got[0].ID != 2 || got[1].ID != 1 {
		t.Fatalf("got %+v, %v; want threads 2 and 1", got, err)
	}
}
