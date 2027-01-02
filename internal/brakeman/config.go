package brakeman

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Config is Brakeman's configuration, one document, brakeman/config.json,
// written only through the admin's route (docs/plans/brakeman.md, The
// configuration). It has no yolo field: a turn always runs in its
// adapter's read-only mode and never with the yolo recipe.
type Config struct {
	Enabled bool   `json:"enabled"`
	AgentID string `json:"agentId"` // a catalog agent; "" for none
	// Account is the folder the agent's login lives in, set in its
	// session as its adapter's ConfigDirEnv (CLAUDE_CONFIG_DIR,
	// CODEX_HOME): a reference, never read by Conductor beyond a stat.
	// "" is the agent's default login on this machine.
	Account string `json:"account,omitempty"`
	Model   string `json:"model,omitempty"` // "" is the agent's default
	Cwd     string `json:"cwd"`             // the folder its turns run in
	// AllowConductorTools lets the agent call Conductor's MCP tools
	// without asking, where its adapter can say so (Claude Code).
	AllowConductorTools bool        `json:"allowConductorTools"`
	Visibility          Visibility  `json:"visibility"`
	Scope               Scope       `json:"scope"`
	Permissions         Permissions `json:"permissions"`
	Wake                Wake        `json:"wake"`
	Budget              Budget      `json:"budget"`
	Rev                 int64       `json:"rev"`
	UpdatedAt           time.Time   `json:"updatedAt"`
}

// Visibility is what Brakeman may see, a switch a class.
type Visibility struct {
	Runs      bool `json:"runs"`      // runs, tasks, attempts, check receipts, messages, blockers
	Logs      bool `json:"logs"`      // check logs' text; without it a receipt carries its exit, subject and SHA-256
	Dispatch  bool `json:"dispatch"`  // projects, tickets, comments, history
	Sessions  bool `json:"sessions"`  // the sessions list: names, states, questions, quiet time
	Touched   bool `json:"touched"`   // the touched index
	Terminals bool `json:"terminals"` // a session's screen text; off by default
	// Capacity is the capacity view: each agent's usage on its accounts,
	// labels and figures, never a folder (docs/plans/capacity.md, PR-6).
	// On in DefaultConfig; a configuration saved before it has none, and
	// reads it off until the person turns it on.
	Capacity bool `json:"capacity"`
}

// The visibility classes, as a read log and a footprint name them.
const (
	ClassRuns      = "runs"
	ClassLogs      = "logs"
	ClassDispatch  = "dispatch"
	ClassSessions  = "sessions"
	ClassTouched   = "touched"
	ClassTerminals = "terminals"
	ClassCapacity  = "capacity"
)

// Classes is every visibility class, in the order Visibility has them.
var Classes = []string{ClassRuns, ClassLogs, ClassDispatch, ClassSessions, ClassTouched, ClassTerminals, ClassCapacity}

// Has reports whether the class is visible; an unknown class never is.
func (v Visibility) Has(class string) bool {
	switch class {
	case ClassRuns:
		return v.Runs
	case ClassLogs:
		return v.Logs
	case ClassDispatch:
		return v.Dispatch
	case ClassSessions:
		return v.Sessions
	case ClassTouched:
		return v.Touched
	case ClassTerminals:
		return v.Terminals
	case ClassCapacity:
		return v.Capacity
	}
	return false
}

// Scope narrows what Brakeman may see. A selector left empty is all; one
// given narrows, at most MaxSelector entries each. Admits combines them.
type Scope struct {
	Projects []string `json:"projects,omitempty"` // Dispatch project keys
	Repos    []string `json:"repos,omitempty"`    // absolute repository roots
	Crews    []string `json:"crews,omitempty"`    // crew ids
	Runs     []string `json:"runs,omitempty"`     // run ids
	Sessions []string `json:"sessions,omitempty"` // session ids
}

// Permissions is what Brakeman may do. Observe is true whenever Enabled
// is. Draft (draft_ticket/1, draft_crew/1, handoff/1) and Propose
// (proposal/1, decision/1) are the person's to turn off; both off is
// observe only, and a brief with an item they do not allow is refused.
// Act names the operations BK2 grants, from the closed list Grantable:
// only the admin's configuration route writes it.
type Permissions struct {
	Observe bool     `json:"observe"`
	Draft   bool     `json:"draft"`
	Propose bool     `json:"propose"`
	Act     []string `json:"act,omitempty"`
}

// The operations BK2 grants (docs/plans/brakeman.md, PR-12), each one
// operation that Brakeman's principal sends to that operation's own
// route: launching a ticket's approved plan revision (DS2's launch),
// requesting a supported repair of a candidate (RV1's request changes),
// preparing a follow-up revision of an approved one (DS2's proposal,
// which a person still approves), routing a decision to the operator
// (DR1's routing, never its answer). Approving a plan revision, answering
// a decision, changing a gate, accepting a task, editing the
// configuration and closing anything are none of them, whatever is
// granted.
const (
	ActLaunchApprovedPlan = "launch_approved_plan"
	ActRequestRepair      = "request_repair"
	ActPrepareFollowup    = "prepare_followup"
	ActRouteDecision      = "route_decision"
)

// Grantable is the closed list of the operations Brakeman may be
// granted, in the order Settings shows them.
var Grantable = []string{ActLaunchApprovedPlan, ActRequestRepair, ActPrepareFollowup, ActRouteDecision}

// validateAct holds the grants to the closed list, each once, and to
// what the server serves (Facts.ServesAct): an operation whose route this
// build does not serve cannot be granted.
func validateAct(act []string, f Facts) error {
	for i, op := range act {
		if !slices.Contains(Grantable, op) {
			return invalidConfig("permissions.act", "%q is not an operation Brakeman can be granted: one of %s", op, strings.Join(Grantable, ", "))
		}
		if slices.Contains(act[:i], op) {
			return invalidConfig("permissions.act", "%s is granted twice", op)
		}
		if err := f.ServesAct(op); err != nil {
			return invalidConfig("permissions.act", "%s cannot be granted: %v", op, err)
		}
	}
	return nil
}

// Wake is when Brakeman runs: only when invoked, or also in the
// background (BK3's role, docs/plans/brakeman.md, PR-14), woken by the
// role's sources, gathered into batches over WindowSeconds, held by a
// cooldown of CooldownMinutes after each turn, and at the configured
// briefing times in the server's local zone. Its fields are read in the
// background mode and held to their bounds in either.
type Wake struct {
	Mode            string `json:"mode"`
	WindowSeconds   int    `json:"windowSeconds"`   // 10 to 900; 120
	CooldownMinutes int    `json:"cooldownMinutes"` // 0 to 1,440; 30
	// QuestionMinutes is how long a question stays open before it wakes
	// the role: 1 to 1,440; 15.
	QuestionMinutes int `json:"questionMinutes"`
	// Briefings are the briefing times, "HH:MM" in the server's local
	// zone, at most MaxBriefings, each once.
	Briefings []string `json:"briefings,omitempty"`
}

// The wake modes: invoked (a person asks) and background (BK3's role
// also wakes it).
const (
	WakeInvoked    = "invoked"
	WakeBackground = "background"
)

// Background reports whether the role wakes Brakeman: on, and in the
// background mode.
func (c Config) Background() bool { return c.Enabled && c.Wake.Mode == WakeBackground }

// Budget bounds Brakeman's turns.
type Budget struct {
	TurnMinutes  int `json:"turnMinutes"`  // 1 to 60; 15
	ReadsPerTurn int `json:"readsPerTurn"` // 10 to 2,000; 300
	TurnsPerDay  int `json:"turnsPerDay"`  // 1 to 500; 40, counted by the server's local day
	// MinutesPerDay is the day's minutes, whatever started the turns: 10
	// to 1,440; 240. A turn's reservation at its start is the least of
	// TurnMinutes and what the day has left (Store.Start).
	MinutesPerDay int `json:"minutesPerDay"`
}

// The configuration's bounds and defaults.
const (
	MaxSelector     = 50   // entries in one scope selector
	MaxPath         = 4096 // the account, the folder, a repository root
	MaxScopeBytes   = 8 << 10
	MinTurnMinutes  = 1
	MaxTurnMinutes  = 60
	MinReadsPerTurn = 10
	MaxReadsPerTurn = 2000
	MinTurnsPerDay  = 1
	MaxTurnsPerDay  = 500
	// BK3's (PR-14).
	MinMinutesPerDay   = 10
	MaxMinutesPerDay   = 1440
	MinWindowSeconds   = 10
	MaxWindowSeconds   = 900
	MinCooldownMinutes = 0
	MaxCooldownMinutes = 1440
	MinQuestionMinutes = 1
	MaxQuestionMinutes = 1440
	MaxBriefings       = 24
	// MinReservation is the least a turn starts with: a day with less
	// left closes the request over_budget.
	MinReservation = 2

	DefaultTurnMinutes     = 15
	DefaultReadsPerTurn    = 300
	DefaultTurnsPerDay     = 40
	DefaultMinutesPerDay   = 240
	DefaultWindowSeconds   = 120
	DefaultCooldownMinutes = 30
	DefaultQuestionMinutes = 15
)

// briefingPattern is a briefing time: "HH:MM", 00:00 to 23:59.
var briefingPattern = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// modelPattern is a model's shape: an argument of the adapter's own flag,
// never free arguments.
var modelPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@-]{0,99}$`)

// agentIDPattern is a catalog agent's id (catalog's idPattern).
var agentIDPattern = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)

// crewIDPattern is a crew's id (crew.ValidID).
var crewIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// projectKeyPattern is a Dispatch project's key (dispatch.KeyPattern).
var projectKeyPattern = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,5}$`)

// DefaultConfig is the configuration before anyone saved one: off, no
// agent, the server's default folder, every visibility on but terminals,
// all of scope, observe, draft and propose, the default budget, invoked.
func DefaultConfig(cwd string) Config {
	return Config{
		Cwd:         cwd,
		Visibility:  Visibility{Runs: true, Logs: true, Dispatch: true, Sessions: true, Touched: true, Capacity: true},
		Permissions: Permissions{Observe: true, Draft: true, Propose: true},
		Wake:        defaultWake(),
		Budget:      Budget{TurnMinutes: DefaultTurnMinutes, ReadsPerTurn: DefaultReadsPerTurn, TurnsPerDay: DefaultTurnsPerDay, MinutesPerDay: DefaultMinutesPerDay},
	}
}

func defaultWake() Wake {
	return Wake{Mode: WakeInvoked, WindowSeconds: DefaultWindowSeconds, CooldownMinutes: DefaultCooldownMinutes, QuestionMinutes: DefaultQuestionMinutes}
}

// upgrade gives a configuration written before BK3's fields (PR-14) their
// defaults: a window of 0 seconds, which no save takes, says the wake's
// fields were never written, and a day's minutes of 0 the budget's.
func upgrade(c Config) Config {
	if c.Wake.WindowSeconds == 0 {
		w := defaultWake()
		w.Mode = c.Wake.Mode
		c.Wake = w
	}
	if c.Budget.MinutesPerDay == 0 {
		c.Budget.MinutesPerDay = DefaultMinutesPerDay
	}
	return c
}

// Facts answers what internal/brakeman cannot know itself: the catalog's
// agents and their adapters, the folders on this machine, and a crew's
// body as the crew store checks it. internal/api implements it.
type Facts interface {
	// Agent answers what the catalog and the agent's adapter say of the
	// agent id; ok false when the catalog has no such agent.
	Agent(id string) (a AgentFacts, ok bool)
	// CheckAccount checks an account folder: a directory the server's
	// user owns. The path is absolute and bounded already.
	CheckAccount(dir string) error
	// CheckCwd checks the folder turns run in as a session's is checked
	// (resolveCwd). The path is absolute and bounded already.
	CheckCwd(dir string) error
	// CheckCrew checks a draft crew's body as POST /api/crews does (the
	// crew's strict decoding and its Validate), so this package needs no
	// internal/crew.
	CheckCrew(body json.RawMessage) error
	// ServesAct answers nil when the server serves the route of the
	// granted operation op (one of Grantable), else why not in words.
	ServesAct(op string) error
}

// AgentFacts is what Facts says of an agent.
type AgentFacts struct {
	Hidden   bool // the catalog hides it
	MCP      bool // its adapter registers Conductor's MCP server
	ReadOnly bool // its adapter has a read-only mode (Adapter.ReadOnlyArgs)
	// ReadOnlyGap is what that mode does not hold, in words (the
	// adapter's ReadOnlyGap); "" when it holds. An agent whose mode does
	// not hold is taken as Brakeman's, its gap a warning (Warnings).
	ReadOnlyGap string
	Model       bool // its adapter takes a model (Adapter.ModelArgs)
	// AllowTools: its adapter can let one MCP server's tools run without
	// asking (Adapter.AllowTools).
	AllowTools bool
}

// Invalid is a value refused for one field: its name and why, with the
// code a route answers (CodeInvalidConfig, CodeInvalidBrief,
// CodeInvalidRequest).
type Invalid struct {
	Code  string
	Field string
	Why   string
}

func (e *Invalid) Error() string { return e.Field + ": " + e.Why }

// The codes of an Invalid.
const (
	CodeInvalidConfig  = "invalid_config"
	CodeInvalidBrief   = "invalid_brief"
	CodeInvalidRequest = "invalid_request"
)

func invalidConfig(field, why string, a ...any) error {
	return &Invalid{Code: CodeInvalidConfig, Field: field, Why: fmt.Sprintf(why, a...)}
}

// Warnings is what Settings shows beside a configuration Validate takes:
// the agent's read-only mode's gap, in its adapter's words (Codex's
// sandbox leaves the person's own MCP servers and exec-policy allow
// rules), so the person chooses that agent knowing it. nil for none.
func Warnings(c Config, f Facts) []string {
	if c.AgentID == "" {
		return nil
	}
	a, ok := f.Agent(c.AgentID)
	if !ok || a.ReadOnlyGap == "" {
		return nil
	}
	return []string{"the agent " + c.AgentID + "'s read-only mode does not hold: " + a.ReadOnlyGap}
}

// RefusedAgent says why no turn can run on the agent id, in words; "" when one
// can. A read-only mode that does not hold (ReadOnlyGap) is taken: Warnings says
// what it leaves, for Settings. Refusing it instead would be one case here.
func RefusedAgent(id string, f Facts) string {
	a, ok := f.Agent(id)
	switch {
	case !ok:
		return "no agent " + id + " in the catalog"
	case a.Hidden:
		return "the agent " + id + " is hidden"
	case !a.MCP:
		return "the agent " + id + " does not register Conductor's MCP server, so it could not read its request"
	case !a.ReadOnly:
		return "the agent " + id + " has no read-only mode Conductor knows, and a turn never runs with yolo"
	}
	return ""
}

// Validate holds every field of c to its bound and asks f what the
// package cannot know: the agent exists, is not hidden, has an MCP
// registration and a read-only mode, and takes a model only when its
// adapter does; the account and the folder are what the server allows. It
// leaves Rev and UpdatedAt to the save. The error is an *Invalid.
func Validate(c Config, f Facts) error {
	if c.AgentID != "" {
		if !agentIDPattern.MatchString(c.AgentID) {
			return invalidConfig("agentId", "must match %s", agentIDPattern)
		}
		if why := RefusedAgent(c.AgentID, f); why != "" {
			return invalidConfig("agentId", "%s", why)
		}
		a, _ := f.Agent(c.AgentID)
		switch {
		case c.Model != "" && !a.Model:
			return invalidConfig("model", "the agent %s takes no model from Conductor: leave it empty for its default", c.AgentID)
		case c.AllowConductorTools && !a.AllowTools:
			return invalidConfig("allowConductorTools", "the agent %s cannot be told to allow Conductor's tools: it asks before each", c.AgentID)
		}
	} else {
		switch {
		case c.Enabled:
			return invalidConfig("agentId", "Brakeman on needs an agent")
		case c.Model != "":
			return invalidConfig("model", "a model needs an agent")
		}
	}
	if c.Model != "" && !modelPattern.MatchString(c.Model) {
		return invalidConfig("model", "must match %s", modelPattern)
	}
	if c.Account != "" {
		if err := absPath("account", c.Account); err != nil {
			return err
		}
		if err := f.CheckAccount(c.Account); err != nil {
			return invalidConfig("account", "%v", err)
		}
	}
	if c.Cwd == "" {
		if c.Enabled {
			return invalidConfig("cwd", "Brakeman on needs the folder its turns run in")
		}
	} else {
		if err := absPath("cwd", c.Cwd); err != nil {
			return err
		}
		if err := f.CheckCwd(c.Cwd); err != nil {
			return invalidConfig("cwd", "%v", err)
		}
	}
	if err := c.Scope.validate(); err != nil {
		return err
	}
	p := c.Permissions
	if c.Enabled && !p.Observe {
		return invalidConfig("permissions.observe", "is true while Brakeman is on")
	}
	if err := validateAct(p.Act, f); err != nil {
		return err
	}
	if err := c.Wake.validate(); err != nil {
		return err
	}
	b := c.Budget
	switch {
	case b.TurnMinutes < MinTurnMinutes || b.TurnMinutes > MaxTurnMinutes:
		return invalidConfig("budget.turnMinutes", "must be between %d and %d", MinTurnMinutes, MaxTurnMinutes)
	case b.ReadsPerTurn < MinReadsPerTurn || b.ReadsPerTurn > MaxReadsPerTurn:
		return invalidConfig("budget.readsPerTurn", "must be between %d and %d", MinReadsPerTurn, MaxReadsPerTurn)
	case b.TurnsPerDay < MinTurnsPerDay || b.TurnsPerDay > MaxTurnsPerDay:
		return invalidConfig("budget.turnsPerDay", "must be between %d and %d", MinTurnsPerDay, MaxTurnsPerDay)
	case b.MinutesPerDay < MinMinutesPerDay || b.MinutesPerDay > MaxMinutesPerDay:
		return invalidConfig("budget.minutesPerDay", "must be between %d and %d", MinMinutesPerDay, MaxMinutesPerDay)
	}
	return nil
}

// validate holds the wake's fields to their bounds, whatever the mode.
func (w Wake) validate() error {
	switch {
	case w.Mode != WakeInvoked && w.Mode != WakeBackground:
		return invalidConfig("wake.mode", "must be %q or %q", WakeInvoked, WakeBackground)
	case w.WindowSeconds < MinWindowSeconds || w.WindowSeconds > MaxWindowSeconds:
		return invalidConfig("wake.windowSeconds", "must be between %d and %d", MinWindowSeconds, MaxWindowSeconds)
	case w.CooldownMinutes < MinCooldownMinutes || w.CooldownMinutes > MaxCooldownMinutes:
		return invalidConfig("wake.cooldownMinutes", "must be between %d and %d", MinCooldownMinutes, MaxCooldownMinutes)
	case w.QuestionMinutes < MinQuestionMinutes || w.QuestionMinutes > MaxQuestionMinutes:
		return invalidConfig("wake.questionMinutes", "must be between %d and %d", MinQuestionMinutes, MaxQuestionMinutes)
	case len(w.Briefings) > MaxBriefings:
		return invalidConfig("wake.briefings", "at most %d", MaxBriefings)
	}
	for i, t := range w.Briefings {
		if !briefingPattern.MatchString(t) {
			return invalidConfig(fmt.Sprintf("wake.briefings[%d]", i), "a time of day, HH:MM from 00:00 to 23:59")
		}
		if slices.Contains(w.Briefings[:i], t) {
			return invalidConfig(fmt.Sprintf("wake.briefings[%d]", i), "%s is named twice", t)
		}
	}
	return nil
}

// absPath checks a folder's path as the package can: absolute, clean, at
// most MaxPath bytes, UTF-8 with no control character.
func absPath(field, p string) error {
	switch {
	case len(p) > MaxPath:
		return invalidConfig(field, "at most %d bytes", MaxPath)
	case !utf8.ValidString(p) || strings.ContainsFunc(p, isControl):
		return invalidConfig(field, "UTF-8 with no control character")
	case !filepath.IsAbs(p):
		return invalidConfig(field, "must be an absolute path")
	case filepath.Clean(p) != p:
		return invalidConfig(field, "must be a clean path (%s)", filepath.Clean(p))
	}
	return nil
}

// validate holds each selector to its bound and its entries to their
// shape, and the whole to MaxScopeBytes as JSON, so a request's snapshot
// of it stays small.
func (s Scope) validate() error {
	check := func(field string, list []string, ok func(string) error) error {
		if len(list) > MaxSelector {
			return invalidConfig(field, "at most %d entries", MaxSelector)
		}
		for i, v := range list {
			if err := ok(v); err != nil {
				return invalidConfig(fmt.Sprintf("%s[%d]", field, i), "%v", err)
			}
			if slices.Contains(list[:i], v) {
				return invalidConfig(fmt.Sprintf("%s[%d]", field, i), "%s is named twice", v)
			}
		}
		return nil
	}
	pattern := func(p *regexp.Regexp) func(string) error {
		return func(v string) error {
			if !p.MatchString(v) {
				return fmt.Errorf("must match %s", p)
			}
			return nil
		}
	}
	repo := func(v string) error {
		if err := absPath("repo", v); err != nil {
			return fmt.Errorf("%s", err.(*Invalid).Why)
		}
		return nil
	}
	for _, sel := range []struct {
		field string
		list  []string
		ok    func(string) error
	}{
		{"scope.projects", s.Projects, pattern(projectKeyPattern)},
		{"scope.repos", s.Repos, repo},
		{"scope.crews", s.Crews, pattern(crewIDPattern)},
		{"scope.runs", s.Runs, pattern(runIDPattern)},
		{"scope.sessions", s.Sessions, pattern(hexIDPattern)},
	} {
		if err := check(sel.field, sel.list, sel.ok); err != nil {
			return err
		}
	}
	if b, _ := json.Marshal(s); len(b) > MaxScopeBytes {
		return invalidConfig("scope", "at most %d bytes as JSON", MaxScopeBytes)
	}
	return nil
}

// The kinds of a ScopeItem.
const (
	ItemRun     = "run"     // a run, and what is under it: tasks, attempts, checks, commands, events, messages, commits
	ItemSession = "session" // a session, and a touched-index entry by its session
	ItemTicket  = "ticket"  // a ticket, a comment, a Dispatch receipt
)

// ScopeItem is what Admits is asked about: an item's kind and what the
// selectors read of it.
type ScopeItem struct {
	Kind string
	// Run is a run's id; for a session, the run it is a member of ("" for
	// a session in no run).
	Run string
	// Crew is a run's crew; for a member session, its run's.
	Crew string
	// Repo is the repository root of the run's or the session's folder,
	// "" for one in no repository.
	Repo string
	// Project is the project of the ticket a run is linked to (for a
	// member session, its run's; "" for none); a ticket's own project.
	Project string
	// Session is a session's id.
	Session string
	// Links are the runs a ticket is linked to.
	Links []RunLink
}

// RunLink is a run linked to a ticket.
type RunLink struct {
	Run  string
	Crew string
}

// in reports whether a selector takes v: an empty one takes everything.
func in(sel []string, v string) bool { return len(sel) == 0 || slices.Contains(sel, v) }

// Admits reports whether the item is in scope: it matches every non-empty
// selector that applies to its kind (docs/plans/brakeman.md, The
// configuration). A run by Crews, Runs, Repos and Projects (a run linked
// to no ticket is outside a non-empty Projects). A session by Sessions,
// Repos and, for a run's member, its run's selectors; a session in no run
// is outside a non-empty Crews, Runs or Projects unless Sessions names it.
// A ticket by Projects, and by Runs and Crews through a run linked to it
// (one linked to none is outside either when it is non-empty). Evidence
// is narrowed by the visibility apart from this.
func (s Scope) Admits(it ScopeItem) bool {
	switch it.Kind {
	case ItemRun:
		return s.admitsRun(it.Run, it.Crew, it.Repo, it.Project)
	case ItemSession:
		if !in(s.Repos, it.Repo) {
			return false
		}
		if it.Run != "" {
			return in(s.Sessions, it.Session) && in(s.Crews, it.Crew) && in(s.Runs, it.Run) && in(s.Projects, it.Project)
		}
		if len(s.Sessions) > 0 {
			return slices.Contains(s.Sessions, it.Session)
		}
		return len(s.Crews) == 0 && len(s.Runs) == 0 && len(s.Projects) == 0
	case ItemTicket:
		if !in(s.Projects, it.Project) {
			return false
		}
		if len(s.Runs) == 0 && len(s.Crews) == 0 {
			return true
		}
		for _, l := range it.Links {
			if in(s.Runs, l.Run) && in(s.Crews, l.Crew) {
				return true
			}
		}
		return false
	}
	return false
}

func (s Scope) admitsRun(run, crew, repo, project string) bool {
	return in(s.Crews, crew) && in(s.Runs, run) && in(s.Repos, repo) && in(s.Projects, project)
}

// Covers reports whether every item earlier admits, s admits too: what an
// earlier brief made under earlier may be given whole under s. It is
// decided clause by clause of Admits. Each conjunctive clause (Projects,
// Repos, Crews, Runs, and Sessions as it narrows a run's members) is
// covered when s's selector is empty, or earlier's is non-empty and a
// subset of it. The standalone-session clause is not conjunctive, since
// Sessions widens there as well as narrows: it is covered when earlier
// admitted no standalone session (its Sessions empty and one of Crews,
// Runs and Projects not), or earlier's Sessions is non-empty and a subset
// of s's, or s admits every standalone session (all four empty).
func (s Scope) Covers(earlier Scope) bool {
	conj := func(now, then []string) bool {
		if len(now) == 0 {
			return true
		}
		if len(then) == 0 {
			return false
		}
		for _, v := range then {
			if !slices.Contains(now, v) {
				return false
			}
		}
		return true
	}
	if !conj(s.Projects, earlier.Projects) || !conj(s.Repos, earlier.Repos) || !conj(s.Crews, earlier.Crews) || !conj(s.Runs, earlier.Runs) || !conj(s.Sessions, earlier.Sessions) {
		return false
	}
	noStandalone := len(earlier.Sessions) == 0 && (len(earlier.Crews) > 0 || len(earlier.Runs) > 0 || len(earlier.Projects) > 0)
	everyStandalone := len(s.Sessions) == 0 && len(s.Crews) == 0 && len(s.Runs) == 0 && len(s.Projects) == 0
	named := len(earlier.Sessions) > 0 && len(s.Sessions) > 0 && conj(s.Sessions, earlier.Sessions)
	return noStandalone || everyStandalone || named
}
