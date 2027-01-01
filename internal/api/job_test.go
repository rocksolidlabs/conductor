package api

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/crew"
)

// jobEnv is a crew with a check, in Yolo or not, whose attempt build.1 runs,
// and the path its session hands a job over at.
func jobEnv(t *testing.T, yolo bool) (p *previewed, sid, path string) {
	t.Helper()
	e := readyEnv(t, nil)
	e.gitRepo(t)
	c := previewedCrew(e.root)
	c.Yolo = &yolo
	c.Tasks[0].Checks = []crew.Check{{ID: "unit", Argv: []string{"sh", "-c", `echo "token $CONDUCTOR_TREE_SECRET"; exit 3`}}}
	p = launchPreview(t, e, c)
	sid = runningAttempt(t, e, p.run, "build", 1)["sessionId"].(string)
	return p, sid, "/api/sessions/" + sid + "/task/job"
}

// An agent hands a job over and its call answers once it has ended, with how,
// its last words without a tree's secret, and the file that has them all. It
// stays the last one until the next.
func TestAJobOverHTTP(t *testing.T) {
	p, sid, path := jobEnv(t, true)
	p.e.expectAs(t, p.e.agentToken(sid), "POST", path, nil, http.StatusNotFound, "no_job")
	for _, ask := range []map[string]any{{"argv": []string{"sh", "-c", `echo "token $CONDUCTOR_TREE_SECRET"; exit 3`}, "timeoutSeconds": 60}, {"check": "unit"}, nil} {
		status, data, out := p.e.callAs(t, p.e.agentToken(sid), "POST", path, ask)
		job, _ := out["job"].(map[string]any)
		ended, _ := job["ended"].(string)
		tail, _ := job["tail"].(string)
		if status != http.StatusOK || job["state"] != crew.JobEnded || job["exit"] != 3.0 || job["log"] != ".conductor/job.log" || !strings.HasPrefix(ended, "exited 3 after ") || !strings.HasPrefix(tail, "token ") || strings.Contains(string(data), p.secret) {
			t.Fatalf("%v: %d %s", ask, status, data)
		}
	}
}

// Who hands a job over: an attempt's own session and nobody else, and in a
// crew that is not in Yolo only a check.
func TestAJobIsItsAttemptsOwn(t *testing.T) {
	p, sid, path := jobEnv(t, false)
	other := p.e.createSession("cat")
	own, command := p.e.agentToken(sid), map[string]any{"argv": []string{"true"}}
	for _, c := range []struct {
		who, token, path string
		body             any
		status           int
		code             string
	}{
		{"no token", "", path, command, http.StatusUnauthorized, "unauthorized"},
		{"the workbench", adminToken, path, command, http.StatusForbidden, "agent_only"},
		{"another session", p.e.agentToken(other), path, command, http.StatusUnauthorized, "unauthorized"},
		{"a machine's host", "test-host-token", path, command, http.StatusUnauthorized, "unauthorized"},
		{"a session outside a crew", p.e.agentToken(other), "/api/sessions/" + other + "/task/job", command, http.StatusNotFound, "not_an_attempt"},
		{"a command outside Yolo", own, path, command, http.StatusForbidden, "checks_only"},
		{"a check nobody named", own, path, map[string]any{"check": "none"}, http.StatusBadRequest, "invalid_request"},
		{"a check and a command", own, path, map[string]any{"check": "unit", "argv": []string{"true"}}, http.StatusBadRequest, "invalid_request"},
		{"a check and a time for it", own, path, map[string]any{"check": "unit", "timeoutSeconds": 60}, http.StatusBadRequest, "invalid_request"},
		{"a field of its own", own, path, map[string]any{"cwd": "/"}, http.StatusBadRequest, "invalid_request"},
		{"more than a job's bytes", own, path, map[string]any{"argv": []string{strings.Repeat("a", maxJobBody)}}, http.StatusBadRequest, "invalid_request"},
	} {
		if status, data, out := p.e.callAs(t, c.token, "POST", c.path, c.body); status != c.status || codeOf(out) != c.code {
			t.Errorf("%s: %d %s, want %d %s", c.who, status, data, c.status, c.code)
		}
	}
	p.e.expectAs(t, own, "POST", path, nil, http.StatusNotFound, "no_job")
	if job := entityOf(t, p.e.expectAs(t, own, "POST", path, map[string]any{"check": "unit"}, http.StatusOK, ""), "job"); job["exit"] != 3.0 {
		t.Fatalf("its own check: %v", job)
	}
}

// A call that is broken off leaves the job going; another is refused until it
// has ended or its agent has stopped it.
func TestAJobOutlivesItsCallOverHTTP(t *testing.T) {
	p, sid, path := jobEnv(t, true)
	tok := p.e.agentToken(sid)
	ctx, leave := context.WithCancel(t.Context())
	defer leave()
	up := filepath.Join(t.TempDir(), "up")
	req, err := http.NewRequestWithContext(ctx, "POST", p.e.http.URL+path, strings.NewReader(`{"argv":["sh","-c","echo up; : > `+up+`; exec sleep 600"]}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	left := make(chan error, 1)
	go func() {
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			resp.Body.Close()
		}
		left <- err
	}()
	if !waitFor(20*time.Second, func() bool { _, err := os.Stat(up); return err == nil }) {
		t.Fatal("no job ran")
	}
	leave()
	if err := <-left; err == nil {
		t.Fatal("the call ended by itself")
	}
	p.e.expectAs(t, tok, "POST", path, map[string]any{"argv": []string{"true"}}, http.StatusConflict, "job_open")
	job := entityOf(t, p.e.expectAs(t, tok, "POST", path, map[string]any{"stop": true}, http.StatusOK, ""), "job")
	if job["state"] != crew.JobEnded || job["exit"] != nil || !strings.Contains(job["ended"].(string), "its agent stopped it") || job["tail"] != "up\n" {
		t.Fatalf("stopped: %v", job)
	}
}
