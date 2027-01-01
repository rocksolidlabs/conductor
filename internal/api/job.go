package api

import (
	"net/http"

	"github.com/rocksolidlabs/conductor/internal/crew"
)

// maxJobBody bounds what hands a job over: a command within a check's bounds,
// each of its bytes escaped.
const maxJobBody = 64 << 10

// handleSessionTaskJob runs a heavy command for the attempt's own agent alone, or
// says how its last one goes (internal/crew, job.go): 200 {job} once it has ended,
// or as it is when the call has lasted as long as one may. A call that is broken
// off leaves the job as it is.
func (s *Server) handleSessionTaskJob(w http.ResponseWriter, r *http.Request) {
	d, ok := s.taskSession(w, r, true)
	if !ok {
		return
	}
	var ask crew.JobAsk
	if err := decodeOptionalJSON(w, r, &ask, maxJobBody); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	id := d.Info().ID
	job, err := s.runs.AskJob(r.Context(), id, ask)
	if err != nil {
		s.taskError(w, "job", id, err)
		return
	}
	scrubSecrets(&job, s.runs.TreeSecrets())
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}
