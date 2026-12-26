//go:build !windows

package pulls

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// An approval is "took" and a review whose pull request closed unapproved "ignored", each once by repository; a repository Less names is not reviewed, others are, and approving does not ask Less.
func TestReviewsAreRecordedAndLessLeavesARepositoryOut(t *testing.T) {
	h := start(t)
	var got []string
	h.Press = func(kind, key, press string) { got = append(got, kind+"|"+key+"|"+press) }
	h.Less = func(kind, key string) bool { return kind == "review" && key == "acme/web" }
	h.PerDay = func() int { return 10 }
	other := strings.ReplaceAll(pr(3, "ines", false, time.Hour), "acme/api", "acme/web")
	h.write("asked", "["+pr(1, "ines", false, time.Hour)+","+pr(2, "ines", false, 2*time.Hour)+","+other+"]")
	for n := 1; n <= 3; n++ {
		h.shows(n, "OPEN", "a", "")
	}
	h.Look(t.Context())
	if !slices.Equal(h.reviewed, []string{"1", "2"}) {
		t.Fatalf("reviewed %q", h.reviewed)
	}
	h.Less = func(string, string) bool { return true }
	one, _ := h.Store.At("https://github.com/acme/api/pull/1")
	if err := h.Approve(t.Context(), one.ID); err != nil {
		t.Fatal(err)
	}
	h.write("asked", "[]")
	h.shows(2, "MERGED", "a", "")
	h.Store.change(func(st *state) { st.Records[0].At = time.Now().Add(-unused) })
	h.Look(t.Context())
	h.Look(t.Context())
	if want := []string{"review|acme/api|took", "review|acme/api|ignored"}; !slices.Equal(got, want) {
		t.Errorf("recorded %q, want %q", got, want)
	}
}
