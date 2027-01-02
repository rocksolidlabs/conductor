package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/rocksolidlabs/conductor/ext"
	"github.com/rocksolidlabs/conductor/internal/agents"
	"github.com/rocksolidlabs/conductor/internal/capacity"
	"github.com/rocksolidlabs/conductor/internal/catalog"
	"github.com/rocksolidlabs/conductor/internal/crew"
	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/share"
)

const (
	// runTimeout bounds a launch or a member start: making the worktrees and
	// starting the sessions. It runs to its end when the client goes away:
	// the run is the server's, and GET /api/runs finds it. The prompts are
	// typed afterwards, on the run's own context.
	runTimeout = 2 * time.Minute
	// maxMemberBody bounds the body of POST /api/runs/{run}/members: a member
	// at the crew limits, a prompt of 4000 characters and 8 KiB of arguments,
	// takes up to about 72 KiB of JSON.
	maxMemberBody = 128 << 10
	// maxBroadcast bounds the text of a broadcast, in bytes, once made one
	// line (broadcastLine).
	maxBroadcast = 4096
)

// Why a broadcast skips a member (broadcastSkip.Reason): the reasons a run
// chat's send is not typed either (session.ErrNotSent).
const (
	skipNeedsInput = session.NotSentNeedsInput
	skipNotRunning = session.NotSentNotRunning
	skipUnknown    = session.NotSentUnknown
	skipNoEnter    = session.NotSentNoEnter
	skipInTurn     = session.NotSentInTurn
	skipBusy       = session.NotSentBusy
	// unconfirmed is no skip: a member whose line was queued or written and
	// whose agent had not taken it by the broadcast's bound (a chat's
	// acknowledgement, a terminal's program slow to read): listed in
	// `unconfirmed`, neither sent nor skipped.
	unconfirmed = "unconfirmed"
)

// broadcastTimeout bounds a broadcast's submissions, which go on when the
// client goes away: one cut in its pause would leave a line without its Enter.
const broadcastTimeout = 15 * time.Second

// Launch starts the session of a crew member through createLocalSession, the
// path POST /api/sessions takes (crew.Launcher). An attempt's tree's own
// names (spec.Inject) and the env names the server approved for its
// project manifest (spec.Allow) go into the session's environment. An
// error is an *apiError.
func (s *Server) Launch(ctx context.Context, spec crew.LaunchSpec) (*session.Local, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.launches.beforeAttempt(spec)
	yolo := spec.Yolo
	ref := spec.Ref
	// The run's chat: the session is made with it, so that its first viewer finds it, and joins it once it exists.
	room := s.runs.ChatRoom(ref.RunID)
	name, renamed := s.memberSessionName(spec)
	req := createSessionRequest{AgentID: spec.AgentID, Name: name, Cwd: spec.Cwd, Args: spec.Args, Env: spec.Env, Yolo: &yolo, resume: spec.Resume, resumedFrom: spec.ResumedFrom,
		renamed: renamed, runChat: room, reservation: spec.Reservation, inject: spec.Inject, allow: spec.Allow, private: spec.Private, agentSHA256: spec.AgentSHA256,
		ctx: ctx, where: spec.Where, Model: spec.Model, memberWay: spec.Way, prompt: spec.Prompt}
	// The member's binding (bindMembers'), which its session must get
	// again; a member no launch bound (a run from before bindings) takes
	// the tool's own login, as it did.
	req.Account = capacity.DefaultID
	if spec.Account.Source != "" {
		b := spec.Account
		req.Account, req.login = "", loginWant{bound: &b}
	}
	if spec.Class == crew.ClassBrakeman {
		if aerr := s.brakemanLaunch(spec, &req, &ref); aerr != nil {
			return nil, aerr
		}
		// The turn's place among the server's sessions is held before its
		// process is spawned: at the cap the turn is refused with nothing
		// made, never a process started and then refused registration.
		if req.reservation == nil {
			res, err := s.registry.Reserve()
			if err != nil {
				return nil, newAPIError(http.StatusConflict, "too_many_sessions", "session limit reached")
			}
			defer res.Release()
			req.reservation = res
		}
		// The desk holds the process from its spawn, through any failure
		// of the launch after it.
		request := spec.Request
		req.spawned = func(l *session.Local) { s.brakeman.memberSpawned(request, l) }
	}
	local, aerr := s.newLocal(req, &ref)
	if aerr != nil {
		if aerr.Code == agentChangedCode {
			// The engine's refusal, which it says with the plan revision.
			return nil, crew.ErrAgentChanged
		}
		return nil, aerr
	}
	if spec.Class == crew.ClassBrakeman {
		s.brakeman.memberStarted(spec.Request, local)
	}
	if room != nil {
		// Under the member's name, which the run's page, its links and its
		// chat's sends name it by: a managed run's attempt is launched
		// under a label of its own ("lead · build #1"), and a question
		// it asked named no member the page could answer it through.
		member := spec.Ref.Member
		if member == "" {
			member = spec.Name
		}
		room.Join(local, member)
	}
	if yolo && !local.Info().Yolo {
		if a, ok := s.Catalog().Get(spec.AgentID); ok {
			s.runs.Note(ref.RunID, session.ActivityStatus, spec.Name+": "+noYoloRecipe(a))
		}
	}
	s.launches.afterAttempt(spec, local.Info().ID)
	return local, nil
}

// TakesPrompt reports whether the agent takes its first prompt with its
// launch, by its catalog entry's prompt recipe (crew.PromptTaker).
func (s *Server) TakesPrompt(agentID string) bool {
	a, ok := s.Catalog().Get(agentID)
	return ok && len(a.Prompt.AtLaunch("")) > 0
}

// memberSessionName is the name a member's session is launched under: the
// member's, or, for a resume of a session a person renamed (PATCH
// /api/sessions/{id}), or of one resumed from such a session, that name,
// which the new session carries on as renamed. A session that nobody renamed
// resumes under the member's name, whatever it was launched as. The member
// keeps its own name in the run: its chat, its messages and its handoffs go
// by it.
func (s *Server) memberSessionName(spec crew.LaunchSpec) (name string, renamed bool) {
	if spec.ResumedFrom != "" {
		if old, ok := s.lookupLocal(spec.ResumedFrom); ok {
			if l := old.Launched(); l.Renamed && l.Name != "" {
				return l.Name, true
			}
		}
	}
	return spec.Name, false
}

// Reserve holds a place for a managed run's attempt among the server's
// sessions (crew.Launcher): refused at the cap before anything is made.
func (s *Server) Reserve(ctx context.Context) (*session.Reservation, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return s.registry.Reserve()
}

// lookupLocal finds a server session in the registry, for the run engine.
func (s *Server) lookupLocal(id string) (*session.Local, bool) {
	d, ok := s.registry.Get(id)
	if !ok {
		return nil, false
	}
	l, ok := d.(*session.Local)
	return l, ok
}

// checkLaunch reports the first member whose agent the catalog lacks, whose
// agent's program is not installed on this server or could not be shown to
// be (installed, the server's lookups: a lookup that did not answer is
// known false), whose program the identity probe found to be another one
// (identity, nil to skip; a pending or failed probe refuses nothing), or who
// is given arguments its agent does not take, so that a launch refuses it
// before any session starts. The error matches crew.ErrInvalid.
func checkLaunch(members []crew.Member, cat catalog.Catalog, installed func(program string) (ok, known bool), identity func(a catalog.Agent) *Identity) error {
	if err := (crew.Crew{Members: members}).CheckAgents(cat); err != nil {
		return err
	}
	for _, m := range members {
		a, _ := cat.Get(m.AgentID)
		ok, known := installed(a.Command[0])
		if !known {
			return fmt.Errorf("%w: member %q: agent %q could not be shown to be installed on the server (the search for %s did not finish in time); try again", crew.ErrInvalid, m.Name, m.AgentID, a.Command[0])
		}
		if !ok {
			return fmt.Errorf("%w: member %q: agent %q is not installed on the server (%s was not found)", crew.ErrInvalid, m.Name, m.AgentID, a.Command[0])
		}
		if identity != nil {
			if id := identity(a); id != nil && id.Misidentified() {
				return fmt.Errorf("%w: member %q: agent %q on the server is not %s (%s --version printed %q)", crew.ErrInvalid, m.Name, m.AgentID, id.Name, a.Command[0], id.Output)
			}
		}
		if len(m.Args) > 0 && !a.AllowArgs {
			return fmt.Errorf("%w: member %q: agent %q takes no extra arguments", crew.ErrInvalid, m.Name, m.AgentID)
		}
	}
	return nil
}

// installedFor looks up the programs of the members' agents in cat together
// (warm), so that a launch waits about one lookup's time for them, at most
// lookupWait, and answers checkLaunch from those answers: a program whose
// lookup did not answer in time, or before ctx ended, is not known, which
// refuses the launch (a relative path with a separator always counts, since
// it resolves against the session's directory).
func (s *Server) installedFor(ctx context.Context, cat catalog.Catalog, members []crew.Member) func(program string) (ok, known bool) {
	var programs []string
	for _, m := range members {
		if a, ok := cat.Get(m.AgentID); ok && len(a.Command) > 0 {
			programs = append(programs, a.Command[0])
		}
	}
	answers := s.lookups.warm(ctx, programs)
	return func(program string) (ok, known bool) { return answers[program].ok, answers[program].known }
}

// identityFor runs (or reads) the identity probes of the members' agents
// together, for checkLaunch: a probe not answered within probeWait is
// pending, which refuses nothing.
func (s *Server) identityFor(ctx context.Context, cat catalog.Catalog, members []crew.Member) func(a catalog.Agent) *Identity {
	var programs []string
	for _, m := range members {
		if a, ok := cat.Get(m.AgentID); ok && len(a.Command) > 0 && a.Probed() && agents.ProbeFor(a.Adapter) != nil {
			programs = append(programs, a.Command[0])
		}
	}
	paths := s.lookups.warmPaths(ctx, programs)
	var mu sync.Mutex
	var wg sync.WaitGroup
	ids := map[string]*Identity{}
	for _, m := range members {
		a, ok := cat.Get(m.AgentID)
		if !ok || len(a.Command) == 0 {
			continue
		}
		wg.Go(func() {
			id := s.identityOf(ctx, a, paths[a.Command[0]].path, false)
			mu.Lock()
			ids[a.ID] = id
			mu.Unlock()
		})
	}
	wg.Wait()
	return func(a catalog.Agent) *Identity { return ids[a.ID] }
}

// runContext is the context of a launch or a start: the request's values,
// not its end, bounded by runTimeout.
func runContext(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(r.Context()), runTimeout)
}

// handleLaunchCrew launches a saved crew as a run: 201 {run} once the session
// of every member that starts immediately exists; each prompt is typed once
// its session is ready.
// launchBody is the optional body of POST /api/crews/{id}/launch: the run's
// own name, and the revision of the crew as the launch's asker read it
// (crewReply's): with one, the launch starts only that copy of the crew
// (409 crew_changed otherwise, nothing started); without one, the crew as
// stored at the launch.
type launchBody struct {
	Label    string `json:"label,omitempty"`
	Revision string `json:"revision,omitempty"`
}

// maxLaunchBody bounds that body.
const maxLaunchBody = 4 << 10

func (s *Server) handleLaunchCrew(w http.ResponseWriter, r *http.Request) {
	var body launchBody
	if err := decodeOptionalJSON(w, r, &body, maxLaunchBody); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if body.Revision != "" && !crewRevisionPattern.MatchString(body.Revision) {
		writeError(w, http.StatusBadRequest, "invalid_request", "revision must be the 64 lower-case hex digits a read of the crew answers")
		return
	}
	id := r.PathValue("id")
	// The route is the admin's (launching): the operator's own launch, which
	// makes a new project's first commit (crew.LaunchOpts.FirstCommit).
	run, c, release, err := s.launchSaved(r.Context(), id, strings.TrimSpace(body.Label), body.Revision, nil, crew.LaunchOpts{}, operatorOf(r))
	// Released once the reply is written: the view link is minted first, so a
	// launch at the cap meanwhile cannot forget the run.
	defer release()
	var refused launchRefused
	var stored crewStoreErr
	switch {
	case errors.As(err, &refused):
		writeAPIError(w, refused.e)
		return
	case errors.As(err, &stored):
		s.crewStoreError(w, id, stored.err)
		return
	case err != nil:
		s.runError(w, "launch", c.ID, err)
		return
	}
	s.log.Info("crew launched", "crew", c.ID, "run", run.ID)
	reply := map[string]any{"run": run}
	if c.ViewLinkTTLSeconds > 0 {
		if view := s.launchViewLink(r, run.ID, time.Duration(c.ViewLinkTTLSeconds)*time.Second); view != nil {
			reply["viewLink"] = view
			// The run as it is now: its log has the link's entry.
			if now, ok := s.runs.Get(run.ID); ok {
				reply["run"] = now
			}
		}
	}
	writeJSON(w, http.StatusCreated, reply)
}

// crewStoreErr is the crews store's error reading the crew a launch names,
// for crewStoreError.
type crewStoreErr struct{ err error }

func (e crewStoreErr) Error() string { return e.err.Error() }
func (e crewStoreErr) Unwrap() error { return e.err }

// launchRefused is launchSaved's refusal of a launch before the engine is
// asked, as the route answers it; the engine's own errors, an *apiError
// among them, are runError's.
type launchRefused struct{ e *apiError }

func (e launchRefused) Error() string { return e.e.Message }

// launchRefusal is a launchRefused answered with status.
func launchRefusal(status int, code, message string) error {
	return launchRefused{newAPIError(status, code, message)}
}

// launchSaved launches the saved crew crewID as a run named label, as POST
// /api/crews/{id}/launch does and ext.Host's Launch does: the label's
// check, the crews store, the managed checks, Launchable, checkLaunch,
// resolveCwd and the run's yolo, then the engine (runs.LaunchNamed), the
// one scheduler. revision, when not "", is the crew's revision as the
// asker read it (crew.Revision): the crew is judged by it in the one read
// the launch makes, and the run is of that read, so the copy compared is
// the copy launched whatever a save does after it; another refuses the
// launch (409 crew_changed) before anything is started or recorded.
// ctx is the asker's, for the agents' lookups; the launch
// itself runs on runContext's terms (the asker's values, not its end,
// bounded by runTimeout). It answers the run, the crew as launched, and
// the release of both the engine's hold and that context, to call once
// the run is answered for, whatever the error. admit, when set, is asked
// last, just before the engine: its error refuses the launch, which then
// starts nothing (ext.Host's Launch, whose try may have been given up
// meanwhile). Its error is a launchRefused for a refusal of the request, a
// crewStoreErr for the store's, admit's, or the engine's (runError).
//
// opts are what the engine stamps on the run (crew.LaunchOpts): a
// provider's launch's origin, which only a crew with tasks takes
// (not_managed).
//
// firstCommit is the operator's own launch: a crew with worktrees in a new
// project gets its first commit, made in the folder opened through its
// allowed root (firstCommitIn, crew.LaunchOpts.FirstCommit).
func (s *Server) launchSaved(ctx context.Context, crewID, label, revision string, admit func() error, opts crew.LaunchOpts, firstCommit bool) (*crew.Run, crew.Crew, func(), error) {
	noop := func() {}
	if err := crew.ValidateLabel(label); err != nil {
		return nil, crew.Crew{}, noop, launchRefusal(http.StatusBadRequest, "invalid_request", err.Error())
	}
	if s.crews == nil {
		return nil, crew.Crew{}, noop, launchRefusal(http.StatusServiceUnavailable, "store_unavailable", "no data directory is configured")
	}
	c, err := s.crews.Get(crewID)
	if err != nil {
		return nil, crew.Crew{}, noop, crewStoreErr{err}
	}
	if revision != "" && crew.Revision(c) != revision {
		return nil, c, noop, launchRefusal(http.StatusConflict, "crew_changed", "the crew was saved since the copy this launch was read from: read it again")
	}
	if opts.Origin != nil && !c.Managed() {
		return nil, c, noop, launchRefusal(http.StatusConflict, ext.RefusalNotManaged, "a provider's launch is of a crew with tasks, and this crew has none")
	}
	if c.Managed() {
		// A managed run needs the server's ledger, as its owner, and the
		// crews.managed switch on (the engine checks the ledger again).
		if !s.cfg.ManagedCrews() {
			return nil, c, noop, launchRefusal(http.StatusConflict, "managed_off", "crews with tasks are off on this server (crews.managed)")
		}
		if s.ledger == nil {
			return nil, c, noop, launchRefusal(http.StatusServiceUnavailable, "ledger_unavailable", "the ledger could not be opened; see the server's log")
		}
		if ro, why := s.ledger.ReadOnly(); ro {
			return nil, c, noop, launchRefusal(http.StatusServiceUnavailable, "ledger_unavailable", why)
		}
	}
	if err := c.Launchable(); err != nil {
		return nil, c, noop, launchRefusal(http.StatusBadRequest, "invalid_crew", err.Error())
	}
	cat := s.Catalog()
	if err := checkLaunch(c.Members, cat, s.installedFor(ctx, cat, c.Members), s.identityFor(ctx, cat, c.Members)); err != nil {
		return nil, c, noop, launchRefusal(http.StatusBadRequest, "invalid_crew", err.Error())
	}
	cwd, err := s.resolveCwd(cmp.Or(c.Cwd, s.cfg.DefaultCwd))
	if err != nil {
		return nil, c, noop, launchRefusal(http.StatusBadRequest, "invalid_cwd", err.Error())
	}
	c.Cwd = cwd
	if firstCommit && c.Isolation == crew.IsolationWorktree {
		in, done, err := s.firstCommitIn(cwd)
		if err != nil {
			return nil, c, noop, launchRefusal(http.StatusBadRequest, "invalid_cwd", err.Error())
		}
		// Prepared within the launch below, which returns once it is.
		defer done()
		opts.FirstCommit = in
	}
	// The run's yolo choice: the crew's, else the server's, fixed now.
	yolo := s.cfg.Yolo
	if c.Yolo != nil {
		yolo = *c.Yolo
	}
	c.Yolo = &yolo
	// Each member bound to its login (bindMembers), in the crew the engine
	// is handed alone: the saved crew stays as it is.
	members, unbind, aerr := s.bindMembers(c.Members, yolo, nil)
	if aerr != nil {
		return nil, c, noop, launchRefused{aerr}
	}
	if admit != nil {
		if err := admit(); err != nil {
			unbind()
			return nil, c, noop, err
		}
	}
	launch := c
	launch.Members = members
	// The launch's context ends with its release, as the route's did at
	// its end: after the engine's release.
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), runTimeout)
	run, release, err := s.runs.LaunchNamedWith(rctx, launch, label, opts)
	return run, c, func() { release(); cancel(); unbind() }, err
}

// firstCommitIn is cwd, a folder resolveCwd resolved, opened through its
// allowed root (openCwd) for a first commit (crew.EnsureFirstCommit): its
// gits run in the folder checked, whatever its path names meanwhile.
// done lets it go.
func (s *Server) firstCommitIn(cwd string) (*crew.FirstCommitIn, func(), error) {
	folder, err := s.openCwd(cwd)
	if err != nil {
		return nil, nil, err
	}
	defer folder.Close()
	root, err := folder.Root()
	if err != nil {
		return nil, nil, &cwdError{"working directory could not be opened", err}
	}
	in := &crew.FirstCommitIn{Folder: root, Path: folder.Path()}
	if env := s.firstCommitEnv.Load(); env != nil {
		in.GitEnv = *env
	}
	return in, func() { root.Close() }, nil
}

// launchViewLink creates the view link a crew asks for at launch, as POST
// /api/runs/{run}/links would, and returns it as that route's reply: the
// token is in the launch reply and nowhere else. A link the store refuses
// does not fail the launch, which has happened: it is logged and noted in
// the run's log, and the reply has no viewLink.
func (s *Server) launchViewLink(r *http.Request, runID string, ttl time.Duration) map[string]any {
	var (
		link  *share.Link
		token string
		err   error
	)
	if !s.runs.IfKept(runID, func() { link, token, err = s.links.CreateRunLink(runID, session.RoleView, "launch", ttl) }) {
		return nil
	}
	if err != nil {
		s.log.Warn("launch view link not created", "run", runID, "err", err)
		s.runs.Note(runID, session.ActivityError, "the view link could not be created: "+err.Error())
		return nil
	}
	s.runs.Note(runID, session.ActivityLink, "link created: "+linkLabelOr(link.Label)+" ("+string(link.Role)+")")
	return s.linkReply(r, link, token)
}

func (s *Server) handleListRuns(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"runs": s.runs.List()})
}

// handleGetRun answers one run with the diff of every member's branch; a
// run the engine no longer holds (ended before the server last started, or
// evicted) is answered from its record (crew.Records), marked `record`, so
// that its page opens read-only: no diffs, nothing of it live, and its
// actions (stop, resume, a member added or started, a broadcast) answer 404
// as for any run the engine does not hold; its links' routes answer 409
// run_record, saying why none is made (refuseRunNotHeld).
func (s *Server) handleGetRun(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("run")
	after, ok := decisionsAfter(w, r)
	if !ok {
		return
	}
	if run, ok := s.runs.GetWithDiffs(r.Context(), id); ok {
		reply := map[string]any{"run": run}
		s.addRunDecisions(r, reply, id, "", after)
		writeJSON(w, http.StatusOK, reply)
		return
	}
	if s.records != nil {
		run, ok, err := s.records.Get(id)
		if err != nil {
			s.log.Warn("run record", "run", id, "err", err)
		}
		if ok {
			// Its decisions are the ledger's, and outlast the engine's hold;
			// a preview of its candidates the engine's (PV1); where it came
			// from the ledger's too.
			s.withPreviewing(&run)
			s.ledgerOrigin(r.Context(), &run)
			reply := map[string]any{"run": run, "record": true}
			s.addRunDecisions(r, reply, id, "", after)
			writeJSON(w, http.StatusOK, reply)
			return
		}
	}
	writeError(w, http.StatusNotFound, "not_found", "no such run")
}

// handleAddRunMember adds a member to a run: 201 {run}. A member that starts
// immediately has its session by then.
func (s *Server) handleAddRunMember(w http.ResponseWriter, r *http.Request) {
	if s.brakemanRun(w, r.PathValue("run")) {
		return
	}
	var m crew.Member
	if err := decodeJSONLimit(w, r, &m, maxMemberBody); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if err := m.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_crew", err.Error())
		return
	}
	cat := s.Catalog()
	if err := checkLaunch([]crew.Member{m}, cat, s.installedFor(r.Context(), cat, []crew.Member{m}), s.identityFor(r.Context(), cat, []crew.Member{m})); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_crew", err.Error())
		return
	}
	id := r.PathValue("run")
	// Bound now, to the account it names or its adapter's default at the
	// add, which it keeps when it starts later.
	m, unbind, aerr := s.bindMember(id, m, nil)
	if aerr != nil {
		writeAPIError(w, aerr)
		return
	}
	defer unbind()
	ctx, cancel := runContext(r)
	defer cancel()
	if err := s.runs.AddMember(ctx, id, m); err != nil {
		s.runError(w, "add member", id, err)
		return
	}
	s.writeRun(w, http.StatusCreated, id)
}

// handleStartRunMember starts a pending member by hand: 200 {run}.
func (s *Server) handleStartRunMember(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("run")
	ctx, cancel := runContext(r)
	defer cancel()
	if err := s.runs.StartMember(ctx, id, r.PathValue("name")); err != nil {
		s.runError(w, "start member", id, err)
		return
	}
	s.writeRun(w, http.StatusOK, id)
}

// handleStopRun stops every member of a run: 200 {run}, marked stopped. The
// worktrees stay. A session that did not stop cleanly is logged; the run is
// stopped all the same.
func (s *Server) handleStopRun(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("run")
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 30*time.Second)
	defer cancel()
	switch err := s.runs.Stop(ctx, id); {
	case errors.Is(err, crew.ErrRunNotFound):
		writeError(w, http.StatusNotFound, "not_found", "no such run")
		return
	case err != nil:
		s.log.Warn("run stop: a session did not stop cleanly", "run", id, "err", err)
	}
	s.log.Info("run stopped", "run", id)
	s.writeRun(w, http.StatusOK, id)
}

// broadcastRequest is the body of POST /api/runs/{run}/broadcast: the text to
// type, the members to type it into (every member when empty) and the display
// name of the admin who sends it.
type broadcastRequest struct {
	Text    string   `json:"text"`
	Members []string `json:"members"`
	ByName  string   `json:"byName"`
}

// broadcastSkip is a member a broadcast was not typed into, and why.
type broadcastSkip struct {
	Member string `json:"member"`
	Reason string `json:"reason"`
}

// broadcastLine is the line a broadcast types, less its carriage return: the
// text with its line breaks and tabs made spaces, as a handoff's message is,
// so that it is one line, without its other control characters, trimmed. A
// handoff's message has had its control characters dropped by the session
// that recorded it; a broadcast's text comes as the client sent it.
func broadcastLine(text string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		switch {
		case r == '\r' || r == '\n' || r == '\t':
			return ' '
		case unicode.IsControl(r):
			return -1
		}
		return r
	}, text))
}

// handleBroadcast submits a line into the members of a run a request names,
// or into every member: 200 {sent, skipped}, both in the order asked, a name
// given twice typed once. Each member's line goes in as Local.Submit types
// (a paste, then Enter 250 ms later), all at once, recorded as input by the
// admin's display name. A member whose session waits on a prompt, or whose
// session's turn is held for a person (a line typed and not entered), is
// skipped at once (needs_input), as is one not running (not_running), a name
// no member has (unknown), and one whose Enter was left out because a prompt
// came up during the pause (no_enter): its line waits in its input, never
// typed again. One whose session's turn another line held until the bound
// ran out is skipped too (busy), nothing typed.
func (s *Server) handleBroadcast(w http.ResponseWriter, r *http.Request) {
	var req broadcastRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	line := broadcastLine(req.Text)
	switch {
	case line == "":
		writeError(w, http.StatusBadRequest, "invalid_request", "text is empty")
		return
	case len(line) > maxBroadcast:
		writeError(w, http.StatusBadRequest, "invalid_request", fmt.Sprintf("text is longer than %d bytes", maxBroadcast))
		return
	}
	run, ok := s.runs.Get(r.PathValue("run"))
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "no such run")
		return
	}
	names := req.Members
	if len(names) == 0 {
		for _, m := range run.Members {
			names = append(names, m.Name)
		}
	}
	byName := session.CleanName(req.ByName)
	var unique []string
	seen := map[string]bool{}
	for _, name := range names {
		if !seen[name] {
			seen[name] = true
			unique = append(unique, name)
		}
	}
	// Each member's submission pauses before its Enter: they go together,
	// one per member, and the reply keeps the order asked.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), broadcastTimeout)
	defer cancel()
	reasons := make([]string, len(unique))
	var wg sync.WaitGroup
	for i, name := range unique {
		wg.Add(1)
		go func() {
			defer wg.Done()
			reasons[i] = s.broadcastTo(ctx, run, name, line, byName)
		}()
	}
	wg.Wait()
	sent, skipped, waiting := []string{}, []broadcastSkip{}, []string{}
	for i, name := range unique {
		switch reasons[i] {
		case "":
			sent = append(sent, name)
		case unconfirmed:
			waiting = append(waiting, name)
		default:
			skipped = append(skipped, broadcastSkip{Member: name, Reason: reasons[i]})
		}
	}
	reply := map[string]any{"sent": sent, "skipped": skipped}
	if len(waiting) > 0 {
		reply["unconfirmed"] = waiting
	}
	writeJSON(w, http.StatusOK, reply)
}

// broadcastTo submits line into the member of run with the given name, unless
// its session waits on a prompt, its turn is held for a person
// (Submission.UnlessHeld: at once, no wait) or its chat is in a turn, and
// returns why it did not, or "". ctx's end before the text was typed, while
// the line waited for a turn another line held, is busy, never not_running:
// the member runs. A line the session took to write later (ErrSubmitPending: a
// chat queues it at once) is judged by how it ended (Finished), waited for
// within ctx: written and taken, sent; failed, not running; still on its way
// at ctx's end, or not acknowledged, unconfirmed.
func (s *Server) broadcastTo(ctx context.Context, run crew.Run, name, line, byName string) string {
	i := slices.IndexFunc(run.Members, func(m crew.MemberState) bool { return m.Name == name })
	if i < 0 {
		return skipUnknown
	}
	m := run.Members[i]
	if (m.Status == crew.MemberStarting || m.Status == crew.MemberRunning) && m.SessionID != "" {
		// A member whose prompt or task line waits on its prompt box: its
		// session asks for a person (source box), and the bar's line goes
		// to it as to one waiting on a prompt: not at all. The ask is no
		// attention of the session's own, which Submit judges, so it is
		// looked at here.
		if local, ok := s.lookupLocal(m.SessionID); ok {
			if att := local.Info().Attention; att.State == session.AttentionNeedsInput && att.Source == session.SourceBox {
				return skipNeedsInput
			}
		}
	}
	if m.Status != crew.MemberRunning {
		return skipNotRunning
	}
	local, ok := s.lookupLocal(m.SessionID)
	if !ok {
		return skipNotRunning
	}
	type ending struct {
		res session.SubmitResult
		err error
	}
	ended := make(chan ending, 1)
	finished := func(res session.SubmitResult, err error) { ended <- ending{res, err} }
	// The run's line (Submission.RunDelivered): the route admits the admin
	// principal alone (launching), the authority that answers a chat's
	// permission questions; never a Brakeman turn's.
	res, err := local.Submit(ctx, session.Submission{Text: line, ByName: byName, UnlessWaiting: true, UnlessHeld: true, RunDelivered: run.Class != crew.ClassBrakeman, ByPerson: true, Finished: finished})
	if errors.Is(err, session.ErrSubmitPending) {
		select {
		case e := <-ended:
			res, err = e.res, e.err
		case <-ctx.Done():
			return unconfirmed
		}
		switch {
		case err == nil && res.Entered:
			// Taken: a chat's acknowledgement, a terminal's Enter.
			return ""
		case errors.Is(err, session.ErrUnconfirmed) || res.Unconfirmed:
			return unconfirmed
		case res.Typed:
			// A terminal's text in, its Enter left out.
			return skipNoEnter
		}
		// Its write failed, or the session ended or moved before it: never
		// typed, never said sent.
		if err != nil && !errors.Is(err, session.ErrSessionEnded) {
			s.log.Warn("broadcast: a member's line was not written", "run", run.ID, "member", name, "err", err)
		}
		return skipNotRunning
	}
	reason := submitSkip(res, err, func() bool {
		// A write error of the process's own: gone, if the session ends
		// within a moment of it.
		select {
		case <-local.Ended():
			return true
		case <-time.After(processGoneWait):
			return false
		}
	})
	switch {
	case reason == skipNotRunning && !errors.Is(err, session.ErrSessionEnded):
		// The write failed as its process went.
		s.log.Warn("broadcast: could not type into a member", "run", run.ID, "member", name, "err", err)
	case reason == skipNoEnter && err != nil:
		s.log.Warn("broadcast: typed into a member without its Enter", "run", run.ID, "member", name, "err", err)
	}
	return reason
}

// processGoneWait bounds the look at whether a member's session ends after
// a write to its process failed (submitSkip's gone).
const processGoneWait = time.Second

// submitSkip is why a broadcast's line that Submit answered at once (res,
// err) was not sent, or "". With nothing typed: not_running only for a
// session that has ended (ErrSessionEnded) or whose process is gone (an
// error that is none of the session's own refusals, the session ending
// within a moment of it: gone); busy for a line refused for any other
// reason while the member runs (lineRefused: the bound ran out while
// another line held its turn, too many lines wait, it is moving between
// its terminal and its chat, its program's input is stalled, ...);
// needs_input for a session that waits on a prompt or holds its turn for a
// person; in_turn for a chat in a turn. With its text typed: no_enter for
// a line whose Enter was not written.
func submitSkip(res session.SubmitResult, err error, gone func() bool) string {
	switch {
	case !res.Typed && errors.Is(err, session.ErrSessionEnded):
		return skipNotRunning
	case !res.Typed && err != nil && !lineRefused(err) && gone():
		return skipNotRunning
	case !res.Typed && err != nil:
		return skipBusy
	case err != nil:
		return skipNoEnter
	case !res.Typed && res.InTurn:
		return skipInTurn
	case !res.Typed:
		return skipNeedsInput
	case !res.Entered:
		return skipNoEnter
	}
	return ""
}

// lineRefused reports whether err is one of the session's own refusals
// of a line, nothing of it written, the session running: every error
// Submit gives with nothing typed but its end (ErrSessionEnded) and a
// write error of the process's own.
func lineRefused(err error) bool {
	for _, r := range []error{
		context.DeadlineExceeded, context.Canceled, // its bound, while it waited for the turn, the screen's look or the write
		session.ErrTooManyRequests,  // 64 lines wait for its turn already
		session.ErrMoving,           // between its terminal and its chat
		session.ErrInputStalled,     // its program's input is stalled (another's write it has not taken)
		session.ErrTooManyQueued,    // a chat's queue is full
		session.ErrTextTooLong,      // past MaxSubmitText (the route bounds it below)
		session.ErrNoExpand,         // a terminal's expand (never asked by the bar)
		session.ErrOperatorOnly,     // a chat that takes the operator's own lines alone
		session.ErrReadOnly,         // a view role's line (never the bar's)
		session.ErrRevoked,          // its sender's link gone (never the bar's)
		session.ErrExpired,          // likewise
		session.ErrTrustQuestion,    // a startup question or screen (UnlessWaiting answers these with nothing)
		session.ErrQuestion,         // a dialog (likewise)
		session.ErrNotAtPrompt,      // a screen not its prompt (likewise)
		session.ErrBoxHoldsText,     // its box holds text (EmptyBox, never the bar's)
		session.ErrPermissionCard,   // a chat's permission request named (never the bar's)
		session.ErrQuestionAnswered, // a reply's question gone (never the bar's)
	} {
		if errors.Is(err, r) {
			return true
		}
	}
	return false
}

// writeRun answers the run with the given ID, or 404 when it is gone.
func (s *Server) writeRun(w http.ResponseWriter, status int, id string) {
	run, ok := s.runs.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "no such run")
		return
	}
	writeJSON(w, status, map[string]any{"run": run})
}

// runError answers an error of the run engine. A member's session that could
// not be created answers as POST /api/sessions would, its message naming the
// member; git missing from the server's PATH (crew.ErrNoGit) is 500
// launch_failed with its message, as is anything else unforeseen.
func (s *Server) runError(w http.ResponseWriter, what, id string, err error) {
	var aerr *apiError
	switch {
	case errors.Is(err, crew.ErrRunNotFound):
		writeError(w, http.StatusNotFound, "not_found", "no such run")
	case errors.Is(err, crew.ErrMemberNotFound):
		writeError(w, http.StatusNotFound, "not_found", "no such member in the run")
	case errors.Is(err, crew.ErrInvalid):
		writeError(w, http.StatusBadRequest, "invalid_crew", err.Error())
	case errors.Is(err, crew.ErrNotRepo):
		writeError(w, http.StatusConflict, "not_a_repo", err.Error())
	case errors.Is(err, crew.ErrNoGit):
		s.log.Warn("crew "+what+" failed: git is not on the server's PATH", "id", id)
		writeError(w, http.StatusInternalServerError, "launch_failed", err.Error())
	case errors.Is(err, crew.ErrMemberStarted):
		writeError(w, http.StatusConflict, "member_started", err.Error())
	case errors.Is(err, crew.ErrRunStopped):
		writeError(w, http.StatusConflict, "run_stopped", err.Error())
	case errors.Is(err, crew.ErrNoRoom):
		writeError(w, http.StatusConflict, "no_room", err.Error())
	case errors.Is(err, crew.ErrRunRunning):
		writeError(w, http.StatusConflict, "run_running", err.Error())
	case errors.Is(err, crew.ErrRunUnsettled):
		writeError(w, http.StatusServiceUnavailable, "ledger_unavailable", err.Error())
	case errors.Is(err, crew.ErrRunResumed):
		writeError(w, http.StatusConflict, "already_resumed", err.Error())
	case errors.Is(err, crew.ErrMemberRunning):
		writeError(w, http.StatusConflict, "still_running", err.Error())
	case errors.Is(err, crew.ErrManaged):
		writeError(w, http.StatusConflict, "managed_run", err.Error())
	case errors.Is(err, crew.ErrChainTooLong):
		writeError(w, http.StatusConflict, "chain_too_long", err.Error())
	case errors.Is(err, crew.ErrTimeLimitPassed):
		writeError(w, http.StatusConflict, "time_limit_passed", err.Error())
	case errors.Is(err, crew.ErrNotSelected):
		writeError(w, http.StatusConflict, "not_selected", err.Error())
	case errors.Is(err, crew.ErrLoginNotKept):
		writeError(w, http.StatusConflict, "login_not_kept", err.Error())
	case errors.Is(err, crew.ErrBrakemanRun):
		writeError(w, http.StatusConflict, "brakeman_run", err.Error())
	case errors.As(err, &aerr):
		writeError(w, aerr.status, aerr.Code, err.Error())
	default:
		s.log.Warn("crew "+what+" failed", "id", id, "err", err)
		writeError(w, http.StatusInternalServerError, "launch_failed", err.Error())
	}
}

// resumeRecord resumes the run with the given ID from its record
// (Engine.ResumeRecord), and reports whether it answered: false for no
// record. The record is read and checked under a lease on it, so two
// requests at once make one continuation (the other is refused as being
// resumed); 409 already_resumed, naming the continuation, for a record
// resumed already. The continuation's record is written before the source
// is marked with it, so the source never names a run no record holds (the
// records' open repairs the other order, a continuation recorded while its
// source is not yet marked); then 201 {run}.
func (s *Server) resumeRecord(w http.ResponseWriter, ctx context.Context, id string) bool {
	key := "record:" + id
	if !s.takeResume(key) {
		writeError(w, http.StatusConflict, "already_resumed", "the run is being resumed")
		return true
	}
	defer s.releaseResume(key)
	rec, ok, err := s.records.Get(id)
	if err != nil {
		s.log.Warn("run record", "run", id, "err", err)
	}
	if !ok {
		return false
	}
	if f := gateSeam(&s.launches, &s.launches.afterRecordRead); f != nil {
		f(id)
	}
	if rec.ResumedBy != "" {
		writeJSON(w, http.StatusConflict, map[string]any{"error": map[string]any{"code": "already_resumed", "message": "the run was resumed already, as " + rec.ResumedBy, "run": rec.ResumedBy}})
		return true
	}
	if by := s.recordMark(id); by != "" {
		// Resumed already, its mark not yet on the record: tried again, and
		// the continuation named.
		s.markRecord(id, by)
		writeJSON(w, http.StatusConflict, map[string]any{"error": map[string]any{"code": "already_resumed", "message": "the run was resumed already, as " + by, "run": by}})
		return true
	}
	var run *crew.Run
	if rec.Managed != nil {
		// A managed run's record is a cache of the ledger, which the
		// continuation reads (#334, row 8).
		if aerr := s.continuationAdmission(); aerr != nil {
			writeError(w, aerr.status, aerr.Code, aerr.Message)
			return true
		}
		run, err = s.runs.ContinueRun(ctx, id, rec.Label)
	} else {
		run, err = s.runs.ResumeRecord(ctx, rec)
	}
	if err != nil {
		s.runError(w, "resume run from its record", id, err)
		return true
	}
	s.recordContinuation(ctx, run.ID)
	s.markRecord(id, run.ID)
	writeJSON(w, http.StatusCreated, map[string]any{"run": run})
	return true
}

// recordContinuation writes the record of a run just made by a resume and
// waits for it (recordsGrace at most, under ctx): the source's mark
// (resumedBy) follows it, never the other way round.
func (s *Server) recordContinuation(ctx context.Context, runID string) {
	if s.records == nil {
		return
	}
	s.runs.Journal(runID)
	wctx, cancel := context.WithTimeout(ctx, recordsGrace)
	defer cancel()
	if !s.runs.WaitRecorded(wctx) {
		s.log.Warn("the continuation's record is still being written", "run", runID)
	}
}

// markRecord marks the record of the run with the given ID with its
// continuation by (ResumedBy) and writes it, the record read again as it
// is on disk (Records.Mark), never the snapshot resumeRecord read before
// the continuation: a takeover's syncRecords may have written the record
// since, with the people and owners an older build dropped, at the same
// revision or a newer one. A write that fails leaves the claim in memory
// (recordMarks), for the next resume of the record to answer the
// continuation and try again, so a failed write never lets a record be
// resumed twice; a record gone meanwhile has nothing left to resume.
func (s *Server) markRecord(id, by string) {
	s.resumingMu.Lock()
	if s.recordMarks == nil {
		s.recordMarks = map[string]string{}
	}
	s.recordMarks[id] = by
	s.resumingMu.Unlock()
	if _, err := s.records.Mark(id, by); err != nil {
		s.log.Warn("run record not marked with its continuation; the mark is kept here", "run", id, "continuation", by, "err", err)
		return
	}
	s.resumingMu.Lock()
	delete(s.recordMarks, id)
	s.resumingMu.Unlock()
}

// recordMark is the continuation a record was resumed as whose mark is not
// on the record yet, "" for none.
func (s *Server) recordMark(id string) string {
	s.resumingMu.Lock()
	defer s.resumingMu.Unlock()
	return s.recordMarks[id]
}

// handleResumeRun starts a new run of a stopped run's crew in which every
// member with a resumable conversation continues it in its kept worktree
// (Engine.ResumeRun): 201 {run}. From its start until the continuation
// and the run it resumes name each other, a chain's walk at either is
// refused (beginContinuation), so no link is judged on a chain that is
// about to have one more run.
func (s *Server) handleResumeRun(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("run")
	if s.brakemanRun(w, id) {
		return
	}
	ctx, cancel := runContext(r)
	defer cancel()
	defer s.beginContinuation(id)()
	run, err := s.runs.ResumeRun(ctx, id)
	if errors.Is(err, crew.ErrManaged) {
		// A managed run is continued (#334, row 8): its results kept, the
		// rest dispatched again.
		if aerr := s.continuationAdmission(); aerr != nil {
			writeError(w, aerr.status, aerr.Code, aerr.Message)
			return
		}
		run, err = s.runs.ContinueRun(ctx, id, "")
	}
	if errors.Is(err, crew.ErrRunNotFound) && s.records != nil {
		// A run the engine no longer holds is resumed from its record,
		// once: the record then names the continuation, as a held run does.
		if s.resumeRecord(w, ctx, id) {
			return
		}
	}
	if err == nil {
		// Its record first, before the source's journal can name it: the
		// source never names a run no record holds.
		s.recordContinuation(ctx, run.ID)
	}
	var resumed *crew.RunResumedError
	if errors.As(err, &resumed) {
		// Resumed already, or being: 409 naming the continuation, which the
		// page opens in place of making another.
		body := map[string]any{"code": "already_resumed", "message": err.Error()}
		if resumed.By != "" {
			body["run"] = resumed.By
		}
		writeJSON(w, http.StatusConflict, map[string]any{"error": body})
		return
	}
	if err != nil {
		s.runError(w, "resume run", id, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"run": run})
}

// ledgerOrigin sets the origin of a run's record as it is served: the
// ledger's row for a run the ledger keeps one of, and none otherwise (no
// row, no ledger, a run without tasks): an origin written into a record
// file by hand shows nothing. A ledger that cannot be read leaves none.
func (s *Server) ledgerOrigin(ctx context.Context, run *crew.Run) {
	run.Origin = nil
	if s.ledger == nil || run.ID == "" {
		return
	}
	if row, ok, err := s.ledger.Origin(ctx, run.ID); err == nil && ok {
		run.Origin = crew.OriginOf(&row)
	}
}
