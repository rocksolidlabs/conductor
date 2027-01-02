package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/rocksolidlabs/conductor/ext"
	"github.com/rocksolidlabs/conductor/internal/agentproto"
	"github.com/rocksolidlabs/conductor/internal/agents"
	"github.com/rocksolidlabs/conductor/internal/catalog"
	"github.com/rocksolidlabs/conductor/internal/crew"
	"github.com/rocksolidlabs/conductor/internal/gitcli"
	"github.com/rocksolidlabs/conductor/internal/proto"
	"github.com/rocksolidlabs/conductor/internal/pty"
	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/share"
)

var errShuttingDown = errors.New("server shutting down")

// maxLaunchArgs is the most arguments of its own a launch takes.
const maxLaunchArgs = 64

type createSessionRequest struct {
	AgentID string   `json:"agentId"`
	Name    string   `json:"name"`
	Cwd     string   `json:"cwd"`
	Args    []string `json:"args"`
	Cols    uint16   `json:"cols"`
	Rows    uint16   `json:"rows"`
	// Yolo overrides the server's yolo default for this launch: nil follows
	// it, false launches without the agent's yolo recipe, true with it.
	Yolo *bool `json:"yolo,omitempty"`
	// Account is the login the launch takes: "" the adapter's default at
	// this moment, "default" the tool's own login, or a registered
	// account's id (bindLogin). Model is the model it is given, through its
	// adapter's flag ("" for the agent's default).
	Account string `json:"account,omitempty"`
	Model   string `json:"model,omitempty"`
	// Effort is how hard the agent thinks, one of its own levels
	// (effortsOf); "" for the agent's default. It joins Args as the agent's
	// own argument, so the record, a resume and a clone carry it with them.
	Effort string `json:"effort,omitempty"`
	// Message is the launch's first message (P19): typed into the agent
	// once the session is ready (crew.TypeFirstMessage), at most
	// proto.MaxSubmit bytes; spaces alone are none. A session launched
	// with one and no name is named by its first words
	// (session.NameFromMessage). Kept in memory only, never in Info, the
	// launch or a record: a resume or a clone never types it again.
	Message string `json:"message,omitempty"`
	// Way is the way the person's launch runs its agent (issue 1174):
	// "terminal", the default and what a client that sends none means, or
	// "protocol", Run as Chat: the session starts in its terminal all the
	// same (I21) and moves to Chat by itself at the first moment the move
	// can be made (launch_way.go). A person's launch alone reads it.
	Way string `json:"way,omitempty"`
	// prompt, set by Launch, is the line a crew member's agent is given as
	// its first prompt with its launch (crew.LaunchSpec.Prompt), by its
	// catalog entry's prompt recipe; none for a resume.
	prompt string
	// login, set by a resume or a Brakeman turn's launch, is the binding
	// the launch must get again, or Brakeman's folder.
	login loginWant
	// resume, set by Resume, is the agent session id the launch resumes with
	// the agent's recipe; resumedFrom the session it resumes or relaunches.
	resume, resumedFrom string
	// id, set by a resume from a record, is the new session's id, allocated
	// with its receipt before the launch (journal.ReserveResume); "" makes
	// one now.
	id string
	// atLaunch, set by a resume from a record, is its last read, made as
	// the launch takes the conversation (takeConversation) and after it:
	// a refusal ends the launch.
	atLaunch func() *apiError
	// renamed, set by a resume, says Name is one a person renamed the
	// session it resumes to, or its own resumed from (session.Launched.Renamed).
	renamed bool
	// runChat, set by Launch, is the chat of the run the session is a member of.
	runChat *session.ChatRoom
	// reservation is the place reserved for the session among the server's
	// (Registry.Reserve), for a managed run's attempt; nil otherwise.
	reservation *session.Reservation
	// inject and allow, set by Launch for an attempt whose run has a
	// project manifest, are its tree's own names (crew.LaunchSpec.Inject:
	// its ports, its state directory, its preview), set after the crew's
	// as Conductor's own are, and the manifest's env names the server
	// approved (LaunchSpec.Allow), passed on beside the passthrough.
	inject map[string]string
	allow  []string
	// private, set by Launch for an attempt, are the files in its folder that no
	// page opens (crew.LaunchSpec.Private).
	private []string
	// conductorArgs, set by Launch for a Brakeman turn's member, says Args
	// are Conductor's own (the adapter's read-only, model and tools
	// arguments, launchTurn checked them), taken whatever the agent's
	// allowArgs says; its launch carries no MCPAllow beside Conductor's MCP
	// server (agents.MCPFor), as the turn's own switch decides Conductor's
	// tools.
	conductorArgs bool
	// agentSHA256, set by Launch for an attempt of a run launched from a
	// ticket, is the agent selection its plan revision approved
	// (crew.LaunchSpec.AgentSHA256): the session starts only from a
	// catalog entry whose selection it is (agentSelection), and is
	// refused agent_changed otherwise, before any process exists.
	agentSHA256 string
	// ctx bounds the start of the session's process, never its life
	// (ext.Runtime's StartTerminal): a person's launch and a resume give
	// their request's without its cancel, since a session whose client
	// has gone still starts; Launch gives its own. Nil is
	// context.Background.
	ctx context.Context
	// where, set by Launch, is the Runtime the session starts in
	// (crew.LaunchSpec.Where, runtimeAt): empty is the native one.
	where ext.Where
	// memberWay, set by Launch, is the way a crew member's session is
	// launched to run (crew.LaunchSpec.Way): with crew.WayProtocol the
	// engine may move it to its chat at its prompt (session.Options
	// MemberWay), and the version its launch's check qualified is the
	// chat's gate, never probed again.
	memberWay string
	// opens says the launch opens in Chat (session.Options.Opens), and
	// launchMessage that it carried a first message (Options.LaunchMessage):
	// set by a person's launch before the session is made.
	opens, launchMessage bool
	// spawned, set by Launch for a Brakeman turn's member, is handed the
	// session as soon as its process exists, before it is registered: the
	// desk keeps it for its process (memberStarted) even when the
	// registration is refused and the stop after it fails.
	spawned func(*session.Local)
	// Env is set in the process over the agent's own variables: the GOAL of
	// a crew member. JSON cannot set it; a client sending "env" is refused
	// like one sending any other unknown field.
	Env map[string]string `json:"-"`
}

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"sessions": s.registry.List()})
}

func (s *Server) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	var req createSessionRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if agent, ok := s.Catalog().Get(req.AgentID); ok {
		if aerr := s.notTheAgent(agent); aerr != nil {
			writeAPIError(w, aerr)
			return
		}
	}
	// The first message is weighed before anything starts: past its bound
	// no process is made.
	if len(req.Message) > proto.MaxSubmit {
		writeError(w, http.StatusBadRequest, "invalid_request", fmt.Sprintf("message: at most %d bytes", proto.MaxSubmit))
		return
	}
	if strings.TrimSpace(req.Message) == "" {
		req.Message = ""
	}
	if a, ok := s.Catalog().Get(req.AgentID); ok && req.Message != "" && !takesFirstMessage(a) {
		// Typed only at the agent's own prompt, which the server must know.
		writeError(w, http.StatusBadRequest, "first_message_unsupported", "this agent takes no first message: Conductor types one only where it knows the agent's prompt")
		return
	}
	// The way is judged before anything starts: a launch as a chat its
	// agent cannot run is refused in the switch's words, no process made.
	if s.refuseLaunchWay(w, r, &req) {
		return
	}
	req.ctx = context.WithoutCancel(r.Context())
	// Fixed in the session's options before it is published: whether this
	// launch carried a first message, and whether it opens in Chat (a launch
	// as Chat with none, of an agent the listing says opens one).
	req.launchMessage = req.Message != ""
	if a, ok := s.Catalog().Get(req.AgentID); ok && req.Way == session.WayProtocol && req.Message == "" && opensChat(a) {
		req.opens = true
	}
	local, aerr := s.createLocalSession(req, nil)
	if aerr != nil {
		writeAPIError(w, aerr)
		return
	}
	if seam := s.createdSeam; seam != nil {
		seam(local)
	}
	agent, known := s.Catalog().Get(req.AgentID)
	if known {
		s.noteIdentity(local, agent)
	}
	// Kept for the next opening of Launch agent and the welcome, after a
	// restart too (last_launch.go): never its arguments, name or task.
	s.noteLaunch(req.AgentID, req.Cwd, req.Model, req.Effort, req.Way)
	switch {
	case req.opens:
		// It opens in Chat: its first welcome said so (Options.Opens), and
		// its operation moves it once its prompt shows.
		s.openInChat(local)
	case req.Way == session.WayProtocol:
		// Noted before the reply, so the page's first welcome says it.
		s.noteChatAtLaunch(req.ctx, local)
	}
	if req.Message != "" {
		// The reply says the message waits; it is typed on a goroutine of
		// the server's own, which holds its text alone.
		local.SetFirstMessage("waiting")
		info := local.Info()
		fm := crew.FirstMessage{Text: req.Message, PromptShape: known && takesFirstMessage(agent), Wait: s.firstWait}
		s.track(func() { crew.TypeFirstMessage(s.firstCtx, local, fm) })
		writeJSON(w, http.StatusCreated, info)
		return
	}
	writeJSON(w, http.StatusCreated, local.Info())
}

// crewInject is what a crew member's process learns of its place from the
// environment: its crew, run and member, and, for an attempt at a task of
// a managed run (#334), the task, the attempt's number and the task file
// the attempt reads (.conductor/task.md in its worktree). Hints, never
// authority: the server knows which attempt a session is.
func crewInject(ref *session.CrewRef) map[string]string {
	if ref == nil {
		return nil
	}
	env := map[string]string{"CONDUCTOR_CREW": ref.CrewID, "CONDUCTOR_RUN": ref.RunID, "CONDUCTOR_MEMBER": ref.Member}
	if ref.Task != "" {
		env["CONDUCTOR_TASK"] = ref.Task
		env["CONDUCTOR_ATTEMPT"] = strconv.Itoa(ref.Attempt)
		env["CONDUCTOR_TASK_FILE"] = filepath.Join(".conductor", "task.md")
	}
	return env
}

// createLocalSession starts a server session: the agent looked up in the
// catalog, its arguments checked, its working directory through resolveCwd,
// its hooks injected and its environment built, then the session registered
// and announced. It is the one path every server session takes, a crew
// member's too: crewRef, when set, tags the session with its run (Info.Crew)
// and gives its process CONDUCTOR_CREW, CONDUCTOR_RUN and CONDUCTOR_MEMBER.
// Its process starts through a Runtime (req.where, runtimeAt), in the
// folder opened and checked, with the environment built here.
func (s *Server) createLocalSession(req createSessionRequest, crewRef *session.CrewRef) (*session.Local, *apiError) {
	rt, ok := s.runtimeAt(req.where)
	if !ok {
		s.log.Warn("session start failed", "agent", req.AgentID, "err", fmt.Sprintf("no Runtime of this server is %q", req.where))
		return nil, newAPIError(http.StatusBadGateway, "start_failed", "could not start the agent process")
	}
	cat := s.Catalog()
	agent, ok := cat.Get(req.AgentID)
	if !ok {
		if req.agentSHA256 != "" {
			// An attempt whose approved agent was deleted or hidden since:
			// not the selection its plan revision approved either.
			return nil, newAPIError(http.StatusConflict, agentChangedCode, "the agent "+req.AgentID+" is no longer in the catalog its run's launch took it from")
		}
		return nil, newAPIError(http.StatusBadRequest, "invalid_agent", "unknown agent id")
	}
	// Yolo: the launch's choice, else the server's.
	yolo := s.cfg.Yolo
	if req.Yolo != nil {
		yolo = *req.Yolo
	}
	// An attempt of a run launched from a ticket starts only the agent its
	// plan revision approved: the selection of this entry, the one the
	// session is started from, with this launch's yolo choice. It is checked
	// before anything else about the entry, so an entry that is not the
	// approved one (another command that takes no extra arguments, say) is
	// always that, never an ordinary refusal of the launch.
	if req.agentSHA256 != "" && agentSelection(agent, yolo).SHA256 != req.agentSHA256 {
		return nil, newAPIError(http.StatusConflict, agentChangedCode, "the agent "+agent.ID+"'s catalog entry is not the one its run's launch took")
	}
	// The built-in Shell agent starts the account's shell as it is now
	// (catalog.AtLaunch); judged after the approved selection, which is
	// the catalog's entry.
	agent = cat.AtLaunch(agent)
	if len(req.Args) > 0 && !agent.AllowArgs && !req.conductorArgs {
		return nil, newAPIError(http.StatusBadRequest, "args_not_allowed", "this agent does not accept extra arguments")
	}
	if len(req.Args) > maxLaunchArgs {
		return nil, newAPIError(http.StatusBadRequest, "invalid_request", "too many arguments")
	}
	for _, a := range req.Args {
		if strings.ContainsRune(a, 0) || len(a) > 4096 {
			return nil, newAPIError(http.StatusBadRequest, "invalid_request", "invalid argument")
		}
	}
	if !req.conductorArgs {
		if aerr := s.needsValue(agent, req.Args); aerr != nil {
			return nil, aerr
		}
	}
	effortArgs, aerr := s.launchEffort(agent, req.Effort, req.Args)
	if aerr != nil {
		return nil, aerr
	}
	if len(req.Args)+len(effortArgs) > maxLaunchArgs {
		return nil, newAPIError(http.StatusBadRequest, "invalid_request", "too many arguments")
	}
	req.Args = append(slices.Clip(req.Args), effortArgs...)
	cwdInput := req.Cwd
	if cwdInput == "" {
		cwdInput = agent.Cwd
	}
	if cwdInput == "" {
		cwdInput = s.cfg.DefaultCwd
	}
	folder, err := s.openCwd(cwdInput)
	if err != nil {
		return nil, newAPIError(http.StatusBadRequest, "invalid_cwd", err.Error())
	}
	// The session takes the folder; a launch that stops before closes it.
	keepFolder := false
	defer func() {
		if !keepFolder {
			folder.Close()
		}
	}()
	cwd := folder.Path()
	name := session.CutSessionName(req.Name)
	if name == "" && req.Message != "" {
		// Named by its first message's first words.
		name = session.NameFromMessage(req.Message)
	}
	if name == "" {
		name = fmt.Sprintf("%s #%d", agent.Name, s.nextCounter())
	}
	cols, rows := req.Cols, req.Rows
	if cols == 0 {
		cols = 80
	}
	if rows == 0 {
		rows = 24
	}
	if !proto.ValidDimension(cols) || !proto.ValidDimension(rows) {
		return nil, newAPIError(http.StatusBadRequest, "invalid_request", "terminal size out of range")
	}
	// An agent with a screen pattern gets the detector. The catalog held the
	// pattern to the same rules when it took the agent in.
	sig := agent.EffectiveSignal()
	var pattern *regexp.Regexp
	if sig.Kind == catalog.SignalPattern {
		if pattern, err = catalog.CompilePattern(sig.Pattern); err != nil {
			return nil, newAPIError(http.StatusInternalServerError, "invalid_agent", "the agent's signal pattern is invalid")
		}
	}
	// An agent that reports through hooks gets them at launch: its adapter's
	// flags after the command and the user's arguments, and its adapter's
	// environment under the agent's own, so a variable the agent sets keeps
	// its value. The hooks are the assets `conductor serve` wrote at startup.
	// What the request sets (a crew's GOAL) goes over both.
	// Yolo, chosen above, is applied when the agent has a recipe, whose
	// arguments follow the user's and whose environment goes over the
	// agent's own, through the same filtered environment, never with
	// Conductor's own variables.
	applied := yolo && !agent.Yolo.Empty()
	// With yolo on nobody is asked whether to trust the folder: an agent that
	// takes its trust as an argument (Codex) gets it for this launch alone, and
	// one that keeps it in its settings (Claude Code) finds it there. So it is
	// for a turn of Brakeman's or a planner's, which the server's yolo does not
	// let act, but which nobody watches start.
	trusts := applied || req.conductorArgs && s.cfg.Yolo
	extra, adapterEnv := agents.InjectFor(agent.Adapter, agents.HooksDir(s.cfg.DataDir), sig, applied)
	// A Codex terminal whose chat may take its conversation up holds a move
	// to Chat to the conversation its window title names
	// (session.Options.ThreadGate). Its title names it only where the
	// launch asks for it, and the launch asks only where the program's
	// version is known now to be one the chat was qualified on (the cached
	// answer, else one probe bounded as the move's own): decided once, for
	// this terminal and the one a move back starts with the same words.
	threadGate := !agent.Protocol.Off() && agent.Protocol.Name == agentproto.CodexAppServer
	threadTitle := false
	if threadGate && agentproto.Qualified(agent.Protocol.Name, s.versionNow(cmp.Or(req.ctx, context.Background()), agent)) {
		extra, threadTitle = agents.ThreadTitleArgs(extra)
	}
	// The agent's own session: resumed by its recipe, or named at launch when
	// the recipe lets Conductor choose; its arguments go right after the
	// command, as Codex resumes with a subcommand.
	argv := append([]string{}, agent.Command...)
	// The first prompt goes before every other argument, so that no list
	// among them takes it for one of its own, and a move back to the terminal
	// (tailAt) never gives it again.
	givenPrompt := ""
	if args := agent.Prompt.AtLaunch(req.prompt); req.prompt != "" && req.resume == "" && len(args) > 0 {
		argv, givenPrompt = append(argv, args...), req.prompt
	}
	var agentSession *session.AgentSession
	if req.resume == "" && req.resumedFrom != "" {
		// A relaunch takes up no conversation, but starts nothing beside
		// the process of the session it relaunches (takeConversation).
		if aerr := s.takeConversation("", req.resumedFrom); aerr != nil {
			return nil, aerr
		}
	}
	switch r := agent.Session; {
	case req.resume != "":
		// One live session per agent conversation: the conversation is
		// taken now, before the process starts, and let go as this returns
		// (registered, the session itself holds it; failed, a retry may).
		if aerr := s.takeConversation(req.resume, req.resumedFrom); aerr != nil {
			return nil, aerr
		}
		defer s.releaseResume(req.resume)
		// Read after the conversation's holders, so that whatever they
		// let go of before it is seen by it (a resume from a record:
		// whether the record's end was observed).
		if req.atLaunch != nil {
			if aerr := req.atLaunch(); aerr != nil {
				return nil, aerr
			}
		}
		argv = append(argv, catalog.Expand(r.ResumeArgs, req.resume)...)
		agentSession = &session.AgentSession{ID: req.resume, Resumable: true, Source: session.AgentSessionResumed}
	case !r.Empty() && len(r.StartArgs) > 0:
		id := newAgentSessionID(r.NewID)
		argv = append(argv, catalog.Expand(r.StartArgs, id)...)
		agentSession = &session.AgentSession{ID: id, Source: session.AgentSessionSet}
	}
	// Where the arguments after the command and the conversation's begin:
	// a move back to the terminal resumes with them (chatLaunch.termTail).
	tailAt := len(argv)
	argv = append(argv, req.Args...)
	// The model, through the adapter's flag after the launch's own
	// arguments, which are judged beside it (launchModel).
	modelArgs, aerr := launchModel(agent, req.Model, req.Args)
	if aerr != nil {
		return nil, aerr
	}
	argv = append(argv, modelArgs...)
	if applied {
		argv = append(argv, agent.Yolo.Args...)
	}
	if trusts {
		argv = append(argv, agents.TrustArgsFor(agent.Adapter, cwd, argv, func() []string {
			ctx, cancel := context.WithTimeout(context.Background(), gitCheckTimeout)
			defer cancel()
			return crew.RepoRoots(ctx, cwd)
		})...)
	}
	argv = append(argv, extra...)
	if ad, ok := agents.Get(agent.Adapter); ok && crewRef != nil && ad.CrewArgs != nil {
		argv = append(argv, ad.CrewArgs()...)
	}
	// Conductor's MCP server, for the agents that take one at launch.
	var mcpArgs []string
	if s.cfg.MCP() {
		// Conductor's own reporting tools allowed with it, but for a
		// Brakeman turn, whose switch decides them (turnArgs).
		mcpArgs = agents.MCPFor(agent.Adapter, agents.HooksDir(s.cfg.DataDir), !req.conductorArgs)
		argv = append(argv, mcpArgs...)
	}
	// The environment and the login (launchEnv: the entry's, the server's
	// and this launch's part, then the login decided over them).
	passthrough, env, bound, _, holds, counted, releaseAccount, aerr := s.launchEnv(agent, adapterEnv, applied, req.Env, req.allow, req.Account, cwd, req.login)
	if aerr != nil {
		return nil, aerr
	}
	// The account's reservation is let go as this returns, but a process
	// started whose session the registry does not hold (its registration
	// refused, its stop failed) holds it until that process has ended.
	var unlisted *session.Local
	defer func() {
		if p := unlisted; p != nil {
			select {
			case <-p.ProcessDone():
			default:
				go func() { <-p.ProcessDone(); releaseAccount() }()
				return
			}
		}
		releaseAccount()
	}()
	// A process on a Runtime other than the native one starts under the
	// tool's own login alone: a login of this server's (a folder, a value)
	// is nothing a guest has.
	if req.where != "" && req.where != ext.WhereNative && bound.Source != session.SourceOwn {
		return nil, newAPIError(http.StatusBadRequest, "invalid_account", "this run's Runtime cannot take a login from this server: "+loginWords(bound))
	}
	// What the session watches on its screen: the trust question and its
	// answers, the other questions, the window title that says the agent
	// works (Codex's, with the title its adapter's launch asks for),
	// whether it reports taking a prompt, and its prompt at rest (its
	// prompt shape: where a line's text is typed while the startup watch
	// lasts, and the one screen a Brakeman turn's line and a first message
	// are typed into). A hosted session of the same agent is handed the
	// same recipe (agents.Recipe, ws_host.go), its prompt shape too when
	// its host says it takes it.
	watch, err := agents.CompileRecipe(agents.Recipe(agent))
	if err != nil {
		return nil, newAPIError(http.StatusInternalServerError, "invalid_agent", err.Error())
	}
	id := req.id
	if id == "" {
		id = session.NewID()
	}
	agentToken, agentHash := share.NewToken()
	// Live from its minting, before its process starts: the launch owns its
	// entry until it hands it to the session (TakeAgentToken), which owns it
	// to its end; a launch that fails first removes it as this returns.
	entry := session.AddToken(&s.agentTokens, agentHash)
	defer entry.Remove()
	notifyURL := s.notifyBase() + "/api/sessions/" + id + "/attention"
	// The binary the hooks run, for what the agent runs itself (the skill).
	bin, _ := agents.Binary()
	inject := pty.Inject(id, notifyURL, agentToken, bin)
	// Its agent's id (what a crew it forms names for itself) and the skill
	// (for an agent without a skills directory to read); the skill goes
	// into the agent's own skills directory first.
	inject["CONDUCTOR_AGENT"] = agent.ID
	hooksDir := agents.HooksDir(s.cfg.DataDir)
	if skill := agents.SkillFile(hooksDir); skill != "" {
		inject["CONDUCTOR_SKILL"] = skill
	}
	s.installSkillAtLaunch(agent.Adapter, hooksDir)
	// BuildEnv keeps CONDUCTOR_* out of env: a crew's travel with Inject's,
	// and an attempt's tree's after them (the engine's own names).
	maps.Copy(inject, crewInject(crewRef))
	maps.Copy(inject, req.inject)
	launchHook("checked")
	// The process starts in the folder opened and checked, not at its path.
	dirFile, err := folder.Dir()
	if err != nil {
		return nil, newAPIError(http.StatusBadRequest, "invalid_cwd", "working directory does not exist")
	}
	procEnv := pty.BuildEnv(pty.ParentEnv(), passthrough, env, inject)
	// An agent whose links open in the browser its settings name (#436)
	// opens them itself through Conductor's opener, unless it has a BROWSER
	// of its own (its env, its envPassthrough, the launch's). With
	// agents.selfService off the open route refuses every open, so the
	// agent keeps its own way of opening links.
	if agent.Browser.Named() && bin != "" && s.cfg.SelfService() {
		if opener, err := agents.Opener(hooksDir, bin); err != nil {
			s.log.Warn("the opener for BROWSER could not be written; the agent opens links its own way", "agent", agent.ID, "err", err)
		} else {
			procEnv = agents.WithOpener(procEnv, opener)
		}
	}
	// The binding's Login is read from the environment the process starts
	// with, whole; a launch made again starts only when it is the one it
	// was bound to (a record keeps the id, the source and the adapter
	// alone, whose login is the folder's: keptLogin).
	bound.Login = loginOf(agent.Adapter, cwd, pty.Lookup(procEnv))
	if was := req.login.bound; was != nil {
		want := *was
		if req.login.kept {
			want.Folder, want.Login = bound.Folder, keptLogin(cmp.Or(req.login.adapter, agent.Adapter), bound.Folder)
		}
		if bound.ID != want.ID || bound.Source != want.Source || bound.Folder != want.Folder || bound.Login != want.Login {
			dirFile.Close()
			return nil, accountGone(want, bound)
		}
	}
	// An agent whose environment moves its configuration directory (a copy
	// of Claude Code under a CLAUDE_CONFIG_DIR of its own, #291) reads its
	// skills there: the skill goes there too.
	s.installSkillInConfigDir(agent.Adapter, agents.ConfigDirOf(agent.Adapter, pty.Lookup(procEnv)), hooksDir)
	startCtx := req.ctx
	if startCtx == nil {
		startCtx = context.Background()
	}
	// Where the session runs, and, for a native one, what its folder is at
	// before its process starts (its record's launch revision).
	where := req.where
	if where == "" {
		where = ext.WhereNative
	}
	if trusts && where == ext.WhereNative {
		if err := s.saveTrust(startCtx, agent.Adapter, cwd, dirFile, pty.Lookup(procEnv)); err != nil {
			s.log.Warn("the agent will ask whether to trust its folder", "agent", agent.ID, "err", err)
		}
	}
	rev, repo := s.launchRevision(where, cwd, dirFile)
	// From before its process starts until this returns, a report for id
	// waits for the registry to hold it (launching.go).
	defer s.starting.begin(id)()
	term, err := rt.StartTerminal(startCtx, ext.TerminalSpec{
		Argv:    argv,
		Dir:     cwd,
		DirFile: dirFile,
		Env:     procEnv,
		Cols:    cols,
		Rows:    rows,
		Ref:     processRefOf(id, crewRef),
	})
	dirFile.Close()
	if err != nil {
		repo.Close()
		s.log.Warn("session start failed", "agent", agent.ID, "err", err)
		return nil, newAPIError(http.StatusBadGateway, "start_failed", "could not start the agent process")
	}
	s.launchSeam("started", id)
	info := session.Info{
		ID:           id,
		Name:         name,
		Kind:         session.KindServer,
		AgentID:      agent.ID,
		Command:      argv,
		Cwd:          cwd,
		Status:       session.StatusRunning,
		Cols:         cols,
		Rows:         rows,
		Branch:       session.GitBranch(cwd),
		Yolo:         applied,
		AgentSession: agentSession,
		ResumedFrom:  req.resumedFrom,
		CreatedAt:    time.Now().UTC(),
	}
	if crewRef != nil {
		ref := *crewRef
		info.Crew = &ref
	}
	launched := session.Launched{AgentID: agent.ID, Name: name, Cwd: cwd, Args: slices.Clone(req.Args), Env: maps.Clone(req.Env), Yolo: yolo, Renamed: req.renamed,
		Account: bound, Model: req.Model, Adapter: agent.Adapter, Holds: holds, Counted: counted}
	// Its record exists before the session can keep an entry, and the
	// session's hooks feed it (recordHooks).
	var rc *recorder
	if s.recording() {
		version := ""
		if id, ok := s.cachedIdentity(agent); ok && id.Identified {
			version = id.Version
		}
		rc = s.beginServerRecord(info, launched, agent.Adapter, agent.Name, version, where, rev, repo)
	} else {
		repo.Close()
	}
	// What its chat's child would start from (kept below, once the session
	// is listed), made now: whether the launch could ever take a fresh move
	// to Chat is judged from it before the session is published.
	cl := chatLaunch{
		where: where, agent: agent.Copy(), yolo: applied, model: slices.Clone(modelArgs), args: slices.Clone(req.Args),
		env: chatEnv(procEnv), folder: folder, ref: processRefOf(id, crewRef), mcp: slices.Clone(mcpArgs),
		termTail: slices.Clone(argv[tailAt:]), termOwn: slices.Concat(extra, mcpArgs),
		termEnv: slices.Clone(procEnv), cols: cols, rows: rows,
	}
	opts := session.Options{
		ScrollbackBytes:     s.cfg.ScrollbackBytes,
		MaxViewers:          s.cfg.MaxViewersPerSession,
		FileView:            string(s.cfg.FileView),
		FileEdit:            string(s.cfg.FileEdit),
		FileDenyFunc:        s.fileDeny,
		Private:             req.private,
		Transport:           proto.TransportWS,
		Log:                 s.log,
		Tokens:              &s.agentTokens,
		OnChange:            s.localChange,
		OnActivity:          s.localActivity,
		OnChat:              s.localChat,
		OnOutput:            s.outputArrived,
		OnTranscriptPiece:   s.transcriptPiece,
		OnTranscriptDropped: s.transcriptDropped,
		RunChat:             req.runChat,
		Pattern:             pattern,
		WatchGit:            true,
		Launched:            launched,
		Folder:              folder,
		// Where the agent keeps its plans outside the folder (#289), from
		// its adapter and the environment the process was given: the
		// directory the agent itself writes to.
		Plans: agents.PlansDir(agent.Adapter, pty.Lookup(procEnv), cwd),
		ModelTokens: func(id string, since, until time.Time) (int64, int64, bool) {
			used, ok := agents.ReadTokens(agent.Adapter, pty.Lookup(procEnv), id, since, until)
			return used.In, used.Out, ok
		},
		GivenPrompt: givenPrompt,
		// A crew member launched to run as a chat (design 14).
		MemberWay:     req.memberWay,
		MemberResumes: req.memberWay != "" && req.resume != "",
		// A person's launch as Chat with no first message (launch_way.go).
		Opens:         req.opens,
		LaunchMessage: req.launchMessage,
		// Whether it could ever take a fresh move to Chat (fresh.go): its
		// page keeps a pointer's moves from the program while it can.
		FreshChat: s.freshCapable(&cl),
		// The Shell agent's session, whatever shell its entry starts, ends
		// as a closed terminal ends: its shell is hung up first, so that
		// its jobs end with it (session.Options.HangUpFirst). Decided by
		// the catalog entry it was launched from, never by the program.
		HangUpFirst: agent.ID == catalog.ShellID,
	}
	// The trust question and the startup ones, the questions asked during
	// the work, the working title, the prompt's report and its shape: as a
	// hosted session of the agent sets them (hostagent).
	watch.Apply(&opts)
	if agent.Prompt != nil {
		opts.PromptMark, opts.PromptEmpty = agent.Prompt.Mark, agent.Prompt.Empty
	}
	opts.ThreadGate, opts.ThreadTitle = threadGate, threadTitle
	s.recordHooks(rc, &opts)
	if rc != nil {
		s.recordSeam("beforeMade", id)
	}
	local := session.NewLocal(info, session.RuntimeProcess(term), s.registeredOptions(opts))
	s.made(rc, local)
	local.TakeAgentToken(agentToken, entry.Hand())
	if req.spawned != nil {
		req.spawned(local)
	}
	if where != ext.WhereNative {
		// Its side shell would run where it runs: none is offered
		// (sideshell.go). Kept before it is listed, so no ask finds it
		// listed and not yet marked.
		s.shells.elsewhere.Store(id, struct{}{})
	}
	if err := s.registry.AddReserved(local, req.reservation); err != nil {
		s.shells.elsewhere.Delete(id)
		unlisted = local
		s.abandon(rc)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = local.Stop(ctx)
		return nil, newAPIError(http.StatusConflict, "too_many_sessions", "session limit reached")
	}
	keepFolder = true
	// What its chat's child starts from, for an agent that has one (the
	// protocol way): in memory, while the session is listed.
	s.keepChatLaunch(id, cl, req.memberWay == crew.WayProtocol)
	// Its registration complete, its record reconciled once: an exit
	// before the registry held it is read now.
	s.registered(rc)
	s.capacity.started(agent.ID, counted)
	s.log.Info("session started", "session", id, "agent", agent.ID, "pid", term.Process().PID, "yolo", applied)
	if yolo && !applied {
		local.Record(session.ActivityEntry{Type: session.ActivityStatus, Message: noYoloRecipe(agent)})
	}
	// Published while listed, as every change is (localChange): a session
	// that ended and was removed at once is not brought back by its launch.
	s.events.publishLatest(id, s.listedInfo)
	s.router.mark(id)
	s.publish(local)
	return local, nil
}

// saveTrust marks the folder of a launch trusted in the settings of an agent that
// keeps its trust there (Adapter.SaveTrust), by the main checkout of its repository:
// the folder opened and checked, dir, under the name it has now, and not what cwd
// leads to since. The launch waits for that while ctx lasts, gitCheckTimeout at most.
func (s *Server) saveTrust(ctx context.Context, adapter, cwd string, dir *os.File, getenv func(string) string) error {
	ad, ok := agents.Get(adapter)
	if !ok || ad.SaveTrust == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, gitCheckTimeout)
	defer cancel()
	at, opened := gitcli.OpenedPath(dir, cwd)
	folder, err := filepath.EvalSymlinks(at)
	if err != nil {
		return err
	}
	still := func() bool { return s.sameFolder(folder, at) && opened() }
	roots := crew.RepoRoots(ctx, folder)
	if !still() {
		return errors.New("its folder was moved meanwhile")
	}
	return ad.SaveTrust(ctx, getenv, folder, roots[len(roots)-1], still)
}

// noYoloRecipe is the notice of a launch with yolo on whose agent has no yolo
// recipe: it is launched as it would be without.
func noYoloRecipe(agent catalog.Agent) string {
	return "yolo is on, but " + agent.Name + " has no yolo recipe: launched without one"
}

// localChange is the OnChange hook of a server session: the change goes to
// the event hub, and to the runs, whose waiting handoffs a member's change
// may let go (a prompt cleared records no activity entry). The runs' hook
// never waits.
// localChat is the OnChat hook of a server session: its chat reaches the
// browsers' unread counts over the events stream.
func (s *Server) localChat(id string, m session.ChatMessage) {
	s.events.chat(id, "", m)
	if pub := s.publishedOf(id); pub != nil {
		pub.OnChat(id, m)
	}
}

// listed says whether the registry holds a session with id. The event hub
// asks it under its own lock (publishIf); the registry never calls the hub
// under its lock.
func (s *Server) listed(id string) bool {
	_, ok := s.registry.Get(id)
	return ok
}

// listedInfo is the Info of a server session the registry lists, as it is
// now; false for one it does not (removed, or not yet registered). The event
// hub asks it under its own lock (publishLatest).
func (s *Server) listedInfo(id string) (session.Info, bool) {
	l, ok := s.lookupLocal(id)
	if !ok {
		return session.Info{}, false
	}
	return l.Info(), true
}

// localChange is the OnChange hook of a server session. Every change reaches
// the runs, the session's links and its publication; the browsers hear only
// of a session the server still lists, so a viewer leaving one that was
// removed does not bring it back.
func (s *Server) localChange(info session.Info) {
	// The browsers get the session as it is when the hub sends it, not the
	// snapshot handed here, which a later change may already have overtaken.
	s.events.publishLatest(info.ID, s.listedInfo)
	s.runs.OnChange(info)
	if s.brakeman != nil {
		s.brakeman.sessionChanged(info)
	}
	s.router.mark(info.ID)
	if info.Status.Ended() {
		s.endLinks(info.ID)
	}
	if pub := s.publishedOf(info.ID); pub != nil {
		pub.OnChange(info)
		// A session moved to Chat on a switchyard too old for its frames
		// is published no longer (move.go).
		s.endChatOnOlderSwitchyard(info)
	}
}

func (s *Server) nextCounter() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.counter++
	return s.counter
}

// launchHookFn, when set (by a test), runs as a launch's working directory
// is "resolved" (its path, by resolveCwd) and once it is "checked" (opened
// through its allowed root), before the process starts (launchHook).
var launchHookFn atomic.Pointer[func(stage string)]

func launchHook(stage string) {
	if fn := launchHookFn.Load(); fn != nil {
		(*fn)(stage)
	}
}

// openCwd is resolveCwd for a launch: cwd resolved and checked by path as
// resolveCwd does, then opened through the allowed root it lies under
// (session.OpenFolderIn, an os.Root), so that the folder opened is under
// that root whatever a link on its way does meanwhile. The session's
// process starts in that folder and its Files tab serves it, whatever its
// path names later.
func (s *Server) openCwd(cwd string) (*session.Folder, error) {
	return openCwdIn(cwd, s.roots.list())
}

// openCwdIn is openCwd under roots, the allowed roots as the holder had
// them once (rootList.list), so that the check by path and the open go by
// the same list. Each root's links are resolved at each use, the open's
// after the path's check.
func openCwdIn(cwd string, roots []allowedRoot) (*session.Folder, error) {
	real, err := resolveCwdIn(cwd, roots)
	if err != nil {
		return nil, err
	}
	var opened error // an open through a root that holds it, failed
	launchHook("resolved")
	for _, root := range roots {
		// The root as allowed: the folder is opened only through that one.
		rootReal, same, ok := root.resolve()
		if !ok {
			continue
		}
		rel, err := filepath.Rel(rootReal, real)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		launchHook("root")
		f, err := session.OpenFolderInWith(rootReal, rel, same)
		if err == nil {
			return f, nil
		}
		opened = err
	}
	if opened == nil {
		opened = errOutsideRoots
	}
	return nil, &cwdError{"working directory is outside the allowed roots", opened}
}

// errOutsideRoots and errNotADirectory are why resolveCwd and openCwd
// refuse a folder that is there: one outside every allowed root, a path
// that is not a directory.
var (
	errOutsideRoots  = errors.New("outside the allowed roots")
	errNotADirectory = errors.New("not a directory")
)

// cwdError is resolveCwd's and openCwd's refusal: its words, and the error
// of the look that made it (Unwrap), so a caller can tell a folder that is
// not there from one that could not be read (availability, answerOf).
type cwdError struct {
	words string
	err   error
}

func (e *cwdError) Error() string { return e.words }
func (e *cwdError) Unwrap() error { return e.err }

// resolveCwd makes cwd absolute, follows symlinks, and requires it to be an
// existing directory under one of the allowed roots. A launch opens it
// through its root (openCwd); a check alone (a resume's, the pickers')
// takes the path.
func (s *Server) resolveCwd(cwd string) (string, error) {
	return resolveCwdIn(cwd, s.roots.list())
}

// resolveCwdIn is resolveCwd under roots, the allowed roots as the holder
// had them once (rootList.list).
func resolveCwdIn(cwd string, roots []allowedRoot) (string, error) {
	abs, err := filepath.Abs(cwd)
	if err != nil {
		return "", errors.New("invalid working directory")
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", &cwdError{"working directory does not exist", err}
	}
	fi, err := os.Stat(real)
	if err == nil && !fi.IsDir() {
		err = errNotADirectory
	}
	if err != nil {
		return "", &cwdError{"working directory is not a directory", err}
	}
	for _, root := range roots {
		rootReal, _, ok := root.resolve()
		if !ok {
			continue
		}
		if real == rootReal || strings.HasPrefix(real, rootReal+string(filepath.Separator)) {
			return real, nil
		}
	}
	return "", &cwdError{"working directory is outside the allowed roots", errOutsideRoots}
}

func (s *Server) handleGetSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	p, ok := s.authenticate(w, r, true)
	if !ok {
		return
	}
	// A switchyard's workbench token reads what its listing says, with no role.
	if p.role(id) == "" && !p.admin {
		if !s.limiter.allow(clientKey(r)) {
			writeError(w, http.StatusTooManyRequests, "rate_limited", "too many requests")
			return
		}
		writeError(w, http.StatusUnauthorized, "unauthorized", "no access to this session")
		return
	}
	d, ok := s.registry.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "no such session")
		return
	}
	out := map[string]any{"session": d.Info(), "role": p.role(id)}
	if p.admin {
		out["links"] = s.sessionLinks(id, d)
		// What a clone takes by default (#434): an admin's alone, and never
		// the launch's environment.
		if local, ok := d.(*session.Local); ok {
			out["launch"] = launchOf(local.Launched())
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// handleDeleteSession stops a running session; a second DELETE on an ended
// session removes it from the listing.
func (s *Server) handleDeleteSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	d, ok := s.registry.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "no such session")
		return
	}
	if d.Info().Status.Ended() {
		s.registry.Remove(id)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 15*time.Second)
	defer cancel()
	if err := d.Stop(ctx); err != nil {
		s.log.Warn("stop failed", "session", id, "err", err)
		writeError(w, http.StatusInternalServerError, "stop_failed", "could not stop the session")
		return
	}
	writeJSON(w, http.StatusOK, d.Info())
}

// renameRequest is the body of PATCH /api/sessions/{id}.
type renameRequest struct {
	Name string `json:"name"`
}

// maxRenameBody bounds a rename's body: a name cut to proto.MaxSessionName
// bytes, with room for one sent longer, which is cut.
const maxRenameBody = 4 << 10

// handleRenameSession renames a server session, running or ended: 200 with
// its Info. The change reaches the events stream as a session event (the
// session's OnChange), and a resume of the session starts under the new name
// (Local.Launched; a member's through Launch). A hosted session is named by
// its host.
func (s *Server) handleRenameSession(w http.ResponseWriter, r *http.Request) {
	var req renameRequest
	if err := decodeJSONLimit(w, r, &req, maxRenameBody); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	d, ok := s.registry.Get(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "no such session")
		return
	}
	local, ok := d.(*session.Local)
	if !ok {
		writeError(w, http.StatusBadRequest, "hosted_session", "a hosted session is named by its host")
		return
	}
	name := session.CleanSessionName(req.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "invalid_name", "the name is empty without its control characters and surrounding space")
		return
	}
	local.Rename(name)
	writeJSON(w, http.StatusOK, local.Info())
}

// installSkillAtLaunch puts the Conductor skill where the adapter's agent
// reads skills, in the server user's home, once per adapter since the
// server started (agents.installSkill, on by default): a SKILL.md of the
// user's own is left to them, said once in the log. Nothing here stops the
// launch. A line names the agent's adapter and what happened, never a path
// or an error that holds one: the folder may be a registered account's.
func (s *Server) installSkillAtLaunch(adapter, hooksDir string) {
	if adapter == "" || s.home == "" || !s.cfg.InstallSkill() {
		return
	}
	s.skillMu.Lock()
	done := s.skillDone[adapter]
	s.skillDone[adapter] = true
	s.skillMu.Unlock()
	if done {
		return
	}
	path, changed, err := agents.InstallSkill(adapter, s.home, hooksDir)
	switch {
	case path == "":
	case errors.Is(err, agents.ErrByHand):
		s.log.Info("the agent's skills directory holds a SKILL.md of the user's own, which stays; conductor skill prints Conductor's", "adapter", adapter)
	case err != nil:
		s.log.Warn("skill install failed", "adapter", adapter)
	case changed:
		s.log.Info("skill installed", "adapter", adapter)
	}
}

// installSkillInConfigDir puts the Conductor skill under dir, the
// configuration directory of its own the adapter's agent is launched with
// (agents.ConfigDirOf; "" for none), once per adapter and directory since the
// server started, as installSkillAtLaunch does for the home. Nothing here
// stops the launch. A line names the agent's adapter and what happened,
// never a path or an error that holds one, for any launch: the folder may
// be where a login lives (a registered account's, whatever the binding's
// source).
func (s *Server) installSkillInConfigDir(adapter, dir, hooksDir string) {
	if adapter == "" || dir == "" || !s.cfg.InstallSkill() {
		return
	}
	key := adapter + "\x00" + dir
	s.skillMu.Lock()
	done := s.skillDone[key]
	s.skillDone[key] = true
	s.skillMu.Unlock()
	if done {
		return
	}
	_, changed, err := agents.InstallSkillIn(adapter, dir, hooksDir)
	switch {
	case errors.Is(err, agents.ErrByHand):
		s.log.Info("the agent's configuration directory holds a SKILL.md of the user's own, which stays; conductor skill prints Conductor's", "adapter", adapter)
	case err != nil:
		s.log.Warn("skill install in the agent's configuration directory failed", "adapter", adapter)
	case changed:
		s.log.Info("skill installed in the agent's configuration directory", "adapter", adapter)
	}
}

// registeredOptions are the options of every session the server registers
// (its registry lists it), given through this one place: such a session
// keeps a model of its terminal (session.Options.Model), so that a window
// that asks for the terminal's state is written it, and, where the server
// keeps the copied-output check, feeds the check its terminal's history
// (session.Options.OnTermText), which the check reads with its model. A
// side shell, which the registry never lists, keeps neither
// (sideshell.go).
func (s *Server) registeredOptions(opts session.Options) session.Options {
	opts.Model = true
	if s.termText != nil {
		opts.OnTermText = s.termText
	}
	return opts
}
