package crew

import (
	"context"
	"errors"
	"time"

	"github.com/rocksolidlabs/conductor/internal/session"
)

// The wait for an agent's prompt on a session's terminal, look by look: a
// crew member's move to its chat (moveMember) and a person's opening in
// Chat (OpenInChat) share it.

// lookNext is what a look says of the wait (awaitLooks).
type lookNext int

const (
	// lookTick: look again at the next tick.
	lookTick lookNext = iota
	// lookNow: look again at once.
	lookNow
	// lookDone: the wait is over.
	lookDone
)

// awaitLooks calls look, at once when atOnce and then at each tick (ticks,
// a test's, else readyPoll's), as look says, until it says the wait is
// over or answers an error, which awaitLooks answers; ctx's error once ctx
// ends, session.ErrSessionEnded once local has ended, between looks.
func awaitLooks(ctx context.Context, local *session.Local, ticks <-chan time.Time, atOnce bool, look func() (lookNext, error)) error {
	next := lookNow
	if !atOnce {
		next = lookTick
	}
	for {
		if next == lookTick {
			tick := ticks
			if tick == nil {
				tick = time.After(readyPoll)
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-local.Ended():
				return session.ErrSessionEnded
			case <-tick:
			}
		}
		var err error
		next, err = look()
		if err != nil || next == lookDone {
			return err
		}
	}
}

// Opening is what a person's opening in Chat (OpenInChat) is given by the
// server.
type Opening struct {
	// Starts is what the fresh move starts with (session.Local.OpenFresh),
	// asked at a look whose reading is the agent's prompt, the terminal
	// still running: a refusal ends the opening.
	Starts func(ctx context.Context) (session.MoveStarts, error)
	// Note notes the move to Chat as a launch as Chat of the older shape
	// does at its launch, called once when the opening ended by its look
	// (something written, an attention that asks, its question gone with
	// nothing to answer it, its starts refused) or by its chat's failed
	// start; never after a press of Terminal, a press's own move or the
	// session's end.
	Note func()
	// Ticks, a test's, are the looks' ticks in place of readyPoll's.
	Ticks <-chan time.Time
	// Looked, a test's, is called after each look with its number.
	Looked func(n int)
	// BeforeUnresolvedEnd, a test's, runs at the look that ends the opening
	// on a prefix left unresolved, just before the end is tried.
	BeforeUnresolvedEnd func()
}

// unresolvedLooks is how many looks in a row the same report's prefix may
// wait unresolved before the opening ends (OpenInChat): nothing waits for
// good on a prefix nobody completes (a lone Escape).
const unresolvedLooks = 8

// The opening's histories (OpenInChat): only these move by themselves.
const (
	// openStart: no startup question seen yet.
	openStart = iota
	// openAsked: a startup question the session recognises is drawn.
	openAsked
	// openAnswered: it went, answered by a write the one exemption took.
	openAnswered
)

// OpenInChat is the operation of a person's opening in Chat
// (session.Options.Opens): one per opening, with nothing to deliver. At
// each tick (none at once) it makes one look, on one reading of the
// terminal's screen (session.Local.ReadPrompt), and acts on the history it
// keeps:
//   - a recognised startup question drawn (its pattern on the reading, or
//     its attention raised): asked, and the terminal shown;
//   - the question gone, a write the exemption took since the look before
//     it was drawn: answered; gone with none: the opening ends;
//   - asked or not, the prompt read: the starts asked and the fresh move
//     tried (OpenFresh); not admitted, the next tick looks again;
//   - a reading neither the prompt nor a question, notPromptLooks looks in a
//     row: the terminal shown, nothing ended;
//   - something written that the exemption did not take, or an attention
//     that asks a person from any other source (a question's among them):
//     the opening ends;
//   - the same report's prefix unresolved (session.Local.UnresolvedGen, by
//     identity) at unresolvedLooks looks in a row, counted before any of
//     the above but the first two: the opening ends, if that same prefix
//     still waits as it ends (EndOpeningUnresolved), the written fact and
//     the prefix left as they are.
//
// An opening ended by its look, or by its chat's failed start, is noted
// as a launch as Chat of the older shape (o.Note). It returns once the
// session runs as a chat, the opening is over, the session has ended, or
// ctx ends; it looks no more after any of them.
func OpenInChat(ctx context.Context, local *session.Local, o Opening) {
	state, others, looks := openStart, 0, 0
	// stuck counts the looks in a row that found the report's prefix
	// stuckGen unresolved.
	stuck, stuckGen := 0, uint64(0)
	// prev is the exemption's count as of the look before, asked its count
	// as the question was first seen: a write it took while the question
	// was drawn and not yet seen by a look counts.
	prev, asked := local.Exempted(), uint64(0)
	end := func() (lookNext, error) {
		if local.EndOpening() && o.Note != nil {
			o.Note()
		}
		return lookDone, nil
	}
	_ = awaitLooks(ctx, local, o.Ticks, false, func() (lookNext, error) {
		looks++
		if o.Looked != nil {
			defer o.Looked(looks)
		}
		now := local.Exempted()
		defer func() { prev = now }()
		if opens, _ := local.Opening(); !opens {
			return lookDone, nil
		}
		if local.Written() {
			return end()
		}
		att := local.AgentAttention()
		if att.State == session.AttentionNeedsInput && att.Source != session.SourceTrust {
			return end()
		}
		// Before the early returns below: a prefix waits whatever the screen.
		switch gen, unresolved := local.UnresolvedGen(); {
		case !unresolved:
			stuck = 0
		case stuck == 0 || gen != stuckGen:
			stuck, stuckGen = 1, gen
		default:
			stuck++
		}
		if stuck >= unresolvedLooks {
			if o.BeforeUnresolvedEnd != nil {
				o.BeforeUnresolvedEnd()
			}
			if local.EndOpeningUnresolved(stuckGen) {
				if o.Note != nil {
					o.Note()
				}
				return lookDone, nil
			}
			// It came complete, or was replaced, meanwhile: this look goes on.
			stuck = 0
		}
		r := local.ReadPrompt()
		if r.Question() || att.State == session.AttentionNeedsInput {
			if state != openAsked {
				state, asked = openAsked, prev
			}
			others = 0
			local.ShowOpening()
			return lookTick, nil
		}
		if state == openAsked {
			if now == asked {
				// Gone with nothing written to it the exemption took.
				return end()
			}
			state = openAnswered
		}
		if !r.Prompt() {
			others++
			if others >= notPromptLooks {
				local.ShowOpening()
			}
			return lookTick, nil
		}
		starts, err := o.Starts(ctx)
		if err != nil {
			return end()
		}
		switch err := local.OpenFresh(r, starts); {
		case err == nil:
			return lookDone, nil
		case errors.Is(err, session.ErrNotAdmitted):
			return lookTick, nil
		case errors.Is(err, session.ErrMoveFellBack):
			if o.Note != nil {
				o.Note()
			}
		}
		return lookDone, nil
	})
}
