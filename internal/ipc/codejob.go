package ipc

import (
	"encoding/json"
	"errors"
	"net/http"

	"june/internal/codejob"
	"june/internal/db"
)

// CodeEmitter sends each code job's state changes and progress on /events as type "code": Text is one line, Detail is the job as JSON.
func CodeEmitter(s *Server) func(codejob.CodeJob) {
	return func(j codejob.CodeJob) {
		s.use.touch()
		detail, _ := json.Marshal(j)
		s.Publish(Event{ID: j.ID, Type: "code", Text: "Code job " + j.ID + " is " + string(j.State) + ".", Detail: string(detail), Failed: j.State == codejob.Failed})
	}
}

// CodeRoutes adds the /code routes to a mux, each wrapped in auth.
func CodeRoutes(mux *http.ServeMux, auth func(http.HandlerFunc) http.HandlerFunc, jobs *codejob.Runner) {
	mux.HandleFunc("POST /code", auth(func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Goal, Dir, CLI string }
		if !readCodeBody(w, r, &in) {
			return
		}
		j, err := jobs.Start(r.Context(), in.Goal, in.Dir, in.CLI)
		if err != nil {
			codeError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		json.NewEncoder(w).Encode(map[string]string{"id": j.ID})
	}))
	mux.HandleFunc("GET /code/{id}", auth(func(w http.ResponseWriter, r *http.Request) {
		j, err := jobs.Get(r.Context(), r.PathValue("id"))
		if err != nil {
			codeError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(j)
	}))
	mux.HandleFunc("POST /code/{id}/answer", auth(func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Text string }
		if !readCodeBody(w, r, &in) {
			return
		}
		codeDone(w, jobs.Answer(r.PathValue("id"), in.Text))
	}))
	mux.HandleFunc("POST /code/{id}/stop", auth(func(w http.ResponseWriter, r *http.Request) {
		codeDone(w, jobs.Stop(r.PathValue("id")))
	}))
}

func readCodeBody(w http.ResponseWriter, r *http.Request, into any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(into); err != nil {
		http.Error(w, "the body must be JSON: "+err.Error(), http.StatusBadRequest)
		return false
	}
	return true
}

func codeDone(w http.ResponseWriter, err error) {
	if err != nil {
		codeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func codeError(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, codejob.ErrBadRequest):
		status = http.StatusBadRequest
	case errors.Is(err, codejob.ErrState):
		status = http.StatusConflict
	case db.NoActJob(err):
		status = http.StatusNotFound
	}
	http.Error(w, err.Error(), status)
}
