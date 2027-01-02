package crew

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/rocksolidlabs/conductor/internal/crew/ledger"
)

// The second check. A check that asks for changes sends the work back once by
// itself (reopen), and once again after what a person asked for. The check of
// that fix is told what the one before it found and tries only that, and what
// the fix changed (checkBefore). When it asks for changes too, the work keeps
// its result and the run asks a person: once more is the check's Retry, taking
// the work as it is its Accept, and stopping the run's own Stop. A check that
// asks is a review that failed with a result (asks); the run stays open
// meanwhile, and what needs the check waits. A comparison's lanes ask nobody:
// they go on until their attempts are spent.

// On whose word work was changed (Result.Fix).
const (
	FixCheck  = "check"
	FixPerson = "person"
)

// fix is on whose word the work that answers rp is changed, "" for none.
func (rp *repair) fix() string {
	switch {
	case rp == nil:
		return ""
	case rp.request != nil:
		return FixPerson
	}
	return FixCheck
}

// asks reports whether t is a check that waits for a person's answer.
func (t *task) asks() bool { return asking(t.def.Kind, t.state, t.result != nil) }

func asking(kind, state string, result bool) bool {
	return kind == TaskReview && state == ledger.TaskFailed && result
}

// Asks reports whether the task is a check that waits for a person's answer.
func (t TaskState) Asks() bool { return asking(t.Kind, t.State, t.Result != nil) }

// Faults is what the check's result sends the work back for (Result.faults), one
// line each.
func (rs ResultState) Faults() []string {
	unmet, findings := Result{Findings: rs.Findings, DoneLines: rs.DoneLines}.faults()
	var out []string
	for _, a := range unmet {
		out = append(out, fmt.Sprintf("Line %d is not met: %s (%s)", a.N, a.Text, strings.TrimSpace(a.How)))
	}
	for _, f := range findings {
		where := ""
		if f.Path != "" {
			where = f.Path + ": "
			if f.Line > 0 {
				where = fmt.Sprintf("%s:%d: ", f.Path, f.Line)
			}
		}
		out = append(out, where+strings.TrimSpace(f.Message))
	}
	return out
}

// reviewed is the work task the review t reviews, nil for none.
func (r *run) reviewed(t *task) *task {
	if t.def.Kind != TaskReview || len(t.def.Needs) == 0 {
		return nil
	}
	return r.task(t.def.Needs[0])
}

// askWords is why t, whose result is in, asks a person, "" when it does not: a
// check that asks for changes to what was made as the fix of a check before.
func (r *run) askWords(t *task) string {
	sub := r.reviewed(t)
	if r.lanes != nil || sub == nil || sub.result == nil || sub.result.fix != FixCheck || t.result == nil || t.result.verdict != VerdictNeedsChanges {
		return ""
	}
	return t.result.asResult().faultWords() + " after the fix"
}

// asResult is the parts of res that say what a check found.
func (res *taskResult) asResult() Result {
	return Result{Summary: res.summary, Verdict: res.verdict, Findings: res.findings, DoneLines: res.lines}
}

// faults are what a check's needs_changes sends the work back for: the done
// lines not met and the findings that block; in a run without done lines, where
// no finding says that it blocks, every finding.
func (r Result) faults() (unmet []LineAnswer, findings []Finding) {
	for _, a := range r.DoneLines {
		if !a.Met {
			unmet = append(unmet, a)
		}
	}
	for _, f := range r.Findings {
		if f.Blocks != "" || len(r.DoneLines) == 0 {
			findings = append(findings, f)
		}
	}
	return unmet, findings
}

func (r Result) faultWords() string {
	unmet, findings := r.faults()
	tests, findings := testsAmong(findings)
	var out []string
	if len(unmet) > 0 {
		out = append(out, fmt.Sprintf("%d of %d done lines not met", len(unmet), len(r.DoneLines)))
	}
	if len(tests) > 0 {
		out = append(out, strings.Join(tests, ", ")+" failed")
	}
	if len(findings) > 0 {
		out = append(out, findingsWords(len(findings)))
	}
	return strings.Join(out, ", ")
}

// checked is a check that gave its verdict: its number, the commit it looked at
// and what it said.
type checked struct {
	n      int
	commit string
	res    Result
}

// checkBefore is the last check of the review t that gave a verdict before
// attempt n, this run's or that of a run it continues (prior), nil for none. A
// withdrawal takes its verdict back, never what it says of the commit it
// looked at. The caller holds e.mu.
func (t *task) checkBefore(n int) *checked {
	if t.def.Kind != TaskReview {
		return nil
	}
	for i := len(t.attempts) - 1; i >= 0; i-- {
		if a := t.attempts[i]; a.n < n && a.state == ledger.AttemptSucceeded && a.submitted != nil {
			return &checked{n: a.n, commit: a.start, res: *a.submitted}
		}
	}
	return t.priorCheck
}

// keptHow begins how a line was tried when the answer is an earlier check's.
const keptHow = "at the check before, on "

// keepMet is r, a later check's result, with the answers of the check before for
// the lines met then that it does not answer itself: each says where it was
// tried. A line whose words are not the ones answered then is asked anew.
func (r Result) keepMet(before *checked, lines []string) Result {
	if before == nil {
		return r
	}
	given := map[int]bool{}
	for _, a := range r.DoneLines {
		given[a.N] = true
	}
	r.DoneLines = append([]LineAnswer(nil), r.DoneLines...)
	for _, a := range before.res.DoneLines {
		if !a.Met || given[a.N] || a.N > len(lines) || a.Text != lines[a.N-1] {
			continue
		}
		if !strings.HasPrefix(a.How, keptHow) {
			a.How = keptHow + short(before.commit) + ": " + a.How
			if utf8.RuneCountInString(a.How) > maxLineHow {
				a.How = string([]rune(a.How)[:maxLineHow-1]) + "…"
			}
		}
		r.DoneLines = append(r.DoneLines, a)
	}
	return r
}

// TaskCheckBefore is the check before in a review's task file: its attempt, the
// commit it looked at, its verdict, and what failed then, the lines and the
// findings that sent the work back. Met are the lines met then: they keep that
// answer unless this check gives them one. Tests are those beside it that failed,
// which Conductor runs again itself.
type TaskCheckBefore struct {
	Attempt  int          `json:"attempt"`
	Commit   string       `json:"commit"`
	Verdict  string       `json:"verdict"`
	NotMet   []LineAnswer `json:"notMet,omitempty"`
	Findings []Finding    `json:"findings,omitempty"`
	Tests    []string     `json:"tests,omitempty"`
	Met      []int        `json:"met,omitempty"`
}

func (c *checked) taskFile() *TaskCheckBefore {
	if c == nil {
		return nil
	}
	b := &TaskCheckBefore{Attempt: c.n, Commit: c.commit, Verdict: c.res.Verdict}
	b.NotMet, b.Findings = c.res.faults()
	b.Tests, b.Findings = testsAmong(b.Findings)
	for _, a := range c.res.DoneLines {
		if a.Met {
			b.Met = append(b.Met, a.N)
		}
	}
	return b
}

// linesAsked says which done lines a review answers: all, but in a later check
// those met before.
func (f TaskFile) linesAsked(all string) string {
	if f.Before == nil || len(f.Before.Met) == 0 {
		return all
	}
	return all + " but those met at the check before"
}

// writeCheckBefore writes a later check's part on the one before it into
// task.md: what failed then, where the fix is, and that nothing else is tried.
func writeCheckBefore(b *strings.Builder, f TaskFile) {
	c := f.Before
	if c == nil {
		return
	}
	fmt.Fprintf(b, "## The check before\n\nAttempt %d of this review looked at the commit %s", c.Attempt, c.Commit)
	switch {
	case c.Verdict == VerdictApproved:
		b.WriteString(" and approved it. The work has changed since")
	case f.beforeCut:
		fmt.Fprintf(b, " and asked for changes: what failed then is `before` in `%s/%s`. The work was fixed since", taskDir, taskMoreFile)
	default:
		b.WriteString(" and asked for changes. What failed then:\n\n")
		for _, a := range c.NotMet {
			fmt.Fprintf(b, "- line %d: %s (how it was tried: %s)\n", a.N, a.Text, strings.TrimSpace(a.How))
		}
		for _, id := range c.Tests {
			fmt.Fprintf(b, "- the test %s, which Conductor runs again itself\n", id)
		}
		writeFindings(b, c.Findings)
		b.WriteString("\nThe work was fixed since")
	}
	fmt.Fprintf(b, ": `git diff %s HEAD` is what changed. Try ", c.Commit)
	if c.Verdict != VerdictApproved && (f.beforeCut || len(c.NotMet)+len(c.Findings) > 0) {
		b.WriteString("what failed then, and ")
	}
	b.WriteString("what the change touches, where a person would meet it, and nothing else.")
	if len(c.Met) > 0 {
		n := make([]string, len(c.Met))
		for i, l := range c.Met {
			n[i] = fmt.Sprint(l)
		}
		fmt.Fprintf(b, " The lines met then keep their answer (%s): leave them out of yours, unless the change broke one.", strings.Join(n, ", "))
	}
	b.WriteString("\n\n")
}
