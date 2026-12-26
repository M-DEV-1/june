package ipc

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"june/internal/codejob"
	"june/internal/db"
	"june/internal/util"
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
		if !DecodeJSON(w, r, &in) {
			return
		}
		j, err := jobs.Start(r.Context(), in.Goal, in.Dir, in.CLI)
		if errors.Is(err, codejob.ErrBadRequest) {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err != nil {
			fail(w, err, http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		json.NewEncoder(w).Encode(map[string]string{"id": j.ID})
	}))
	mux.HandleFunc("GET /code/{id}", auth(func(w http.ResponseWriter, r *http.Request) {
		j, err := jobs.Get(r.Context(), r.PathValue("id"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		util.WriteJSON(w, j)
	}))
}

// jobRunner is what a job's runner does for the owner, whichever kind of job it is.
type jobRunner interface {
	Answer(id, text, question string) error
	Stop(id string) error
}

// runnerOf returns the runner a job id belongs to: code for a coding job, act for the rest.
func runnerOf(act *ActJobs, code *codejob.Runner, id string) jobRunner {
	if code != nil && strings.HasPrefix(id, db.CodeJobPrefix) {
		return code
	}
	return act.runner
}

// JobAnswer returns what answers a waiting job of either kind, for the buttons' route and for June's code_job tool. Input of the returned func: the job id, the answer and the question it was written for. Output: the runner's error, such as actjob.ErrQuestionChanged when the job now asks something else.
func JobAnswer(act *ActJobs, code *codejob.Runner) func(id, text, question string) error {
	return func(id, text, question string) error { return runnerOf(act, code, id).Answer(id, text, question) }
}

// JobRoutes adds POST /jobs/{id}/answer with body {"text": string, "question": string} and POST /jobs/{id}/stop, which reach the runner the job belongs to. Output of both: 204, or 404 with the runner's own sentence when the job cannot take the call, or 409 when question is given and is not the one the job is asking. code is nil when code jobs are off.
func JobRoutes(mux *http.ServeMux, auth func(http.HandlerFunc) http.HandlerFunc, act *ActJobs, code *codejob.Runner) {
	runner := func(id string) jobRunner {
		return runnerOf(act, code, id)
	}
	mux.HandleFunc("POST /jobs/{id}/answer", auth(func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Text, Question string }
		if !DecodeJSON(w, r, &in) {
			return
		}
		if strings.TrimSpace(in.Text) == "" {
			http.Error(w, "an answer needs some text", http.StatusBadRequest)
			return
		}
		id := r.PathValue("id")
		jobControl(w, runner(id).Answer(id, in.Text, in.Question))
	}))
	mux.HandleFunc("POST /jobs/{id}/stop", auth(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		jobControl(w, runner(id).Stop(id))
	}))
}
