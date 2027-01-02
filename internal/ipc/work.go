package ipc

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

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

// WorkOpen handles POST /work/{id}/open: it opens that session in the owner's terminal and answers 204, 409 with the reason when the session is already open there, and 404 for an id that is no session June has read.
func WorkOpen(svc *work.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch err := svc.Open(r.Context(), r.PathValue("id")); {
		case errors.Is(err, work.ErrOpen):
			http.Error(w, err.Error(), http.StatusConflict)
		case errors.Is(err, work.ErrNoSession):
			http.Error(w, err.Error(), http.StatusNotFound)
		case err != nil:
			fail(w, err, http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}
}

// WorkRecent handles GET /work/{id}/recent with {"says","turns"}: what a window shows when a session could not be opened (see work.Service.Recent).
func WorkRecent(svc *work.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		says, turns := svc.Recent(r.PathValue("id"))
		util.WriteJSON(w, map[string]string{"says": says, "turns": turns})
	}
}

// WorkSay handles POST /work/{id}/say with {"text","question"}, the owner's own words and the question they answer: it types them into that session and answers 204, or 409 with the reason when nothing was sent. Any other error means June cannot tell whether they arrived.
func WorkSay(svc *work.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Text     string `json:"text"`
			Question string `json:"question"`
		}
		if !DecodeJSON(w, r, &req) {
			return
		}
		// A caller that leaves must not cut the typing short.
		answered(w, svc.Say(context.WithoutCancel(r.Context()), r.PathValue("id"), req.Text, req.Question))
	}
}

// WorkAllow handles POST /work/{id}/allow with {"question"}, what the owner saw the session was refused: June continues it with their yes to exactly that, for one turn, and answers as WorkSay does.
func WorkAllow(svc *work.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Question string `json:"question"`
		}
		if !DecodeJSON(w, r, &req) {
			return
		}
		answered(w, svc.Allow(context.WithoutCancel(r.Context()), r.PathValue("id"), req.Question))
	}
}

// answered writes how giving a session the owner's answer went.
func answered(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, work.ErrSay):
		http.Error(w, err.Error(), http.StatusConflict)
	case err != nil:
		fail(w, err, http.StatusInternalServerError)
	default:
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
	s.Publish(Event{Type: "work", Text: h.String(), Detail: string(detail)})
}

// WorkGoalName handles POST /work/goals/{id}/name with {"name": string}, the owner's own name for a goal, or "" to let June name it again, and answers 204, or 404 for a goal the page does not have.
func WorkGoalName(svc *work.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Name string `json:"name"`
		}
		if !DecodeJSON(w, r, &req) {
			return
		}
		switch err := svc.NameGoal(r.PathValue("id"), req.Name); {
		case errors.Is(err, work.ErrNoGoal):
			http.Error(w, err.Error(), http.StatusNotFound)
		case err != nil:
			fail(w, err, http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}
}

// WorkStep handles POST /work/{id}/step with an optional {"label": string, "told": string}, the step's label as the owner saw it and, for a step whose result is a note that asked them for something, what they say about it, which runs it again and is refused with 422 when it holds a secret value: June takes the step the page names for that item. It answers 202 once the step is started, 409 when it is running, already done or no longer the step with that label, or a session's window could not be raised, and 404 when the page names no step for the item.
func WorkStep(svc *work.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Label string `json:"label"`
			// Told is what the owner says about a step whose result asked them for something; with it the step runs again.
			Told string `json:"told"`
		}
		// A press with no body is taken as it is.
		_ = json.NewDecoder(r.Body).Decode(&req)
		take := func() error { return svc.Take(r.Context(), r.PathValue("id"), req.Label, nil) }
		if strings.TrimSpace(req.Told) != "" {
			take = func() error { return svc.Tell(r.Context(), r.PathValue("id"), req.Told, nil) }
		}
		switch err := take(); {
		case err == nil:
			w.WriteHeader(http.StatusAccepted)
		case errors.Is(err, work.ErrSecret):
			http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		case errors.Is(err, work.ErrNoStep):
			http.Error(w, err.Error(), http.StatusNotFound)
		case errors.Is(err, work.ErrStepTaken), errors.Is(err, work.ErrOpen):
			http.Error(w, err.Error(), http.StatusConflict)
		default:
			fail(w, err, http.StatusInternalServerError)
		}
	}
}
