package api

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/agents"
	"github.com/rocksolidlabs/conductor/internal/brakeman"
	"github.com/rocksolidlabs/conductor/internal/capacity"
	"github.com/rocksolidlabs/conductor/internal/catalog"
	"github.com/rocksolidlabs/conductor/internal/config"
	"github.com/rocksolidlabs/conductor/internal/crew"
	"github.com/rocksolidlabs/conductor/internal/dispatch"
)

// A plan request (#1333): the draft of a ticket's plan, by Brakeman or, where
// it may not, by the builder's agent under the same read-only rules.

// planDesk is a server with Brakeman's scripted agents, the project CND in
// a repository and its ticket CND-1; the project OTH has the ticket OTH-1.
type planDesk struct {
	*bkEnv
	repo string
}

func newPlanDesk(t *testing.T, more ...catalog.Agent) *planDesk {
	t.Helper()
	e := newTestEnvAgents(t, func(c *config.Config) { c.Yolo = true }, slog.New(slog.NewTextHandler(io.Discard, nil)), append(bkAgents(), more...))
	p := &planDesk{bkEnv: bkEnvOf(t, e), repo: filepath.Join(e.root, "repo")}
	planRepo(t, p.repo)
	e.newDispatchProject(t, "CND", map[string]any{"cwd": p.repo})
	e.newDispatchTicket(t, "CND", "Fix the login loop", map[string]any{"description": "It loops."})
	e.newDispatchProject(t, "OTH", map[string]any{"cwd": e.root})
	e.newDispatchTicket(t, "OTH", "Another", nil)
	// A crew elsewhere under the root, whose folder a Brakeman turn reads.
	if _, err := e.srv.crews.Create(crew.Crew{Name: "elsewhere", Goal: "g", Cwd: e.root, Where: crew.WhereServer, Isolation: crew.IsolationNone,
		Members: []crew.Member{{Name: "lead", AgentID: "cat", Start: crew.Start{When: crew.StartImmediately}}}}); err != nil {
		t.Fatal(err)
	}
	return p
}

// With yolo on, nobody is asked whether the planner may trust the project's
// folder either: it stays read-only, and its agent finds the trust where it looks
// for it.
func TestAPlannersTrustGoesWithYolo(t *testing.T) {
	for planner, trusts := range map[string]func(t *testing.T, home, repo string, command []string) bool{
		"bk": func(t *testing.T, home, repo string, _ []string) bool { return claudeTrusts(t, home, repo) },
		"bkcodex": func(_ *testing.T, _, repo string, command []string) bool {
			return slices.Contains(command, `projects={"`+repo+`"={trust_level="trusted"}}`)
		},
	} {
		p := newPlanDesk(t)
		home := os.Getenv("HOME")
		claudeSettings(t, home)
		_, _, l := p.turnSession(t, p.plan(t, planner)["id"].(string))
		if info := l.Info(); info.Yolo || !trusts(t, home, realRoot(t, p.repo), info.Command) {
			t.Errorf("%s: yolo %v, its folder not trusted: %q", planner, info.Yolo, info.Command)
		}
	}
}

// plan asks for CND-1's plan and answers the request.
func (p *planDesk) plan(t *testing.T, planner string) map[string]any {
	t.Helper()
	status, req := p.ask(t, "plan", map[string]any{"subjects": []string{"ticket:CND-1"}, "planner": planner, "builder": "bk", "checker": "cat"})
	if status != http.StatusCreated || req["builder"] != "bk" || req["checker"] != "cat" {
		t.Fatalf("ask: %d %v", status, req) // who builds and who checks, kept for whoever approves the plan
	}
	return req
}

// readAs reads path as the turn: its token, its session named.
func (p *planDesk) readAs(t *testing.T, sid, tok, path string) int {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, p.http.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set(brakemanSessionHeader, sid)
	resp, err := p.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func planBriefOf(ticket string) map[string]any {
	return map[string]any{"schema": brakeman.BriefSchema, "title": "A plan", "summary": "The loop is in the redirect.",
		"items": []any{map[string]any{"kind": brakeman.ItemDraftPlan, "ticket": "ticket:" + ticket, "acceptance": "- It does not loop.",
			"approach": "Fix the redirect.", "checks": []any{map[string]any{"id": "test", "argv": []string{"touch", "ran"}}}}}}
}

// With Brakeman off the builder's agent drafts it: in the project's folder,
// read-only, never with yolo, reading no other folder; it sees its
// project's tickets and none of Conductor's other records; and its draft is
// kept and changes nothing.
func TestAStandInDraftsThePlanReadOnly(t *testing.T) {
	p := newPlanDesk(t)
	req := p.plan(t, "bk")
	id := req["id"].(string)
	if req["planner"] != "bk" {
		t.Fatalf("the request: %v", req)
	}
	sid, tok, l := p.turnSession(t, id)
	info := l.Info()
	if info.Cwd != p.repo || info.Yolo || info.Name != "CND-1 plan · "+id {
		t.Fatalf("the turn: %s in %s, yolo %v", info.Name, info.Cwd, info.Yolo)
	}
	if !slices.ContainsFunc(info.Command, func(a string) bool { return strings.HasPrefix(a, "--disallowedTools=") && strings.Contains(a, "Bash") }) ||
		slices.ContainsFunc(info.Command, func(a string) bool { return strings.HasPrefix(a, "--add-dir") }) {
		t.Fatalf("argv %q", info.Command)
	}
	p.waitState(t, id, brakeman.StateRunning)
	status, out := p.readRequest(t, sid, tok)
	told := entityOf(t, out, "request")
	perm, vis := told["permissions"].(map[string]any), told["visibility"].(map[string]any)
	if status != http.StatusOK || perm["draft"] != true || perm["propose"] != false || vis["dispatch"] != true || vis["runs"] != false || vis["sessions"] != false {
		t.Fatalf("the request as told: %d %v", status, told)
	}
	for path, want := range map[string]int{"tickets/CND-1": http.StatusOK, "tickets/OTH-1": http.StatusForbidden} {
		if status := p.readAs(t, sid, tok, "/api/dispatch/"+path); status != want {
			t.Errorf("%s: %d", path, status)
		}
	}
	if status := p.readAs(t, sid, tok, "/api/runs"); status != http.StatusForbidden {
		t.Errorf("the turn reads the runs: %d", status)
	}
	if status, out := p.submit(t, sid, tok, "b-0", planBriefOf("OTH-1")); status != http.StatusUnprocessableEntity && status != http.StatusBadRequest {
		t.Fatalf("another ticket's plan: %d %v", status, out)
	}
	if status, out := p.submit(t, sid, tok, "b-1", planBriefOf("CND-1")); status != http.StatusCreated {
		t.Fatalf("the plan: %d %v", status, out)
	}
	p.waitState(t, id, brakeman.StateBriefed)
	tk, err := p.srv.dispatch.Ticket(t.Context(), "CND-1")
	if err != nil || tk.Acceptance != "" {
		t.Fatalf("the ticket's done lines changed: %q %v", tk.Acceptance, err)
	}
	if plans, err := p.srv.dispatch.Plans(t.Context(), "CND-1"); err != nil || len(plans) != 0 {
		t.Fatalf("plans: %v %v", plans, err)
	}
	// It is approved on its ticket, never made work here.
	p.expect(t, "POST", "/api/brakeman/requests/"+id+"/items/0/make", map[string]any{"opId": opID()}, http.StatusBadRequest, "invalid_draft")
}

// The pieces of a very big ticket, kept beside its plan, are made by a person, one
// press each: tickets of their own under the one they are of, in their order, and
// the ticket itself can still be started whole.
func TestAVeryBigTicketsPiecesAreMadeUnderIt(t *testing.T) {
	p := newPlanDesk(t)
	id := p.plan(t, "bk")["id"].(string)
	sid, tok, _ := p.turnSession(t, id)
	p.waitState(t, id, brakeman.StateRunning)
	brief := planBriefOf("CND-1")
	piece := func(title string, blocks ...int) map[string]any {
		return map[string]any{"kind": brakeman.ItemDraftTicket, "project": "CND", "title": title, "acceptance": "- " + title + " works.", "blocks": blocks}
	}
	brief["items"] = append(brief["items"].([]any), piece("The redirect", 2), piece("The session"))
	if status, out := p.submit(t, sid, tok, "b-1", brief); status != http.StatusCreated {
		t.Fatalf("the plan: %d %v", status, out)
	}
	p.waitState(t, id, brakeman.StateBriefed)
	if n := len(p.children(t, "CND-1")); n != 0 {
		t.Fatalf("%d tickets before anybody pressed", n)
	}
	for _, item := range []string{"1", "2"} {
		p.expect(t, "POST", "/api/brakeman/requests/"+id+"/items/"+item+"/make", map[string]any{"opId": opID()}, http.StatusCreated, "")
	}
	if got := p.children(t, "CND-1"); !slices.Equal(got, []string{"CND-2 The redirect", "CND-3 The session"}) {
		t.Fatalf("its pieces: %q", got)
	}
	tk, err := p.srv.dispatch.Ticket(t.Context(), "CND-3")
	if err != nil || len(tk.Relations) != 1 || tk.Relations[0].Kind != dispatch.RelationBlocks {
		t.Fatalf("the order between them: %+v %v", tk.Relations, err)
	}
}

// children are the tickets under key, each its key and its title.
func (p *planDesk) children(t *testing.T, key string) []string {
	t.Helper()
	page, err := p.srv.dispatch.Children(t.Context(), key, 50, "")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, tk := range page.Tickets {
		out = append(out, tk.Key+" "+tk.Title)
	}
	return out
}

// Turned on and off, Brakeman's switch does not end a stand-in's turn, and
// its own requests still wait on the switch.
func TestBrakemansSwitchLeavesAStandInsPlan(t *testing.T) {
	p := newPlanDesk(t)
	id := p.plan(t, "bk")["id"].(string)
	p.turnSession(t, id)
	p.waitState(t, id, brakeman.StateRunning)
	p.enable(t, "bk", nil)
	own := p.briefing(t)
	p.configure(t, func(c map[string]any) { c["enabled"] = false })
	p.waitState(t, own, brakeman.StateCancelled)
	if r, err := p.desk.st.Get(id); err != nil || r.State != brakeman.StateRunning {
		t.Fatalf("the plan: %+v %v", r, err)
	}
	p.expect(t, "POST", "/api/brakeman/requests", map[string]any{"opId": opID(), "kind": "briefing"}, http.StatusConflict, "brakeman_off")
}

// With Brakeman on it drafts the plan itself, in the project's folder; for a
// project outside its scope the builder's agent does.
func TestBrakemanDraftsThePlanWhereItMay(t *testing.T) {
	p := newPlanDesk(t)
	p.enable(t, "bk", nil)
	req := p.plan(t, "bkfixed")
	if req["planner"] != nil {
		t.Fatalf("Brakeman on: %v", req)
	}
	_, _, l := p.turnSession(t, req["id"].(string))
	if i := l.Info(); i.Cwd != p.repo || i.AgentID != "bk" || i.Name != "Brakeman · "+req["id"].(string) {
		t.Fatalf("the turn: %+v", i)
	}
	p.configure(t, func(c map[string]any) { c["scope"].(map[string]any)["projects"] = []string{"OTH"} })
	if req := p.plan(t, "bk"); req["planner"] != "bk" {
		t.Fatalf("outside its scope: %v", req)
	}
}

// A builder that cannot write a plan, for want of a read-only mode or of
// Conductor's tools, has another agent write it: the checker where that one can,
// else the first installed that can. The crew's two stay as they were picked.
func TestAnotherAgentWritesThePlanOfABuilderThatCannot(t *testing.T) {
	p := newPlanDesk(t, planWriters(t)...)
	for checker, want := range map[string]string{"codex-x": "codex-x", "cat": "claude-x", "": "claude-x"} {
		status, req := p.ask(t, "plan", map[string]any{"subjects": []string{"ticket:CND-1"}, "planner": "cat", "builder": "cat", "checker": checker})
		if got, _ := req["checker"].(string); status != http.StatusCreated || req["planner"] != want || req["builder"] != "cat" || got != checker {
			t.Errorf("checked by %q: %d %v", checker, status, req)
		}
	}
}

// planWriters are agents installed here that can write a plan.
func planWriters(t *testing.T) []catalog.Agent {
	t.Helper()
	return []catalog.Agent{
		{ID: "claude-x", Name: "Claude X", Command: []string{versionScript(t, "claude", "2.1.287 (Claude Code)")}, Adapter: "claude", AllowArgs: true},
		{ID: "codex-x", Name: "Codex X", Command: []string{versionScript(t, "codex", "codex-cli 0.179.0")}, Adapter: "codex", AllowArgs: true},
	}
}

// A plan is written by the agent asked for, else by the crew's checker, else by
// the first that can: each only where it is installed, and signed in to the login
// a plan's turn runs on, its own, whatever its default account is.
func TestWhoWritesAPlanIsSignedInWhereItRuns(t *testing.T) {
	claude, codex, turn := newFakeUsage("claude"), newFakeUsage("codex"), &turnClock{now: time.Now()}
	var clock capacity.Clock = turn
	capacityClock.Store(&clock)
	t.Cleanup(func() { capacityClock.Store(nil) })
	e := capEnv(t, nil, nil, claude, codex, planWriters(t))
	writes := func(asked, checker, want string) bool {
		return e.srv.planner(t.Context(), asked, checker, "CND-1") == want
	}
	for _, c := range [][3]string{{"codex-x", "claude-x", "codex-x"}, {"cat", "codex-x", "codex-x"}, {"cat", "ghost", "claude-x"}, {"ghost", "codex-x", "codex-x"}, {"nobody", "codex-x", "nobody"}} {
		if !writes(c[0], c[1], c[2]) {
			t.Errorf("asked of %s, checked by %s: %s writes it", c[0], c[1], e.srv.planner(t.Context(), c[0], c[1], "CND-1"))
		}
	}
	builds := func(id string) bool {
		return slices.ContainsFunc(e.srv.startable(t.Context(), ""), func(a catalog.Agent) bool { return a.ID == id })
	}
	// signs reads agent's sign-in on account, in or out as state says.
	signs := func(u *fakeUsage, agent, account, state string) {
		t.Helper()
		u.set(func(f *fakeUsage) { f.report.State = state })
		turn.add(capacity.MinInterval)
		readNow(t, e, agent, account, false)
		waitUntil(t, agent+" on "+account+" is read", func() bool { return viewOfKey(t, e, "agent="+agent+"&account="+account)["state"] == state })
	}
	use := func(adapter, account string) {
		t.Helper()
		e.expect(t, "PUT", "/api/accounts/defaults/"+adapter, map[string]any{"account": account, "expectedRev": accountsRev(t, e)}, http.StatusOK, "")
	}
	signs(codex, "codex-x", "default", agents.UsageSignedOut)
	if !writes("cat", "codex-x", "claude-x") || !writes("codex-x", "cat", "claude-x") {
		t.Error("an agent signed out writes the plan")
	}
	// Read again meanwhile, it stays as it was last read.
	gate, read := make(chan struct{}), make(chan struct{})
	codex.set(func(f *fakeUsage) { f.gate = gate })
	turn.add(capacity.MinInterval)
	go func() {
		defer close(read)
		e.call(t, "POST", "/api/capacity/read", map[string]any{"agent": "codex-x", "account": "default"})
	}()
	waitUntil(t, "codex-x is being read", func() bool { return viewOfKey(t, e, "agent=codex-x&account=default")["state"] == capacity.StateReading })
	if !writes("cat", "codex-x", "claude-x") {
		t.Error("an agent signed out writes the plan while it is read again")
	}
	codex.set(func(f *fakeUsage) { f.gate = nil })
	close(gate)
	<-read
	work := addAccount(t, e, "codex", "Work")
	signs(codex, "codex-x", work, agents.UsageOK)
	use("codex", work)
	if !builds("codex-x") || !writes("cat", "codex-x", "claude-x") {
		t.Error("an agent signed in to its default account alone writes the plan, or does not build")
	}
	signs(claude, "claude-x", "default", agents.UsageOK)
	work = addAccount(t, e, "claude", "Work")
	signs(claude, "claude-x", work, agents.UsageSignedOut)
	use("claude", work)
	if builds("claude-x") || !writes("claude-x", "", "claude-x") {
		t.Error("an agent signed out of its default account alone does not write the plan, or builds")
	}
	// Nobody is left that can: that is said, and nothing is asked for.
	signs(claude, "claude-x", "default", agents.UsageSignedOut)
	e.newDispatchProject(t, "CND", map[string]any{"cwd": e.root})
	e.newDispatchTicket(t, "CND", "Fix the login loop", nil)
	for _, asked := range []string{"codex-x", "ghost", ""} {
		out := e.expect(t, "POST", "/api/brakeman/requests", map[string]any{"opId": opID(), "kind": "plan", "subjects": []string{"ticket:CND-1"}, "planner": asked}, http.StatusConflict, "no_planner")
		if words := fmt.Sprint(out); !strings.Contains(words, "signed in to its own login") {
			t.Errorf("why no agent writes it, asked of %q: %s", asked, words)
		}
	}
}

// With no agent that can write one a plan is refused, and why is said; so is
// one by an agent or for a ticket that is not there; and only a plan request
// names an agent.
func TestAPlanIsRefusedWithoutAReadOnlyAgent(t *testing.T) {
	p := newPlanDesk(t)
	ask := func(kind, ticket, planner string) map[string]any {
		return map[string]any{"opId": opID(), "kind": kind, "subjects": []string{"ticket:" + ticket}, "planner": planner}
	}
	p.expect(t, "POST", "/api/brakeman/requests", ask("plan", "CND-1", "nothere"), http.StatusConflict, "no_planner")
	p.expect(t, "POST", "/api/brakeman/requests", ask("plan", "CND-9", "bk"), http.StatusNotFound, "not_found")
	p.enable(t, "bk", nil)
	p.expect(t, "POST", "/api/brakeman/requests", ask("explain", "CND-1", "bk"), http.StatusBadRequest, "invalid_request")

	none := newTestEnvAgents(t, func(*config.Config) {}, slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	none.newDispatchProject(t, "CND", map[string]any{"cwd": none.root})
	none.newDispatchTicket(t, "CND", "Fix the login loop", nil)
	out := none.expect(t, "POST", "/api/brakeman/requests", ask("plan", "CND-1", "cat"), http.StatusConflict, "no_planner")
	if words := fmt.Sprint(out); !strings.Contains(words, "no agent that is installed and signed in here can write a plan: the agent cat does not register Conductor's MCP server") {
		t.Errorf("why no agent writes it: %s", words)
	}
}

// A draft plan within its bounds is a revision the propose route takes.
func TestADraftPlansBoundsAreARevisions(t *testing.T) {
	if n := brakeman.MaxDraftLeftOut + brakeman.MaxDraftApproach + 2*brakeman.MaxDraftQuestions*brakeman.MaxDraftQuestion; n+200 > dispatch.MaxPlanConstraints {
		t.Errorf("a plan's words come to %d bytes of the constraints' %d", n, dispatch.MaxPlanConstraints)
	}
	if brakeman.MaxDraftAcceptance > dispatch.MaxAcceptance {
		t.Error("the done lines do not fit a ticket's")
	}
	p := newPlanTest(t, nil, made("one", "Acme"), made("two", "Other"))
	argv := make([]string, brakeman.MaxDraftArgv)
	for i := range argv {
		argv[i] = strings.Repeat("a", brakeman.MaxDraftArgvBytes/len(argv))
	}
	commands := func(id string) (out []any) {
		for i := range brakeman.MaxDraftCommands {
			out = append(out, map[string]any{"id": id + strconv.Itoa(i), "argv": argv})
		}
		return out
	}
	half := brakeman.MaxDraftCommands / 2
	p.ready(t, map[string]any{"builds": commands("build-")[:half], "checks": commands("check-")[half:], "setup": commands("setup-")}, nil)
}
