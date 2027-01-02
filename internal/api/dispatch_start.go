package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/rocksolidlabs/conductor/internal/capacity"
	"github.com/rocksolidlabs/conductor/internal/catalog"
	"github.com/rocksolidlabs/conductor/internal/crew"
	"github.com/rocksolidlabs/conductor/internal/dispatch"
	"github.com/rocksolidlabs/conductor/internal/gitcli"
	"github.com/rocksolidlabs/conductor/internal/journal"
	"github.com/rocksolidlabs/conductor/internal/session"
)

// Start on a ticket (#1333): the crew a ticket's work starts with when no
// person has saved one, a builder and a checker of another vendor, with one
// work task and the review of it, which begins beside the work's tests
// (crew.Task.BesideTests). The server makes it as a plan revision
// asks for it (dispatch.PlanReady) and saves none: the revision keeps its
// own copy, as it does of a saved crew. Its updatedAt is zero, which no saved
// crew's is, and by that the reads know it (planReplies.crewChanged).

// The ready-made crew's members and tasks.
const (
	readyName    = "Builder and checker"
	readyBuilder = "builder"
	readyChecker = "checker"
	readyWork    = "build"
	readyReview  = "check"
)

const (
	readyWorkText = "Do what the ticket asks: .conductor/ticket.md has its description, its acceptance criteria and its constraints. " +
		"Read the repository's own instructions first. Meet every acceptance criterion and build nothing the ticket does not ask for. " +
		"Test what you change, commit it, and say in your result how each criterion is met, what you left and what you did not check. " +
		"When the review asks for changes, this task is done again: answer each finding."
	readyReviewText = "Review the result at HEAD against the acceptance criteria in .conductor/ticket.md, and change nothing. " +
		"Read the change and run what you need to judge each criterion in ordinary use. Approve when every criterion is met. " +
		"Ask for changes only for a criterion that is not met, a break a person would meet or a security hole, " +
		"with a finding for each that names its file and line. Anything else, " +
		"a case that needs several rare things at once among it, is a finding of your approval."
)

// startReply is who builds and who checks a ticket when nobody chose.
type startReply struct {
	// Builder and Checker are catalog agents' ids, "" when no agent is
	// installed.
	Builder string `json:"builder"`
	Checker string `json:"checker"`
	// OneVendor says no agent of another vendor than the builder's is
	// installed and signed in: the checker is a fresh session of the
	// builder's agent.
	OneVendor bool `json:"oneVendor"`
	// OfferRules says the project has no rules file at its top and nobody
	// has answered the offer to write one (offersRules).
	OfferRules bool `json:"offerRules"`
	startFolder
}

// startFolder is what a ticket's Start shows of the project's folder beside who
// builds and checks there.
type startFolder struct {
	// Before is what the newest plan approved in the project has Conductor run, and
	// its ticket: a person sees and corrects it once, and it holds for the tickets
	// after. None before the first.
	Before *startBefore `json:"before,omitempty"`
	// Manifest says conductor.manifest.json is in the newest commit: it names what
	// it runs itself.
	Manifest bool `json:"manifest,omitempty"`
	// Offered are files in the folder that git does not keep, and so no fresh copy
	// has: a plan may name them (dispatch.PlanReady.Files).
	Offered []string `json:"offered,omitempty"`
	// FirstCommit says the folder has no commit yet, and that the operator's
	// approval makes it.
	FirstCommit bool `json:"firstCommit,omitempty"`
}

type startBefore struct {
	Ticket string `json:"ticket"`
	dispatch.PlanReady
}

const (
	maxOffered = 8
	offerWait  = 5 * time.Second
)

// envSample is the end of the name of an .env that shows others what to write: git keeps
// it, or will with the folder's first commit.
var envSample = regexp.MustCompile(`\.(example|sample|template|dist|defaults?)$`)

// startFolder reads what Start shows of the project's folder. A folder that cannot be
// used has nothing to show here: the start says why.
func (s *Server) startFolder(ctx context.Context, ds *dispatch.Store, pv dispatch.ProjectView) (startFolder, error) {
	var out startFolder
	ready, ticket, err := ds.LastReady(ctx, pv.Project.ID)
	if err != nil {
		return out, err
	}
	if ticket != "" {
		out.Before = &startBefore{ticket, ready}
	}
	cwd, err := s.resolveCwd(s.planCwd(pv, crew.Crew{}))
	if err != nil {
		return out, nil
	}
	if st, err := gitState(ctx, cwd); err == nil {
		out.FirstCommit = st.New
	}
	_, err = gitcli.Run(ctx, cwd, "rev-parse", "--verify", "--quiet", "HEAD:./"+planManifestFile)
	out.Manifest = err == nil
	out.Offered = offeredFiles(ctx, cwd)
	return out, nil
}

// offeredFiles are files in cwd that git does not keep, those nearest to it first: an
// .env it has not been told of, and what it ignores. A whole folder that git ignores is
// passed over: what is in it was installed, or built. So is a link, whose file may lie
// anywhere: a person names it.
func offeredFiles(ctx context.Context, cwd string) []string {
	ctx, cancel := context.WithTimeout(ctx, offerWait)
	defer cancel()
	var files []string
	for _, of := range [][]string{{"--", ":(glob)**/.env", ":(glob)**/.env.*"}, {"--ignored", "--directory"}} {
		out, err := gitcli.Run(ctx, cwd, append([]string{"ls-files", "-z", "--others", "--exclude-standard"}, of...)...)
		if err != nil {
			return nil
		}
		files = append(files, strings.Split(out, "\x00")...)
	}
	files = slices.DeleteFunc(files, func(f string) bool {
		fi, err := os.Lstat(filepath.Join(cwd, f))
		return err != nil || !fi.Mode().IsRegular() || envSample.MatchString(f)
	})
	slices.SortStableFunc(files, func(a, b string) int { return strings.Count(a, "/") - strings.Count(b, "/") })
	return files[:min(len(files), maxOffered)]
}

// handleDispatchStart answers who builds and who checks the ticket's
// ready-made crew when nobody chose, whether Start offers to have the
// project's rules written first, and what it shows of the project's folder:
// {start: {builder, checker, oneVendor, offerRules, before?, manifest?,
// offered?, firstCommit?}};
// 404 not_found; 400 invalid_request for any parameter.
func (s *Server) handleDispatchStart(w http.ResponseWriter, r *http.Request) {
	ds, ok := s.dispatchStore(w)
	if !ok {
		return
	}
	key, ok := ticketKey(w, r)
	if !ok || !noQuery(w, r) {
		return
	}
	if _, err := ds.Ticket(r.Context(), key); err != nil {
		s.dispatchError(w, "ticket", err)
		return
	}
	project, _, _ := dispatch.ParseKey(key)
	pv, err := ds.Project(r.Context(), project)
	if err != nil {
		s.dispatchError(w, "project", err)
		return
	}
	start := s.startAgents(r.Context(), pv, "")
	start.OfferRules = s.offersRules(r.Context(), pv)
	if start.startFolder, err = s.startFolder(r.Context(), ds, pv); err != nil {
		s.dispatchError(w, "project's newest plan", err)
		return
	}
	writeDispatch(w, http.StatusOK, map[string]any{"start": start})
}

// startAgents picks who builds and who checks in the project pv, of the
// agents installed and not known to be signed out: the builder the one
// given, else the one a person last launched in the project's folder, else
// the first whose vendor is known, else the first; the checker the first of
// another vendor, else the builder's agent again.
func (s *Server) startAgents(ctx context.Context, pv dispatch.ProjectView, builder string) startReply {
	agents := s.startable(ctx, "")
	find := func(ok func(catalog.Agent) bool) string {
		if i := slices.IndexFunc(agents, ok); i >= 0 {
			return agents[i].ID
		}
		return ""
	}
	if builder == "" {
		builder = cmp.Or(
			s.lastUsedIn(cmp.Or(pv.Project.Cwd, s.cfg.DefaultCwd), agents),
			find(func(a catalog.Agent) bool { return a.MadeBy() != "" }),
			find(func(catalog.Agent) bool { return true }),
		)
	}
	var vendor string
	if a, ok := s.Catalog().Get(builder); ok {
		vendor = a.MadeBy()
	}
	checker := find(func(a catalog.Agent) bool { return a.MadeBy() != "" && a.MadeBy() != vendor })
	return startReply{Builder: builder, Checker: cmp.Or(checker, builder), OneVendor: checker == ""}
}

// startable is the catalog's agents a ticket's crew may start with, in its
// order: never the shell, installed and the program they name (as a launch
// checks, checkLaunch), and not signed out of account ("" for each one's
// default) as its usage was last read. One whose sign-in was never read
// counts as signed in: this reads nothing.
func (s *Server) startable(ctx context.Context, account string) []catalog.Agent {
	cat := s.Catalog()
	var members []crew.Member
	for _, a := range cat.List() {
		if a.ID != catalog.ShellID && len(a.Command) > 0 {
			members = append(members, crew.Member{Name: a.ID, AgentID: a.ID})
		}
	}
	installed, identity := s.installedFor(ctx, cat, members), s.identityFor(ctx, cat, members)
	var out []catalog.Agent
	for _, m := range members {
		a, _ := cat.Get(m.AgentID)
		if checkLaunch([]crew.Member{m}, cat, installed, identity) == nil && !s.signedOut(ctx, a, account) {
			out = append(out, a)
		}
	}
	return out
}

// signedOut reports whether the agent's usage, as last read on the account
// ("" for its default one), says it is signed out: a reading under way says
// nothing yet.
func (s *Server) signedOut(ctx context.Context, a catalog.Agent, account string) bool {
	if s.capacity == nil {
		return false
	}
	latest := func(k capacity.Key) capacity.View {
		v, last := s.capacity.cache.Latest(k)
		v.State = cmp.Or(last, v.State)
		return v
	}
	v, aerr := s.capacity.viewOf(ctx, a, capacityQuery{account: account, launch: "managed", held: true}, latest)
	return aerr == nil && v.State == capacity.StateSignedOut
}

// lastUsedIn is which of agents a person last launched in the folder dir or
// one within it, by the sessions' records; "" for none. A crew's members
// are the crew's choice, and count for nothing.
func (s *Server) lastUsedIn(dir string, agents []catalog.Agent) string {
	folder, err := s.resolveCwd(dir)
	if err != nil || s.sessionRecords == nil {
		return ""
	}
	for after := ""; ; {
		page, err := s.sessionRecords.List(after, journal.MaxPage)
		if err != nil {
			s.log.Warn("the sessions' records could not be read for a ticket's builder", "err", err)
			return ""
		}
		for _, r := range page.Records {
			if r.Kind == string(session.KindServer) && r.Crew == nil && folderWithin(r.Cwd, folder) &&
				slices.ContainsFunc(agents, func(a catalog.Agent) bool { return a.ID == r.Agent.ID }) {
				return r.Agent.ID
			}
		}
		if after = page.Next; after == "" {
			return ""
		}
	}
}

// readyCrew is the crew a proposal asks for with ready: made fresh, or, with
// fresh false, a revision's own with other agents.
type readyCrew struct {
	crew.Crew
	fresh         bool
	setup, checks []crew.Check
	says          *dispatch.PlanReady // what it has Conductor run: the request's, else the revision's it is based on
}

// readyCrew makes the crew the request's ready asks for, on the ticket key,
// all but what the project's manifest at the base decides (checked).
func (s *Server) readyCrew(ctx context.Context, ds *dispatch.Store, key string, req dispatch.PlanRequest) (*readyCrew, *apiError) {
	if req.Crew != "" {
		return nil, newAPIError(http.StatusBadRequest, "invalid_request", "crew names a saved crew and ready asks for a ready-made one: send one of them")
	}
	invalid := func(format string, args ...any) *apiError {
		return newAPIError(http.StatusConflict, dispatch.RefusalInvalid, fmt.Sprintf(format, args...))
	}
	failed := func(what string, err error) *apiError {
		if errors.Is(err, dispatch.ErrNotFound) {
			return newAPIError(http.StatusNotFound, "not_found", "no "+what)
		}
		s.log.Error("a ready-made crew could not be made", "what", what, "err", err)
		return newAPIError(http.StatusInternalServerError, "store_failed", "could not read the "+what)
	}
	tk, err := ds.Ticket(ctx, key)
	if err != nil {
		return nil, failed("ticket "+key, err)
	}
	ask := *req.Ready
	for _, id := range []string{ask.Builder, ask.Checker} {
		if id == catalog.ShellID {
			return nil, invalid("the shell is no agent: it neither builds nor checks")
		}
	}
	out := &readyCrew{fresh: true, says: req.Ready, setup: crewChecks(ask.Setup), checks: crewChecks(ask.Builds)}
	for i := range out.checks {
		out.checks[i].Builds = true
	}
	out.checks = append(out.checks, crewChecks(ask.Checks)...)
	id := "ticket-" + strings.ToLower(key)
	if req.BasedOn != "" {
		v, err := ds.Plan(ctx, req.BasedOn)
		if err != nil {
			return nil, failed("plan revision "+req.BasedOn, err)
		}
		if v.TicketID != tk.ID {
			return nil, newAPIError(http.StatusNotFound, "not_found", "the plan revision "+req.BasedOn+" is not "+key+"'s")
		}
		if !v.BodyHere {
			return nil, invalid("revision %d was made on another machine, which keeps its crew", v.N)
		}
		var b dispatch.PlanBody
		if err := json.Unmarshal(v.Body, &b); err != nil {
			return nil, failed("plan revision "+req.BasedOn, err)
		}
		if err := json.Unmarshal(b.Crew, &out.Crew); err != nil {
			return nil, failed("plan revision "+req.BasedOn, err)
		}
		builder, checker := pairOf(out.Crew)
		if builder == nil || checker == nil {
			return nil, invalid("the crew %s of revision %d is not one builder and one checker: revise it with a saved crew", out.Name, v.N)
		}
		if out.fresh = ask.Fresh(); !out.fresh {
			out.says = b.Ready
			moved := giveTo(builder, ask.Builder)
			if giveTo(checker, ask.Checker) || moved {
				// No longer the crew it was saved as.
				out.ID, out.Origin = id, ""
				out.CreatedAt, out.UpdatedAt = tk.CreatedAt, crew.Crew{}.UpdatedAt
			}
			return out, nil
		}
		ask.Builder, ask.Checker = cmp.Or(ask.Builder, builder.AgentID), cmp.Or(ask.Checker, checker.AgentID)
	}
	if ask.Builder == "" || ask.Checker == "" {
		project, _, _ := dispatch.ParseKey(key)
		pv, err := ds.Project(ctx, project)
		if err != nil {
			return nil, failed("project "+project, err)
		}
		pick := s.startAgents(ctx, pv, ask.Builder)
		ask.Builder, ask.Checker = pick.Builder, cmp.Or(ask.Checker, pick.Checker)
	}
	if ask.Builder == "" {
		return nil, invalid("no agent is installed and signed in on this server")
	}
	byTask := crew.Start{When: crew.StartTask}
	out.Crew = crew.Crew{ID: id, Name: readyName, Goal: tk.Title, Where: crew.WhereServer, Isolation: crew.IsolationWorktree, CreatedAt: tk.CreatedAt,
		Yolo: out.Yolo, Files: ask.Files, CI: ask.CI,
		Members: []crew.Member{
			{Name: readyBuilder, AgentID: ask.Builder, Prompt: "You build what the ticket asks.", Start: byTask},
			{Name: readyChecker, AgentID: ask.Checker, Prompt: "You check another agent's work against the ticket, and change nothing.", Start: byTask},
		},
		Tasks: []crew.Task{
			{ID: readyWork, Member: readyBuilder, Kind: crew.TaskWork, Instructions: readyWorkText},
			{ID: readyReview, Member: readyChecker, Kind: crew.TaskReview, Instructions: readyReviewText, Needs: []string{readyWork}, BesideTests: true},
		}}
	return out, nil
}

// checked gives a fresh ready-made crew its setup and its checks: the
// project's manifest at the base (conductor.manifest.json) where it has
// them, the plan's where it has not, what says whether the work builds for
// itself (buildsBeside). The manifest stays the file's, but one
// with no setup of its own, which the plan then gives, is copied into the
// crew with it. The words say why the crew is refused; the error is git's.
func (rc *readyCrew) checked(ctx context.Context, cwd, base, prefix string) (string, error) {
	if !rc.fresh {
		return "", nil
	}
	_, err := gitcli.Run(ctx, cwd, "rev-parse", "--verify", "--quiet", base+":"+prefix+planManifestFile)
	switch {
	case err == nil:
		m, _, err := crew.ResolveManifest(ctx, cwd, base, nil)
		if errors.Is(err, crew.ErrInvalid) {
			return "the project manifest: " + err.Error(), nil
		} else if err != nil {
			return "", err
		}
		if len(m.Setup) > 0 || len(rc.setup) == 0 {
			rc.Manifest = &crew.Manifest{File: true}
		} else {
			m.Schema, m.Setup = 0, rc.setup
			rc.Manifest = &m
		}
		if len(m.Verify) > 0 {
			rc.checks = buildsBeside(rc.checks, m)
		}
	case !gitUnresolved(err):
		return "", err
	case len(rc.setup) > 0:
		rc.Manifest = &crew.Manifest{Setup: rc.setup}
	}
	rc.Tasks[0].Checks = rc.checks
	// Held to what a saved crew is. What no saved crew has is looked at by planBody
	// (crew.CheckFiles).
	saved := rc.Crew
	saved.Files, saved.CI = nil, nil
	if err := saved.ValidateSave(); err != nil {
		return "the ready-made crew: " + err.Error(), nil
	}
	return "", nil
}

// buildsBeside is what of the plan's checks runs beside the verify steps of m:
// those that say whether the work builds, where none of the steps does. One whose id
// m has already gets another.
func buildsBeside(checks []crew.Check, m crew.Manifest) []crew.Check {
	if slices.ContainsFunc(m.Verify, func(c crew.Check) bool { return c.Builds }) {
		return nil
	}
	named := map[string]bool{}
	for _, c := range slices.Concat(m.Prerequisites, m.Setup, m.Services, m.Verify, m.Cleanup) {
		named[c.ID] = true
	}
	for _, p := range m.Ready {
		named[p.ID] = true
	}
	checks = slices.DeleteFunc(checks, func(c crew.Check) bool { return !c.Builds })
	for i := range checks {
		for id, n := checks[i].ID, 2; named[checks[i].ID]; n++ {
			checks[i].ID = fmt.Sprintf("%.36s-%d", id, n)
		}
		named[checks[i].ID] = true
	}
	return checks
}

// pairOf is c's one builder and its one checker: the member who does its
// work tasks and the member who does its reviews; nil, nil for a crew that
// is anything else.
func pairOf(c crew.Crew) (builder, checker *crew.Member) {
	if len(c.Members) != 2 {
		return nil, nil
	}
	of := func(kind string) *crew.Member {
		var m *crew.Member
		for _, t := range c.Tasks {
			if t.Kind != kind {
				continue
			}
			i := slices.IndexFunc(c.Members, func(m crew.Member) bool { return m.Name == t.Member })
			if i < 0 || (m != nil && m != &c.Members[i]) {
				return nil
			}
			m = &c.Members[i]
		}
		return m
	}
	builder, checker = of(crew.TaskWork), of(crew.TaskReview)
	if builder == checker {
		return nil, nil
	}
	return builder, checker
}

// giveTo gives m's place to the agent, reporting whether that changed it:
// what was the other agent's own, its arguments, model and account, goes.
func giveTo(m *crew.Member, agent string) bool {
	if agent == "" || agent == m.AgentID {
		return false
	}
	m.AgentID, m.Args, m.Model, m.Account = agent, nil, "", ""
	return true
}

// crewChecks is a plan's commands as a crew's. One that names no limit has
// the longest a check may have, not a check's default: the plan's form has
// no place to name one, and the limit only stops a command that hangs,
// never a suite that takes long (#1339).
func crewChecks(in []dispatch.PlanCheck) []crew.Check {
	var out []crew.Check
	for _, c := range in {
		out = append(out, crew.Check{ID: c.ID, Argv: slices.Clone(c.Argv), TimeoutSeconds: cmp.Or(c.TimeoutSeconds, crew.TheBounds().CheckTimeoutMax)})
	}
	return out
}
