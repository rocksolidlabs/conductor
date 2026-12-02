package session

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/rocksolidlabs/conductor/internal/proto"
	"github.com/rocksolidlabs/conductor/internal/xterm"
)

// The model of the terminal (issue 1228): a session that keeps one
// (Options.Model) feeds it every byte its terminal writes, in the chunks the
// viewers get them, and every size its terminal is given, at the point of
// the stream where the viewers apply theirs; a window that asks for the
// terminal's state is written it (attach.go's replay) instead of the raw
// ring's tail.
//
// The model's lock, vtMu, is a channel of capacity one: a wait on it can be
// bounded (an attach's, attachVTWait). The order of locks is vtMu, then mu,
// then the hub's and a subscription's: nothing takes vtMu holding any other
// lock, and mu is never held across a call of the model's that works
// (Write, Resize). Every path that can size the terminal (sized) holds
// vtMu: an attach to a session with a model, ResizeWith, Detach (the
// hand-over of the size), the renewal of a terminal started again. sized
// records the size the model owes (under mu), and unlockVT applies it
// before it lets vtMu go, so the model takes it where the viewers took
// theirs: no output reaches either between.
//
// The model is not safe for concurrent use: every call on it is made under
// vtMu, but a Snapshot's Serialize, made on the viewer's own goroutine with
// no lock held. Every call is contained (modelCall): a panic in the model
// drops it, the session goes on as it would without one, and windows that
// ask are sent the raw replay until a renewal makes a new model.

const (
	// modelLines is the history the model keeps: the app's full view.
	modelLines = proto.MaxStateLines
	// attachVTWait bounds an attach's wait for the model's lock: half the
	// ten seconds the page gives a welcome. Past it the attach is refused as
	// for no room (ErrTooManyViewers).
	attachVTWait = 5 * time.Second
)

// newModel makes a model of a terminal of the given size, off the locks;
// nil when it could not be made (a panic in the model: logged).
func (s *Local) newModel(cols, rows uint16) (vt *xterm.Terminal) {
	defer func() {
		if r := recover(); r != nil {
			vt = nil
			s.modelFailed("new", r)
		}
	}()
	return xterm.New(xterm.Options{Cols: int(cols), Rows: int(rows), Scrollback: modelLines})
}

// HasModel reports whether the session keeps a model of its terminal
// (Options.Model): fixed as it is made.
func (s *Local) HasModel() bool { return s.hasModel }

// lockVT takes the model's lock, waiting as long as its holders hold it
// (each hold is bounded: a chunk's write, a resize, an attach's snapshot
// and section). A session without a model has nothing to lock.
func (s *Local) lockVT() {
	if !s.hasModel {
		return
	}
	s.vtMu <- struct{}{}
	s.vtTaken()
}

// lockVTWithin is lockVT waiting at most d (an attach's wait, attachVTWait),
// through the seam a test holds the clock with (vtWaitAfter); false when
// the lock was not taken in that time.
func (s *Local) lockVTWithin(d time.Duration) bool {
	if !s.hasModel {
		return true
	}
	select {
	case s.vtMu <- struct{}{}:
		s.vtTaken()
		return true
	default:
	}
	after, stop := s.vtWaitTimer(d)
	defer stop()
	select {
	case s.vtMu <- struct{}{}:
		s.vtTaken()
		return true
	case <-after:
		return false
	}
}

// vtWaitTimer is the timer of an attach's wait for the model's lock: a
// test's (vtWaitAfter), or time's.
func (s *Local) vtWaitTimer(d time.Duration) (<-chan time.Time, func()) {
	if seam := s.vtWaitAfter.Load(); seam != nil {
		return (*seam)(d), func() {}
	}
	t := time.NewTimer(d)
	return t.C, func() { t.Stop() }
}

// vtTaken runs as the model's lock is taken: a model whose snapshot's
// writer panicked (a viewer's replay) is dropped by the first holder after.
func (s *Local) vtTaken() {
	if broken := s.vtBroken.Swap(nil); broken != nil && broken == s.vt {
		s.vt = nil
	}
}

// unlockVT applies the size the model owes (sized) and lets its lock go.
func (s *Local) unlockVT() {
	if !s.hasModel {
		return
	}
	if s.vtOwed {
		s.vtOwed = false
		cols, rows := int(s.vtOwe[0]), int(s.vtOwe[1])
		s.modelCall("resize", func(vt *xterm.Terminal) { vt.Resize(cols, rows) })
	}
	<-s.vtMu
}

// owesSizeLocked records the size the model owes, applied as its lock is
// let go (unlockVT). The caller holds vtMu and mu.
func (s *Local) owesSizeLocked(cols, rows uint16) {
	if s.hasModel {
		s.vtOwed, s.vtOwe = true, [2]uint16{cols, rows}
	}
}

// modelCall makes one call on the model, under vtMu (the caller holds it),
// and contains it: a panic in the model is caught here, the model is
// dropped (nil: not usable until a renewal makes a new one), and it is
// logged once, with none of the output's bytes. It answers whether the call
// was made and returned.
func (s *Local) modelCall(call string, fn func(vt *xterm.Terminal)) (ok bool) {
	vt := s.vt
	if vt == nil {
		return false
	}
	defer func() {
		if r := recover(); r != nil {
			if s.vt == vt {
				s.vt = nil
			}
			s.modelFailed(call, r)
			ok = false
		}
	}()
	if seam := s.beforeModel.Load(); seam != nil {
		(*seam)(call)
	}
	fn(vt)
	return true
}

// modelFailed logs a panic of the model's: the call, the kind of panic and
// where in the model it was raised, never its value's text but a runtime
// error's own (an index out of range), which holds none of the output.
func (s *Local) modelFailed(call string, r any) {
	words := fmt.Sprintf("%T", r)
	var re runtime.Error
	if err, ok := r.(error); ok && errors.As(err, &re) {
		words = re.Error()
	}
	s.log.Error("the terminal's model failed and was dropped; a window that asks for the terminal's state is sent the raw replay until the terminal starts again",
		"call", call, "panic", words, "at", panicSite())
}

// panicSite is the place in the model a recovered panic was raised: the
// deepest frame of the xterm package on the stack, as file:line.
func panicSite() string {
	pcs := make([]uintptr, 64)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(3, pcs)])
	for {
		f, more := frames.Next()
		if strings.Contains(f.Function, "/internal/xterm.") {
			return fmt.Sprintf("%s:%d", f.File[strings.LastIndex(f.File, "/")+1:], f.Line)
		}
		if !more {
			return ""
		}
	}
}

// feedTerm is the feeder's place in the pump (leg 4c of issue 1228: the
// copied-output check's copy of the model's history): after the model has
// taken a chunk and before the ring and the viewers have it, under vtMu.
// It does nothing yet.
func (s *Local) feedTerm([]byte) {}

// renewModelLocked gives a terminal started again its new model (made off
// the locks), and owes it the session's size where the two differ. The
// caller holds vtMu and mu.
func (s *Local) renewModelLocked(vt *xterm.Terminal) {
	if !s.hasModel {
		return
	}
	s.vt = vt
	s.vtBroken.Store(nil)
	if vt != nil {
		if cols, rows := vt.Size(); cols != int(s.info.Cols) || rows != int(s.info.Rows) {
			s.owesSizeLocked(s.info.Cols, s.info.Rows)
		}
	}
}
