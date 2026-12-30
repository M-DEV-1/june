package config

import "testing"

func TestSessionVoice(t *testing.T) {
	for _, c := range []struct{ name, model, voice, language string }{
		{"sulafat", Live1Model, "Sulafat", ""},
		{"EN-GB-Narrator-2", Live1Model, "en-gb-narrator-2", "en-GB"},
		{"en-us-robin", Live4Model, "en-us-robin", "en-US"},
		{"en-gb-narrator-2", Live31Model, DefaultVoice, ""},
		{"", Live1Model, DefaultVoice, ""},
		{"Nobody", Live1Model, DefaultVoice, ""},
		{"en-gb-../../x", Live1Model, DefaultVoice, ""},
	} {
		if voice, language := SessionVoice(c.name, c.model); voice != c.voice || language != c.language {
			t.Errorf("SessionVoice(%q, %q) = %q, %q", c.name, c.model, voice, language)
		}
	}
}
