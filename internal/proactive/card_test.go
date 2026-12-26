package proactive

import (
	"context"
	"strconv"
	"testing"
	"time"

	"june/internal/config"
	"june/internal/db"
	"june/internal/db/dbtest"
	"june/internal/memory"
)

const cardMinutes = `# Meeting

Platform sync, 10:00

## Action items
- **Me** — send the latency table by Thursday
- **Me** — review Ravi's PR
- **Asha** — send you the staging keys
- **Ravi** — rotate the certificates for Asha
- **Owner unclear** — book the room for Monday
`

// fileCardMeeting files the minutes and their items the way the recorder does, with the task-notice watermark already seeded.
func fileCardMeeting(t *testing.T, store *db.Store) int64 {
	t.Helper()
	ctx := context.Background()
	if err := store.SetDiaryEntry(ctx, "", taskNoticeWatermarkKind, "0"); err != nil {
		t.Fatal(err)
	}
	id, err := store.LogNote(ctx, cardMinutes, "meeting")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddActionItems(ctx, memory.ParseMinutesActions(cardMinutes, memory.MinutesLabel(cardMinutes), time.Now())); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestAfterCallCard_OneNoticeForTheWholeCall(t *testing.T) {
	s, store, f := testScheduler(t)
	id := fileCardMeeting(t, store)

	if !PostCard(context.Background(), id, "Platform sync") {
		t.Fatal("no card posted")
	}
	s.maybeTaskNotices(context.Background())

	if f.count() != 1 {
		t.Fatalf("posted %d notices, want the card alone", f.count())
	}
	want := "You owe 2. Send the latency table by Thursday. Review Ravi's PR.\nPerhaps yours: Book the room for Monday.\nAsha owes you: Send you the staging keys."
	if got := f.sent[0]; got.title != "From the call: Platform sync" || got.body != want {
		t.Fatalf("card = %q / %q, want body %q", got.title, got.body, want)
	}
}

func TestAfterCallCard_NotMineWorksOnAFreshScheduler(t *testing.T) {
	ctx := context.Background()
	store := dbtest.Open(t)
	id := fileCardMeeting(t, store)
	fresh := New(store, nil, func(string, string) {}, config.ProactiveConfig{BriefHour: -1, CloseHour: -1})

	if err := fresh.Act(ctx, cardKind, strconv.FormatInt(id, 10), "", "", actionNotMine); err != nil {
		t.Fatal(err)
	}
	open, err := store.OpenActionItems(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(open) != 0 {
		t.Fatalf("still on the user's list: %v", open)
	}
}

// "Right" puts what was perhaps the user's on their list.
func TestAfterCallCard_RightClaimsTheUnclear(t *testing.T) {
	s, store, _ := testScheduler(t)
	id := fileCardMeeting(t, store)
	if err := s.Act(t.Context(), cardKind, strconv.FormatInt(id, 10), "", "", actionRight); err != nil {
		t.Fatal(err)
	}
	open, err := store.OpenActionItems(t.Context())
	if err != nil || len(open) != 3 {
		t.Fatalf("%d items on the user's list, want 3 (error %v)", len(open), err)
	}
}
