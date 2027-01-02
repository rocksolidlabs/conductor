package crew

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rocksolidlabs/conductor/internal/crew/ledger"
	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/version"
)

// A continuation (docs/plans/agent-harness-order.md, decision 9; row 8 of
// #334): a managed run the server no longer runs (interrupted by the
// server's end, stopped, or finished) goes on as a new run of the same
// crew as launched, from the same base. The results that stood are
// imported by reference, the attempts spent are counted against their
// tasks, a result that was being verified (when the server ended, or the
// run was stopped) is verified again without a session, and the rest is
// dispatched as new. An attempt whose launch was
// never known (uncertain) waits for a person: its task fails with why, and
// a retry allows one more attempt. Nothing is retried on its own.

// Loaded is a run as the ledger has it, for a continuation, for the record
// written after a recovery and for a task read of a run the engine does
// not hold. Prerequisites are its prerequisites' receipts, without their
// logs. Imported are the attempt rows its tasks' results were imported
// from by reference, by the reference (run/task/n), read from the runs
// that hold them (LoadImports): empty unless read. FailedChecks are the
// receipts that failed its attempts failed at a check or a verify step,
// one each (FailingReceipt), without their logs: a continuation hands the
// one of a task's last attempt to its first (taskfile.go). Launch is the
// crew as launched of the run's chain, the crew JSON of its launch row
// (LaunchCrew), where its people and its tasks' owners are read from; ""
// reads the run's own row.
type Loaded struct {
	Run           ledger.RunRow
	Launch        string
	Tasks         []ledger.TaskRow
	Attempts      []ledger.AttemptRow
	Messages      []ledger.MessageRow
	Prerequisites []ledger.PrerequisiteRow
	Imported      map[string]ledger.AttemptRow
	FailedChecks  []ledger.CheckRow
	// Holds are its decisions' holds of its tasks, active and released, and
	// HeldDecisions the decisions of the active ones (decisions_continue.go).
	Holds         []ledger.HoldRow
	HeldDecisions map[int64]ledger.DecisionRow
	// Origin is its row of run_origin (origin.go), nil for a run with
	// none.
	Origin *ledger.OriginRow
}

// LoadImports reads into from.Imported the attempt rows of the results its
// tasks imported by reference (a continuation's: the row stays in the run
// that made it, which the task row's ImportedFrom names), so a task read
// from the ledger says what such a result's attempt submitted, as the run
// reports it while the engine holds it. A run the ledger has not is passed
// over (the result reads with its commit alone); a read that fails is the
// error.
func LoadImports(ctx context.Context, l Ledger, from *Loaded) error {
	runs := map[string][]ledger.AttemptRow{}
	for _, row := range from.Tasks {
		runID, taskID, n, ok := parseImport(row.ImportedFrom)
		if !ok || taskID != row.ID || n != row.ResultAttempt || runID == from.Run.ID {
			continue
		}
		attempts, read := runs[runID]
		if !read {
			src, found, err := l.Load(ctx, runID)
			if err != nil {
				return fmt.Errorf("the ledger could not read run %s: %w", runID, err)
			}
			if found {
				attempts = src.Attempts
			}
			runs[runID] = attempts
		}
		if ra := byN(attempts, taskID, n); ra.N == n {
			if from.Imported == nil {
				from.Imported = map[string]ledger.AttemptRow{}
			}
			from.Imported[row.ImportedFrom] = ra
		}
	}
	return nil
}

// candidate is a result a continuation verifies again: the interrupted
// attempt's number, commit and start, and what it submitted.
type candidate struct {
	n      int
	commit string
	start  string
	result Result
}

// ContinueOptions is what a continuation carries beyond the run it
// continues: a person's Request changes of a candidate of that run's chain
// (Repair), asked by Actor as the command Command, for a run the engine no
// longer runs (docs/plans/review-repair.md, RV1 PR-2c). The zero value is
// a plain continuation (ContinueRun).
type ContinueOptions struct {
	Repair  *RepairRequest
	Actor   string
	Command Command
}

// validate holds o to what a continuation that carries a repair needs: a
// command id of the pattern, an actor, and a request of a batch's shape.
func (o ContinueOptions) validate() error {
	if o.Repair == nil {
		return nil
	}
	if !CommandIDPattern.MatchString(o.Command.ID) {
		return ErrBadCommandID
	}
	if o.Actor == "" {
		return fmt.Errorf("%w: a repair a continuation carries names who asked for it", ErrBadChangeRequest)
	}
	return o.Repair.Request.validate()
}

// ContinueRun makes the run that continues runID, a managed run the ledger
// has: interrupted, stopped or finished, and not continued yet. The new run
// names the old in ResumedFrom (the ledger's ContinuedFrom) and the old
// names it in ResumedBy (ContinuedBy). A run still going is refused
// (ErrRunRunning), one continued already with RunResumedError. A run
// whose chain of continuations is longer than a server reads, more than
// maxChain (10,000) runs with runID among them, is refused
// (ErrChainTooLong) with nothing made or moved: the chain's decisions are
// read whole or the continuation is not made (readDecisionHistory). The
// label is the old run's when none is given and the engine still holds it.
// It is ContinueRunWith with no options.
func (e *Engine) ContinueRun(ctx context.Context, runID, label string) (*Run, error) {
	return e.ContinueRunWith(ctx, runID, label, ContinueOptions{})
}

// ContinueRunWith is ContinueRun with what the continuation carries. With
// a Repair it is a person's Request changes of a run the engine does not
// run (finished and let go, stopped, or from before a restart), made as
// the continuation of it, never a new launch: the source's crew, base and
// package as ContinueRun carries them. The candidate must be the one the
// chain's history leaves standing (standingCandidate, as RequestChanges
// judges it in a continuation): the repaired task's result as imported,
// named by its reference (Repair.Imported, "<run>/<task>/<n>"; "" names
// an attempt of runID), or a failed task's last kept attempt, having
// submitted that commit. That candidate is not imported: the task gets
// the repair (its attempt starting at the candidate, or where its attempt
// started when it was refused before its checks, repair.start), one more
// attempt when its are spent, and the tasks that need it, transitively,
// import nothing either (the withdrawal's rule, applied before anything is
// dispatched). The continuation's first transaction (run.created) holds
// the repair with the command's row and its settled receipt under Actor
// and Command.ID, the intent and arguments RequestChanges gives the same
// request, so a resend of the command to the continuation answers that
// receipt (a repeat) and the API finds it by its id.
//
// Refused with nothing made, no run and no receipt: a request not of a
// batch's shape, or one too large for the run (FitChangeRequest, with the
// crew and package as launched); a Command.ExpectedRevision that is not
// the source run's revision (ErrStaleRevision); a task the crew has not
// (ErrTaskNotFound), a review task (ErrTaskState); a candidate that does
// not stand (ErrStaleCandidate, in words that say what stands); gates the
// reopen would ask again with no room for them (decision_limit); and
// whatever refuses a plain continuation. A continuation exists for anyone
// else only once its first transaction has committed (run.continuation):
// until then nothing but that transaction writes it, and a Stop of it is
// refused as of no such run and unmakes it (ErrRunStopped here). One whose
// first transaction is refused, fails or is unmade is discarded whole
// (discard): no run of it, stopped or not, no command, the source as it
// was.
func (e *Engine) ContinueRunWith(ctx context.Context, runID, label string, o ContinueOptions) (*Run, error) {
	if e.ledger == nil {
		return nil, ErrNoLedger
	}
	if err := ValidateLabel(label); err != nil {
		return nil, err
	}
	if err := o.validate(); err != nil {
		return nil, err
	}
	if o.Repair != nil {
		rq := *o.Repair
		rq.Imported = cmp.Or(rq.Imported, fmt.Sprintf("%s/%s/%d", runID, rq.Task, rq.Attempt))
		o.Repair = &rq
	}
	e.flushPending(ctx, runID)
	old, label, err := e.markContinuing(runID, label)
	if err != nil {
		return nil, err
	}
	if e.beforeContinue != nil {
		e.beforeContinue(runID)
	}
	undo := func() {
		if old != nil {
			e.mu.Lock()
			old.resuming = false
			e.mu.Unlock()
		}
	}
	from, ok, err := e.ledger.Load(ctx, runID)
	if err != nil {
		undo()
		return nil, err
	}
	if !ok {
		undo()
		return nil, ErrRunNotFound
	}
	if from.Run.ContinuedBy != "" {
		undo()
		return nil, &RunResumedError{By: from.Run.ContinuedBy}
	}
	if from.Run.State == ledger.RunRunning {
		undo()
		return nil, ErrRunRunning
	}
	if o := from.Origin; o != nil && !o.Deadline.IsZero() && !e.now().Before(o.Deadline) {
		// The chain's time limit has passed: it takes no continuation, a
		// person's request for changes among them.
		undo()
		return nil, fmt.Errorf("%w (it was %s)", ErrTimeLimitPassed, o.Deadline.Format(time.RFC3339))
	}
	if want := o.Command.ExpectedRevision; o.Repair != nil && want > 0 && want != from.Run.Revision {
		undo()
		return nil, fmt.Errorf("%w: expected %d, run %s is at %d", ErrStaleRevision, want, runID, from.Run.Revision)
	}
	var c Crew
	if err := json.Unmarshal([]byte(from.Run.Crew), &c); err != nil {
		undo()
		return nil, fmt.Errorf("the run's crew as launched cannot be read: %w", err)
	}
	// Its people and its tasks' owners are the launch's, which this
	// continuation's row keeps too: a continuation an older build made
	// wrote its row without them.
	if launch, ok := launchCrewOf(from); ok {
		c = c.withPeopleOf(launch)
	}
	if !c.Managed() {
		undo()
		return nil, fmt.Errorf("%w: the run's crew as launched has no tasks", ErrTaskState)
	}
	h, err := e.readHistory(ctx, from)
	if err != nil {
		undo()
		return nil, err
	}
	if h.dec, err = e.readDecisionHistory(ctx, from); err != nil {
		undo()
		return nil, err
	}
	// A comparison's chain is bounded (compareChainRoom): refused here, no
	// run made; its settling is read from the chain.
	if c.Compare != nil {
		if err := e.compareChainRoom(ctx, from, h); err != nil {
			undo()
			return nil, err
		}
		if h.settled, err = e.readCompareHistory(ctx, from); err != nil {
			undo()
			return nil, err
		}
	}
	// A run launched from a ticket goes on with its package: the same
	// bytes, the same ticket, never a new launch.
	pkg, err := packageOfRow(from.Run)
	if err != nil {
		undo()
		return nil, err
	}
	if o.Repair != nil {
		// Measured with the crew and the package as launched, before
		// anything is made, as RequestChanges measures it.
		var p *Package
		if pkg != nil {
			p = &pkg.p
		}
		if err := FitChangeRequest(c, p, o.Repair.Task, o.Repair.Request); err != nil {
			undo()
			return nil, err
		}
	}
	// Prepared at its own base, never at the directory's HEAD: the
	// commit its manifest and its prerequisites are read at.
	p, err := e.prepare(ctx, c, from.Run.Base, pkg)
	if err != nil {
		undo()
		return nil, err
	}
	p.continuation = true
	// Its id is minted against the runs the engine holds; one the ledger
	// has (a planned run's) is refused by the continuation's first
	// transaction before anything is made, and another is minted.
	var r *run
	for try := 1; ; try++ {
		r, _ = e.addRun(c, p, label, "", pkg)
		if from.Origin != nil {
			// Where its chain came from, and its deadline, as a person's
			// run: the row's copy has no operation id.
			row := continuedOrigin(*from.Origin, r.id)
			e.mu.Lock()
			r.origin = &row
			e.mu.Unlock()
		}
		if e.afterAdd != nil {
			e.afterAdd(r.id)
		}
		err := e.startContinued(ctx, r, from, h, old, o)
		if err == nil {
			break
		}
		// Its first transaction did not commit: nothing of it is kept,
		// and nothing else wrote it (run.continuation).
		e.discard(r)
		e.launched(r)
		if minted(err, try) {
			continue
		}
		undo()
		if errors.Is(err, errNeverMade) {
			// A Stop came first and unmade it (unmake).
			return nil, fmt.Errorf("%w: the continuation was stopped before it was made", ErrRunStopped)
		}
		return nil, err
	}
	defer e.launched(r)
	// Its chain's deadline holds: armed once its first transaction has
	// committed.
	e.watchDeadline(r)
	out, ok := e.Get(r.id)
	if !ok {
		return nil, ErrRunNotFound
	}
	return &out, nil
}

// flushPending writes what a run the engine holds has kept for the ledger (the
// rows and events of changes whose commits failed), so a continuation
// reads it whole; markContinuing refuses one that still has some. A run
// stopped before its launch was recorded, its stop refused by the ledger,
// holds that stop: the run's first transaction (transactFirst), written
// now as one, its row first through CreateRun, so an id the ledger has
// is refused still and the run, another's, let go (dropForeign). Nothing
// else of a run whose launch is not recorded is written (errLaunching):
// it has nothing pending, its launch's refused commit dropped with it.
func (e *Engine) flushPending(ctx context.Context, runID string) {
	e.mu.Lock()
	r := e.runs[runID]
	first := r != nil && r.unrecorded() && r.stoppedAt != nil
	e.mu.Unlock()
	if r == nil {
		return
	}
	if first {
		if err := e.transactFirst(ctx, r, func() tx { return tx{} }, nil); errors.Is(err, ErrRunExists) {
			e.dropForeign(r)
		}
		return
	}
	_ = e.transact(ctx, r, func() tx { return tx{} }, nil)
}

// markContinuing marks the run the engine holds as being continued
// (resuming), or refuses it: legacy, still going, continued already or
// being so, or holding changes the ledger has not taken (ErrRunUnsettled). The mark is made under the run's txMu: a change of it under
// way commits first, and every later one sees the mark and refuses
// (ErrRunContinued), so the rows a continuation reads are the run's last.
// A run the engine does not hold (old nil) is the ledger's to judge. The
// label is the run's when none is given.
func (e *Engine) markContinuing(runID, label string) (*run, string, error) {
	e.mu.Lock()
	old := e.runs[runID]
	e.mu.Unlock()
	if old == nil {
		return nil, label, nil
	}
	old.txMu.Lock()
	defer old.txMu.Unlock()
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.runs[runID] != old {
		return nil, "", ErrRunNotFound
	}
	switch {
	case old.dirty():
		return nil, "", ErrRunUnsettled
	case !old.managed:
		return nil, "", fmt.Errorf("%w: a legacy run is resumed, not continued", ErrTaskState)
	case old.stopping && !old.stopDone, old.ending != nil:
		return nil, "", ErrRunStopped
	case old.stoppedAt == nil && old.outcome == "":
		return nil, "", ErrRunRunning
	case old.resumedBy != "":
		return nil, "", &RunResumedError{By: old.resumedBy}
	case old.resuming:
		return nil, "", &RunResumedError{}
	}
	old.resuming = true
	if label == "" {
		label = old.label
	}
	return old, label, nil
}

// history is what a continuation takes from the runs it continues: the
// source's task rows, each task's last attempt kept and counted (along
// ContinuedFrom when the source made none), the attempt after it whose
// worktree could not be made usable when the task's last is one
// (unusable), whether such an attempt refused the last one's checkpoint
// (refusedCP), the imported results with where each was found, and the
// receipt that failed the last attempt at a check (failed).
type history struct {
	rows      map[string]ledger.TaskRow
	last      map[string]ledger.AttemptRow
	unusable  map[string]ledger.AttemptRow
	refusedCP map[string]bool
	refs      map[string]ledger.AttemptRow
	refOf     map[string]string
	// crews is the crew, its JSON, of each run that one of these is of.
	crews map[string]string
	// checks is each review's last attempt that gave a verdict, withdrawn
	// or not (checkBefore).
	checks map[string]ledger.AttemptRow
	// failed is the receipt that failed each task's last attempt, when it
	// failed at a check or a verify step, from the run that holds it.
	failed map[string]*failedCheck
	// dec is what the continuation takes of the chain's decisions
	// (decisions_continue.go).
	dec decisionHistory
	// settled is a comparison's chain's newest compare.settled, nil for
	// none (compare_step.go): its compare step starts from it.
	settled []SettledCandidate
}

// UncountedAttempt reports whether an attempt's row is one not counted: its
// worktree could not be made usable (steps.go), failed with no result at a
// stage of the project manifest, or, for a run launched from a ticket, it
// could not start as its plan revision approved, at "package" or "agent"
// (launchStage), or it could not be handed the receipt of the check that
// failed the attempt before (receiptStage), its task's decisions
// (decisionsStage), or its change request's evidence files
// (evidenceStage). A continuation passes over it
// as the run that made it did.
func UncountedAttempt(a ledger.AttemptRow) bool {
	return a.State == ledger.AttemptFailed && a.ResultCommit == "" && (manifestStage(a.Stage) || launchStage(a.Stage) || a.Stage == receiptStage || a.Stage == decisionsStage || a.Stage == evidenceStage)
}

// manifestStage reports whether stage is a project manifest's: one of its
// phases' steps, "ready" for the tree's readiness not recorded (treeReady:
// its tree.ready refused), or "manifest" for one that could not be
// resolved. A checkout's "ready" (its ready phase changed tracked files)
// is a result's, which its row carries, so UncountedAttempt never takes it.
func manifestStage(stage string) bool {
	return stage == "manifest" || stage == "ready" || strings.HasPrefix(stage, "setup ") || strings.HasPrefix(stage, "service ") || strings.HasPrefix(stage, "ready ")
}

// readHistory reads the history a continuation of from takes, before the
// continuation is made: a run the ledger cannot read refuses it with
// nothing made.
func (e *Engine) readHistory(ctx context.Context, from Loaded) (history, error) {
	rows := map[string]ledger.TaskRow{}
	for _, row := range from.Tasks {
		rows[row.ID] = row
	}
	// An attempt is a task's last only when a withdrawal has not taken it
	// back, and when it is within the attempts the task's row counts: the
	// history the continued run had (a ledger whose ancestor was changed
	// after it was continued has attempts past it).
	usable := func(a ledger.AttemptRow) bool {
		row := rows[a.TaskID]
		return a.N > row.Withdrawn && a.N <= row.Attempts
	}
	// last is each task's highest counted attempt, top its highest, and
	// uncounted its attempts whose worktree could not be made usable.
	last, top := map[string]ledger.AttemptRow{}, map[string]ledger.AttemptRow{}
	uncounted := map[string][]ledger.AttemptRow{}
	checks := map[string]ledger.AttemptRow{}
	consider := func(a ledger.AttemptRow) {
		if row := rows[a.TaskID]; row.Kind == TaskReview && a.State == ledger.AttemptSucceeded && a.N <= row.Attempts && a.N > checks[a.TaskID].N {
			checks[a.TaskID] = a
		}
		if !usable(a) {
			return
		}
		if a.N > top[a.TaskID].N {
			top[a.TaskID] = a
		}
		if UncountedAttempt(a) {
			uncounted[a.TaskID] = append(uncounted[a.TaskID], a)
			return
		}
		if a.N > last[a.TaskID].N {
			last[a.TaskID] = a
		}
	}
	for _, a := range from.Attempts {
		consider(a)
	}
	// The results imported by reference: from this run's rows, or from the
	// run an earlier continuation imported them from (the reference is
	// kept as it was). Read before the transaction: the ledger's one
	// connection serves no reader inside one. A run that cannot be read,
	// here or in the walk back below, ends the continuation before it is
	// made (readErr): read without it,
	// a task could start at the wrong commit, and the link made would
	// leave no second try once the ledger reads again.
	var readErr error
	sources := map[string]Loaded{from.Run.ID: from}
	source := func(ref string) (ledger.AttemptRow, bool) {
		runID, taskID, n, ok := parseImport(ref)
		if !ok {
			return ledger.AttemptRow{}, false
		}
		src, ok := sources[runID]
		if !ok {
			loaded, found, err := e.ledger.Load(ctx, runID)
			if err != nil {
				readErr = cmp.Or(readErr, fmt.Errorf("the ledger could not read run %s: %w", runID, err))
			}
			if err != nil || !found {
				return ledger.AttemptRow{}, false
			}
			sources[runID] = loaded
			src = loaded
		}
		row := byN(src.Attempts, taskID, n)
		return row, row.N == n
	}
	// A task the run made no attempt at (continued while paused, and
	// stopped again) takes its last attempt from the run it continued,
	// and so back: attempt numbers run on across continuations, so the
	// highest is the latest, and with it its checkpoint, its refusal or
	// its candidate. So does a review whose checks here gave no verdict:
	// the last that gave one is the check before its next.
	seen := map[string]bool{from.Run.ID: true}
	for prevID := from.Run.ContinuedFrom; prevID != "" && !seen[prevID]; {
		lacking := false
		for _, row := range from.Tasks {
			_, made := last[row.ID]
			_, checked := checks[row.ID]
			if !made && row.Attempts > row.Withdrawn || !checked && row.Kind == TaskReview && row.Attempts > 0 {
				lacking = true
				break
			}
		}
		if !lacking {
			break
		}
		seen[prevID] = true
		prev, found, err := e.ledger.Load(ctx, prevID)
		if err != nil {
			return history{}, fmt.Errorf("the ledger could not read run %s: %w", prevID, err)
		}
		if !found {
			break
		}
		sources[prevID] = prev
		for _, a := range prev.Attempts {
			consider(a)
		}
		prevID = prev.Run.ContinuedFrom
	}
	// A result's attempt, found where the row says, or else in this run
	// or back along ContinuedFrom: the reference recorded is where it was
	// found. One found nowhere is not imported (the task fails, for a
	// person to retry), never made a success with nothing behind it.
	find := func(row ledger.TaskRow) (string, ledger.AttemptRow, bool) {
		if _, taskID, n, ok := parseImport(row.ImportedFrom); ok && taskID == row.ID && n == row.ResultAttempt {
			if ra, ok := source(row.ImportedFrom); ok {
				return row.ImportedFrom, ra, true
			}
		}
		seen := map[string]bool{}
		for runID := from.Run.ID; runID != "" && !seen[runID]; {
			seen[runID] = true
			ref := runID + "/" + row.ID + "/" + strconv.Itoa(row.ResultAttempt)
			if ra, ok := source(ref); ok {
				return ref, ra, true
			}
			src, ok := sources[runID]
			if !ok {
				break
			}
			runID = src.Run.ContinuedFrom
		}
		return "", ledger.AttemptRow{}, false
	}
	refs := map[string]ledger.AttemptRow{}
	refOf := map[string]string{}
	for _, row := range from.Tasks {
		if row.State != ledger.TaskSucceeded && !asking(row.Kind, row.State, true) || row.ResultAttempt == 0 || row.ResultAttempt <= row.Withdrawn {
			continue
		}
		if ref, ra, ok := find(row); ok {
			refs[row.ID], refOf[row.ID] = ra, ref
		}
	}
	if readErr != nil {
		return history{}, readErr
	}
	// A task whose last attempt could not be made usable: the next starts
	// where it did, and the last counted one's checkpoint is refused when
	// an attempt after it, made there, could not be made usable.
	unusable, refusedCP := map[string]ledger.AttemptRow{}, map[string]bool{}
	for id, t := range top {
		la, hasLast := last[id]
		if UncountedAttempt(t) && (!hasLast || t.N > la.N) {
			unusable[id] = t
		}
		if !hasLast || la.Checkpoint == "" {
			continue
		}
		if cp := decodeCheckpoint(la.Checkpoint); cp != nil && cp.commit != la.StartCommit {
			for _, u := range uncounted[id] {
				// Only the manifest's failure refuses the checkpoint's
				// tree; a package or an agent is no fault of it.
				if u.N > la.N && u.StartCommit == cp.commit && manifestStage(u.Stage) {
					refusedCP[id] = true
				}
			}
		}
	}
	// The receipt that failed a task's last attempt at a check or a verify
	// step, from the rows of the run that made the attempt (its
	// FailedChecks), the paths it changed from its finished event: never
	// from memory, so a restart hands the next attempt the same.
	failed := map[string]*failedCheck{}
	for id, la := range last {
		phase, cid, ok := FailedAtCheck(la)
		if !ok {
			continue
		}
		src, ok := sources[la.RunID]
		if !ok {
			continue
		}
		i := slices.IndexFunc(src.FailedChecks, func(c ledger.CheckRow) bool {
			return c.TaskID == la.TaskID && c.N == la.N && c.Phase == phase && c.ID == cid
		})
		if i < 0 {
			continue // its outcome not recorded: no receipt to hand
		}
		row := src.FailedChecks[i]
		changed, err := e.ledger.CheckChanged(ctx, la.RunID, la.TaskID, la.N, cid, row.K)
		if err != nil {
			return history{}, fmt.Errorf("the ledger could not read run %s: %w", la.RunID, err)
		}
		row.Log = nil
		failed[id] = &failedCheck{run: la.RunID, row: row, changed: handedChanged(changed)}
	}
	crews := map[string]string{}
	for id, src := range sources {
		crews[id] = src.Run.Crew
	}
	return history{rows: rows, last: last, unusable: unusable, refusedCP: refusedCP, refs: refs, refOf: refOf, crews: crews, checks: checks, failed: failed}, nil
}

// startContinued sets r up from the run it continues and records it: the
// base and the pause carried, every task as its row and its last attempt
// say (imported, failed, cancelled, verified again, waiting for a person,
// or new), the old run's row naming the new; then the ready tasks are
// dispatched. With o.Repair, the repair is made in the same change, after
// the tasks and the decisions are carried and before anything is readied
// (continuedRepair), and the transaction holds its command's row and
// receipt; a repair refused there fails the transaction, so no run is
// made.
func (e *Engine) startContinued(ctx context.Context, r *run, from Loaded, h history, old *run, o ContinueOptions) error {
	rows, last, refs, refOf := h.rows, h.last, h.refs, h.refOf
	var imported, again, uncertain, held int
	err := e.transactContinued(ctx, r, func() tx {
		r.base, r.paused, r.pausedWhy, r.resumedFrom = from.Run.Base, from.Run.Paused, from.Run.PausedWhy, from.Run.ID
		// An attempt without a worktree was cancelled as the run waited (room.go).
		r.begun = len(h.unusable) > 0 || slices.ContainsFunc(slices.Collect(maps.Values(last)), func(a ledger.AttemptRow) bool { return a.Worktree != "" })
		r.cmp.settled = h.settled
		r.markRun()
		// The prerequisites run again in the continuation, at its base,
		// once this is committed: a host fixed since is seen.
		r.armPrerequisites()
		for _, row := range from.Messages {
			m := &message{seq: row.Seq, from: row.From, to: row.To, text: row.Text, createdAt: row.CreatedAt, typingAt: row.TypingAt, deliveredAt: row.DeliveredAt, ackedAt: row.AckedAt}
			if !row.TypingAt.IsZero() && row.DeliveredAt.IsZero() {
				// Set out to be typed and not entered before the server
				// ended: whether it reached the terminal cannot be told.
				m.uncertain = true
				held++
				r.note(session.ActivityStatus, "message %d from %s to %s may have been typed before the server ended: not typed again, in %s's inbox", m.seq, m.from, m.to, m.to)
			}
			r.messages = append(r.messages, m)
		}
		// The repairs carried from the source's rows, as they were: a
		// comparison's rule judges only the ones this continuation adds.
		carried := map[string]*repair{}
		for _, t := range r.tasks {
			row, ok := rows[t.def.ID]
			if !ok {
				r.markTask(t)
				continue
			}
			t.prior, t.extra, t.withdrawn = row.Attempts, row.Extra, row.Withdrawn
			if rp := decodeRepair(row.Repair); rp != nil {
				t.repair = rp
				carried[t.def.ID] = rp
			}
			la, hasLast := last[t.def.ID]
			if hasLast && la.Checkpoint != "" && t.def.Kind == TaskWork && !h.refusedCP[t.def.ID] {
				if t.checkpoint = decodeCheckpoint(la.Checkpoint); t.checkpoint != nil {
					t.checkpoint.n, t.checkpoint.start, t.checkpoint.branch = la.N, la.StartCommit, la.Branch
				}
			}
			if ua, ok := h.unusable[t.def.ID]; ok {
				// The last attempt could not be made usable: the next starts
				// where it started, as if it had not been made, or where the
				// checkpointed attempt did when it refused the checkpoint.
				u := &unusable{n: ua.N, stage: ua.Stage, err: ua.Error, next: ua.StartCommit}
				if hasLast {
					u.prev = &TaskPrevious{Attempt: la.N, State: la.State, Stage: la.Stage, Error: la.Error}
					if fc := h.failed[t.def.ID]; fc != nil {
						u.prev.Check = fc.handed()
					}
					u.prevResult = la.ResultCommit
					if la.ResultCommit != "" && la.ResultCommit != ua.StartCommit {
						u.prev.Result, u.prev.Branch = la.ResultCommit, la.Branch
					}
					if h.refusedCP[t.def.ID] {
						if cp := decodeCheckpoint(la.Checkpoint); cp != nil {
							u.checkpoint, u.branch, u.checkpointN, u.next = cp.commit, la.Branch, la.N, la.StartCommit
						}
					}
				}
				t.unusable = u
			}
			if fc := h.failed[t.def.ID]; fc != nil && hasLast {
				// Failed at a check: the next attempt is handed its receipt.
				t.priorFailed = &priorFailed{n: la.N, state: la.State, stage: la.Stage, err: la.Error, result: la.ResultCommit, branch: la.Branch, check: fc}
			}
			if hasLast {
				// The standing failed candidate of a task that fails here
				// before it makes an attempt (standingFailed).
				pl := ledger.AttemptRow{RunID: la.RunID, TaskID: la.TaskID, N: la.N, Member: la.Member, Branch: la.Branch, StartCommit: la.StartCommit, ResultCommit: la.ResultCommit, State: la.State, Stage: la.Stage, Error: la.Error, Result: la.Result, Where: la.Where}
				t.priorLast = &pl
			}
			if hasLast && t.def.Kind == TaskWork && la.State == ledger.AttemptFailed && la.ResultCommit != "" && la.StartCommit != "" && refusedBeforeChecks(la.Stage) {
				t.refused = &refusal{n: la.N, start: la.StartCommit, stage: la.Stage, err: la.Error, result: la.ResultCommit, branch: la.Branch}
			}
			// Whether a run of the chain had the checkouts made ready as this one has.
			asNow := func(run string) bool { return madeReady(h.crews[run], t.def.ID) == madeReady(r.crewJSON, t.def.ID) }
			if ca, ok := h.checks[t.def.ID]; ok && asNow(ca.RunID) {
				t.priorCheck = &checked{n: ca.N, commit: ca.StartCommit, res: decodeResult(ca.Result)}
			}
			ra, found := refs[t.def.ID]
			switch {
			case row.State == ledger.TaskSucceeded && row.ResultAttempt > 0 && row.ResultAttempt <= row.Withdrawn:
				// A result a withdrawal took back (a version 3 ledger,
				// migrated): as new.
				t.state, t.reason = ledger.TaskBlocked, ""
				if len(t.def.Needs) == 0 {
					t.state = ledger.TaskReady
				}
			case row.State == ledger.TaskSucceeded && !found:
				t.state, t.reason = ledger.TaskFailed, fmt.Sprintf("its result's attempt %d is not in the ledger: retry it", row.ResultAttempt)
			case row.State == ledger.TaskSucceeded && t.def.Kind == TaskReview && !asNow(ra.RunID):
				// What it looked at is verified again with the files of now (importedResult):
				// it looks again then, at all of it, at no cost to its attempts.
				t.state, t.reason, t.extra = ledger.TaskBlocked, "", t.extra+1
			case row.State == ledger.TaskSucceeded:
				t.result, t.imported = importedResult(row, ra, h.crews[ra.RunID], r.crewJSON), refOf[t.def.ID]
				t.state, t.reason = ledger.TaskSucceeded, ""
				imported++
			case row.State == ledger.TaskFailed:
				t.state, t.reason = ledger.TaskFailed, row.Reason
				if sub := r.reviewed(t); found && sub != nil && refOf[sub.def.ID] != "" {
					// A check that asks goes on asking, on the work it
					// looked at.
					t.result, t.imported = importedResult(row, ra, "", ""), refOf[t.def.ID]
				}
			case row.State == ledger.TaskCancelled:
				// Its words kept (a gate's rejection, Program item DR1:
				// "rejected in dr-4 by Nate: …"), the bare word for none.
				t.state, t.reason = ledger.TaskCancelled, row.Reason
				if t.reason == "" {
					t.reason = "cancelled"
				}
			default:
				switch {
				case hasLast && la.State == ledger.AttemptUncertain:
					t.state, t.reason = ledger.TaskFailed, fmt.Sprintf("attempt %d's launch is uncertain (the server stopped before it was known): retry it to go on", la.N)
					uncertain++
				case hasLast && (la.State == ledger.AttemptInterrupted || la.State == ledger.AttemptStopped) && t.def.Kind == TaskWork && la.ResultCommit != "" && la.Result != "" && strings.HasPrefix(la.Stage, "verifying"):
					// Its result was being verified when the server ended or
					// the run was stopped: verified again, the work kept.
					t.candidate = &candidate{n: la.N, commit: la.ResultCommit, start: la.StartCommit, result: decodeResult(la.Result)}
					t.state, t.reason = ledger.TaskReady, fmt.Sprintf("attempt %d's result %s is verified again", la.N, short(la.ResultCommit))
					again++
				default:
					t.state, t.reason = ledger.TaskBlocked, ""
					if len(t.def.Needs) == 0 {
						t.state = ledger.TaskReady
					}
				}
			}
			r.markTask(t)
		}
		// The decisions of the run continued, with their holds, before
		// anything is readied on them (decisions_continue.go).
		moveDecisions := e.continueDecisions(r, from, h)
		var rc *continuedRepair
		if o.Repair != nil {
			rc = e.carryRepair(r, o)
			if rc.err == nil {
				// What the repair took back is not kept: the candidate and
				// what rested on it.
				imported, again = 0, 0
				for _, t := range r.tasks {
					if t.imported != "" {
						imported++
					}
					if t.candidate != nil {
						again++
					}
				}
			}
		}
		// A comparison's lanes once each task's import and repair are
		// decided, before anything is readied: a lane no applied selection
		// selects is neither repaired nor left without its result
		// (compareContinued); refused, nothing of the continuation is
		// written.
		if e.beforeCompareRule != nil {
			e.beforeCompareRule(r)
		}
		cmpErr := r.compareContinued(rows, h.compareSelected(), carried)
		r.ready()
		e.settleRun(r)
		r.note(session.ActivityStatus, "continues %s: %d results kept, %d verified again, %d uncertain launches waiting for a retry, %d messages carried", from.Run.ID, imported, again, uncertain, len(r.messages))
		w := ev("run.continued", map[string]any{"from": from.Run.ID, "base": r.base, "imported": imported, "reverified": again, "uncertain": uncertain, "messages": len(r.messages), "held": held, "conductor": version.String()})
		var origin *ledger.OriginRow
		if r.origin != nil {
			row := *r.origin
			origin = &row
		}
		if rc != nil {
			w.events = append(w.events, rc.events(r)...)
		}
		w.more = func(ltx LedgerTx) error {
			if rc != nil && rc.err != nil {
				// Refused: nothing of the continuation is written.
				return rc.err
			}
			if cmpErr != nil {
				return cmpErr
			}
			if err := ltx.Continued(from.Run.ID); err != nil {
				return err
			}
			if origin != nil {
				if err := ltx.PutOrigin(*origin); err != nil {
					return err
				}
			}
			// The messages carried, under this run: a later continuation
			// reads them here.
			for _, m := range r.messages {
				if err := ltx.PutMessage(r.messageRow(m)); err != nil {
					return err
				}
			}
			if err := moveDecisions(ltx); err != nil {
				return err
			}
			if rc != nil {
				return rc.record(ltx)
			}
			return nil
		}
		return w
	}, func() {
		// Refused or failed, the continuation is discarded whole
		// (ContinueRunWith): marked here, under the transaction's txMu,
		// so no change of it after this one writes it.
		r.discarded = true
	})
	if errors.Is(err, ledger.ErrContinued) {
		// Continued meanwhile, by another server or request: the one that
		// was is the continuation.
		by := ""
		if again, ok, lerr := e.ledger.Load(ctx, from.Run.ID); lerr == nil && ok {
			by = again.Run.ContinuedBy
		}
		return &RunResumedError{By: by}
	}
	if err != nil {
		return err
	}
	if old != nil {
		// The mark moved its row's revision (ledger.Tx.Continued): read
		// back, so the revision the API and its record give it is the
		// ledger's.
		marked, ok, lerr := e.ledger.Load(ctx, from.Run.ID)
		e.mu.Lock()
		if lerr == nil && ok {
			old.revision = max(old.revision, marked.Run.Revision)
		}
		old.resumedBy = r.id
		old.resuming = false
		// The decisions it held are the continuation's now: its copies go,
		// so nothing finds or applies one through it (ConfirmAuthority),
		// and with them the holds its tasks show (Get, the saved record),
		// which the move released in the ledger (#636, review round 3).
		// Only the engine's mirror: the run continued writes nothing more.
		for _, d := range old.decisions {
			if d.n == 0 || !d.waits() {
				continue
			}
			for _, t := range d.holds {
				t.holds = slices.DeleteFunc(t.holds, func(x *decision) bool { return x == d })
			}
			d.holds = nil
		}
		old.decisions = slices.DeleteFunc(old.decisions, func(d *decision) bool { return d.n != 0 && d.waits() })
		old.note(session.ActivityStatus, "continued as %s", r.id)
		old.touch()
		e.letGo(old)
		e.mu.Unlock()
	}
	// The answered decisions moved are applied now, each in its own
	// transaction (O6).
	e.applyDecisions(r)
	e.pumpLocked(r)
	return nil
}

// continuedRepair is a person's repair a continuation carries, as its
// first change made it (carryRepair): the command, the events of the
// repair, the receipt settled with it, or the refusal that unmakes the
// continuation.
type continuedRepair struct {
	actor   string
	cmd     Command
	args    []string
	t       *task
	changes []event
	err     error
	receipt Receipt
}

// carryRepair makes o's repair in r, the continuation being made, as
// RequestChanges makes it in a run the engine holds (repairCandidate):
// the candidate judged on the task as the continuation carried it, its
// result, the standing failed candidate it read from the chain
// (t.priorLast) and the repair its row kept. The caller holds e.mu, in
// the continuation's first change, with the tasks and the decisions
// carried and nothing readied yet.
func (e *Engine) carryRepair(r *run, o ContinueOptions) *continuedRepair {
	rq := *o.Repair
	rc := &continuedRepair{actor: o.Actor, cmd: o.Command, args: requestArgs(rq)}
	if rc.t = r.task(rq.Task); rc.t == nil {
		rc.err = ErrTaskNotFound
		return rc
	}
	rc.changes, rc.err = e.repairCandidate(r, rc.t, rq)
	return rc
}

// events are the command's events, as act writes them for a command taken
// and settled, around the repair's; its receipt is made here, after the
// continuation's change readied and settled its tasks, so it says the
// task as the transaction leaves it. The caller holds e.mu, in the change.
func (rc *continuedRepair) events(r *run) []event {
	if rc.err != nil {
		return nil
	}
	paused := r.paused
	rc.receipt = Receipt{CommandID: rc.cmd.ID, Intent: intentRequestChanges, Revision: r.revision + 1, Status: ledger.CommandDone, Task: receiptTask(r.taskStateOf(rc.t)), Paused: &paused}
	out := []event{{"command.accepted", map[string]any{"actor": rc.actor, "command": rc.cmd.ID, "intent": intentRequestChanges, "args": rc.args}}}
	out = append(out, rc.changes...)
	return append(out, event{"command." + intentRequestChanges, map[string]any{"actor": rc.actor, "command": rc.cmd.ID, "args": rc.args, "status": rc.receipt.Status, "error": ""}})
}

// record writes the command's row and its settled receipt, in the
// continuation's first transaction: a new run has no command of that id.
func (rc *continuedRepair) record(ltx LedgerTx) error {
	if _, found, err := ltx.Command(rc.actor, rc.cmd.ID, intentRequestChanges, fingerprint(intentRequestChanges, rc.args...)); err != nil {
		return err
	} else if found {
		return errCommandRepeated
	}
	return ltx.Settle(rc.actor, rc.cmd.ID, rc.receipt.Status, rc.receipt)
}

// parseImport reads an import reference, "<run>/<task>/<n>".
func parseImport(ref string) (runID, taskID string, n int, ok bool) {
	parts := strings.Split(ref, "/")
	if len(parts) != 3 {
		return "", "", 0, false
	}
	n, err := strconv.Atoi(parts[2])
	if err != nil || n < 1 || !ValidRunID(parts[0]) || !ValidTaskID(parts[1]) {
		return "", "", 0, false
	}
	return parts[0], parts[1], n, true
}

// decodeRepair reads a task row's repair, a review task's or a person's
// (its start, its request and the review's findings it keeps); nil for an
// empty or unreadable one. A row
// written before a person's repair existed has neither and reads as it did.
func decodeRepair(raw string) *repair {
	var rp TaskRepair
	if raw == "" || json.Unmarshal([]byte(raw), &rp) != nil {
		return nil
	}
	return &repair{review: rp.Review, attempt: rp.Attempt, commit: rp.Commit, start: rp.Start, summary: rp.Summary, findings: rp.Findings, request: rp.Request, from: rp.FindingsFrom}
}

// byN is the attempt row of the task numbered n, or a zero row.
func byN(attempts []ledger.AttemptRow, taskID string, n int) ledger.AttemptRow {
	for _, a := range attempts {
		if a.TaskID == taskID && a.N == n {
			return a
		}
	}
	return ledger.AttemptRow{}
}

// decodeResult reads an attempt row's result; an empty or unreadable one
// is empty. A test that ran as it was written waits: no row says that one runs.
func decodeResult(raw string) Result {
	var res Result
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &res)
	}
	for i := range res.Tests {
		if res.Tests[i].Open() {
			res.Tests[i].State = TestWaits
		}
	}
	return res
}

// importedResult is the result row names, as its attempt's row ra has it. The crew it is
// of and the one that takes it over, their JSON, may make a checkout ready otherwise,
// with other files that git does not keep: then it is built and tested again.
func importedResult(row ledger.TaskRow, ra ledger.AttemptRow, of, now string) *taskResult {
	res := decodeResult(ra.Result)
	out := &taskResult{attempt: row.ResultAttempt, commit: row.ResultCommit, summary: res.Summary, issues: res.Issues, verdict: cmp.Or(res.Verdict, row.Verdict), findings: res.Findings, lines: res.DoneLines, at: ra.ClosedAt, branch: ra.Branch, fix: res.Fix, tests: res.Tests}
	if out.at.IsZero() {
		out.at = time.Now().UTC()
	}
	if row.Kind == TaskReview {
		// The review's candidate, the source attempt's start: a dependent
		// starts there in the continuation too (#351).
		out.reviewed = ra.StartCommit
	}
	if slices.ContainsFunc(out.tests, Test.Pending) || madeReady(of, row.ID) != madeReady(now, row.ID) {
		out.again = &candidate{n: ra.N, commit: ra.ResultCommit, start: ra.StartCommit, result: res}
	}
	return out
}

// reverify makes the attempt that verifies t's candidate again: no
// session, the candidate's commit its result and the start of the work
// its start (where a next attempt goes back to when the candidate is
// refused before its checks, refusedBeforeChecks), not counted against
// the task; the verification follows its record
// (dispatchCandidate). The caller holds e.mu, in the pump.
func (e *Engine) reverify(r *run, t *task, m *member) {
	c := *t.candidate
	ctx, cancel := context.WithCancel(r.ctx)
	n := t.next()
	start := c.start
	if start == "" {
		start = c.commit
	}
	a := &attempt{t: t, m: m, n: n, state: ledger.AttemptReserved, ctx: ctx, cancel: cancel, reservedAt: time.Now().UTC(), inputs: r.inputs(t), start: start, provisional: true,
		worktree: filepath.Join(r.cwd, worktreesDir, r.id, fmt.Sprintf("%s.%d", t.def.ID, n)), where: r.rt.Where()}
	t.attempts = append(t.attempts, a)
	t.extra++
	t.state, t.reason = ledger.TaskRunning, ""
	r.active++
	r.markTask(t)
	r.markAttempt(a)
	r.starts.Add(1)
	r.note(session.ActivityStatus, "task %s: attempt %d verifies again the result %s of attempt %d", t.def.ID, n, short(c.commit), c.n)
	go e.dispatchCandidate(ctx, r, a, c)
}

// dispatchCandidate records a as verifying the candidate's result, then
// verifies it (verify), as a submitted result is after its record.
func (e *Engine) dispatchCandidate(ctx context.Context, r *run, a *attempt, c candidate) {
	defer r.starts.Done()
	t := a.t
	res := c.result
	err := e.transact(ctx, r, func() tx {
		if !a.closedAt.IsZero() {
			return tx{}
		}
		a.provisional = false
		a.launchedAt = time.Now().UTC()
		a.result, a.submitted, a.state = c.commit, &res, ledger.AttemptVerifying
		t.state, t.candidate = ledger.TaskVerifying, nil
		r.markAttempt(a)
		r.markTask(t)
		return ev("result.reverified", map[string]any{"task": t.def.ID, "attempt": a.n, "commit": c.commit, "of": c.n})
	}, func() {
		a.provisional, a.result, a.submitted, a.state = true, "", nil, ledger.AttemptReserved
		t.state, t.candidate = ledger.TaskRunning, &c
	})
	if err != nil {
		_ = e.transact(context.Background(), r, func() tx {
			r.unreserve(a, "the ledger could not record the attempt: "+session.CleanMessage(err.Error()))
			return pausedTx(e.pauseDispatch(r, err), err)
		}, nil)
		return
	}
	e.verifyRecorded(r, a)
}

// verifyRecorded verifies a, recorded as verifying its result (verify),
// unless it closed meanwhile or its run stops, which close it. The caller
// holds neither lock and counts a start in r.starts until it returns.
func (e *Engine) verifyRecorded(r *run, a *attempt) {
	e.mu.Lock()
	closed := !a.closedAt.IsZero() || r.stopping
	if !closed {
		r.checks.Add(1)
	}
	e.mu.Unlock()
	if closed {
		return // cancelled, or the stop closes it
	}
	e.verify(r, a)
}

// Recovered is rec, a managed run's record, as the ledger has the run:
// the run's state (interrupted when the recovery found it running), each
// task as its row and its last attempt say (an attempt interrupted or
// uncertain leaves its task ready or failed with why), the members'
// sessions ended with the server. The server writes it in place of the
// record the run last saved, which may lag the ledger (a snapshot cut
// short by the server's end) or be missing (rec empty): then the run is
// built from the crew as launched and the manifest its row keeps, its log
// empty. Its prerequisites are read from their receipts
// (recoveredPrerequisites), whatever the record said of them, and nothing
// is cleaning: a record that said otherwise at the ledger's revision is
// written again too (UnderWay).
func Recovered(rec Run, from Loaded) Run {
	if rec.ID == "" {
		rec = Run{ID: from.Run.ID, CrewID: from.Run.CrewID, StartedAt: from.Run.CreatedAt, State: RunRunning}
		var c Crew
		if err := json.Unmarshal([]byte(from.Run.Crew), &c); err == nil {
			rec.Name, rec.Goal, rec.Cwd, rec.Isolation, rec.Yolo = c.Name, c.Goal, c.Cwd, c.Isolation, c.Yolo != nil && *c.Yolo
			for _, m := range c.Members {
				rec.Members = append(rec.Members, memberStateOf(m))
			}
			for _, t := range c.Tasks {
				rec.Tasks = append(rec.Tasks, TaskState{ID: t.ID, Member: t.Member, Kind: t.Kind, Needs: slices.Clone(t.Needs), State: ledger.TaskBlocked})
			}
			rec.Manifest = launchedManifest(c, from.Run.Manifest)
			rec.Compare, rec.CI = runCompareOf(c.Compare, c.Tasks), c.CI
		}
		rec.Ticket = ticketOfRow(from.Run)
		if !from.Run.ClosedAt.IsZero() && from.Run.State == ledger.RunStopped {
			at := from.Run.ClosedAt
			rec.StoppedAt = &at
		}
	}
	if rec.Ticket == nil {
		// Its input, which the row keeps: a record written before the
		// run's binding was read says it too.
		rec.Ticket = ticketOfRow(from.Run)
	}
	// Where it came from, as the ledger keeps it: the authority, so a
	// record that lacks it, or says otherwise, says it as the row, and a
	// record that carries one the ledger has no row of says none.
	rec.Origin = originOfRow(from.Origin)
	// The people and the tasks' owners are the launch's, whatever the
	// record said: an older build writes it without them.
	rec.People = nil
	launch, read := launchCrewOf(from)
	if read {
		rec.People = launch.clone().People
	}
	for i := range rec.Tasks {
		t := &rec.Tasks[i]
		def, _ := launch.task(t.ID)
		t.setOwner(launch, def)
	}
	rec.ResumedBy = from.Run.ContinuedBy
	if from.Run.ContinuedFrom != "" {
		rec.ResumedFrom = from.Run.ContinuedFrom
	}
	switch from.Run.State {
	case ledger.RunInterrupted:
		rec.State = RunInterrupted
	case ledger.RunStopped:
		rec.State = RunStopped
	case ledger.RunFinished:
		rec.State = RunFinished
	}
	rec.Managed = &Managed{Revision: from.Run.Revision}
	rec.Paused, rec.PausedWhy, rec.Outcome, rec.NeedsInput, rec.Waits = from.Run.Paused, from.Run.PausedWhy, from.Run.Outcome, 0, ""
	// Its end is the ledger's: the moment its outcome was set, as its row
	// keeps it.
	rec.FinishedAt = nil
	if from.Run.State == ledger.RunFinished && from.Run.Outcome != "" && !from.Run.ClosedAt.IsZero() {
		at := from.Run.ClosedAt
		rec.FinishedAt = &at
	}
	// Nothing runs after the server's end: a tree it left ending is the
	// recovery's (ledger.Recover), not the run's, and so is a prerequisite
	// it left running, which the recovery interrupted. The prerequisites
	// are as their receipts say, not as a record that lags them.
	rec.Cleaning = 0
	if m := rec.Manifest; m != nil {
		read := *m
		read.Prerequisites = recoveredPrerequisites(m.Prerequisites, from.Prerequisites, from.Run.State == ledger.RunRunning)
		rec.Manifest = &read
	}
	rows := map[string]ledger.TaskRow{}
	for _, row := range from.Tasks {
		rows[row.ID] = row
	}
	for i := range rec.Tasks {
		t := &rec.Tasks[i]
		row, ok := rows[t.ID]
		taskStateOfRow(t, row, ok, from.Attempts, from.Imported)
		// The decisions that hold it, as the ledger has its holds: active
		// rows under this run only (I16).
		t.Holds = recoveredHolds(from, t.ID)
	}
	markBlockedForGood(rec.Tasks)
	now := time.Now().UTC()
	for i := range rec.Members {
		m := &rec.Members[i]
		if m.Status == MemberRunning || m.Status == MemberStarting {
			m.Status, m.NeedsInput = MemberEnded, false
			if m.Ended == nil {
				m.Ended = &now
			}
		}
	}
	return rec
}

// UnderWay reports whether rec, a managed run's record, says something of
// the run is under way that only the server running it can be doing: a
// tree being ended, or a prerequisite running. A record at the ledger's
// revision can say so: the journal can write it between a commit and the
// end of what that commit finished (a tree's tree.ended and the drop of
// its count, a generation's last row and its end), and the server can end
// before the next. Nothing runs after the server's end, so the server's
// start writes such a record again as the ledger has it (Recovered), as it
// does one that lags (Codex's review of #422, round 2).
func UnderWay(rec Run) bool {
	if rec.Cleaning != 0 {
		return true
	}
	if m := rec.Manifest; m != nil {
		for _, p := range m.Prerequisites {
			if p.State == "running" {
				return true
			}
		}
	}
	return false
}

// recoveredPrerequisites is a run's prerequisites as their receipts say
// once nothing runs (after the server's end), in the order listed (the
// record's, which is the manifest's): each with its latest receipt's k,
// and the state of that receipt when the generation that ran last reached
// it (passed or failed with its exit, words and time; interrupted), else
// pending. Generations go one at a time and each begins with the first
// prerequisite, so the last began with the first's latest receipt, and a
// receipt that started before it is an earlier generation's. A receipt
// still open in a run the ledger has running is running.
func recoveredPrerequisites(listed []PrerequisiteState, rows []ledger.PrerequisiteRow, runRunning bool) []PrerequisiteState {
	latest := map[string]ledger.PrerequisiteRow{}
	for _, row := range rows {
		if row.K > latest[row.ID].K {
			latest[row.ID] = row
		}
	}
	var since time.Time
	if len(listed) > 0 {
		since = latest[listed[0].ID].StartedAt
	}
	var out []PrerequisiteState
	for _, p := range listed {
		ps := PrerequisiteState{ID: p.ID, State: "pending"}
		row, ok := latest[p.ID]
		if ok {
			ps.K = row.K
		}
		switch {
		case !ok || row.StartedAt.Before(since):
		case row.State == ledger.CheckFinished:
			exit := row.Exit
			ps.Exit, ps.Error, ps.Duration = &exit, row.Error, row.FinishedAt.Sub(row.StartedAt).Milliseconds()
			ps.State = "passed"
			if row.Error != "" {
				ps.State = "failed"
			}
		case row.State == ledger.CheckInterrupted || !runRunning:
			ps.State, ps.Error = "interrupted", row.Error
		default:
			ps.State = "running"
		}
		out = append(out, ps)
	}
	return out
}

// launchedManifest is the project manifest of a run whose record is
// missing, as the run's ledger row keeps the manifest at its base (row,
// manifestRow): where it comes from, the crew's revision or the file's
// blob, and every prerequisite in the manifest's order, those no
// generation reached among them (the file at the base is not read again).
// A row with none is a run without a manifest, or a version 4 run's, whose
// manifest can only be the crew's as launched (setup steps at most); nil
// for a crew with none. The states are recoveredPrerequisites'.
func launchedManifest(c Crew, row string) *RunManifest {
	var mr manifestRow
	if row == "" || json.Unmarshal([]byte(row), &mr) != nil || mr.Source == "" {
		m := c.effectiveManifest()
		if m.empty() {
			return nil
		}
		mr = manifestRow{Source: sourceCrew, Revision: c.ManifestRevision}
		if m.File {
			mr = manifestRow{Source: sourceFile}
		}
		for _, ch := range m.Prerequisites {
			mr.Prerequisites = append(mr.Prerequisites, ch.ID)
		}
	}
	rm := &RunManifest{Source: mr.Source, Revision: mr.Revision, Digest: mr.Digest}
	for _, id := range mr.Prerequisites {
		rm.Prerequisites = append(rm.Prerequisites, PrerequisiteState{ID: id, State: "pending"})
	}
	return rm
}

// taskStateOfRow is st, a task as a record or the crew has it, as the
// ledger has it: its row's state, reason, attempts and import (when it has
// a row), its result's attempt decoded (a snapshot's own kept when it is
// the same attempt; one a continuation imported read from imported, the
// rows LoadImports reads by reference), its last attempt
// (attemptStateOfRow), and the state the recovery concluded for the task
// of an attempt it found interrupted or uncertain. Recovered and
// LoadedTask build a task this one way.
func taskStateOfRow(st *TaskState, row ledger.TaskRow, hasRow bool, attempts []ledger.AttemptRow, imported map[string]ledger.AttemptRow) {
	if hasRow {
		st.State, st.Reason, st.Attempts, st.ImportedFrom = row.State, row.Reason, row.Attempts, row.ImportedFrom
		switch {
		case row.ResultAttempt == 0:
			// Withdrawn, or never made: the snapshot's result goes.
			st.Result = nil
		case st.Result == nil || st.Result.Attempt != row.ResultAttempt:
			ra := byN(attempts, st.ID, row.ResultAttempt)
			if imp, ok := imported[row.ImportedFrom]; ok && row.ImportedFrom != "" {
				ra = imp
			}
			res := decodeResult(ra.Result)
			st.Result = &ResultState{Attempt: row.ResultAttempt, Commit: row.ResultCommit, Summary: res.Summary, Issues: res.Issues, Verdict: row.Verdict, Findings: res.Findings, DoneLines: res.DoneLines, At: ra.ClosedAt, Tests: res.Tests}
		}
	}
	var la ledger.AttemptRow
	for _, a := range attempts {
		if a.TaskID == st.ID && a.N > la.N {
			la = a
		}
	}
	if la.N == 0 {
		return
	}
	as := attemptStateOfRow(la)
	st.Attempt = &as
	switch {
	case la.State == ledger.AttemptUncertain && (st.State == ledger.TaskRunning || st.State == ledger.TaskVerifying):
		st.State, st.Reason = ledger.TaskFailed, fmt.Sprintf("attempt %d's launch is uncertain (the server stopped before it was known): retry it once the run is continued", la.N)
	case la.State == ledger.AttemptInterrupted && (st.State == ledger.TaskRunning || st.State == ledger.TaskVerifying):
		st.State, st.Reason = ledger.TaskReady, fmt.Sprintf("attempt %d was interrupted by the server's end: the run continues it", la.N)
	}
}

// attemptStateOfRow is an attempt's row as the run reports it: its
// number, session, worktree, branch, commits, state, stage, error, times
// and checkpoint. What it submitted and its receipts are a task's own
// read's (LoadedTask, the API's).
func attemptStateOfRow(la ledger.AttemptRow) AttemptState {
	as := AttemptState{N: la.N, SessionID: la.SessionID, Worktree: la.Worktree, Branch: la.Branch, Start: la.StartCommit, Result: la.ResultCommit, State: la.State, Stage: la.Stage, Error: la.Error, Where: la.Where}
	if !la.LaunchedAt.IsZero() {
		at := la.LaunchedAt
		as.StartedAt = &at
	}
	if !la.ClosedAt.IsZero() {
		at := la.ClosedAt
		as.EndedAt = &at
	}
	if c := decodeCheckpoint(la.Checkpoint); c != nil {
		as.Checkpoint = c.api()
	}
	return as
}

// LoadedTask is a task of a run the engine does not hold (let go, or the
// server started since), as the ledger has it: the task as the run would
// report it, from the crew as launched and its rows (taskStateOfRow; a
// result a continuation imported read from from.Imported, which
// LoadImports fills), and every attempt of it in order with what it
// submitted (attemptStateOfRow). It has no preview: nothing answers behind
// a tree the engine let go. ok is false when the run has no such task.
func LoadedTask(from Loaded, taskID string) (TaskState, []AttemptState, bool) {
	st := TaskState{ID: taskID}
	known := false
	var c Crew
	if err := json.Unmarshal([]byte(from.Run.Crew), &c); err == nil {
		for _, t := range c.Tasks {
			if t.ID == taskID {
				st.Member, st.Kind, st.Needs, known = t.Member, t.Kind, slices.Clone(t.Needs), true
			}
		}
	}
	row, hasRow := ledger.TaskRow{}, false
	for _, r := range from.Tasks {
		if r.ID == taskID {
			row, hasRow = r, true
		}
	}
	if !known && !hasRow {
		return TaskState{}, nil, false
	}
	if launch, ok := launchCrewOf(from); ok {
		def, _ := launch.task(taskID)
		st.setOwner(launch, def)
	}
	if hasRow {
		if st.Member == "" {
			st.Member, st.Kind = row.Member, row.Kind
		}
	} else {
		st.State = ledger.TaskBlocked
	}
	taskStateOfRow(&st, row, hasRow, from.Attempts, from.Imported)
	var attempts []AttemptState
	for _, a := range from.Attempts {
		if a.TaskID != taskID {
			continue
		}
		as := attemptStateOfRow(a)
		if a.Result != "" {
			res := decodeResult(a.Result)
			as.Submitted = &res
		}
		attempts = append(attempts, as)
	}
	slices.SortFunc(attempts, func(x, y AttemptState) int { return x.N - y.N })
	return st, attempts, true
}
