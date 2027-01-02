package crew

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rocksolidlabs/conductor/ext"
	"github.com/rocksolidlabs/conductor/ext/local"
	"github.com/rocksolidlabs/conductor/internal/crew/ledger"
	"github.com/rocksolidlabs/conductor/internal/proto"
	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/sysres"
)

// A run is one launch of a crew. Every member becomes a server session of
// its own, launched like any other (Launcher) and tagged with the run
// (session.Info.Crew). A member starts when its start condition says: at
// once, once the member it waits for first reports done after its prompt,
// or when asked. Once its session is ready its role prompt is typed into it.
// A handoff a member reports is typed into the member it names, once that one
// does not wait for input. Runs live in memory, as sessions do: a server
// restart forgets them.

// Launcher starts the session of a crew member. The API server implements it
// on the path POST /api/sessions takes, so a member's session is launched
// like any other: its working directory checked, its agent looked up in the
// catalog, its environment built and its hooks injected. env holds variables
// to set in the process (GOAL); ref tags the session and gives its process
// CONDUCTOR_CREW, CONDUCTOR_RUN and CONDUCTOR_MEMBER.
type Launcher interface {
	Launch(ctx context.Context, spec LaunchSpec) (*session.Local, error)
	// Reserve holds a place for one session among the server's, for a
	// managed run's attempt (#334): the registry counts every session not
	// ended, so a refusal at the cap comes here, before the worktree, the
	// setup and the process exist, and spends nothing. The place goes to
	// the Launch given the reservation (LaunchSpec.Reservation), or is let
	// go with Release.
	Reserve(ctx context.Context) (*session.Reservation, error)
}

// LaunchSpec is a member's session as the engine asks a Launcher for it.
type LaunchSpec struct {
	AgentID, Name, Cwd string
	Args               []string
	// Env holds variables to set in the process: GOAL.
	Env map[string]string
	// Ref tags the session with its run.
	Ref session.CrewRef
	// Reservation is the place reserved for the session (Launcher.Reserve)
	// in a managed run; nil for a legacy member.
	Reservation *session.Reservation
	// Yolo is the run's yolo choice, fixed when the run was made: the agent's
	// yolo recipe is applied when it has one.
	Yolo bool
	// Way is how the member is to run, fixed for the attempt at its launch
	// (launchWay): WayProtocol for a member of a Chat run whose agent's
	// installed version can run as a chat and whose run's Runtime has
	// pipes, "" in its terminal. A session launched with WayProtocol still
	// starts in its terminal; what the engine does with it is keyed on the
	// session's own way when it acts (session.Local.Way).
	Way string
	// Prompt, when set, is the line the agent is given as its first prompt
	// with its launch (brief.go), for an agent the launcher says takes one
	// (PromptTaker); "" when its prompt is typed, or it has none.
	Prompt string
	// Resume, when set, is the agent session the launch resumes with its
	// agent's recipe (ResumeMember); ResumedFrom the session it follows.
	Resume, ResumedFrom string
	// AgentSHA256, for an attempt of a run launched from a ticket, is the
	// approved selection of the member's agent, as its package's plan
	// revision recorded it (plan.agents): the launcher starts the session
	// only from a catalog entry whose selection it is, and refuses
	// ErrAgentChanged otherwise, before any process exists. Empty for any
	// other run, which launches on the entry as it is.
	AgentSHA256 string
	// Class and Request are the run's (LaunchNamedWith): a Brakeman turn's
	// member is known by them, never by its crew's id or goal. Both empty
	// for a person's run.
	Class, Request string
	// Inject is Conductor's own names of the attempt's tree, set in the
	// process after the crew's as a session's own are, unfiltered: its
	// ports (CONDUCTOR_PORT_<NAME>), its state directory
	// (CONDUCTOR_STATE_DIR) and its preview (CONDUCTOR_PREVIEW_URL). Allow
	// is the project manifest's env names the server approved (allowedEnv:
	// in its envPassthrough and set in its environment), passed on beside
	// the session's own passthrough. Both nil without a project manifest.
	Inject map[string]string
	Allow  []string
	// Private are the files in Cwd, by their full paths, that the agent uses and no page
	// opens: those the crew was given beside what git keeps (Crew.Files).
	Private []string
	// Where is the Runtime the session starts in: an attempt's is its
	// run's Runtime's (the engine's offered one when it took the run, the
	// native one otherwise); empty for a legacy member, started natively.
	Where ext.Where
	// Account is the login the member was bound to (Member.Bound; the
	// zero binding for a member no launch bound, whose session takes the
	// tool's own login), which the launcher starts the session under or
	// refuses (account_gone); Model the member's model.
	Account session.BoundAccount
	Model   string
}

// Member states (MemberState.Status).
const (
	MemberPending  = "pending"  // waiting for its start condition, or to be started by hand
	MemberStarting = "starting" // its worktree and session are being made, or it waits to be ready for its prompt
	MemberRunning  = "running"  // its session runs and its prompt has been typed
	MemberEnded    = "ended"    // its session ended, or it could not start (Err says why)
)

// When a member is ready for its prompt (AwaitReady).
const (
	readyPoll  = 250 * time.Millisecond // how often it looks
	readyQuiet = time.Second            // output silence after the first output
	readyMin   = 2 * time.Second        // since the wait began, for the silence to count
	readyCap   = 60 * time.Second       // after this the prompt is typed anyway
)

// maxRuns is how many runs the engine keeps: a launch past it forgets the
// oldest run with nothing running. A variable, so that a test may lower it.
var maxRuns = 100

const (
	// maxRunLog bounds a run's log.
	maxRunLog = 200
	// diffTTL is how long GetWithDiffs keeps a member's diff.
	diffTTL = 10 * time.Second
	// typedBy is the name what a run types into a session is recorded by.
	typedBy = "crew"
	// stopTimeout bounds the stop of what a failed start leaves running.
	stopTimeout = 15 * time.Second
	// diffReaders bounds the DiffStat reads GetWithDiffs runs at once.
	diffReaders = 4
)

// worktreesDir is where a run's worktrees go under the crew's working
// directory, <cwd>/.conductor/worktrees/<run>/<member>, so that they pass
// the check every session's working directory passes.
var worktreesDir = filepath.Join(".conductor", "worktrees")

// Errors of the runs, beside ErrInvalid, ErrNotRepo and ErrNoGit.
var (
	ErrRunNotFound    = errors.New("no such run")
	ErrMemberNotFound = errors.New("no such member in the run")
	ErrMemberStarted  = errors.New("the member has started already")
	ErrNoRoom         = errors.New("the crew waits for room on this machine")
	ErrRunStopped     = errors.New("the run is stopped")
	ErrMemberRunning  = errors.New("the member is still running")
	ErrRunRunning     = errors.New("the run is still running: stop it first")
	// ErrRunResumed is what a RunResumedError is (errors.Is).
	ErrRunResumed = errors.New("the run was resumed already")
	// ErrRunContinued refuses a change of a managed run's tasks or pause
	// once a continuation is made of it, or is being made: the
	// continuation owns that history, and a retry here would fork it.
	ErrRunContinued = errors.New("the run has been continued: change its continuation instead")
	// ErrRunUnsettled refuses a continuation of a run with changes the
	// ledger has not taken (its commits failed): the continuation would
	// read the run without them, and a later commit would write them
	// after it.
	ErrRunUnsettled = errors.New("the run has changes the ledger has not recorded yet: continue it once the ledger takes them")
	// ErrChainTooLong refuses a continuation of a run whose chain of
	// continuations is longer than a server reads (maxChain runs, the run
	// itself among them): its decisions could not be read whole, and a
	// continuation that read them in part would ask a released gate again
	// or drop an answer (readDecisionHistory). Nothing is made or moved.
	ErrChainTooLong = errors.New("the run's chain of continuations is longer than this server reads: it is not continued")
	// ErrLoginNotKept refuses a resume from a record that names a member's
	// account and keeps no binding for it: it is never resumed on another
	// login.
	ErrLoginNotKept = errors.New("the record names a member's account and keeps no binding for it: it is not resumed on another login")
	// ErrManaged says the run is a managed one (a crew with tasks, #334),
	// which the start, add and resume paths of a legacy run do not serve:
	// a managed run dispatches its own tasks, and continues after a restart
	// through the ledger, not through a member resumed in its old worktree.
	ErrManaged = errors.New("the run is managed: its tasks are scheduled by the run, and a member is never started, added or resumed by hand")
	// errNotReady is AwaitReady giving up after readyCap.
	errNotReady = errors.New("not ready")
)

// boxQuietPeriod is how long a member's terminal has had no key from a
// person before its session asks for its prompt box (Engine.boxQuiet): a
// person still typing there is not paged for their own keys.
const boxQuietPeriod = 10 * time.Second

// UnknownScreen is what a Brakeman turn's run log says of a member whose
// screen is not recognised as its agent's prompt (promptWith): its line is
// not typed. The Brakeman desk's words of such a turn say the same.
const UnknownScreen = "shows a screen not recognised as its prompt (not its prompt's shape, a dialog's choices, or no readiness)"

// BoxHoldsText is what the run's log says, once in a wait for a member's
// prompt, of a member whose agent's prompt box shows text typed into it
// and not sent (session.ErrBoxHoldsText): its prompt is typed once the
// box is empty again. edited is text edited with keys the session does
// not follow (session.ErrBoxHoldsEditedText), whose clearing a
// placeholder may hide: an Enter into the cleared box tells.
func BoxHoldsText(member string, edited bool) string {
	if edited {
		return member + "'s prompt box may hold text: send it, or clear it and press Enter"
	}
	return member + "'s prompt box holds text: send it or clear it"
}

// TextBeforeWords is what the run's log says, an error, of a member whose
// prompt was typed after text that stood in its prompt box and not entered
// with it (session.SubmitResult.TextBefore): a person edits it in the
// member's terminal and presses Enter.
func TextBeforeWords(member string) string {
	return "typed " + member + "'s prompt without its Enter: text stood in " + member + "'s prompt box before it; edit it in its terminal and press Enter"
}

// Diff is what a member's worktree adds and removes against the commit it
// began from, in lines: tracked changes against the base, uncommitted
// included (DiffStat).
type Diff struct {
	Added   int `json:"added"`
	Removed int `json:"removed"`
}

// MemberState is a member of a run as the run reports it.
type MemberState struct {
	Name    string `json:"name"`
	AgentID string `json:"agentId"`
	Start   Start  `json:"start"`
	// Account is the login the member is bound to, by its id and source
	// alone (MemberAccount), and Model its model.
	Account *MemberAccount `json:"account,omitempty"`
	Model   string         `json:"model,omitempty"`
	// bound is the member's whole binding (Member.Bound), carried with the
	// run in memory for its legacy record, whose storage form keeps it
	// (storedRun): no reply carries it, and only ResumeRecord reads it.
	bound *session.BoundAccount
	// SessionID is the member's session once it has started.
	SessionID string `json:"sessionId,omitempty"`
	// Branch and Worktree are set with isolation "worktree" once it starts.
	Branch   string     `json:"branch,omitempty"`
	Worktree string     `json:"worktree,omitempty"`
	Status   string     `json:"status"` // pending | starting | running | ended
	Started  *time.Time `json:"startedAt,omitempty"`
	Ended    *time.Time `json:"endedAt,omitempty"`
	// Err says why a member ended before it ran: it could not start, or its
	// process ended before its prompt was typed.
	Err string `json:"error,omitempty"`
	// NeedsInput is set when the member is starting or running and its
	// session waits on a prompt: a trust question before its prompt, or a
	// question of its agent's.
	NeedsInput bool `json:"needsInput,omitempty"`
	// Unrecognised is set while a Brakeman turn's member's line waits at a
	// screen not recognised as its agent's prompt (UnknownScreen), and
	// cleared once the line is typed: what the Brakeman desk's words of
	// a turn that did not start say. Not in the run's JSON.
	Unrecognised bool `json:"-"`
	// BoxHeld is set while a member's line waits because its agent's
	// prompt box holds text typed into it and not sent (BoxHoldsText), and
	// cleared once the line is typed, as Unrecognised is: what the
	// Brakeman desk's words of a turn that did not start say first. Not in
	// the run's JSON.
	BoxHeld bool `json:"-"`
	// TextBefore is set once a member's line was typed after text that
	// stood in its prompt box and its Enter left out (TextBeforeWords):
	// what the Brakeman desk's words of a turn that did not start say
	// first. Not in the run's JSON.
	TextBefore bool `json:"-"`
	// Unconfirmed is the session a prompt was typed into, entered and
	// entered again, whose agent, one that reports taking a prompt, never
	// reported taking it (session.SubmitResult.Unconfirmed): while that is
	// still the member's session (SessionID), the member reads as waiting
	// on a person (NeedsInput) until the session reports a turn (working,
	// or done). Not in the run's JSON.
	Unconfirmed string `json:"-"`
	// Task and Attempt are the member's latest attempt in a managed run.
	Task    string `json:"task,omitempty"`
	Attempt int    `json:"attempt,omitempty"`
	// AgentSession is the agent's own session in the member's latest session,
	// kept when that session has left the server: what ResumeMember resumes.
	AgentSession *session.AgentSession `json:"agentSession,omitempty"`
	// Prompt and Args are the member's as it ran (its crew's may have
	// changed since), and Base the commit its worktree branched from: what
	// a resume from the run's record needs (ResumeRecord).
	Prompt string   `json:"prompt,omitempty"`
	Args   []string `json:"args,omitempty"`
	Base   string   `json:"base,omitempty"`
	// Diff is set by GetWithDiffs for a member with a worktree: tracked
	// changes against the base, uncommitted included.
	Diff *Diff `json:"diff,omitempty"`
}

// Run states (Run.State), derived each time a run is read (refresh).
const (
	RunRunning    = "running"     // a member is pending, starting or running, and none waits on a prompt
	RunNeedsInput = "needs_input" // the session of a starting or running member waits on a prompt
	RunStopped    = "stopped"     // stopped (Stop): its sessions were stopped
	RunFinished   = "finished"    // every member ended, and none is pending
	// RunInterrupted is a record's state alone: the run was running when the
	// server last stopped (its record journaled, not ended), so its sessions
	// are gone; it is never relaunched on its own (Records).
	RunInterrupted = "interrupted"
)

// Run is a launch of a crew as the engine reports it.
type Run struct {
	ID     string `json:"id"`
	CrewID string `json:"crewId"`
	Name   string `json:"name"`
	// Label is the run's own name, given at launch and kept by a resume;
	// empty when none: the pages then say the crew and the start.
	Label     string        `json:"label,omitempty"`
	Goal      string        `json:"goal"`
	Cwd       string        `json:"cwd"`
	Isolation string        `json:"isolation"`
	StartedAt time.Time     `json:"startedAt"`
	StoppedAt *time.Time    `json:"stoppedAt,omitempty"`
	Members   []MemberState `json:"members"`
	// Yolo is the run's yolo choice, fixed at launch: every member, one added
	// or started later included, is launched with it.
	Yolo bool `json:"yolo"`
	// ResumedFrom is the stopped run this one resumed (ResumeRun), and
	// ResumedBy the run that resumed this one.
	ResumedFrom string `json:"resumedFrom,omitempty"`
	ResumedBy   string `json:"resumedBy,omitempty"`
	// State is the run's state (RunRunning…), NeedsInput how many members'
	// sessions wait on a prompt. A member's done keeps a run running: a done
	// agent is idle, not gone.
	State      string `json:"state"`
	NeedsInput int    `json:"needsInput"`
	// Log is the run's own log, oldest first: launched, member started,
	// prompt typed, handoff queued, delivered or dropped, stopped, and the
	// rest docs/protocol.md lists. At most maxRunLog entries.
	Log []session.ActivityEntry `json:"log"`
	// Managed is set for a managed run (a crew with tasks): its revision in
	// the ledger, which every transition bumps, so a record is known to be
	// behind the ledger or level with it. Absent for a legacy run, whose
	// JSON is unchanged.
	Managed *Managed `json:"managed,omitempty"`
	// Paused says a managed run's dispatch is paused, and PausedWhy what
	// paused it when the run did (a project manifest's step, the ledger);
	// Outcome, once every task is terminal, is succeeded, failed or
	// cancelled; Tasks are its tasks (task.go).
	Paused    bool   `json:"paused,omitempty"`
	PausedWhy string `json:"pausedWhy,omitempty"`
	Outcome   string `json:"outcome,omitempty"`
	// Waits says what this machine is low on while the run waits to begin
	// (room.go): it begins by itself once there is room. Took is what the
	// run took so far; absent before anything was measured.
	Waits string `json:"waits,omitempty"`
	Took  *Took  `json:"took,omitempty"`
	// FinishedAt is when a managed run's outcome was set: its end, which
	// nothing logged or ended after it moves (its members' sessions
	// stopped later among them); absent while it has no outcome.
	FinishedAt *time.Time  `json:"finishedAt,omitempty"`
	Tasks      []TaskState `json:"tasks,omitempty"`
	// Manifest is a managed run's project manifest and how its
	// prerequisites go (steps.go); absent without one. Cleaning counts its
	// trees being ended: Outcome set means every attempt is closed, not
	// that every tree has ended.
	Manifest *RunManifest `json:"manifest,omitempty"`
	Cleaning int          `json:"cleaning,omitempty"`
	// Chat is the run's chat, oldest first, at most session.MaxRunChat
	// messages: on a run read alone (Get) and in its record, not in a list.
	Chat []proto.ChatMessage `json:"chat,omitempty"`
	// CI is what the crew leaves to the project's own CI of its tests, in words
	// (Crew.CI): nothing here ran them.
	CI []string `json:"ci,omitempty"`
	// Ticket is the Dispatch ticket and plan revision a managed run was
	// launched from (LaunchPlanned), read from its package, which its
	// continuations carry; absent for a run no ticket launched.
	Ticket *RunTicket `json:"ticket,omitempty"`
	// Origin is where a run a registered provider launched came from
	// (origin.go), a cache of its ledger row as Ticket is of the package;
	// a continuation's says where its chain came from. Absent for every
	// other run, whose JSON is unchanged.
	Origin *RunOrigin `json:"origin,omitempty"`
	// Class is the run's class (ClassBrakeman for a Brakeman turn) and
	// Request the Brakeman request it does; both absent for a person's
	// run, whose JSON is unchanged (LaunchNamedWith).
	Class   string `json:"class,omitempty"`
	Request string `json:"request,omitempty"`
	// People are the crew's people as launched (people.go), fixed for the
	// run; a continuation's and a recovered record's are the chain's
	// launch's. A run without tasks keeps them while the engine holds it
	// and writes none into its record (Records.Save), which every older
	// build reads as before.
	People []Person `json:"people,omitempty"`
	// Compare is a comparison's lanes, from its crew's compare block as
	// launched (RunCompare): what a page needs to know that the run is a
	// comparison and which task is in which lane; absent for a run of no
	// comparison, whose JSON is unchanged.
	Compare *RunCompare `json:"compare,omitempty"`
}

// Managed is what a managed run's record carries beside the run: the
// ledger's revision of it (docs/plans/agent-harness-order.md, decision 7).
type Managed struct {
	Revision int64 `json:"revision"`
}

// managed reports whether the run is a managed one, from its members: a
// crew with tasks starts every member by its tasks (StartTask), and a crew
// without starts none that way (Crew.Validate); a record of a managed run
// carries Managed too.
func (r Run) managed() bool {
	return r.Managed != nil || slices.ContainsFunc(r.Members, func(m MemberState) bool { return m.Start.When == StartTask })
}

// Engine launches crews and runs their runs. It never holds its lock while
// it starts, types into or stops a session.
type Engine struct {
	launcher Launcher
	lookup   func(sessionID string) (*session.Local, bool)
	// await waits for a member's session to be ready, calling held with the
	// question once each time a trust question holds the prompt: AwaitReady,
	// but for tests.
	await func(ctx context.Context, l *session.Local, held func(question string)) error
	// now is the clock of the diff cache.
	now func() time.Time
	// boxQuiet is how long a member's terminal must have had no key from a
	// person before its session asks for a prompt box that holds text
	// (boxQuietPeriod; promptWith's boxHolds), read on boxNow's clock
	// against the session's last such key (session.Local.PersonKeyAt). Set
	// as the engine is made; a test sets either before it launches a run.
	boxQuiet time.Duration
	boxNow   func() time.Time
	// excludeMu keeps two launches from writing a repository's info/exclude
	// at once.
	excludeMu sync.Mutex
	// ledger is the managed runs' ledger (UseLedger); nil, managed launches
	// are refused. gitMu keeps two dispatches from making worktrees of one
	// repository at once (task.go).
	ledger Ledger
	gitMu  sync.Mutex
	// offered is the Runtime the engine offers its managed runs
	// (SetRuntime; local.Native until it is set), exec its executor
	// (execFor), whose functions a test may replace, and native the native
	// Runtime, for every run offered nothing or that offered declines
	// (runtime.go). offered and madeRun, set once the engine has made a run,
	// are under mu; exec is written only before then.
	offered ext.Runtime
	exec    treeExec
	native  ext.Runtime
	madeRun bool
	// meter counts what the runs take (took.go). readMachine reads what the
	// machine has left (room.go), and holdCrews says that a crew waits for it
	// (SetWaitForRoom).
	meter       *meter
	readMachine func(folder string) sysres.Numbers
	holdCrews   bool
	// measured puts what the folders of a run that ended held on its record
	// (RecordEnds), for one the engine does not hold any more.
	measured func(runID string, bytes uint64)
	// line is where the heavy work of every crew waits its turn (line.go).
	line line
	// jobWait is how long a call waits for a job (job.go), and compareWait how
	// long the comparison after a check may take (runCheck).
	jobWait, compareWait time.Duration
	// envPassthrough is the server's envPassthrough (SetEnvPassthrough):
	// the host's names a project manifest's env may pass on (allowedEnv),
	// none before it is set. ports are the port leases of the live trees,
	// by number (steps.go: a number is one tree's at a time). Both under mu.
	envPassthrough []string
	ports          map[int]*tree
	// installs holds each set of npm packages while a tree installs it, by
	// its folder (packages.go: installing). Under mu.
	installs map[string]chan struct{}
	// previews are the candidates' preview checkouts open now, at most
	// maxPreviews (preview.go), under mu. When a test sets them: idleTimer
	// is their idle end's and their owed writes' timer in place of
	// time.After; checkoutBound makes the bound of a checkout's making;
	// checkoutMade is called once the making has returned, before the open
	// hands the preview over; beforeIdleEnd once the idle timer has fired,
	// before the end's change; previewFinished as a preview's end has let
	// go of it (finishPreview). life ends with Drain (endLife): an owed
	// write of a preview's end is not tried after it.
	previews map[previewKey]*preview
	// previewRuns are the preview-only contexts of runs the engine does
	// not hold (preview_context.go), by run id, under mu: never in runs,
	// kept while a preview of theirs is, dropped with its last.
	previewRuns map[string]*run
	idleTimer   func(time.Duration) <-chan time.Time
	// deadlineTimer, when a test sets it, is the deadline watch's timer in
	// place of time.After (origin.go: watchDeadline).
	deadlineTimer func(time.Duration) <-chan time.Time
	// afterDeadline, when a test sets it, is told each deadline watch's
	// stop and its answer, once made.
	afterDeadline   func(runID string, err error)
	checkoutBound   func() (context.Context, context.CancelFunc)
	checkoutMade    func(dir string)
	beforeIdleEnd   func()
	previewFinished func()
	// drained says the shutdown's Drain has begun, under mu: no preview is
	// reserved from then on (reservePreview). opens counts the previews
	// reserved whose open is under way (preview.go), which Drain waits
	// for. afterReserve, when a test sets it, runs once an open has
	// reserved its preview, before anything of it is read or made.
	drained      bool
	opens        flight
	afterReserve func()
	life         context.Context
	endLife      context.CancelFunc
	// previewBridge is the bridge's URL a tree with a preview is named
	// (SetPreviewBridge), "" for none. Under mu.
	previewBridge string
	// contextOf answers an attempt's context blocks (SetContext; nil, none
	// is asked). Under mu.
	contextOf ContextFunc
	// contextDecisionsRead is told each time the decisions of an
	// attempt's query are read from the ledger (nil, nothing): a test's
	// count (SetContextDecisionsReadForTest).
	contextDecisionsRead func()
	// handoffOf answers the handoff package a person sent for an attempt
	// (SetHandoff; nil, none is asked). Under mu.
	handoffOf HandoffFunc
	// commitNotes is told of a run's base and of each candidate
	// (SetCommitNotes; nil, none is told). Under mu.
	commitNotes func(ext.CommitNote)
	// contextFiles keep the text of the context each attempt was given
	// (UseContextFiles; nil, nothing is recorded); contextRead, when a
	// test sets it, is told each write of an attempt's context between
	// its read of the file and its write, and contextCommit, when a test
	// sets it, is asked before a lookup's rows are committed, its error
	// standing for a process that stopped there (attempt_context.go).
	// Under mu.
	contextFiles  *ContextFiles
	contextRead   func(phase string)
	contextCommit func() error
	// teardownRoot is the context every managed run's teardown context is
	// made beneath (add), ended by teardownCut at the shutdown's cut-off
	// (steps.go: Draining).
	teardownRoot context.Context
	teardownCut  context.CancelFunc

	// bySession maps the ID of each member's session to its sessionMember.
	// It is read without mu, so that the activity and the changes of the
	// sessions no run has cost the engine no lock; it is written under mu.
	bySession sync.Map
	// held holds the ID of each run the engine keeps, from add to forget,
	// written under mu and read without it (holds): the records ask whether
	// a run is held as they prune, on the goroutine that saves a record,
	// which may be the one forgetting a run under mu.
	held sync.Map

	mu    sync.Mutex
	runs  map[string]*run
	order []*run // oldest first

	// OnForget is called with each run the engine forgets, as it last was
	// (its members and their sessions, no diffs or chat): past maxRuns, or
	// after a launch that failed. It runs under mu, so it must not call the
	// engine or wait. Set it before the first launch.
	OnForget func(run Run)

	// OnRunChange is called with the ID of a run each time something a read
	// of it shows changes that no session change carries: a member reserved,
	// started, running or ended, an entry in its log, a stop. It runs under
	// mu, so it must not call the engine or wait. Set it before the first
	// launch.
	OnRunChange func(runID string)

	// OnRunChat is called with the ID of a run and each message kept in its
	// chat (ChatRoom), outside the engine's lock, on the posting goroutine:
	// it must not block or call the engine. Set it before the first launch.
	OnRunChat func(runID string, m session.ChatMessage)

	// OnEnd is called with a run each time it ends: stopped (Stop), or
	// finished, every member ended, as the change of the last member's
	// session shows it (OnChange). It runs without the engine's lock, in
	// the goroutine that stopped the run or reported the change, so it
	// must not wait; RecordEnds sets it to save the run. Set it before the
	// first launch.
	OnEnd func(r Run)
	// recordsIdle, set by RecordEnds, gives a channel closed while no end
	// handed to the records waits to be written (WaitRecorded); journal,
	// set with it, saves a run as it is now (Journal).
	recordsIdle func() <-chan struct{}
	journal     func(r Run)
	// endMu orders the ends: a snapshot and its OnEnd are one step under it,
	// so the ends reach OnEnd in the order their snapshots were taken.
	endMu sync.Mutex

	// afterAdd, when set, runs once Launch has kept its run and before any
	// member's start is reserved: a test stops the run there.
	afterAdd func(runID string)
	// promptWaitSeam, when set, runs as a chat's prompt has been handed to
	// its session and before promptChat waits for its word: a test holds
	// the waiter there.
	promptWaitSeam func(sessionID string)
	// compareOpen, when set, lets prepare take a crew with a compare block
	// that no ticket's package carries (errComparisonNoTicket): the tests
	// of a compare run's rules launch one without a ticket.
	compareOpen bool
	// beforeCompareRule, when set, runs in a continuation's first change
	// once each task's import and repair are decided, just before a
	// comparison's rule judges them (compareContinued): a test drops an
	// import or gives a task a repair there.
	beforeCompareRule func(r *run)
	// cmpMeasure is the comparison's measure: its seams and its cache
	// (comparison.go).
	cmpMeasure compareMeasure
	// openPackageFile reads a launch package's attachment by its SHA-256
	// (UsePackageFiles): Dispatch's store, which the API gives the engine.
	openPackageFile func(ctx context.Context, launch, sha256 string) (io.ReadCloser, error)
	// openEvidenceFile reads a change request's evidence file by its
	// capture send and SHA-256 (UseEvidenceFiles): Dispatch's store.
	openEvidenceFile func(ctx context.Context, send, sha256 string) (io.ReadCloser, error)
	// newRunID, when set, mints a new run's id in place of a random one
	// (mintRunID): a test makes a launch mint an id the ledger has.
	newRunID func(crewID string) string
	// tried, when set, is called by deliver after each attempt to type a
	// handoff, with the member and whether it was typed: tests wait on it.
	tried func(member string, typed bool)
	// lookedOther, when set, is called by a member's move each time a
	// look at its terminal finds a screen that is neither its prompt nor a
	// question, with how many such looks in a row: tests wait on it.
	lookedOther func(looks int)
	// afterLookup, when set, runs once a command or RetryTask has looked
	// its run up and before its change: a test evicts the run there.
	afterLookup func(runID string)
	// beforeCancelPump, when set, runs in CancelTask between its commit and
	// the dispatch after it (afterTransact, which waits for the run's
	// transactions): a test holds the cancel there until what the commit
	// set going has reached a commit of its own.
	beforeCancelPump func(runID string)
	// afterTaken, when set, runs in a command between its two
	// transactions (SetAfterTakenForTest). Guarded by mu.
	afterTaken func(runID, commandID string)
	// afterRefused, when set, runs in a command once its taking was
	// refused and before the refusal is handled (afterTransact): a test
	// commits the run's launch there.
	afterRefused func(runID string, err error)
	// beforeRecheck, when set, runs once a Check again's change is
	// committed and before its verification starts (recheckRecorded): a
	// test ends the server there.
	beforeRecheck func(runID string)
	// beforeEndedNote, when set, runs as an attempt's session has ended and
	// before the run's log says so (watchAttempt), with the attempt's task
	// and number: a test holds the line back there. Set before the engine
	// launches a run: read without a lock.
	beforeEndedNote func(task string, n int)
	// beforeSpentCommit, when set, runs as the commit of a task the pump
	// failed for its attempts spent begins (commitSpent), before it takes
	// the run's transaction lock: a test holds it there.
	beforeSpentCommit func(runID string)
	// afterRecheck, when set, runs once a Check again's verification has
	// ended and before its start is let go (recheckRecorded): a test holds
	// a start of a finished run there.
	afterRecheck func(runID string)
	// finishedWaiting, when set, runs as a finished run's Stop begins to
	// wait for its starts and trees (stopFinished): a test acts there.
	finishedWaiting func(runID string)
	// stopJoined, when set, runs as a Stop begins to wait for another
	// Stop ending the same finished run: a test counts it there.
	stopJoined func(runID string)
	// stopSession, when set, stops a run's session in place of its own
	// Stop (stopSessions): a test fails a stop there.
	stopSession func(ctx context.Context, l *session.Local) error
	// afterVisit, when set, is called by withdraw for each task it visits,
	// under e.mu: a test counts the visits.
	afterVisit func(taskID string)
	// beforeContinue, when set, runs in ContinueRun once the run continued
	// is marked and before its ledger rows are read: a test lands a
	// change there.
	beforeContinue func(runID string)
	// afterTreeResolved, when set, runs in resolveTree once the tree is the
	// attempt's and before its state directory is made: a test closes the
	// attempt there.
	afterTreeResolved func(kind string)
	// beforeTreeEnd, when set, runs in endTree once the tree is quiet and
	// before its end is recorded: a test ends the engine there.
	beforeTreeEnd func(kind string)
	// beforeServiceEnd, when set, runs in a service's watcher once its
	// process has ended and before its end is recorded: a test holds the
	// watcher there.
	beforeServiceEnd func(id string)
	// awaitingStart, when set, runs in a stop that is to stop a service
	// whose start is under way, before it waits for the executor to hand
	// the service over (stopService): a test holds the start until then.
	awaitingStart func(id string)
	// beforeServe, when set, runs in a service's start once its started
	// row is committed and before the start is registered on its tree
	// (t.starting) and its process made: a test lands a stop there.
	beforeServe func(id string)
	// beforeCompare, when set, runs in runCheck once the check's process
	// has ended and before its checkout is compared, with the check's
	// context and id: a test closes the attempt there.
	beforeCompare func(ctx context.Context, checkID string)
	// beforePreviousLog, when set, runs as the log of the check that
	// failed the attempt before is written beside an attempt's task files
	// (writePreviousLog): an error it gives is the write's, a test's disk
	// full.
	beforePreviousLog func() error
	// beforePrereqEnd, when set, runs as a generation of the prerequisites
	// ends, after its last commit and before it is counted out: a test
	// lands an unpause there.
	beforePrereqEnd func()
	// beforePrereqRefused, when set, runs as prerequisiteRefused begins,
	// after the failed step's last commit and before its own change: a
	// test lands an unpause there.
	beforePrereqRefused func()

	// boot is this server process's id, minted at its start (Boot): an
	// identity's response to a decision is applied only by the process
	// that accepted it (decisions.go).
	boot string
	// confirms are the answers of the identity providers' rechecks of
	// accepted identity responses (ConfirmAuthority), by the response:
	// whichever run holds its decision reads them, so one is never lost
	// with a copy a continuation left behind. Under e.mu.
	confirms map[confirmKey]int
	// countedPending are the counted responses this process accepted whose
	// sign-in's recheck has not answered yet (ConfirmAuthority writes its
	// rechecked row): until then such an approval stands, and its
	// decision's application waits. One not here and never rechecked
	// stands not (decisions_quorum.go). Under e.mu.
	countedPending map[confirmKey]bool
	// recheck is what asks AdmitsAnswer again of a held answer awaiting
	// its recheck (SetRecheck, decisions_sync.go), and asked the answers
	// it was given, once each in this process. Under e.mu.
	recheck func(id string, k int)
	asked   map[confirmKey]bool
	// waiting is what a decision's view says of a held answer whose
	// recheck cannot be made yet (SetRecheckWaiting). Under e.mu.
	waiting map[confirmKey]string
	// routesPolicies says the registered decision router confirms
	// policies, and policyCheck is how it is asked (SetRouterPolicies,
	// decisions_policy.go).
	routesPolicies atomic.Bool
	policyCheck    atomic.Pointer[PolicyCheck]
	// policySince asks the router whether a subject stayed eligible since
	// a time (SetPolicySince): every counted approval and the deciding
	// one are confirmed so at the application. Nil for a router that
	// answers no such query: a policy that counts approvals is then not
	// taken (PolicyUntaken).
	policySince atomic.Pointer[PolicySinceCheck]
	// opMu orders the operators' operations on decisions (operate), from
	// the look for their ids through their commits: an operation's row is
	// never refused in its transaction as another's with the same id,
	// which a change kept for the next commit could not survive.
	opMu sync.Mutex
	// beforeMirror, when set, runs as a decision's question is about to be
	// put to its session (askMirror), on the attempt's askMu, the decision
	// read as open: a test holds the ask there. beforeRespond, when set, runs in RespondDecision
	// once it has chosen the run to answer through and before its
	// transaction: a test lands a change there.
	beforeMirror  func(n int64)
	beforeRespond func(n int64)
	// beforeApply, when set, runs as applyDecisions takes an answered
	// decision n up, before its application's transaction: a test holds
	// the application there.
	beforeApply func(n int64)
	// beforeOperate, when set, runs in an operator's operation once it has
	// looked for a repeat of its id and before its transaction: a test
	// commits an answer there, which the operation's rev read must meet.
	// enterOperate runs as an operation enters, before it waits for opMu.
	beforeOperate, enterOperate func(n int64)
	// beforeAnswer, when set, runs in a member's deliverer as it is about
	// to take the next decision answer (nextAnswer): a test queues two
	// answers there before either is typed. afterLook, when set, runs once
	// the deliverer has taken one and looked for its mirror (mirror, ""
	// for none) and before it types it: a test sets the mirror aside there.
	beforeAnswer func(member string)
	afterLook    func(member, mirror string)
	// beforeTyping, when set, runs as a decision's answer is about to be
	// submitted to its session: a test holds the line there while its
	// decision is superseded.
	beforeTyping func(n int64)
	// tryAsk, when set, asks a decision's question in place of the
	// session's TryAskDecision: a test refuses it as the session's rate
	// limit does.
	tryAsk func(l *session.Local, id, question string) (string, error)
	// afterDecisionsRead, when set, runs once an attempt's task file
	// decisions are read and before the change that marks them carried
	// (taskDecisions): a test holds two readers there.
	afterDecisionsRead func(task string)
	// submitAnswer, when set, submits a decision's line in place of the
	// session's Submit (typeAnswer): a test answers as the session's
	// writer does when a dialog came as the text was taken.
	submitAnswer func(ctx context.Context, l *session.Local, sub session.Submission) (session.SubmitResult, error)
	// afterLineEnded, when set, runs once lineEnded has decided a line's
	// end and its transaction returned: a test waits there before it lets
	// a continuation go on.
	afterLineEnded func(n int64)
}

// sessionMember is the member a session is, and its run.
type sessionMember struct {
	r *run
	m *member
	// a is the attempt the session is, in a managed run; nil otherwise.
	a *attempt
}

// run is a launch of a crew. Engine.mu guards what changes after it is made.
type run struct {
	// managed says the run is a managed one (a crew with tasks, #334).
	managed bool
	// rt is the run's Runtime, chosen once as it is made (runtimeFor) and
	// never changed: every process of its trees and prerequisites goes
	// through it (execOf). taken says the engine's offered Runtime took
	// it; a legacy run's is the native one, offered nothing.
	rt    ext.Runtime
	taken bool
	// The managed run's tasks (plan order), the commit it started from
	// (read once, at the launch, or the continuation's), whether its
	// dispatch is paused and why when the run paused it, its attempts in
	// flight, its outcome once every task is terminal, the goroutines
	// verifying results (a stop waits for them) and its ledger revision
	// (task.go).
	plan      []Task
	base      string
	tasks     []*task
	paused    bool
	pausedWhy string
	active    int
	outcome   string
	// finishedAt is when outcome was set (setOutcome); zero while none.
	finishedAt time.Time
	// ledgerOutcome is the outcome as the run's last committed row has it:
	// an outcome set and not yet committed differs from it (Stop).
	ledgerOutcome string
	// endTold says a run.finished was made (finishedEv) for a change not
	// committed yet: the change under way, or one a refused commit carried
	// to the next. Under e.mu.
	endTold bool
	// ending is set while a Stop ends what runs of the run finished by its
	// outcome (stopFinished), and closed and let go once that Stop's wait
	// for the run's starts has returned: until then nothing of the run
	// starts (holdsStarts), as nothing of a run being stopped does.
	ending   chan struct{}
	checks   sync.WaitGroup
	revision int64
	crewJSON string // the crew as launched, for the ledger's run row
	// brought is what each folder of the run is given beside what git keeps
	// (files.go), and given those files' paths from the repository's top.
	brought []aFile
	given   []string
	ci      []string // what is left to the project's CI (Crew.CI)
	// compare is the crew's compare block as launched (compare.go), nil
	// for a run of no comparison, and lanes its tasks' lanes
	// (compareLanes): set as the run is made and never changed.
	compare *Compare
	lanes   map[string]string
	// cmp is what a compare run keeps of its lanes' settling
	// (compare_step.go), under e.mu.
	cmp compareState
	// sel is what a compare run keeps of its selection (compare_select.go),
	// under e.mu.
	sel selectState
	// rechecks are the attempts Check again recorded whose verification
	// has not started: the pump starts them once their change is
	// committed and the prerequisites have passed (startRechecks).
	rechecks []*attempt
	// decisions are the run's open and answered decisions (decisions.go),
	// under e.mu. Their order is not their opening's: a supersession
	// refused puts its target back last; what needs that order compares
	// their numbers (newerOpen). dec is the rest of what it keeps of them
	// (decisions_wait.go).
	decisions []*decision
	dec       runDecisions
	// created says the run's row is in the ledger: its first transaction
	// committed. Until then only a change that may be the run's first (its
	// launch's, its continuation's, its stop's: transactFirst) is written,
	// with the row first through CreateRun, which refuses an id the ledger
	// has, and no record of the run is written as it goes (Journal).
	created bool
	// foreign says the ledger refused the run's first row as another
	// run's (ErrRunExists): the id is that run's, so nothing of this one
	// is written again, recorded or told as forgotten, and it is dropped
	// (dropForeign) with the browsers told to read the id again.
	foreign bool
	// discarded says the run was a continuation whose first transaction
	// did not commit (refused or failed): nothing of it is ever written,
	// a stop of it included, and it is forgotten (discard) (#623, review
	// round 1).
	discarded bool
	// continuation says the run is a continuation (ContinueRunWith), set
	// before the engine holds it and never changed. Until its first
	// transaction commits, it exists for no one else: that transaction,
	// its own (startContinued), is the only change that writes it, and a
	// Stop of it is refused as of no such run and unmakes it (Stop). A
	// refusal before that commit leaves no row of it, by construction
	// (#623, review round 2).
	continuation bool
	// waits is what the machine was low on at the last look for a run that has
	// not begun (waiting); begun says it waits no more; and noPlace that a task
	// found no place among the sessions (room.go).
	waits   string
	begun   bool
	noPlace bool
	// meter is the engine's: what the run took (took.go).
	meter *meter
	// pkg is the launch package of a run launched from a ticket
	// (LaunchPlanned) or of a continuation of one; nil for any other run.
	pkg *runPackage
	// origin is the run's row of run_origin (origin.go): a provider's
	// launch's, or the copy a continuation of one writes; nil for any
	// other run. Its deadline is set by the run's first change.
	origin *ledger.OriginRow
	// stopNote is what the run's log says of its stop in place of
	// "stopped" (StopIfRunning), under e.mu.
	stopNote string
	// refusedSaid is each session and tool whose refused call to Conductor
	// the run's log has said (refusedCall), under e.mu.
	refusedSaid map[refusedKey]bool
	// The run's project manifest (steps.go): the crew's effective one as
	// launched (manifest, with File for the file form; a legacy setup
	// lifted), its revision, and the manifest at the base (baseMan),
	// whose prerequisites the run runs. prereq is their state (pending →
	// running → passed | failed, or interrupted when the run finished or
	// stopped under a generation), prereqGen the generation the run's,
	// prereqs the generations in flight (0 or 1), prereqCancel the one in
	// flight's cancel, prereqStart that the commit in flight starts one,
	// prereqK each prerequisite's runs, prereqRows their latest receipts.
	// baseManRow is baseMan as the run's ledger row keeps it, "" without a
	// manifest.
	manifest     Manifest
	manifestRev  int64
	baseMan      resolvedManifest
	baseManRow   string
	prereq       string
	prereqGen    int
	prereqs      int
	prereqStart  bool
	prereqCancel context.CancelFunc
	prereqK      map[string]int
	prereqRows   map[string]prereqReceipt
	// prereqFailedGen is the last generation whose failure the run took,
	// by its step's finished row (runStep) or by prerequisiteRefused: a
	// generation fails once, so an unpause since, which armed the
	// prerequisites again, is not taken back by the same failure.
	prereqFailedGen int
	// teardown is the context the trees end under (endTree), made with the
	// run beside ctx and outliving it; trees counts the trees ending, and
	// pendingTrees are the ends a close handed over, started by its commit.
	// pendingReleases are the trees whose tree.ended a change recorded and
	// no commit has written yet: their ports stay leased until the commit
	// that does, the change's own or, after a refusal, the run's next,
	// which carries it (transact: releaseEnded). endTree, the one change
	// that adds to it, passes no undo, so a refusal keeps it with its events.
	teardown       context.Context
	teardownCancel context.CancelFunc
	trees          flight
	// previews counts the preview checkouts of the run's candidates the
	// engine holds (preview.go), from their reservation until their end's
	// last commit: the run is not idle meanwhile. Under e.mu.
	previews int
	// previewOnly says the run is a preview-only context built from the
	// ledger for a run the engine does not hold (preview_context.go): in
	// e.previewRuns, never in e.runs, so nothing schedules it, and its
	// transactions write the previews' rows, events and receipts alone,
	// never a row of its run, tasks or attempts. Set as it is made.
	previewOnly     bool
	pendingTrees    []treeEnd
	pendingReleases []*tree
	// messages are the members' messages to one another (messages.go), in
	// sequence, a continuation's carried from the run it continues.
	messages []*message
	// txMu orders the run's transitions (task.go: transition); the marks
	// are what changed since the last one, drained by the next.
	txMu sync.Mutex
	// numbered are the decisions the transaction under way has opened,
	// with the numbers the ledger gave them (decisions.go: opened), under
	// txMu: the snapshot's held rows name them by number (renumber).
	numbered        map[*decision]int64
	changedTasks    map[*task]struct{}
	changedAttempts map[*attempt]struct{}
	runChanged      bool
	// endPending says the run's outcome was set in a transaction not yet
	// committed: OnEnd follows the commit (transact).
	endPending bool
	// pendingStops are the sessions to stop once the change that ends
	// their attempts is committed (a cancel): stopped by the transaction
	// that makes it durable.
	pendingStops []string
	// pendingCancels end the contexts of attempts cancelled, once the
	// cancel is committed: a check or a setup under way runs until then.
	pendingCancels []context.CancelFunc
	// pendingEvents and pendingMore are the events and the rows of their
	// own (a message's, a command's receipt) of changes whose commit was
	// refused with no undo, kept as the refusal comes (under txMu): the
	// next commit writes them first, in order (transact). pendingLast are
	// those changes' rows written after the events (tx.last), which the
	// next commit writes after its own events, and pendingDone what runs
	// once they are written (tx.done), after that commit, in order.
	pendingEvents []event
	pendingMore   []func(LedgerTx) error
	pendingLast   []func(LedgerTx) error
	pendingDone   []func()
	// committing says a transaction has taken the run's changes and not
	// yet heard from the ledger: refused, they come back to the run, which
	// must still be there (dirty).
	committing                                    bool
	id, crewID, name, label, goal, cwd, isolation string
	// class and request are the run's LaunchOpts, fixed when it is made.
	class, request string
	// people are the crew's people as launched, fixed when the run is
	// made: read for what the run reports and the task files, never to
	// start anything.
	people []Person
	// yolo is the run's yolo choice, fixed when it is made, and way its
	// members' (Crew.Way: WayChat, or "" for their terminals), too.
	yolo bool
	way  string
	// changed is the engine's OnRunChange, or nil.
	changed func(runID string)
	// prefix is where cwd lies in its repository, with worktrees: a member
	// works in <worktree>/<prefix>.
	prefix    string
	startedAt time.Time
	stoppedAt *time.Time
	members   []*member
	log       []session.ActivityEntry
	// chat is the run's chat, which every member session joins at launch.
	chat *session.ChatRoom

	// ctx ends when the run stops; every member start runs under it.
	ctx    context.Context
	cancel context.CancelFunc
	// stopping is set once the run begins to stop: no member starts after it;
	// stopDone once the stop completed (every session stopped, every start
	// and delivery drained), which a member's Resume may reopen.
	stopping, stopDone bool
	// resuming is set, under e.mu, while ResumeRun makes the run that
	// resumes this one, so that a second ResumeRun meanwhile is refused
	// (RunResumedError) rather than making another.
	resuming bool
	// resumedFrom and resumedBy link a run to the one it resumed, and to the
	// one that resumed it (ResumeRun).
	resumedFrom, resumedBy string
	// launching is set from add until the launcher releases the run
	// (LaunchHeld): evict leaves the run alone meanwhile, so that a crew whose
	// members all start later, which has nothing running once it is kept, is
	// not forgotten before Launch answers with it.
	launching bool
	// starts counts the member starts in flight; a stop waits for them.
	starts sync.WaitGroup
	// deliveries counts the goroutines typing handoffs (deliver); a stop
	// waits for them.
	deliveries sync.WaitGroup
	// excludeNoted is set once the log says info/exclude could not be written.
	excludeNoted bool
	// files counts the messages written as files of the run's (rowLine).
	files int
}

// RunResumedError refuses a ResumeRun of a run resumed already, or being
// resumed: By names the run that resumed it, "" while that run is still
// being made (a second ResumeRun landing meanwhile). One live session per
// agent conversation: a second continuation would put two agents on one
// branch, each appending to one transcript.
type RunResumedError struct{ By string }

func (e *RunResumedError) Error() string {
	if e.By == "" {
		return "the run is being resumed"
	}
	return "the run was resumed already, as " + e.By
}

func (e *RunResumedError) Is(target error) bool { return target == ErrRunResumed }

type member struct {
	def   Member
	state MemberState
	base  string // the commit its worktree branched from, for DiffStat
	// resuming is set, under e.mu, while a ResumeMember makes the member's
	// new session (its ended session's id still on the state): a second
	// resume meanwhile is refused, and only the one making the session
	// touches the member's state.
	resuming bool
	// prompted is set as its prompt is typed (or at once without one), and
	// promptedAt is when: a done whose entry is stamped after it starts the
	// members after it (startAfter). One stamped before it, even if it
	// reaches the engine later, is the idle state the prompt answered.
	prompted   bool
	promptedAt time.Time
	// way is the Way its latest session was launched with (LaunchSpec.Way),
	// under e.mu; watch is what the engine keeps of its chat's latest
	// prompt while it is not yet taken (promptwatch.go), nil otherwise.
	way    string
	watch  *promptWatch
	diff   *Diff
	diffAt time.Time // when diff was read; zero: never
	// handoffs wait to be typed into the member, oldest first, at most
	// maxHandoffs (handoff.go). delivering is set, under e.mu, while a
	// goroutine types them (deliver), and read without it by poke; wake makes
	// that goroutine look again. typing is who the one it types now is from.
	handoffs []handoff
	typing   string
	// answers are the decisions' answers waiting to be typed into the
	// member's attempt that asked them, ahead of its handoffs
	// (decisions.go: queueAnswer), under e.mu.
	answers    []*answerLine
	delivering atomic.Bool
	wake       chan struct{}
}

// NewEngine returns an engine that starts member sessions with l and finds
// them again with lookup (the server's registry).
func NewEngine(l Launcher, lookup func(sessionID string) (*session.Local, bool)) *Engine {
	root, cut := context.WithCancel(context.Background())
	life, endLife := context.WithCancel(context.Background())
	e := &Engine{launcher: l, lookup: lookup, await: AwaitReady, now: time.Now, boxQuiet: boxQuietPeriod, boxNow: time.Now,
		runs: map[string]*run{}, teardownRoot: root, teardownCut: cut, boot: newBoot(), life: life, endLife: endLife,
		meter: &meter{runs: map[string]*tally{}, folders: map[string]folder{}}, readMachine: readMachine, holdCrews: true, jobWait: JobWait, compareWait: defaultCheckTimeout * time.Second}
	e.native = e.Metered(local.Native())
	e.offered, e.exec = e.native, execFor(e.native)
	return e
}

// Launch is LaunchHeld for a caller that needs nothing more of the run once
// it has it.
func (e *Engine) Launch(ctx context.Context, c Crew) (*Run, error) {
	run, release, err := e.LaunchHeld(ctx, c)
	release()
	return run, err
}

// LaunchHeld starts a run of c, whose Cwd the caller has resolved. With
// isolation "worktree" it first checks that git is on the server's PATH
// (ErrNoGit) and that Cwd is in a git repository to make worktrees of
// (ErrNotRepo), before anything is made. It starts the sessions of the
// members that start immediately, each in a worktree of its own when the
// crew has them, and returns once they exist: each member is starting, and
// its prompt is typed once its session is ready (on the run's context, so a
// client that goes away does not stop it). A member whose prompt cannot be
// typed ends alone. When a member's session cannot be started, the ones
// started are stopped, no run is kept, and the error names the member; when
// the run is stopped meanwhile, it stays, stopped, and LaunchHeld returns
// ErrRunStopped, a stop that lands before the first member's start included.
// A crew with no members, one that runs on a host, one without a valid ID
// or, with worktrees, one whose <cwd>/.conductor or
// <cwd>/.conductor/worktrees is a symbolic link is not launched
// (ErrInvalid), and neither is a member whose directory in its worktree
// lies through a symbolic link.
//
// The run stays exempt from eviction until the caller calls release, which
// is never nil and must be called once, after an error too (a second call
// does nothing): the API mints the run's view link first, so that a launch at
// the cap cannot forget the run between its start and its link.
func (e *Engine) LaunchHeld(ctx context.Context, c Crew) (*Run, func(), error) {
	return e.LaunchNamed(ctx, c, "")
}

// LaunchNamed is LaunchHeld with the run's own name (Run.Label), checked
// as a crew name is (ValidateLabel, ErrInvalid); empty gives it none.
func (e *Engine) LaunchNamed(ctx context.Context, c Crew, label string) (*Run, func(), error) {
	return e.launchNamed(ctx, c, label, LaunchOpts{})
}

// launchNamed is LaunchNamedWith once its options are checked.
func (e *Engine) launchNamed(ctx context.Context, c Crew, label string, opts LaunchOpts) (*Run, func(), error) {
	noop := func() {}
	if err := ValidateLabel(label); err != nil {
		return nil, noop, err
	}
	// A managed crew's base is read once, here (prepare), and is the
	// commit its manifest is validated at, the run records and its
	// prerequisites and first attempts start from, whatever HEAD does
	// after.
	p, err := e.prepareWith(ctx, c, "", nil, opts.FirstCommit)
	if err != nil {
		return nil, noop, err
	}
	return e.launchPrepared(ctx, c, p, label, opts)
}

// launchPrepared is launchNamed once its crew is prepared.
func (e *Engine) launchPrepared(ctx context.Context, c Crew, p prepared, label string, opts LaunchOpts) (*Run, func(), error) {
	p.opts = opts
	// A managed run's id is minted against the runs the engine holds; the
	// ledger may have it (a planned run's, after a restart), which the
	// run's first transaction finds: refused before anything is made, the
	// launch mints another (maxMints).
	for try := 1; ; try++ {
		r := e.add(c, p, label)
		release := sync.OnceFunc(func() { e.launched(r) })
		if e.afterAdd != nil {
			e.afterAdd(r.id)
		}
		run, err := e.startImmediate(ctx, r)
		if minted(err, try) {
			release()
			continue
		}
		return run, release, err
	}
}

// member returns the member of c named name, or nil.
func (c Crew) member(name string) *Member {
	for i := range c.Members {
		if c.Members[i].Name == name {
			return &c.Members[i]
		}
	}
	return nil
}

// prepared is what a launch learns of its crew before the run is made:
// where cwd lies in its repository (prefix), and, for a managed crew, the
// commit the run starts from and its project manifest there.
type prepared struct {
	prefix string
	base   string
	man    resolvedManifest
	// files are what a managed crew's Files held as it was prepared, filesSum
	// their hash (readFiles).
	files    []aFile
	filesSum string
	// opts are the run's class and request (LaunchNamedWith).
	opts LaunchOpts
	// continuation makes the run a continuation (run.continuation).
	continuation bool
	// first is the first commit this launch made in the crew's folder
	// (EnsureFirstCommit); fromFirst says the run's base is one Conductor
	// made before (the proposal of a trial's plan revision): the run's log
	// says either.
	first     FirstCommit
	fromFirst bool
}

// prepare checks c as LaunchHeld describes and, with worktrees, finds where
// its cwd lies in its repository (the prefix). For a managed crew it pins
// the base: base when given (a continuation's own),
// else HEAD of cwd, read once here; the file form's manifest is read and
// held to its rules at that commit, so a broken file refuses the launch
// before a run exists, with the file and the commit named. pkg is the
// launch package the caller holds: a planned launch's, or the one a
// continuation reads from its source's row; nil for every other launch.
// Every launch and continuation calls it, so a crew with a compare block
// and no package is refused for all of them (errComparisonNoTicket), and
// so is a comparison with nothing to compare at its base (compareChecked),
// before a run exists.
func (e *Engine) prepare(ctx context.Context, c Crew, base string, pkg *runPackage) (prepared, error) {
	return e.prepareWith(ctx, c, base, pkg, nil)
}

// prepareWith is prepare; with first, a crew with worktrees in a new
// folder gets its first commit before the folder is checked (EnsureFirstCommit, LaunchOpts.FirstCommit), in the
// folder first holds open, which must be the crew's.
func (e *Engine) prepareWith(ctx context.Context, c Crew, base string, pkg *runPackage, first *FirstCommitIn) (prepared, error) {
	if err := c.validateWithID(); err != nil {
		return prepared{}, err
	}
	if c.Compare != nil && pkg == nil && !e.compareOpen {
		return prepared{}, errComparisonNoTicket
	}
	if c.Managed() {
		if e.ledger == nil {
			return prepared{}, ErrNoLedger
		}
		if err := e.ledger.Available(); err != nil {
			return prepared{}, fmt.Errorf("%w: %v", ErrNoLedger, err)
		}
	}
	if err := c.Launchable(); err != nil {
		return prepared{}, err
	}
	if c.Isolation != IsolationWorktree {
		return prepared{}, nil
	}
	if err := checkGit(); err != nil {
		return prepared{}, err
	}
	if !filepath.IsAbs(c.Cwd) {
		return prepared{}, invalidf("with worktrees, cwd must be an absolute path")
	}
	if err := checkWorktreesDir(c.Cwd); err != nil {
		return prepared{}, err
	}
	var made FirstCommit
	if first != nil {
		if first.Path != c.Cwd {
			return prepared{}, invalidf("the folder opened for the first commit is not the crew's")
		}
		var err error
		if made, err = EnsureFirstCommit(ctx, *first); err != nil {
			return prepared{}, err
		}
	}
	if err := CheckRepo(ctx, c.Cwd); err != nil {
		return prepared{}, err
	}
	prefix, err := repoPrefix(ctx, c.Cwd)
	if err != nil {
		return prepared{}, err
	}
	p := prepared{prefix: prefix, first: made}
	if !c.Managed() {
		return p, nil
	}
	if base == "" {
		head, err := headCommit(ctx, c.Cwd)
		if err != nil {
			return prepared{}, fmt.Errorf("reading the repository's commit: %w", err)
		}
		base = head
	}
	if !fullCommit(base) {
		return prepared{}, fmt.Errorf("the repository's commit %q is not a commit id", base)
	}
	p.base = base
	p.fromFirst = !made.Made && IsFirstCommit(ctx, c.Cwd, base)
	if p.files, p.filesSum, err = readFiles(ctx, c, base, prefix); err != nil {
		return prepared{}, err
	}
	m := c.effectiveManifest()
	if !m.File {
		p.man = resolvedManifest{m: m, source: sourceCrew, revision: c.ManifestRevision}
		return p, nil
	}
	rec, blob, err := resolveManifest(ctx, c.Cwd, base, prefix, c.Tasks)
	if err != nil {
		return prepared{}, err
	}
	if err := compareChecked(c, rec, prefix, base); err != nil {
		return prepared{}, err
	}
	p.man = resolvedManifest{m: rec, source: sourceFile, digest: blob}
	return p, nil
}

// ResumeRun starts a new run of a stopped (or finished) run's crew in which
// every member whose last agent session is resumable continues its
// conversation in its kept worktree and branch, without a prompt, and the
// others start afresh under their start rules; the new run names the old
// in ResumedFrom and the old names it in ResumedBy. A run still going, or
// whose stop was cut short, is refused (ErrRunRunning, ErrRunStopped). A
// member whose session cannot be made ends with the reason, as at launch.
func (e *Engine) ResumeRun(ctx context.Context, runID string) (*Run, error) {
	cur, ok := e.Get(runID)
	if !ok {
		return nil, ErrRunNotFound
	}
	e.mu.Lock()
	old := e.runs[runID]
	if old == nil {
		e.mu.Unlock()
		return nil, ErrRunNotFound
	}
	if old.managed {
		e.mu.Unlock()
		return nil, ErrManaged
	}
	if old.class == ClassBrakeman {
		e.mu.Unlock()
		return nil, ErrBrakemanRun
	}
	switch {
	case old.stopping && !old.stopDone:
		e.mu.Unlock()
		return nil, ErrRunStopped
	case cur.State != RunStopped && cur.State != RunFinished:
		e.mu.Unlock()
		return nil, ErrRunRunning
	case old.resumedBy != "":
		e.mu.Unlock()
		return nil, &RunResumedError{By: old.resumedBy}
	case old.resuming:
		e.mu.Unlock()
		return nil, &RunResumedError{}
	}
	old.resuming = true
	yolo := old.yolo
	c := Crew{ID: old.crewID, Name: old.name, Goal: old.goal, Cwd: old.cwd, Where: WhereServer, Isolation: old.isolation, Yolo: &yolo, Way: old.way, People: old.people}
	keeps := map[string]kept{}
	for _, m := range old.members {
		c.Members = append(c.Members, m.def)
	}
	for _, st := range cur.Members {
		if st.AgentSession != nil && st.AgentSession.Resumable && st.AgentSession.ID != "" {
			k := kept{agentSession: st.AgentSession.ID, sessionID: st.SessionID, worktree: st.Worktree, branch: st.Branch}
			if m := old.member(st.Name); m != nil {
				k.base = m.base
			}
			keeps[st.Name] = k
		}
	}
	e.mu.Unlock()
	return e.resumeInto(ctx, c, keeps, old.label, old.id, old)
}

// kept is what a resumed member continues with: its agent conversation, the
// session that held it, and its worktree, branch and base commit.
type kept struct{ agentSession, sessionID, worktree, branch, base string }

// ResumeRecord is ResumeRun for a run the engine no longer holds, from its
// record (Records): the crew as the record has it (its members' prompts,
// arguments and start rules as they ran, not the crew as saved since), every
// member whose last agent session is resumable continuing its conversation
// in its kept worktree and branch as recorded (one gone fails that member's
// start, as a session that cannot be made does), and the others starting
// afresh under their start rules. The caller refuses a record resumed
// already (ResumedBy) and marks the record with the new run; a run the
// engine holds is resumed as it is (ResumeRun), never from its record.
func (e *Engine) ResumeRecord(ctx context.Context, rec Run) (*Run, error) {
	if rec.managed() {
		return nil, ErrManaged
	}
	if rec.Class == ClassBrakeman {
		return nil, ErrBrakemanRun
	}
	if _, ok := e.Get(rec.ID); ok {
		return nil, ErrRunRunning
	}
	yolo := rec.Yolo
	c := Crew{ID: rec.CrewID, Name: rec.Name, Goal: rec.Goal, Cwd: rec.Cwd, Where: WhereServer, Isolation: rec.Isolation, Yolo: &yolo}
	keeps := map[string]kept{}
	for _, st := range rec.Members {
		// Its binding as the record keeps it; one that keeps none (a record
		// from before bindings, a member on the tool's own login) takes the
		// login a launch of default gives now, as it did.
		if st.Account != nil && st.bound == nil {
			return nil, fmt.Errorf("%w: member %s", ErrLoginNotKept, st.Name)
		}
		c.Members = append(c.Members, Member{Name: st.Name, AgentID: st.AgentID, Prompt: st.Prompt, Args: slices.Clone(st.Args), Start: st.Start, Model: st.Model, Bound: st.bound})
		if st.AgentSession != nil && st.AgentSession.Resumable && st.AgentSession.ID != "" {
			keeps[st.Name] = kept{agentSession: st.AgentSession.ID, sessionID: st.SessionID, worktree: st.Worktree, branch: st.Branch, base: st.Base}
		}
	}
	run, err := e.resumeInto(ctx, c, keeps, rec.Label, rec.ID, nil)
	if err == nil && ranAsChat(rec) {
		// The record keeps no way: the run is resumed with its members in
		// their terminals, and its log says so.
		e.Note(run.ID, session.ActivityStatus, recordTerminalWords)
	}
	return run, err
}

// resumeInto makes the run that resumes fromID: a run of c, labelled, in
// which the members in keeps continue their conversations and the others
// start under their start rules. With old, the run the engine holds that is
// resumed, its bookkeeping (resumedBy, resuming) and its note.
func (e *Engine) resumeInto(ctx context.Context, c Crew, keeps map[string]kept, label, fromID string, old *run) (*Run, error) {
	p, err := e.prepare(ctx, c, "", nil)
	if err != nil {
		if old != nil {
			e.mu.Lock()
			old.resuming = false
			e.mu.Unlock()
		}
		return nil, err
	}
	r := e.add(c, p, label)
	defer e.launched(r)
	e.mu.Lock()
	r.resumedFrom, r.begun = fromID, len(keeps) > 0
	if old != nil {
		old.resumedBy = r.id
		old.resuming = false
		old.note(session.ActivityStatus, "resumed as %s", r.id)
	}
	r.note(session.ActivityStatus, "resumes %s: %d conversations continue", fromID, len(keeps))
	var resumes []*member
	for _, m := range r.members {
		k, ok := keeps[m.def.Name]
		if !ok {
			continue
		}
		if r.isolation == IsolationWorktree && k.worktree != "" {
			m.state.Branch, m.state.Worktree, m.base = k.branch, k.worktree, k.base
		}
		m.state.Status = MemberStarting
		r.starts.Add(1)
		resumes = append(resumes, m)
	}
	r.touch()
	e.mu.Unlock()
	if e.afterAdd != nil {
		e.afterAdd(r.id)
	}
	for _, m := range resumes {
		k := keeps[m.def.Name]
		name := m.def.Name
		cwd := r.cwd
		if r.isolation == IsolationWorktree && k.worktree != "" {
			cwd = filepath.Join(k.worktree, r.prefix)
		}
		local, err := e.launcher.Launch(ctx, LaunchSpec{AgentID: m.def.AgentID, Name: name, Cwd: cwd, Args: slices.Clone(m.def.Args),
			Env: map[string]string{"GOAL": r.goal}, Ref: r.crewRef(m, "", 0), Yolo: r.yolo, Way: e.launchWay(ctx, r, m, "", 0),
			Resume: k.agentSession, ResumedFrom: k.sessionID, Account: m.def.boundAccount(), Model: m.def.Model})
		if err != nil {
			r.starts.Done()
			e.fail(r, m, err)
			continue
		}
		id := local.Info().ID
		started := time.Now().UTC()
		e.mu.Lock()
		// Starting until its session is ready for a prompt (settle): its
		// conversation has its prompt, so a done from now on starts the
		// members after it.
		m.state.SessionID, m.state.Started, m.state.Status = id, &started, MemberStarting
		m.prompted, m.promptedAt = true, started
		e.bySession.Store(id, sessionMember{r: r, m: m})
		r.note(session.ActivityStatus, "%s resumed its conversation", name)
		e.mu.Unlock()
		go e.settle(r, m, local)
	}
	run, err := e.startImmediate(ctx, r)
	if err != nil {
		return nil, err
	}
	return run, nil
}

// startImmediate starts the members of r that start immediately and returns
// r as it then is. r is launching (held) until its launcher releases it, so
// no other launch forgets it meanwhile. (Engine.start, which starts one
// member, is another function and stays as it is.)
func (e *Engine) startImmediate(ctx context.Context, r *run) (*Run, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(r.ctx, cancel)()

	low := ""
	if !r.managed { // a crew with tasks begins with its first attempt (dispatch)
		low = e.lowFor(r)
	}
	e.mu.Lock()
	if r.stopping {
		foreign := r.foreign
		e.mu.Unlock()
		if foreign {
			// Stopped before its first transaction, and the stop's row
			// refused as another run's: the run is not this launch's to
			// keep, stopped or not (dropForeign, which the stop did too).
			e.dropForeign(r)
			return nil, fmt.Errorf("%w: %s", ErrRunExists, r.id)
		}
		// Stopped before any start was reserved: the run stays, stopped.
		return nil, ErrRunStopped
	}
	if !r.managed {
		r.begun = r.heldBack(low) == ""
	}
	var starts []*member
	for _, m := range r.members {
		if m.def.Start.When == StartImmediately && r.reserve(m) {
			starts = append(starts, m)
		}
	}
	e.mu.Unlock()
	if r.managed {
		// No member starts by a rule: the tasks are dispatched (task.go).
		if err := e.startManaged(ctx, r); err != nil {
			e.abort(r)
			return nil, err
		}
	}
	for i, m := range starts {
		local, err := e.launch(ctx, r, m)
		if err == nil {
			go e.finish(r, m, local) // takes over the start
			continue
		}
		if errors.Is(err, ErrRunStopped) || r.ctx.Err() != nil {
			// Stopped meanwhile: the run stays, stopped, and so does what
			// had started. The members not begun were never started.
			e.fail(r, m, ErrRunStopped)
			e.mu.Lock()
			for _, rest := range starts[i+1:] {
				rest.state.Status = MemberPending
			}
			e.mu.Unlock()
			for range starts[i:] {
				r.starts.Done()
			}
			return nil, ErrRunStopped
		}
		for range starts[i:] {
			r.starts.Done()
		}
		e.abort(r)
		return nil, fmt.Errorf("member %s: %w", quote(m.def.Name), err)
	}
	// The check stays, should something else ever forget a run.
	out, ok := e.Get(r.id)
	if !ok {
		return nil, ErrRunNotFound
	}
	return &out, nil
}

// add makes and keeps a run of c with every member pending, launching until
// the caller calls launched, under an id it mints.
func (e *Engine) add(c Crew, p prepared, label string) *run {
	r, _ := e.addRun(c, p, label, "", nil)
	return r
}

// addRun is add with the run's id given (a planned launch's: ErrRunExists
// when the engine holds a run of it), "" to mint one, and the run's launch
// package, nil for none.
func (e *Engine) addRun(c Crew, p prepared, label, id string, pkg *runPackage) (*run, error) {
	ctx, cancel := context.WithCancel(context.Background())
	r := &run{crewID: c.ID, name: c.Name, label: label, goal: c.Goal, cwd: c.Cwd, isolation: c.Isolation, prefix: p.prefix,
		yolo: c.Yolo != nil && *c.Yolo, way: c.Way, changed: e.OnRunChange, startedAt: time.Now().UTC(), ctx: ctx, cancel: cancel, launching: true, managed: c.Managed(),
		class: p.opts.Class, request: p.opts.Request, people: c.clone().People, continuation: p.continuation, meter: e.meter}
	// Its openings take a spare while the router routes policies, which the
	// engine is told once, before it runs anything.
	r.dec.spares = e.RoutesPolicies()
	if r.managed {
		// The crew's project manifest as launched, a legacy setup lifted
		// into it, and the manifest at the pinned base, whose prerequisites
		// the run runs (steps.go).
		r.plan, r.base = slices.Clone(c.Tasks), p.base
		r.tasks = newTasks(c.Tasks)
		r.brought, r.given, r.ci, c.FilesSum = p.files, givenAt(c.Files, p.prefix), c.CI, p.filesSum
		r.crewJSON = crewAsLaunched(c)
		if c.Compare != nil {
			cmp := c.Compare.clone()
			r.compare, r.lanes = &cmp, compareLanes(&cmp, r.plan)
		}
		r.manifest, r.manifestRev, r.baseMan = c.effectiveManifest(), c.ManifestRevision, p.man
		if r.hasManifest() {
			r.baseManRow = p.man.row()
		}
		r.prereq, r.prereqK, r.prereqRows = prereqPassed, map[string]int{}, map[string]prereqReceipt{}
		root := e.teardownRoot
		if root == nil {
			root = context.Background()
		}
		r.teardown, r.teardownCancel = context.WithCancel(root)
	}
	r.chat = session.NewChatRoom(func(m session.ChatMessage) {
		if e.OnRunChat != nil {
			e.OnRunChat(r.id, m)
		}
	}, func(name string) bool { return e.memberRunning(r, name) })
	immediate := 0
	for _, m := range c.Members {
		r.members = append(r.members, newMember(m))
		if m.Start.When == StartImmediately {
			immediate++
		}
	}
	r.pkg = pkg
	if o := p.opts.Origin; o != nil {
		row := *o
		r.origin = &row
	}
	// The run's Runtime is chosen for its id before the run takes e.mu
	// (runtimeFor): a minted id another run of the engine holds by then is
	// minted again, and its Runtime chosen again.
	for {
		want := id
		if want == "" {
			want = e.mintRunID(c.ID)
		}
		r.rt, r.taken = e.runtimeFor(r.managed && ownLogins(c.Members), want)
		// Under endMu as well: a run evict forgets has its record written
		// (journalForgotten) in its turn among the saves, before the run is
		// gone for a resume from that record to find.
		e.endMu.Lock()
		e.mu.Lock()
		if e.runs[want] == nil {
			r.id = want
			break
		}
		e.mu.Unlock()
		e.endMu.Unlock()
		if id != "" {
			cancel()
			if r.teardownCancel != nil {
				r.teardownCancel()
			}
			return nil, ErrRunExists
		}
	}
	defer e.endMu.Unlock()
	defer e.mu.Unlock()
	e.evict(r.class)
	e.runs[r.id] = r
	e.meter.add(r.id)
	e.held.Store(r.id, struct{}{})
	e.order = append(e.order, r)
	switch {
	case p.first.Made:
		r.note(session.ActivityStatus, "made the first commit in %s", c.Cwd)
	case p.fromFirst:
		r.note(session.ActivityStatus, "started from the first commit Conductor made in %s", c.Cwd)
	}
	if label != "" {
		r.note(session.ActivityStatus, "launched %s as %q: %d members, %d starting now", c.Name, label, len(c.Members), immediate)
	} else {
		r.note(session.ActivityStatus, "launched %s: %d members, %d starting now", c.Name, len(c.Members), immediate)
	}
	return r, nil
}

// memberRunning reports whether r's member name runs: its prompt typed and
// its session not ended, as the engine knows it.
func (e *Engine) memberRunning(r *run, name string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	m := r.member(name)
	return m != nil && m.state.Status == MemberRunning
}

// ChatRoom is the chat of the run with the given ID, which a member's
// session is made with (Options.RunChat) and joins; nil for no such run.
func (e *Engine) ChatRoom(runID string) *session.ChatRoom {
	e.mu.Lock()
	defer e.mu.Unlock()
	if r := e.runs[runID]; r != nil {
		return r.chat
	}
	return nil
}

// launched marks r launched: from now on evict may forget it.
func (e *Engine) launched(r *run) {
	e.mu.Lock()
	r.launching = false
	e.mu.Unlock()
}

func newMember(m Member) *member {
	m.Args = slices.Clone(m.Args)
	return &member{def: m, state: memberStateOf(m), wake: make(chan struct{}, 1)}
}

// memberStateOf is the state, pending, of m as a run keeps it: its model,
// and its binding by id and source (Account) and whole (bound, for a
// legacy record), except the tool's own login, which a run keeps as no
// binding, as a run from before bindings has (the run's engine holds m's
// whole binding all the same, and compares every launch of it).
func memberStateOf(m Member) MemberState {
	st := MemberState{Name: m.Name, AgentID: m.AgentID, Start: m.Start, Status: MemberPending, Model: m.Model}
	if b := m.Bound; b != nil && b.Source != session.SourceOwn {
		st.Account, st.bound = &MemberAccount{ID: b.ID, Source: b.Source}, b
	}
	return st
}

// MemberAccount is a member's binding as a run reply shows it, to whoever
// may read the run: the account's id and where the login comes from. Its
// label, folder and fingerprint stay with the admin (the accounts and the
// session's launch).
type MemberAccount struct {
	ID     string `json:"id"`
	Source string `json:"source"`
}

// Binding is the member's binding as the run holds it, whole when it is
// kept (its folder among it), else its id and source; the zero binding
// for the tool's own login. It is the server's, never a reply's.
func (m MemberState) Binding() session.BoundAccount {
	switch {
	case m.bound != nil:
		return *m.bound
	case m.Account != nil:
		return session.BoundAccount{ID: m.Account.ID, Source: m.Account.Source}
	}
	return session.BoundAccount{}
}

// boundAccount is m's binding for its launches: the zero binding for a
// member no launch bound.
func (m Member) boundAccount() session.BoundAccount {
	if m.Bound == nil {
		return session.BoundAccount{}
	}
	return *m.Bound
}

// ownLogins says every member of c takes the tool's own login, or was
// bound by no launch (a crew from before bindings, which took it): a run
// with any other binding depends on a login of this server, and is
// offered to no Runtime (runtimeFor).
func ownLogins(members []Member) bool {
	for _, m := range members {
		if m.Bound != nil && m.Bound.Source != session.SourceOwn {
			return false
		}
	}
	return true
}

// member returns the member of r with the given name. The caller holds e.mu.
// person reports whether name is one of the run's people as launched.
func (r *run) person(name string) bool {
	for _, p := range r.people {
		if p.Name == name {
			return true
		}
	}
	return false
}

func (r *run) member(name string) *member {
	for _, m := range r.members {
		if m.def.Name == name {
			return m
		}
	}
	return nil
}

// reserve marks m starting when it is pending and r has begun and takes starts,
// and counts the start in r.starts, which the caller ends with r.starts.Done.
// The caller holds e.mu, so no start is counted once a stop waits for them.
func (r *run) reserve(m *member) bool {
	if r.holdsStarts() || !r.begun || m.state.Status != MemberPending {
		return false
	}
	m.state.Status = MemberStarting
	r.starts.Add(1)
	r.touch()
	return true
}

// touch tells OnRunChange that r changed. The caller holds e.mu.
func (r *run) touch() {
	if r.changed != nil {
		r.changed(r.id)
	}
}

// note appends an entry to r's log, cleaned like a session's entries, and
// drops the oldest past maxRunLog. The caller holds e.mu.
func (r *run) note(typ, format string, args ...any) {
	r.record(session.ActivityEntry{Type: typ, Message: fmt.Sprintf(format, args...)})
}

// noteHandoff notes a handoff delivered from one member to another, with
// the two as fields (byName, to) beside the words, so a client draws it
// without reading the text. The caller holds e.mu.
func (r *run) noteHandoff(from, to string) {
	r.record(session.ActivityEntry{Type: session.ActivityStatus, Message: fmt.Sprintf("handoff delivered from %s to %s", from, to), ByName: from, To: to})
}

// record is note with the entry given: its time is now. The caller holds e.mu.
func (r *run) record(entry session.ActivityEntry) {
	entry.At = time.Now().UTC()
	entry = session.CleanEntry(entry)
	if len(r.log) >= maxRunLog {
		r.log = slices.Delete(r.log, 0, len(r.log)-maxRunLog+1)
	}
	r.log = append(r.log, entry)
	r.touch()
}

// launch makes m's worktree, when r has them, and starts m's session, in
// the worktree's directory that r's cwd is of its repository, which it makes
// when no commit has a file there.
func (e *Engine) launch(ctx context.Context, r *run, m *member) (*session.Local, error) {
	name := m.def.Name
	cwd := r.cwd
	if r.isolation == IsolationWorktree {
		path := filepath.Join(r.cwd, worktreesDir, r.id, name)
		branch := "crew/" + r.id + "/" + name
		if err := checkWorktreesDir(r.cwd); err != nil {
			return nil, err
		}
		e.excludeMu.Lock()
		err := excludeWorktrees(ctx, r.cwd)
		e.excludeMu.Unlock()
		if err != nil {
			// The worktrees work without it; git status shows them. The run
			// log says so once.
			e.mu.Lock()
			if !r.excludeNoted {
				r.excludeNoted = true
				r.note(session.ActivityError, "could not add %s to the repository's info/exclude: %v", excludeLine, err)
			}
			e.mu.Unlock()
		}
		if err := AddWorktree(ctx, r.cwd, path, branch); err != nil {
			return nil, err
		}
		base, err := headCommit(ctx, path)
		e.mu.Lock()
		m.state.Branch, m.state.Worktree = branch, path
		if err == nil {
			m.base = base
		}
		e.mu.Unlock()
		cwd = filepath.Join(path, r.prefix)
		// A directory no commit has a file in is not in the worktree; one
		// that a commit makes a symbolic link would be made where it points.
		if err := checkMemberDir(path, r.prefix); err != nil {
			return nil, err
		}
		if err := os.MkdirAll(cwd, 0o755); err != nil {
			return nil, err
		}
	}
	way := e.launchWay(ctx, r, m, "", 0)
	local, err := e.launcher.Launch(ctx, LaunchSpec{AgentID: m.def.AgentID, Name: name, Cwd: cwd, Args: slices.Clone(m.def.Args),
		Env: map[string]string{"GOAL": r.goal}, Ref: r.crewRef(m, "", 0), Yolo: r.yolo, Way: way, Prompt: e.brief(r, m, cwd, way),
		Class: r.class, Request: r.request, Account: m.def.boundAccount(), Model: m.def.Model})
	if err != nil {
		return nil, err
	}
	id := local.Info().ID
	started := time.Now().UTC()
	e.mu.Lock()
	m.state.SessionID, m.state.Started = id, &started
	if local.GivenPrompt() != "" {
		m.markPrompted() // as its session is known, so that no done of its turn is missed
	}
	e.bySession.Store(id, sessionMember{r: r, m: m})
	r.note(session.ActivityStatus, "%s started", name)
	stopping := r.stopping
	e.mu.Unlock()
	if stopping {
		// The run began to stop while the session started: the stop may
		// have looked for the member's session before there was one.
		stopLocal(local)
		return nil, ErrRunStopped
	}
	return local, nil
}

// prompt waits for m's session to be ready and submits m's prompt, the goal
// in it, as one line (typedPrompt), and m is running; a member without a
// prompt runs at once. A trust question on the member's screen holds the
// prompt until a person answers it (AwaitReady), noted once in the run log
// each time; so does a question the session finds only as the prompt is
// submitted (Submit refuses it, nothing typed), and the wait starts over.
// m is prompted as the Enter is written, so a done the agent
// reported before it never starts the members after m. A session that ends
// first gets no prompt: m ends, with how its process ended. A Brakeman
// turn's member is never prompted "anyway": its line waits while its
// screen is not recognised as its agent's prompt (UnknownScreen). Every
// member's line is typed only into its agent's prompt box empty
// (session.Submission.EmptyBox, #1142): while the box may hold text a
// person typed and did not send, it waits, noted once (BoxHoldsText), and
// is typed alone once the box is empty again. An error means the start
// failed: ctx ended or the prompt could not be written.
func (e *Engine) prompt(ctx context.Context, r *run, m *member, local *session.Local) error {
	return e.promptWith(ctx, r, m, local, typedPrompt(m.def.Prompt, r.goal))
}

// promptWith is prompt with the line to type given: a member's role prompt,
// or an attempt's task line (taskLine).
func (e *Engine) promptWith(ctx context.Context, r *run, m *member, local *session.Local, text string) error {
	// A member launched to run as a chat is moved to it here, and one in
	// its chat is prompted there; the rest of this function is the
	// terminal's, untouched by the way.
	if err := e.toChat(ctx, r, m, local); errors.Is(err, errMemberEnded) {
		return nil
	} else if err != nil {
		return err
	}
	if inChat(local) {
		return e.promptChat(ctx, r, m, local, text)
	}
	if local.GivenPrompt() != "" {
		e.given(ctx, r, m, local)
		return nil
	}
	name := m.def.Name
	hasPrompt := strings.TrimSpace(text) != ""
	// pending says its prompt was accepted while the program took it
	// slowly (session.ErrSubmitPending): marked prompted by its Enter.
	pending := false
	// leftOut says its prompt was typed and its Enter left out: the error
	// that says so is the run's only line of it, no plain "typed" after it.
	leftOut := false
	if hasPrompt {
		var res session.SubmitResult
		// unrecognised holds a Brakeman turn's line, typed only into its
		// agent's prompt (session.Submission.OnlyAtPrompt: its screen, as
		// the writer takes the text and its Enter, matches the agent's
		// prompt shape), never into a screen not recognised as one (a
		// dialog the catalog does not know, a sign-in, half a frame), nor
		// "anyway" once not ready by the cap: its Enter would pick the
		// choice a dialog highlights. Noted once (UnknownScreen), the line
		// waits and is tried again a poll later; the desk ends the turn at
		// its start bound with the screen's words (notStarted). stop says
		// the wait ended, with what promptWith returns.
		noted := false
		// boxNoted is each wording of a box holding text noted in this
		// wait (BoxHoldsText), by whether the text was edited.
		var boxNoted [2]bool
		// later waits a poll and says whether the wait ended, with what
		// promptWith returns.
		later := func() (stop bool, err error) {
			select {
			case <-ctx.Done():
				return true, ctx.Err()
			case <-local.Ended():
				e.endedEarly(r, m, local, "before its prompt was typed")
				return true, nil
			case <-time.After(readyPoll):
			}
			return false, nil
		}
		// boxAsked says the member's session asks for the box (boxHolds).
		boxAsked := false
		unrecognised := func() (stop bool, err error) {
			e.mu.Lock()
			// The latest reason the line waits is the one the desk reads.
			m.state.Unrecognised, m.state.BoxHeld = true, false
			if !noted {
				noted = true
				r.note(session.ActivityStatus, "%s %s: its prompt waits", name, UnknownScreen)
			}
			// A screen not recognised raises no ask; one the box raised
			// stays (a person's keys at the box can draw such a screen).
			e.mu.Unlock()
			return later()
		}
		// boxHolds holds the line while the agent's prompt box shows text
		// typed into it and not sent (session.Submission.EmptyBox: a word a
		// person typed in the member's terminal, while its agent loaded or
		// since): the line is typed only into an empty box, never after the
		// text and entered with it. Noted once in the wait for each wording
		// (edited: text edited with keys the session does not follow), as a
		// screen not recognised is, the member marked for the Brakeman desk
		// (BoxHeld), and tried again a poll later: typed once the box no
		// longer shows the text.
		//
		// While it waits so, and its terminal has had no key from a person
		// for the quiet period (boxQuiet: a person still typing there is not
		// paged for their own keys), the member's session asks for a person
		// (session.Local.AskBox, source box), so that Needs you, the
		// sidebar, the member's tile and the run's count show it as they
		// show any member that asks. Its words follow the box at a try made
		// in such a quiet spell too. The ask holds nothing, the line is
		// tried again each poll as before, and once up it stays, whatever
		// keys come, until the line is typed or the wait ends (EndBoxAsk),
		// whatever the agent reports.
		defer func() {
			if boxAsked {
				local.EndBoxAsk()
			}
		}()
		boxHolds := func(edited bool) (stop bool, err error) {
			e.mu.Lock()
			// The latest reason the line waits is the one the desk reads.
			m.state.BoxHeld, m.state.Unrecognised = true, false
			i := 0
			if edited {
				i = 1
			}
			if !boxNoted[i] {
				boxNoted[i] = true
				r.note(session.ActivityStatus, "%s", BoxHoldsText(name, edited))
			}
			e.mu.Unlock()
			// The session's lock is never taken under e.mu here.
			if at := local.PersonKeyAt(); at.IsZero() || e.boxNow().Sub(at) >= e.boxQuiet {
				local.AskBox(edited)
				boxAsked = true
			}
			return later()
		}
		// One line in the run's log for one question, over every wait
		// for this prompt (heldLines).
		lines := e.heldLines(r, name, local, "its prompt waits")
		// refused notes, once per wait for each of its words, a prompt
		// the session refused while it shows no question (a startup screen
		// not the agent's prompt yet, what may be a question), for every
		// member class: the prompt waits, and is tried again a poll later,
		// as for a question. A question the session shows is noted by
		// heldLines instead.
		var refusedFor []string
		refused := func(err error) {
			if att := local.Info().Attention; att.State == session.AttentionNeedsInput && (att.Source == session.SourceTrust || att.Source == session.SourceQuestion) {
				return
			}
			words, ok := session.NotSentWords(err)
			if !ok {
				words = err.Error()
			}
			if slices.Contains(refusedFor, words) {
				return
			}
			refusedFor = append(refusedFor, words)
			e.mu.Lock()
			r.note(session.ActivityStatus, "%s's prompt waits: %s", name, words)
			e.mu.Unlock()
		}
		for {
			err := e.await(lines.ctx(ctx), local, lines.held)
			switch {
			case errors.Is(err, errNotReady) && r.class == ClassBrakeman:
				// Not taken for its prompt: nothing is typed (unrecognised).
			case errors.Is(err, errNotReady):
				e.mu.Lock()
				r.note(session.ActivityStatus, "%s was not ready after %v: typing its prompt anyway", name, readyCap)
				e.mu.Unlock()
			case errors.Is(err, session.ErrSessionEnded):
				e.endedEarly(r, m, local, "before its prompt was typed")
				return nil
			case err != nil:
				return err
			}
			if err != nil && r.class == ClassBrakeman {
				// A Brakeman turn's member not ready by the cap: its line
				// is never typed anyway.
				if stop, err := unrecognised(); stop {
					return err
				}
				continue
			}
			res, err = local.Submit(ctx, session.Submission{Text: text, ByName: typedBy, Confirm: true, OnlyAtPrompt: r.class == ClassBrakeman, RunDelivered: r.delivers(), EmptyBox: true, BeforeEnter: func() {
				e.mu.Lock()
				m.markPrompted()
				e.mu.Unlock()
				// The handoffs waiting for its prompt may go (a pending
				// prompt's Enter comes after this function has returned).
				m.poke()
			}, Finished: func(res session.SubmitResult, err error) {
				// A pending prompt ended without its Enter (a question
				// came first): it waits in the agent's input, as one
				// typed so at once does, and counts as given.
				if res.Entered || !res.Typed {
					return
				}
				e.mu.Lock()
				m.markPrompted()
				if res.TextBefore {
					m.state.TextBefore = true
					r.note(session.ActivityError, "%s", TextBeforeWords(name))
				} else if res.NotAtPrompt {
					r.note(session.ActivityError, "typed %s's prompt without its Enter: %s's screen was not its prompt when the Enter was due; press Enter in its terminal", name, name)
				} else {
					r.note(session.ActivityError, "typed %s's prompt without its Enter: %s waits on a question; answer it, then press Enter in its terminal", name, name)
				}
				e.mu.Unlock()
				m.poke()
			}})
			if errors.Is(err, session.ErrNotAtPrompt) {
				if stop, err := unrecognised(); stop {
					return err
				}
				continue
			}
			if errors.Is(err, session.ErrBoxHoldsText) {
				if stop, err := boxHolds(errors.Is(err, session.ErrBoxHoldsEditedText)); stop {
					return err
				}
				continue
			}
			if errors.Is(err, session.ErrTrustQuestion) || errors.Is(err, session.ErrQuestion) {
				// A question the wait had not seen yet (a dialog Submit
				// found on the screen) holds the prompt: nothing was
				// typed, and it waits for the answer. The wait may find
				// the session ready (a report of its own on show while the
				// dialog is up), so it looks again a poll later. One
				// refused while no question shows is noted once (refused).
				refused(err)
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-local.Ended():
					e.endedEarly(r, m, local, "before its prompt was typed")
					return nil
				case <-time.After(readyPoll):
				}
				continue
			}
			if errors.Is(err, session.ErrLineStranded) && res.Typed {
				// Typed, its Enter left out (the screen was not its
				// agent's prompt as the Enter was due): the session holds
				// its turn for a person, and the prompt counts as given.
				err = nil
			}
			pending = errors.Is(err, session.ErrSubmitPending)
			if err == nil || pending {
				break
			}
			if errors.Is(err, session.ErrSessionEnded) || endsSoon(local) {
				e.endedEarly(r, m, local, "before its prompt was typed")
				return nil
			}
			return fmt.Errorf("typing its prompt: %w", err)
		}
		if boxAsked {
			// Typed: the box no longer holds the line, and its ask goes
			// before the member reads as running.
			local.EndBoxAsk()
			boxAsked = false
		}
		e.mu.Lock()
		m.state.Unrecognised, m.state.BoxHeld = false, false
		switch {
		case pending:
			// Accepted: entered as the program reads, and marked
			// prompted then (BeforeEnter), never before: a done before
			// its Enter starts nothing.
			r.note(session.ActivityStatus, "%s's prompt waits for %s to take its input: it is entered once it has", name, name)
		case res.TextBefore:
			// Typed after text that stood in the member's prompt box (its
			// first Enter left out, or its confirming one): never entered
			// with it, and never typed again.
			m.markPrompted()
			m.state.TextBefore = true
			leftOut = true
			r.note(session.ActivityError, "%s", TextBeforeWords(name))
		case !res.Entered && res.NotAtPrompt:
			// The screen was not the agent's prompt as the Enter was due:
			// the prompt waits in the agent's input, and is never typed
			// again.
			m.markPrompted()
			leftOut = true
			r.note(session.ActivityError, "typed %s's prompt without its Enter: %s's screen was not its prompt when the Enter was due; press Enter in its terminal", name, name)
		case !res.Entered:
			// A question came up during the pause: the prompt waits in the
			// agent's input, and is never typed again.
			m.markPrompted()
			leftOut = true
			r.note(session.ActivityError, "typed %s's prompt without its Enter: %s waits on a question; answer it, then press Enter in its terminal", name, name)
		case res.Reentered:
			r.note(session.ActivityStatus, "pressed Enter again for %s: it did not report taking its prompt within %v", name, session.ConfirmWait)
			if res.Unconfirmed {
				// Still no word that it took the prompt: said once, nothing
				// typed again, and the member reads as waiting on a person
				// until its agent reports a turn (OnActivity).
				m.state.Unconfirmed = local.Info().ID
				r.note(session.ActivityError, "typed %s's prompt, and its agent did not report taking it: check its terminal, and type the prompt there if its input is empty", name)
			}
		}
		e.mu.Unlock()
	}
	e.mu.Lock()
	if !pending {
		m.markPrompted()
	}
	m.state.Status = MemberRunning
	switch {
	case pending, leftOut:
		r.touch()
	case hasPrompt:
		r.note(session.ActivityStatus, "typed %s's prompt", name)
	default:
		r.touch()
	}
	e.mu.Unlock()
	m.poke() // the handoffs waiting for its prompt may go
	return nil
}

// markPrompted marks m prompted, now, unless it is already. The caller holds
// e.mu.
func (m *member) markPrompted() {
	if !m.prompted {
		m.prompted, m.promptedAt = true, time.Now().UTC()
	}
}

// endsSoon reports whether l ends within a second: a write that failed as
// its process exited, before the session saw it end.
func endsSoon(l *session.Local) bool {
	select {
	case <-l.Ended():
		return true
	case <-time.After(time.Second):
		return false
	}
}

// endedEarly ends m, whose process ended before its start was done: before
// its prompt was typed, or, resumed, before it was ready again (why).
func (e *Engine) endedEarly(r *run, m *member, local *session.Local, why string) {
	info := local.Info()
	how := string(info.Status)
	if info.ExitCode != nil {
		how = fmt.Sprintf("%s (exit %d)", info.Status, *info.ExitCode)
	}
	ended := info.EndedAt
	if ended == nil {
		t := time.Now().UTC()
		ended = &t
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	m.state.Status, m.state.Ended = MemberEnded, ended
	m.state.Err = how + " " + why
	r.note(session.ActivityStatus, "%s ended %s: %s", m.def.Name, why, how)
}

// settle makes a resumed member, starting since its session was made,
// running once that session is ready for a prompt (await: a trust question
// holding it is noted, as at a start), or after readyCap, noted: its agent
// takes a while to show its prompt, and a handoff typed into it meanwhile
// (deliver holds one for a member not running) would be lost in its
// startup. A session that ends first ends the member, as at a start; a run
// stopped meanwhile leaves it to the stop. It ends the start and wakes the
// member's deliveries.
func (e *Engine) settle(r *run, m *member, local *session.Local) {
	defer r.starts.Done()
	name := m.def.Name
	lines := e.heldLines(r, name, local, "its handoffs wait")
	err := e.await(lines.ctx(r.ctx), local, lines.held)
	// stopped ends a member whose run stopped while it waited: the stop ends
	// its session, and the member ends here, so that nothing of a
	// completed stop is left starting (which a resume refuses and eviction
	// waits for). A stop is no failure: no line is written.
	stopped := func() {
		now := time.Now().UTC()
		e.mu.Lock()
		if m.state.Status == MemberStarting && m.state.SessionID == local.Info().ID {
			m.state.Status, m.state.Ended = MemberEnded, &now
			r.touch()
		}
		e.mu.Unlock()
	}
	switch {
	case errors.Is(err, session.ErrSessionEnded):
		e.endedEarly(r, m, local, "before it was ready again")
		return
	case err != nil && !errors.Is(err, errNotReady):
		stopped()
		return
	}
	// A member of a Chat run resumed on its conversation moves to its chat
	// on that conversation at its prompt (design 9's move).
	switch merr := e.resumedToChat(r.ctx, r, m, local, lines); {
	case errors.Is(merr, errMemberEnded):
		return
	case merr != nil && r.ctx.Err() != nil:
		// The run stopped while the member waited for its move, or during
		// it: it ends stopped, with no error line.
		stopped()
		return
	case merr != nil:
		e.mu.Lock()
		r.note(session.ActivityError, "%s did not move to a chat: %v", name, merr)
		e.mu.Unlock()
		if isClosed(local.Ended()) {
			e.endedEarly(r, m, local, "before it was ready again")
			return
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if m.state.Status != MemberStarting || m.state.SessionID != local.Info().ID {
		return
	}
	m.state.Status = MemberRunning
	if errors.Is(err, errNotReady) {
		r.note(session.ActivityStatus, "%s was not ready after %v: taken as running anyway", name, readyCap)
	}
	r.touch()
	m.poke()
}

// start runs m's start, which the caller has reserved: its worktree and
// session, and returns once the session exists; its prompt is typed on the
// run's context once the session is ready (finish). When the session cannot
// be started, m ends with the reason.
func (e *Engine) start(ctx context.Context, r *run, m *member) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(r.ctx, cancel)()
	local, err := e.launch(ctx, r, m)
	if err == nil {
		go e.finish(r, m, local) // takes over the start
		return nil
	}
	r.starts.Done()
	if r.ctx.Err() != nil {
		err = ErrRunStopped
	}
	e.fail(r, m, err)
	return fmt.Errorf("member %s: %w", quote(m.def.Name), err)
}

// finish types m's prompt once its session is ready, on the run's context,
// and ends m's start. When that fails m ends alone, with the reason, and then
// its session is stopped: a session seen ended has its member's reason.
func (e *Engine) finish(r *run, m *member, local *session.Local) {
	defer r.starts.Done()
	if err := e.prompt(r.ctx, r, m, local); err != nil {
		if r.ctx.Err() != nil {
			err = ErrRunStopped
		}
		e.fail(r, m, err)
		stopLocal(local)
	}
}

// fail ends m, which could not start.
func (e *Engine) fail(r *run, m *member, err error) {
	now := time.Now().UTC()
	e.mu.Lock()
	defer e.mu.Unlock()
	m.state.Status, m.state.Ended = MemberEnded, &now
	m.state.Err = session.CleanMessage(err.Error())
	r.note(session.ActivityError, "%s could not start: %v", m.def.Name, err)
}

// stopLocal stops a session a failed start leaves behind.
func stopLocal(l *session.Local) {
	ctx, cancel := context.WithTimeout(context.Background(), stopTimeout)
	defer cancel()
	_ = l.Stop(ctx)
}

// OnActivity takes the activity of every session, as the server's activity
// fan-out hands it with, for an attention entry, the state it records and
// that state's attention kind. The
// entry of a session that is no member of a run costs no lock. An entry of a
// member's session wakes the handoffs waiting for that member. The first done
// a running member reports starts the pending members that start after it; a
// done whose entry is stamped no later than its prompt was typed does not
// count, however late it arrives: the session stamps an attention entry as
// the state changes, so that done is the idle state the prompt answered. A handoff a member reports
// goes to the member it names (handoff). It never waits: a start, and the
// typing of a handoff, run on goroutines of their own.
func (e *Engine) OnActivity(sessionID string, entry session.ActivityEntry, state session.AttentionState, kind string) {
	v, ok := e.bySession.Load(sessionID)
	if !ok {
		return
	}
	sm := v.(sessionMember)
	r, m := sm.r, sm.m
	m.poke()
	if entry.Type == session.ActivityToolDenied {
		e.refusedCall(sessionID, sm, entry.Tool)
		return
	}
	isHandoff := entry.Type == session.ActivityHandoff
	if entry.Type == session.ActivityAttention && state == session.AttentionNeedsInput && kind == session.KindPermission {
		// A chat's permission question (design 11): the run's log says
		// where it is answered.
		e.notePermission(r, m, sessionID, entry.Message)
	}
	kept := false
	if !isHandoff && entry.Type == session.ActivityAttention && (state == session.AttentionWorking || state == session.AttentionDone) {
		// A turn of its agent's own: a done is not taken while its chat's
		// prompt's watch stands (promptwatch.go), which counts that
		// prompt's own turn alone; a prompt it did not report taking
		// (MemberState.Unconfirmed) no longer holds the member.
		e.mu.Lock()
		kept = state == session.AttentionDone && m.watchedDone(sessionID)
		if m.state.Unconfirmed == sessionID {
			m.state.Unconfirmed = ""
		}
		e.mu.Unlock()
	}
	if !isHandoff && entry.Type == session.ActivityAttention && state == session.AttentionWorking && sm.a != nil {
		// Its agent works again: an attempt that waits on a decision is
		// not given up until its next done (decisions_wait.go: park).
		e.mu.Lock()
		sm.a.turnEnded = false
		e.mu.Unlock()
	}
	if sm.a != nil && (entry.Type == session.ActivityAttention || entry.Type == session.ActivityInput) {
		e.noteRest(r, sm.a) // a done under a question changes nothing shown
		e.noteAsks(r, sm.a, entry, state)
		// A blocker the attempt reported is cleared once it works on, or
		// once a person has dealt with its question, which not every agent
		// reports to work on (checkpoints.go). Its done alone clears
		// nothing: it ended its turn to wait for the person (#1340).
		if b, how := e.blockerOver(sm.a, entry.Type == session.ActivityAttention && state == session.AttentionWorking); b != nil {
			go e.unblock(r, sm.a, b, how)
		}
	}
	if kept || !isHandoff && (entry.Type != session.ActivityAttention || state != session.AttentionDone) {
		// A done its prompt's watch kept is taken once the prompt is.
		return
	}
	e.mu.Lock()
	if e.runs[r.id] != r { // forgotten meanwhile
		e.mu.Unlock()
		return
	}
	if r.managed {
		// A done starts no one and finishes nothing; a handoff is noted,
		// never typed: a managed run passes work by results (task.go).
		e.managedActivity(r, sm, entry, isHandoff, kind)
		e.mu.Unlock()
		return
	}
	var next []*member
	if isHandoff {
		e.handoff(r, m, entry)
	} else if kind != session.KindInterrupted {
		// A turn a person stopped (a chat's interrupt) is no turn done:
		// it starts no one.
		next = r.startAfter(m, entry.At)
	}
	e.mu.Unlock()
	e.startMembers(r, next)
}

// startAfter reserves the start of the pending members that start after
// done, which reports done in an entry stamped at, when done has had its
// prompt before at and has not ended, and returns them. The caller holds e.mu
// and starts them.
func (r *run) startAfter(done *member, at time.Time) []*member {
	if !done.prompted || !at.After(done.promptedAt) {
		return nil
	}
	return r.startAfterPrompted(done)
}

// startAfterPrompted is startAfter for a done known to come after done's
// prompt (a done its prompt's watch kept, promptwatch.go). The caller holds
// e.mu.
func (r *run) startAfterPrompted(done *member) []*member {
	if done.state.Status == MemberEnded {
		return nil
	}
	var next []*member
	var names []string
	for _, m := range r.members {
		if m.def.Start.When == StartAfter && m.def.Start.Member == done.def.Name && r.reserve(m) {
			next = append(next, m)
			names = append(names, m.def.Name)
		}
	}
	if len(next) > 0 {
		r.note(session.ActivityStatus, "%s is done: starting %s", done.def.Name, strings.Join(names, ", "))
	}
	return next
}

// StartMember starts a pending member of a run by hand, whatever its start
// condition, and returns once its session exists or could not be started;
// its prompt is typed once the session is ready. None starts before the run
// has begun (ErrNoRoom).
func (e *Engine) StartMember(ctx context.Context, runID, name string) error {
	e.mu.Lock()
	r, ok := e.runs[runID]
	if !ok {
		e.mu.Unlock()
		return ErrRunNotFound
	}
	if r.managed {
		e.mu.Unlock()
		return ErrManaged
	}
	m := r.member(name)
	var err error
	switch {
	case m == nil:
		err = ErrMemberNotFound
	case r.stopping:
		err = ErrRunStopped
	case !r.begun:
		err = fmt.Errorf("%w: %s", ErrNoRoom, cmp.Or(r.waits, "it is looked at now"))
	case !r.reserve(m):
		err = ErrMemberStarted
	}
	e.mu.Unlock()
	if err != nil {
		return err
	}
	return e.start(ctx, r, m)
}

// AddMember adds m to a run, held to the rules of a crew: a valid member, a
// name no member has, a prompt that fits a session with the run's goal in it,
// an after condition naming a member of the run, at most 12 members
// (ErrInvalid). A member that starts immediately starts, and
// AddMember returns once its session exists or could not be started (the
// member stays in the run, ended, its name taken); one that starts after
// another waits for that one's next done, and one added before the run has
// begun starts with it.
func (e *Engine) AddMember(ctx context.Context, runID string, m Member) error {
	if err := m.Validate(); err != nil {
		return err
	}
	e.mu.Lock()
	r, ok := e.runs[runID]
	if !ok {
		e.mu.Unlock()
		return ErrRunNotFound
	}
	if r.managed {
		e.mu.Unlock()
		return ErrManaged
	}
	if r.class == ClassBrakeman {
		e.mu.Unlock()
		return ErrBrakemanRun
	}
	if err := r.admit(m); err != nil {
		e.mu.Unlock()
		return err
	}
	nm := newMember(m)
	r.members = append(r.members, nm)
	r.note(session.ActivityStatus, "%s joined the run", m.Name)
	start := m.Start.When == StartImmediately && r.reserve(nm)
	e.mu.Unlock()
	if !start {
		return nil
	}
	return e.start(ctx, r, nm)
}

// admit checks that m can join r. The caller holds e.mu.
func (r *run) admit(m Member) error {
	switch {
	case r.stopping:
		return ErrRunStopped
	case len(r.members) >= maxMembers:
		return invalidf("too many members (at most %d)", maxMembers)
	case r.member(m.Name) != nil:
		return invalidf("member %s: the name is used twice", quote(m.Name))
	case r.person(m.Name):
		// checkPeople's rule, kept for a member added by hand: a run whose
		// member took a person's name could not be resumed (ResumeRun
		// checks the crew again, its people with it).
		return invalidf("member %s: the name is a person's; a person is never a member, so the two names differ", quote(m.Name))
	}
	if err := m.checkTypedPrompt(r.goal); err != nil {
		return err
	}
	if m.Start.When == StartTask {
		// A member started by its tasks belongs to a managed run, which
		// takes no member by hand (ErrManaged, before admit).
		return invalidf("member %s: start.when %q is only for a crew with tasks", quote(m.Name), StartTask)
	}
	switch {
	case m.Start.When != StartAfter:
		return nil
	case m.Start.Member == m.Name:
		return invalidf("member %s: cannot start after itself", quote(m.Name))
	case r.member(m.Start.Member) == nil:
		return invalidf("member %s: starts after %s, which is not a member of this run", quote(m.Name), quote(m.Start.Member))
	}
	return nil
}

// Stop stops a run: no member starts any more, the starts in flight end,
// every member's session is stopped and, beside them in the same wait,
// every service of a managed run's live trees (SIGTERM to its group,
// SIGKILL after the grace or once ctx ends), one being started among them
// once the executor hands it over, the handoffs waiting are
// dropped and the run is marked stopped. The worktrees stay. Stopping a
// stopped run again changes nothing.
//
// A managed run finished by its outcome (every task terminal: succeeded,
// failed or cancelled) has ended already: its Stop ends what still runs of
// it (stopFinished) and records no stop, so the run keeps its state and
// its outcome, in the engine and in the ledger. The look and the claim are
// one step under the engine's lock, as StopIfRunning's are: a stop claimed
// before the outcome is set stops the run.
//
// A continuation whose first transaction has not committed is no run yet
// for anyone else: its Stop is refused as of no such run, and the
// continuation is then never made (unmake).
func (e *Engine) Stop(ctx context.Context, runID string) error {
	e.mu.Lock()
	r, ok := e.runs[runID]
	e.mu.Unlock()
	if !ok || e.unmake(r) {
		return ErrRunNotFound
	}
	for {
		e.mu.Lock()
		if done := r.ending; done != nil {
			// Another Stop is ending the finished run: this one waits for
			// its mark to go, then ends the run itself by the path it is on
			// then, on its own context, and says what it saw done (a
			// session the other could not stop is tried again).
			e.mu.Unlock()
			if f := e.stopJoined; f != nil {
				f(r.id)
			}
			select {
			case <-done:
			case <-ctx.Done():
				return ctx.Err()
			}
			continue
		}
		if r.managed && r.outcome != "" && !r.stopping && r.stoppedAt == nil {
			return e.stopFinished(ctx, r)
		}
		// Claimed here: an outcome set after this is the stop's.
		r.stopping = true
		e.mu.Unlock()
		return e.stop(ctx, r)
	}
}

// outcomeCommitted reports whether r's outcome is the one its last
// committed row has: no transaction carrying it is under way, failed or
// to come. The caller holds e.mu.
func (r *run) outcomeCommitted() bool { return r.outcome == r.ledgerOutcome && !r.committing }

// stopFinished is Stop of r, a managed run with an outcome: nothing of
// it starts from now (r.ending) until the stop has waited for its starts.
// What still runs of it ends at once, as a stop ends it: its previews
// (their reason the run's stop), the services of its trees and its
// previews', and the sessions whose agents have not ended their turn. An outcome
// whose transaction has not committed is then decided first, under the
// run's transaction lock, before anything is waited for: put back, or
// still uncommitted, the run is stopped as any running run is (its context
// cancelled, then its starts waited for, the stop recorded). Committed,
// the stop waits for its starts (a generation of prerequisites the finish
// ended) and its trees being ended; its context is not cancelled and
// nothing of a stop is recorded: it stays finished with its outcome, and a
// command that reopens it, once the stop returned, starts its next attempt
// as on any finished run. The caller holds e.mu, which stopFinished lets
// go.
func (e *Engine) stopFinished(ctx context.Context, r *run) error {
	done := make(chan struct{})
	r.ending = done
	committed := r.outcomeCommitted()
	e.endPreviews(r, whyRunStopped)
	ids, svcs := r.sessionIDs(), e.stopRunServices(r)
	e.mu.Unlock()
	errs := e.stopSessions(ctx, ids, svcs)
	if !committed {
		r.txMu.Lock()
		e.mu.Lock()
		if !(r.outcome != "" && r.outcomeCommitted() && !r.stopping && r.stoppedAt == nil) {
			// Put back: the stop claims the run as any running run's does,
			// and its own context is the caller's, unspent.
			r.stopping, r.ending = true, nil
			close(done)
			e.mu.Unlock()
			r.txMu.Unlock()
			return errors.Join(append(errs, e.stop(ctx, r))...)
		}
		e.mu.Unlock()
		r.txMu.Unlock()
	}
	if f := e.finishedWaiting; f != nil {
		f(r.id)
	}
	// The starts are waited for on a goroutine that lets the mark go once
	// its Wait has returned, whatever ctx says: no start is counted (Add)
	// while a Wait of r.starts may still be waiting.
	waited := make(chan struct{})
	go func() {
		r.starts.Wait()
		e.mu.Lock()
		if r.ending == done {
			r.ending = nil
		}
		e.mu.Unlock()
		close(done)
		close(waited)
	}()
	select {
	case <-waited:
	case <-ctx.Done():
	}
	e.waitTrees(ctx, r)
	return errors.Join(errs...)
}

// holdsStarts reports whether nothing of r starts now: it is being
// stopped, or a Stop ends what runs of it, finished (r.ending). The caller
// holds e.mu.
func (r *run) holdsStarts() bool { return r.stopping || r.ending != nil }

// endingRefusal refuses a command that would start an attempt (Retry,
// Accept anyway, Check again, Request changes) while a Stop ends what runs
// of the finished run, as a run being stopped refuses it. The caller holds
// e.mu.
func (r *run) endingRefusal(intent string) error {
	if r.ending != nil && startsAttempts[intent] {
		return ErrRunStopped
	}
	return nil
}

// sessionIDs is the session of each of r's members that has one. The
// caller holds e.mu.
func (r *run) sessionIDs() []string {
	var ids []string
	for _, m := range r.members {
		if m.state.SessionID != "" {
			ids = append(ids, m.state.SessionID)
		}
	}
	return ids
}

// stopRunServices marks the services of r's live trees stopping, its
// previews' beside the attempts' (preview.go), and returns them to stop.
// The caller holds e.mu.
func (e *Engine) stopRunServices(r *run) []*treeService {
	svcs := r.stopServices()
	for _, p := range e.previews {
		if p.r == r && p.t != nil {
			svcs = p.t.stopServices(svcs)
		}
	}
	return svcs
}

// stopSessions stops the sessions ids the registry holds and the services
// svcs, all in one wait, and returns each session's error. The caller
// holds no lock.
func (e *Engine) stopSessions(ctx context.Context, ids []string, svcs []*treeService) []error {
	errs := make([]error, len(ids))
	var wg sync.WaitGroup
	for i, id := range ids {
		l, ok := e.lookup(id)
		if !ok {
			continue
		}
		stop := l.Stop
		if f := e.stopSession; f != nil {
			stop = func(ctx context.Context) error { return f(ctx, l) }
		}
		wg.Go(func() { errs[i] = stop(ctx) })
	}
	for _, ts := range svcs {
		wg.Go(func() { e.stopService(ctx, ts) })
	}
	wg.Wait()
	return errs
}

// unmake reports whether r is a continuation whose first transaction has
// not committed, and marks such a one discarded: its first transaction,
// when it comes, is refused (commit) and the continuation is refused as
// stopped (ContinueRunWith), nothing of it written. Under r.txMu, so a
// first transaction under way commits or fails first: one that committed
// leaves a run that is stopped as any other. The caller holds neither
// lock.
//
// A continuation already committed is told by e.mu alone (created is
// never unset), before r.txMu: its Stop sets stopping, cancels the run's
// context and stops its sessions before it waits for any transaction of
// the run, as an original run's does, so a transaction the ledger holds up
// does not hold up the stop of the work under way (#623, review round 3).
func (e *Engine) unmake(r *run) bool {
	if !r.continuation {
		return false
	}
	e.mu.Lock()
	made := r.created
	e.mu.Unlock()
	if made {
		return false
	}
	r.txMu.Lock()
	defer r.txMu.Unlock()
	e.mu.Lock()
	defer e.mu.Unlock()
	if r.created {
		return false
	}
	r.discarded, r.stopping = true, true
	return true
}

func (e *Engine) stop(ctx context.Context, r *run) error {
	e.mu.Lock()
	r.stopping = true
	// Its previews' ends begin first (preview.go: endNow), whatever the
	// ledger answers, before anything of the stop can fail a step of
	// theirs: each records the run's stop, and is waited for with the trees.
	e.endPreviews(r, whyRunStopped)
	e.mu.Unlock()
	if f := e.cmpMeasure.stopping; f != nil {
		f(r.id)
	}
	r.cancel()
	waitFor(ctx, &r.starts)
	e.mu.Lock()
	ids := r.sessionIDs()
	// The services of the live trees end with the sessions, before the
	// stop is recorded: the trees' ends follow its commit, and a stop the
	// ledger refuses hands no tree over (steps.go: stopServices).
	svcs := e.stopRunServices(r)
	e.mu.Unlock()
	errs := e.stopSessions(ctx, ids, svcs)
	// The handoffs left are dropped; one being typed ends with its session.
	waitFor(ctx, &r.deliveries)
	// A managed run's checks, and its prerequisites (r.starts), end with
	// the context the stop cancelled.
	waitFor(ctx, &r.checks)
	e.mu.Lock()
	if r.stoppedAt == nil {
		now := time.Now().UTC()
		r.stoppedAt = &now
		r.note(session.ActivityStatus, "%s", cmp.Or(r.stopNote, "stopped"))
		if r.managed {
			// Told once recordStop commits it (noteEnd waits for that).
			r.endPending = true
		}
	}
	// A stop cut short by its context may have left a start or a delivery
	// going: such a run is not reopened.
	r.stopDone = ctx.Err() == nil
	e.mu.Unlock()
	if r.managed {
		// The stop's end is reported once its record is committed; one
		// the ledger refused is the stop's error, the run stopped all the
		// same. The trees of the attempts it closed end after it, which
		// the stop waits for as long as its context lasts.
		if err := e.recordStop(r); err != nil {
			errs = append(errs, fmt.Errorf("the ledger could not record the stop: %w", err))
			// A stop that was the run's first transaction and found the
			// id another run's: the run goes, whoever launched it.
			e.dropForeign(r)
		}
		e.waitTrees(ctx, r)
		return errors.Join(errs...)
	}
	e.noteEnd(r.id)
	return errors.Join(errs...)
}

// waitFor waits for wg, the starts or the deliveries in flight, or for ctx.
func waitFor(ctx context.Context, wg *sync.WaitGroup) {
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// abort stops r, which failed to launch, and forgets it. Its worktrees stay.
func (e *Engine) abort(r *run) {
	ctx, cancel := context.WithTimeout(context.Background(), stopTimeout)
	defer cancel()
	_ = e.stop(ctx, r)
	e.endMu.Lock()
	e.mu.Lock()
	e.journalForgotten(r)
	e.forget(r)
	e.mu.Unlock()
	e.endMu.Unlock()
}

// discard forgets r, a continuation whose first transaction did not
// commit (refused, its id another run's, or failed), as if it had never
// been made: nothing of it is written, neither the stop abort would record
// (a stopped run naming the source as the one it continues) nor its record
// (journalForgotten), so the ledger holds no run continuing the source,
// no command of a repair it carried, and the source is as it was. Nothing
// of it started: its tasks are dispatched, its prerequisites run and its
// trees made only once that transaction commits, and nothing else wrote
// it meanwhile (run.continuation): a Stop of it was refused. Marked
// discarded, it writes nothing from now on (commit). The caller holds no
// lock.
func (e *Engine) discard(r *run) {
	e.endMu.Lock()
	e.mu.Lock()
	r.discarded, r.stopping = true, true
	r.pendingEvents, r.pendingMore, r.pendingLast, r.pendingDone = nil, nil, nil, nil
	e.forget(r)
	e.mu.Unlock()
	e.endMu.Unlock()
}

// unrecorded reports whether r is a managed run the ledger has no row of
// as its own: its first transaction not committed yet, or refused. Until
// it commits, the run takes no change but one that may be its first
// (transactFirst) and no record of it is written as it goes (Journal):
// its id may be another run's. The caller holds e.mu.
func (r *run) unrecorded() bool { return r.managed && !r.created }

// dropForeign forgets r when the ledger refused its first row as another
// run's (foreign), at once: Get no longer shows it, a continuation of the
// run whose id it is is not held up by it, and nothing of it is recorded or
// told as forgotten (forget). Nothing for any other run; a run forgotten
// already is not forgotten again. The caller holds neither lock.
func (e *Engine) dropForeign(r *run) {
	e.endMu.Lock()
	defer e.endMu.Unlock()
	e.mu.Lock()
	defer e.mu.Unlock()
	if r.foreign {
		e.forget(r)
	}
}

// evict forgets the oldest runs of class with nothing running until there
// is room for one more of it: each class is bounded on its own (runsCap),
// so a day of Brakeman turns never forgets a person's run. A run with a
// member starting or a live session stays, and so does one being launched,
// so the engine may hold more than its cap while they run. The caller
// holds e.mu.
func (e *Engine) evict(class string) {
	of := func(r *run) bool { return r.class == class }
	for {
		n := 0
		for _, r := range e.order {
			if of(r) {
				n++
			}
		}
		if n < runsCap(class) {
			return
		}
		// A run being resumed stays until its continuation names it
		// (resumedBy), or it would be forgotten with its record unmarked.
		i := slices.IndexFunc(e.order, func(r *run) bool { return of(r) && !r.launching && !r.resuming && e.idle(r) })
		if i < 0 {
			return
		}
		e.journalForgotten(e.order[i])
		e.forget(e.order[i])
	}
}

// idle reports whether nothing runs in r. The caller holds e.mu; it reads the
// sessions, which never call into the engine while they hold their locks.
func (e *Engine) idle(r *run) bool {
	if r.managed && (r.stoppedAt == nil && r.outcome == "" || r.endPending || r.dirty() || r.prereqs > 0 || r.trees.n > 0 || r.previews > 0) {
		// A managed run goes on between sessions: an attempt in its
		// setup, a result being verified. Nothing runs in it once it is
		// stopped or every task is terminal, and that is committed: a
		// change the ledger has not taken yet is kept for the commit
		// that carries it. A generation of its prerequisites in flight,
		// or a tree being ended, holds it too: forgotten, their last
		// commits would race the ledger with nobody to wait for them. A
		// preview of a candidate of it holds it from its open to its end
		// (preview.go): forgotten, its teardown would end its services.
		return false
	}
	if r.waiting() != "" {
		return false // it begins once there is room (room.go)
	}
	for _, m := range r.members {
		if m.state.Status == MemberStarting {
			return false
		}
		if m.state.SessionID == "" {
			continue
		}
		if l, ok := e.lookup(m.state.SessionID); ok && !l.Info().Status.Ended() {
			return false
		}
	}
	return true
}

// ForgetForTest drops a run as evict would, so a test sees the engine
// without it (its record stays).
func (e *Engine) ForgetForTest(runID string) {
	e.endMu.Lock()
	defer e.endMu.Unlock()
	e.mu.Lock()
	defer e.mu.Unlock()
	if r, ok := e.runs[runID]; ok {
		e.journalForgotten(r)
		e.forget(r)
	}
}

// journalForgotten writes r's record once more as it is forgotten (evict,
// abort, ForgetForTest), through the records RecordEnds wired: a resume's
// mark on it (resumedBy) made since the journal last wrote it is not lost
// with the run. The snapshot, with the chat (the record is the whole of
// it), takes its place among the saves here, before the run is gone: a
// resume from the record waits for it (WaitRecorded) before marking the
// record, so the mark is never written over by it. The caller holds endMu
// and e.mu, as the forget sites do.
func (e *Engine) journalForgotten(r *run) {
	if e.journal == nil || r.foreign {
		return
	}
	snap := r.snapshot(false, true)
	e.refresh(&snap)
	e.journal(snap)
}

// forget drops r and the index of its sessions, and tells OnForget; a run
// the engine holds no more (dropped already) is left as it is. A run whose
// first row the ledger refused as another's (foreign) is not told as
// forgotten: its id, links and record are that other run's. The browsers,
// told of it as it launched (touch), are told the id changed once it is
// gone, and read it again. The caller holds e.mu.
func (e *Engine) forget(r *run) {
	if e.runs[r.id] != r {
		return
	}
	delete(e.runs, r.id)
	e.meter.drop(r.id)
	e.held.Delete(r.id)
	e.order = slices.DeleteFunc(e.order, func(o *run) bool { return o == r })
	for _, m := range r.members {
		if m.state.SessionID != "" {
			e.bySession.Delete(m.state.SessionID)
		}
	}
	// A managed run's earlier attempts had sessions of their own.
	for _, t := range r.tasks {
		for _, a := range t.attempts {
			if a.sessionID != "" {
				e.bySession.Delete(a.sessionID)
			}
		}
	}
	r.cancel()
	if r.teardownCancel != nil {
		r.teardownCancel()
	}
	if r.foreign {
		r.touch()
		return
	}
	if e.OnForget != nil {
		e.OnForget(r.snapshot(false, false))
	}
}

// holds reports whether the engine holds the run with the given ID, without
// its lock (held): the records ask as they prune (Records.prune), on the
// goroutine that saves a record, which may be the one forgetting a run under
// the engine's lock (journalForgotten), so the answer must not wait for it.
func (e *Engine) holds(runID string) bool {
	_, ok := e.held.Load(runID)
	return ok
}

// IfKept runs f while the engine keeps the run with the given ID, under the
// engine's lock, and reports whether it ran. A run is forgotten under that
// lock too (OnForget), so what f makes for the run, such as a link, cannot
// outlive a forgotten run unseen. f must not call the engine or wait.
func (e *Engine) IfKept(runID string, f func()) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, ok := e.runs[runID]; !ok {
		return false
	}
	f()
	return true
}

// Note adds an entry of type typ with msg to the log of the run with the
// given ID, cleaned and bounded as the run's own entries; a run the engine
// does not have takes none.
func (e *Engine) Note(runID, typ, msg string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if r, ok := e.runs[runID]; ok {
		r.note(typ, "%s", msg)
	}
}

// MemberOf reports the run and the member a session belongs to.
func (e *Engine) MemberOf(sessionID string) (runID, member string, ok bool) {
	v, ok := e.bySession.Load(sessionID)
	if !ok {
		return "", "", false
	}
	sm := v.(sessionMember)
	return sm.r.id, sm.m.def.Name, true
}

// Get returns the run with the given ID.
func (e *Engine) Get(runID string) (Run, bool) {
	e.mu.Lock()
	r, ok := e.runs[runID]
	var out Run
	if ok {
		out = r.snapshot(false, true)
		e.withCommands(r, &out)
	}
	e.mu.Unlock()
	if !ok {
		return Run{}, false
	}
	e.refresh(&out)
	return out, true
}

// Settled reports a run the engine holds, at the revision of its last
// commit, and whether its state is the one the ledger holds at that
// revision: no change of it waits for a commit or is in one (a commit
// changes the run before its transaction and moves the revision after).
// ok is false for a run the engine does not hold.
func (e *Engine) Settled(runID string) (revision int64, settled, ok bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	r, ok := e.runs[runID]
	if !ok {
		return 0, false, false
	}
	return r.revision, !r.dirty(), true
}

// List returns every run, the newest first.
func (e *Engine) List() []Run {
	e.mu.Lock()
	out := make([]Run, 0, len(e.order))
	for i := len(e.order) - 1; i >= 0; i-- {
		out = append(out, e.order[i].snapshot(false, false))
		e.withCommands(e.order[i], &out[len(out)-1])
	}
	e.mu.Unlock()
	for i := range out {
		e.refresh(&out[i])
	}
	return out
}

// GetWithDiffs is Get with the diff of every member that has a worktree: the
// lines its worktree adds and removes since it began (DiffStat), read again,
// at most diffReaders at once, once what was read is diffTTL old. A read that
// fails keeps the diff read before; one that ctx cuts short is not waited
// out: the next call reads again.
func (e *Engine) GetWithDiffs(ctx context.Context, runID string) (Run, bool) {
	type read struct {
		m              *member
		worktree, base string
		prevAt         time.Time
	}
	e.mu.Lock()
	r, ok := e.runs[runID]
	if !ok {
		e.mu.Unlock()
		return Run{}, false
	}
	now := e.now()
	var reads []read
	for _, m := range r.members {
		if m.base != "" && (m.diffAt.IsZero() || now.Sub(m.diffAt) >= diffTTL) {
			reads = append(reads, read{m, m.state.Worktree, m.base, m.diffAt})
			m.diffAt = now // one reader at a time
		}
	}
	e.mu.Unlock()
	// A read that fails keeps what was read before; one that its request cut
	// short leaves the next request to read again.
	var wg sync.WaitGroup
	slots := make(chan struct{}, diffReaders)
	for _, rd := range reads {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			added, removed, err := DiffStat(ctx, rd.worktree, rd.base)
			e.mu.Lock()
			defer e.mu.Unlock()
			switch {
			case err == nil:
				rd.m.diff = &Diff{Added: added, Removed: removed}
			case ctx.Err() != nil && rd.m.diffAt.Equal(now):
				rd.m.diffAt = rd.prevAt
			}
		}()
	}
	wg.Wait()
	e.mu.Lock()
	out := r.snapshot(true, true)
	e.withCommands(r, &out)
	e.mu.Unlock()
	e.refresh(&out)
	return out, true
}

// snapshot copies r, with the members' diffs when withDiffs and the run's
// chat when withChat. The caller holds e.mu.
func (r *run) snapshot(withDiffs, withChat bool) Run {
	out := Run{ID: r.id, CrewID: r.crewID, Name: r.name, Label: r.label, Goal: r.goal, Cwd: r.cwd, Isolation: r.isolation, Yolo: r.yolo,
		Class: r.class, Request: r.request,
		StartedAt: r.startedAt, StoppedAt: r.stoppedAt, Members: make([]MemberState, 0, len(r.members)),
		ResumedFrom: r.resumedFrom, ResumedBy: r.resumedBy, Waits: r.waiting(), Took: r.meter.took(r.id),
		Log: append([]session.ActivityEntry{}, r.log...), People: Crew{People: r.people}.clone().People}
	for _, m := range r.members {
		st := m.state
		st.Diff = nil
		if withDiffs && m.diff != nil {
			d := *m.diff
			st.Diff = &d
		}
		st.Prompt, st.Args, st.Base = m.def.Prompt, slices.Clone(m.def.Args), m.base
		out.Members = append(out.Members, st)
	}
	if r.managed {
		out.Managed = &Managed{Revision: r.revision}
		out.Paused, out.PausedWhy = r.paused, r.pausedWhy
		out.Outcome = r.outcome
		if !r.finishedAt.IsZero() {
			at := r.finishedAt
			out.FinishedAt = &at
		}
		out.Tasks = r.taskStates()
		out.Manifest = r.manifestState()
		out.Cleaning = r.trees.n
		out.Ticket = r.pkg.ticket()
		out.CI = r.ci
		out.Origin = originOfRow(r.origin)
		out.Compare = runCompareOf(r.compare, r.plan)
	}
	if withChat {
		for _, m := range r.chat.History() {
			out.Chat = append(out.Chat, session.ChatToProto(m))
		}
	}
	return out
}

// refresh shows as ended the running members of out whose session has ended
// or is gone from the server, marks the starting and running members whose
// session waits on a prompt, and derives the run's state (runState). A member
// still starting is left to its start, which ends it with the reason. It
// looks the sessions up: the caller does not hold e.mu.
func (e *Engine) refresh(out *Run) {
	for i := range out.Members {
		m := &out.Members[i]
		if m.SessionID == "" || (m.Status != MemberRunning && m.Status != MemberStarting) {
			continue
		}
		l, ok := e.lookup(m.SessionID)
		if !ok {
			if m.Status == MemberRunning {
				m.Status = MemberEnded
			}
			continue
		}
		info := l.Info()
		if info.Status.Ended() {
			if m.Status == MemberRunning {
				m.Status, m.Ended = MemberEnded, info.EndedAt
			}
			continue
		}
		// A question keys typed in the terminal have answered (Answered) is no longer the member's wait (#258).
		// A prompt its agent did not report taking holds it too, until its
		// agent reports a turn (MemberState.Unconfirmed; a report shown
		// now counts, should it have come as the prompt was being given).
		reports := info.Attention.State == session.AttentionWorking || info.Attention.State == session.AttentionDone
		m.NeedsInput = info.Attention.State == session.AttentionNeedsInput && info.Attention.Answered == "" || m.Unconfirmed != "" && m.Unconfirmed == m.SessionID && !reports
	}
	out.State, out.NeedsInput = runState(*out)
}

// runState is a run's state and how many of its members wait on a prompt:
// stopped once stopped; finished when every member has ended and none is
// pending; needs_input while the session of a starting or running member
// waits on a prompt; running otherwise. web/app/utils/runs.ts derives the
// same from the run and the live sessions.
func runState(r Run) (string, int) {
	needs, ended := 0, 0
	for _, m := range r.Members {
		switch {
		case m.Status == MemberEnded:
			ended++
		case m.NeedsInput:
			needs++
		}
	}
	switch {
	case r.StoppedAt != nil:
		return RunStopped, needs
	case r.Managed != nil && r.Outcome != "":
		// A managed run is finished once every task is terminal: what its
		// sessions do then does not keep it running.
		return RunFinished, 0
	case r.Managed == nil && ended == len(r.Members):
		return RunFinished, 0
	case needs > 0:
		return RunNeedsInput, needs
	}
	return RunRunning, 0
}

// heldWords is the run log's words for a question that holds member
// name's session (a startup dialog: the folder's trust, the agent's own
// update; or a question it asks), saying where a person answers it: a
// question the session offers with its choices (att, as the session shows
// it, when it is still that question) with one of them in the run page's
// chat or on the member's session page, where its choices answer it, or in
// its terminal; one that
// mirrors a decision through the decision. Nothing answers it by itself.
// A Brakeman turn's: its terminal.
func heldWords(r *run, name, question string, att session.Attention) string {
	return heldWordsAs(r, name, fmt.Sprintf("%s asks %s", name, quote(question)), question, att)
}

// heldWordsAs is heldWords with what the line says the member asks (asks).
func heldWordsAs(r *run, name, asks, question string, att session.Attention) string {
	if att.Message != question {
		att = session.Attention{}
	}
	switch {
	case att.Decision != "":
		return fmt.Sprintf("%s: answer %s where decisions are answered", asks, att.Decision)
	case len(att.Options) == 0 || att.Answered != "" || r.class == ClassBrakeman:
		return fmt.Sprintf("%s: answer it in %s's terminal", asks, name)
	}
	labels := make([]string, 0, len(att.Options))
	for _, o := range att.Options {
		labels = append(labels, quote(o.Label))
	}
	choice := "its choice " + labels[0]
	if len(labels) > 1 {
		choice = "one of its choices (" + strings.Join(labels, ", ") + ")"
	}
	return fmt.Sprintf("%s: answer it with %s in the run page's chat or on %s's session page, or in its terminal", asks, choice, name)
}

// heldLines writes the run's log line for each question that holds member
// name's prompt (or its handoffs) in one wait: a line for a question the
// wait had not noted (heldWords, then "; " and what waits). The session
// makes a question anew each time it reads the dialog again with other
// words (a screen drawn again after a page attached the terminal), so the
// log is told once per dialog, however many ids its readings make: words
// noted once in the wait are not noted again, and a reading whose words
// are the row the dialog is found by rather than its own
// (session.Local.WordsFromChoice: its first choice, its heading not on the
// screen) is not noted when a reading of the dialog's own words was noted
// in the wait or comes by the wait's next look. Held at that next look
// with only such a reading, the question is noted once without those
// words. Nothing of it changes what the wait waits for.
type heldLines struct {
	e     *Engine
	r     *run
	name  string
	local *session.Local
	waits string
	// noted are the words noted in the wait; cut is the id of a reading
	// from the choice's row held and not noted yet; cutNoted says the
	// line without words was written.
	noted    []string
	cut      string
	cutNoted bool
}

func (e *Engine) heldLines(r *run, name string, local *session.Local, waits string) *heldLines {
	return &heldLines{e: e, r: r, name: name, local: local, waits: waits}
}

// ctx is ctx carrying the wait's look at a question it holds still
// (heldAgain), for the readiness wait to call.
func (h *heldLines) ctx(ctx context.Context) context.Context {
	return context.WithValue(ctx, heldAgainKey{}, h.again)
}

// held is the readiness wait's call for a question it holds anew.
func (h *heldLines) held(question string) {
	att := h.local.Info().Attention // read before e.mu: the session's lock is never taken under it here
	if h.local.WordsFromChoice(question) {
		if len(h.noted) == 0 && !h.cutNoted {
			h.cut = att.ID
		}
		return
	}
	h.cut = ""
	if slices.Contains(h.noted, question) {
		return
	}
	h.noted = append(h.noted, question)
	h.note(heldWords(h.r, h.name, question, att))
}

// again is the readiness wait's call at a later look that holds the same
// question (id, its words question): a reading from the choice's row held
// so, with no reading of the dialog's own words in the wait, is noted
// without its words.
func (h *heldLines) again(id, question string) {
	if h.cut == "" || id != h.cut || len(h.noted) > 0 || h.cutNoted {
		return
	}
	h.cut, h.cutNoted = "", true
	att := h.local.Info().Attention
	h.note(heldWordsAs(h.r, h.name, h.name+" asks a question of its agent's own", question, att))
}

func (h *heldLines) note(words string) {
	h.e.mu.Lock()
	h.r.note(session.ActivityStatus, "%s; %s", words, h.waits)
	h.e.mu.Unlock()
}

// heldAgainKey is the context key of a readiness wait's call at a later
// look that holds the same question (heldLines.again).
type heldAgainKey struct{}

// AwaitReady waits until l is ready for its prompt (readyAt), looking every
// readyPoll: the one rule a crew member's prompt and a launch's first
// message wait on. While a trust question shows it calls held with the
// question, once for each question (a question after it, with another id,
// is held anew), and the wait starts over when it goes: the cap does not
// run meanwhile, so a prompt is never typed into the question.
// After readyCap it returns errNotReady, and the prompt is typed anyway; once
// the session has ended it returns session.ErrSessionEnded.
func AwaitReady(ctx context.Context, l *session.Local, held func(question string)) error {
	return productReady.await(ctx, l, held)
}

// ShortReadyWaitForTest makes AwaitReady wait a short quiet in place of the
// product's one and two seconds, for a package whose tests launch hundreds of
// members and are not about that wait; what makes a session ready (readyAt)
// stays the product's. It is called before any engine runs (a TestMain): the
// bounds are read without a lock.
func ShortReadyWaitForTest() {
	productReady = readyWait{poll: 25 * time.Millisecond, quiet: 250 * time.Millisecond, min: 250 * time.Millisecond}
}

// NoRoomReadForTest has every engine made from now on find no number of this
// machine's, which holds no crew back (room.go), for a package whose tests
// launch crews: what the machine they run on has left is not theirs. It is
// called before any engine is made (a TestMain).
func NoRoomReadForTest() {
	readMachine = func(string) sysres.Numbers { return sysres.Numbers{} }
}

// SetNotReadyForTest makes the engine's readiness wait answer, once gate
// is closed and every time it is asked from then on, that a member is not
// ready by the cap (errNotReady), whatever its screen shows: a test of what
// follows (a Brakeman turn's line never typed anyway) with no clock and no
// output's pace deciding readiness. Until gate is closed the wait holds,
// so the test closes it once the agent's screen is what it means to test
// (its prompt drawn). It is called before the engine launches any run:
// the wait is read without a lock.
func (e *Engine) SetNotReadyForTest(gate <-chan struct{}) {
	e.await = func(ctx context.Context, _ *session.Local, _ func(string)) error {
		select {
		case <-gate:
		case <-ctx.Done():
			return ctx.Err()
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return errNotReady
	}
}

// SetReadyAfterForTest makes the engine's readiness wait answer, once gate
// is closed and every time it is asked from then on, that a member is
// ready: a test of what a member's line meets on a screen the test has
// made what it means to test (keys typed into it) before the line is
// tried. It is called before the engine launches any run: the wait is
// read without a lock.
func (e *Engine) SetReadyAfterForTest(gate <-chan struct{}) {
	e.await = func(ctx context.Context, _ *session.Local, _ func(string)) error {
		select {
		case <-gate:
		case <-ctx.Done():
			return ctx.Err()
		}
		return ctx.Err()
	}
}

// SetBoxClockForTest makes the engine read the quiet spell before a
// member's session asks for its prompt box (boxQuiet) on now's clock in
// place of the wall's: a test that sets it past the last key a person
// typed (session.Local.PersonKeyAt) sees the ask at the next try, with no
// wait. It is called before the engine launches any run: the clock is read
// without a lock.
func (e *Engine) SetBoxClockForTest(now func() time.Time) {
	e.boxNow = now
}

// readyWait is how a readiness wait looks: every poll, and ready once the
// output has been quiet for quiet and min has passed since the wait began.
// The product's is productReady; a test that is not about readiness gives
// its sessions a short one, as the product's bounds are not the test's.
type readyWait struct {
	poll, quiet, min time.Duration
	// ticks, when set, are the wait's polls in place of a ticker: a test
	// hands them one by one (each send returns once the wait has taken
	// it), so that it says when the wait looks.
	ticks <-chan time.Time
	// chatCap, when set, is the bound of the wait for a chat's readiness
	// in place of protocolReadyCap (awaitChat): a test fires it.
	chatCap func() <-chan time.Time
	// clock, when set, is the wait's clock in place of the wall's: a test
	// says how long the output has been quiet at each look.
	clock func() time.Time
}

// now is the wait's clock.
func (w readyWait) now() time.Time {
	if w.clock != nil {
		return w.clock()
	}
	return time.Now()
}

var productReady = readyWait{poll: readyPoll, quiet: readyQuiet, min: readyMin}

// await is AwaitReady with w's bounds.
func (w readyWait) await(ctx context.Context, l *session.Local, held func(question string)) error {
	if inChat(l) {
		// A chat is ready when the session says so, and only then.
		return awaitChat(ctx, l, w.chatCap)
	}
	start := w.now()
	ticks := w.ticks
	if ticks == nil {
		tick := time.NewTicker(w.poll)
		defer tick.Stop()
		ticks = tick.C
	}
	holding, heldID := false, ""
	for {
		select {
		case <-l.Ended():
			return session.ErrSessionEnded
		default:
		}
		if l.GivenPrompt() != "" && l.Info().Turns {
			return nil // at work on the prompt it was launched with
		}
		// The box's ask is Conductor's own and says nothing of the
		// terminal: what it took the place of is judged (AgentAttention).
		att := l.AgentAttention()
		seen, on := l.BracketedPaste()
		now := w.now()
		ready, capped, hold := w.at(readiness{state: att.State, source: att.Source, lastOutput: l.LastOutputAt(), pasteSeen: seen, pasteOn: on}, start, now)
		switch {
		case hold:
			if !holding || att.ID != heldID {
				// Each question once: a startup question drawn right after
				// the one answered is held anew.
				held(att.Message)
			} else if again, _ := ctx.Value(heldAgainKey{}).(func(id, question string)); again != nil {
				// The same question at a later look: told to what writes
				// the run's log (heldLines), which waits for it.
				again(att.ID, att.Message)
			}
			holding, heldID = true, att.ID
			start = now // once it is answered, the wait starts over
		case ready:
			return nil
		case capped:
			return errNotReady
		default:
			holding = false
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-l.Ended():
			return session.ErrSessionEnded
		case <-ticks:
		}
	}
}

// readiness is what readyAt looks at of a session.
type readiness struct {
	state  session.AttentionState
	source string
	// lastOutput is when the output last moved (title updates aside), zero
	// before any.
	lastOutput time.Time
	// pasteSeen and pasteOn are the program's bracketed-paste mode
	// (session.Local.BracketedPaste).
	pasteSeen, pasteOn bool
}

// readyAt says whether a session is ready for its prompt at now, in a wait
// that began at start. A trust question on its screen holds the prompt (hold),
// and so does a question asked during the work (source "question").
// It is ready when its agent reports that it waits for input or is done, or
// when its output has been quiet for readyQuiet and readyMin has passed, but
// never while the program has turned bracketed paste on and then off again:
// it is between screens (Claude Code while it starts), and what is typed then
// loses its Enter. capped is the wait reaching readyCap.
func readyAt(rd readiness, start, now time.Time) (ready, capped, hold bool) {
	return productReady.at(rd, start, now)
}

// at is readyAt with w's bounds.
func (w readyWait) at(rd readiness, start, now time.Time) (ready, capped, hold bool) {
	if rd.state == session.AttentionNeedsInput && (rd.source == session.SourceTrust || rd.source == session.SourceQuestion) {
		return false, false, true
	}
	if rd.state == session.AttentionNeedsInput || rd.state == session.AttentionDone {
		return true, false, false
	}
	capped = now.Sub(start) >= readyCap
	if rd.pasteSeen && !rd.pasteOn {
		return false, capped, false
	}
	if !rd.lastOutput.IsZero() && now.Sub(rd.lastOutput) >= w.quiet && now.Sub(start) >= w.min {
		return true, false, false
	}
	return false, capped, false
}

// ResumeMember starts an ended member of a run again, in its working
// directory (its worktree and branch, which stay), as a session that resumes
// the agent session resume names with the agent's recipe, or, with resume
// "", as a fresh one: then its role prompt is typed again once it is ready,
// as at its first start; a resumed agent has its conversation, and gets no
// prompt. It returns the new session's ID once the session exists. A member
// still starting or running is refused (ErrMemberRunning), and so is one of a
// stopped run (ErrRunStopped).
func (e *Engine) ResumeMember(ctx context.Context, runID, name, resume string) (string, error) {
	e.mu.Lock()
	r, ok := e.runs[runID]
	if !ok {
		e.mu.Unlock()
		return "", ErrRunNotFound
	}
	if r.managed {
		e.mu.Unlock()
		return "", ErrManaged
	}
	if r.class == ClassBrakeman {
		e.mu.Unlock()
		return "", ErrBrakemanRun
	}
	m := r.member(name)
	var err error
	switch {
	case m == nil:
		err = ErrMemberNotFound
	case r.stopping && !r.stopDone:
		err = ErrRunStopped
	case m.state.Status == MemberPending:
		err = ErrMemberRunning
	case m.resuming:
		// A resume of it is making its session: refused, not started
		// beside it, whatever the ended session on its state says.
		err = ErrMemberRunning
	case m.state.Status == MemberStarting && !e.ended(m):
		// Marked starting by a resume under way, its ended session's id
		// still on it: a second resume meanwhile is refused, not started
		// beside it. One left starting by a session that ended (a stop
		// during its readiness wait) is resumed.
		err = ErrMemberRunning
	case m.state.Status != MemberEnded && !e.ended(m):
		err = ErrMemberRunning
	}
	if err != nil {
		e.mu.Unlock()
		return "", err
	}
	if r.stopping {
		// A stopped run whose stop completed is reopened in place: a context
		// of its own again, no longer stopping, the other members as they
		// are (ended ones are resumed one by one); a later Stop stops it
		// again.
		r.ctx, r.cancel = context.WithCancel(context.Background())
		r.stopping, r.stopDone, r.stoppedAt = false, false, nil
		r.note(session.ActivityStatus, "reopened: %s resumes", name)
		r.touch()
	}
	old := m.state.SessionID
	cwd := r.cwd
	if r.isolation == IsolationWorktree && m.state.Worktree != "" {
		cwd = filepath.Join(m.state.Worktree, r.prefix)
	}
	m.state.Status = MemberStarting
	m.resuming = true
	r.starts.Add(1)
	r.touch()
	e.mu.Unlock()

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(r.ctx, cancel)()
	spec := LaunchSpec{AgentID: m.def.AgentID, Name: name, Cwd: cwd, Args: slices.Clone(m.def.Args),
		Env: map[string]string{"GOAL": r.goal}, Ref: r.crewRef(m, "", 0), Yolo: r.yolo, Way: e.launchWay(ctx, r, m, "", 0),
		Resume: resume, ResumedFrom: old, Account: m.def.boundAccount(), Model: m.def.Model}
	if resume == "" {
		spec.Prompt = e.brief(r, m, cwd, spec.Way)
	}
	local, err := e.launcher.Launch(ctx, spec)
	if err != nil {
		e.mu.Lock()
		m.resuming = false
		e.mu.Unlock()
		r.starts.Done()
		e.fail(r, m, err)
		return "", fmt.Errorf("member %s: %w", quote(name), err)
	}
	id := local.Info().ID
	started := time.Now().UTC()
	e.mu.Lock()
	m.resuming = false
	if old != "" {
		e.bySession.Delete(old)
	}
	m.state.SessionID, m.state.Started, m.state.Ended, m.state.Err = id, &started, nil, ""
	e.bySession.Store(id, sessionMember{r: r, m: m})
	if resume != "" {
		// Starting until its session is ready for a prompt (settle).
		r.note(session.ActivityStatus, "%s resumed its conversation", name)
	} else {
		// A new conversation: its prompt is typed again, and only a done
		// after that prompt counts.
		m.prompted, m.promptedAt = false, time.Time{}
		r.note(session.ActivityStatus, "%s started anew", name)
	}
	e.mu.Unlock()
	if resume != "" {
		go e.settle(r, m, local) // running once its session is ready, and ends the start
		return id, nil
	}
	go e.finish(r, m, local) // types its prompt again, and ends the start
	return id, nil
}

// ended reports whether m's session has ended or is gone, as refresh shows
// it. The caller holds e.mu; it reads the session, which never calls into the
// engine while it holds its lock.
func (e *Engine) ended(m *member) bool {
	if m.state.SessionID == "" {
		return false
	}
	l, ok := e.lookup(m.state.SessionID)
	return !ok || l.Info().Status.Ended()
}
