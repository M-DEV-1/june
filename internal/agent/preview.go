package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"june/internal/config"

	"google.golang.org/genai"
)

// previewPhrase is spoken back for every /voice preview -- short and fixed, so each preview stays cheap and the user hears the same line regardless of which voice they're trying.
// It deliberately claims no identity. Measured against the TTS model on 2026-09-07: "Hi, I'm June. This is how I sound." and "Hi, I am June. This is how I sound." both came back with no candidates and promptFeedback.blockReason PROHIBITED_CONTENT, while this line alone returned audio -- a synthetic voice introducing itself by name reads to the filter as impersonation. Keep any future wording free of "I am <name>".
const previewPhrase = "This is how I sound."

// SpeakPreview synthesizes the preview line in one voice and hands the audio to play. It takes no Agent, so the daemon's /voices/preview route can speak a voice with nothing but a key and a speaker, outside any live session.
// Input: a context, the Gemini API key, the voice in any casing, and what to do with each chunk of audio. Output: an error for a name that is not a Gemini voice, ErrNoGeminiKey when the voice is not kept and there is no key, a failed call, a failed playback, or a response carrying no audio at all.
//
// Gemini TTS returns 24kHz mono 16-bit PCM (see config.TTSModel), the same format audio.Speaker already expects from the Live API, so the bytes play as-is with no conversion.
func SpeakPreview(ctx context.Context, apiKey, voiceName string, play func([]byte) error) error {
	canonical, ok := config.NormalizeVoice(voiceName)
	if !ok {
		return fmt.Errorf("unknown voice: %q", voiceName)
	}

	// A voice sounds the same every time it says the same line, so it is synthesised once and kept. This is not an optimisation: the TTS model's free tier allows ten requests a day for the whole project (measured 2026-09-07 against gemini-3.1-flash-tts, quotaValue 10), and a picker full of voices would spend the day's allowance in a minute of listening. Cached, each voice costs one call once and nothing afterwards.
	if pcm, err := os.ReadFile(previewPath(canonical)); err == nil && len(pcm) > 0 {
		return play(pcm)
	}
	// Without a key the call went on to genai.NewClient, whose refusal prints its whole ClientConfig as a Go struct, and that dump was what the Settings toast showed.
	if strings.TrimSpace(apiKey) == "" {
		return ErrNoGeminiKey
	}

	// Google's documentation does not say the TTS model takes library voices, so those speak the line through a short Live session.
	if _, language := config.SessionVoice(canonical, config.Live4Model); language != "" {
		return speakLivePreview(ctx, apiKey, canonical, play)
	}

	client, err := genai.NewClient(ctx, &genai.ClientConfig{
		APIKey:  apiKey,
		Backend: genai.BackendGeminiAPI,
	})
	if err != nil {
		// The client's refusal can print its whole ClientConfig as a Go struct, so it goes to the log and the window gets the sentence.
		slog.Warn("voice preview: could not start the Gemini client", "error", err)
		return errors.New("could not start the Gemini client, so the voice cannot be previewed; the reason is in the log")
	}

	resp, err := client.Models.GenerateContent(ctx, config.TTSModel, genai.Text(previewPhrase), &genai.GenerateContentConfig{
		ResponseModalities: []string{string(genai.ModalityAudio)},
		SpeechConfig: &genai.SpeechConfig{
			VoiceConfig: &genai.VoiceConfig{
				PrebuiltVoiceConfig: &genai.PrebuiltVoiceConfig{
					VoiceName: canonical,
				},
			},
		},
	})
	if err != nil {
		if quotaSpent(err) {
			return fmt.Errorf("no voice previews left today: the free tier allows ten a day for the whole project, and they are kept once played so each voice costs one call ever")
		}
		slog.Warn("voice preview request failed", "voice", canonical, "error", err)
		return fmt.Errorf("voice preview request failed: %s", previewRefusal(err))
	}

	var played bool
	for _, cand := range resp.Candidates {
		if cand.Content == nil {
			continue
		}
		for _, part := range cand.Content.Parts {
			if part.InlineData == nil || len(part.InlineData.Data) == 0 {
				continue
			}
			savePreview(canonical, part.InlineData.Data)
			if err := play(part.InlineData.Data); err != nil {
				return fmt.Errorf("failed to play voice preview: %w", err)
			}
			played = true
		}
	}
	if !played {
		return fmt.Errorf("voice preview for %q: %s", canonical, noAudioReason(resp))
	}

	slog.Debug("played voice preview", "voice", canonical)
	return nil
}

// speakLivePreview speaks the preview line in a library voice through one Live turn and keeps the audio. Input: a context, the API key, the voice id and what to play it with. Output: an error when no audio came back or it could not be played.
func speakLivePreview(ctx context.Context, apiKey, voice string, play func([]byte) error) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	model := config.VoiceModel()
	if !config.SpeaksLibrary(model) {
		model = config.Live4Model
	}
	_, language := config.SessionVoice(voice, model)
	failed := func(err error) error {
		slog.Warn("voice preview through Live failed", "voice", voice, "model", model, "error", err)
		return errors.New("Gemini could not speak that voice; the reason is in the log")
	}
	client, err := genai.NewClient(ctx, &genai.ClientConfig{APIKey: apiKey, Backend: genai.BackendGeminiAPI, HTTPOptions: genai.HTTPOptions{APIVersion: "v1alpha"}})
	if err != nil {
		return failed(err)
	}
	session, err := client.Live.Connect(ctx, model, &genai.LiveConnectConfig{
		ResponseModalities:       []genai.Modality{genai.ModalityAudio},
		OutputAudioTranscription: &genai.AudioTranscriptionConfig{},
		SpeechConfig: &genai.SpeechConfig{
			LanguageCode: language,
			VoiceConfig:  &genai.VoiceConfig{PrebuiltVoiceConfig: &genai.PrebuiltVoiceConfig{VoiceName: voice}},
		},
	})
	if err != nil {
		return failed(err)
	}
	defer session.Close()
	// Receive does not watch ctx, so hanging up is what ends a turn that never does.
	defer context.AfterFunc(ctx, func() { session.Close() })()
	turn := genai.NewContentFromText("Say exactly this and nothing else: "+previewPhrase, genai.RoleUser)
	if err := session.SendClientContent(genai.LiveSendClientContentParameters{Turns: []*genai.Content{turn}}); err != nil {
		return failed(err)
	}
	var pcm []byte
	var said strings.Builder
	complete := false
	for {
		msg, err := session.Receive()
		if err != nil {
			if len(pcm) == 0 {
				return failed(err)
			}
			break
		}
		c := msg.ServerContent
		if c == nil {
			continue
		}
		if c.OutputTranscription != nil {
			said.WriteString(c.OutputTranscription.Text)
		}
		if c.ModelTurn != nil {
			for _, part := range c.ModelTurn.Parts {
				if part.InlineData != nil {
					pcm = append(pcm, part.InlineData.Data...)
				}
			}
		}
		if c.TurnComplete {
			complete = !c.Interrupted
			break
		}
	}
	if len(pcm) == 0 {
		return failed(errors.New("the model returned no audio"))
	}
	// Only a whole turn that said the line is kept, so a cut-off or chatty one is not heard for ever.
	if complete && saidTheLine(said.String()) {
		savePreview(voice, pcm)
	}
	if err := play(pcm); err != nil {
		return fmt.Errorf("failed to play voice preview: %w", err)
	}
	return nil
}

// saidTheLine reports whether a transcription holds the preview line, comparing letters only.
func saidTheLine(said string) bool {
	letters := func(s string) string {
		return strings.Map(func(r rune) rune {
			if unicode.IsLetter(r) {
				return unicode.ToLower(r)
			}
			return -1
		}, s)
	}
	return strings.Contains(letters(said), letters(previewPhrase))
}

// previewRefusal is the part of a failed TTS call the window can show. Input: the error GenerateContent returned. Output: Gemini's own message for an API error, cut to its first line — its Error() adds the status code and a Go dump of the details maps, which is what the Settings toast showed for a refused key; any other error's text unchanged.
func previewRefusal(err error) string {
	var apiErr genai.APIError
	if !errors.As(err, &apiErr) || strings.TrimSpace(apiErr.Message) == "" {
		return err.Error()
	}
	msg, _, _ := strings.Cut(strings.TrimSpace(apiErr.Message), "\n")
	// A proxy can answer with a page rather than JSON, which the SDK hands back whole as the message.
	if r := []rune(msg); len(r) > 200 {
		msg = string(r[:200]) + "…"
	}
	return "Gemini said: " + msg
}

// PreviewNeedsKey reports whether SpeakPreview would have to ask Gemini for this voice and has no key to ask with, so the daemon can refuse before it opens a speaker for a line that cannot be made. Input: the API key and the voice in any casing. Output: true only for a known voice with no kept preview and a blank key; an unknown name is false, since SpeakPreview reports that itself.
func PreviewNeedsKey(apiKey, voiceName string) bool {
	if strings.TrimSpace(apiKey) != "" {
		return false
	}
	canonical, ok := config.NormalizeVoice(voiceName)
	if !ok {
		return false
	}
	info, err := os.Stat(previewPath(canonical))
	return err != nil || info.Size() == 0
}

// noAudioReason says why a TTS response carried no audio, so a refusal is not reported as an empty answer. Input: the response, which may be nil. Output: the safety block reason when the prompt was refused, and a plain sentence otherwise.
// The two are indistinguishable in the response shape -- both are a response with no usable parts -- and reporting them the same way sent a blocked preview back to the window as "returned no audio", which reads as a bug in June rather than a refusal by the model.
func noAudioReason(resp *genai.GenerateContentResponse) string {
	if resp != nil && resp.PromptFeedback != nil && resp.PromptFeedback.BlockReason != "" {
		return fmt.Sprintf("the model refused the line it was given (%s)", resp.PromptFeedback.BlockReason)
	}
	return "the model returned no audio"
}

// previewDir is where the synthesised previews are kept, one file per voice, under the data directory beside everything else June stores.
func previewDir() string { return filepath.Join(config.DataDir(), "voice-previews") }

// previewPath is the file one voice's preview audio is kept in. Input: the canonical voice name. Output: the path. The name is a bare word or a library id of letters, digits and hyphens, so it is used as the filename directly.
func previewPath(voice string) string {
	return filepath.Join(previewDir(), strings.ToLower(voice)+".pcm")
}

// savePreview writes one voice's audio so the next preview of it costs no request. Input: the canonical voice name and the raw PCM. Output: none — a failure to write is logged and nothing else, since a preview that played is a success whether or not it could be kept.
func savePreview(voice string, pcm []byte) {
	if len(pcm) == 0 {
		return
	}
	if err := os.MkdirAll(previewDir(), 0o700); err != nil {
		slog.Debug("could not make the voice preview directory", "error", err)
		return
	}
	if err := os.WriteFile(previewPath(voice), pcm, 0o600); err != nil {
		slog.Debug("could not keep the voice preview", "voice", voice, "error", err)
	}
}

// quotaSpent reports whether err is the TTS model's daily allowance being spent rather than any other failure, so the window can say "no previews left today" instead of "could not play that voice".
func quotaSpent(err error) bool {
	if err == nil {
		return false
	}
	var apiErr genai.APIError
	if errors.As(err, &apiErr) && apiErr.Code == 429 {
		return true
	}
	return strings.Contains(err.Error(), "RESOURCE_EXHAUSTED") || strings.Contains(err.Error(), "exceeded your current quota")
}
