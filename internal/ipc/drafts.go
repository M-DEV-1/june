package ipc

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"

	"june/internal/db"
	"june/internal/inbox"
	"june/internal/util"
)

// Drafts handles GET /drafts/{id}, which answers a draft, and POST /drafts/{id}/{action} with reply, send or dismiss and POST /chats/{id}/{action} with yes or no, which take {"reply": "..."} and do what inbox.Service.Act says. reply answers the draft as it is stored, on one line, and send needs exactly that text. 409 says that the draft changed since it was read.
func Drafts(svc *inbox.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		show := func() {
			found, err := svc.Store.Drafts(r.Context(), "id = ? AND state <> ?", id, db.ChatAsked)
			if err != nil || len(found) == 0 {
				http.Error(w, "no such draft", http.StatusNotFound)
				return
			}
			util.WriteJSON(w, found[0])
		}
		if r.Method == http.MethodGet {
			show()
			return
		}
		var req struct{ Reply string }
		if !DecodeJSON(w, r, &req) {
			return
		}
		action := r.PathValue("action")
		if !slices.Contains([]string{"reply", "send", "dismiss", "yes", "no"}, action) {
			http.Error(w, "no such action", http.StatusBadRequest)
			return
		}
		// The press counts even when the window closes right after it.
		err := svc.Act(context.WithoutCancel(r.Context()), id, action, req.Reply)
		switch {
		case errors.Is(err, db.ErrMoved):
			fail(w, err, http.StatusConflict)
		case err != nil:
			fail(w, err, http.StatusInternalServerError)
		case action == "reply":
			show()
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}
}
