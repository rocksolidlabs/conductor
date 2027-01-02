package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/agents"
	"github.com/rocksolidlabs/conductor/internal/catalog"
	"github.com/rocksolidlabs/conductor/internal/crew"
	"github.com/rocksolidlabs/conductor/internal/dispatch"
)

// Start on a ticket (#1333): the ready-made crew the server makes, a builder
// and a checker, and a plan revision proposed from it with no crew saved.

// made is a catalog agent of the vendor that answers at once as a member.
func made(id, vendor string) catalog.Agent {
	a := readyCat
	a.ID, a.Name, a.Vendor = id, id, vendor
	return a
}

// startOf is CND-1's start: who builds, who checks, and whether one
// vendor's agents are all there is.
func (p *planTest) startOf(t *testing.T) (builder, checker string, one bool) {
	t.Helper()
	s := entityOf(t, p.expect(t, "GET", "/api/dispatch/tickets/CND-1/start", nil, http.StatusOK, ""), "start")
	return s["builder"].(string), s["checker"].(string), s["oneVendor"].(bool)
}

// bodyOf is a revision's body and its crew as kept.
func (p *planTest) bodyOf(t *testing.T, id string) (dispatch.PlanBody, crew.Crew) {
	t.Helper()
	v, err := p.srv.dispatch.Plan(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	var b dispatch.PlanBody
	var c crew.Crew
	if err := json.Unmarshal(v.Body, &b); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b.Crew, &c); err != nil {
		t.Fatal(err)
	}
	return b, c
}

// ready proposes the ready-made crew for CND-1 and returns the revision.
func (p *planTest) ready(t *testing.T, ready map[string]any, fields map[string]any) map[string]any {
	t.Helper()
	body := map[string]any{"ready": ready}
	for k, v := range fields {
		body[k] = v
	}
	return entityOf(t, p.propose(t, "CND-1", body, http.StatusCreated, ""), "plan")
}

// The builder is the first agent installed, the checker the first of
// another vendor; neither is one that is not installed, nor one no vendor is
// known of while another will do.
func TestStartPicksABuilderAndACheckerOfAnotherVendor(t *testing.T) {
	gone := made("gone", "Gone")
	gone.Command = []string{"/no/such/agent"}
	p := newPlanTest(t, nil, gone, made("one", "Acme"), made("two", "Acme"), made("three", "Other"))
	if b, c, one := p.startOf(t); b != "one" || c != "three" || one {
		t.Fatalf("start: %s, %s, %v", b, c, one)
	}
	p.expect(t, "GET", "/api/dispatch/tickets/CND-9/start", nil, http.StatusNotFound, "not_found")
	p.expect(t, "GET", "/api/dispatch/tickets/CND-1/start?x=1", nil, http.StatusBadRequest, "invalid_request")
}

// With one vendor's agents alone the checker is the builder's agent again.
func TestStartWithOneVendorChecksWithTheSameAgent(t *testing.T) {
	p := newPlanTest(t, nil, made("one", "Acme"), made("two", "Acme"))
	if b, c, one := p.startOf(t); b != "one" || c != "one" || !one {
		t.Fatalf("start: %s, %s, %v", b, c, one)
	}
}

// The builder is the agent a person last launched in the project's folder:
// not one launched elsewhere since, and not a crew's member.
func TestStartBuildsWithTheAgentLastUsedInTheProject(t *testing.T) {
	p := newPlanTest(t, nil, made("one", "Acme"), made("two", "Other"), made("three", "Third"))
	in := func(agent, cwd string) {
		t.Helper()
		if resp, out := p.do("POST", "/api/sessions", adminToken, map[string]any{"agentId": agent, "cwd": cwd}); resp.StatusCode != http.StatusCreated {
			t.Fatalf("launch: %d %v", resp.StatusCode, out)
		}
	}
	in("one", p.repo)
	in("two", p.repo)
	in("three", p.root)
	if b, c, one := p.startOf(t); b != "two" || c != "one" || one {
		t.Fatalf("start: %s, %s, %v", b, c, one)
	}
}

// An agent known to be signed out is picked for neither.
func TestStartLeavesOutAnAgentSignedOut(t *testing.T) {
	usage := newFakeUsage("codex")
	usage.report = agents.UsageReport{State: agents.UsageSignedOut}
	out := made("out", "Acme")
	no := false
	out.Adapter, out.Probe = "codex", &no
	p := newPlanTestWith(t, nil, []catalog.Agent{out, made("one", "Other"), made("two", "Third")}, withUsageReaders(map[string]*agents.UsageReader{"codex": usage.reader()}))
	if b, _, _ := p.startOf(t); b != "out" {
		t.Fatalf("before its sign-in is read: %s", b)
	}
	p.expect(t, "POST", "/api/capacity/read", map[string]any{"agent": "out"}, http.StatusAccepted, "")
	waitUntil(t, "the agent signed out is left out", func() bool { b, c, _ := p.startOf(t); return b == "one" && c == "two" })
}

// A revision is made of the ready-made crew with none saved: one work task
// and the review of it, which begins beside the work's tests, the plan's setup,
// builds and checks; approved, it launches
// both members' run, and nothing says a crew changed.
func TestAPlanOfTheReadyMadeCrew(t *testing.T) {
	p := newPlanTest(t, nil, made("one", "Acme"), made("two", "Other"))
	t.Cleanup(func() { stopEveryRun(p.srv) })
	r := p.ready(t, map[string]any{
		"setup":  []any{map[string]any{"id": "deps", "argv": []string{"true"}}},
		"builds": []any{map[string]any{"id": "compile", "argv": []string{"true"}}},
		"checks": []any{map[string]any{"id": "test", "argv": []string{"true"}, "timeoutSeconds": 60}, map[string]any{"id": "suite", "argv": []string{"true"}}},
	}, nil)
	if r["crewChanged"] != false || r["crewUpdatedAt"] != nil || r["expectedChecks"] != float64(3) {
		t.Fatalf("the revision: %v", r)
	}
	id := r["id"].(string)
	b, c := p.bodyOf(t, id)
	if len(c.Members) != 2 || c.Members[0].AgentID != "one" || c.Members[1].AgentID != "two" || c.Goal != "Fix the login loop" || c.Cwd != p.repo || b.Base != p.head {
		t.Fatalf("the crew: %+v", c)
	}
	work, review := c.Tasks[0], c.Tasks[1]
	if len(c.Tasks) != 2 || work.Kind != crew.TaskWork || review.Kind != crew.TaskReview || !slices.Equal(review.Needs, []string{work.ID}) ||
		len(work.Checks) != 3 || work.Checks[1].TimeoutSeconds != 60 || c.Manifest == nil || len(c.Manifest.Setup) != 1 {
		t.Fatalf("the tasks: %+v, manifest %+v", c.Tasks, c.Manifest)
	}
	if !review.BesideTests || !work.Checks[0].Builds || work.Checks[1].Builds || work.Checks[2].Builds {
		t.Fatalf("what runs before the check, and what beside it: %+v", c.Tasks)
	}
	if !strings.Contains(review.Instructions, "in ordinary use") {
		t.Fatalf("the checker is not told how a criterion is judged: %s", review.Instructions)
	}
	// A command that names no limit has the longest one: a suite that takes long ends by itself (#1339).
	if hour := crew.TheBounds().CheckTimeoutMax; work.Checks[2].TimeoutSeconds != hour || c.Manifest.Setup[0].TimeoutSeconds != hour {
		t.Fatalf("the limits: %+v, %+v", work.Checks, c.Manifest.Setup)
	}
	if list, _, err := p.srv.crews.List(0, 10); err != nil || len(list) != 0 {
		t.Fatalf("crews saved: %v %v", list, err)
	}
	p.expect(t, "POST", "/api/dispatch/plans/"+id+"/approve", map[string]any{"opId": opID()}, http.StatusOK, "")
	run := entityOf(t, p.expect(t, "POST", "/api/dispatch/tickets/CND-1/launch", map[string]any{"opId": opID(), "plan": id}, http.StatusCreated, ""), "run")
	if run["crewName"] != nil && run["crewName"] != c.Name {
		t.Fatalf("the run: %v", run)
	}
}

// The project's manifest gives the setup and the checks where it has them,
// the plan the rest, and what says whether the work builds where no step of the
// manifest's does.
func TestTheReadyMadeCrewTakesTheProjectsManifest(t *testing.T) {
	p := newPlanTest(t, nil, made("one", "Acme"))
	plan := map[string]any{
		"setup":  []any{map[string]any{"id": "plan-setup", "argv": []string{"true"}}},
		"builds": []any{map[string]any{"id": "plan-build", "argv": []string{"true"}}},
		"checks": []any{map[string]any{"id": "plan-check", "argv": []string{"true"}}},
	}
	for _, tc := range []struct {
		name, manifest string
		file           bool
		setup          string
		checks         []string
	}{
		{"both", `{"schema":1,"setup":[{"id":"own-setup","argv":["true"]}],"verify":[{"id":"own-check","argv":["true"]}]}`, true, "own-setup", []string{"plan-build"}},
		{"setup alone", `{"schema":1,"setup":[{"id":"own-setup","argv":["true"]}]}`, true, "own-setup", []string{"plan-build", "plan-check"}},
		{"checks alone", `{"schema":1,"verify":[{"id":"own-check","argv":["true"]}]}`, false, "plan-setup", []string{"plan-build"}},
		{"its own build", `{"schema":1,"verify":[{"id":"own-check","argv":["true"],"builds":true}]}`, false, "plan-setup", nil},
		{"a step of that name", `{"schema":1,"verify":[{"id":"own-check","argv":["true"]}],"cleanup":[{"id":"plan-build","argv":["true"]},{"id":"plan-build-2","argv":["true"]}]}`, false, "plan-build-3", []string{"plan-build-4"}},
	} {
		commitFile(t, p.repo, "conductor.manifest.json", tc.manifest)
		if !tc.file { // the setup is the plan's
			plan["setup"] = []any{map[string]any{"id": tc.setup, "argv": []string{"true"}}}
		}
		b, c := p.bodyOf(t, p.ready(t, plan, nil)["id"].(string))
		m := c.Manifest
		if tc.file {
			if m == nil || !m.File || b.ManifestFile == nil {
				t.Fatalf("%s: the file is not the crew's manifest: %+v", tc.name, m)
			}
			m = &crew.Manifest{}
			if err := json.Unmarshal(b.ManifestFile.Manifest, m); err != nil {
				t.Fatal(err)
			}
		} else if len(m.Verify) != 1 || m.Verify[0].ID != "own-check" {
			t.Fatalf("%s: the project's checks were lost: %+v", tc.name, m)
		}
		var checks []string
		for _, ch := range c.Tasks[0].Checks {
			checks = append(checks, ch.ID)
		}
		if len(m.Setup) != 1 || m.Setup[0].ID != tc.setup || !slices.Equal(checks, tc.checks) {
			t.Fatalf("%s: setup %+v, checks %v", tc.name, m.Setup, checks)
		}
	}
	commitFile(t, p.repo, "conductor.manifest.json", `{"schema":1,"nonsense":true}`)
	out := p.propose(t, "CND-1", map[string]any{"ready": map[string]any{}}, http.StatusConflict, "invalid")
	if !strings.Contains(out["error"].(map[string]any)["message"].(string), "conductor.manifest.json") {
		t.Fatalf("a broken manifest: %v", out)
	}
}

// Another agent chosen for an approved plan keeps the plan: its tasks, its
// checks and its member who did not change; what was the agent's own
// (arguments, model, account) goes with the agent.
func TestAnotherAgentForAnApprovedPlanKeepsThePlan(t *testing.T) {
	args := made("one", "Acme")
	args.AllowArgs = true
	p := newPlanTest(t, nil, args, made("two", "Other"), made("three", "Third"))
	yes := true
	saved := teamCrew("Mine", "one")
	saved.Yolo = &yes
	saved.Members[0].Args = []string{"--fast"}
	saved.Members = append(saved.Members, crew.Member{Name: "judge", AgentID: "two", Prompt: "Be strict.", Start: crew.Start{When: crew.StartTask}})
	saved.Tasks = append(saved.Tasks, crew.Task{ID: "look", Member: "judge", Kind: crew.TaskReview, Instructions: "Look.", Needs: []string{"build"}})
	base := p.proposed(t, p.saveCrew(t, saved).ID, nil)

	r := p.ready(t, map[string]any{"builder": "three"}, map[string]any{"basedOn": base})
	_, c := p.bodyOf(t, r["id"].(string))
	if c.Members[0].AgentID != "three" || c.Members[0].Args != nil || c.Members[1].AgentID != "two" || c.Members[1].Prompt != "Be strict." ||
		c.Tasks[0].Instructions != "Build it." || len(c.Tasks[0].Checks) != 1 || c.Yolo == nil || !*c.Yolo {
		t.Fatalf("the crew: %+v", c)
	}
	if r["crewChanged"] != false || r["crewUpdatedAt"] != nil || r["crewName"] != "Mine" {
		t.Fatalf("the revision: %v", r)
	}

	// Several builders: which one is not Start's to say.
	saved.Name = "Many"
	saved.Members = append(saved.Members, crew.Member{Name: "second", AgentID: "one", Start: crew.Start{When: crew.StartTask}})
	saved.Tasks = append(saved.Tasks, crew.Task{ID: "docs", Member: "second", Kind: crew.TaskWork, Instructions: "Write."})
	many := p.proposed(t, p.saveCrew(t, saved).ID, nil)
	p.propose(t, "CND-1", map[string]any{"ready": map[string]any{"builder": "three"}, "basedOn": many}, http.StatusConflict, "invalid")
}

func TestAReadyMadeCrewIsRefused(t *testing.T) {
	p := newPlanTest(t, nil, made("one", "Acme"))
	for _, tc := range []struct {
		body   map[string]any
		status int
		code   string
	}{
		{map[string]any{"crew": "team", "ready": map[string]any{}}, http.StatusBadRequest, "invalid_request"},
		{map[string]any{"ready": map[string]any{"builder": "nobody"}}, http.StatusConflict, "invalid"},
		{map[string]any{"ready": map[string]any{"builder": "shell"}}, http.StatusConflict, "invalid"},
		{map[string]any{"ready": map[string]any{"checks": []any{map[string]any{"id": "x", "argv": []string{}}}}}, http.StatusConflict, "invalid"},
		{map[string]any{"ready": map[string]any{}, "basedOn": "0123456789abcdef"}, http.StatusNotFound, "not_found"},
	} {
		p.propose(t, "CND-1", tc.body, tc.status, tc.code)
	}
}
