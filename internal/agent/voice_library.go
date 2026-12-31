package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	"june/internal/config"
	"june/internal/util"
)

// voicesURL lists Google's voices. A variable only so a test can stand in for it.
var voicesURL = "https://generativelanguage.googleapis.com/v1beta/voices"

// voiceLibraryAge is how old the kept list gets before it is fetched again behind the answer.
const voiceLibraryAge = 7 * 24 * time.Hour

// LibraryVoice is one voice in Google's list, as the window and the gender lookup read it.
type LibraryVoice struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Language    string `json:"language"`
	Accent      string `json:"accent"`
	Gender      string `json:"gender"`
	Pitch       string `json:"pitch"`
	Description string `json:"description"`
}

// library is the kept list, when it was fetched, and the fetch under way if there is one.
var library struct {
	sync.Mutex
	voices  []LibraryVoice
	at      time.Time
	loading chan struct{}
	err     error
}

func libraryPath() string { return filepath.Join(config.DataDir(), "voice-library.json") }

// VoiceLibrary gives every voice in Google's library from memory or disk, fetching it when none is kept and refreshing an old one in the background. Input: a context that bounds only the wait, and the API key. Output: the voices, or why there are none.
func VoiceLibrary(ctx context.Context, apiKey string) ([]LibraryVoice, error) {
	library.Lock()
	if library.voices == nil {
		// A file that will not decode, or holds nothing, counts as none.
		var kept []LibraryVoice
		if data, err := os.ReadFile(libraryPath()); err == nil && json.Unmarshal(data, &kept) == nil && len(kept) > 0 {
			library.voices = kept
			if info, err := os.Stat(libraryPath()); err == nil {
				library.at = info.ModTime()
			}
		}
	}
	if apiKey != "" && library.loading == nil && (library.voices == nil || time.Since(library.at) > voiceLibraryAge) {
		library.loading = make(chan struct{})
		go fetchLibrary(voicesURL, apiKey, libraryPath(), library.loading)
	}
	voices, loading := library.voices, library.loading
	library.Unlock()
	if voices != nil {
		return voices, nil
	}
	if apiKey == "" {
		return nil, ErrNoGeminiKey
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-loading:
	}
	library.Lock()
	defer library.Unlock()
	return library.voices, library.err
}

// fetchLibrary reads every page of the list and keeps it in memory and on disk. It outlives the request that started it.
func fetchLibrary(address, apiKey, path string, done chan struct{}) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	voices, err := listVoices(ctx, address, apiKey)
	library.Lock()
	defer library.Unlock()
	defer close(done)
	library.loading, library.err = nil, err
	if err != nil {
		slog.Warn("voice: could not fetch the list of voices", "error", err)
		return
	}
	library.voices, library.at = voices, time.Now()
	data, err := json.Marshal(voices)
	if err == nil {
		if err = util.MkdirPrivate(filepath.Dir(path)); err == nil {
			// Renamed into place, so a daemon stopped mid-write leaves no half list.
			if err = os.WriteFile(path+".tmp", data, 0o600); err == nil {
				err = os.Rename(path+".tmp", path)
			}
		}
	}
	if err != nil {
		slog.Warn("voice: could not keep the list of voices", "error", err)
	}
}

func listVoices(ctx context.Context, address, apiKey string) ([]LibraryVoice, error) {
	var voices []LibraryVoice
	query := url.Values{"type": {"prebuilt"}, "page_size": {"1000"}}
	// A list that never ends is cut off.
	for range 20 {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, address+"?"+query.Encode(), nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("x-goog-api-key", apiKey)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return nil, err
		}
		var page struct {
			Voices []struct {
				ID, Gender, Pitch, Accent, Description string
				DisplayName                            string `json:"display_name"`
				LanguageCode                           string `json:"language_code"`
			}
			Next string `json:"next_page_token"`
		}
		err = json.NewDecoder(resp.Body).Decode(&page)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("the list of voices answered %s", resp.Status)
		}
		if err != nil {
			return nil, err
		}
		for _, v := range page.Voices {
			voices = append(voices, LibraryVoice{v.ID, v.DisplayName, v.LanguageCode, v.Accent, v.Gender, v.Pitch, v.Description})
		}
		if page.Next == "" {
			break
		}
		query.Set("page_token", page.Next)
	}
	if len(voices) == 0 {
		return nil, fmt.Errorf("the list of voices came back empty")
	}
	return voices, nil
}
