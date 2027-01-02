package crew

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"github.com/rocksolidlabs/conductor/internal/crew/ledger"
	"github.com/rocksolidlabs/conductor/internal/gitcli"
	"github.com/rocksolidlabs/conductor/internal/session"
)

// The tests of a result run beside its review (Task.BesideTests). What says
// whether the work builds at all (Check.Builds) runs first and sends it back at
// once; then the result is taken, its review begins, and its tests run on in the
// same checkout. What fails joins the review's findings, whatever the review says:
// one list, and one fix.
//
// A test is a command of the project's own, in whatever language: it passes when it
// exits 0, and no tool's way of saying what failed is known here. One that fails runs
// once more by itself. What fails twice runs on the run's base, in a checkout of its
// own, and when it passes there the change broke it. What fails there too is not
// held against the work where its two runs print nothing that is not printed there.
// Where they do, the review's agent compares them before its verdict stands
// (compares). And a test that passed is not run again on the same files, whoever asks.

// Test is a test of a result beside its review: K is the receipt that says how it
// went, its last on the result, Base names the one of its run without the change,
// where it failed there too, and Words is what there is to say of it.
type Test struct {
	Phase string `json:"phase"` // check (the task's) | verify (the project manifest's)
	ID    string `json:"id"`
	State string `json:"state"`
	K     int    `json:"k,omitempty"`
	Base  string `json:"base,omitempty"`
	Words string `json:"words,omitempty"`
}

// The states of a test.
const (
	TestWaits   = "waits"
	TestRuns    = "runs"
	TestPassed  = "passed"
	TestFailed  = "failed"
	TestBefore  = "before"  // it fails without the change too
	TestDiffers = "differs" // there too, but it does not print the same
)

// testSaid is a test's end in words.
var testSaid = map[string]string{TestPassed: "passed", TestFailed: "fails", TestBefore: "fails without the change too", TestDiffers: "fails without the change too, but does not print the same"}

// maxTests is the most tests a result has, and maxTestWords what each says, in
// characters: all of them within ledger.MaxTests, however JSON keeps them.
const (
	maxTests     = maxChecks + maxManifestSteps
	maxTestWords = 250
)

func testWords(s string) string {
	s = strings.Join(strings.Fields(session.CleanMessage(s)), " ")
	if r := []rune(s); len(r) > maxTestWords {
		s = string(r[:maxTestWords-1]) + "…"
	}
	return s
}

// Open reports whether t is not over.
func (t Test) Open() bool { return t.State == TestWaits || t.State == TestRuns }

// testing reports whether tests of res are under way. The caller holds e.mu.
func (res *taskResult) testing() bool {
	return res != nil && res.tested != nil && !isClosed(res.tested)
}

// openTests are the ids of those. The caller holds e.mu.
func (res *taskResult) openTests() string {
	var ids []string
	for _, t := range res.tests {
		if t.Open() {
			ids = append(ids, t.ID)
		}
	}
	return strings.Join(ids, ", ")
}

// dropResult takes t's result back, and ends its tests once that is committed. The
// caller holds e.mu, in a transaction's change.
func (r *run) dropResult(t *task) {
	if t.result.testing() {
		r.pendingCancels = append(r.pendingCancels, t.result.untest)
	}
	t.result, t.imported = nil, ""
}

// besideReview reports whether t's tests run beside its review: nothing but reviews
// that begin so needs its result. The caller holds e.mu.
func (r *run) besideReview(t *task) bool {
	reviews := 0
	for _, o := range r.tasks {
		if slices.Contains(o.def.Needs, t.def.ID) {
			if !o.def.BesideTests {
				return false
			}
			reviews++
		}
	}
	return reviews > 0 && r.lanes == nil
}

// testsBeside are the commands that Conductor runs beside the review of the result
// that a makes, or checks; none when its checks decide before. tr, a's tree, has
// the manifest. The caller holds e.mu.
func (r *run) testsBeside(a *attempt, tr *tree) []command {
	w := a.t
	if w.def.Kind == TaskReview {
		w = r.reviewed(w)
	}
	if w == nil || !r.besideReview(w) {
		return nil
	}
	_, tests := commandsOf(w, tr, true)
	return tests
}

// testIsConductors says to a's agent, which would run the test id itself, that it
// need not, and to one that checks the work how it goes. The caller holds e.mu.
func (r *run) testIsConductors(a *attempt, id string) string {
	if a.t.def.Kind == TaskWork {
		return "Conductor runs " + id + " on your result itself, while it is checked. Run only the tests of what you change"
	}
	how := "it has not ended"
	if w := r.reviewed(a.t); w != nil && w.result != nil {
		for _, t := range w.result.tests {
			if t.ID == id && !t.Open() {
				how = "it " + testSaid[t.State] + suffix("", t.Words)
			}
		}
	}
	return "Conductor runs " + id + " on this commit itself, and adds to your findings what the change broke: " + how
}

// receiptName names a receipt: "<run>/<task>/<attempt>/<phase>/<id>/<k>".
func receiptName(row ledger.CheckRow) string {
	return fmt.Sprintf("%s/%s/%d/%s/%s/%d", row.RunID, row.TaskID, row.N, cmp.Or(row.Phase, ledger.PhaseCheck), row.ID, row.K)
}

// namedReceipt is the receipt that name names.
func namedReceipt(name string) (c TaskCheck, ok bool) {
	parts := strings.Split(name, "/")
	if len(parts) != 6 {
		return TaskCheck{}, false
	}
	n, err := strconv.Atoi(parts[2])
	k, kerr := strconv.Atoi(parts[5])
	return TaskCheck{Receipt: name, Run: parts[0], Task: parts[1], Attempt: n, Phase: parts[3], ID: parts[4], K: k}, err == nil && kerr == nil
}

// test is the receipt of the test whose failure f is (addFailedTests); ok is false
// for a finding of the review's own.
func (f Finding) test() (c TaskCheck, ok bool) {
	if f.Blocks != BlocksTest {
		return TaskCheck{}, false
	}
	return namedReceipt(f.Receipt)
}

// resultName names t's result by the attempt that made it: "<run>/<task>/<attempt>".
// The caller holds e.mu.
func (r *run) resultName(t *task) string {
	return cmp.Or(t.imported, fmt.Sprintf("%s/%s/%d", r.id, t.def.ID, t.result.attempt))
}

// addFailedTests adds to res, the review's of w, a finding for each of w's tests
// that failed, before the review's own: an approval asks for changes then. from is
// w's name (resultName). Of a test that fails without the change too the review's
// agent says itself what the change broke, where it compared the two.
func (w *taskResult) addFailedTests(from string, res *Result, compared bool) {
	var out []Finding
	for _, t := range w.tests {
		if t.State == TestFailed || t.State == TestDiffers && !compared {
			out = append(out, Finding{Severity: "blocker", Message: fmt.Sprintf("The test %s fails: %s", t.ID, t.Words), Blocks: BlocksTest, Receipt: fmt.Sprintf("%s/%s/%s/%d", from, t.Phase, t.ID, t.K)})
		}
	}
	if len(out) > 0 {
		res.Verdict, res.Findings = VerdictNeedsChanges, append(out, res.Findings...)
	}
}

// testsAmong are the ids of the tests that failed among findings, and the findings
// that are none of them.
func testsAmong(findings []Finding) (ids []string, rest []Finding) {
	for _, f := range findings {
		if c, ok := f.test(); ok {
			ids = append(ids, c.ID)
		} else {
			rest = append(rest, f)
		}
	}
	return ids, rest
}

// untilTested waits until the tests beside a, a review's attempt, are over; false
// when a closed meanwhile.
func (e *Engine) untilTested(r *run, a *attempt) bool {
	e.mu.Lock()
	tested := closedChan
	if w := r.reviewed(a.t); w != nil && w.result != nil && w.result.tested != nil {
		tested = w.result.tested
	}
	e.mu.Unlock()
	select {
	case <-tested:
		return true
	case <-a.ctx.Done():
		return false
	}
}

// heldTest is a test that failed twice, the i-th of its result.
type heldTest struct {
	i           int
	ch          Check
	first, last ran
}

// runTests runs the tests of res, a's result, in its checkout p, one after the
// other, while ctx lasts.
func (e *Engine) runTests(ctx context.Context, r *run, a *attempt, p *place, res *taskResult, tests []command) {
	defer res.untest()
	defer func() { // cut, they did not run
		e.mu.Lock()
		for i := range res.tests {
			if res.tests[i].State == TestRuns {
				res.tests[i].State = TestWaits
			}
		}
		e.mu.Unlock()
	}()
	var held []heldTest
	for i, c := range tests {
		e.mu.Lock()
		res.tests[i].State = TestRuns
		r.touch()
		e.mu.Unlock()
		if k, ok := e.passedBefore(ctx, r, a, *p, c); ok {
			e.testEnded(r, a, res, i, Test{State: TestPassed, K: k, Words: "passed before, on the same files"})
			continue
		}
		first, ok := e.test(ctx, r, a, *p, c.phase, c.ch)
		if !ok {
			return
		}
		if first.words == "" {
			e.testEnded(r, a, res, i, Test{State: TestPassed, K: first.row.K})
			continue
		}
		second, ok := e.test(ctx, r, a, *p, c.phase, c.ch)
		if !ok {
			return
		}
		if second.words == "" {
			e.testEnded(r, a, res, i, Test{State: TestPassed, K: second.row.K, Words: "passed when run once more; the first time: " + first.with(r.onlyIn(first.row, second.row, nil))})
			continue
		}
		held = append(held, heldTest{i, c.ch, first, second})
	}
	if len(held) > 0 {
		e.leave(r, a, p) // its place in the line is the base's now, and its services end
		e.withoutChange(ctx, r, a, res, held)
	}
}

// test is runCheck of a test, after which the checkout is as its commit has it.
func (e *Engine) test(ctx context.Context, r *run, a *attempt, p place, phase string, ch Check) (ran, bool) {
	out, ok := e.runCheck(ctx, r, a, p, phase, ch)
	if ok && !out.row.Stable {
		// Not put back, the next one's comparison says so.
		_, _ = gitcli.Run(ctx, p.dir, "checkout", "--force", "--detach", "--quiet", p.commit)
	}
	return out, ok
}

// baseOwner is the owner of the tree of a's tests without the change, which its
// tests end and no close of a's, which is over.
type baseOwner struct {
	*attempt
	ctx context.Context
}

func (o baseOwner) closed() bool { return o.ctx.Err() != nil }

// withoutChange ends the tests that failed twice: one that passes without the change,
// on the run's base, is held against the work, and so is every one where the base
// cannot be made ready. How one went on those files before counts, and the rest run
// in a checkout of them, built as the result's is.
func (e *Engine) withoutChange(ctx context.Context, r *run, a *attempt, res *taskResult, held []heldTest) {
	dir := a.worktree + ".base"
	var p place
	made := sync.OnceValue(func() (err error) {
		p, _, err = e.checkoutAt(ctx, r, a, baseOwner{a, ctx}, ledger.TreeBase, dir, r.base)
		if err == nil && p.tr != nil {
			_, err = e.prepareTree(ctx, r, a, p.tr)
		}
		if err != nil && ctx.Err() == nil {
			e.mu.Lock()
			r.note(session.ActivityError, "task %s: attempt %d: the version without the change could not be made ready, so what fails is held against the work: %v", a.t.def.ID, a.n, err)
			e.mu.Unlock()
			return err
		}
		builds, _ := commandsOf(a.t, p.tr, true)
		for _, c := range builds { // one may need the change: what the tests then print says so
			_, _ = e.test(ctx, r, a, p, ledger.PhaseBase, c.ch)
		}
		return err
	})
	defer func() {
		if p.dir != "" {
			e.leave(r, a, &p)
			e.dropCheckout(r, p)
		}
	}()
	for _, h := range held {
		base, ok := e.ranBefore(ctx, r, a, filepath.Join(dir, r.prefix), r.base, h.ch.Argv, true)
		if (!ok || base.LogDropped) && made() == nil {
			out, _ := e.test(ctx, r, a, p, ledger.PhaseBase, h.ch)
			base = out.row
		}
		if ctx.Err() != nil {
			return
		}
		end := Test{State: TestFailed, K: h.last.row.K, Words: h.last.words}
		if base.State == ledger.CheckFinished {
			lines := r.onlyIn(h.first.row, base, &h.last.row)
			switch end.Words = h.last.with(lines); {
			case base.Error == "":
			case len(lines) == 0 && failedAlike(h.last.row, base, h.first.row):
				end.State, end.Base = TestBefore, receiptName(base)
			default:
				end.State, end.Base = TestDiffers, receiptName(base)
			}
		}
		e.testEnded(r, a, res, h.i, end)
	}
}

// failedAlike reports whether the commands of a and b ended the same way, with all
// that they and that of c printed kept.
func failedAlike(a, b, c ledger.CheckRow) bool {
	cut := func(row ledger.CheckRow) bool { return row.Total > int64(len(row.Log)) }
	return a.Exit == b.Exit && a.Signal == b.Signal && a.TimedOut == b.TimedOut && a.Stable == b.Stable && (a.PID == 0) == (b.PID == 0) && !cut(a) && !cut(b) && !cut(c)
}

// with says how out failed: with the first of lines, what only it printed, or in the
// words of its end where its output does not say.
func (out ran) with(lines []string) string {
	if lines = slices.DeleteFunc(slices.Clone(lines), marks); len(lines) == 0 || out.row.TimedOut || out.row.Exit == 0 {
		return out.words
	}
	return strings.Join(lines, " ")
}

var (
	colours = regexp.MustCompile(`\x1b\[[0-9;]*m`)
	// timesIn is what is printed otherwise each time, whatever ran: times, and where in
	// a list an item stands.
	timesIn = regexp.MustCompile(`(?i)^\d+\) |\d{4}-\d\d-\d\d[t ]\d\d:\d\d(?::\d\d)?(?:[.,]\d+)?|(?:^|[\s[(=])\d+:\d\d(?::\d\d)?(?:[.,]\d+)?\b|` +
		`(?:\d+(?:[.,]\d+)?\s?(?:[nµum]?s|secs?|seconds?|m|mins?|minutes?|h|hours?)\b\s?)+`)
	numbersIn = regexp.MustCompile(`(?i)\b[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}\b|0x[0-9a-f]+|\b[0-9a-f]{7,64}\b|\d+`)
)

// timeless is a printed line without its times, and shape one without its numbers too.
func timeless(line string) string { return timesIn.ReplaceAllString(line, "#") }
func shape(line string) string    { return numbersIn.ReplaceAllString(timeless(line), "#") }

// marks reports whether line is of marks alone, one for each test, such as "..F.".
func marks(line string) bool {
	kinds := map[rune]bool{}
	for _, c := range line {
		if kinds[c] = true; len(kinds) > 4 || unicode.IsDigit(c) {
			return false
		}
	}
	return true
}

// printed are the lines that the command of row printed, but for colours and where
// its checkout is, and of a line of marks each mark.
func (r *run) printed(row ledger.CheckRow) (lines []string) {
	checkout, _ := r.checkoutOf(row.Dir)
	here := strings.NewReplacer(checkout+string(filepath.Separator), "", checkout, "", filepath.Base(checkout), "")
	for s := range strings.Lines(here.Replace(colours.ReplaceAllString(string(row.Log), ""))) {
		if s = strings.TrimSpace(s); marks(s) {
			lines = append(lines, strings.Split(s, "")...)
		} else {
			lines = append(lines, s)
		}
	}
	return lines
}

// onlyIn are the lines that the command of row printed and that of other, another run
// of it, did not. again, if any, is a run on the files of row: a line counts that it
// printed too, and by its shape alone only where it printed it otherwise.
func (r *run) onlyIn(row, other ledger.CheckRow, again *ledger.CheckRow) (lines []string) {
	mine, steady, twice, varies := r.printed(row), map[string]bool{}, map[string]bool{}, map[string]bool{}
	if again != nil {
		for _, s := range r.printed(*again) {
			steady[timeless(s)], twice[shape(s)] = true, true
		}
	}
	for _, s := range mine {
		if !steady[timeless(s)] {
			varies[shape(s)] = true
		}
	}
	key := func(line string) string {
		if k := shape(line); varies[k] {
			return k
		}
		return timeless(line)
	}
	there := map[string]int{}
	for _, s := range r.printed(other) {
		there[key(s)]++
	}
	for _, s := range mine {
		if k := key(s); there[k] > 0 {
			there[k]--
		} else if again == nil || twice[shape(s)] {
			lines = append(lines, s)
		}
	}
	return lines
}

// checkoutOf splits dir, where a command of a run of the project ran, into its
// checkout and the place in that.
func (r *run) checkoutOf(dir string) (checkout, in string) {
	const sep = string(filepath.Separator)
	under := filepath.Join(r.cwd, worktreesDir) + sep
	parts := strings.SplitN(strings.TrimPrefix(dir, under), sep, 3) // <run>, <task>.<n>.check
	n := min(2, len(parts))
	return under + strings.Join(parts[:n], sep), strings.Join(parts[n:], "")
}

// dropCheckout ends p's tree and removes its folder. One left there by the end of
// the server stands on a commit the repository has, and goes with its run's.
func (e *Engine) dropCheckout(r *run, p place) {
	if p.tr != nil {
		e.mu.Lock()
		p.tr.handed = true
		r.trees.add()
		e.mu.Unlock()
		e.endTree(r, treeEnd{t: p.tr, why: "the tests without the change have run"})
	}
	gone := filepath.Join(filepath.Dir(p.dir), goneFolder+filepath.Base(p.dir))
	e.gitMu.Lock()
	err := os.Rename(p.dir, gone)
	if err == nil {
		_, err = gitcli.Run(r.teardown, r.cwd, "worktree", "remove", p.dir)
	}
	e.gitMu.Unlock()
	if err = errors.Join(err, os.RemoveAll(gone)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		e.mu.Lock()
		r.note(session.ActivityError, "the folder %s could not be removed: %v", p.dir, err)
		e.mu.Unlock()
	}
}

// testEnded records end, how the i-th test of res, a's result, went. With the last
// one the tests are over, and with them, where nothing else is open, the run.
func (e *Engine) testEnded(r *run, a *attempt, res *taskResult, i int, end Test) {
	err := e.transact(context.Background(), r, func() tx {
		t := &res.tests[i]
		end.Phase, end.ID, end.Words = t.Phase, t.ID, testWords(end.Words)
		*t = end
		r.markAttempt(a)
		level := session.ActivityStatus
		if t.State == TestFailed {
			level = session.ActivityError
		}
		r.note(level, "task %s: attempt %d: the test %s %s%s", a.t.def.ID, a.n, t.ID, testSaid[t.State], suffix("", t.Words))
		out := ev("task.test", map[string]any{"task": a.t.def.ID, "attempt": a.n, "phase": t.Phase, "test": t.ID, "state": t.State, "k": t.K, "base": t.Base, "words": t.Words})
		if !slices.ContainsFunc(res.tests, Test.Open) {
			close(res.tested)
			e.settleRun(r)
			out.events = append(out.events, finishedEvent(r)...)
		}
		return out
	}, nil)
	e.afterTransact(r, err)
}

// passedBefore is the receipt on a of c, run and passed before on the files of p's
// commit (ranBefore): that receipt again, under the next number of a's. ok is false
// when there is none.
func (e *Engine) passedBefore(ctx context.Context, r *run, a *attempt, p place, c command) (k int, ok bool) {
	row, ok := e.ranBefore(ctx, r, a, p.cwd, p.commit, c.ch.Argv, false)
	if !ok {
		return 0, false
	}
	from := receiptName(row)
	e.mu.Lock()
	k = a.nextK(c.ch.ID)
	e.mu.Unlock()
	row.RunID, row.TaskID, row.N, row.Phase, row.ID, row.K, row.Subject = r.id, a.t.def.ID, a.n, c.phase, c.ch.ID, k, p.commit
	if err := e.transact(ctx, r, func() tx {
		out := p.event(a, c.phase, c.ch.ID, k, "finished", map[string]any{"exit": row.Exit, "timedOut": false, "stable": true, "duration": row.FinishedAt.Sub(row.StartedAt).String(), "error": "", "from": from})
		out.more = func(ltx LedgerTx) error { return ltx.PutCheck(row) }
		return out
	}, giveUp); err != nil {
		return 0, false
	}
	return k, true
}

// ranBefore is the newest receipt, with its log, of argv run before on the files of
// commit in the place of its checkout that cwd is, whatever commit, attempt or run
// that was: one that passed, or with failed the newest however it went.
func (e *Engine) ranBefore(ctx context.Context, r *run, a *attempt, cwd, commit string, argv []string, failed bool) (row ledger.CheckRow, ok bool) {
	files := func(commit string) string {
		if !fullCommit(commit) {
			return ""
		}
		tree, _ := gitcli.Run(ctx, r.cwd, "rev-parse", "--verify", "--quiet", commit+"^{tree}")
		return strings.TrimSpace(tree)
	}
	rows, err := e.ledger.Ran(ctx, filepath.Join(r.cwd, worktreesDir)+string(filepath.Separator), argv, failed)
	if err != nil || len(rows) == 0 {
		return row, false
	}
	want := files(commit)
	_, in := r.checkoutOf(cwd)
	i := slices.IndexFunc(rows, func(row ledger.CheckRow) bool {
		_, at := r.checkoutOf(row.Dir)
		return want != "" && row.Where == string(a.where) && at == in && files(row.Subject) == want
	})
	if i < 0 {
		return row, false
	}
	row, ok, err = e.ledger.CheckLog(ctx, rows[i].RunID, rows[i].TaskID, rows[i].N, rows[i].ID, rows[i].K)
	return row, ok && err == nil
}

// What a review's agent is given to compare beside its task files, and the line that
// has it do so.
const (
	compareFile = taskDir + "/compare.md"
	compareDir  = taskDir + "/compare"
	compareLine = "Conductor: read " + compareFile + ", then hand in your result again"
	// maxCompare bounds what a test prints with the change alone as compareFile has it;
	// the whole outputs are beside it.
	maxCompare = 4 << 10
)

// compares has the agent of a, a review that handed in its result, compare what the
// tests printed that fail without the change too but not the same way: whether the
// change broke more of one is a question for who reads any language. It hands in its
// result again, with what the change broke among its findings. False when there is
// nothing to compare, or nobody to ask: those tests count against the work then.
func (e *Engine) compares(r *run, a *attempt) bool {
	e.mu.Lock()
	var tests []Test
	from := ""
	if w := r.reviewed(a.t); w != nil && w.result != nil && !a.compared {
		tests = slices.DeleteFunc(slices.Clone(w.result.tests), func(t Test) bool { return t.State != TestDiffers })
		from = r.resultName(w)
	}
	l, ok := e.lookup(a.sessionID)
	e.mu.Unlock()
	if len(tests) == 0 || !ok {
		return false
	}
	files, ids, err := e.compareFiles(a.ctx, r, from, tests)
	if err == nil {
		err = writeBeside(l, files)
	}
	if err != nil {
		e.mu.Lock()
		r.note(session.ActivityError, "task %s: the outputs to compare could not be given to %s: %v", a.t.def.ID, a.m.def.Name, err)
		e.mu.Unlock()
		return false
	}
	asked := false
	err = e.transact(context.Background(), r, func() tx {
		if !a.closedAt.IsZero() || a.sessionEnded || r.stopping {
			return tx{}
		}
		asked, a.compared, a.handed = true, true, !a.rests
		a.submitted, a.result, a.state, a.t.state = nil, "", ledger.AttemptRunning, ledger.TaskRunning
		r.markAttempt(a)
		r.markTask(a.t)
		r.note(session.ActivityStatus, "task %s: %s compares what %s prints with the change and without, before its verdict stands", a.t.def.ID, a.m.def.Name, strings.Join(ids, ", "))
		e.hand(r, a.m, l, handoff{from: conductorName, text: compareLine, line: compareLine})
		return ev("result.returned", map[string]any{"task": a.t.def.ID, "attempt": a.n, "tests": ids})
	}, nil)
	e.afterTransact(r, err)
	return asked
}

// compareFiles are the files compares gives: what there is to do, and for each test
// its whole output on the result that from names and without the change.
func (e *Engine) compareFiles(ctx context.Context, r *run, from string, tests []Test) (files map[string][]byte, ids []string, err error) {
	files = map[string][]byte{}
	var b strings.Builder
	b.WriteString("# Compare before your verdict stands\n\nConductor ran the tests on this commit while you checked it. Those below fail on it, and without its change too, but they do not print the same there. Say whether the change broke more of them: what fails without it too is not held against it.\n\n")
	for _, t := range tests {
		// Its first run on the result, its last, and the one without the change.
		names, rows := []string{fmt.Sprintf("%s/%s/%s/%d", from, t.Phase, t.ID, t.K-1), fmt.Sprintf("%s/%s/%s/%d", from, t.Phase, t.ID, t.K), t.Base}, [3]ledger.CheckRow{}
		for i, name := range names {
			c, ok := namedReceipt(name)
			if ok {
				rows[i], ok, err = e.ledger.CheckLog(ctx, c.Run, c.Task, c.Attempt, c.ID, c.K)
			}
			if err != nil || !ok || rows[i].LogDropped {
				return nil, nil, errors.Join(fmt.Errorf("the log of %s is not kept", name), err)
			}
		}
		with, without := fmt.Sprintf("%s/%s.log", compareDir, t.ID), fmt.Sprintf("%s/%s.without.log", compareDir, t.ID)
		files[with], files[without] = rows[0].Log, rows[2].Log
		fmt.Fprintf(&b, "## %s\n\nWith the change: %s (`%s`). Without it: %s (`%s`).", t.ID, (&job{row: rows[0]}).ended(), with, (&job{row: rows[2]}).ended(), without)
		lines := slices.DeleteFunc(r.onlyIn(rows[0], rows[2], &rows[1]), marks)
		if lines := cutBytes(strings.Join(lines, "\n"), maxCompare); lines != "" {
			b.WriteString(" Only with the change it printed, both times it ran:\n")
			writeIndentedFence(&b, strings.ToValidUTF8(lines, ""))
		} else {
			b.WriteString(" No line of words is new with the change, only marks such as dots.\n")
		}
		b.WriteString("\n")
		ids = append(ids, t.ID)
	}
	b.WriteString("## Then\n\nHand in your result again, all of it, as your task file says. Add a finding with `blocks` as `break` for each thing the change broke here, and none for what failed before it.\n")
	files[compareFile] = []byte(b.String())
	return files, ids, nil
}
