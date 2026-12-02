package session

import (
	"context"
	"math"
	"slices"

	"github.com/rocksolidlabs/conductor/internal/xterm"
)

// The copied-output check's copy of the terminal's history (issue 1228,
// DESIGN-T4 section 4): a window that asks is written up to 5,000 lines of
// the model's history, more than the raw ring holds, so the check must know
// that history too. The feeder, in the pump's hold of the model's lock
// (feedTerm), hands the check's index the rows that entered the history,
// each as xterm.js's selection copies it (the model's HistoryRows), as the
// live source term:<id>; the check reads the rest (the newest history row
// and the screens) from the model itself, under the same lock (CaptureTerm).
// Everything here is under vtMu, and every call into the model is
// contained (modelCall).

// TermIndex is the index the feeder hands the history to: the check's
// (internal/api). Its calls never wait on the index's file.
type TermIndex interface {
	// Feed takes p as the next bytes of the live source name, holding at
	// most keep bytes of its text from now on. It answers whether it let go
	// of bytes the source still holds (its queue full): the source then
	// waits for a whole copy (FeedWhole), which the feeder owes.
	Feed(name string, p []byte, keep int) (dropped bool)
	// Room is what a feed of name could take now; it only says whether a
	// copy is worth building.
	Room(name string) int
	// FeedWhole takes all of p as the next bytes of name, with the
	// allowance keep, or nothing (false): never while a feed of name is
	// queued, never past what the index can queue.
	FeedWhole(name string, p []byte, keep int) bool
	// Renewed tells the index that name's terminal started again (a new
	// model, or none until one is made): what it noted of the one before
	// goes. Called in the hold of the model's lock and the session's.
	Renewed(name string)
	// Copies is name's count of copies the index took (FeedWhole) and of
	// renewals it was told (Renewed): a check's note made at one count is
	// let go once it has moved.
	Copies(name string) uint64
}

// termSlack is the least a source keeps beyond the rows the model holds:
// a row the model let go is still found until this much more history was
// fed after it, as a ring's text is (DESIGN-T4's Y2).
const termSlack = 64 << 10

// termKeep is the allowance of a stream whose rows still held span span
// bytes: the span and a quarter of it, never less than termSlack beyond it.
func termKeep(span int64) int {
	return int(span + max(span/4, termSlack))
}

// termFeeder is a session's feeder of its terminal's history. Its fields
// are under vtMu.
type termFeeder struct {
	index TermIndex
	name  string
	// next is the first history row not fed; places each fed row still
	// held, oldest first, with where its text begins in the stream; stream
	// the bytes fed; open that the stream's last line is not ended.
	next   uint64
	places []termPlace
	stream int64
	open   bool
	// top, count and changed are the model's history as last seen
	// (HistoryState), seen whether they were.
	top, count, changed uint64
	seen                bool
	// due counts the changes of the history a copy must follow (a change
	// other than rows entering or leaving, a resize, a new terminal, a feed
	// the index let go);
	// fedDue is due as the last copy taken saw it. While they differ the
	// ordinary feeds stop and no check answers clean.
	due, fedDue uint64
}

// termPlace is a fed row and where its text begins in the stream.
type termPlace struct {
	row uint64
	off int64
}

// observe notes the model's history as it is now: a change other than rows
// entering at the bottom or leaving at the top makes a copy due, and so does
// a top past the first row not fed (one chunk let rows go before they were
// fed: the stream would join the next row fed to a line fed before them).
func (f *termFeeder) observe(top, count, changed uint64) {
	if f.seen && (changed != f.changed || top < f.top || top+count < f.top+f.count) {
		f.due++
	}
	if f.seen && top > f.next && f.due == f.fedDue {
		f.due++
	}
	f.top, f.count, f.changed, f.seen = top, count, changed, true
}

// end is the newest held row (fed only once a newer one is held), or top
// when none is held.
func (f *termFeeder) end() uint64 {
	if f.count == 0 {
		return f.top
	}
	return f.top + f.count - 1
}

// keep is the allowance of the stream as it stands.
func (f *termFeeder) keep() int {
	if len(f.places) == 0 {
		return termKeep(0)
	}
	return termKeep(f.stream - f.places[0].off)
}

// rows is the held rows [from, to) as the stream takes them, from off on:
// each row's text, ended with a line's end unless the next row continues
// it, with its place; and the first row not read (fewer than asked when
// the model gives up during the read).
func rows(vt *xterm.Terminal, from, to uint64, off int64, buf []byte) ([]byte, []termPlace, uint64) {
	var places []termPlace
	k := from
	vt.HistoryRows(from, to, func(text string, continued bool) {
		places = append(places, termPlace{row: k, off: off + int64(len(buf))})
		k++
		buf = append(buf, text...)
		if !continued {
			buf = append(buf, '\n')
		}
	})
	return buf, places, k
}

// feedNew feeds the rows that entered the history since the last feed, all
// but the newest; the rows that left at the top leave the places.
func (f *termFeeder) feedNew(vt *xterm.Terminal) {
	i := 0
	for i < len(f.places) && f.places[i].row < f.top {
		i++
	}
	f.places = f.places[i:]
	from, to := max(f.next, f.top), f.end()
	if from >= to {
		return
	}
	buf, places, next := rows(vt, from, to, f.stream, nil)
	f.next = next
	f.places = append(f.places, places...)
	if len(buf) == 0 {
		return
	}
	f.stream += int64(len(buf))
	f.open = buf[len(buf)-1] != '\n'
	if f.index.Feed(f.name, buf, f.keep()) {
		// The index let rows go that the history still holds: a copy is due,
		// as for a resize.
		f.due++
	}
}

// resync tries the copy a due change asks for: every held row but the
// newest as it now stands, on a line of its own, the allowance reaching
// back to the old copy's oldest row, taken by the index whole or not at
// all. Not taken, it leaves nothing in the feeder: the copy stays due.
func (f *termFeeder) resync(vt *xterm.Terminal) {
	from, to := f.top, f.end()
	// Whether a copy is worth building: the rows fed still held, and those
	// not fed at their largest.
	var span int64
	if len(f.places) > 0 {
		span = f.stream - f.places[0].off
	}
	cols, _ := vt.Size()
	unfed := uint64(0)
	if n := max(f.next, from); to > n {
		unfed = to - n
	}
	if int64(f.index.Room(f.name)) < span+int64(unfed)*int64(4*cols+1)+1 {
		return
	}
	var buf []byte
	if f.open {
		buf = append(buf, '\n')
	}
	start := f.stream + int64(len(buf))
	next := to
	var places []termPlace
	if from < to {
		buf, places, next = rows(vt, from, to, f.stream, buf)
	}
	oldest := start
	if len(f.places) > 0 {
		oldest = min(oldest, f.places[0].off)
	}
	stream := f.stream + int64(len(buf))
	if !f.index.FeedWhole(f.name, buf, termKeep(stream-oldest)) {
		return
	}
	f.places, f.stream, f.next, f.fedDue = places, stream, next, f.due
	if len(buf) > 0 {
		f.open = buf[len(buf)-1] != '\n'
	}
}

// renewed notes a new terminal (its model new, or none until one is made):
// a copy is due, which begins the stream's rows anew, and the index is told.
func (f *termFeeder) renewed() {
	f.due++
	f.seen = false
	f.index.Renewed(f.name)
}

// feedTerm is the feeder's place in the pump: after the model has taken a
// chunk and before the ring and the viewers have it, under vtMu. While a
// copy is due it is tried and nothing else is fed.
func (s *Local) feedTerm([]byte) {
	f := s.feeder
	if f == nil {
		return
	}
	s.modelCall("feed", func(vt *xterm.Terminal) {
		if !vt.Usable() {
			return
		}
		f.observe(vt.HistoryState())
		if f.due != f.fedDue {
			f.resync(vt)
			return
		}
		f.feedNew(vt)
	})
}

// termResized notes a resize that changed the model's size: a copy is due.
// The caller holds vtMu.
func (s *Local) termResized() {
	if s.feeder != nil {
		s.feeder.due++
	}
}

// FeedsTerm reports whether the session feeds the copied-output check its
// terminal's history (Options.OnTermText, with a model): fixed as it is
// made.
func (s *Local) FeedsTerm() bool { return s.feeder != nil }

// TermCapture is what the copied-output check reads of a session's model
// under its lock (CaptureTerm).
type TermCapture struct {
	// Normal is the history's tail and the normal screen, Alt the
	// alternate screen while it is up, as logical lines.
	Normal, Alt []string
	// Heads are the lines a window shows first where its top continues a
	// row it let go, while each is shorter than the measure (the model's
	// HeadLines): at the history's first held row (the model's own top),
	// and at each retention of an attached window that was sent a state
	// (its top once it holds that many rows; a state begins on a line's
	// first row). The index holds each only as part of the line it began
	// as.
	Heads []string
	// Due says a copy of the history is due: no lookup may answer clean.
	Due bool
	// None says the session keeps no model (it never had one): what the
	// check reads of it is its ring and its screen.
	None bool
	// Failed says the session's model failed (dropped after a fault, or it
	// gave up): what its history held is followed no more, and no lookup
	// may answer clean until a new terminal's model has its copy taken or
	// the session is removed.
	Failed bool
	// Copies is the index's count of the session's copies taken and
	// renewals told (TermIndex.Copies) as the capture began, in its hold of
	// the model's lock, before a copy it makes: what a check notes of Due
	// or Failed carries it, and is let go where a copy or a renewal since
	// moved it.
	Copies uint64
}

// CaptureTerm reads the session's model for a check, under the model's
// lock, waiting for it until ctx ends (false: not captured). A session
// that never had a model answers None, one whose model failed Failed. A
// copy due is tried first when resync says so; a capture that finds one due
// reads nothing else. Otherwise it is the model's Capture: the history's
// tail, walked back until tail's measure of its text holds minFolded bytes
// and minEnds ends of line, the screens after it; and the history's first
// line where the top cut its start, and the first line of each retention of
// an attached window sent a state where its top cuts a line, while head's
// measure of it is under minFolded (HeadLines).
func (s *Local) CaptureTerm(ctx context.Context, resync bool, minEnds, minFolded int, tail, head func(string) int) (TermCapture, bool) {
	if !s.hasModel {
		return TermCapture{None: true}, true
	}
	if !s.lockVTCtx(ctx) {
		return TermCapture{}, false
	}
	defer s.unlockVT()
	// A model dropped (nil), one that gave up, and a read that failed are
	// each a model that failed.
	c := TermCapture{Failed: true}
	f := s.feeder
	var copies uint64
	if f != nil {
		// Read before any copy this hold makes: a copy it makes moves it.
		copies = f.index.Copies(f.name)
	}
	s.modelCall("capture", func(vt *xterm.Terminal) {
		if !vt.Usable() {
			return
		}
		if f != nil {
			f.observe(vt.HistoryState())
			if f.due != f.fedDue {
				if resync {
					f.resync(vt)
				}
				c = TermCapture{Due: true}
				return
			}
		}
		normal, alt := vt.Capture(minEnds, minFolded, tail)
		heads := vt.HeadLines(s.headBacks(), minFolded, head)
		if !vt.Usable() {
			return
		}
		c = TermCapture{Normal: normal, Alt: alt, Heads: distinctHeads(heads)}
	})
	c.Copies = copies
	return c, true
}

// headBacks is where the heads are read: the model's own top, and each
// retention of an attached window that was sent a state. The caller holds
// vtMu.
func (s *Local) headBacks() []int {
	backs := make([]int, 0, 1+len(s.retentions))
	backs = append(backs, math.MaxInt)
	for lines := range s.retentions {
		backs = append(backs, lines)
	}
	return backs
}

// distinctHeads is the heads read, each once, none empty.
func distinctHeads(heads []string) []string {
	var out []string
	for _, h := range heads {
		if h != "" && !slices.Contains(out, h) {
			out = append(out, h)
		}
	}
	return out
}

// retainLocked counts the lines of history sub asked for with the state it
// is sent among the session's retentions, until it leaves
// (forgetRetainedLocked). The caller holds vtMu.
func (s *Local) retainLocked(sub *Subscription, lines int) {
	if sub.retained {
		return
	}
	if s.retentions == nil {
		s.retentions = map[int]int{}
	}
	s.retentions[lines]++
	sub.retains, sub.retained = lines, true
}

// forgetRetainedLocked takes sub's lines out of the retentions, its number
// going with it unless another window holds the same. The caller holds vtMu
// (none needed for a session without a model, which retains nothing).
func (s *Local) forgetRetainedLocked(sub *Subscription) {
	if !sub.retained {
		return
	}
	sub.retained = false
	if s.retentions[sub.retains]--; s.retentions[sub.retains] <= 0 {
		delete(s.retentions, sub.retains)
	}
}

// MakeTermCopy tries the copy of the history a due change asks for (where
// the index has room), under the model's lock, waiting for it until ctx ends
// (false: not tried), and reads nothing else of the model. A session with no
// feeder, or whose model failed, has none to make.
func (s *Local) MakeTermCopy(ctx context.Context) bool {
	if !s.hasModel || s.feeder == nil {
		return true
	}
	if !s.lockVTCtx(ctx) {
		return false
	}
	defer s.unlockVT()
	f := s.feeder
	s.modelCall("copy", func(vt *xterm.Terminal) {
		if !vt.Usable() {
			return
		}
		f.observe(vt.HistoryState())
		if f.due != f.fedDue {
			f.resync(vt)
		}
	})
	return true
}

// lockVTCtx is lockVT waiting until ctx ends; false when the lock was not
// taken by then (a lock free is taken whatever ctx says).
func (s *Local) lockVTCtx(ctx context.Context) bool {
	select {
	case s.vtMu <- struct{}{}:
		s.vtTaken()
		return true
	default:
	}
	select {
	case s.vtMu <- struct{}{}:
		s.vtTaken()
		return true
	case <-ctx.Done():
		return false
	}
}
