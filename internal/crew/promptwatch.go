package crew

import (
	"time"

	"github.com/rocksolidlabs/conductor/internal/crew/ledger"
	"github.com/rocksolidlabs/conductor/internal/session"
)

// promptWatch is what the engine keeps of one prompt into a member's chat
// (promptChat). It is made under e.mu before the prompt is submitted, and
// counts only the prompt's own turn, as the session tells it
// (session.Submission.Turn): the turn after those under way when the line
// was written, or the one the agent took it in when it names the line. A
// turn of another line (a person's, written before the prompt) is no
// prompt's: while the watch stands, the member's dones the session reports
// (OnActivity) are not taken, and the prompt's own done is kept until the
// member, or its attempt, can take it. The prompt's word decides what it is
// taken as:
//
//   - acknowledged in time (acceptedPrompt): the member is prompted and
//     running at once; a role prompt's kept done starts the members after
//     it then, and a task line's waits for its attempt to be marked running
//     (keptDone), which takes it as any done of a running attempt;
//   - unconfirmed at the bound: the member is prompted once its prompt's own
//     turn has begun, before the word or after it, and what was kept is
//     taken as above;
//   - never written (withdrawn, the session ended, the write failed, the
//     start's context ended): its turn is never told, nothing is taken, and
//     the watch goes with the prompt.
//
// A done is taken once: kept and taken by the watch, or, when the watch was
// taken between the session's report of the done and its word of the
// prompt's turn's end, taken then by that word (lineTurn). A watch belongs
// to one session and one prompt: a new prompt, a stop or a cancel ends it
// for that prompt alone.
type promptWatch struct {
	// session is the session the prompt went into, and a the attempt whose
	// task line it is (nil for a member's role prompt).
	session string
	a       *attempt
	// since is when the prompt was handed over: the member's prompted time
	// once it is taken, so that a done of its own turn counts (startAfter).
	since time.Time
	// begun says the prompt's own turn began (its first word, lineTurn);
	// worked that it began or ended.
	begun, worked bool
	// done is its own turn's done, kept and not yet taken; swallowed says a
	// done the session reported after its turn began was not taken while
	// the watch stood, for its turn's end to take (lineTurn).
	done      *earlyDone
	swallowed bool
	// told says the prompt is known taken; unconfirmed says its word was
	// that it went unconfirmed, and took is closed once its own turn begins
	// after that word (nil while no waiter waits).
	told, unconfirmed bool
	took              chan struct{}
}

// earlyDone is a done a promptWatch keeps: the entry and its attention kind.
type earlyDone struct {
	entry session.ActivityEntry
	kind  string
}

// watchPrompt starts m's watch of a prompt into the session id, the task
// line of a (nil for a role prompt), in place of any earlier one of m's.
// The caller holds e.mu.
func (m *member) watchPrompt(id string, a *attempt) *promptWatch {
	w := &promptWatch{session: id, a: a, since: time.Now().UTC()}
	m.watch = w
	return w
}

// endWatch ends w as m's watch, keeping nothing, unless another prompt's
// watch has taken its place. The caller holds e.mu.
func (m *member) endWatch(w *promptWatch) {
	if m.watch == w {
		m.watch = nil
	}
	if w.took != nil {
		close(w.took)
		w.took = nil
	}
}

// holds says the watch w keeps a done of its own turn rather than let it be
// taken now: the prompt is not known taken, or it is a task line whose
// attempt is open and not yet marked running (keptDone takes it then).
func (w *promptWatch) holds() bool {
	return !w.told || w.a != nil && w.a.closedAt.IsZero() && w.a.state == ledger.AttemptLaunched
}

// watchedDone says whether a done the session sessionID reports (OnActivity)
// is not to be taken now, its member's watch standing for that session and
// keeping its dones: one of another line's turn, ignored, or one of its
// prompt's own, which that turn's end (lineTurn) takes. The caller holds
// e.mu.
func (m *member) watchedDone(sessionID string) bool {
	w := m.watch
	if w == nil || w.session != sessionID || !w.holds() {
		return false
	}
	if w.begun {
		w.swallowed = true
	}
	return true
}

// lineTurn is the session's word of the prompt's own turn (w's): its start
// (ended false) or its end with kind. Its start marks the turn begun and
// wakes a waiter on an unconfirmed prompt. Its end keeps the turn's done
// while w holds; when w was taken after the session reported that done
// and did not take it (swallowed), the done is taken now, as OnActivity
// would have: a role prompt's starts the members after it, a running
// attempt's is taken by managedActivity. A turn a person stopped is no done.
func (e *Engine) lineTurn(r *run, m *member, w *promptWatch, ended bool, kind string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.runs[r.id] != r {
		return
	}
	w.begun, w.worked = true, true
	if w.unconfirmed && w.took != nil {
		close(w.took)
		w.took = nil
	}
	if !ended {
		return
	}
	done := kind != session.KindInterrupted
	entry := session.ActivityEntry{At: time.Now().UTC(), Type: session.ActivityAttention, Message: "done"}
	if m.watch == w && w.holds() {
		if done && w.done == nil {
			w.done = &earlyDone{entry: entry, kind: kind}
		}
		w.swallowed = false
		return
	}
	swallowed := w.swallowed
	w.swallowed = false
	if !swallowed || !done || r.ctx.Err() != nil {
		return
	}
	if r.managed {
		if w.a != nil {
			e.managedActivity(r, sessionMember{r: r, m: m, a: w.a}, entry, false, kind)
		}
		return
	}
	if m.prompted {
		e.startMembers(r, r.startAfterPrompted(m))
	}
}

// tookPrompt marks the prompt w watches taken: m prompted and running,
// nothing unconfirmed. A role prompt's watch ends here, and the members
// that start after m are returned when a done was kept, for the caller to
// start; a task line's stays until its attempt is marked running
// (keptDone). The caller holds e.mu.
func (r *run) tookPrompt(m *member, w *promptWatch) []*member {
	w.told = true
	if !m.prompted {
		m.prompted, m.promptedAt = true, w.since
	}
	m.state.Status = MemberRunning
	m.state.Unconfirmed = ""
	if w.a != nil {
		return nil
	}
	m.endWatch(w)
	d := w.done
	w.done = nil
	if d == nil || d.kind == session.KindInterrupted {
		return nil
	}
	return r.startAfterPrompted(m)
}

// keptDone takes the done a's agent reported for its task line before a
// was marked running, now that it is: as managedActivity takes any done of
// a running attempt (its reminder, a decision's wait). The watch ends.
func (e *Engine) keptDone(r *run, m *member, a *attempt) {
	e.mu.Lock()
	defer e.mu.Unlock()
	w := m.watch
	if w == nil || w.a != a {
		return
	}
	m.endWatch(w)
	d := w.done
	w.done = nil
	if d == nil || !w.told || e.runs[r.id] != r {
		return
	}
	e.managedActivity(r, sessionMember{r: r, m: m, a: a}, d.entry, false, d.kind)
}

// startMembers starts the members a kept done let start, each on its own.
func (e *Engine) startMembers(r *run, next []*member) {
	for _, m := range next {
		// The outcome is in m's state and the run log.
		go func() { _ = e.start(r.ctx, r, m) }()
	}
}
