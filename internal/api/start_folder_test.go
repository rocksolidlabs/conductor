package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/crew"
	"github.com/rocksolidlabs/conductor/internal/dispatch"
)

// Start in any project (#1503): its commands are shown once and hold for the tickets
// after, a file that git does not keep comes along once its person names it, and what is
// left to the project's CI is said so.

// folderOf is what a ticket's Start shows of the project's folder.
func (p *planTest) folderOf(t *testing.T, key string) startFolder {
	t.Helper()
	b, err := json.Marshal(p.expect(t, "GET", "/api/dispatch/tickets/"+key+"/start", nil, http.StatusOK, "")["start"])
	if err != nil {
		t.Fatal(err)
	}
	var out startFolder
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// approve approves the revision, with the operator's press.
func (p *planTest) approve(t *testing.T, r map[string]any) {
	t.Helper()
	p.expect(t, "POST", "/api/dispatch/plans/"+r["id"].(string)+"/approve", map[string]any{"opId": opID()}, http.StatusOK, "")
}

// put writes the file in the project's folder, and leaves it to nobody.
func (p *planTest) put(t *testing.T, name, content string) {
	t.Helper()
	at := filepath.Join(p.repo, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(at, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func planCommand(id string, argv ...string) map[string]any {
	return map[string]any{"id": id, "argv": argv}
}

func TestWhatAPlanHasRunHoldsForTheTicketsAfter(t *testing.T) {
	p := newPlanTest(t, nil, made("one", "Acme"), made("two", "Other"))
	p.newDispatchTicket(t, "CND", "The next one", nil)
	if f := p.folderOf(t, "CND-2"); f.Before != nil || f.Manifest || f.FirstCommit {
		t.Fatalf("a project without a plan: %+v", f)
	}
	p.put(t, ".env", "KEY=1\n")
	r := p.ready(t, map[string]any{"builder": "two", "checker": "one",
		"setup": []any{planCommand("deps", "true")}, "builds": []any{planCommand("compile", "true")}, "checks": []any{planCommand("test", "cd", "web", "&&", "true")},
		"files": []string{".env"}, "ci": []string{"the browser tests"}}, nil)
	if f := p.folderOf(t, "CND-2"); f.Before != nil {
		t.Fatalf("a plan nobody approved holds: %+v", f.Before)
	}
	p.approve(t, r)
	got := p.folderOf(t, "CND-2").Before
	if got == nil || got.Ticket != "CND-1" || got.Builder != "" || got.Checker != "" || len(got.Setup) != 1 || len(got.Builds) != 1 ||
		!slices.Equal(got.Checks[0].Argv, []string{"cd", "web", "&&", "true"}) || !slices.Equal(got.Files, []string{".env"}) || !slices.Equal(got.CI, []string{"the browser tests"}) {
		t.Fatalf("what holds for the next ticket: %+v", got)
	}
	// The same plan with another agent changes none of it, and one that runs nothing does.
	p.approve(t, p.ready(t, map[string]any{"checker": "two"}, map[string]any{"basedOn": r["id"]}))
	if got := p.folderOf(t, "CND-2").Before; got == nil || len(got.Checks) != 1 {
		t.Fatalf("after the same plan with another agent: %+v", got)
	}
	none := entityOf(t, p.propose(t, "CND-2", map[string]any{"ready": map[string]any{"builder": "one"}}, http.StatusCreated, ""), "plan")
	p.approve(t, none)
	if got := p.folderOf(t, "CND-1").Before; got == nil || got.Ticket != "CND-2" || got.Fresh() {
		t.Fatalf("after a plan that runs nothing: %+v", got)
	}
	// Withdrawn, it holds no more; neither does a deleted ticket's, nor another project's.
	p.expect(t, "POST", "/api/dispatch/plans/"+none["id"].(string)+"/withdraw", map[string]any{"opId": opID()}, http.StatusOK, "")
	if got := p.folderOf(t, "CND-2").Before; got == nil || got.Ticket != "CND-1" {
		t.Fatalf("after its withdrawal: %+v", got)
	}
	p.expect(t, "POST", "/api/dispatch/tickets/CND-1/delete", map[string]any{"opId": opID()}, http.StatusOK, "")
	if got := p.folderOf(t, "CND-2").Before; got != nil {
		t.Fatalf("after its ticket was deleted: %+v", got)
	}
	p.approve(t, entityOf(t, p.propose(t, "CND-2", map[string]any{"ready": map[string]any{"builder": "one", "checks": []any{planCommand("test", "true")}}}, http.StatusCreated, ""), "plan"))
	p.newDispatchProject(t, "OTH", map[string]any{"cwd": p.repo})
	p.newDispatchTicket(t, "OTH", "Another project's", nil)
	if got := p.folderOf(t, "OTH-1").Before; got != nil {
		t.Fatalf("another project's: %+v", got)
	}
}

// What a plan has Conductor run is put right without the rest of the plan being asked for
// again: what is sent stands in place of all of it, and with other agents alone it stays.
func TestAPlansCommandsAreCorrected(t *testing.T) {
	p := newPlanTest(t, nil, made("one", "Acme"), made("two", "Other"))
	p.put(t, ".env", "KEY=1\n")
	made := func(based map[string]any, ready map[string]any) (map[string]any, *dispatch.PlanReady, crew.Crew) {
		t.Helper()
		fields := map[string]any{}
		if based != nil {
			fields["basedOn"] = based["id"]
		}
		r := p.ready(t, ready, fields)
		b, c := p.bodyOf(t, r["id"].(string))
		if b.Ready == nil || b.Ready.Builder+b.Ready.Checker != "" {
			t.Fatalf("what it has run is not kept, or names an agent: %+v", b.Ready)
		}
		return r, b.Ready, c
	}
	first, _, _ := made(nil, map[string]any{"builder": "two", "checker": "one", "setup": []any{planCommand("deps", "no-such-tool")},
		"checks": []any{planCommand("test", "true")}, "files": []string{".env"}, "ci": []string{"the load test"}})
	p.srv.cfg.Yolo = true // the server's default from here on, never the plan's
	other, says, c := made(first, map[string]any{"checker": "two"})
	if len(says.Setup) != 1 || len(says.Checks) != 1 || !slices.Equal(says.Files, []string{".env"}) || !slices.Equal(c.Files, says.Files) || !slices.Equal(c.CI, says.CI) {
		t.Fatalf("with another agent alone: %+v, %+v", says, c)
	}
	right, says, c := made(other, map[string]any{"setup": []any{}, "checks": []any{planCommand("test", "true", "-v")}})
	builder, checker := pairOf(c)
	if builder.AgentID != "two" || checker.AgentID != "two" || len(says.Setup)+len(says.Files)+len(says.CI)+len(c.Files)+len(c.CI) != 0 || says.Checks[0].Argv[1] != "-v" || c.Yolo == nil || *c.Yolo {
		t.Fatalf("corrected: %+v, %+v", says, c)
	}
	// A list that is sent empty says that there is none: nothing runs then, not what ran before.
	if _, says, c := made(right, map[string]any{"checks": []any{}}); says.Fresh() || len(c.Tasks[0].Checks) != 0 {
		t.Fatalf("with no command at all: %+v, %+v", says, c)
	}
}

// A crew that an agent formed from its session is approved by a person who was shown no
// commands: its plan says nothing of the project's.
func TestACrewOfASessionSaysNothingOfTheProjectsCommands(t *testing.T) {
	p := newPlanTest(t, nil, made("one", "Acme"), made("two", "Other"))
	rec := httptest.NewRecorder()
	req := dispatch.PlanRequest{Ready: &dispatch.PlanReady{Builder: "one", Checker: "two"}}
	body, ok := p.srv.planBody(t.Context(), rec, p.srv.dispatch, "CND-1", req, &planGuard{ready: func(*crew.Crew) {}}, false)
	if !ok || body.Ready != nil {
		t.Fatalf("%d %s, it holds for the project: %+v", rec.Code, rec.Body, body.Ready)
	}
}

func TestStartShowsWhatTheFolderHas(t *testing.T) {
	p := newPlanTest(t, nil, made("one", "Acme"))
	commitFile(t, p.repo, ".gitignore", ".env\n*.local\nnode_modules/\n")
	for _, f := range []string{"app/.env", "a.local", ".env", ".env.test", ".env.example", "node_modules/x/b.local", "notes.txt"} {
		p.put(t, f, "x\n")
	}
	if err := os.Symlink("/etc/hosts", filepath.Join(p.repo, ".env.local")); err != nil {
		t.Fatal(err)
	}
	if f := p.folderOf(t, "CND-1"); !slices.Equal(f.Offered, []string{".env.test", ".env", "a.local", "app/.env"}) || f.Manifest {
		t.Fatalf("what a plan may name: %+v", f)
	}
	commitFile(t, p.repo, planManifestFile, `{"schema":1,"setup":[{"id":"deps","argv":["true"]}]}`)
	if f := p.folderOf(t, "CND-1"); !f.Manifest {
		t.Fatalf("with a manifest: %+v", f)
	}
}

func TestOnlyTheOperatorNamesFilesThatGitDoesNotKeep(t *testing.T) {
	p := newPlanTest(t, nil, made("one", "Acme"))
	p.put(t, ".env", "KEY=1\n")
	asks := func(files ...string) map[string]any {
		return map[string]any{"ready": map[string]any{"files": files, "checks": []any{planCommand("test", "true")}}}
	}
	for file, words := range map[string]string{".env.local": "is not in the project's folder", "README": "git keeps", "../x": "a path in the project's folder"} {
		out := p.propose(t, "CND-1", asks(".env", file), http.StatusConflict, dispatch.RefusalInvalid)
		if got := out["error"].(map[string]any)["message"].(string); !strings.Contains(got, words) {
			t.Errorf("%s: %s", file, got)
		}
	}
	// What a Brakeman's draft becomes is a proposal no person wrote.
	got, err := p.srv.proposeAsOperator(context.Background(), planMake{Key: "CND-1", Request: dispatch.PlanRequest{Ready: &dispatch.PlanReady{Files: []string{".env"}}}}, opID(), "Nate")
	if err != nil || got.done || !strings.Contains(got.why, "is the operator's to name") {
		t.Fatalf("a drafted plan that names a file: %+v %v", got, err)
	}
	r := entityOf(t, p.propose(t, "CND-1", asks(".env"), http.StatusCreated, ""), "plan")
	if _, c := p.bodyOf(t, r["id"].(string)); !slices.Equal(c.Files, []string{".env"}) || c.FilesSum != "" {
		t.Fatalf("the crew: %+v", c)
	}
	// Nor does a plan made from it, whoever's.
	got, err = p.srv.proposeAsOperator(context.Background(), planMake{Key: "CND-1", Request: dispatch.PlanRequest{Ready: &dispatch.PlanReady{}, BasedOn: r["id"].(string)}}, opID(), "Nate")
	if err != nil || got.done || !strings.Contains(got.why, "is the operator's to name") {
		t.Fatalf("a drafted plan based on one that names a file: %+v %v", got, err)
	}
}

// A folder with git and nothing else, no commit either: the operator's press that says so
// makes the first, and leaves out what its person says git is not to keep.
func TestThePlansApprovalMakesTheFirstCommit(t *testing.T) {
	p := newPlanTest(t, nil, made("one", "Acme"))
	fresh := newFolder(t, p, "new-shop")
	gitIn(t, fresh, "init", "-q")
	// Of the files named, one is ignored by git and one is not: neither is in the commit.
	for name, content := range map[string]string{"app.rb": "puts 1\n", ".gitignore": "*.local\n", ".env": "KEY=1\n", "app.local": "x\n"} {
		if err := os.WriteFile(filepath.Join(fresh, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	p.newDispatchProject(t, "NEW", map[string]any{"cwd": fresh})
	p.newDispatchTicket(t, "NEW", "Add rate limiting", nil)
	if f := p.folderOf(t, "NEW-1"); !f.FirstCommit {
		t.Fatalf("a folder without a commit: %+v", f)
	}
	asks := func(file string) map[string]any {
		return map[string]any{"ready": map[string]any{"files": []string{file, "app.local"}, "checks": []any{planCommand("test", "ruby", "app.rb")}, "firstCommit": true}}
	}
	// Nobody is told of a commit where a plan is only proposed, and none is made.
	p.propose(t, "NEW-1", map[string]any{"ready": map[string]any{}}, http.StatusConflict, dispatch.RefusalInvalid)
	// A name that is none makes nothing: the commit would hold the file that was meant.
	p.propose(t, "NEW-1", asks(".evn"), http.StatusConflict, dispatch.RefusalInvalid)
	if f := p.folderOf(t, "NEW-1"); !f.FirstCommit {
		t.Fatal("a refused plan made the first commit")
	}
	r := entityOf(t, p.propose(t, "NEW-1", asks(".env"), http.StatusCreated, ""), "plan")
	if got := gitIn(t, fresh, "ls-tree", "-r", "--name-only", "HEAD"); got != ".gitignore\napp.rb" {
		t.Fatalf("the first commit holds %q", got)
	}
	if b, _ := p.bodyOf(t, r["id"].(string)); b.Base != headOf(t, fresh) || b.Ready.FirstCommit {
		t.Fatalf("the plan: %+v", b)
	}
}

// What a plan leaves to the project's CI is said of its run and of its run's results.
func TestARunSaysWhatItLeftToTheCI(t *testing.T) {
	p := newPlanTest(t, nil, made("one", "Acme"), made("two", "Other"))
	t.Cleanup(func() { stopEveryRun(p.srv) })
	r := p.ready(t, map[string]any{"ci": []string{"the browser tests"}}, nil)
	p.approve(t, r)
	run := entityOf(t, p.expect(t, "POST", "/api/dispatch/tickets/CND-1/launch", map[string]any{"opId": opID(), "plan": r["id"]}, http.StatusCreated, ""), "launch")["runId"].(string)
	left := []any{"the browser tests"}
	if got := entityOf(t, p.expect(t, "GET", "/api/runs/"+run, nil, http.StatusOK, ""), "run")["ci"]; !reflect.DeepEqual(got, left) {
		t.Errorf("the run: %v", got)
	}
	if got := candidatesOf(t, p.testEnv, run, "")["ci"]; !reflect.DeepEqual(got, left) {
		t.Errorf("its results: %v", got)
	}
}

// What the crew was given beside what git keeps is opened by no page, for nobody: by its
// path, or by a link of either kind.
func TestNoPageOpensWhatTheCrewWasGiven(t *testing.T) {
	p := newPlanTest(t, nil, made("one", "Acme"), made("two", "Other"))
	t.Cleanup(func() { stopEveryRun(p.srv) })
	p.put(t, "app/.env", "KEY=quokka\n")
	r := p.ready(t, map[string]any{"files": []string{"app/.env"}}, nil)
	p.approve(t, r)
	run := entityOf(t, p.expect(t, "POST", "/api/dispatch/tickets/CND-1/launch", map[string]any{"opId": opID(), "plan": r["id"]}, http.StatusCreated, ""), "launch")["runId"].(string)
	id := startedAttempt(t, p.testEnv, run, 1)["sessionId"].(string)
	d, _ := p.srv.registry.Get(id)
	dir := d.Info().Cwd
	if b, err := os.ReadFile(filepath.Join(dir, "app", ".env")); err != nil || string(b) != "KEY=quokka\n" {
		t.Fatalf("the crew's copy: %q %v", b, err)
	}
	if err := errors.Join(os.Symlink("app/.env", filepath.Join(dir, "link")), os.Link(filepath.Join(dir, "app", ".env"), filepath.Join(dir, "same"))); err != nil {
		t.Fatal(err)
	}
	_, link := p.do("POST", "/api/sessions/"+id+"/links", adminToken, map[string]any{"role": "view"})
	for who, tok := range map[string]string{"the operator": adminToken, "a view link": link["token"].(string)} {
		for _, q := range []string{"app/.env", "app/.env&stat=1", "app/.env&raw=1", "link", "same"} {
			if resp, out := p.do("GET", "/api/sessions/"+id+"/files?path="+q, tok, nil); resp.StatusCode != http.StatusForbidden || strings.Contains(fmt.Sprint(out), "quokka") {
				t.Errorf("%s reads %s: %d %v", who, q, resp.StatusCode, out)
			}
		}
		if resp, out := p.do("GET", "/api/sessions/"+id+"/files?path=README", tok, nil); resp.StatusCode != http.StatusOK {
			t.Errorf("%s reads what git keeps: %d %v", who, resp.StatusCode, out)
		}
	}
}
