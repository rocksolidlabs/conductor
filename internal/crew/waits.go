package crew

import (
	"errors"
	"fmt"
	"strings"

	"github.com/rocksolidlabs/conductor/internal/crew/ledger"
	"github.com/rocksolidlabs/conductor/internal/session"
)

// A crew that waits says for what. What the run says itself (the machine's
// room, a pause, a stop), what a decision holds, what a blocker stops and a
// place in the line have words of their own; the waits of a task here are said
// at each read of the run and kept nowhere.

// noPlace begins the reason of a task that found no place among the sessions.
const noPlace = "waits for a free session place"

// noPlaceWords are the words for err, a place refused (Launcher.Reserve).
func noPlaceWords(err error) string {
	var full session.FullError
	if errors.As(err, &full) {
		return fmt.Sprintf("%s: all %d are in use", noPlace, full.Max)
	}
	return noPlace + ": " + session.CleanMessage(err.Error())
}

// waitsFor says what t waits for while nothing of it moves, "" for nothing: a
// ready task, what keeps the pump from its start; a running one, its agent,
// which rests without a result. The caller holds e.mu.
func (r *run) waitsFor(t *task) string {
	if len(t.holds) > 0 || t.blocker != nil {
		return ""
	}
	if a := t.active(); t.state == ledger.TaskRunning && a != nil && a.rests {
		return a.m.def.Name + " ended its turn without a result"
	}
	if t.state != ledger.TaskReady || r.paused || r.holdsStarts() || r.stoppedAt != nil || r.ctx.Err() != nil || r.waiting() != "" {
		return ""
	}
	at := r.activeAttempt(r.member(t.def.Member))
	switch {
	case r.prereq == prereqPending || r.prereq == prereqRunning:
		return "waits for the project's prerequisites"
	case at != nil:
		return fmt.Sprintf("waits for %s, at work on %s", at.m.def.Name, at.t.def.ID)
	case r.active >= maxActiveAttempts:
		return fmt.Sprintf("waits until one of the %d tasks at work ends", r.active)
	case strings.HasPrefix(t.reason, noPlace):
		return t.reason
	}
	return ""
}

// rest marks that a's agent rests without a result and nothing of Conductor's
// is on its way to it. The caller holds e.mu.
func (r *run) rest(a *attempt) {
	if !a.rests {
		a.rests = true
		r.touch()
	}
}

// wake marks that a's agent rests no more: it works again. The caller holds e.mu.
func (r *run) wake(a *attempt) {
	if a.rests {
		a.rests = false
		r.touch()
	}
}
