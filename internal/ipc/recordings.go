// recordings.go serves what is kept of one recording beside its minutes: who said what, its sound a piece at a time, and another try at writing it up.
package ipc

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"june/internal/recorder"
	"june/internal/util"
)

// TranscriptLine is one turn on GET /recordings/{name}/transcript. AtS is the second it starts at, and Speaker the side as the recorder labels it, such as "me" or "call:S2".
type TranscriptLine struct {
	AtS     int    `json:"at_s"`
	Speaker string `json:"speaker"`
	Text    string `json:"text"`
}

// RecordingRoutes registers the routes about one recording. ctx is the daemon's own and bounds a write-up asked for here, which outlives the request. hasOutput says whether this computer has a sound output.
func RecordingRoutes(ctx context.Context, mux *http.ServeMux, auth func(http.HandlerFunc) http.HandlerFunc, rec *recorder.Recorder, hasOutput func() bool) {
	mux.HandleFunc("GET /recordings/{name}/transcript", auth(func(w http.ResponseWriter, r *http.Request) {
		lines, err := rec.Transcript(r.PathValue("name"))
		if err != nil {
			failRecording(w, err)
			return
		}
		out := make([]TranscriptLine, 0, len(lines))
		for _, l := range lines {
			out = append(out, TranscriptLine{AtS: int(l.At.Seconds()), Speaker: l.Speaker, Text: l.Text})
		}
		util.WriteJSON(w, map[string]any{"lines": out})
	}))
	// Answers a WAV of recorder.PieceLength from the second ?from names, shorter at the end of the recording and 204 past it. The first piece of a play is asked for with ?start=1, and gets 503 with the reason when nothing could be heard.
	mux.HandleFunc("GET /recordings/{name}/sound", auth(func(w http.ResponseWriter, r *http.Request) {
		from, err := strconv.ParseUint(r.URL.Query().Get("from"), 10, 24)
		if err != nil {
			http.Error(w, "from must be a second in the recording", http.StatusBadRequest)
			return
		}
		if r.URL.Query().Get("start") == "1" && !hasOutput() {
			http.Error(w, "This computer has no sound output, so nothing can be heard.", http.StatusServiceUnavailable)
			return
		}
		piece, err := rec.Sound(r.Context(), r.PathValue("name"), time.Duration(from)*time.Second)
		if errors.Is(err, io.EOF) {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if err != nil {
			failRecording(w, err)
			return
		}
		w.Header().Set("Content-Type", "audio/wav")
		if _, err := w.Write(piece); err != nil {
			slog.Debug("recordings: the window stopped reading a piece of sound", "error", err)
		}
	}))
	mux.HandleFunc("POST /recordings/{name}/retry", auth(func(w http.ResponseWriter, r *http.Request) {
		if err := rec.Retry(ctx, r.PathValue("name")); err != nil {
			failRecording(w, err)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	}))
}

// failRecording answers 404 for a recording that is not there, 409 for one that cannot be tried again, and 500 for the rest.
func failRecording(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, recorder.ErrNoRecording):
		http.Error(w, err.Error(), http.StatusNotFound)
	case errors.Is(err, recorder.ErrCannotRetry):
		http.Error(w, err.Error(), http.StatusConflict)
	default:
		fail(w, err, http.StatusInternalServerError)
	}
}
