package memory

import (
	"strings"
	"testing"
)

// NormalizeFull drops braille chrome and the U+FFFC that AT-SPI reports for every image, and keeps the real text to its end.
func TestNormalizeFull_StripsChromeAndKeepsTheRest(t *testing.T) {
	raw := strings.Repeat("⣿⣿⣿⣿⣿⣿⣿⣿\n", 40) + strings.Repeat("a real sentence about the work. \n", 200) + "Actually editing \uFFFC hybrid search in the editor.\n"
	got := NormalizeFull("Code", "main.go", raw).Content
	if strings.ContainsAny(got, "⣿\uFFFC\n") {
		t.Errorf("chrome or line breaks leaked into the content: %q", got)
	}
	if !strings.HasSuffix(got, "in the editor.") || strings.Count(got, "real sentence") != 200 {
		t.Errorf("lost real text, %d characters left", len(got))
	}
}

func TestOpeningAndClosing_CutAtTheWordLimit(t *testing.T) {
	for _, words := range []int{0, 1, openingWords, openingWords + 1, 5 * openingWords} {
		got := Opening(strings.Repeat("é\n ", words))
		if n := CountWords(got); n != min(words, openingWords) {
			t.Errorf("%d words became %d", words, n)
		}
		if got := Closing(strings.Repeat("é\n ", words) + "last"); CountWords(got) != min(words+1, openingWords) || !strings.HasSuffix(got, "last") {
			t.Errorf("the end of %d words became %q", words+1, got)
		}
	}
}

// TestNormalizeFull_KeepsALongTextWhole checks that a long terminal text that ends in a short paragraph keeps all that came before the paragraph.
func TestNormalizeFull_KeepsALongTextWhole(t *testing.T) {
	log := strings.TrimSpace(strings.Repeat("the worker handled one more request from the queue\n", 200))
	last := "The build is done and every test passed, so the branch can be merged today."
	if got, want := NormalizeFull("Terminal", "zsh", log+"\n\n"+last).Content, strings.ReplaceAll(log, "\n", " ")+" "+last; got != want {
		t.Errorf("kept %d of %d characters", len(got), len(want))
	}
}
