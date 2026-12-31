package api

import (
	"context"
	"net/http"
	"time"

	"github.com/rocksolidlabs/conductor/internal/crew"
)

// An attempt's app over HTTP (internal/crew, app.go): the services of its
// worktree start when its agent asks, or a person who opens its preview.

const (
	// appWait bounds how long the agent's ask waits for the app: under the
	// minute an agent gives a tool call, so one still starting is said to
	// be, and asked for again.
	appWait = 45 * time.Second
	// maxAppBody bounds an ask's body: {again}, or none.
	maxAppBody = 1 << 10
)

// handleSessionTaskApp starts the app of the session's attempt, for the
// attempt's own agent alone, and waits for it at most appWait: 200 {app}, its
// state running, starting, or stopped with why it did not start.
func (s *Server) handleSessionTaskApp(w http.ResponseWriter, r *http.Request) {
	d, ok := s.taskSession(w, r, true)
	if !ok {
		return
	}
	again, ok := askedAgain(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), appWait)
	defer cancel()
	id := d.Info().ID
	app, err := s.runs.StartOwnApp(ctx, id, again)
	s.answerApp(w, id, app, err)
}

// handleStartApp starts the app behind an attempt's preview for a person who
// opens it: 200 {app} at once, its state read again from the preview's label.
func (s *Server) handleStartApp(w http.ResponseWriter, r *http.Request) {
	runID, taskID := r.PathValue("run"), r.PathValue("task")
	n, ok := pathNumber(r.PathValue("n"))
	if !crew.ValidRunID(runID) || !crew.ValidTaskID(taskID) || !ok {
		writeError(w, http.StatusBadRequest, "invalid_request", "a run id, a task id and an attempt number")
		return
	}
	again, ok := askedAgain(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	cancel() // it waits for nothing
	app, err := s.runs.StartApp(ctx, runID, taskID, n, again)
	s.answerApp(w, runID, app, err)
}

// askedAgain reads an ask's body. When it reports false it has answered.
func askedAgain(w http.ResponseWriter, r *http.Request) (again, ok bool) {
	var body struct {
		Again bool `json:"again"`
	}
	if err := decodeOptionalJSON(w, r, &body, maxAppBody); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return false, false
	}
	return body.Again, true
}

// answerApp answers an ask of the run or session id: what a service said as
// it failed is scrubbed of the trees' secrets.
func (s *Server) answerApp(w http.ResponseWriter, id string, app crew.App, err error) {
	if err != nil {
		s.taskError(w, "app", id, err)
		return
	}
	scrubSecrets(&app.Why, s.runs.TreeSecrets())
	writeJSON(w, http.StatusOK, map[string]any{"app": app})
}
