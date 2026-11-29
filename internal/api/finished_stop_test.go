package api

import (
	"context"
	"net/http"
	"testing"
	"time"
)

// A run finished by its outcome keeps it through the run's Stop and the
// server's stop and next start: the Stop's reply, the run's read and the
// list all say finished with its outcome and no stoppedAt, and the Stop
// has ended the sessions the members kept for a look.
func TestAFinishedRunsStopKeepsItsOutcomeThroughARestart(t *testing.T) {
	e := readyEnv(t, nil)
	e.gitRepo(t)
	run, release, err := e.srv.runs.LaunchNamed(t.Context(), managedCrew(e.root), "")
	release()
	if err != nil {
		t.Fatal(err)
	}
	var sessions []string
	for _, task := range []string{"build", "docs"} {
		sid := runningAttempt(t, e, run.ID, task, 1)["sessionId"].(string)
		sessions = append(sessions, sid)
		if resp, out := e.do("POST", "/api/sessions/"+sid+"/task/result", e.agentToken(sid), map[string]any{"summary": task + " done"}); resp.StatusCode != http.StatusCreated {
			t.Fatalf("%s's result: %d %v", task, resp.StatusCode, out)
		}
		taskVia(t, e, run.ID, task, "succeeded", func(task map[string]any) bool { return task["state"] == "succeeded" })
	}
	// finished checks the run as read, and as the list at path lists it
	// (the engine's runs; the crew's, which holds its records too).
	// ended is the run's end as first read: its finishedAt, which every
	// read after says the same.
	ended := ""
	finished := func(e *testEnv, r map[string]any, path, after string) {
		t.Helper()
		if r["state"] != "finished" || r["outcome"] != "succeeded" || r["stoppedAt"] != nil {
			t.Fatalf("after %s the run is %v/%v, stopped at %v", after, r["state"], r["outcome"], r["stoppedAt"])
		}
		if at, _ := r["finishedAt"].(string); at == "" || ended != "" && at != ended {
			t.Fatalf("after %s the run ended at %q, not %q", after, at, ended)
		} else {
			ended = at
		}
		_, out := e.do("GET", path, adminToken, nil)
		for _, raw := range out["runs"].([]any) {
			if l := raw.(map[string]any); l["id"] == run.ID {
				if l["state"] != "finished" || l["outcome"] != "succeeded" || l["stoppedAt"] != nil || l["finishedAt"] != ended {
					t.Fatalf("after %s the list says %v/%v, stopped at %v", after, l["state"], l["outcome"], l["stoppedAt"])
				}
				return
			}
		}
		t.Fatalf("after %s the list has no run %s", after, run.ID)
	}
	if !waitFor(20*time.Second, func() bool {
		r, _ := e.srv.runs.Get(run.ID)
		return r.Outcome == "succeeded" && r.Cleaning == 0
	}) {
		t.Fatal("the run did not finish with its trees ended")
	}
	for _, sid := range sessions {
		if l, ok := e.srv.registry.Get(sid); !ok || l.Info().Status.Ended() {
			t.Fatalf("session %s ended with the run: its member keeps it for a look", sid)
		}
	}
	_, out := e.do("GET", "/api/runs/"+run.ID, adminToken, nil)
	finished(e, out["run"].(map[string]any), "/api/runs", "its outcome")

	resp, out := e.do("POST", "/api/runs/"+run.ID+"/stop", adminToken, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("stop: %d %v", resp.StatusCode, out)
	}
	finished(e, out["run"].(map[string]any), "/api/runs", "the run's Stop")
	for _, sid := range sessions {
		if l, ok := e.srv.registry.Get(sid); ok && !l.Info().Status.Ended() {
			t.Fatalf("session %s is up after the run's Stop", sid)
		}
	}
	_, out = e.do("GET", "/api/runs/"+run.ID, adminToken, nil)
	finished(e, out["run"].(map[string]any), "/api/crews/routes/runs", "the run's Stop, read again")

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	e.srv.Shutdown(ctx)
	again := e.restart()
	resp, out = again.do("GET", "/api/runs/"+run.ID, adminToken, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the run after the restart: %d %v", resp.StatusCode, out)
	}
	finished(again, out["run"].(map[string]any), "/api/crews/routes/runs", "the restart")
}
