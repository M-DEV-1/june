package ipc

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"june/internal/rules"
	"june/internal/util"
)

// Rules handles GET /rules, which answers the rules newest first, and POST /rules/{id}/on, /off and /forget, which answer 204, or 404 for an id that is not there. Output: the handlers keyed by ServeMux pattern.
func Rules(book *rules.Rules) map[string]http.HandlerFunc {
	change := func(do func(context.Context, int64) error) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
			// The press counts even when the window closes right after it.
			switch err := do(context.WithoutCancel(r.Context()), id); {
			case errors.Is(err, rules.ErrNotFound):
				fail(w, err, http.StatusNotFound)
			case err != nil:
				fail(w, err, http.StatusInternalServerError)
			default:
				w.WriteHeader(http.StatusNoContent)
			}
		}
	}
	return map[string]http.HandlerFunc{
		"GET /rules": func(w http.ResponseWriter, r *http.Request) {
			list, err := book.List(r.Context())
			if err != nil {
				fail(w, err, http.StatusInternalServerError)
				return
			}
			util.WriteJSON(w, list)
		},
		"POST /rules/{id}/on":     change(func(ctx context.Context, id int64) error { return book.Set(ctx, id, true) }),
		"POST /rules/{id}/off":    change(func(ctx context.Context, id int64) error { return book.Set(ctx, id, false) }),
		"POST /rules/{id}/forget": change(func(ctx context.Context, id int64) error { return book.Forget(ctx, id) }),
	}
}
