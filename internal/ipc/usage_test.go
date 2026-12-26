package ipc

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"june/internal/db/dbtest"
)

// fakeLedger stands in for the store's token ledger: it answers with whatever rows a test seeded, and can be made to fail.
type fakeLedger struct {
	totals []TokenTotal
	recent []TokenUse
	days   []TokenDay
	err    error
}

func (f *fakeLedger) TokenTotalsSince(_ context.Context, since time.Time) ([]TokenTotal, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.totals, nil
}

func (f *fakeLedger) TokenPurposesSince(context.Context, time.Time) ([]TokenTotal, error) {
	return f.totals, f.err
}

func (f *fakeLedger) TokenUseRecent(_ context.Context, limit int) ([]TokenUse, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.recent, nil
}

func (f *fakeLedger) TokenDaysBack(_ context.Context, days int) ([]TokenDay, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.days, nil
}

// usageServer wires the /usage handler behind a real HTTP server under the same path cmd/daemon.go gives it.
func usageServer(t *testing.T, ledger TokenLedger) *httptest.Server {
	t.Helper()
	return usageServerWith(t, ledger, nil, 0)
}

// usageServerWith is usageServer with a daily-token-budget lookup and the Exa monthly request ceiling wired in. A nil lookup and a zero ceiling behave exactly like usageServer.
func usageServerWith(t *testing.T, ledger TokenLedger, budgetFor func(provider string) int, exaMonthlyRequests int) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/usage", Usage(ledger, budgetFor, exaMonthlyRequests))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// TestUsage is one table over GET /usage's response, one row per property: provider and model aggregation and sort order, the day-bar series (zero-filled, oldest first), the recent-calls log's time format and question truncation, the today-only budget fraction, empty-store lists coming back as [] rather than null, a broken ledger reported as a 500 rather than read as "nothing spent", the Exa monthly bar, and the day keys against the real store.
func TestUsage(t *testing.T) {
	cases := []struct {
		name string
		run  func(t *testing.T)
	}{
		{"totals per provider and model, biggest spender first", func(t *testing.T) {
			ledger := &fakeLedger{totals: []TokenTotal{
				{Provider: "gemini", Model: "gemini-3-pro", Calls: 2, InputTokens: 1000, OutputTokens: 200, TotalTokens: 1200},
				{Provider: "gemini", Model: "gemini-3-flash", Calls: 5, InputTokens: 300, OutputTokens: 100, TotalTokens: 400},
				{Provider: "anthropic", Model: "claude-opus-5", Calls: 1, InputTokens: 8000, OutputTokens: 900, TotalTokens: 8900},
			}}
			srv := usageServer(t, ledger)

			var view UsageView
			getUsage(t, srv, &view)

			if len(view.Today.Providers) != 2 {
				t.Fatalf("today providers = %+v, want one row per provider", view.Today.Providers)
			}
			// Biggest spender first, so the row that costs the most is the one at the top.
			first := view.Today.Providers[0]
			if first.Provider != "anthropic" || first.Calls != 1 || first.InputTokens != 8000 || first.OutputTokens != 900 || first.TotalTokens != 8900 {
				t.Errorf("first provider row = %+v, want anthropic's own totals first", first)
			}
			second := view.Today.Providers[1]
			if second.Provider != "gemini" || second.Calls != 7 || second.InputTokens != 1300 || second.OutputTokens != 300 || second.TotalTokens != 1600 {
				t.Errorf("second provider row = %+v, want gemini's two models added up", second)
			}
			if len(view.Today.Models) != 3 || view.Today.Models[0].Model != "claude-opus-5" {
				t.Errorf("today models = %+v, want one row per model, biggest first", view.Today.Models)
			}
			if view.Today.Models[0].Provider != "anthropic" {
				t.Errorf("model row = %+v, want the provider it belongs to named on it", view.Today.Models[0])
			}
			if len(view.Week.Providers) != 2 {
				t.Errorf("week providers = %+v, want the same shape as today", view.Week.Providers)
			}
		}},
		{"day series is seven columns, oldest first, zero-filled", func(t *testing.T) {
			today := time.Now().Format("2006-01-02")
			yesterday := time.Now().AddDate(0, 0, -1).Format("2006-01-02")
			ledger := &fakeLedger{days: []TokenDay{
				{Day: today, Provider: "gemini", TotalTokens: 400, Calls: 2},
				{Day: today, Provider: "anthropic", TotalTokens: 600, Calls: 1},
				{Day: yesterday, Provider: "gemini", TotalTokens: 50, Calls: 1},
			}}
			srv := usageServer(t, ledger)

			var view UsageView
			getUsage(t, srv, &view)

			if len(view.Days) != usageDays {
				t.Fatalf("days = %+v, want %d columns", view.Days, usageDays)
			}
			if view.Days[0].Day >= view.Days[len(view.Days)-1].Day {
				t.Errorf("days run %s to %s, want oldest first", view.Days[0].Day, view.Days[len(view.Days)-1].Day)
			}
			last := view.Days[len(view.Days)-1]
			if last.Day != today || last.TotalTokens != 1000 || last.Calls != 3 {
				t.Errorf("today's column = %+v, want both providers added together", last)
			}
			if view.Days[len(view.Days)-2].TotalTokens != 50 {
				t.Errorf("yesterday's column = %+v, want the one row it had", view.Days[len(view.Days)-2])
			}
			if view.Days[0].TotalTokens != 0 || view.Days[0].Calls != 0 {
				t.Errorf("a day with nothing spent = %+v, want a zero column rather than a missing one", view.Days[0])
			}
		}},
		{"recent calls are the log", func(t *testing.T) {
			at := time.Date(2026, 9, 4, 15, 12, 0, 0, time.Local)
			long := "why did the reconciliation job run twice last night and which of the two writes won, and what did that do to the September numbers"
			ledger := &fakeLedger{recent: []TokenUse{
				{ID: 7, Provider: "gemini", Model: "gemini-3-flash", Channel: "ask", InputTokens: 900, OutputTokens: 120, TotalTokens: 1020, DurationMS: 2400, Question: long, At: at},
			}}
			srv := usageServer(t, ledger)

			var view UsageView
			getUsage(t, srv, &view)

			if len(view.Recent) != 1 {
				t.Fatalf("recent = %+v, want the one call the ledger holds", view.Recent)
			}
			call := view.Recent[0]
			if call.ID != 7 || call.Provider != "gemini" || call.Model != "gemini-3-flash" || call.Channel != "ask" {
				t.Errorf("call = %+v, want the ledger's own row", call)
			}
			if call.InputTokens != 900 || call.OutputTokens != 120 || call.TotalTokens != 1020 || call.DurationMS != 2400 {
				t.Errorf("call numbers = %+v, want the ledger's counts and duration", call)
			}
			if call.When != at.Format(time.RFC3339) {
				t.Errorf("when = %q, want RFC3339", call.When)
			}
			if len([]rune(call.Question)) != usageQuestionCap {
				t.Errorf("question is %d runes, want the opening %d of it", len([]rune(call.Question)), usageQuestionCap)
			}
		}},
		{"budget_used_fraction is today-only, zero with no budget", func(t *testing.T) {
			ledger := &fakeLedger{totals: []TokenTotal{
				{Provider: "codex", Model: "gpt-5.5", Calls: 2, InputTokens: 400000, OutputTokens: 0, TotalTokens: 400000},
				{Provider: "gemini", Model: "gemini-3-flash", Calls: 1, InputTokens: 1000, OutputTokens: 0, TotalTokens: 1000},
			}}
			budgetFor := func(provider string) int {
				if provider == "codex" {
					return 500000
				}
				return 0
			}
			srv := usageServerWith(t, ledger, budgetFor, 0)

			var view UsageView
			getUsage(t, srv, &view)

			var codex, gemini ProviderTotal
			for _, p := range view.Today.Providers {
				switch p.Provider {
				case "codex":
					codex = p
				case "gemini":
					gemini = p
				}
			}
			if got, want := codex.BudgetUsedFraction, 0.8; got != want {
				t.Errorf("codex budget_used_fraction = %v, want %v (400000/500000)", got, want)
			}
			if gemini.BudgetUsedFraction != 0 {
				t.Errorf("gemini budget_used_fraction = %v, want 0: it has no budget set", gemini.BudgetUsedFraction)
			}
			for _, p := range view.Week.Providers {
				if p.BudgetUsedFraction != 0 {
					t.Errorf("week provider %+v carries a budget_used_fraction; it must only ever be set on Today", p)
				}
			}
		}},
		{"an empty ledger is empty lists, not null", func(t *testing.T) {
			srv := usageServer(t, &fakeLedger{})

			body := getUsageRaw(t, srv)
			for _, want := range []string{`"providers":[]`, `"models":[]`, `"recent":[]`} {
				if !strings.Contains(body, want) {
					t.Errorf("empty usage body = %s, want it to carry %s", body, want)
				}
			}
			var view UsageView
			if err := json.Unmarshal([]byte(body), &view); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if len(view.Days) != usageDays {
				t.Errorf("days = %+v, want a zero column per day even with nothing spent", view.Days)
			}
		}},
		{"a ledger failure is a 500", func(t *testing.T) {
			srv := usageServer(t, &fakeLedger{err: errors.New("database is locked")})

			resp, err := http.Get(srv.URL + "/usage")
			if err != nil {
				t.Fatalf("GET /usage: %v", err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusInternalServerError {
				t.Errorf("GET /usage with a broken ledger = %d, want 500", resp.StatusCode)
			}
		}},
		{"exa's monthly call count shows with no bar when the ceiling is unknown", func(t *testing.T) {
			ledger := &fakeLedger{totals: []TokenTotal{{Provider: "exa", Model: "search", Calls: 12}}}
			srv := usageServerWith(t, ledger, nil, 0)

			var view UsageView
			getUsage(t, srv, &view)

			exa, ok := view.Limits["exa"]
			if !ok || len(exa.Limits) != 1 {
				t.Fatalf("limits = %+v, want an exa row built from the ledger's call count", view.Limits)
			}
			if exa.Limits[0].UsedFraction != 0 {
				t.Errorf("exa used_fraction = %v, want 0 (no ceiling configured, so no bar)", exa.Limits[0].UsedFraction)
			}
			if !strings.Contains(exa.Limits[0].Source, "12") {
				t.Errorf("exa source = %q, want it to name the call count (12) even with no bar to draw", exa.Limits[0].Source)
			}
		}},
		{"exa's used_fraction is calls this month divided by the configured ceiling", func(t *testing.T) {
			ledger := &fakeLedger{totals: []TokenTotal{{Provider: "exa", Model: "search", Calls: 250}}}
			srv := usageServerWith(t, ledger, nil, 1000)

			var view UsageView
			getUsage(t, srv, &view)

			exa, ok := view.Limits["exa"]
			if !ok || len(exa.Limits) != 1 {
				t.Fatalf("limits = %+v, want an exa row", view.Limits)
			}
			if want := 0.25; exa.Limits[0].UsedFraction != want {
				t.Errorf("exa used_fraction = %v, want %v (250/1000)", exa.Limits[0].UsedFraction, want)
			}
		}},
		{"against the real store, the day keys the ledger groups by match the ones the bar series fills in", func(t *testing.T) {
			store := dbtest.Open(t)
			ctx := context.Background()
			for _, use := range []TokenUse{
				{Provider: "claude", Model: "sonnet", Channel: "text", InputTokens: 1200, OutputTokens: 80, TotalTokens: 1280, DurationMS: 3100, Question: "what did the review land on", At: time.Now()},
				{Provider: "gemini", Model: "gemini-3.6-flash", Channel: "voice", InputTokens: 400, OutputTokens: 60, TotalTokens: 460, DurationMS: 700, Question: "read the last capture", At: time.Now()},
			} {
				if _, err := store.AddTokenUse(ctx, use); err != nil {
					t.Fatalf("AddTokenUse: %v", err)
				}
			}

			srv := usageServer(t, store)
			var view UsageView
			getUsage(t, srv, &view)

			if len(view.Today.Providers) != 2 || view.Today.Providers[0].Provider != "claude" || view.Today.Providers[0].TotalTokens != 1280 {
				t.Errorf("today = %+v, want both providers with claude's 1280 first", view.Today.Providers)
			}
			if len(view.Recent) != 2 || view.Recent[0].Question == "" {
				t.Errorf("recent = %+v, want both calls with their questions", view.Recent)
			}
			today := view.Days[len(view.Days)-1]
			if today.Day != time.Now().Format("2006-01-02") || today.TotalTokens != 1740 || today.Calls != 2 {
				t.Errorf("today's column = %+v, want both calls counted on today's own day", today)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, tc.run)
	}
}

// getUsage performs GET /usage against the test server and decodes the body, failing the test on any status other than 200.
func getUsage(t *testing.T, srv *httptest.Server, out *UsageView) {
	t.Helper()
	if err := json.Unmarshal([]byte(getUsageRaw(t, srv)), out); err != nil {
		t.Fatalf("GET /usage: decode: %v", err)
	}
}

// getUsageRaw performs GET /usage and returns the body as it came, so a test can look at the JSON itself rather than at what decoding made of it.
func getUsageRaw(t *testing.T, srv *httptest.Server) string {
	t.Helper()
	resp, err := http.Get(srv.URL + "/usage")
	if err != nil {
		t.Fatalf("GET /usage: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /usage: status = %d, want 200", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("GET /usage: read: %v", err)
	}
	return string(body)
}
