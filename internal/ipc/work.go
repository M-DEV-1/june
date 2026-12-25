package ipc

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"june/internal/util"
	"june/internal/work"
)

// Work handles GET /work?days=N and answers the work list.
func Work(svc *work.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		days, err := strconv.Atoi(r.URL.Query().Get("days"))
		if err != nil || days <= 0 {
			days = work.DefaultDays
		}
		// The scan is not tied to the request, so a caller that leaves does not cut it short.
		svc.Refresh(context.WithoutCancel(r.Context()))
		list, err := svc.List(r.Context(), days)
		if err != nil {
			fail(w, err, http.StatusInternalServerError)
			return
		}
		util.WriteJSON(w, list)
	}
}

// WorkMark handles POST /work/{id}/mark with {"mark":"done"|"hidden"|""} and answers 204.
func WorkMark(svc *work.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Mark string `json:"mark"`
		}
		if !DecodeJSON(w, r, &req) {
			return
		}
		if req.Mark != work.MarkDone && req.Mark != work.MarkHidden && req.Mark != "" {
			http.Error(w, "mark must be done, hidden or empty", http.StatusBadRequest)
			return
		}
		if err := svc.Mark(r.Context(), r.PathValue("id"), req.Mark); err != nil {
			fail(w, err, http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// WorkChanged sends the "work" event carrying the headline and whether it is worth a ping.
func (s *Server) WorkChanged(h work.Headline, ping bool) {
	detail, err := json.Marshal(struct {
		work.Headline
		Ping bool `json:"ping"`
	}{h, ping})
	if err != nil {
		return
	}
	s.Publish(Event{Type: "work", Text: fmt.Sprintf("%d need you, %d in progress, %d done, %d not started", h.NeedsYou, h.InProgress, h.Done, h.NotStarted), Detail: string(detail)})
}
