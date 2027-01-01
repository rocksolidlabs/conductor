package crew

import (
	"context"
	"io"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/rocksolidlabs/conductor/ext"
	"github.com/rocksolidlabs/conductor/internal/proc"
	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/sysres"
)

// The line. Heavy work of every crew on this machine waits its turn here: the
// jobs agents hand over (job.go), and the checks of a result, which have one turn
// together. What makes a folder ready does not wait: an agent starts at once,
// whatever others run. With none at work the first in line starts at once. Beside
// those at work one more starts at a look, every roomEvery, if the machine is known
// to have room for another like them: as many processors idle as the busiest of them
// uses, as much memory, above what counts as low, as the most any of them has held,
// and its folder's disk not low. So the machine's free room decides, and no kind of
// work has a number.

// oneProcessor is the least that must be idle for one more: work that sleeps
// now says nothing of what the next one does.
const oneProcessor = 1

// maxCommandWords bounds a command as it is shown.
const maxCommandWords = 80

// commandWords is argv as it is shown.
func commandWords(argv []string) string {
	return cutWordsTo(session.CleanMessage(shellArgv(argv)), maxCommandWords)
}

// line is the turns of those at work and those that wait, in the order they
// came. The zero line is ready.
type line struct {
	mu    sync.Mutex
	off   bool // nothing waits for room (Engine.SetWaitForRoom)
	most  int  // how many are at work at most, 0 for as many as there is room for
	turns []*lineTurn
}

// lineTurn is the place in the line of one piece of work, a job or the checks of a
// result: newTurn, runInTurn for each of its commands, leaveTurn.
type lineTurn struct {
	Turn
	in     *line
	folder string        // where it runs
	starts chan struct{} // closed as its turn comes
	pid    int           // its program, once one runs
	looks  int           // those that program was seen at
	most   uint64        // the most memory it held
}

// Turn is a piece of work in the line as it is shown: whose it is, its command,
// and since when that waits, or is at work.
type Turn struct {
	Run     string    `json:"run"`
	Task    string    `json:"task"`
	Attempt int       `json:"attempt"`
	What    string    `json:"what"`
	Since   time.Time `json:"since"`
	Waits   bool      `json:"waits,omitempty"`
}

// SetMostAtWork bounds how much heavy work is at work at once, whatever room
// there is (config checks.maxConcurrent), 0 for no bound. Set it before the first
// launch.
func (e *Engine) SetMostAtWork(n int) { e.line.most = n }

// newTurn is the turn of a piece of work of attempt a. It is in the line from its
// first command until leaveTurn.
func (e *Engine) newTurn(r *run, a *attempt) *lineTurn {
	return &lineTurn{Turn: Turn{Run: r.id, Task: a.t.def.ID, Attempt: a.n, Waits: true}, in: &e.line, starts: make(chan struct{})}
}

// runInTurn is runCommand for a command of attempt a, in the crew's directory of
// its tree root, once its turn t has come. A run on another machine waits for no
// room here.
func (e *Engine) runInTurn(ctx context.Context, r *run, a *attempt, t *lineTurn, ref ext.ProcessRef, root string, argv []string, timeout time.Duration, env cmdEnv, log io.Writer, started func(proc.Process)) proc.Result {
	dir := filepath.Join(root, r.prefix)
	if r.rt.Where() != ext.WhereNative {
		return e.runCommand(ctx, r, ref, dir, argv, timeout, env, log, started)
	}
	e.line.join(t, root, argv)
	e.showTurn(r, a, nil, t)
	select {
	case <-t.starts:
	case <-ctx.Done():
		return proc.Result{Exit: -1, Canceled: true}
	}
	e.showTurn(r, a, t, t)
	if err := checkMemberDir(root, r.prefix); err != nil { // as it is by now
		return proc.Result{Exit: -1, Err: err.Error()}
	}
	return e.runCommand(ctx, r, ref, dir, argv, timeout, env, log, func(p proc.Process) {
		e.line.runs(t, p.PID)
		started(p)
	})
}

// leaveTurn ends a's turn t, come or not.
func (e *Engine) leaveTurn(r *run, a *attempt, t *lineTurn) {
	e.line.leave(t)
	e.showTurn(r, a, t, nil)
}

// showTurn shows a's turn to in place of from, nil for whichever it shows: the
// checks of a result take the place of a job that still ends.
func (e *Engine) showTurn(r *run, a *attempt, from, to *lineTurn) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if from == nil || a.turn == from {
		a.turn = to
		r.touch()
	}
}

// join puts t at the line's end with its first command, and says which it has now
// and where.
func (l *line) join(t *lineTurn, folder string, argv []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	t.folder, t.What, t.Since = folder, commandWords(argv), time.Now().UTC()
	if !slices.Contains(l.turns, t) {
		l.turns = append(l.turns, t)
		l.fill()
	}
}

// runs says that t's program is pid.
func (l *line) runs(t *lineTurn, pid int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	t.pid, t.looks = pid, 0
}

// leave takes t out of the line.
func (l *line) leave(t *lineTurn) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.turns = slices.DeleteFunc(l.turns, func(o *lineTurn) bool { return o == t })
	l.fill()
}

// fill starts those that need no look at the machine: the first when none is at
// work, and with the line turned off all there may be. The caller holds l.mu.
func (l *line) fill() {
	for l.atWork() == 0 || l.off {
		if !l.next() {
			return
		}
	}
}

// next starts the first that waits; false when none does, or may. The caller
// holds l.mu.
func (l *line) next() bool {
	t := l.first()
	if t == nil || (l.most > 0 && l.atWork() >= l.most) {
		return false
	}
	t.Waits, t.Since = false, time.Now().UTC()
	close(t.starts)
	return true
}

// first is the first that waits, nil for none. The caller holds l.mu.
func (l *line) first() *lineTurn {
	if i := slices.IndexFunc(l.turns, func(t *lineTurn) bool { return t.Waits }); i >= 0 {
		return l.turns[i]
	}
	return nil
}

// nextFolder is the folder of the first that waits, "" for none.
func (l *line) nextFolder() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if t := l.first(); t != nil {
		return t.folder
	}
	return ""
}

func (l *line) atWork() (n int) {
	for _, t := range l.turns {
		if !t.Waits {
			n++
		}
	}
	return n
}

// look takes what a look at the machine saw, and what the machine has left, its
// disk's for the one that holds folder, and starts the first that waits if that is
// its folder and there is room for it beside those at work. Each of those ran the
// same program from one look to the next first, so that what it uses is known.
func (l *line) look(seen sysres.Seen, folder string, left sysres.Numbers) {
	l.mu.Lock()
	defer l.mu.Unlock()
	known, busiest, most := seen.Idle != nil, float64(oneProcessor), uint64(0)
	for _, t := range l.turns {
		if t.Waits {
			continue
		}
		use, runs := seen.Uses[t.pid]
		if runs {
			t.looks++
		}
		t.most = max(t.most, use.Memory)
		known = known && runs && t.looks > 1
		busiest, most = max(busiest, use.Processors), max(most, t.most)
	}
	if t := l.first(); t != nil && t.folder == folder && known && *seen.Idle >= busiest && left.Takes(most) {
		l.next()
	}
}

// list is the line as it is shown.
func (l *line) list() []Turn {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]Turn, 0, len(l.turns))
	for _, t := range l.turns {
		out = append(out, t.Turn)
	}
	return out
}

// shown is t as it is now, nil for none.
func (t *lineTurn) shown() *Turn {
	if t == nil {
		return nil
	}
	t.in.mu.Lock()
	defer t.in.mu.Unlock()
	now := t.Turn
	return &now
}
