package ipc

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"june/internal/pulls"
	"june/internal/util"
)

// Reviews handles GET /reviews/{id}, which answers a record, and POST /reviews/{id}/{action}: approve approves the reviewed commit and answers 204, or 409 with nothing done and why, and note answers {"note": "..."}, the text for the window to copy.
func Reviews(w *pulls.Reviewer) http.HandlerFunc {
	return func(rw http.ResponseWriter, r *http.Request) {
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		record, ok := w.Store.Get(id)
		if !ok {
			http.Error(rw, "no such review", http.StatusNotFound)
			return
		}
		switch action := r.PathValue("action"); {
		case r.Method == http.MethodGet:
			util.WriteJSON(rw, record)
		case action == "note":
			util.WriteJSON(rw, map[string]string{"note": record.Verdict.Note})
		case action == "approve":
			// The press counts even when the window closes right after it.
			switch err := w.Approve(context.WithoutCancel(r.Context()), id); {
			case errors.Is(err, pulls.ErrMoved), errors.Is(err, pulls.ErrSettled):
				fail(rw, err, http.StatusConflict)
			case err != nil:
				fail(rw, err, http.StatusInternalServerError)
			default:
				rw.WriteHeader(http.StatusNoContent)
			}
		default:
			http.Error(rw, "no such action", http.StatusBadRequest)
		}
	}
}
