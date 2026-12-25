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

func TestOpening_CutsAfterTheWordLimit(t *testing.T) {
	for _, words := range []int{0, 1, openingWords, openingWords + 1, 5 * openingWords} {
		got := Opening(strings.Repeat("é\n ", words))
		if n := wordCount(got); n != min(words, openingWords) {
			t.Errorf("%d words became %d", words, n)
		}
	}
}
