package api

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/rocksolidlabs/conductor/internal/session"
)

// termText is the index as a session's feeder of its terminal's history
// takes it (session.TermIndex, termfeed.go): the live source term:<id>.
// Its calls are made in the session's hold of its model's lock, and take
// the index's lock after it.
type termText struct {
	x *outputIndex
	// beforeFeed and beforeWhole, a test's seams, run as a feed or a whole
	// copy reaches the index, in the session's hold of its model's lock:
	// a gate there holds the session's model.
	beforeFeed, beforeWhole atomic.Pointer[func(name string)]
}

// Feed takes the rows the history let in (outputIndex.feed), answering
// whether the index let go of rows the history still holds.
func (t *termText) Feed(name string, p []byte, keep int) bool {
	if h := t.beforeFeed.Load(); h != nil {
		(*h)(name)
	}
	return t.x.feed(name, p, keep)
}

// Renewed lets go of what the status says of name's session: its terminal
// started again (a new model, its copy due).
func (t *termText) Renewed(name string) { t.x.termRenewed(name) }

// Copies is name's count of copies taken and renewals told.
func (t *termText) Copies(name string) uint64 { return t.x.termCopiesOf(name) }

// Room is what a feed of name could take now (outputIndex.room).
func (t *termText) Room(name string) int { return t.x.room(name) }

// FeedWhole takes a copy of the history all or nothing
// (outputIndex.feedWhole).
func (t *termText) FeedWhole(name string, p []byte, keep int) bool {
	if h := t.beforeWhole.Load(); h != nil {
		(*h)(name)
	}
	return t.x.feedWhole(name, p, keep)
}

// termModel is a session whose model the check reads (session.Local).
type termModel interface {
	CaptureTerm(ctx context.Context, resync bool, minEnds, minFolded int, tail, head func(string) int) (session.TermCapture, bool)
	MakeTermCopy(ctx context.Context) bool
	Info() session.Info
}

// termModels is every registered local session that feeds the check its
// terminal's history, read now.
func (s *Server) termModels() []termModel {
	var out []termModel
	s.registry.Each(func(d session.Driver) {
		if l, ok := d.(*session.Local); ok && l.FeedsTerm() {
			out = append(out, l)
		}
	})
	return out
}

const (
	// judgeNowWait bounds the check that never waits's waits for the
	// sessions' models, all of them together.
	judgeNowWait = 5 * time.Millisecond
	// checkRounds bounds a waiting check's rounds of captures: past them,
	// a copy still due leaves the verdict pending.
	checkRounds = 3
	// copiesWait bounds a settle's making of the due copies (settleCopies):
	// its wait for the turn and for the sessions' models, all together.
	copiesWait = indexCatchUp
)

// foldedLen is a text's length as the index folds it.
func foldedLen(s string) int { return len(foldText([]byte(s))) }

// tailMeasure is the measure one model's capture walks its history back by
// (a fresh one for each model): foldedLen, the first row walked (the
// newest, which is never fed) counting nothing, so the tail holds
// indexMatch bytes as folded before that row and a run across it and the
// last row fed is read whole.
func tailMeasure() func(string) int {
	first := true
	return func(s string) int {
		if first {
			first = false
			return 0
		}
		return foldedLen(s)
	}
}

// waitNow is the context the check that never waits reads the models
// within: judgeNowWait in all (a test's, nowWait).
func (g *outputGuard) waitNow(ctx context.Context) (context.Context, context.CancelFunc) {
	if g.nowWait != nil {
		return g.nowWait(ctx)
	}
	return context.WithTimeout(ctx, judgeNowWait)
}

// capture reads every session's model, one at a time, each model's lock let
// go before the next is taken and none held after: the texts read (each
// one's history tail and normal screen, and its alternate screen while it
// is up), the sessions whose copy of their history was due (with resync, it
// was tried in the same hold), whether a session's model failed (it stops
// there: no check answers clean while one has; the status notes that
// session), and false when a model could not be read before ctx ended.
// Without resync it stops at the first copy due.
// The first line a window shows where its top cut a line's start (the
// history's own top, and each retention of a window sent a state) is a text
// of its own (TermCapture.Heads): a window shows it as a line, the index
// holds it only inside the line it began as. Each session due comes with its count of
// copies and renewals as its capture began (TermCapture.Copies), which a
// note for the status carries.
func (g *outputGuard) capture(ctx context.Context, resync bool) (seen [][]string, due []termAt, failed, ok bool) {
	if g.terms == nil {
		return nil, nil, false, true
	}
	for _, m := range g.terms() {
		c, got := m.CaptureTerm(ctx, resync, 2, indexMatch, tailMeasure(), foldedLen)
		switch {
		case !got:
			return nil, nil, false, false
		case c.Failed:
			g.noteTerm([]termAt{{m, c.Copies}}, true)
			return nil, nil, true, true
		case c.Due:
			if !resync {
				return nil, []termAt{{m, c.Copies}}, false, true
			}
			due = append(due, termAt{m, c.Copies})
		case c.None:
			// No model, ever: the session is read by its ring and its screen.
		default:
			if len(c.Normal) > 0 {
				seen = append(seen, c.Normal)
			}
			if len(c.Alt) > 0 {
				seen = append(seen, c.Alt)
			}
			for _, h := range c.Heads {
				seen = append(seen, []string{h})
			}
		}
	}
	return seen, due, false, true
}

// termName is the index's name of a session's terminal history.
func termName(m termModel) string { return "term:" + m.Info().ID }

// termAt is a session a check found due or failed, with its count of copies
// and renewals as the check's capture of it began.
type termAt struct {
	m      termModel
	copies uint64
}

// noteTerm notes for the status that each of the sessions waits for its
// copy (failed false) or that its model failed (failed true), kept for that
// session until its copy is taken, its terminal starts again or it is
// removed. A note whose session's copy was taken or whose terminal started
// again since its capture is let go (its count moved: termNote), and a
// session that left the list meanwhile is let go again: a removal between
// the read and the note leaves nothing behind (the removal lets go of what
// was noted before it).
func (g *outputGuard) noteTerm(ats []termAt, failed bool) {
	names := make([]string, 0, len(ats))
	for _, a := range ats {
		names = append(names, termName(a.m))
		if h := g.beforeNote.Load(); h != nil {
			(*h)(names[len(names)-1], failed)
		}
		g.index.termNote(names[len(names)-1], failed, a.copies)
	}
	listed := map[string]bool{}
	for _, m := range g.terms() {
		listed[termName(m)] = true
	}
	for _, n := range names {
		if !listed[n] {
			g.index.termClear(n)
		}
	}
}

// makeCopies makes every session's due copy of its history where the index
// has room, one model's lock at a time, each let go before the next is
// taken and none held when it returns, waiting for them within ctx: one try
// for each session. A hole of a terminal's history closes only with its
// copy, and a silent session's copy is otherwise made only by a check that
// the index's gate keeps from running.
func (g *outputGuard) makeCopies(ctx context.Context) {
	if g.terms == nil {
		return
	}
	for _, m := range g.terms() {
		if !m.MakeTermCopy(ctx) {
			return
		}
	}
}

// settleCopies is makeCopies as a settle runs it before it asks whether the
// index is whole: in the waiting checks' turn (so a session's model still
// has at most one waiting caller), within copiesWait in all.
func (g *outputGuard) settleCopies(ctx context.Context) {
	if g == nil || g.index == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, copiesWait)
	defer cancel()
	if g.takeTurn(ctx) != nil {
		return
	}
	defer g.giveTurn()
	g.makeCopies(ctx)
}

// turnSlot is the guard's turn (turn), made at its first use.
func (g *outputGuard) turnSlot() chan struct{} {
	g.turnOnce.Do(func() { g.turn = make(chan struct{}, 1) })
	return g.turn
}

// takeTurn takes the guard's turn, waiting for it until ctx ends (its
// error then; a turn free is taken whatever ctx says). Each turn taken is
// given back (giveTurn).
func (g *outputGuard) takeTurn(ctx context.Context) error {
	slot := g.turnSlot()
	select {
	case slot <- struct{}{}:
		return nil
	default:
	}
	select {
	case slot <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// giveTurn gives back the turn takeTurn took.
func (g *outputGuard) giveTurn() { <-g.turnSlot() }

// captureInTurn is one round's capture of a waiting check, in the guard's
// turn (capture with resync); not taken before ctx ends, it is not read.
func (g *outputGuard) captureInTurn(ctx context.Context) (seen [][]string, due []termAt, failed, ok bool) {
	if g.takeTurn(ctx) != nil {
		return nil, nil, false, false
	}
	defer g.giveTurn()
	return g.capture(ctx, true)
}

// captured is a waiting check's read of the models, in rounds: each round
// captures every model (one waiting check's round at a time, in the
// guard's turn, a wait for which ends with ctx); where a copy
// was due it is made where there is room, the index is waited for, and a
// new round begins; where none was, the index is waited for (whole) and
// that round's capture is the one the lookup uses, so a capture never
// borrows a wait made before it. Past
// checkRounds, where a session's model failed, or where the index cannot
// be whole, it answers false.
func (g *outputGuard) captured(ctx context.Context) ([][]string, bool) {
	var due []termAt
	for round := range checkRounds {
		var seen [][]string
		var failed, ok bool
		seen, due, failed, ok = g.captureInTurn(ctx)
		if g.afterCapture != nil {
			g.afterCapture(round, len(due) > 0)
		}
		if !ok || failed {
			return nil, false
		}
		if len(due) > 0 {
			// The index takes what is queued before the next round's capture:
			// the copy made, or the source's feed that left it no room.
			if round+1 < checkRounds {
				g.index.whole(ctx)
				if ctx.Err() != nil {
					// Ended with the copy due: the status says it waits.
					g.noteTerm(due, false)
					return nil, false
				}
			}
			continue
		}
		if !g.index.whole(ctx) {
			return nil, false
		}
		return seen, true
	}
	g.noteTerm(due, false)
	return nil, false
}
