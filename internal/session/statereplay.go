package session

import (
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rocksolidlabs/conductor/internal/proto"
	"github.com/rocksolidlabs/conductor/internal/xterm"
)

// The state a window that asks for it is written (issue 1228): the attach
// takes a snapshot of the model, in the hold of the model's lock in which
// the window joins the viewers, and the window's own writer writes it, as
// its first phase (writeReplay), before anything queued for it: the
// welcome, the state as SCROLLBACK frames, then the ready and the live
// output.

const (
	// stateBytes is the most a written state may hold: the screens, what
	// restores the modes, and as much history as fits.
	stateBytes = xterm.MaxStateBytes
	// replayDeadline bounds a replay from its attach: past it the window is
	// closed as a slow consumer.
	replayDeadline = 60 * time.Second
	// attachesOverViewers is how many attaches to a session that keeps a
	// model may be under way beyond its viewers' limit (MaxViewers): past
	// it an attach is refused as for no room, before it waits for the
	// model's lock.
	attachesOverViewers = 4
	// sessionStateBudget and processStateBudget bound the memory the
	// states being written hold at once (their snapshots, then their
	// bytes): a session's, and the process's. A state that does not fit
	// either is not taken: the window is sent the raw replay.
	sessionStateBudget = 32 << 20
	processStateBudget = 128 << 20
)

// ErrReplayFailed closes a window whose state could not be written (its
// model failed as it was written).
var ErrReplayFailed = errors.New("session: the terminal's state could not be written")

// stateBudget is a budget of bytes, taken and given back.
type stateBudget struct{ left atomic.Int64 }

func newStateBudget(n int64) *stateBudget {
	b := &stateBudget{}
	b.left.Store(n)
	return b
}

func (b *stateBudget) take(n int64) bool {
	for {
		left := b.left.Load()
		if left < n {
			return false
		}
		if b.left.CompareAndSwap(left, left-n) {
			return true
		}
	}
}

func (b *stateBudget) give(n int64) { b.left.Add(n) }

// processStates is the process's budget.
var processStates = newStateBudget(processStateBudget)

// replay is the state a window is written, from the attach that takes it to
// the release that gives back what it holds: the snapshot, then the bytes,
// the reservation on both budgets, and the one unsent the window counts for
// it. The release is made exactly once: by the attach on a refusal, or by
// the window's writer as its replay ends, before its sink is closed.
type replay struct {
	welcome []byte
	snap    *xterm.Snapshot
	lines   int
	bytes   []byte
	// held is the reservation, on budgets; past is set at the deadline;
	// stop stops the deadline's timer.
	held    int64
	budgets [2]*stateBudget
	past    atomic.Bool
	stop    func() bool
	// broke tells the session a snapshot's writer panicked; serialized, a
	// test's hook, runs inside the writer's containment before it writes.
	// broke holds the model the snapshot was taken from: it is let go once
	// the snapshot is written, and at the release, so that a replay a window
	// keeps holds nothing of a model a renewal replaced.
	broke      func(r any)
	serialized func()
	sub        *Subscription
	once       sync.Once
}

// takeStateVT takes a state for a window that asks for one with lines of
// history: only when the model is there and usable, the screens and what
// restores the modes fit the state's bytes, and the snapshot's and the
// writer's costs fit both budgets; nil otherwise (the window is sent the
// raw replay). The caller holds vtMu.
func (s *Local) takeStateVT(lines int) *replay {
	var usable bool
	var bound, cost int
	if !s.modelCall("cost", func(vt *xterm.Terminal) {
		if usable = vt.Usable(); usable {
			bound = vt.ScreenBound()
			cost = vt.SnapshotCost() + vt.SerializeCost(stateBytes)
		}
	}) || !usable || bound > stateBytes {
		return nil
	}
	r := &replay{lines: lines, held: int64(cost), budgets: s.budgets}
	if !r.budgets[0].take(r.held) {
		return nil
	}
	if !r.budgets[1].take(r.held) {
		r.budgets[0].give(r.held)
		return nil
	}
	vt := s.vt
	if !s.modelCall("snapshot", func(vt *xterm.Terminal) { r.snap = vt.Snapshot() }) {
		r.giveBack()
		return nil
	}
	r.broke = func(p any) {
		s.vtBroken.Store(vt)
		s.modelFailed("serialize", p)
	}
	if hook := s.beforeSerialize.Load(); hook != nil {
		r.serialized = *hook
	}
	return r
}

// giveBack gives the reservation back to both budgets.
func (r *replay) giveBack() {
	for _, b := range r.budgets {
		b.give(r.held)
	}
	r.held = 0
}

// shrink gives back all of the reservation but n bytes.
func (r *replay) shrink(n int64) {
	if n < r.held {
		for _, b := range r.budgets {
			b.give(r.held - n)
		}
		r.held = n
	}
}

// release gives back what the replay holds, once.
func (r *replay) release() {
	r.once.Do(func() {
		if r.stop != nil {
			r.stop()
		}
		r.snap, r.bytes = nil, nil
		r.broke, r.serialized = nil, nil
		r.giveBack()
		if r.sub != nil {
			r.sub.unsent.Add(-1)
		}
	})
}

// serialize writes the snapshot, containing a panic of the writer's.
func (r *replay) serialize() (res xterm.SerializeResult, ok bool) {
	defer func() {
		if p := recover(); p != nil {
			if r.broke != nil {
				r.broke(p)
			}
			ok = false
		}
	}()
	if r.serialized != nil {
		r.serialized()
	}
	return r.snap.Serialize(stateBytes, r.lines), true
}

// mayReplay says whether the replay goes on: while the subscription stands,
// and after it ended with the session (ErrSessionEnded, its link not
// revoked: the state is owed as the session's last output is); never past
// its deadline, which closes it as a slow consumer.
func (s *Subscription) mayReplay(r *replay) bool {
	if r.past.Load() {
		s.closeWith(ErrSlowConsumer)
		return false
	}
	select {
	case <-s.done:
		return errors.Is(s.reason, ErrSessionEnded) && !s.revoked.Load()
	default:
		return true
	}
}

// writeReplay is the first phase of the subscription's writer (run): the
// welcome, then the state, as SCROLLBACK frames of at most proto.MaxOutput
// bytes, each ending on a whole character (xterm.FrameEnd: the page writes
// each frame to its terminal as it comes); true when the whole was written,
// and run goes on to the queue (the ready first). What the replay holds is
// given back as it returns, before run closes the sink.
func (s *Subscription) writeReplay() bool {
	r := s.replay
	if r == nil {
		return true
	}
	defer r.release()
	if !s.mayReplay(r) {
		return false
	}
	if err := s.sink.WriteFrame(r.welcome); err != nil {
		s.closeWith(err)
		return false
	}
	if !s.mayReplay(r) {
		return false
	}
	res, ok := r.serialize()
	r.snap, r.broke, r.serialized = nil, nil, nil
	if !ok || res.Outcome == xterm.None {
		s.closeWith(ErrReplayFailed)
		return false
	}
	r.bytes = res.Bytes
	r.shrink(int64(cap(r.bytes)))
	for b := r.bytes; len(b) > 0; {
		if !s.mayReplay(r) {
			return false
		}
		n := xterm.FrameEnd(b, proto.MaxOutput)
		if err := s.sink.WriteFrame(proto.Encode(proto.TypeScrollback, b[:n])); err != nil {
			s.closeWith(err)
			return false
		}
		b = b[n:]
	}
	return true
}

// firstLook is an attach's first look at the session, under mu alone,
// before it waits for the model's lock: it refuses what the attach's
// section would refuse for sure (a session retired or shut, no room for a
// viewer, counting the one the client replaces as gone), and nothing else.
func (s *Local) firstLook(replaces *Subscription) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.retired {
		return ErrSessionEnded
	}
	if s.shutBy != nil {
		return s.shutBy
	}
	open := s.hub.Len() + len(s.closing) - len(s.passedOn)
	if replaces != nil {
		open--
	}
	if open >= s.opts.MaxViewers {
		return ErrTooManyViewers
	}
	return nil
}

// armReplay hands the state r to sub's writer, which writes it first
// (writeReplay) and gives it back, and arms its deadline; the window's lines
// asked are counted among the retentions while it is attached. The caller
// holds vtMu and mu; it starts sub's writer after.
func (s *Local) armReplay(sub *Subscription, r *replay) {
	r.sub = sub
	sub.replay = r
	sub.unsent.Add(1)
	s.retainLocked(sub, r.lines)
	after := func(d time.Duration, f func()) func() bool { return time.AfterFunc(d, f).Stop }
	if seam := s.replayAfter.Load(); seam != nil {
		after = *seam
	}
	r.stop = after(replayDeadline, func() {
		r.past.Store(true)
		sub.closeWith(ErrSlowConsumer)
	})
}
