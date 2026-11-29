package crew

import (
	"time"

	"github.com/rocksolidlabs/conductor/internal/crew/ledger"
	"github.com/rocksolidlabs/conductor/internal/session"
)

// promptWatch is what the engine keeps of one prompt into a member's chat
// (promptChat): made under e.mu before the prompt is submitted, it records
// what the member's agent reports of its turns from then on (work begun, a
// done) until the engine knows the prompt taken, and keeps the first done
// until the member, or its attempt, can take it. The prompt's word decides
// what it is taken as:
//
//   - acknowledged in time (acceptedPrompt): the member is prompted and
//     running at once; a role prompt's kept done starts the members after
//     it then, and a task line's waits for its attempt to be marked running
//     (keptDone), which takes it as any done of a running attempt;
//   - unconfirmed at the bound: the member is prompted once its agent has
//     reported a turn of its own, before the word or after it, and what was
//     kept is taken as above;
//   - not written (the session ended, the write failed, the start's context
//     ended): nothing is taken, and the watch goes with the prompt.
//
// A done is taken once. A watch belongs to one session (one attempt's, or a
// member's own for a role prompt): another session's reports are never
// kept in it, and a new prompt, a stop or a cancel ends it for that prompt
// alone.
type promptWatch struct {
	// session is the session the prompt went into, and a the attempt whose
	// task line it is (nil for a member's role prompt).
	session string
	a       *attempt
	// since is when the prompt was handed over: the member's prompted time
	// once it is taken, so that a done its agent reported after it, kept
	// or not, counts (startAfter).
	since time.Time
	// worked says the agent reported a turn of its own (working, or done)
	// since the prompt was handed over.
	worked bool
	// done is the first done reported since, not yet taken.
	done *earlyDone
	// told says the prompt is known taken; unconfirmed says its word was
	// that it went unconfirmed, and took is closed once the agent reports a
	// turn after that word (nil while no waiter waits).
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

// watchedTurn records entry, an attention entry of state (working or done) of the
// session sessionID in m's watch, when it watches that session: the work
// noted, a waiter on an unconfirmed prompt woken, and the first done that is
// no interrupt kept. It reports whether the done is kept, which its caller
// then does not take: kept while the prompt is not known taken, and, for a
// task line, while its attempt is open and not yet marked running
// (keptDone takes it then). The caller holds e.mu.
func (m *member) watchedTurn(sessionID string, entry session.ActivityEntry, state session.AttentionState, kind string) bool {
	w := m.watch
	if w == nil || w.session != sessionID || (state != session.AttentionWorking && state != session.AttentionDone) {
		return false
	}
	w.worked = true
	if w.unconfirmed && w.took != nil {
		close(w.took)
		w.took = nil
	}
	if state != session.AttentionDone {
		return false
	}
	if !w.told || w.a != nil && w.a.closedAt.IsZero() && w.a.state == ledger.AttemptLaunched {
		if w.done == nil && kind != session.KindInterrupted {
			w.done = &earlyDone{entry: entry, kind: kind}
		}
		return true
	}
	return false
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
