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

// appOf asks for the app of the run's attempt build.1 as the person who opens
// its preview.
func appOf(t *testing.T, e *testEnv, run string, body any) map[string]any {
	t.Helper()
	return entityOf(t, e.expect(t, "POST", "/api/runs/"+run+"/tasks/build/attempts/1/app", body, http.StatusOK, ""), "app")
}

// The app behind an attempt's preview runs once it is asked for, and the
// preview's label says so: stopped until then, with nothing at its address. A
// person's ask is answered at once; the agent's waits for the app, the one
// already starting. Asked again, one that runs is started anew.
func TestAnAppStartsOverHTTP(t *testing.T) {
	p := previewEnv(t, nil)
	if l := p.label(t); l["app"] != crew.AppStopped || l["appWhy"] != nil || l["unread"] != nil {
		t.Fatalf("the label before anybody asked: %v", l)
	}
	if resp, err := http.Get(p.page); err == nil {
		resp.Body.Close()
		t.Fatalf("something answers at %s before anybody asked", p.page)
	}
	if app := appOf(t, p.e, p.run, nil); app["state"] != crew.AppStarting {
		t.Fatalf("a person's ask: %v", app)
	}
	sid := runningAttempt(t, p.e, p.run, "build", 1)["sessionId"].(string)
	app := startedApp(t, p.e, sid)
	if ports, _ := app["ports"].(map[string]any); ports["web"] == nil || strings.Contains(app["preview"].(string), p.secret) {
		t.Fatalf("the agent's ask: %v", app)
	}
	if l := p.label(t); l["app"] != crew.AppRunning {
		t.Fatalf("the label once it runs: %v", l)
	}
	resp, err := http.Get(p.page)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	services := func() (n int) {
		for _, s := range stepsOf(t, p.e, p.run, "build", 1) {
			if s["phase"] == "service" {
				n++
			}
		}
		return n
	}
	if app := appOf(t, p.e, p.run, nil); app["state"] != crew.AppRunning || services() != 1 {
		t.Fatalf("an ask of one that runs: %v, %d services started", app, services())
	}
	if app := appOf(t, p.e, p.run, map[string]any{"again": true}); app["state"] != crew.AppStarting {
		t.Fatalf("asked again: %v", app)
	}
	if startedApp(t, p.e, sid); services() != 2 {
		t.Fatalf("%d services started, not a second one", services())
	}
}

// An app that does not start says why, to its agent and in the label, with no
// tree's secret in it.
func TestAnAppsFailureHoldsNoSecretOverHTTP(t *testing.T) {
	e := readyEnv(t, nil)
	e.gitRepo(t)
	c := previewedCrew(e.root)
	c.Manifest.Services = []crew.Check{{ID: "web", Argv: []string{"sh", "-c", `echo "no database for $CONDUCTOR_TREE_SECRET" >&2; exit 3`}}}
	p := launchPreview(t, e, c)
	sid := runningAttempt(t, e, p.run, "build", 1)["sessionId"].(string)
	status, data, out := e.callAs(t, e.agentToken(sid), "POST", "/api/sessions/"+sid+"/task/app", nil)
	app, _ := out["app"].(map[string]any)
	why, _ := app["why"].(string)
	if status != http.StatusOK || app["state"] != crew.AppStopped || !strings.Contains(why, "no database for") || strings.Contains(string(data), p.secret) {
		t.Fatalf("the app: %d %s", status, data)
	}
	if l := p.label(t); l["app"] != crew.AppStopped || l["appWhy"] != why {
		t.Fatalf("the label: %v", l)
	}
	// The run's log, which every member reads, names the service alone.
	if _, data, _ := e.callAs(t, e.agentToken(sid), "GET", "/api/sessions/"+sid+"/run", nil); !strings.Contains(string(data), "the app did not start: service web") || strings.Contains(string(data), "no database for") {
		t.Fatalf("the run: %s", data)
	}
}

// Who may ask, and for what: an attempt's own session, never a person with the
// workbench's token through it, nor another session; no body but {again}; and
// an attempt without services has no app.
func TestAnAppIsItsAttemptsOwn(t *testing.T) {
	p := previewEnv(t, nil)
	sid := runningAttempt(t, p.e, p.run, "build", 1)["sessionId"].(string)
	other := p.e.createSession("cat")
	path := "/api/sessions/" + sid + "/task/app"
	for who, c := range map[string]struct {
		token  string
		status int
		code   string
	}{
		"no token":            {"", http.StatusUnauthorized, "unauthorized"},
		"the workbench":       {adminToken, http.StatusForbidden, "agent_only"},
		"another session":     {p.e.agentToken(other), http.StatusUnauthorized, "unauthorized"},
		"a machine's host":    {"test-host-token", http.StatusUnauthorized, "unauthorized"},
		"a body of its own":   {p.e.agentToken(sid), http.StatusBadRequest, "invalid_request"},
		"a run's other route": {p.e.agentToken(sid), http.StatusUnauthorized, "unauthorized"},
	} {
		at, body := path, any(nil)
		switch who {
		case "a body of its own":
			body = map[string]any{"argv": []string{"id"}}
		case "a run's other route":
			at = "/api/runs/" + p.run + "/tasks/build/attempts/1/app"
		}
		if status, data, out := p.e.callAs(t, c.token, "POST", at, body); status != c.status || codeOf(out) != c.code {
			t.Errorf("%s: %d %s, want %d %s", who, status, data, c.status, c.code)
		}
	}
	p.e.expectAs(t, p.e.agentToken(other), "POST", "/api/sessions/"+other+"/task/app", nil, http.StatusNotFound, "not_an_attempt")
	if app := p.label(t)["app"]; app != crew.AppStopped {
		t.Fatalf("a refused ask left the app %v", app)
	}

	run, release, err := p.e.srv.runs.LaunchNamed(t.Context(), managedCrew(p.e.root), "")
	release()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.e.srv.runs.Stop(context.Background(), run.ID) })
	none := runningAttempt(t, p.e, run.ID, "build", 1)["sessionId"].(string)
	p.e.expectAs(t, p.e.agentToken(none), "POST", "/api/sessions/"+none+"/task/app", nil, http.StatusConflict, "no_app")
	p.e.expect(t, "POST", "/api/runs/"+run.ID+"/tasks/build/attempts/1/app", nil, http.StatusConflict, "no_app")
	p.e.expect(t, "POST", "/api/runs/"+run.ID+"/tasks/build/attempts/0/app", nil, http.StatusBadRequest, "invalid_request")
	p.e.expect(t, "POST", "/api/runs/"+run.ID+"/tasks/none/attempts/1/app", nil, http.StatusNotFound, "not_found")
}

// A session that has not ended works in its folder and in every one above it.
func TestASessionWorksInItsFolder(t *testing.T) {
	e := newTestEnv(t, nil)
	sid := e.createSession("cat")
	d, _ := e.srv.registry.Get(sid)
	at := d.Info().Cwd
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(at, link); err != nil {
		t.Fatal(err)
	}
	for dir, want := range map[string]bool{at: true, link: true, filepath.Dir(at): true, at + "/below": false, at + "-beside": false} {
		if got := e.srv.worksIn(dir); got != want {
			t.Errorf("a session in %s works in %s: %v", at, dir, got)
		}
	}
	if err := d.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !waitFor(10*time.Second, func() bool { return !e.srv.worksIn(at) }) {
		t.Fatalf("a session that ended still works in %s", at)
	}
}

// One whose stop failed works there until its process has ended, listed or not.
func TestASessionWhoseStopFailedWorksInItsFolder(t *testing.T) {
	e, terms, _ := outlivingNative(t)
	l, p := outlivedStop(t, e, terms, false)
	at := l.Info().Cwd
	if !e.srv.worksIn(at) {
		t.Fatalf("a process runs in %s", at)
	}
	e.srv.registry.Remove(l.Info().ID)
	if !e.srv.worksIn(at) {
		t.Fatalf("the process of a removed session runs in %s", at)
	}
	p.End(0)
	<-l.ProcessDone()
	if e.srv.worksIn(at) {
		t.Fatalf("no process runs in %s", at)
	}
}
