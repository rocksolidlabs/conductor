package crew

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/rocksolidlabs/conductor/ext"
	"github.com/rocksolidlabs/conductor/internal/crew/ledger"
	"github.com/rocksolidlabs/conductor/internal/gitcli"
	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/version"
)

// A managed run (a crew with tasks, #334; docs/plans/agent-harness-order.md)
// dispatches its tasks as attempts: a fresh member session in a worktree of
// its own, made at the result the task starts from, with its task in a
// file. The member submits a result (SubmitResult); the controller decides
// it (verify). Every change of state is made and written to the ledger in
// one transaction of the run's (transact), and the side effect that rests
// on it follows the commit: a dispatch, a session, a typed line or a check
// follows its row, never the other way round. While a transaction commits,
// the run as read is one change ahead of the ledger; a commit that fails
// is undone, or, where it cannot be, pauses the run's dispatch and says so.

// Bounds of a managed run.
const (
	maxActiveAttempts  = 4 // attempts in flight per run
	maxAttemptsPerTask = 3
	// maxTaskFile bounds .conductor/task.md and task.json, cutting what is
	// needed least into task-more.json (fitTaskFile).
	maxTaskFile = 64 << 10
	// taskDir is the directory of an attempt's task files, in its working
	// directory. A path with that component anywhere is Conductor's.
	taskDir = ".conductor"
)

// Result bounds.
const (
	maxSummary     = 4000 // characters
	maxIssues      = 20
	maxIssue       = 500
	maxFindings    = 50
	maxFindingText = 1000
	maxFindingPath = 1024
)

// LedgerTx is a transaction's writer: ledger.Tx, or a test's fake.
type LedgerTx interface {
	Event(kind string, payload any) error
	// CreateRun puts a new run's first row, refusing an id the ledger has
	// (ledger.ErrRunExists, that row untouched); PutRun every later one.
	CreateRun(ledger.RunRow) error
	PutRun(ledger.RunRow) error
	PutTask(ledger.TaskRow) error
	PutAttempt(ledger.AttemptRow) error
	// PutCheck keeps a check's receipt, or a step's in a tree (steps.go);
	// PutPrerequisite a prerequisite's; PutTree a tree's lifecycle.
	PutCheck(ledger.CheckRow) error
	PutPrerequisite(ledger.PrerequisiteRow) error
	PutTree(ledger.TreeRow) error
	// OpenPreview, PreviewReady, PreviewEnding and EndPreview keep a
	// candidate's preview checkout's row (preview.go).
	OpenPreview(ledger.PreviewRow) error
	PreviewReady(ledger.PreviewRow) error
	PreviewEnding(ledger.PreviewRow) error
	EndPreview(ledger.PreviewRow) error
	// Command and Settle keep a command's receipt (commands.go).
	Command(actor, id, intent, fingerprint string) (prior ledger.CommandRow, found bool, err error)
	Settle(actor, id, status string, receipt any) error
	// Continued marks the run from as continued by this transaction's run,
	// once (continue.go): ledger.ErrContinued when it was already.
	Continued(from string) error
	// PutMessage keeps a message a member sent another (messages.go).
	PutMessage(ledger.MessageRow) error
	// PutOrigin writes the run's origin once, in its first transaction
	// (origin.go): ledger.ErrOpExists when the provider's operation id
	// names another run.
	PutOrigin(ledger.OriginRow) error
	// AddAttemptContext records blocks of context an attempt was given
	// (attempt_context.go).
	AddAttemptContext([]ledger.AttemptContextRow) error
}

// Ledger is the managed runs' ledger as the engine writes it: one
// transition at a time, committed before the side effect it precedes.
// Available says whether it takes transitions now: a ledger that is
// read-only (another server holds the owner lock, for a while after a
// restart) refuses a managed launch with why.
type Ledger interface {
	Transition(ctx context.Context, runID string, fn func(LedgerTx) error) (revision int64, err error)
	Available() error
	// Receipt reads a command's receipt (commands.go).
	Receipt(ctx context.Context, runID, actor, id string) (ledger.CommandRow, bool, error)
	// Load reads a run with its tasks, attempts, messages and
	// prerequisites' receipts (without their logs), for a continuation, a
	// recovered record and a task read (continue.go); ok is false for a run
	// the ledger has no row of.
	Load(ctx context.Context, runID string) (from Loaded, ok bool, err error)
	// CheckLog reads one receipt of an attempt (a check's, or a manifest
	// step's) with its log, as the ledger keeps it, for the attempt after
	// the one it failed (taskfile.go); ok is false for no such row.
	CheckLog(ctx context.Context, runID, taskID string, n int, id string, k int) (row ledger.CheckRow, ok bool, err error)
	// RanOn reads the commits that a command ended on, in whatever run, and Ran its
	// receipts on some of them, newest first, in the runs with their folders under a
	// folder (tests.go): those that passed, or with failed all. CrewOf reads a run's
	// crew as launched, JSON.
	RanOn(ctx context.Context, argv []string) (commits []string, err error)
	Ran(ctx context.Context, under string, argv, commits []string, failed bool) ([]ledger.CheckRow, error)
	CrewOf(ctx context.Context, runID string) (string, error)
	// CheckChanged reads the tracked paths that receipt's command changed,
	// from the finished event committed with its row (ledger.CheckChanged).
	CheckChanged(ctx context.Context, runID, taskID string, n int, id string, k int) ([]string, error)
	// AttemptContext reads the context recorded for a task's attempts, by
	// attempt (attempt_context.go).
	AttemptContext(ctx context.Context, runID, taskID string) (map[int][]ledger.AttemptContextRow, error)
}

// SQLLedger is the ledger package's as a Ledger.
func SQLLedger(l *ledger.Ledger) Ledger { return sqlLedger{l: l} }

// SQLLedgerTold is SQLLedger, with told called after each committed
// transition that changed a decision (its row, a response, a history row,
// a refund, a move to a continuation: every writer of a decision's notes
// it, toldTx), with each such decision as the transition left it, read in
// the transition, in the order first changed: the server's decision event
// and notification follow each commit (internal/api, decisions.go). told
// runs under the ledger's lock once the commit is made, so in the order
// of the commits (ledger.Tx.AfterCommit), and must only queue.
func SQLLedgerTold(l *ledger.Ledger, told func([]DecisionChange)) Ledger {
	return sqlLedger{l: l, told: told}
}

// DecisionChange is a decision as a committed transition left it: its row
// and the actor of its accepted response ("" for none).
type DecisionChange struct {
	Row ledger.DecisionRow
	By  string
}

type sqlLedger struct {
	l    *ledger.Ledger
	told func([]DecisionChange)
}

func (s sqlLedger) Transition(ctx context.Context, runID string, fn func(LedgerTx) error) (int64, error) {
	if s.told == nil {
		return s.l.Transition(ctx, runID, func(tx *ledger.Tx) error { return fn(tx) })
	}
	return s.l.Transition(ctx, runID, func(tx *ledger.Tx) error {
		tt := toldTx{Tx: tx, ns: new([]int64)}
		if err := fn(tt); err != nil {
			return err
		}
		changes, err := tt.changes()
		if err != nil || len(changes) == 0 {
			return err
		}
		tx.AfterCommit(func() { s.told(changes) })
		return nil
	})
}

// toldTx is a transaction that notes the decisions its writes change, by
// the writers themselves (never inferred from the events they write).
type toldTx struct {
	*ledger.Tx
	ns *[]int64
}

func (t toldTx) note(n int64) {
	if n > 0 && !slices.Contains(*t.ns, n) {
		*t.ns = append(*t.ns, n)
	}
}

// changes is each decision the transaction changed as it is now in it.
func (t toldTx) changes() ([]DecisionChange, error) {
	out := make([]DecisionChange, 0, len(*t.ns))
	for _, n := range *t.ns {
		row, ok, err := t.Tx.Decision(n)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		by, err := t.Tx.AcceptedActor(n)
		if err != nil {
			return nil, err
		}
		out = append(out, DecisionChange{Row: row, By: by})
	}
	return out, nil
}

func (t toldTx) OpenDecision(d ledger.DecisionRow) (ledger.DecisionRow, bool, error) {
	got, created, err := t.Tx.OpenDecision(d)
	if err == nil && created {
		t.note(got.N)
	}
	return got, created, err
}

func (t toldTx) PutDecision(d ledger.DecisionRow) error {
	err := t.Tx.PutDecision(d)
	if err == nil {
		t.note(d.N)
	}
	return err
}

func (t toldTx) Answer(n int64, run string, rev int) (bool, error) {
	ok, err := t.Tx.Answer(n, run, rev)
	if err == nil && ok {
		t.note(n)
	}
	return ok, err
}

func (t toldTx) Respond(n int64, r ledger.ResponseRow) (ledger.Responded, error) {
	got, err := t.Tx.Respond(n, r)
	if err == nil && !got.Repeat {
		t.note(n)
	}
	return got, err
}

func (t toldTx) History(n int64, h ledger.HistoryRow) (ledger.HistoryRow, bool, error) {
	got, repeat, err := t.Tx.History(n, h)
	// A notified row is the notification's own record: it tells nothing.
	if err == nil && !repeat && got.Seq > 0 && h.Kind != ledger.HistoryNotified {
		t.note(n)
	}
	return got, repeat, err
}

func (t toldTx) Refund(run, task string, attempt int, d int64) (bool, error) {
	wrote, err := t.Tx.Refund(run, task, attempt, d)
	if err == nil && wrote {
		t.note(d)
	}
	return wrote, err
}

func (t toldTx) MoveDecisions(from, to string) ([]ledger.DecisionRow, error) {
	rows, err := t.Tx.MoveDecisions(from, to)
	if err == nil {
		for _, row := range rows {
			t.note(row.N)
		}
	}
	return rows, err
}

func (s sqlLedger) Available() error {
	if ro, why := s.l.ReadOnly(); ro {
		return errors.New(why)
	}
	return nil
}

func (s sqlLedger) Receipt(ctx context.Context, runID, actor, id string) (ledger.CommandRow, bool, error) {
	return s.l.Receipt(ctx, runID, actor, id)
}

func (s sqlLedger) Load(ctx context.Context, runID string) (Loaded, bool, error) {
	row, ok, err := s.l.Run(ctx, runID)
	if err != nil || !ok {
		return Loaded{}, ok, err
	}
	tasks, err := s.l.Tasks(ctx, runID)
	if err != nil {
		return Loaded{}, true, err
	}
	attempts, err := s.l.Attempts(ctx, runID)
	if err != nil {
		return Loaded{}, true, err
	}
	messages, err := s.l.Messages(ctx, runID)
	if err != nil {
		return Loaded{}, true, err
	}
	prereqs, err := s.l.Prerequisites(ctx, runID, false)
	if err != nil {
		return Loaded{}, true, err
	}
	// The receipt that failed each attempt failed at a check or a verify
	// step, without its log, read with the attempt's checks.
	var failed []ledger.CheckRow
	for _, a := range attempts {
		if _, _, ok := FailedAtCheck(a); !ok {
			continue
		}
		rows, err := s.l.Checks(ctx, runID, a.TaskID, a.N, false)
		if err != nil {
			return Loaded{}, true, err
		}
		if fr, ok := FailingReceipt(a, rows); ok {
			failed = append(failed, fr)
		}
	}
	launch, err := LaunchCrew(runID, func(id string) (ledger.RunRow, bool, error) {
		if id == runID {
			return row, true, nil
		}
		return s.l.Run(ctx, id)
	})
	if err != nil {
		return Loaded{}, true, err
	}
	holds, err := s.l.Holds(ctx, runID)
	if err != nil {
		return Loaded{}, true, err
	}
	held := map[int64]ledger.DecisionRow{}
	for _, h := range holds {
		if _, ok := held[h.Decision]; ok || !h.ReleasedAt.IsZero() {
			continue
		}
		rec, ok, err := s.l.Decision(ctx, h.Decision)
		if err != nil {
			return Loaded{}, true, err
		}
		if ok {
			held[h.Decision] = rec.DecisionRow
		}
	}
	out := Loaded{Run: row, Launch: launch, Tasks: tasks, Attempts: attempts, Messages: messages, Prerequisites: prereqs, FailedChecks: failed, Holds: holds, HeldDecisions: held}
	origin, ok, err := s.l.Origin(ctx, runID)
	if err != nil {
		return Loaded{}, true, err
	}
	if ok {
		out.Origin = &origin
	}
	return out, true, nil
}

func (s sqlLedger) CheckLog(ctx context.Context, runID, taskID string, n int, id string, k int) (ledger.CheckRow, bool, error) {
	return s.l.Check(ctx, runID, taskID, n, id, k)
}

func (s sqlLedger) RanOn(ctx context.Context, argv []string) ([]string, error) {
	return s.l.RanOn(ctx, argv)
}

func (s sqlLedger) Ran(ctx context.Context, under string, argv, commits []string, failed bool) ([]ledger.CheckRow, error) {
	return s.l.Ran(ctx, under, argv, commits, failed)
}

func (s sqlLedger) CrewOf(ctx context.Context, runID string) (string, error) {
	row, _, err := s.l.Run(ctx, runID)
	return row.Crew, err
}

func (s sqlLedger) AttemptContext(ctx context.Context, runID, taskID string) (map[int][]ledger.AttemptContextRow, error) {
	return s.l.AttemptContext(ctx, runID, taskID)
}

func (s sqlLedger) CheckChanged(ctx context.Context, runID, taskID string, n int, id string, k int) ([]string, error) {
	return s.l.CheckChanged(ctx, runID, taskID, n, id, k)
}

// UseLedger gives the engine the ledger managed runs are written to. Set
// it before the first launch; without one, or with one not available, a
// managed launch is refused (ErrNoLedger).
func (e *Engine) UseLedger(l Ledger) { e.ledger = l }

// Errors of a managed run.
var (
	ErrNoLedger      = errors.New("managed runs are off: the ledger is not available")
	ErrNotAnAttempt  = errors.New("the session is not an attempt at a task")
	ErrStaleAttempt  = errors.New("the attempt is not the task's active one")
	ErrNotRunning    = errors.New("the attempt is not running")
	ErrCommitMissing = errors.New("the worktree has no commit to submit")
	ErrOffBranch     = errors.New("the worktree is not on the attempt's branch")
	ErrNotFromInput  = errors.New("the result does not descend from the task's inputs")
	ErrReviewChanged = errors.New("a review submits no commit: its tree must be the candidate's")
	ErrReservedPath  = errors.New("the result tree holds a path with a .conductor directory, which is Conductor's")
	ErrSubmodules    = errors.New("the result tree holds a submodule, which managed runs do not take")
	ErrBadResult     = errors.New("bad result")
	ErrTaskNotFound  = errors.New("no such task in the run")
	ErrTaskState     = errors.New("the task is not in a state for that")
)

// DirtyWorktreeError says the attempt's worktree has changes not committed.
type DirtyWorktreeError struct{ Paths []string }

func (e *DirtyWorktreeError) Error() string {
	return "the worktree has changes not committed: commit them, then submit (" + strings.Join(e.Paths, ", ") + ")"
}

// Result is what an attempt submits: a work task's commit and summary, or
// a review's verdict and findings.
type Result struct {
	Summary  string    `json:"summary,omitempty"`
	Commit   string    `json:"commit,omitempty"` // the result commit; HEAD when empty
	Issues   []string  `json:"issues,omitempty"`
	Verdict  string    `json:"verdict,omitempty"` // a review's: approved | needs_changes
	Findings []Finding `json:"findings,omitempty"`
	// DoneLines are a review's answers for the ticket's done lines
	// (donelines.go), each line once; none for a run without them.
	DoneLines []LineAnswer `json:"doneLines,omitempty"`
	// Addressed is what a repair attempt says it did of a person's
	// requested changes (repair.go), each by its id: a claim, never the
	// change's resolution.
	Addressed []Addressed `json:"addressed,omitempty"`
	// Fix says on whose word the work was changed, FixCheck or FixPerson, ""
	// for work nobody sent back: what a check's next no does goes by it
	// (secondcheck.go). Conductor writes it, whatever was sent.
	Fix string `json:"fix,omitempty"`
	// Tests are the tests of a work task's result that run beside its review
	// (tests.go). Conductor writes them, whatever was sent.
	Tests []Test `json:"tests,omitempty"`
}

// repeats reports whether r says of the work what was did.
func (r Result) repeats(was Result) bool {
	return r.Verdict == was.Verdict && r.Summary == was.Summary && slices.Equal(r.Findings, was.Findings) && slices.Equal(r.DoneLines, was.DoneLines)
}

// Finding is one thing a review found.
type Finding struct {
	Severity string `json:"severity"` // blocker | major | minor | nit
	Path     string `json:"path,omitempty"`
	Line     int    `json:"line,omitempty"`
	Message  string `json:"message"`
	// Blocks says why the work cannot go on with it: BlocksBreak,
	// BlocksSecurity or, Conductor's own, BlocksTest, "" for a remark.
	Blocks string `json:"blocks,omitempty"`
	// Receipt names the receipt of the test that failed, as TaskCheck does:
	// Conductor's own too.
	Receipt string `json:"receipt,omitempty"`
}

// Verdicts of a review.
const (
	VerdictApproved     = "approved"
	VerdictNeedsChanges = "needs_changes"
)

// validate checks r for a task of the kind, a review's against the run's
// done lines.
func (r Result) validate(kind string, lines []string) error {
	if utf8.RuneCountInString(r.Summary) > maxSummary {
		return fmt.Errorf("%w: the summary is more than %d characters", ErrBadResult, maxSummary)
	}
	if len(r.Issues) > maxIssues {
		return fmt.Errorf("%w: more than %d issues", ErrBadResult, maxIssues)
	}
	for _, s := range r.Issues {
		if utf8.RuneCountInString(s) > maxIssue {
			return fmt.Errorf("%w: an issue is more than %d characters", ErrBadResult, maxIssue)
		}
	}
	if r.Commit != "" && !fullCommit(r.Commit) {
		return fmt.Errorf("%w: the commit is not a full commit id", ErrBadResult)
	}
	if err := validAddressed(kind, r.Addressed); err != nil {
		return err
	}
	switch kind {
	case TaskWork:
		if r.Verdict != "" || len(r.Findings) > 0 || len(r.DoneLines) > 0 {
			return fmt.Errorf("%w: a work task submits a commit, not a verdict", ErrBadResult)
		}
	case TaskReview:
		if r.Verdict != VerdictApproved && r.Verdict != VerdictNeedsChanges {
			return fmt.Errorf("%w: a review submits a verdict, %q or %q", ErrBadResult, VerdictApproved, VerdictNeedsChanges)
		}
		if r.Commit != "" {
			return fmt.Errorf("%w: a review submits no commit", ErrBadResult)
		}
		if len(r.Findings) > maxFindings {
			return fmt.Errorf("%w: more than %d findings", ErrBadResult, maxFindings)
		}
		for _, f := range r.Findings {
			switch f.Severity {
			case "blocker", "major", "minor", "nit":
			default:
				return fmt.Errorf("%w: a finding's severity is blocker, major, minor or nit", ErrBadResult)
			}
			if f.Message == "" || utf8.RuneCountInString(f.Message) > maxFindingText || len(f.Path) > maxFindingPath || f.Line < 0 {
				return fmt.Errorf("%w: a finding has a message of at most %d characters, a path of at most %d bytes and a line of 1 or more", ErrBadResult, maxFindingText, maxFindingPath)
			}
			if f.Blocks != "" && f.Blocks != BlocksBreak && f.Blocks != BlocksSecurity {
				return fmt.Errorf("%w: a finding's blocks is %s or %s, or absent", ErrBadResult, BlocksBreak, BlocksSecurity)
			}
			if f.Receipt != "" {
				return fmt.Errorf("%w: a finding's receipt is Conductor's to give: leave it out", ErrBadResult)
			}
		}
		if err := r.answersLines(lines); err != nil {
			return err
		}
		r = r.withLines(lines) // measured as it is kept
	}
	return r.fitsLedger(kind)
}

// fitsLedger refuses a result the ledger could not keep: its bounds count
// characters, and JSON can make them several bytes each (a "<" is six).
// Measured as the attempt's row keeps the result and, for a review, as the
// task's row keeps the repair it makes, which one that approves makes too when a
// test fails (with the largest review id, attempt and commit), so no result taken
// leaves a row that every later commit fails on. What Conductor adds of the tests
// has room of its own there (ledger.MaxTests).
func (r Result) fitsLedger(kind string) error {
	b, err := json.Marshal(r)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrBadResult, err)
	}
	if len(b) > ledger.MaxResult {
		return fmt.Errorf("%w: the result is %d bytes as the ledger keeps it, more than %d: shorten it", ErrBadResult, len(b), ledger.MaxResult)
	}
	if kind == TaskReview {
		b, err := json.Marshal(TaskRepair{Review: strings.Repeat("x", 40), Attempt: 1 << 20, Commit: strings.Repeat("0", 64), Summary: r.Summary, Findings: r.repairFindings()})
		if err != nil {
			return fmt.Errorf("%w: %v", ErrBadResult, err)
		}
		if len(b) > ledger.MaxPayload {
			return fmt.Errorf("%w: the findings are %d bytes as the ledger keeps them, more than %d: shorten them", ErrBadResult, len(b), ledger.MaxPayload)
		}
	}
	return nil
}

// task is a task of a managed run as the engine runs it.
type task struct {
	def      Task
	state    string // ledger.Task*
	reason   string
	attempts []*attempt
	result   *taskResult
	extra    int // attempts granted past the bound (RetryTask)
	// repair is set when a review of the task said needs_changes: the next
	// attempt starts at the commit reviewed, with the findings in its task
	// file; cleared once the task has a result again.
	repair *repair
	// prior counts the attempts spent in the runs this one continues
	// (continue.go): they number the attempts and count against the task.
	prior int
	// imported names the result a continuation took by reference, as
	// "<run>/<task>/<n>"; "" for a result made in this run.
	imported string
	// candidate is a result a continuation verifies again, before any
	// attempt of its own (reverify).
	candidate *candidate
	// blocker is what the attempt in flight says stops it (checkpoints.go),
	// nil once it works on or the attempt ends.
	blocker *blocker
	// checkpoint is the task's latest, from any attempt, this run's or the
	// run's it continues: the next attempt's task file says where the
	// last one got to, and an attempt after one that ended without a
	// result starts there.
	checkpoint *checkpoint
	// refused is, in a continuation, the last attempt of the run it
	// continues when that attempt's result was refused before its checks
	// (refusedBeforeChecks): the continuation's first attempt starts where
	// it started, not at a checkpoint that may hold the refused result,
	// and its task file names the result.
	refused *refusal
	// withdrawn is the number of the last attempt a withdrawal took back
	// (an input's result withdrawn, withdraw), 0 for none. Nothing from an
	// attempt numbered so or less is used again: not its result, its
	// start, its checkpoint, its candidate, nor in the task file.
	withdrawn int
	// unusable is the task's last attempt when its worktree could not be
	// made usable (steps.go): not counted, the next attempt starting where
	// it started; a continuation's from the rows.
	unusable *unusable
	// priorFailed is, in a continuation, the last attempt of the runs it
	// continues when it failed at a check: its first attempt is handed the
	// receipt, read from the rows (failedcheck.go).
	priorFailed *priorFailed
	// priorLast is, in a continuation, the last counted attempt of the runs
	// it continues as the continuation read it (its run, number, state,
	// stage, start, result commit and submitted result): the task's
	// standing failed candidate until it makes an attempt of its own
	// (standingFailed).
	priorLast *ledger.AttemptRow
	// priorCheck is, in a continuation, a review's last check of the runs it
	// continues that gave a verdict (checkBefore).
	priorCheck *checked
	// holds are the decisions that hold the task (decisions.go): pump
	// dispatches no attempt of a held task, whatever its needs. A hold is
	// a fact beside the state, which it leaves as it is.
	holds []*decision
}

// next is the number of t's next attempt: after its attempts in this run
// and those of the runs this one continues (prior). Every attempt and
// every line that names the next one is numbered by it.
func (t *task) next() int { return len(t.attempts) + t.prior + 1 }

// standingFailed is failed t's standing failed candidate, as its attempt's
// row: the last attempt a withdrawal has not taken back (lastKept), else,
// in a continuation whose task has made no attempt of its own yet, the
// last attempt of the runs it continues (priorLast). ok is false when
// there is none: every attempt withdrawn, or no attempt made. The caller
// holds e.mu.
func (r *run) standingFailed(t *task) (ledger.AttemptRow, bool) {
	if last := t.lastKept(); last != nil {
		return r.attemptRow(last), true
	}
	if len(t.attempts) == 0 && t.priorLast != nil && t.kept(t.priorLast.N) {
		return *t.priorLast, true
	}
	return ledger.AttemptRow{}, false
}

// lastKept is t's last attempt when a withdrawal has not taken it back,
// else nil: attempt numbers only grow, so the last is the highest.
func (t *task) lastKept() *attempt {
	if n := len(t.attempts); n > 0 && t.attempts[n-1].n > t.withdrawn {
		return t.attempts[n-1]
	}
	return nil
}

// lastN is the number of t's last attempt, this run's or, with none, the
// last of the runs this one continues.
func (t *task) lastN() int {
	if n := len(t.attempts); n > 0 {
		return t.attempts[n-1].n
	}
	return t.prior
}

// kept reports whether something from attempt n may be used again: a
// withdrawal has not taken it back.
func (t *task) kept(n int) bool { return n > t.withdrawn }

// refusal is an attempt of an earlier run whose result was refused
// before its checks.
type refusal struct {
	n                                 int
	start, stage, err, result, branch string
}

// repair is what a review asks of the task it reviewed, or a person
// (request, repair.go).
type repair struct {
	review   string
	attempt  int // the review's attempt; a person's: the candidate's
	commit   string
	summary  string
	findings []Finding
	// start is where the repair attempt starts when the candidate cannot
	// be built on (refused before its checks): its attempt's start.
	start string
	// request is a person's change request, its summary in summary; nil
	// for a review task's repair.
	request *ChangeRequest
	// from names the review task whose findings a person's request keeps
	// (findings, keepReview); nil otherwise.
	from *FindingsFrom
}

// taskRepair is rp as the task's row and its task file keep it.
func (rp *repair) taskRepair() *TaskRepair {
	tr := &TaskRepair{Review: rp.review, Attempt: rp.attempt, Commit: rp.commit, Start: rp.start, Summary: rp.summary, Findings: slices.Clone(rp.findings), Request: rp.request.clone()}
	if rp.from != nil {
		from := *rp.from
		tr.FindingsFrom = &from
	}
	return tr
}

// taskResult is a task's accepted result.
type taskResult struct {
	attempt  int
	commit   string
	summary  string
	issues   []string
	verdict  string
	findings []Finding
	lines    []LineAnswer
	at       time.Time
	// branch is the result attempt's, when the attempt is not this run's
	// (imported): a dependent's task file names it.
	branch string
	// reviewed is a review's candidate, the commit its result attempt
	// started at: a review submits no commit, and a task needing it starts
	// there (#351), a continuation's too (imported with the result).
	reviewed string
	// fix is the result's own (Result.Fix).
	fix string
	// tests are its own too (Result.Tests), in the one array its attempt's row is
	// written from. tested is closed once they are over, nil for none that run
	// here, and untest ends those under way.
	tests  []Test
	tested chan struct{}
	untest context.CancelFunc
	// again is an imported result to verify again, nil for one that is whole (untested).
	again *candidate
}

// attempt is one try at a task: one member session in one worktree.
type attempt struct {
	// askMu serializes the questions its blockers ask of its session
	// (Blocked): a report superseded by a later one neither asks nor
	// withdraws what the later one owns (Codex's review of #353).
	askMu sync.Mutex
	// ctxMu is held by every write of the attempt's recorded context,
	// from its read of the context file to its commit
	// (attempt_context.go).
	ctxMu sync.Mutex
	t     *task
	m     *member
	// checkpoint is the attempt's last checkpoint (checkpoints.go).
	checkpoint *checkpoint
	n          int
	state      string // ledger.Attempt*
	stage      string
	err        string
	ctx        context.Context // ends when the attempt closes
	cancel     context.CancelFunc

	sessionID  string
	worktree   string
	branch     string
	start      string // the commit the worktree was made at
	inputs     []input
	result     string // the result commit, once submitted
	submitted  *Result
	reservedAt time.Time
	launchedAt time.Time
	promptedAt time.Time
	closedAt   time.Time
	reminded   bool
	returned   *Result // what it handed in before its agent was given the tests to compare (tests.go)
	// provisional says the attempt has no place yet (dispatch has not
	// reserved its row): the ledger does not see it, nor count it, until
	// the reservation is committed, so one refused leaves no row behind.
	provisional bool
	// sessionEnded says the session ended while a result was being taken
	// (submitting or verifying): a submission refused then fails the
	// attempt instead of leaving it running with no session to watch.
	sessionEnded bool
	// turn is its place in the line, nil while nothing of it is there
	// (line.go), and job the last its agent handed over (job.go).
	turn *lineTurn
	job  *job
	// submitSeq numbers the submissions taken, so a refused one puts back
	// its own state and never a later one's.
	submitSeq int
	// trees are the trees the attempt made usable (steps.go): its
	// worktree, its checkout; they end once it closes. ks numbers the
	// receipts of each id on the attempt (nextK). uncounted says it closed
	// as its worktree could not be made usable (failUnusable). preview is
	// its worktree's preview URL from the worktree's tree.ready until the
	// first of its close and a service of the worktree exiting on its own,
	// "" otherwise (steps.go: treeReady, watchService).
	trees     []*tree
	ks        map[string]int
	uncounted bool
	preview   string
	// previewing is the preview checkout of its result open now (preview.go),
	// nil for none, and previewSeq the seq of its last one, under e.mu.
	previewing *preview
	previewSeq int
	// failed is the receipt of the check or verify step that failed the
	// attempt (verify), handed to the attempt after it (failedcheck.go).
	failed *failedCheck
	// decisions are what its task files carry of its task's decisions,
	// read as it is dispatched (decisions_taskfile.go).
	decisions []TaskDecision
	// turnEnded says its agent ended its turn (a done) after the decision
	// it waits on opened, and has not worked since: it may give up its
	// member and its slot (decisions_wait.go: park). parking says a park
	// of it is on its way.
	turnEnded, parking bool
	// rests says its agent ended its turn and has not gone on since (noteRest), and
	// asked since when it waits for a person, zero while it does not (noteAsks).
	rests bool
	asked time.Time
	// handed says the turn that handed in a result it has to compare goes on: the done
	// that ends that turn is none without a result (compares).
	handed bool
	// where is where the attempt runs: its run's Runtime's Where, set as
	// the attempt is made and never changed; its row and every receipt of
	// it say it (ledger.AttemptRow.Where, CheckRow.Where).
	where ext.Where
}

// input is a result a task starts from or has at hand.
type input struct {
	task    string
	attempt int
	commit  string
	summary string
	branch  string
	verdict string
}

// TaskState is a task as the run reports it.
type TaskState struct {
	ID     string   `json:"id"`
	Member string   `json:"member"`
	Kind   string   `json:"kind"`
	Needs  []string `json:"needs,omitempty"`
	State  string   `json:"state"`
	Reason string   `json:"reason,omitempty"`
	// BlockedForGood says a blocked task will never start: a need failed,
	// was cancelled or is itself blocked for good (doomed), the same
	// condition its reason's "…, which will not succeed" is written from;
	// absent otherwise, a task blocked for now by a need still under way
	// among them.
	BlockedForGood bool          `json:"blockedForGood,omitempty"`
	Attempts       int           `json:"attempts"`
	Attempt        *AttemptState `json:"attempt,omitempty"` // the latest
	Result         *ResultState  `json:"result,omitempty"`
	// ImportedFrom names the result a continuation took by reference, as
	// "<run>/<task>/<n>" (continue.go).
	ImportedFrom string `json:"importedFrom,omitempty"`
	// Blocker is what the attempt in flight says stops it (checkpoints.go).
	Blocker *Blocker `json:"blocker,omitempty"`
	// Waits says what the task waits for while nothing of it moves (waits.go).
	Waits string `json:"waits,omitempty"`
	// Commands are the task commands its state allows now (retry, accept,
	// cancel, in that order), as TaskCommands judges them, in the engine's
	// reads of a live run (Get, GetWithDiffs, List, TaskOf); absent for none and in a
	// record. The run page offers these and no others.
	Commands []string `json:"commands,omitempty"`
	// Owner is the person accountable for the task's outcome in the crew as
	// launched, and OwnerFrom how (TaskOwner: task or acceptance); both
	// absent for a crew without people.
	Owner     string `json:"owner,omitempty"`
	OwnerFrom string `json:"ownerFrom,omitempty"`
	// Holds are the decisions that hold the task (decisions.go): it is not
	// dispatched until each is applied or ends.
	Holds []TaskHold `json:"holds,omitempty"`
}

// TaskHold is a decision that holds a task, as the task reports it.
type TaskHold struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	State    string `json:"state"`
	Question string `json:"question"`
}

// AttemptState is an attempt as the run reports it.
type AttemptState struct {
	N         int        `json:"n"`
	SessionID string     `json:"sessionId,omitempty"`
	Worktree  string     `json:"worktree,omitempty"`
	Branch    string     `json:"branch,omitempty"`
	Start     string     `json:"start,omitempty"`
	Result    string     `json:"result,omitempty"`
	State     string     `json:"state"`
	Stage     string     `json:"stage,omitempty"`
	Error     string     `json:"error,omitempty"`
	StartedAt *time.Time `json:"startedAt,omitempty"`
	EndedAt   *time.Time `json:"endedAt,omitempty"`
	// Submitted is what the attempt submitted, in a task's own read
	// (Engine.TaskOf); the run's read leaves it out.
	Submitted *Result `json:"submitted,omitempty"`
	// Checkpoint is the attempt's last checkpoint (checkpoints.go).
	Checkpoint *Checkpoint `json:"checkpoint,omitempty"`
	// Steps are the attempt's receipts, its checks' and its trees' steps,
	// in a task's own read from the ledger; the run's read leaves them out.
	Steps []StepState `json:"steps,omitempty"`
	// Preview is the URL a person opens to look at the attempt's work: its
	// worktree's preview, from the worktree's tree.ready until the
	// attempt's close; "" otherwise, for a run that is stopping, and for a
	// run the engine has let go (steps.go). It answers while App is
	// running, or absent.
	Preview string `json:"preview,omitempty"`
	// App is the state of the attempt's app (AppStopped, AppStarting or
	// AppRunning; app.go): absent, as Preview is, and for an attempt with
	// none.
	App string `json:"app,omitempty"`
	// Turn is the attempt's heavy work that waits in the line, or is at work
	// (line.go): absent for none.
	Turn *Turn `json:"turn,omitempty"`
	// Where is where the attempt ran, its run's Runtime's Where (native for
	// the native one): its row's. A run record saved before the ledger
	// kept it has none.
	Where string `json:"where,omitempty"`
	// Previewing is the preview checkout of its result open now
	// (preview.go): its seq, its state and its URL while ready; absent for
	// none and for a run that is stopping.
	Previewing *Previewing `json:"previewing,omitempty"`
	// Context is the context the attempt was given, block by block, as
	// the ledger records it (attempt_context.go), in a task's own read;
	// never a block's text. Absent for an attempt given none.
	Context []ContextEntry `json:"context,omitempty"`
}

// ResultState is a task's accepted result as the run reports it.
type ResultState struct {
	Attempt  int       `json:"attempt"`
	Commit   string    `json:"commit,omitempty"`
	Summary  string    `json:"summary,omitempty"`
	Issues   []string  `json:"issues,omitempty"`
	Verdict  string    `json:"verdict,omitempty"`
	Findings []Finding `json:"findings,omitempty"`
	// DoneLines are a review's answers for the ticket's done lines, each
	// with the line's words.
	DoneLines []LineAnswer `json:"doneLines,omitempty"`
	At        time.Time    `json:"at"`
	// Tests are the tests that run beside the result's review, and how each went.
	Tests []Test `json:"tests,omitempty"`
}

// newTasks makes the engine's tasks of a plan: blocked until their needs
// have results, ready at once without needs.
func newTasks(plan []Task) []*task {
	out := make([]*task, 0, len(plan))
	for _, def := range plan {
		st := ledger.TaskReady
		if len(def.Needs) > 0 {
			st = ledger.TaskBlocked
		}
		out = append(out, &task{def: def, state: st})
	}
	return out
}

// task returns r's task with the given id. The caller holds e.mu.
func (r *run) task(id string) *task {
	for _, t := range r.tasks {
		if t.def.ID == id {
			return t
		}
	}
	return nil
}

// taskStates is the run's tasks as reported. The caller holds e.mu.
func (r *run) taskStates() []TaskState {
	out := make([]TaskState, 0, len(r.tasks))
	doomed := r.doomed()
	for _, t := range r.tasks {
		st := TaskState{ID: t.def.ID, Member: t.def.Member, Kind: t.def.Kind, Needs: slices.Clone(t.def.Needs), State: t.state, Reason: t.reason, Attempts: len(t.attempts) + t.prior, ImportedFrom: t.imported}
		st.BlockedForGood = t.state == ledger.TaskBlocked && doomed[t]
		st.Waits = r.waitsFor(t)
		st.setOwner(Crew{People: r.people}, t.def)
		if b := t.blocker; b != nil {
			st.Blocker = &Blocker{Reason: b.reason, Message: b.message, By: b.by, At: b.at}
		}
		for _, d := range t.holds {
			if d.n != 0 {
				st.Holds = append(st.Holds, TaskHold{ID: d.id(), Type: d.typ, State: d.state, Question: d.question})
			}
		}
		if n := len(t.attempts); n > 0 {
			as := r.attemptState(t.attempts[n-1])
			st.Attempt = &as
		}
		if res := t.result; res != nil {
			st.Result = &ResultState{Attempt: res.attempt, Commit: res.commit, Summary: res.summary, Issues: slices.Clone(res.issues), Verdict: res.verdict, Findings: slices.Clone(res.findings), DoneLines: slices.Clone(res.lines), At: res.at, Tests: slices.Clone(res.tests)}
		}
		out = append(out, st)
	}
	return out
}

// taskStateOf is t as reported. The caller holds e.mu.
func (r *run) taskStateOf(t *task) TaskState {
	return r.taskStates()[slices.Index(r.tasks, t)]
}

// attemptState is a as r reports it: with its preview, but for a run that
// is stopping, whose teardown has begun. The caller holds e.mu.
func (r *run) attemptState(a *attempt) AttemptState {
	as := attemptStateOf(a)
	as.Turn = a.turn.shown()
	if !r.stopping {
		as.Preview = a.preview
		if t := a.appTree(); t != nil {
			as.App = t.appNow().State
		}
		as.Previewing = a.previewing.previewing()
	}
	return as
}

// attemptStateOf is a as reported, without its preview. The caller holds
// e.mu.
func attemptStateOf(a *attempt) AttemptState {
	as := AttemptState{N: a.n, SessionID: a.sessionID, Worktree: a.worktree, Branch: a.branch, Start: a.start, Result: a.result, State: a.state, Stage: a.stage, Error: a.err, Where: string(a.where)}
	if !a.launchedAt.IsZero() {
		at := a.launchedAt
		as.StartedAt = &at
	}
	if !a.closedAt.IsZero() {
		at := a.closedAt
		as.EndedAt = &at
	}
	if c := a.checkpoint; c != nil {
		as.Checkpoint = c.api()
	}
	return as
}

// The rows changed since the last transition, marked by every change of
// state and drained by the next transition's snapshot (transition). The
// caller holds e.mu.

func (r *run) markTask(t *task) {
	if r.changedTasks == nil {
		r.changedTasks = map[*task]struct{}{}
	}
	r.changedTasks[t] = struct{}{}
}

func (r *run) markAttempt(a *attempt) {
	if r.changedAttempts == nil {
		r.changedAttempts = map[*attempt]struct{}{}
	}
	r.changedAttempts[a] = struct{}{}
}

func (r *run) markRun() { r.runChanged = true }

// dirty reports whether a change waits for a commit. The caller holds e.mu.
func (r *run) dirty() bool {
	return r.runChanged || len(r.changedTasks) > 0 || len(r.changedAttempts) > 0 || len(r.pendingEvents) > 0 || len(r.pendingMore) > 0 || len(r.pendingLast) > 0 || r.committing
}

// snapshot is what one transition writes: the rows of what changed, as
// they were when it was taken.
type snapshot struct {
	run *ledger.RunRow
	// create says run is the run's first row (CreateRun), the run not yet
	// in the ledger.
	create   bool
	tasks    []ledger.TaskRow
	attempts []ledger.AttemptRow
	ts       []*task
	as       []*attempt
	// held are the ready rows among tasks whose reason names a decision
	// not yet numbered (decisions.go: heldRow): the commit that opens it
	// writes them again with its number (renumber).
	held []heldRow
}

// drain takes the rows changed since the last transition, in the run's
// order, and clears the marks. The caller holds e.mu.
func (r *run) drain() snapshot {
	var s snapshot
	if r.runChanged {
		row := r.runRow(r.crewJSON)
		s.run = &row
		r.runChanged = false
	}
	for _, t := range r.tasks {
		if _, ok := r.changedTasks[t]; ok {
			s.tasks = append(s.tasks, r.taskRow(t))
			s.ts = append(s.ts, t)
			if h, ok := unnumbered(t, len(s.tasks)-1); ok {
				s.held = append(s.held, h)
			}
		}
		for _, a := range t.attempts {
			if _, ok := r.changedAttempts[a]; ok && !a.provisional {
				s.attempts = append(s.attempts, r.attemptRow(a))
				s.as = append(s.as, a)
			}
		}
	}
	clear(r.changedTasks)
	clear(r.changedAttempts)
	return s
}

// write puts the snapshot's rows: the run before its tasks, the tasks
// before their attempts.
func (s snapshot) write(tx LedgerTx) error {
	if s.run != nil {
		put := tx.PutRun
		if s.create {
			put = tx.CreateRun
		}
		if err := put(*s.run); err != nil {
			return err
		}
	}
	for _, row := range s.tasks {
		if err := tx.PutTask(row); err != nil {
			return err
		}
	}
	for _, row := range s.attempts {
		if err := tx.PutAttempt(row); err != nil {
			return err
		}
	}
	return nil
}

// undo marks the snapshot's rows changed again, for the next transition,
// after a commit that failed. The caller holds e.mu.
func (s snapshot) undo(r *run) {
	if s.run != nil {
		r.markRun()
	}
	for _, t := range s.ts {
		r.markTask(t)
	}
	for _, a := range s.as {
		r.markAttempt(a)
	}
}

// event is one event of a transaction.
type event struct {
	kind    string
	payload map[string]any
}

// tx is what a transaction's change adds to its rows: its events, and
// rows of its own (a check's) written by more.
type tx struct {
	events []event
	more   func(LedgerTx) error
	// last, when set, writes after the events: rows whose own events
	// follow the change's (a run's gates after run.created). done, when
	// set, runs under e.mu once the transaction has committed, before
	// anything else reads the run: what the commit answered (a decision's
	// id) goes into the engine's state there. A change refused with no
	// undo keeps both for the commit that writes it (r.pendingLast,
	// r.pendingDone).
	last func(LedgerTx) error
	done func()
}

// giveUp is the undo of a change its caller gives up when its commit is
// refused, with no state of its own to put back: its events are dropped
// with it rather than written by the next commit (transact).
func giveUp() {}

// writable is events as the ledger takes them: an event whose payload
// encodes to more than ledger.MaxPayload becomes a note of its size (with
// what of a receipt's identity it names: its task, attempt, check or id,
// phase and k), which always fits.
func writable(events []event) []event {
	out, cloned := events, false
	for i, ev := range events {
		b, err := json.Marshal(ev.payload)
		if err == nil && len(b) <= ledger.MaxPayload {
			continue
		}
		if !cloned {
			out, cloned = slices.Clone(events), true
		}
		note := map[string]any{"oversized": len(b)}
		if err != nil {
			note = map[string]any{"unencodable": session.CleanMessage(err.Error())}
		}
		for _, k := range []string{"task", "attempt", "check", "phase", "id", "k"} {
			if v, ok := ev.payload[k]; ok {
				note[k] = v
			}
		}
		out[i] = event{ev.kind, note}
	}
	return out
}

// ev is a transaction of one event.
func ev(kind string, payload map[string]any) tx {
	return tx{events: []event{{kind, payload}}}
}

// transact makes one change of r and records it: under r.txMu, mutate
// runs under e.mu and changes the state (marking what it changes), the
// rows changed are snapshotted there (drain), and the commit follows
// without e.mu. A run's transactions thus commit in the order their
// changes were made, each carrying the state as it was then, and no other
// transaction takes a change's rows. On failure the snapshot's rows are
// marked again for the next transaction (those of earlier failures among
// them), undo, when given, puts this change's state back under e.mu and
// drops its events, and an end pending stays pending; with no undo the
// state stays ahead and its events and rows of its own (more) are kept
// with its rows before txMu is let go (r.pendingEvents, r.pendingMore),
// for the next commit, whoever's, to write first, so the ledger never
// holds part of a change; the
// caller pauses the run's dispatch where it must (afterTransact). A
// caller that gives the change up when its commit fails (a check not run
// when its start was not recorded) passes giveUp, and its events go. Every event is measured as it is made (writable): one
// the ledger would refuse becomes a bounded note, so no event fails every
// commit after it. A change that sets the run's outcome reports the end
// once committed. Nothing is written for a change that changed nothing.
func (e *Engine) transact(ctx context.Context, r *run, mutate func() tx, undo func()) error {
	return e.commit(ctx, r, notFirst, nil, mutate, undo)
}

// transactJudged is transact for a change the ledger's rows judge first:
// judge reads them in the change's own transaction, under the ledger's
// lock, before mutate runs, so nothing the engine holds in memory stands
// in for them and no other writer comes between the judgement and the
// change's rows (#637, review round 2). A refusal of judge's, or a
// failure of the ledger's before mutate ran, comes back as errUnmade:
// nothing of the run changed, nothing is carried, and nothing need be
// paused. The order of the locks is the continuation move's: r.txMu, the
// ledger's, then e.mu.
func (e *Engine) transactJudged(ctx context.Context, r *run, judge func(LedgerTx) error, mutate func() tx, undo func()) error {
	return e.commit(ctx, r, notFirst, judge, mutate, undo)
}

// errWroteNothing is a judged change that wrote nothing: its transaction is
// rolled back, and the change committed as one that changed nothing.
var errWroteNothing = errors.New("the change wrote nothing")

// errUnmade is a judged change's transaction that ended before its change
// was made (transactJudged): its judge's refusal, the ledger's failure, or
// the run's state refusing any change (errLaunching). The run is as it
// was.
type errUnmade struct{ err error }

func (u errUnmade) Error() string { return u.err.Error() }
func (u errUnmade) Unwrap() error { return u.err }

// transactFirst is transact for a change that may be a managed run's first
// transaction: its launch's (run.created), its continuation's
// (run.continued) and its stop's, a run stopped before its launch was
// recorded. Every other change of a run whose row is not yet the ledger's
// (unrecorded) is refused (errLaunching) before it is made: a command
// taken before run.created would dispatch tasks before the prerequisites
// were armed, or before a continuation's history was installed.
//
// A continuation's first transaction is its own (transactContinued): a
// change that may be some run's first is refused for a continuation not
// yet committed, as of no such run.
func (e *Engine) transactFirst(ctx context.Context, r *run, mutate func() tx, undo func()) error {
	return e.commit(ctx, r, anyFirst, nil, mutate, undo)
}

// transactContinued is transactFirst for a continuation's own first
// transaction (startContinued), the only change that writes a
// continuation not yet committed (run.continuation).
func (e *Engine) transactContinued(ctx context.Context, r *run, mutate func() tx, undo func()) error {
	return e.commit(ctx, r, continuedFirst, nil, mutate, undo)
}

// firstTx says which first transaction a change may be (commit).
type firstTx int

const (
	// notFirst: a change of a run whose first transaction committed.
	notFirst firstTx = iota
	// anyFirst: a launch's first transaction, or a stop's of a run whose
	// launch is not recorded (transactFirst).
	anyFirst
	// continuedFirst: a continuation's own (transactContinued).
	continuedFirst
)

// errLaunching refuses a change of a managed run whose launch is not
// recorded yet (transactFirst): a conflict with the run's state, as a
// command on a task not in a state for it is.
var errLaunching = fmt.Errorf("%w: the run's launch is not recorded yet, and it takes no change before it is", ErrTaskState)

// errNeverMade refuses a change of a continuation that is not made: its
// first transaction not committed, or never to be (discarded).
var errNeverMade = fmt.Errorf("%w: the continuation is not made", ErrRunNotFound)

// commit is transact, transactFirst or transactContinued as first says,
// and transactJudged when judge is.
func (e *Engine) commit(ctx context.Context, r *run, first firstTx, judge func(LedgerTx) error, mutate func() tx, undo func()) error {
	if e.ledger == nil {
		return ErrNoLedger
	}
	r.txMu.Lock()
	defer r.txMu.Unlock()
	return e.commitHeld(ctx, r, first, judge, mutate, undo)
}

// commitHeld is commit for a caller that holds r.txMu already: one that
// reads the ledger before its change, and must have no transaction of the
// run between that read and the change (supersede).
func (e *Engine) commitHeld(ctx context.Context, r *run, first firstTx, judge func(LedgerTx) error, mutate func() tx, undo func()) error {
	if e.ledger == nil {
		return ErrNoLedger
	}
	var (
		events                             []event
		more, last, laterMore, pendingMore []func(LedgerTx) error
		pendingLast                        []func(LedgerTx) error
		done, laterDone, pendingDone       []func()
		pending                            []event
		snap                               snapshot
		made                               bool
		// settledWas is the compare run's settled set before this
		// change's compare step: put back when an undone change fails.
		settledWas []SettledCandidate
	)
	// prepare makes the change and takes what its commit writes, under
	// e.mu: false when there is nothing to write.
	prepare := func() (bool, error) {
		if r.unrecorded() && first == notFirst {
			return false, errLaunching
		}
		if r.foreign {
			// Its id is another run's: nothing of it is written again.
			return false, fmt.Errorf("%w: %s", ErrRunExists, r.id)
		}
		if r.discarded {
			// A continuation whose first transaction did not commit, or
			// one a Stop unmade before it did: nothing of it is written
			// (discard, unmake).
			return false, fmt.Errorf("%w: %s", errNeverMade, r.id)
		}
		if r.unrecorded() && r.continuation && first != continuedFirst {
			// Nothing but its own first transaction writes a continuation
			// not yet committed: it is no run yet for anyone else.
			return false, fmt.Errorf("%w: %s", errNeverMade, r.id)
		}
		made = true
		t := mutate()
		if r.compare != nil {
			// The lanes as the change left them, before its ended work:
			// compare.settled is written with the change that ends the
			// last lane, after the change's own events.
			settledWas = r.cmp.settled
			e.compareStep(r)
			t.events = append(t.events, r.cmp.events...)
			r.cmp.events = nil
		}
		// What the change left with no work under it ends with it (I11), and
		// the decisions it changed write with it (decisions_wait.go).
		e.endedWork(r)
		// The change that settles the run records its end (finishedEvent).
		t.events = append(t.events, finishedEvent(r)...)
		laterMore, laterDone = r.dec.more, r.dec.done
		r.dec.more, r.dec.done = nil, nil
		snap = r.drain()
		if r.previewOnly {
			// A preview-only context mirrors its run's rows from the ledger,
			// which are the truth: it writes its previews' rows, events and
			// receipts, never a row of the run, its tasks or its attempts.
			snap = snapshot{}
		}
		pending, pendingMore, pendingLast, pendingDone = r.pendingEvents, r.pendingMore, r.pendingLast, r.pendingDone
		r.pendingEvents, r.pendingMore, r.pendingLast, r.pendingDone = nil, nil, nil, nil
		events = append(slices.Clip(pending), writable(t.events)...)
		more = slices.Clip(pendingMore)
		if t.more != nil {
			more = append(more, t.more)
		}
		more = append(more, laterMore...)
		last = slices.Clip(pendingLast)
		if t.last != nil {
			last = append(last, t.last)
		}
		done = slices.Clip(pendingDone)
		if t.done != nil {
			done = append(done, t.done)
		}
		done = append(done, laterDone...)
		if len(events) == 0 && len(more) == 0 && len(last) == 0 && snap.run == nil && len(snap.tasks) == 0 && len(snap.attempts) == 0 {
			return false, nil
		}
		if r.unrecorded() {
			// The run's first transaction, or one after a first that the
			// ledger refused for another reason: it writes the run's row
			// first, with an insert that refuses an id the ledger has, so
			// nothing of it (an event, a row of its own) lands on another
			// run's row.
			if snap.run == nil {
				row := r.runRow(r.crewJSON)
				snap.run = &row
			}
			snap.create = true
		}
		r.committing = true
		return true, nil
	}
	if judge == nil {
		e.mu.Lock()
		ok, err := prepare()
		e.mu.Unlock()
		if !ok {
			return err
		}
	}
	r.numbered = map[*decision]int64{}
	defer func() { r.numbered = nil }()
	rev, err := e.ledger.Transition(ctx, r.id, func(ltx LedgerTx) error {
		if judge != nil {
			if err := judge(ltx); err != nil {
				return errUnmade{err}
			}
			e.mu.Lock()
			ok, err := prepare()
			e.mu.Unlock()
			switch {
			case err != nil:
				return errUnmade{err}
			case !ok:
				return errUnmade{errWroteNothing}
			}
		}
		if err := snap.write(ltx); err != nil {
			return err
		}
		for _, write := range more {
			if err := write(ltx); err != nil {
				return err
			}
		}
		for _, ev := range events {
			if err := ltx.Event(ev.kind, ev.payload); err != nil {
				return err
			}
		}
		for _, write := range last {
			if err := write(ltx); err != nil {
				return err
			}
		}
		// The held rows again, naming the decisions this commit opened by
		// their numbers: the snapshot's rows, so the state they write is
		// the newest the run has, a carried change's included (#635,
		// review round 2).
		return snap.renumber(ltx, r.numbered)
	})
	if judge != nil {
		// Refused or failed before the change was made: nothing of the run
		// changed. A change that wrote nothing commits nothing either.
		if um := (errUnmade{}); errors.As(err, &um) {
			if errors.Is(um.err, errWroteNothing) {
				return nil
			}
			return um
		}
		if err != nil && !made {
			return errUnmade{err}
		}
	}
	e.mu.Lock()
	r.committing = false
	if err != nil {
		if snap.create && (errors.Is(err, ErrRunExists) || errors.Is(err, ledger.ErrOpExists)) {
			// Its id is another run's, or its operation id names another
			// run: nothing of it is written again, and it goes.
			r.foreign = true
		}
		snap.undo(r)
		// Carried whole: the rows of its own, those after its events and
		// what runs once they are written (a decision's number, an
		// answer's line queued), so a change the next commit writes is
		// finished as if its own had (#635, review round 1).
		r.pendingEvents, r.pendingMore, r.pendingLast, r.pendingDone = events, more, last, done
		if undo != nil {
			undo()
			// The change undone, its compare step is too: the next change
			// settles the lanes as they are then.
			r.cmp.settled = settledWas
			// The change's decisions are never put back: one closed has its
			// holds released and its line withdrawn, one opened its holds
			// made (decisions_wait.go). Their writes and what follows them
			// are carried as a change with no undo is, so the engine and
			// the ledger agree once the next commit writes them (#636,
			// review round 1). A change with an undo ends no work, so what
			// endedWork closed in it stays closed for its own reasons.
			r.pendingEvents, r.pendingMore, r.pendingLast, r.pendingDone = pending, slices.Concat(pendingMore, laterMore), pendingLast, slices.Concat(pendingDone, laterDone)
			// Its own run.finished is undone with it; one carried from
			// before stays made.
			r.endTold = slices.ContainsFunc(pending, func(ev event) bool { return ev.kind == "run.finished" })
		}
		e.mu.Unlock()
		return err
	}
	// The greater: a continuation's mark moves a run's revision outside
	// the run's own transactions (startContinued reads it back).
	r.revision = max(r.revision, rev)
	// Its run.finished, if it made one, is written (finishedEv).
	r.endTold = false
	if snap.run != nil {
		r.ledgerOutcome = snap.run.Outcome
	}
	// The run's first transaction committed (a continuation's too): a
	// context provider is told of its base, once the engine's lock is let
	// go below.
	var noteBase func(ext.CommitNote)
	if snap.create {
		r.created = true
		noteBase = e.commitNotes
	}
	for _, f := range done {
		f()
	}
	r.written(snap)
	r.touch()
	if r.endPending {
		r.endPending = false
		e.noteEndLater(r)
		if r.stoppedAt == nil && r.outcome != ledger.OutcomeFailed {
			e.letGo(r)
		}
	}
	// The attempts whose cancel this commit made durable: their contexts
	// end (a check or a setup under way with them) and their sessions go.
	for _, cancel := range r.pendingCancels {
		cancel()
	}
	r.pendingCancels = nil
	// The trees whose end this commit wrote let go of their ports now, and
	// no sooner (steps.go: releaseEnded).
	e.releaseEnded(r)
	// The trees of the attempts this commit closed end now (steps.go), and
	// the prerequisites it armed start.
	e.startTrees(r)
	if r.prereqStart {
		r.prereqStart = false
		e.startPrerequisites(r)
	}
	stops := r.pendingStops
	r.pendingStops = nil
	base := r.base
	e.mu.Unlock()
	noteCommit(noteBase, ext.CommitNote{Run: r.id, Kind: ext.CommitBase, Commit: base, At: time.Now().UTC()})
	for _, id := range stops {
		if l, ok := e.lookup(id); ok {
			go stopLocal(l)
		}
	}
	return nil
}

// pumpLocked dispatches the ready tasks on the state as committed: under
// r.txMu, so no transaction is between its change and its commit while
// the dispatch decides. The caller holds neither lock.
func (e *Engine) pumpLocked(r *run) {
	r.txMu.Lock()
	e.mu.Lock()
	e.pump(r)
	e.mu.Unlock()
	r.txMu.Unlock()
}

// afterTransact takes a transaction's outcome for what rests on it:
// committed, the ready tasks are dispatched; failed, the run's dispatch
// pauses until a person looks, the run log says why, and the pause's own
// commit carries the change's rows. A change refused because the run's
// launch was not recorded yet (errLaunching) is no failure of the
// ledger's and pauses nothing (pauseFor). It reports whether the change
// is durable now, by the one commit or the other: a side effect that
// must follow the change (a session stopped) waits for that. The caller
// holds neither lock.
func (e *Engine) afterTransact(r *run, err error) (durable bool) {
	if err == nil {
		e.pumpLocked(r)
		return true
	}
	return e.pauseFor(r, err) == nil
}

// pauseFor pauses the run's dispatch after the ledger refused a
// transaction, in a transaction that carries what the refused one could
// not. A change refused before it was made, the run's launch not recorded
// yet (errLaunching), is not the ledger's refusal: nothing of it waits to
// be written, and the launch may have committed since, so a pause now
// would stall a run launched whole. It pauses nothing and is returned:
// the change is not durable. The caller holds neither lock.
func (e *Engine) pauseFor(r *run, err error) error {
	if errors.Is(err, errLaunching) {
		return err
	}
	return e.transact(context.Background(), r, func() tx {
		return pausedTx(e.pauseDispatch(r, err), err)
	}, nil)
}

// pauseDispatch pauses the run's dispatch after the ledger refused a
// transaction: nothing starts until a person unpauses it; it reports
// whether it paused. A transaction the run's own stop cancelled (the
// refusal is the cancellation: an attempt's line recorded as the stop
// lands) pauses nothing: nothing dispatches in a run that stops, and the
// pause would be written into its row for its continuation to inherit,
// which then never dispatched (#367). A refusal that is no cancellation,
// the stop under way or not, pauses as ever: the ledger failed for real,
// and the continuation of a run that stopped so starts paused, for a
// person to look at (Codex's review of #367). The caller holds e.mu.
func (e *Engine) pauseDispatch(r *run, err error) bool {
	if errors.Is(err, errLaunching) {
		// Refused before it was made: no failure of the ledger's (pauseFor).
		return false
	}
	if r.ctx.Err() != nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
		r.note(session.ActivityStatus, "the ledger did not record the run's state as it stopped: %v", err)
		return false
	}
	why := session.CleanMessage("the ledger could not record the run's state: " + err.Error())
	if !r.paused || r.pausedWhy != why {
		r.paused, r.pausedWhy = true, why
		r.markRun()
	}
	r.note(session.ActivityError, "scheduling paused: %s", why)
	return true
}

// pausedTx is the transaction's events after pauseDispatch: the pause's,
// when it paused; none when the run's stop made the pause moot.
func pausedTx(paused bool, err error) tx {
	if !paused {
		return tx{}
	}
	return ev("run.paused", map[string]any{"paused": true, "why": session.CleanMessage(err.Error())})
}

// finishedEv is run.finished with the run's outcome, noted as made for
// the change under way (endTold): every change that records the run's end
// makes its event here. The caller holds e.mu, in a transaction's change.
func (r *run) finishedEv() event {
	r.endTold = true
	return event{"run.finished", map[string]any{"outcome": r.outcome}}
}

// finishedEvent is run.finished with the run's outcome when the change has
// set an outcome the run's last committed row does not have yet
// (ledgerOutcome) and no run.finished is made for it (endTold, its own or
// one a refused commit carried): every change that settles a run records
// its end, whichever closed its last task (a submitted result's decision,
// an attempt's session that ended, a dispatch that failed, a park, a pump
// that found no attempt left, a continuation). The caller holds e.mu, in a
// transaction's change.
func finishedEvent(r *run) []event {
	if r.previewOnly || r.outcome == "" || r.ledgerOutcome != "" || r.endTold {
		return nil
	}
	return []event{r.finishedEv()}
}

// settleRun derives the run's outcome once every task is terminal and,
// the first time it is, says so; the end is reported once the change is
// committed (transact). The caller holds e.mu, in a transaction's change.
func (e *Engine) settleRun(r *run) {
	if r.outcome != "" {
		return
	}
	if r.selectionHolds() {
		// A comparison with no applied selection settles in its compare
		// step alone, and not while its selection is open or answered
		// (compare_select.go): no outcome, run.finished or end before the
		// record that the change ending the last lane opens.
		return
	}
	r.settle()
	if r.outcome != "" {
		r.markRun()
		r.endPending = true
		r.note(session.ActivityStatus, "every task is done: the run %s", r.outcome)
		if r.prereqs > 0 && r.prereqCancel != nil {
			// A generation of the prerequisites in flight ends with the
			// commit that finishes the run: its step is killed, recorded
			// interrupted, and the run is held until its last commit.
			r.pendingCancels = append(r.pendingCancels, r.prereqCancel)
		}
	}
}

// settle derives the run's outcome once every task is terminal: succeeded
// when all succeeded, cancelled when one was cancelled and none failed,
// failed otherwise; "" while a task is not terminal. The caller holds e.mu.
func (r *run) settle() {
	r.setOutcome(r.outcomeNow())
}

// outcomeNow is the outcome settle derives. The caller holds e.mu.
func (r *run) outcomeNow() string {
	failed, cancelled := false, false
	doomed := r.doomed()
	for _, t := range r.tasks {
		switch t.state {
		case ledger.TaskSucceeded:
			if t.result.testing() || r.untested(t) {
				return ""
			}
		case ledger.TaskFailed:
			if t.asks() {
				return ""
			}
			failed = true
		case ledger.TaskCancelled:
			cancelled = true
		case ledger.TaskBlocked:
			// Blocked for good behind a failed or cancelled need, or still
			// waiting: told apart by the needs.
			if !doomed[t] {
				return ""
			}
		default:
			return ""
		}
	}
	switch {
	case failed:
		return ledger.OutcomeFailed
	case cancelled:
		return ledger.OutcomeCancelled
	}
	return ledger.OutcomeSucceeded
}

// setOutcome sets r's outcome, and with it the moment the run finished
// (finishedAt): set when an outcome is first set, kept while it stands,
// whatever is logged or ends after, and none once the run is reopened. The
// caller holds e.mu.
func (r *run) setOutcome(outcome string) {
	switch {
	case outcome == "":
		r.finishedAt = time.Time{}
	case r.outcome == "" || r.finishedAt.IsZero():
		r.finishedAt = time.Now().UTC()
	}
	r.outcome = outcome
}

// doomed is, for every task, whether it waits behind a need that failed or
// was cancelled, or behind one so doomed (doomedAmong). The caller holds
// e.mu.
func (r *run) doomed() map[*task]bool {
	needs, states := make([][]string, len(r.tasks)), make([]string, len(r.tasks))
	for i, t := range r.tasks {
		needs[i], states[i] = t.def.Needs, t.state
		if t.asks() {
			states[i] = ledger.TaskRunning // a person may still take it
		}
	}
	d := doomedAmong(needs, states, func(id string) int { return slices.IndexFunc(r.tasks, func(t *task) bool { return t.def.ID == id }) })
	out := make(map[*task]bool, len(r.tasks))
	for i, t := range r.tasks {
		out[t] = d[i]
	}
	return out
}

// doomedAmong is, for each of a run's tasks (its needs and its state, a
// need named by index, -1 for none), whether it waits behind a need that
// failed, was cancelled or is not there, or behind a blocked one so
// doomed: each task and need visited once, so a dense graph costs its
// edges. The engine's run (doomed) and a record as the ledger has it
// (markBlockedForGood) are judged by this one rule.
func doomedAmong(needs [][]string, states []string, index func(string) int) []bool {
	out := make([]bool, len(needs))
	seen := make([]bool, len(needs))
	var visit func(i int) bool
	visit = func(i int) bool {
		if seen[i] {
			return out[i]
		}
		seen[i] = true // a cycle (none passes validation) resolves as not doomed
		d := false
		for _, n := range needs[i] {
			j := index(n)
			if j < 0 {
				d = true
				break
			}
			switch states[j] {
			case ledger.TaskFailed, ledger.TaskCancelled:
				d = true
			case ledger.TaskBlocked:
				d = visit(j)
			}
			if d {
				break
			}
		}
		out[i] = d
		return d
	}
	for i := range needs {
		visit(i)
	}
	return out
}

// markBlockedForGood sets each task's BlockedForGood as taskStates does,
// by doomedAmong over the tasks as given: a record written again as the
// ledger has the run (Recovered).
func markBlockedForGood(tasks []TaskState) {
	needs, states := make([][]string, len(tasks)), make([]string, len(tasks))
	for i, t := range tasks {
		needs[i], states[i] = t.Needs, t.State
		if t.Asks() {
			states[i] = ledger.TaskRunning
		}
	}
	d := doomedAmong(needs, states, func(id string) int { return slices.IndexFunc(tasks, func(t TaskState) bool { return t.ID == id }) })
	for i := range tasks {
		tasks[i].BlockedForGood = tasks[i].State == ledger.TaskBlocked && d[i]
	}
}

// ready marks the blocked tasks whose needs all have results ready, and
// says what blocks the others. The caller holds e.mu.
func (r *run) ready() {
	var doomed map[*task]bool
	for _, t := range r.tasks {
		if t.state != ledger.TaskBlocked {
			continue
		}
		waiting := []string{}
		for _, n := range t.def.Needs {
			if need := r.task(n); need == nil || need.state != ledger.TaskSucceeded || r.untested(need) {
				waiting = append(waiting, n)
			}
		}
		if doomed == nil {
			doomed = r.doomed()
		}
		state, reason := ledger.TaskReady, holdWords(t)
		switch {
		case len(waiting) == 0:
		case doomed[t]:
			state, reason = ledger.TaskBlocked, "needs "+strings.Join(waiting, ", ")+", which will not succeed"
		default:
			state, reason = ledger.TaskBlocked, "needs "+strings.Join(waiting, ", ")
		}
		if state != t.state || reason != t.reason {
			t.state, t.reason = state, reason
			r.markTask(t)
		}
	}
}

// activeAttempt is a member's attempt in flight, nil for none. The caller
// holds e.mu.
func (r *run) activeAttempt(m *member) *attempt {
	for _, t := range r.tasks {
		if a := t.active(); a != nil && a.m == m {
			return a
		}
	}
	return nil
}

// active is t's attempt in flight, nil for none.
func (t *task) active() *attempt {
	if n := len(t.attempts); n > 0 {
		if a := t.attempts[n-1]; a.closedAt.IsZero() {
			return a
		}
	}
	return nil
}

// inputs are the results t starts from, in the order of its needs: the
// first is the commit its worktree is made at. The caller holds e.mu.
func (r *run) inputs(t *task) []input {
	var out []input
	for i, n := range t.def.Needs {
		if slices.Contains(t.def.Needs[:i], n) {
			continue // a crew saved before needs could repeat: each once
		}
		need := r.task(n)
		if need == nil || need.result == nil {
			continue
		}
		branch, commit := need.result.branch, need.result.commit
		for _, a := range need.attempts {
			if a.n == need.result.attempt {
				branch = a.branch
			}
		}
		if commit == "" {
			// A review submits no commit: its result is its verdict on its
			// candidate, which is what a task needing it starts from and
			// descends from (#351).
			commit = need.result.reviewed
		}
		out = append(out, input{task: n, attempt: need.result.attempt, commit: commit, summary: need.result.summary, branch: branch, verdict: need.result.verdict})
	}
	return out
}

// startCommit is where t's next attempt starts: the result of its last
// attempt when that failed a check (the work is kept; the task file says
// what failed), where the last attempt started when its result was
// refused before its checks ran (refusedBeforeChecks: no tree to build
// on; the task file names the result's branch), else its first need's
// result, else the run's base. An attempt a withdrawal took back is not
// the last (lastKept): its work rested on an input since changed.
func (r *run) startCommit(t *task) string {
	if t.repair != nil && t.repair.start != "" {
		return t.repair.start
	}
	if t.repair != nil && t.repair.commit != "" {
		return t.repair.commit
	}
	if t.def.Kind == TaskReview {
		// A review always starts at its candidate, whatever its attempts
		// did: its result is its verdict on that commit.
		for _, in := range r.inputs(t) {
			if in.commit != "" {
				return in.commit
			}
		}
		return r.base
	}
	if u := t.unusable; u != nil && u.n == t.lastN() && t.kept(u.n) && u.next != "" {
		// After an attempt whose worktree could not be made usable: where
		// it started, as if it had not been made, or, when it refused a
		// checkpoint, where the checkpointed attempt started (steps.go).
		return u.next
	}
	if last := t.lastKept(); last != nil {
		if last.state == ledger.AttemptFailed && last.result != "" && refusedBeforeChecks(last.stage) && last.start != "" {
			return last.start
		}
		if last.state == ledger.AttemptFailed && last.result != "" {
			return last.result
		}
		if last.state == ledger.AttemptFailed && last.result == "" && last.checkpoint != nil && last.checkpoint.commit != "" {
			// Failed without a result (its session went): its work up to
			// the checkpoint is kept. A withdrawn or cancelled attempt's
			// checkpoint rested on an input since changed: not used.
			return last.checkpoint.commit
		}
	} else if t.refused != nil && t.kept(t.refused.n) {
		// A continuation's first attempt after a refused result: where
		// that attempt started.
		return t.refused.start
	} else if t.checkpoint != nil && t.checkpoint.commit != "" && t.kept(t.checkpoint.n) {
		// A continuation's first attempt: where the last one got to.
		return t.checkpoint.commit
	}
	for _, in := range r.inputs(t) {
		if in.commit != "" {
			return in.commit
		}
	}
	return r.base
}

// refusedBeforeChecks reports whether an attempt that failed at stage had
// its result refused before any check ran: its checkout was refused (a
// link out of the tree, a commit git would not check out), its project
// manifest could not be resolved there, or one of its phases failed or
// changed tracked files there (setup, a service, a probe, the ready phase
// as a whole). An attempt made at that result fails the same way before
// its agent can do anything: the manifest makes its worktree usable before
// the launch. "setup" alone is the stage main wrote for the whole phase.
func refusedBeforeChecks(stage string) bool {
	switch stage {
	case "checkout", "setup", "manifest", "ready":
		return true
	}
	return strings.HasPrefix(stage, "setup ") || strings.HasPrefix(stage, "service ") || strings.HasPrefix(stage, "ready ")
}

// pump dispatches the ready tasks, in plan order, while the run takes
// them: fewer than maxActiveAttempts in flight, the member free, the task
// within its attempts, the run neither stopping nor paused. The caller
// holds e.mu, and has committed the state the dispatch rests on; the
// dispatches run on goroutines of their own.
func (e *Engine) pump(r *run) {
	if r.managed {
		// A Check again's verification, whatever the pause.
		e.startRechecks(r)
	}
	if !r.managed || r.holdsStarts() || r.paused || r.prereq != prereqPassed || r.ctx.Err() != nil || r.waiting() != "" {
		// Nothing is dispatched until the prerequisites passed, whatever
		// pumps the run meanwhile (steps.go), nor while the run waits for
		// room to begin (room.go).
		return
	}
	r.ready()
	// spent says a task failed here for its attempts spent: its change is
	// committed on a commit of its own (commitSpent), once per pump.
	spent := false
	for i, t := range r.tasks {
		if r.active >= maxActiveAttempts {
			// An attempt that waits with its turn ended gives up its slot
			// to a ready task (I12).
			e.parkForSlot(r, i)
			break
		}
		if t.state != ledger.TaskReady && !r.untested(t) {
			continue
		}
		if len(t.holds) > 0 {
			// Held by a decision (decisions.go): not dispatched until its
			// answer is applied; its reason says which (holdReason).
			continue
		}
		if r.ungated(t) {
			// A plan decision names it and the run chain has not released
			// it: never dispatched without a hold, asked again (I14).
			e.regateLater(r)
			continue
		}
		m := r.member(t.def.Member)
		if m == nil {
			continue
		}
		if r.untested(t) {
			t.candidate, t.result, t.imported = t.result.again, nil, ""
		}
		if t.candidate != nil && !t.kept(t.candidate.n) {
			t.candidate = nil // its input withdrawn since: never verified
		}
		if t.candidate != nil {
			// A continuation's result to verify again: no session, so the
			// member's own attempt elsewhere does not matter.
			e.reverify(r, t, m)
			continue
		}
		if a := r.activeAttempt(m); a != nil {
			// Its member's attempt that waits with its turn ended gives up
			// the member (I12).
			e.parkFor(r, a, t)
			continue
		}
		if len(t.attempts)+t.prior >= maxAttemptsPerTask+t.extra {
			t.state, t.reason = ledger.TaskFailed, fmt.Sprintf("%d attempts made; retry it to allow one more", len(t.attempts)+t.prior)
			r.markTask(t)
			e.settleRun(r)
			if !spent {
				spent = true
				e.commitSpent(r)
			}
			continue
		}
		ctx, cancel := context.WithCancel(r.ctx)
		a := &attempt{t: t, m: m, n: t.next(), state: ledger.AttemptReserved, ctx: ctx, cancel: cancel, reservedAt: time.Now().UTC(), inputs: r.inputs(t), start: r.startCommit(t), provisional: true,
			where: r.rt.Where()}
		t.attempts = append(t.attempts, a)
		t.state, t.reason = ledger.TaskRunning, ""
		r.active++
		r.markTask(t)
		r.markAttempt(a)
		r.starts.Add(1)
		r.note(session.ActivityStatus, "task %s: attempt %d reserved for %s", t.def.ID, a.n, m.def.Name)
		go e.dispatch(ctx, r, a)
	}
}

// commitSpent commits what the pump changed by itself when it failed a
// task whose attempts are spent: the task's row, the run's outcome if that
// settled it, and its run.finished (finishedEvent), so that no settlement
// waits in memory for a commit that may never come. It is a transaction of
// its own on a goroutine, counted among the run's starts, as the pump's
// dispatches are: the pump's caller holds the run's transaction lock and
// e.mu, which the commit takes once the caller has let them go; nothing
// the pump's caller does waits for it. A change another commit wrote
// first leaves it nothing to write. The caller holds e.mu, in pump.
func (e *Engine) commitSpent(r *run) {
	r.starts.Add(1)
	hook := e.beforeSpentCommit
	go func() {
		defer r.starts.Done()
		if hook != nil {
			hook(r.id)
		}
		err := e.transact(context.Background(), r, func() tx { return tx{} }, nil)
		e.afterTransact(r, err)
	}()
}

// noteEndLater reports the run's end (OnEnd) once the caller has let go
// of e.mu.
func (e *Engine) noteEndLater(r *run) {
	go e.noteEnd(r.id)
}

// startManaged begins a managed run: its base is the commit the launch
// pinned (prepare), its first transition records the run and its tasks
// and arms its prerequisites, which start once that is committed and
// answer later: the launch does not wait for them. The ready tasks are
// dispatched once they passed, at once without any. An error is the
// launch's.
func (e *Engine) startManaged(ctx context.Context, r *run) error {
	ungate := func() {}
	if err := e.transactFirst(ctx, r, func() tx {
		r.markRun()
		for _, t := range r.tasks {
			r.markTask(t)
		}
		r.armPrerequisites()
		payload := map[string]any{"base": r.base, "tasks": len(r.tasks), "conductor": version.String()}
		if r.pkg != nil {
			// Launched from a ticket (LaunchPlanned): which, and the
			// package's digest, which its row keeps the bytes of.
			payload["ticket"], payload["digest"] = r.pkg.p.Ticket.Key, r.pkg.digest
		}
		out := ev("run.created", payload)
		if r.origin != nil {
			// A provider's launch: its origin, with the run's first row,
			// before any attempt can start; its deadline the engine's
			// clock's now plus its limit.
			r.origin.RunID = r.id
			r.origin.Deadline = deadlineOf(e.now(), r.origin.LimitSeconds)
			row := *r.origin
			out.more = func(ltx LedgerTx) error { return ltx.PutOrigin(row) }
		}
		// The plan revision's gates, with their tasks' rows (O2).
		var gates tx
		gates, ungate = e.openGates(r)
		out.last, out.done = gates.last, gates.done
		return out
	}, func() { ungate() }); err != nil {
		return err
	}
	e.watchDeadline(r)
	e.pumpLocked(r)
	return nil
}

// recordStop ends a managed run's attempts in flight as stopped and
// writes the stop: the attempts, their tasks, the run's row; the end is
// told once it is committed. The caller does not hold e.mu; the run is
// stopped. The error is the ledger's refusal: the stop stays pending.
func (e *Engine) recordStop(r *run) error {
	return e.transactFirst(context.Background(), r, func() tx {
		n := 0
		for _, t := range r.tasks {
			if a := t.active(); a != nil {
				e.closeAttempt(r, a, ledger.AttemptStopped, a.state, "the run was stopped")
				n++
			}
		}
		r.markRun()
		r.endPending = true
		return ev("run.stopped", map[string]any{"attempts": n})
	}, nil)
}

// watchAttempt marks a's member ended when its session ends and, when the
// end comes before a result, fails the attempt. It ends with the run.
func (e *Engine) watchAttempt(r *run, a *attempt, local *session.Local) {
	select {
	case <-local.Ended():
	case <-r.ctx.Done():
		return
	}
	if f := e.beforeEndedNote; f != nil {
		f(a.t.def.ID, a.n)
	}
	now := time.Now().UTC()
	e.mu.Lock()
	m := a.m
	if m.state.SessionID == a.sessionID && m.state.Status != MemberEnded {
		m.state.Status, m.state.Ended = MemberEnded, &now
	}
	r.note(session.ActivityStatus, "task %s: attempt %d's session ended (%s)", a.t.def.ID, a.n, a.state)
	e.mu.Unlock()
	e.managedEnded(r, a)
}

// closeAttempt ends a, with its state, stage and error, lets its member
// and the run's count go, and settles its task: failed with attempts
// left goes back to ready, else the task fails and its dependents are
// blocked for good; stopped leaves it ready for a continuation. The
// caller holds e.mu, and writes the transition before any dispatch.
func (e *Engine) closeAttempt(r *run, a *attempt, state, stage, errText string) {
	if !a.closedAt.IsZero() {
		return
	}
	// Ended while it waits on its decision, without a result (its agent
	// exited, it was parked or stopped): given back, its hold kept (O5).
	var waited *decision
	if (state == ledger.AttemptFailed || state == ledger.AttemptStopped) && a.submitted == nil {
		if d := r.waitingDecision(a); d != nil && d.n != 0 {
			waited, stage = d, stageDecision
		}
	}
	e.endAttempt(r, a, state, stage, errText)
	t := a.t
	if waited != nil {
		e.giveBack(r, a, waited)
	}
	e.withdrawBlocker(a, t.blocker)
	t.blocker = nil
	switch state {
	case ledger.AttemptSucceeded:
		t.state, t.reason = ledger.TaskSucceeded, ""
		if why := r.askWords(t); why != "" {
			t.state, t.reason = ledger.TaskFailed, why
		}
	case ledger.AttemptCancelled:
		t.state, t.reason = ledger.TaskCancelled, "cancelled"
	case ledger.AttemptStopped:
		// The run stopped under it: not the task's failure. A continuation
		// (row 8) takes it up again.
		t.state, t.reason = ledger.TaskReady, fmt.Sprintf("attempt %d stopped with the run", a.n)
	default:
		if len(t.attempts)+t.prior < maxAttemptsPerTask+t.extra && state == ledger.AttemptFailed {
			t.state, t.reason = ledger.TaskReady, fmt.Sprintf("attempt %d failed at %s: %s", a.n, stage, errText)
		} else {
			t.state, t.reason = ledger.TaskFailed, fmt.Sprintf("attempt %d %s at %s: %s", a.n, state, stage, errText)
		}
	}
	r.markTask(t)
	r.ready()
	r.holdReason(t)
	r.note(session.ActivityStatus, "task %s: attempt %d %s%s", t.def.ID, a.n, state, suffix(stage, errText))
	if t.asks() {
		r.note(session.ActivityStatus, "task %s asks a person: %s", t.def.ID, t.reason)
	}
	// A review that asks for changes reopens the task it reviewed next
	// (accept → reopen), which settles the run then: settled here, the run
	// would end for a moment on a result about to be withdrawn. One that asks
	// a person leaves the run open.
	if state == ledger.AttemptSucceeded && t.def.Kind == TaskReview && a.submitted != nil && a.submitted.Verdict == VerdictNeedsChanges {
		return
	}
	e.settleRun(r)
}

// endAttempt ends a with its state, stage and error, and lets the run's
// count go: a close's bookkeeping, without settling the task. The caller
// holds e.mu.
func (e *Engine) endAttempt(r *run, a *attempt, state, stage, errText string) {
	a.state, a.stage, a.err, a.closedAt = state, stage, errText, time.Now().UTC()
	a.provisional = false // closed, it is an attempt made, whatever it got to
	// Its preview goes with the close, before its trees' end signals a
	// service and before their ports are let go (steps.go).
	a.preview = ""
	if state == ledger.AttemptCancelled {
		// Its context ends once the cancel is committed (pendingCancels).
		r.pendingCancels = append(r.pendingCancels, a.cancel)
	} else {
		a.cancel()
	}
	r.active--
	r.markAttempt(a)
	// Its trees end after the close, once the commit that makes it
	// durable is in (steps.go).
	e.handTrees(r, a)
}

// unreserve takes back an attempt nothing was made for (no place among
// the sessions, or the ledger refused its row): it is removed, and the
// task is ready again with why. One closed meanwhile (cancelled, stopped)
// was accounted for by what closed it. The caller holds e.mu.
func (r *run) unreserve(a *attempt, reason string) {
	if !a.closedAt.IsZero() {
		return
	}
	t := a.t
	a.closedAt = time.Now().UTC()
	a.cancel()
	if i := slices.Index(t.attempts, a); i >= 0 {
		t.attempts = slices.Delete(t.attempts, i, i+1)
	}
	delete(r.changedAttempts, a)
	r.active--
	if t.state == ledger.TaskRunning {
		t.state, t.reason = ledger.TaskReady, reason
	}
	r.markTask(t)
}

func suffix(stage, errText string) string {
	switch {
	case stage != "" && errText != "":
		return " at " + stage + ": " + errText
	case stage != "":
		return " at " + stage
	case errText != "":
		return ": " + errText
	}
	return ""
}

// attemptRow is a as the ledger keeps it. The caller holds e.mu.
func (r *run) attemptRow(a *attempt) ledger.AttemptRow {
	state := a.state
	if state == ledger.AttemptSubmitting {
		// A result being taken: running until it is recorded.
		state = ledger.AttemptRunning
	}
	row := ledger.AttemptRow{RunID: r.id, TaskID: a.t.def.ID, N: a.n, Member: a.m.def.Name, SessionID: a.sessionID, Worktree: a.worktree, Branch: a.branch,
		StartCommit: a.start, ResultCommit: a.result, State: state, Stage: a.stage, Error: a.err,
		ReservedAt: a.reservedAt, LaunchedAt: a.launchedAt, PromptedAt: a.promptedAt, ClosedAt: a.closedAt, Where: string(a.where)}
	if a.submitted != nil {
		// The whole result, bounded by its validation, so a review's
		// findings and a work task's issues outlive the server.
		if b, err := json.Marshal(a.submitted); err == nil {
			row.Result = string(b)
		}
	}
	if a.checkpoint != nil {
		if b, err := json.Marshal(a.checkpoint.api()); err == nil {
			row.Checkpoint = string(b)
		}
	}
	return row
}

// taskRow is t as the ledger keeps it. The caller holds e.mu.
func (r *run) taskRow(t *task) ledger.TaskRow {
	n := 0
	for _, a := range t.attempts {
		if !a.provisional {
			n++
		}
	}
	row := ledger.TaskRow{RunID: r.id, ID: t.def.ID, Member: t.def.Member, Kind: t.def.Kind, State: t.state, Reason: t.reason, Attempts: n + t.prior, ImportedFrom: t.imported, Extra: t.extra, Withdrawn: t.withdrawn}
	if rp := t.repair; rp != nil {
		if b, err := json.Marshal(rp.taskRepair()); err == nil {
			row.Repair = string(b)
		}
	}
	if t.result != nil {
		row.ResultAttempt, row.ResultCommit, row.Verdict = t.result.attempt, t.result.commit, t.result.verdict
	}
	return row
}

// runRow is r as the ledger keeps it. The caller holds e.mu.
func (r *run) runRow(crewJSON string) ledger.RunRow {
	state := ledger.RunRunning
	if r.stoppedAt != nil {
		state = ledger.RunStopped
	} else if r.outcome != "" {
		state = ledger.RunFinished
	}
	row := ledger.RunRow{ID: r.id, CrewID: r.crewID, Crew: crewJSON, Base: r.base, State: state, Outcome: r.outcome, Paused: r.paused, PausedWhy: r.pausedWhy, CreatedAt: r.startedAt, ContinuedFrom: r.resumedFrom, ContinuedBy: r.resumedBy, Manifest: r.baseManRow}
	if r.pkg != nil {
		row.Ticket, row.Package = r.pkg.p.Ticket.ID, r.pkg.raw
	}
	switch {
	case state == ledger.RunFinished && !r.finishedAt.IsZero():
		// The moment its outcome was set, whatever commits after.
		row.ClosedAt = r.finishedAt
	case state != ledger.RunRunning:
		row.ClosedAt = time.Now().UTC()
	}
	return row
}

// dispatch makes a's worktree and session and types its task line, each
// step recorded before it is taken: the member's previous session let go,
// the place among the sessions reserved, the attempt reserved in the
// ledger, the worktree at the start commit, the project manifest resolved
// for it, the task files, the manifest's phases (setup, services, ready
// probes, then tree.ready), the launch, the line. A failure fails the
// attempt at its stage; a refusal at the reservation spends nothing; a
// worktree the manifest could not make usable fails it uncounted
// (failUnusable). It runs on a goroutine of its own, on the attempt's
// context, and ends the start it was reserved under.
func (e *Engine) dispatch(ctx context.Context, r *run, a *attempt) {
	defer r.starts.Done()
	t, m := a.t, a.m
	// fail closes the attempt at its stage; with stop, its session goes
	// once the close is committed (pendingStops); uncounted, the stage is
	// the worktree's manifest's, and the attempt is not counted.
	fail := func(stage string, err error, stop, uncounted bool) {
		terr := e.transact(context.Background(), r, func() tx {
			state := ledger.AttemptFailed
			if r.ctx.Err() != nil {
				state = ledger.AttemptStopped
			} else if ctx.Err() != nil {
				state = ledger.AttemptCancelled
			}
			if stop && a.sessionID != "" {
				r.pendingStops = append(r.pendingStops, a.sessionID)
			}
			if uncounted && state == ledger.AttemptFailed && a.closedAt.IsZero() {
				return tx{events: e.failUnusable(r, a, stage, session.CleanMessage(err.Error()))}
			}
			e.closeAttempt(r, a, state, stage, session.CleanMessage(err.Error()))
			return ev("attempt.failed", map[string]any{"task": t.def.ID, "attempt": a.n, "stage": stage, "error": a.err, "state": a.state})
		}, nil)
		e.afterTransact(r, terr)
	}
	// A run whose launch was held to a resolved launch starts each
	// member's session only from the selection that launch confirmed
	// (origin.go): an agent it confirmed none for (or an empty one) fails
	// the attempt at "agent", uncounted, here, before any session is let
	// go, any tree made, any step run or any process started; the
	// launcher compares the entry with the selection at the start.
	confirmedSHA, confirmed := "", false
	if r.pkg == nil {
		e.mu.Lock()
		sels, held := r.confirmedAgents()
		e.mu.Unlock()
		if confirmed = held; held {
			sha, ok := sels[m.def.AgentID]
			if !ok || sha == "" {
				fail("agent", fmt.Errorf("the agent %s is not among those this run's launch confirmed", m.def.AgentID), false, true)
				return
			}
			confirmedSHA = sha
		}
	}
	// The member's previous session, idle since its task: let go, so that
	// its place is free for this one.
	e.mu.Lock()
	prev := m.state.SessionID
	e.mu.Unlock()
	if prev != "" {
		if l, ok := e.lookup(prev); ok && !l.Info().Status.Ended() {
			if err := e.transact(ctx, r, func() tx {
				return ev("session.released", map[string]any{"member": m.def.Name, "session": prev, "for": t.def.ID})
			}, giveUp); err != nil {
				// Not recorded: the session stays, the attempt is not
				// spent, and the run's dispatch pauses.
				_ = e.transact(context.Background(), r, func() tx {
					r.unreserve(a, "the ledger could not record the attempt: "+session.CleanMessage(err.Error()))
					return pausedTx(e.pauseDispatch(r, err), err)
				}, nil)
				return
			}
			stopLocal(l)
			select {
			case <-l.Ended():
			case <-time.After(stopTimeout):
			case <-ctx.Done():
			}
		}
	}
	res, err := e.launcher.Reserve(ctx)
	if err != nil {
		// Refused: nothing was made, and the attempt is not spent. The
		// task waits as ready for the next pump.
		_ = e.transact(context.Background(), r, func() tx {
			if !a.closedAt.IsZero() {
				return tx{}
			}
			r.unreserve(a, noPlaceWords(err))
			r.noPlace = true // tried again once there is one (retryPlaces)
			r.note(session.ActivityStatus, "task %s: no place for attempt %d yet: %v", t.def.ID, a.n, err)
			return ev("attempt.unreserved", map[string]any{"task": t.def.ID, "attempt": a.n, "why": session.CleanMessage(err.Error())})
		}, nil)
		return
	}
	// The place goes to the launch; let go on every other way out.
	defer res.Release()
	low := e.lowFor(r)
	worktree := filepath.Join(r.cwd, worktreesDir, r.id, fmt.Sprintf("%s.%d", t.def.ID, a.n))
	branch := fmt.Sprintf("crew/%s/%s.%d", r.id, t.def.ID, a.n)
	why, waited, made := "", false, false
	// In the run's context, which a stop ends: giving the attempt back ends its own.
	if err := e.transact(r.ctx, r, func() tx {
		if !a.closedAt.IsZero() {
			return tx{}
		}
		waited = r.waits != ""
		if why = r.heldBack(low); why != "" {
			r.unreserve(a, why) // nothing was made, and the attempt is not spent
			return ev("attempt.unreserved", map[string]any{"task": t.def.ID, "attempt": a.n, "why": why})
		}
		made, a.worktree, a.branch, a.provisional = true, worktree, branch, false
		r.markAttempt(a)
		r.markTask(t)
		out := ev("attempt.reserved", map[string]any{"task": t.def.ID, "attempt": a.n, "member": m.def.Name, "start": a.start, "inputs": len(a.inputs)})
		out.done = func() { r.begun = true }
		return out
	}, func() {
		if made {
			a.worktree, a.branch, a.provisional = "", "", true
		}
	}); err != nil {
		// The ledger refused the intent: nothing is made, and the run's
		// dispatch pauses until a person looks.
		_ = e.transact(context.Background(), r, func() tx {
			r.unreserve(a, "the ledger could not record the attempt: "+session.CleanMessage(err.Error()))
			return pausedTx(e.pauseDispatch(r, err), err)
		}, nil)
		return
	}
	if waited && why == "" { // another of its tasks found the machine low a moment ago
		e.pumpLocked(r)
	}
	e.mu.Lock()
	closed := !a.closedAt.IsZero()
	e.mu.Unlock()
	if closed {
		return // cancelled, stopped or given back before anything was made
	}
	// The worktree, at the start commit, under the repository's lock.
	if err := checkWorktreesDir(r.cwd); err != nil {
		fail("worktree", err, false, false)
		return
	}
	e.gitMu.Lock()
	err = excludeWorktrees(ctx, r.cwd)
	e.gitMu.Unlock()
	if err != nil {
		e.mu.Lock()
		if !r.excludeNoted {
			r.excludeNoted = true
			r.note(session.ActivityError, "could not add %s to the repository's info/exclude: %v", excludeLine, err)
		}
		e.mu.Unlock()
	}
	if tracked, err := treeHasPath(ctx, r.cwd, a.start, path.Join(filepath.ToSlash(r.prefix), taskDir)); err != nil {
		fail("worktree", err, false, false)
		return
	} else if tracked {
		fail("worktree", fmt.Errorf("the commit %s tracks %s/ in the working directory, which is Conductor's: the task files cannot be written", short(a.start), taskDir), false, false)
		return
	}
	e.gitMu.Lock()
	err = AddWorktreeAt(ctx, r.cwd, a.worktree, a.branch, a.start)
	e.gitMu.Unlock()
	if err != nil {
		fail("worktree", err, false, false)
		return
	}
	if head, err := headCommit(ctx, a.worktree); err != nil || head != a.start {
		fail("worktree", fmt.Errorf("the worktree is at %s, not %s", short(head), short(a.start)), false, false)
		return
	}
	if err := r.crewFolder(a.worktree); err != nil {
		fail("worktree", err, false, false)
		return
	}
	cwd := filepath.Join(a.worktree, r.prefix)
	e.mu.Lock()
	m.state.Branch, m.state.Worktree = a.branch, a.worktree
	m.base = a.start
	e.mu.Unlock()
	// The project manifest, resolved for the worktree at its commit,
	// before the task files are written, so they carry what it made; one
	// that cannot be is the worktree's failure, uncounted.
	// The worktree comes back held (resolveTree) and stays held through
	// the task files, the phases and the launch, until its session is
	// recorded: a close that comes meanwhile ends the tree, and runs its
	// cleanup, only once the hold is let go (release), which every way out
	// does; one that comes during the launch stops no session, there being
	// none yet, so the tree's end waits on the hold and then for the
	// session the record stops (endTree).
	var tr *tree
	held := false
	release := func() {
		if held {
			held = false
			tr.busy.Done()
		}
	}
	if r.hasManifest() {
		tr, err = e.resolveTree(ctx, r, a, a, ledger.TreeWorktree, a.worktree, cwd, a.start)
		held = tr != nil
		if errors.Is(err, errAttemptClosed) {
			return // cancelled or stopped meanwhile: what closed it wrote it
		}
		if err != nil {
			release()
			fail("manifest", err, false, true)
			return
		}
	}
	// The task's decisions, an undelivered approval rechecked against the
	// start first (S4): read, or the attempt is not started, uncounted,
	// and the run pauses, since an answer applied for its task file
	// reaches it no other way.
	if err := e.noteTaskDecisions(ctx, r, a); err != nil {
		release()
		fail(decisionsStage, err, false, true)
		return
	}
	// The context the providers give the attempt, asked outside the lock
	// (askContext) once the task's decisions are settled, so the query
	// names each in the state the task files carry: none, without a
	// provider or for one late or failing. An attempt whose decisions
	// could not be read never starts, and no provider is asked about it.
	blocks := e.askContext(ctx, r, a)
	// The task files, through a root at the working directory: a
	// .conductor that is not a directory of ours, or a task file that is
	// there already, is refused.
	// With a package (a run launched from a ticket), its files go beside
	// them: one that cannot be handed over fails the attempt at "package",
	// uncounted, and pauses the run, since every attempt would fail the
	// same way until a person looks. The receipt of a check that failed
	// the attempt before is read the same way (at "receipt").
	// The handoff package a person sent for the task, asked just before
	// the task files are written (askHandoff): the take uses it up.
	handoff := e.askHandoff(ctx, r, a)
	md, js, more, logs, evidence, err := e.taskFile(ctx, r, a, tr, blocks, handoff)
	if err == nil {
		err = writeTaskFiles(ctx, a.worktree, r.prefix, md, js, more, r.pkg, e.openPackageFile, logs, evidence, e.openEvidenceFile)
	}
	if err != nil {
		release()
		var pe *packageError
		var re *receiptError
		var ee *evidenceError
		switch {
		case errors.As(err, &pe):
			fail("package", err, false, true)
		case errors.As(err, &ee):
			// A change request's evidence file could not be handed over:
			// not counted, and the run paused, as a package's file.
			fail(evidenceStage, err, false, true)
		case errors.As(err, &re):
			// The receipt of the check that failed the attempt before,
			// or its log, could not be read: not counted, and the run
			// paused, so the attempt after the pause is handed them.
			fail(receiptStage, err, false, true)
		default:
			fail("task file", err, false, false)
		}
		return
	}
	// The context its task files hold, recorded before its session starts:
	// the text in the context file, the rows with the worktree's own
	// transaction. A file that cannot be written fails the attempt as a
	// ledger that cannot record its worktree does: no block reaches an
	// agent unrecorded.
	var contextRows []ledger.AttemptContextRow
	recording := len(blocks) > 0 && e.recordsContext()
	if recording {
		a.ctxMu.Lock()
		rows, err := e.recordContext(ctx, r, a, ledger.PhaseTask, blocks)
		if err != nil {
			a.ctxMu.Unlock()
			release()
			fail("worktree", fmt.Errorf("the attempt's context could not be recorded: %w", err), false, false)
			return
		}
		contextRows = rows
	}
	err = e.transact(ctx, r, func() tx {
		w := ev("attempt.workspace", map[string]any{"task": t.def.ID, "attempt": a.n, "worktree": a.worktree, "branch": a.branch, "start": a.start})
		if len(contextRows) > 0 {
			w.more = func(ltx LedgerTx) error { return ltx.AddAttemptContext(contextRows) }
		}
		return w
	}, giveUp)
	if recording {
		a.ctxMu.Unlock()
	}
	if err != nil {
		release()
		fail("worktree", fmt.Errorf("the ledger could not record the worktree: %w", err), false, false)
		return
	}
	// The manifest's phases, in the worktree, before the member starts:
	// its setup steps, its services, its ready probes and tree.ready, so
	// the session starts in a tree that answers. A step, a service or a
	// probe that fails here is the host's or the manifest's, not the
	// agent's, which has typed nothing yet.
	if tr != nil {
		if e.ending(tr) {
			release()
			return // closed meanwhile: its tree is ending
		}
		if stage, err := e.prepareTree(ctx, r, a, tr); err != nil {
			release()
			if errors.Is(err, errAttemptClosed) {
				return // closed meanwhile: what closed it wrote it
			}
			fail(stage, err, false, true)
			return
		}
	}
	// The session, with the attempt in its crew reference, and, with a
	// manifest, the tree's own names and the env names the server
	// approved for it.
	spec := LaunchSpec{AgentID: m.def.AgentID, Name: fmt.Sprintf("%s · %s #%d", m.def.Name, t.def.ID, a.n), Cwd: cwd, Args: slices.Clone(m.def.Args),
		Env: map[string]string{"GOAL": r.goal}, Ref: r.crewRef(m, t.def.ID, a.n), Yolo: r.yolo, Way: e.launchWay(ctx, r, m, t.def.ID, a.n), Reservation: res,
		Where: r.rt.Where(), Account: m.def.boundAccount(), Model: m.def.Model}
	if tr != nil {
		spec.Inject, spec.Allow = tr.names(), slices.Clone(tr.allow)
	}
	for _, f := range r.brought {
		spec.Private = append(spec.Private, filepath.Join(cwd, f.path))
	}
	if e.givesPrompt(m, spec.Way) {
		spec.Prompt = taskLine(t.def, a.n)
	}
	// A run launched from a ticket starts each member's session only from
	// the agent selection its plan revision approved, which the launcher
	// checks on the entry it starts (ErrAgentChanged): one that is not
	// fails the attempt at "agent", uncounted, and pauses the run.
	if rp := r.pkg; rp != nil {
		sha, ok := rp.agentSHA256(m.def.AgentID)
		if !ok {
			release()
			fail("agent", fmt.Errorf("the agent %s is not among those plan revision %d approved", m.def.AgentID, rp.p.Plan.N), false, true)
			return
		}
		spec.AgentSHA256 = sha
	}
	// The selection its launch confirmed (checked above): the launcher
	// refuses an entry that no longer matches it, and the attempt fails at
	// "agent", uncounted, and pauses the run.
	if confirmed {
		spec.AgentSHA256 = confirmedSHA
	}
	local, err := e.launcher.Launch(ctx, spec)
	if err != nil {
		release()
		if r.pkg != nil && errors.Is(err, ErrAgentChanged) {
			fail("agent", agentChangedWords(err, m.def.AgentID, r.pkg.p.Plan.N), false, true)
			return
		}
		if confirmed && errors.Is(err, ErrAgentChanged) {
			fail("agent", confirmedChangedWords(err, m.def.AgentID), false, true)
			return
		}
		fail("launch", err, false, false)
		return
	}
	id := local.Info().ID
	started := time.Now().UTC()
	var stopping bool
	lerr := e.transact(ctx, r, func() tx {
		a.sessionID, a.launchedAt = id, started
		if a.closedAt.IsZero() {
			a.state = ledger.AttemptLaunched
		} else {
			// Closed during the launch (a cancel, a withdrawal, a stop
			// cut short): the session goes with the commit that carries
			// this change, and the worktree's end, held until now, waits
			// for it.
			r.pendingStops = append(r.pendingStops, id)
			if tr != nil {
				tr.session = id
			}
		}
		m.state.SessionID, m.state.Started, m.state.Status, m.state.Ended, m.state.Err = id, &started, MemberStarting, nil, ""
		m.state.Task, m.state.Attempt = t.def.ID, a.n
		e.bySession.Store(id, sessionMember{r: r, m: m, a: a})
		r.markAttempt(a)
		r.note(session.ActivityStatus, "task %s: attempt %d started as %s", t.def.ID, a.n, m.def.Name)
		stopping = r.stopping
		return ev("attempt.launched", map[string]any{"task": t.def.ID, "attempt": a.n, "session": id})
	}, nil)
	release()
	go e.watchAttempt(r, a, local)
	// Closed before its session is stopped, so the stage is the launch's,
	// not the watcher's "session ended".
	if stopping {
		fail("launch", ErrRunStopped, true, false)
		return
	}
	if lerr != nil {
		// The session is not in the ledger: it does not get its task.
		fail("launch", fmt.Errorf("the ledger could not record the launch: %w", lerr), true, false)
		return
	}
	// Messages waiting for the member go into its session once it has its
	// task line (deliverMessages queues them; deliver waits for the prompt).
	e.deliverMessages(r, m)
	// The line: typed once the session is ready, as a role prompt is.
	if err := e.promptWith(ctx, r, m, local, taskLine(t.def, a.n)); err != nil {
		if r.ctx.Err() != nil {
			err = ErrRunStopped
		}
		fail("prompt", err, true, false)
		return
	}
	if err := e.transact(ctx, r, func() tx {
		if !a.closedAt.IsZero() || a.state != ledger.AttemptLaunched {
			return tx{}
		}
		a.promptedAt, a.state = time.Now().UTC(), ledger.AttemptRunning
		r.markAttempt(a)
		return ev("attempt.prompted", map[string]any{"task": t.def.ID, "attempt": a.n})
	}, nil); err != nil {
		// The line is typed and the agent at work: the state stays ahead,
		// marked, and the run's dispatch pauses until a person looks.
		_ = e.pauseFor(r, err)
	}
	e.keptDone(r, m, a)
	m.poke()
}

func tailWords(tail []byte) string {
	t := strings.TrimSpace(string(tail))
	if t == "" {
		return ""
	}
	if len(t) > 200 {
		t = "…" + t[len(t)-200:]
	}
	return ": " + session.CleanMessage(t)
}

// short is a commit id as the log names it.
func short(commit string) string {
	if len(commit) > 12 {
		return commit[:12]
	}
	return commit
}

// treeHasPath reports whether the commit's tree holds path, named from
// the repository's root whatever directory git runs in.
func treeHasPath(ctx context.Context, repo, commit, path string) (bool, error) {
	// Literal: "--" ends the options, not pathspec magic.
	out, err := gitcli.Run(ctx, repo, "ls-tree", "-d", "--full-tree", "--name-only", commit, "--", ":(literal)"+path)
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) != "", nil
}

// managedActivity takes a member's done or handoff in a managed run: a
// done finishes nothing (a reminder is typed once per attempt when it came
// with no result); a handoff is noted, never typed. The caller holds e.mu.
func (e *Engine) managedActivity(r *run, sm sessionMember, entry session.ActivityEntry, isHandoff bool, kind string) {
	a := sm.a
	if isHandoff {
		// A handoff is a message to the member it names (messages.go),
		// typed once that member's attempt has its task line.
		r.note(session.ActivityStatus, "%s reported a handoff to %s: sent as a message", sm.m.def.Name, entry.To)
		go func() {
			if _, err := e.send(context.Background(), r, sm.m, entry.To, entry.Message); err != nil {
				e.mu.Lock()
				r.note(session.ActivityError, "the handoff from %s to %s was not sent: %v", sm.m.def.Name, entry.To, err)
				e.mu.Unlock()
			}
		}()
		return
	}
	if a == nil || !a.closedAt.IsZero() || a.state != ledger.AttemptRunning {
		return
	}
	handed := a.handed
	a.handed = false
	if d := r.waitingDecision(a); d != nil {
		// Its agent ended its turn to wait for a decision: never told to
		// submit while it waits, and reminded at its next done once the
		// decision is applied (docs/plans/decisions.md, A result while a
		// decision waits). The done marks its turn ended: it may give up
		// its member and its slot (decisions_wait.go: park).
		e.turnEnded(r, a, d, entry.At)
		return
	}
	if a.t.blocker != nil {
		// It said it is blocked and ended its turn to wait for a person: its
		// question stands, and it is not told to submit meanwhile (#1340).
		a.t.blocker.waits = true
		return
	}
	if a.jobPending() || handed {
		return // it ended its turn to wait for its job (job.go), or what it handed in came back
	}
	if a.reminded || kind == session.KindInterrupted {
		// Reminded once already, or a turn a person stopped (a chat's
		// interrupt), which is no done of the agent's.
		return
	}
	l, ok := e.lookup(a.sessionID)
	if !ok {
		return
	}
	// Marked as under way, and kept reminded only once the line is typed:
	// a reminder held back (a question, a screen that is not the agent's
	// prompt) is tried again at the member's next done.
	a.reminded = true
	member := sm.m.def.Name
	line := fmt.Sprintf("Conductor: a done does not finish task %q. Commit your work and submit it with the task_result tool or \"conductor task result --summary ...\"; a review submits --verdict.", a.t.def.ID)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), stopTimeout)
		defer cancel()
		sub := session.Submission{Text: line, ByName: typedBy, UnlessWaiting: true, RunDelivered: r.delivers()}
		if sub.Row = l.TakesRow(); sub.Row {
			sub.Text = shortReminder
		}
		chat := inChat(l)
		if chat {
			// A chat's reminder, sent and taken by its agent or not: never
			// sent again, told once it ends. A terminal's is told as main
			// tells it, below.
			sub.Finished = func(res session.SubmitResult, err error) {
				e.mu.Lock()
				defer e.mu.Unlock()
				switch {
				case res.Entered:
					r.note(session.ActivityStatus, "task %s: %s reports done without a result; reminded once", a.t.def.ID, member)
				case res.Unconfirmed:
					r.note(session.ActivityStatus, "task %s: %s reports done without a result; reminded once, its agent not confirming it", a.t.def.ID, member)
				}
			}
		}
		res, err := l.Submit(ctx, sub)
		e.mu.Lock()
		defer e.mu.Unlock()
		if errors.Is(err, session.ErrSubmitPending) && chat {
			// Sent into its chat: it stays reminded, told once it ends.
			return
		}
		if res.Typed && (res.Entered || res.Unconfirmed || !sub.Row) {
			r.note(session.ActivityStatus, "task %s: %s reports done without a result; reminded once", a.t.def.ID, member)
			return
		}
		a.reminded = false
		r.note(session.ActivityStatus, "task %s: %s reports done without a result; the reminder waits for its next done", a.t.def.ID, member)
	}()
}

// managedEnded takes the end of an attempt's session: before its result,
// the attempt fails at its stage; while a result is being taken, the end
// is remembered, and a submission refused then fails the attempt. The
// caller does not hold e.mu.
func (e *Engine) managedEnded(r *run, a *attempt) {
	e.mu.Lock()
	if !a.closedAt.IsZero() {
		e.mu.Unlock()
		return
	}
	if a.state == ledger.AttemptSubmitting || a.state == ledger.AttemptVerifying {
		a.sessionEnded = true
		e.mu.Unlock()
		return
	}
	e.mu.Unlock()
	err := e.transact(context.Background(), r, func() tx {
		if !a.closedAt.IsZero() || r.stopping || r.ctx.Err() != nil {
			// Closed already, or a stop under way, which closes it as
			// stopped.
			return tx{}
		}
		if a.state == ledger.AttemptSubmitting || a.state == ledger.AttemptVerifying {
			a.sessionEnded = true
			return tx{}
		}
		stage := a.state
		why := "the session ended before a result was submitted"
		if l, ok := e.lookup(a.sessionID); ok {
			if words := l.MoveEndWords(); words != "" {
				// A member's move to its chat neither way of which started
				// (design 14): both failures' words.
				why = words
			}
		}
		e.closeAttempt(r, a, ledger.AttemptFailed, stage, why)
		if a.stage == stageDecision {
			// Given back while it waits: attempt.waited is its event.
			return tx{}
		}
		return ev("attempt.failed", map[string]any{"task": a.t.def.ID, "attempt": a.n, "stage": stage, "error": a.err, "state": a.state})
	}, nil)
	e.afterTransact(r, err)
}

// SubmitResult takes the result the session submits for its attempt: the
// attempt must be its task's active, running one; the worktree on the
// attempt's branch and clean apart from the task files; HEAD descending
// from every input (a review's equal to its candidate); the result tree
// without a .conductor directory or a submodule. The result is recorded,
// and the task is verified (its checks, in a checkout of their own) and
// decided by the controller: a task with no checks succeeds at once. A
// second submit of the same commit while the first is verified answers as
// the first (repeat); another is refused. The task is returned as it is
// then.
func (e *Engine) Submit(ctx context.Context, sessionID string, res Result) (TaskState, bool, error) {
	v, ok := e.bySession.Load(sessionID)
	if !ok {
		return TaskState{}, false, ErrNotAnAttempt
	}
	sm := v.(sessionMember)
	r, a := sm.r, sm.a
	if a == nil {
		return TaskState{}, false, ErrNotAnAttempt
	}
	t := a.t
	lines := r.doneLines()
	e.mu.Lock()
	res = res.keepMet(t.checkBefore(a.n), lines)
	res.Fix, res.Tests = t.repair.fix(), nil
	e.mu.Unlock()
	if err := res.validate(t.def.Kind, lines); err != nil {
		return TaskState{}, false, err
	}
	if t.def.Kind == TaskReview {
		res = res.withLines(lines)
	}
	// The first look waits for a transaction in flight (a first submit's
	// commit), so a second submit answers on the committed state.
	r.txMu.Lock()
	e.mu.Lock()
	if e.runs[r.id] != r || t.active() != a {
		e.mu.Unlock()
		r.txMu.Unlock()
		return TaskState{}, false, ErrStaleAttempt
	}
	switch a.state {
	case ledger.AttemptSubmitting, ledger.AttemptVerifying:
		// The same result again: the first answer stands.
		if a.submitted != nil && (res.Commit == "" || res.Commit == a.result) {
			st := r.taskStateOf(t)
			e.mu.Unlock()
			r.txMu.Unlock()
			return st, true, nil
		}
		e.mu.Unlock()
		r.txMu.Unlock()
		return TaskState{}, false, ErrStaleAttempt
	case ledger.AttemptRunning:
		if a.returned != nil && res.repeats(*a.returned) { // sent once more: nothing was compared
			e.mu.Unlock()
			r.txMu.Unlock()
			return TaskState{}, false, fmt.Errorf("%w: it is the one you handed in before. Read %s, and say in its summary what you found there", ErrBadResult, compareFile)
		}
	default:
		state := a.state
		e.mu.Unlock()
		r.txMu.Unlock()
		return TaskState{}, false, fmt.Errorf("%w: it is %s", ErrNotRunning, state)
	}
	if d := r.waitingDecision(a); d != nil {
		// No dependent starts on work whose approval is still open, and
		// the attempt neither succeeds nor fails while its decision waits:
		// an answer recorded is not yet applied (#637, review round 2).
		id, answered := d.id(), d.state == ledger.DecisionAnswered
		e.mu.Unlock()
		r.txMu.Unlock()
		if answered {
			return TaskState{}, false, refuse(CodeDecisionOpen, "%s is answered and its answer is not applied yet: wait until Yardmaster types it into this session, then act on it", id)
		}
		return TaskState{}, false, refuse(CodeDecisionOpen, "%s is not answered yet: wait for its answer, or withdraw it with decision_withdraw", id)
	}
	if err := t.repair.names(res.Addressed); err != nil {
		e.mu.Unlock()
		r.txMu.Unlock()
		return TaskState{}, false, err
	}
	a.state = ledger.AttemptSubmitting
	a.submitSeq++
	mine := a.submitSeq
	worktree, branch, start, inputs := a.worktree, a.branch, a.start, slices.Clone(a.inputs)
	e.mu.Unlock()
	r.txMu.Unlock()
	// back refuses the result: the attempt runs on, unless its session
	// ended meanwhile, which fails it. It puts back this submission's
	// state alone, never a later one's.
	back := func(err error) (TaskState, bool, error) {
		e.mu.Lock()
		if a.state == ledger.AttemptSubmitting && a.submitSeq == mine {
			a.state = ledger.AttemptRunning
		}
		e.tellOfJob(r, a) // one that ended meanwhile
		ended := a.sessionEnded
		e.mu.Unlock()
		if ended {
			e.managedEnded(r, a)
		}
		return TaskState{}, false, err
	}
	// The tree: on the attempt's branch, clean apart from the task files.
	ref, err := gitcli.Run(ctx, worktree, "symbolic-ref", "-q", "HEAD")
	if err != nil || strings.TrimSpace(ref) != "refs/heads/"+branch {
		return back(fmt.Errorf("%w: HEAD is %s, the branch is %s", ErrOffBranch, strings.TrimSpace(ref), branch))
	}
	_, changes, _, err := gitcli.Porcelain(ctx, worktree)
	if err != nil {
		return back(fmt.Errorf("reading the worktree: %w", err))
	}
	var dirty []string
	for _, c := range changes {
		if c.Path == taskDir || strings.HasPrefix(c.Path, taskDir+"/") {
			continue
		}
		dirty = append(dirty, c.Path)
	}
	dirty = notGiven(dirty, r.given)
	if len(dirty) > 0 {
		if len(dirty) > 20 {
			dirty = append(dirty[:20], "…")
		}
		return back(&DirtyWorktreeError{Paths: dirty})
	}
	head, err := headCommit(ctx, worktree)
	if err != nil {
		return back(fmt.Errorf("reading the worktree's commit: %w", err))
	}
	if res.Commit != "" && res.Commit != head {
		return back(fmt.Errorf("%w: the worktree is at %s, the result names %s", ErrCommitMissing, short(head), short(res.Commit)))
	}
	if t.def.Kind == TaskReview {
		if head != start {
			return back(fmt.Errorf("%w: it is at %s, the candidate is %s", ErrReviewChanged, short(head), short(start)))
		}
		if e.compares(r, a, &res) {
			return back(fmt.Errorf("%w: not taken yet, for what the change broke may stand among failures from before it. Read %s, then hand in your result again, all of it", ErrBadResult, compareFile))
		}
	} else {
		for _, in := range inputs {
			if in.commit == "" {
				continue
			}
			if ok, err := isAncestor(ctx, worktree, in.commit, head); err != nil {
				return back(err)
			} else if !ok {
				return back(fmt.Errorf("%w: %s does not descend from %s's result %s", ErrNotFromInput, short(head), in.task, short(in.commit)))
			}
		}
		if len(inputs) == 0 && start != "" {
			if ok, err := isAncestor(ctx, worktree, start, head); err != nil {
				return back(err)
			} else if !ok {
				return back(fmt.Errorf("%w: %s does not descend from the run's base %s", ErrNotFromInput, short(head), short(start)))
			}
		}
		reserved, links, err := treeReserved(ctx, worktree, head)
		if err != nil {
			return back(err)
		}
		if reserved {
			return back(ErrReservedPath)
		}
		if links {
			return back(ErrSubmodules)
		}
		if err := r.givenCommitted(ctx, worktree, start, head); err != nil {
			return back(err)
		}
	}
	// Recorded, then decided: the states move with the commit, and move
	// back when it fails.
	stale := false
	var cleared *blocker
	if err := e.transact(ctx, r, func() tx {
		if t.active() != a || a.state != ledger.AttemptSubmitting {
			stale = true
			return tx{}
		}
		// What blocked the attempt does no longer: it handed in a result,
		// whose checks may run for long (#1340).
		cleared, t.blocker = t.blocker, nil
		submitted := res
		a.submitted, a.result = &submitted, head
		if t.def.Kind == TaskReview {
			a.result = ""
		} else {
			// A new candidate of the task: what was about the earlier one
			// is superseded (S1).
			e.newCandidate(r, a)
		}
		a.state, t.state = ledger.AttemptVerifying, ledger.TaskVerifying
		r.markAttempt(a)
		r.markTask(t)
		r.note(session.ActivityStatus, "task %s: attempt %d submitted %s", t.def.ID, a.n, resultWords(t.def.Kind, head, res))
		return ev("result.submitted", map[string]any{"task": t.def.ID, "attempt": a.n, "commit": a.result, "verdict": res.Verdict, "summary": res.Summary, "issues": len(res.Issues), "findings": len(res.Findings)})
	}, func() {
		// Back to running within the transaction, so a second submit
		// waiting on it finds the attempt open again.
		if a.closedAt.IsZero() && a.state == ledger.AttemptVerifying {
			a.state, t.state = ledger.AttemptRunning, ledger.TaskRunning
			a.submitted, a.result = nil, ""
			if t.blocker == nil {
				t.blocker = cleared
			}
			r.note(session.ActivityError, "task %s: attempt %d's result was not recorded", t.def.ID, a.n)
		}
	}); err != nil {
		return back(err)
	}
	if stale {
		return TaskState{}, false, ErrStaleAttempt
	}
	e.withdrawBlocker(a, cleared)
	// Verified on a goroutine the run's stop waits for, registered under
	// the lock a stop takes first: a stop under way takes the attempt.
	e.mu.Lock()
	if a.job != nil {
		a.job.stop(errJobUnread)
		a.jobKnown(a.job)
	}
	if a.closedAt.IsZero() && !r.stopping {
		r.checks.Add(1)
		go e.verify(r, a)
	}
	st := r.taskStateOf(t)
	notes := e.commitNotes
	e.mu.Unlock()
	if t.def.Kind == TaskWork {
		// A candidate recorded: a context provider is told of it.
		noteCommit(notes, ext.CommitNote{Run: r.id, Task: t.def.ID, Attempt: a.n, Kind: ext.CommitCandidate, Commit: head, At: time.Now().UTC()})
	}
	return st, false, nil
}

// SubmitResult is Submit without the repeat flag.
func (e *Engine) SubmitResult(ctx context.Context, sessionID string, res Result) (TaskState, error) {
	st, _, err := e.Submit(ctx, sessionID, res)
	return st, err
}

func resultWords(kind, commit string, res Result) string {
	if kind == TaskReview {
		words := fmt.Sprintf("the verdict %s with %s", res.Verdict, findingsWords(len(res.Findings)))
		if l := LinesWords(res.DoneLines); l != "" {
			words += ", " + l
		}
		return words
	}
	return "commit " + short(commit)
}

// findingsWords counts a review's findings in words: "1 finding", "2 findings".
func findingsWords(n int) string {
	if n == 1 {
		return "1 finding"
	}
	return fmt.Sprintf("%d findings", n)
}

// isAncestor reports whether a is an ancestor of b, or b itself.
func isAncestor(ctx context.Context, dir, a, b string) (bool, error) {
	if a == b {
		return true, nil
	}
	_, err := gitcli.Run(ctx, dir, "merge-base", "--is-ancestor", a, b)
	if err == nil {
		return true, nil
	}
	if strings.Contains(err.Error(), "exit status 1") {
		return false, nil
	}
	return false, err
}

// treeReserved reports whether the commit's tree holds a path with a
// .conductor directory anywhere in it, and whether it holds a gitlink (a
// submodule).
func treeReserved(ctx context.Context, dir, commit string) (reserved, links bool, err error) {
	out, err := gitcli.Run(ctx, dir, "ls-tree", "-r", "-z", "--full-tree", commit)
	if err != nil {
		return false, false, err
	}
	for _, line := range strings.Split(out, "\x00") {
		if line == "" {
			continue
		}
		meta, p, ok := strings.Cut(line, "\t")
		if !ok {
			continue
		}
		if strings.HasPrefix(meta, "160000 ") {
			links = true
		}
		if slices.Contains(strings.Split(p, "/"), taskDir) {
			reserved = true
		}
	}
	return reserved, links, nil
}

// accept records the decision on a's result, succeeded with the result or
// failed at a stage, and dispatches what follows once it is recorded. A review's
// is made with what failed of the tests beside it. taken is the result whose
// tests the caller runs now, while ctx lasts; nil for none. The caller does not
// hold e.mu.
func (e *Engine) accept(r *run, a *attempt, ok bool, stage, errText string) (ctx context.Context, taken *taskResult) {
	t := a.t
	// A comparison's last lane may end in this change, which then opens
	// the selection: its words are the comparison's, read first.
	e.measureAhead(r.ctx, r, t.def.ID, closingOf(a, ok))
	err := e.transact(context.Background(), r, func() tx {
		if !a.closedAt.IsZero() {
			// Closed meanwhile (cancelled, stopped): what closed it wrote it.
			return tx{}
		}
		if !ok && (r.stopping || r.ctx.Err() != nil) {
			// Cut short by a stop: the stop closes it as stopped, not
			// failed, and the task stays ready for a continuation.
			return tx{}
		}
		var more []event
		var res *Result
		if ok {
			res = a.submitted
			if w := r.reviewed(t); w != nil && w.result != nil {
				w.result.addFailedTests(r.resultName(w), res, a.returned != nil)
				if res.Verdict == VerdictApproved {
					more = r.unbroken(w)
				}
			}
			t.result = &taskResult{attempt: a.n, commit: a.result, summary: res.Summary, issues: slices.Clone(res.Issues), verdict: res.Verdict, findings: slices.Clone(res.Findings), lines: slices.Clone(res.DoneLines), at: time.Now().UTC(), fix: res.Fix, tests: res.Tests}
			if len(res.Tests) > 0 {
				taken, t.result.tested = t.result, make(chan struct{})
				ctx, taken.untest = context.WithCancel(r.ctx)
			}
			t.imported = "" // made in this run
			if t.def.Kind == TaskReview {
				t.result.reviewed = a.start
			}
			t.repair = nil
			e.closeAttempt(r, a, ledger.AttemptSucceeded, "", "")
			if t.def.Kind == TaskReview && res.Verdict == VerdictNeedsChanges && !t.asks() {
				_, more = e.reopen(r, t, false)
			}
		} else {
			e.closeAttempt(r, a, ledger.AttemptFailed, stage, errText)
		}
		kind := "task.succeeded"
		switch {
		case !ok:
			kind = "attempt.failed"
		case t.asks():
			kind = "task.asks"
		}
		out := ev(kind, map[string]any{"task": t.def.ID, "attempt": a.n, "stage": stage, "error": errText, "commit": a.result, "state": a.state})
		out.events = append(out.events, more...)
		if r.outcome != "" {
			out.events = append(out.events, r.finishedEv())
		}
		return out
	}, nil)
	e.afterTransact(r, err)
	return ctx, taken
}

// reopen takes a review's needs_changes to the task it reviewed: the task
// has no result again, its next attempt starts at the commit reviewed with
// the findings in its task file (a repair), and what rested on the result
// is withdrawn: the review goes back to blocked, to run again on the new
// result, as does whatever else needed the task. A task with no attempt
// left fails instead, keeping the repair for a retry, unless a person
// grants one more (once more, for a check that asks) or asked for the
// work reviewed. The caller holds e.mu, in a transaction's change.
func (e *Engine) reopen(r *run, review *task, grant bool) (*task, []event) {
	sub, res := r.reviewed(review), review.result
	if sub == nil || sub.state != ledger.TaskSucceeded || sub.result == nil {
		return nil, nil
	}
	// What a person asked for gets the one fix by itself too, whatever
	// attempts are left.
	grant = grant || sub.result.fix == FixPerson
	rp := &repair{review: review.def.ID, attempt: res.attempt, commit: sub.result.commit, summary: res.summary, findings: res.asResult().repairFindings()}
	who := "review " + review.def.ID
	return sub, e.reopenFor(r, sub, rp, who, who+" asked for changes: "+findingsWords(len(rp.findings)), grant, map[string]any{"review": review.def.ID, "attempt": res.attempt})
}

// reopenFor is the repair transition, one for its two sources: a review
// task's needs_changes (reopen) and a person's request (RequestChanges).
// sub gets the repair rp and has no result again, its next attempt
// starting where the repair says (startCommit); the decisions its
// attempts asked are cancelled (cancelAsked); what rested on the result
// is withdrawn (withdraw); the run is open again through the path every
// reopen takes (reopenRun), which asks the plan's gates again (regate),
// so a gate may ask a decision. A person's request checks the room those
// gates need first (retryNeedsRoom), as Retry does. A task whose
// attempts are spent fails, keeping the repair for a retry, unless grant
// (a person's request, the one fix after it or their once more, the
// authority for one more attempt as a Retry is) allows one more. A task a
// decision holds stays held, its reason the hold's. who names the source in
// the run's words, ready its reason; ev is the task.reopened event's members
// beside the task, its findings and its state. The caller holds e.mu, in a
// transaction's change.
func (e *Engine) reopenFor(r *run, sub *task, rp *repair, who, ready string, grant bool, ev map[string]any) []event {
	sub.repair = rp
	r.dropResult(sub)
	n := len(rp.findings)
	if rp.request != nil {
		n = len(rp.request.Changes)
	}
	spent := len(sub.attempts)+sub.prior >= maxAttemptsPerTask+sub.extra
	if spent && grant {
		sub.extra++
		spent = false
	}
	if spent {
		sub.state, sub.reason = ledger.TaskFailed, fmt.Sprintf("%s asked for changes and no attempt is left; retry it to allow one more", who)
		r.note(session.ActivityStatus, "task %s: %s asked for changes (%s), and no attempt is left", sub.def.ID, who, findingsWords(n))
	} else {
		sub.state, sub.reason = ledger.TaskReady, ready
		if len(sub.holds) > 0 {
			sub.reason = holdWords(sub)
		}
		where := "at the reviewed commit"
		if rp.start != "" {
			where = "where the reviewed commit's attempt started, as it was refused before its checks"
		}
		r.note(session.ActivityStatus, "task %s: %s asked for changes (%s); attempt %d starts %s", sub.def.ID, who, findingsWords(n), sub.next(), where)
	}
	r.markTask(sub)
	ev["task"], ev["findings"], ev["state"] = sub.def.ID, n, sub.state
	events := []event{{"task.reopened", ev}}
	// What its attempts asked ends with the result they made (S3).
	e.cancelAsked(r, sub, fmt.Sprintf("%s reopened %s", who, sub.def.ID))
	events = append(events, e.withdraw(r, sub, "needs "+sub.def.ID+", reopened by "+who)...)
	e.reopenRun(r, fmt.Sprintf("%s was reopened by %s", sub.def.ID, who))
	r.ready()
	e.settleRun(r)
	return events
}

// withdraw takes back what rested on sub's result, as a review reopened
// it: every task that needs sub, and what needs those, whatever its state.
// Each has every attempt so far taken back (withdrawn: its last attempt's
// number), and its repair, candidate, checkpoint and refusal dropped, all
// made on the input withdrawn. An attempt in flight on it ends (cancelled,
// its session stopped once that is durable), and neither it nor a result
// made on it counts against its task, nor does a continuation's attempt
// whose result waits to be verified again (its candidate). A task that
// succeeded loses its result, as does a check that asks a person; it and a
// ready or blocked one are blocked
// again. A task that failed or was cancelled stays so until a person
// retries it, which starts it at the new input. Each task is visited once (a dense graph is walked
// once under e.mu). The caller holds e.mu, in a transaction.
func (e *Engine) withdraw(r *run, sub *task, why string) []event {
	return e.withdrawFrom(r, sub, why, map[*task]bool{sub: true})
}

func (e *Engine) withdrawFrom(r *run, sub *task, why string, seen map[*task]bool) []event {
	var events []event
	for _, t := range r.tasks {
		if seen[t] || !slices.Contains(t.def.Needs, sub.def.ID) {
			continue
		}
		seen[t] = true
		asked := t.asks()
		if e.afterVisit != nil {
			e.afterVisit(t.def.ID)
		}
		switch {
		case t.active() != nil:
			a := t.active()
			if a.sessionID != "" {
				r.pendingStops = append(r.pendingStops, a.sessionID)
			}
			e.endAttempt(r, a, ledger.AttemptCancelled, "withdrawn", why)
			t.extra++
			r.note(session.ActivityStatus, "task %s: attempt %d withdrawn: %s", t.def.ID, a.n, why)
			events = append(events, event{"attempt.withdrawn", map[string]any{"task": t.def.ID, "attempt": a.n, "needs": sub.def.ID}})
		case t.candidate != nil && t.kept(t.candidate.n):
			// A continuation's result to verify again, the attempt that
			// made it cut while it was verified: given back, as the
			// attempt verifying it in a run the engine holds is (#623,
			// review round 1). One a withdrawal took back already was
			// given back then.
			t.extra++
			r.note(session.ActivityStatus, "task %s: attempt %d withdrawn before its result was verified again: %s", t.def.ID, t.candidate.n, why)
			events = append(events, event{"attempt.withdrawn", map[string]any{"task": t.def.ID, "attempt": t.candidate.n, "needs": sub.def.ID}})
		case t.state == ledger.TaskSucceeded, asked:
			r.dropResult(t)
			t.extra++
			r.note(session.ActivityStatus, "task %s: its result is withdrawn: %s", t.def.ID, why)
			events = append(events, event{"task.withdrawn", map[string]any{"task": t.def.ID, "needs": sub.def.ID}})
		}
		// What its attempts asked rested on the input withdrawn too (S3).
		e.cancelAsked(r, t, why)
		// Everything it made rested on the input withdrawn: the next
		// attempt starts from the new result, not from any of it.
		if n := t.lastN(); n > t.withdrawn {
			t.withdrawn = n
		}
		t.repair, t.candidate, t.checkpoint, t.refused, t.unusable = nil, nil, nil, nil, nil
		if asked || t.state != ledger.TaskFailed && t.state != ledger.TaskCancelled {
			t.state, t.reason = ledger.TaskBlocked, why
		}
		r.markTask(t)
		events = append(events, e.withdrawFrom(r, t, "needs "+t.def.ID+", withdrawn", seen)...)
	}
	return events
}

// PauseRun pauses a managed run's dispatch: attempts in flight go on,
// none starts. Unpaused, it dispatches what is ready, once the pause is
// recorded. Pause is the same with a receipt.
func (e *Engine) PauseRun(ctx context.Context, runID string, paused bool) error {
	r, err := e.managedRun(runID)
	if err != nil {
		return err
	}
	e.mu.Lock()
	stopped := r.stoppedAt != nil
	e.mu.Unlock()
	if stopped {
		return ErrRunStopped
	}
	var was pauseMark
	var refused error
	err = e.transact(ctx, r, func() tx {
		was = r.pauseMarkOf()
		if refused = e.continued(r); refused != nil {
			return tx{}
		}
		return tx{events: r.setPaused(paused)}
	}, func() {
		// Not recorded: as it was, so a dispatch never rests on a pause
		// or an unpause the ledger does not have.
		r.restorePause(was)
		r.note(session.ActivityError, "the ledger could not record the %s", map[bool]string{true: "pause", false: "unpause"}[paused])
	})
	if err == nil && refused != nil {
		return refused
	}
	if err == nil && !paused {
		e.pumpLocked(r)
	}
	return err
}

// CancelTask cancels a task: its attempt in flight is ended (its session
// stopped), the task is cancelled, and the tasks that need it are blocked
// for good. Cancel is the same with a receipt.
func (e *Engine) CancelTask(ctx context.Context, runID, taskID string) error {
	r, t, err := e.taskIn(runID, taskID, cancellable)
	if err != nil {
		return err
	}
	var refused error
	err = e.transact(ctx, r, func() tx {
		if refused = e.continued(r); refused != nil || cancellable(t) != nil {
			return tx{} // continued or ended meanwhile
		}
		return tx{events: e.cancelTask(r, t)}
	}, nil)
	if e.beforeCancelPump != nil {
		e.beforeCancelPump(runID)
	}
	e.afterTransact(r, err)
	if err == nil {
		return refused
	}
	return err
}

// RetryTask gives a failed or cancelled task one more attempt: it is ready
// again, dispatched as the run takes it, once the retry is recorded. Retry
// is the same with a receipt.
func (e *Engine) RetryTask(ctx context.Context, runID, taskID string) error {
	r, t, err := e.taskIn(runID, taskID, retryable)
	if err != nil {
		return err
	}
	if e.afterLookup != nil {
		e.afterLookup(runID)
	}
	var refused error
	err = e.transact(ctx, r, func() tx {
		if refused = e.continued(r); refused != nil || retryable(t) != nil {
			return tx{} // continued or changed meanwhile
		}
		if refused = e.pastDeadline(r, TaskRetry); refused != nil {
			return tx{} // past the run's deadline: no attempt starts
		}
		if refused = r.endingRefusal(TaskRetry); refused != nil {
			return tx{} // a Stop ends what runs of it: nothing starts
		}
		if refused = r.retryNeedsRoom(t, "retry"); refused != nil {
			return tx{}
		}
		return tx{events: e.retryTask(r, t)}
	}, nil)
	e.afterTransact(r, err)
	if err == nil {
		return refused
	}
	return err
}

// InManagedRun reports whether a session is a member of a managed run,
// whose members are never added by hand (AddMember's ErrManaged).
func (e *Engine) InManagedRun(sessionID string) bool {
	v, ok := e.bySession.Load(sessionID)
	return ok && v.(sessionMember).r.managed
}

// AttemptOf reports the task and attempt a session is, in a managed run.
func (e *Engine) AttemptOf(sessionID string) (runID, taskID string, n int, ok bool) {
	v, found := e.bySession.Load(sessionID)
	if !found {
		return "", "", 0, false
	}
	sm := v.(sessionMember)
	if sm.a == nil {
		return "", "", 0, false
	}
	return sm.r.id, sm.a.t.def.ID, sm.a.n, true
}

// taskLine is the line typed into an attempt's session: where its task is,
// how to submit, and what a done is not.
func taskLine(t Task, n int) string {
	if t.Kind == TaskReview {
		return fmt.Sprintf("Conductor review %q, attempt %d: read %s/task.md here, or call the task_context tool, and review the candidate it names. Do not commit. Submit your verdict once with the task_result tool, or \"conductor task result --verdict approved|needs_changes --finding ...\". A done or a handoff does not finish a task.", t.ID, n, taskDir)
	}
	return fmt.Sprintf("Conductor task %q, attempt %d: read %s/task.md here, or call the task_context tool, and do it. Commit your work, then submit it once with the task_result tool, or \"conductor task result --summary ...\". A done or a handoff does not finish a task.", t.ID, n, taskDir)
}
