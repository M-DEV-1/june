package agent

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// voicesURL lists Google's voices. A variable only so a test can stand in for it.
var voicesURL = "https://generativelanguage.googleapis.com/v1beta/voices"

// voiceGenderWait is the longest a call waits to learn how its voice sounds.
const voiceGenderWait = 1500 * time.Millisecond

// voiceGenders keeps each voice's gender once it was looked up.
var voiceGenders sync.Map

// voiceGender starts looking up whether a voice sounds female or male, which a language such as Hindi has to know. Input: the API key, and the voice and language from config.SessionVoice. Output: a function that waits for the answer, "" when there is none in time.
func voiceGender(ctx context.Context, apiKey, voice, language string) func() string {
	if g, ok := voiceGenders.Load(voice); ok {
		return func() string { return g.(string) }
	}
	ctx, cancel := context.WithTimeout(ctx, voiceGenderWait)
	found := make(chan string, 1)
	go func() {
		defer cancel()
		// The thirty studio voices are listed under US English.
		query := url.Values{"language_code": {cmp.Or(language, "en-US")}, "type": {"prebuilt"}, "page_size": {"1000"}}
		gender, err := listedGender(ctx, voicesURL+"?"+query.Encode(), apiKey, voice)
		if err != nil {
			slog.Warn("voice: its gender is not known", "voice", voice, "error", err)
		} else {
			voiceGenders.Store(voice, gender)
		}
		found <- gender
	}()
	return func() string { return <-found }
}

// listedGender finds one voice in a list of voices. Output: its gender, or "" when it is not in the list.
func listedGender(ctx context.Context, address, apiKey, voice string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("x-goog-api-key", apiKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("the list of voices answered %s", resp.Status)
	}
	var list struct {
		Voices []struct{ ID, Gender string }
	}
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		return "", err
	}
	for _, v := range list.Voices {
		if strings.EqualFold(v.ID, voice) {
			return v.Gender, nil
		}
	}
	return "", nil
}

// voiceLine tells June how her voice sounds, for languages that mark who is speaking. Input: the gender from voiceGender. Output: "" for one that marks nothing.
func voiceLine(gender string) string {
	if gender != "female" && gender != "male" {
		return ""
	}
	return "\nYour voice sounds " + gender + ". In a language whose grammar marks the speaker, such as Hindi, use the " + gender + " forms for yourself."
}
