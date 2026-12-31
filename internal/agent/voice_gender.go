package agent

import (
	"context"
	"log/slog"
	"strings"
	"time"
)

// voiceGenderWait is the longest a call waits to learn how its voice sounds.
const voiceGenderWait = 1500 * time.Millisecond

// voiceGender starts looking up whether a voice sounds female or male, which a language such as Hindi has to know. Input: the API key and the voice from config.SessionVoice. Output: a function that waits for the answer, "" when there is none in time.
func voiceGender(ctx context.Context, apiKey, voice string) func() string {
	ctx, cancel := context.WithTimeout(ctx, voiceGenderWait)
	found := make(chan string, 1)
	go func() {
		defer cancel()
		voices, err := VoiceLibrary(ctx, apiKey)
		if err != nil {
			slog.Warn("voice: its gender is not known", "voice", voice, "error", err)
		}
		for _, v := range voices {
			if strings.EqualFold(v.ID, voice) {
				found <- v.Gender
				return
			}
		}
		found <- ""
	}()
	return func() string { return <-found }
}

// voiceLine tells June how her voice sounds, for languages that mark who is speaking. Input: the gender from voiceGender. Output: "" for one that marks nothing.
func voiceLine(gender string) string {
	if gender != "female" && gender != "male" {
		return ""
	}
	return "\nYour voice sounds " + gender + ". In a language whose grammar marks the speaker, such as Hindi, use the " + gender + " forms for yourself."
}
