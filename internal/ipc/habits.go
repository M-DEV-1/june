package ipc

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"june/internal/db"
	"june/internal/util"
)

// HabitView is one habit on GET /habits. Where is the web address or app it is about, When its schedule, and State "offered", "on" or "off".
type HabitView struct {
	ID    int64  `json:"id"`
	Says  string `json:"says"`
	Where string `json:"where"`
	When  string `json:"when"`
	State string `json:"state"`
}

// Habits handles GET /habits, which answers the habits newest first, and POST /habits/{id}/yes, /no, /off and /forget, which answer 204, or 404 for an id that is not there. Output: the handlers keyed by ServeMux pattern.
func Habits(store *db.Store) map[string]http.HandlerFunc {
	change := func(do func(context.Context, int64) error) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
			// The press counts even when the window closes right after it.
			switch err := do(context.WithoutCancel(r.Context()), id); {
			case errors.Is(err, db.ErrNoHabit):
				fail(w, err, http.StatusNotFound)
			case err != nil:
				fail(w, err, http.StatusInternalServerError)
			default:
				w.WriteHeader(http.StatusNoContent)
			}
		}
	}
	off := change(func(ctx context.Context, id int64) error { return store.SetHabit(ctx, id, false) })
	return map[string]http.HandlerFunc{
		"GET /habits": func(w http.ResponseWriter, r *http.Request) {
			habits, err := store.Habits(r.Context())
			if err != nil {
				fail(w, err, http.StatusInternalServerError)
				return
			}
			out := make([]HabitView, len(habits))
			for i, h := range habits {
				out[i] = HabitView{h.ID, h.Says, h.Where(), h.Schedule, h.State}
			}
			util.WriteJSON(w, out)
		},
		"POST /habits/{id}/yes":    change(func(ctx context.Context, id int64) error { return store.SetHabit(ctx, id, true) }),
		"POST /habits/{id}/no":     off,
		"POST /habits/{id}/off":    off,
		"POST /habits/{id}/forget": change(store.ForgetHabit),
	}
}
