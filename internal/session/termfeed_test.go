package session

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
	"github.com/rocksolidlabs/conductor/internal/xterm"
)

// fakeTermIndex records what a feeder hands it: the stream of every feed
// and copy taken, each feed's allowance, and the copies it refused.
type fakeTermIndex struct {
	mu      sync.Mutex
	stream  []byte
	feeds   int
	copies  [][]byte
	keeps   []int
	refuse  int // copies to refuse before taking one
	refused int
	room    int // what Room answers; 0 for plenty
	// renewals counts the terminals started again it was told of.
	renewals int
}

func (f *fakeTermIndex) Feed(_ string, p []byte, keep int) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stream = append(f.stream, p...)
	f.feeds++
	f.keeps = append(f.keeps, keep)
	return false
}

func (f *fakeTermIndex) Room(string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.room != 0 {
		return f.room
	}
	return 64 << 20
}

func (f *fakeTermIndex) FeedWhole(_ string, p []byte, keep int) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.refuse > 0 {
		f.refuse--
		f.refused++
		return false
	}
	f.stream = append(f.stream, p...)
	f.copies = append(f.copies, slices.Clone(p))
	f.keeps = append(f.keeps, keep)
	return true
}

func (f *fakeTermIndex) Renewed(string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.renewals++
}

func (f *fakeTermIndex) Copies(string) uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return uint64(len(f.copies) + f.renewals)
}

func (f *fakeTermIndex) snapshot() (stream string, feeds, copies int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return string(f.stream), f.feeds, len(f.copies)
}

// newFedSession is a session with a model whose feeder hands its history to
// a fake index, and a writer that waits for the pump.
func newFedSession(t *testing.T) (*Local, *pumpedWriter, *fakeTermIndex) {
	t.Helper()
	idx := &fakeTermIndex{}
	s, p := newModelSession(t, Options{OnTermText: idx})
	return s, newPumpedWriter(t, s, p), idx
}

// feederOf is a copy of the session's feeder's state, read under the
// model's lock.
func feederOf(s *Local) termFeeder {
	s.lockVT()
	defer s.unlockVT()
	return *s.feeder
}

// heldRows is the model's held history rows, all but the newest, as the
// feeder takes them: each row's text, a line's end unless the next row
// continues it.
func heldRows(s *Local) (string, uint64, uint64) {
	s.lockVT()
	defer s.unlockVT()
	top, count, _ := s.vt.HistoryState()
	if count == 0 {
		return "", top, top
	}
	buf, _, _ := rows(s.vt, top, top+count-1, 0, nil)
	return string(buf), top, top + count - 1
}

// trimmedLen is a row's length without its spaces at either end: the
// measure the tests read a model's capture by.
func trimmedLen(s string) int { return len(strings.TrimSpace(s)) }

// captured reads the session's model as a waiting check does.
func captured(t *testing.T, s *Local, resync bool) TermCapture {
	t.Helper()
	c, ok := s.CaptureTerm(context.Background(), resync, 2, 64, trimmedLen, trimmedLen)
	if !ok {
		t.Fatal("not captured")
	}
	return c
}

// The feeder hands the index each row that entered the history, all but the
// newest, as xterm.js's selection copies it, once: a line a row of its own,
// a long line's rows joined with no break, with an allowance of the rows
// it holds and a quarter, never less than 64 KiB beyond them.
func TestTheFeederFeedsTheRowsThatEnterTheHistory(t *testing.T) {
	s, w, idx := newFedSession(t)
	for i := range 60 {
		w.write(fmt.Sprintf("line %d of the feeder's history\r\n", i))
	}
	w.write(strings.Repeat("a long line that wraps over rows ", 8) + "\r\n")
	for i := range 30 {
		w.write(fmt.Sprintf("after it, line %d\r\n", i))
	}
	held, top, end := heldRows(s)
	stream, feeds, copies := idx.snapshot()
	if stream != held || copies != 0 || feeds == 0 {
		t.Fatalf("fed %d feeds and %d copies:\n%q\nthe model holds (rows %d to %d):\n%q", feeds, copies, stream, top, end, held)
	}
	if !strings.Contains(stream, strings.Repeat("a long line that wraps over rows ", 8)+"\n") {
		t.Fatal("a wrapped line's rows are not joined with no break")
	}
	f := feederOf(s)
	if f.next != end || len(f.places) != int(end-top) || f.places[0].off != 0 {
		t.Fatalf("the feeder's next %d (end %d), %d places for %d rows", f.next, end, len(f.places), end-top)
	}
	idx.mu.Lock()
	keep := idx.keeps[len(idx.keeps)-1]
	idx.mu.Unlock()
	if want := len(stream) + 64<<10; keep != want {
		t.Fatalf("the allowance %d, want the rows held and 64 KiB: %d", keep, want)
	}
	if c := captured(t, s, false); c.Due || c.None || len(c.Normal) == 0 {
		t.Fatalf("the capture: %+v", c)
	}
}

// A copy begins on a line of its own: the stream's last line not ended (a
// long line's rows fed up to the newest, which continues it), a resize makes
// a copy due, and the copy taken begins with a line's end, counted in the
// stream; the ordinary feeds after it follow the copy.
func TestCopyBeginsOnItsOwnLine(t *testing.T) {
	s, w, idx := newFedSession(t)
	for i := range 30 {
		w.write(fmt.Sprintf("line %d before\r\n", i))
	}
	// A line of 400 columns on 80 ends on the screen's last row; 24 line
	// feeds scroll its last row out as the newest held, so the rows fed end
	// with its fourth, which that last row continues.
	w.write(strings.Repeat("0123456789", 40))
	w.write(strings.Repeat("\r\n", 24))
	stream, _, _ := idx.snapshot()
	if f := feederOf(s); !f.open || strings.HasSuffix(stream, "\n") {
		t.Fatalf("the stream's last line ended: %v %q", f.open, stream[max(0, len(stream)-40):])
	}
	owner, err := s.AttachWith(AttachOptions{ID: "va", Role: RoleControl, Name: "Ada", Cols: 80, Rows: 24}, newChanSink(false))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Detach(owner)
	if err := s.ResizeWith(owner, 100, 24, false); err != nil {
		t.Fatal(err)
	}
	if c := captured(t, s, false); !c.Due {
		t.Fatal("a resize made no copy due")
	}
	before, _, _ := idx.snapshot()
	w.write("after the resize\r\n")
	after, _, copies := idx.snapshot()
	if copies != 1 {
		t.Fatalf("%d copies after the resize's next write", copies)
	}
	idx.mu.Lock()
	cp := string(idx.copies[0])
	idx.mu.Unlock()
	held, _, _ := heldRows(s)
	if after != before+cp || !strings.HasPrefix(cp, "\n") || cp[1:] != held {
		t.Fatalf("the copy %q\nthe rows held %q", cp, held)
	}
	f := feederOf(s)
	if f.places[0].off != int64(len(before))+1 || f.stream != int64(len(after)) {
		t.Fatalf("the copy's first place at %d (stream before %d), stream %d of %d", f.places[0].off, len(before), f.stream, len(after))
	}
}

// While a copy is due no ordinary feed is made and every capture says so;
// once one is taken it holds every row the history held, those that entered
// while it was due among them, and the feeds go on from it.
func TestOrdinaryFeedsStopWhileACopyIsDue(t *testing.T) {
	s, w, idx := newFedSession(t)
	for i := range 40 {
		w.write(fmt.Sprintf("first, line %d\r\n", i))
	}
	idx.mu.Lock()
	idx.refuse = 1 << 30
	idx.mu.Unlock()
	owner, err := s.AttachWith(AttachOptions{ID: "va", Role: RoleControl, Name: "Ada", Cols: 80, Rows: 24}, newChanSink(false))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Detach(owner)
	if err := s.ResizeWith(owner, 90, 24, false); err != nil {
		t.Fatal(err)
	}
	_, feeds, _ := idx.snapshot()
	for i := range 40 {
		w.write(fmt.Sprintf("while due, line %d\r\n", i))
	}
	if _, n, copies := idx.snapshot(); n != feeds || copies != 0 {
		t.Fatalf("while due: %d feeds more, %d copies", n-feeds, copies)
	}
	if c := captured(t, s, true); !c.Due || len(c.Normal) != 0 {
		t.Fatalf("a capture while due: %+v", c)
	}
	idx.mu.Lock()
	idx.refuse = 0
	idx.mu.Unlock()
	old, _, _ := idx.snapshot()
	w.write("the copy's write\r\n")
	idx.mu.Lock()
	cp := string(idx.copies[len(idx.copies)-1])
	idx.mu.Unlock()
	held, _, _ := heldRows(s)
	if !strings.Contains(cp, "while due, line 0\n") || cp != held {
		t.Fatalf("the copy %q, the rows held %q", cp, held)
	}
	w.write("then, a line\r\n")
	w.write("and another\r\n")
	if c := captured(t, s, false); c.Due {
		t.Fatal("due after the copy was taken")
	}
	stream, _, _ := idx.snapshot()
	if now, _, _ := heldRows(s); stream != old+now {
		t.Fatalf("the feeds after the copy do not follow it: %q", stream[max(0, len(stream)-80):])
	}
}

// A copy the index did not take leaves nothing in the feeder: refused once
// and taken on the next try, the stream, its places and what the index
// holds equal a copy taken at the first try.
func TestAResyncNotTakenLeavesNoTrace(t *testing.T) {
	run := func(refuse int) (termFeeder, string) {
		s, w, idx := newFedSession(t)
		for i := range 50 {
			w.write(fmt.Sprintf("a line %d, then a long one\r\n%s\r\n", i, strings.Repeat("x", 100+i)))
		}
		owner, err := s.AttachWith(AttachOptions{ID: "va", Role: RoleControl, Name: "Ada", Cols: 80, Rows: 24}, newChanSink(false))
		if err != nil {
			t.Fatal(err)
		}
		defer s.Detach(owner)
		if err := s.ResizeWith(owner, 60, 24, false); err != nil {
			t.Fatal(err)
		}
		idx.mu.Lock()
		idx.refuse = refuse
		idx.mu.Unlock()
		for range refuse + 1 {
			if c := captured(t, s, true); !c.Due {
				t.Fatal("no copy due")
			}
		}
		if c := captured(t, s, false); c.Due {
			t.Fatal("the copy not taken")
		}
		idx.mu.Lock()
		refused := idx.refused
		idx.mu.Unlock()
		if refused != refuse {
			t.Fatalf("%d copies refused, want %d", refused, refuse)
		}
		stream, _, _ := idx.snapshot()
		return feederOf(s), stream
	}
	once, onceStream := run(0)
	again, againStream := run(1)
	if again.stream != once.stream || again.next != once.next || again.open != once.open || !slices.Equal(again.places, once.places) || againStream != onceStream {
		t.Fatalf("taken at the second try: stream %d next %d, %d places; at the first: stream %d next %d, %d places",
			again.stream, again.next, len(again.places), once.stream, once.next, len(once.places))
	}
}

// A copy is not built while the index has no room for it: it stays due,
// the index is handed nothing, and with room made the next try takes it.
func TestACopyWaitsForRoom(t *testing.T) {
	s, w, idx := newFedSession(t)
	for i := range 40 {
		w.write(fmt.Sprintf("line %d of the history\r\n", i))
	}
	idx.mu.Lock()
	idx.room = 1
	idx.mu.Unlock()
	owner, err := s.AttachWith(AttachOptions{ID: "va", Role: RoleControl, Name: "Ada", Cols: 80, Rows: 24}, newChanSink(false))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Detach(owner)
	if err := s.ResizeWith(owner, 70, 24, false); err != nil {
		t.Fatal(err)
	}
	if c := captured(t, s, true); !c.Due {
		t.Fatal("no copy due")
	}
	_, _, copies := idx.snapshot()
	idx.mu.Lock()
	refused := idx.refused
	idx.mu.Unlock()
	if copies != 0 || refused != 0 {
		t.Fatalf("with no room: %d copies, %d refused", copies, refused)
	}
	idx.mu.Lock()
	idx.room = 0
	idx.mu.Unlock()
	if c := captured(t, s, true); !c.Due {
		t.Fatal("the capture that took the copy said nothing was due")
	}
	if c := captured(t, s, false); c.Due {
		t.Fatal("still due once the copy was taken")
	}
}

// A model the session dropped (a panic in a feed or in a capture) feeds
// nothing more and is captured as failed; the output goes on.
func TestADroppedModelFeedsNothing(t *testing.T) {
	for _, call := range []string{"feed", "capture"} {
		t.Run(call, func(t *testing.T) {
			s, w, idx := newFedSession(t)
			for i := range 40 {
				w.write(fmt.Sprintf("line %d\r\n", i))
			}
			var once sync.Once
			hook := func(c string) {
				if c == call {
					once.Do(func() { panic("a word of the panic") })
				}
			}
			s.beforeModel.Store(&hook)
			if call == "capture" {
				if c := captured(t, s, true); !c.Failed || c.None {
					t.Fatalf("the capture whose call panicked: %+v", c)
				}
			}
			w.write("the next chunk\r\n")
			_, feeds, _ := idx.snapshot()
			for i := range 40 {
				w.write(fmt.Sprintf("after, line %d\r\n", i))
			}
			if _, n, _ := idx.snapshot(); n != feeds {
				t.Fatalf("a dropped model fed %d more", n-feeds)
			}
			if c := captured(t, s, true); !c.Failed || c.None || c.Due {
				t.Fatalf("a dropped model captured: %+v", c)
			}
		})
	}
}

// A model that gave up (its budget could not hold what a write kept) is
// captured as failed, not as a session with no model; a session that never
// had a model is captured as none.
func TestAModelThatGaveUpIsCapturedAsFailed(t *testing.T) {
	s, w, _ := newFedSession(t)
	w.write("a line before\r\n")
	s.lockVT()
	s.vt = xterm.New(xterm.Options{Cols: 80, Rows: 24, Scrollback: 100, MaxBytes: 512})
	s.unlockVT()
	w.write(strings.Repeat("á", 400))
	if c := captured(t, s, true); !c.Failed || c.None || c.Due || len(c.Normal) != 0 {
		t.Fatalf("a model that gave up captured: %+v", c)
	}
	plain, _ := newLocalWith(t, Options{})
	if c, ok := plain.CaptureTerm(context.Background(), true, 2, 64, trimmedLen, trimmedLen); !ok || !c.None || c.Failed {
		t.Fatalf("a session with no model captured: %+v %v", c, ok)
	}
}

// A terminal started again begins the rows anew: its new model's first
// write takes a copy (the new history, none yet: the stream's line ended
// alone), its allowance reaching back to the old terminal's rows, so they
// are found until the next feed's cut; the new terminal's rows follow it.
func TestARenewalBeginsTheRowsAnew(t *testing.T) {
	p := newFakeProc()
	idx := &fakeTermIndex{}
	s := NewLocal(Info{ID: "sess", Kind: KindServer, Cwd: realDir(t, t.TempDir()), Cols: 80, Rows: 24,
		AgentSession: &AgentSession{ID: "conv-1", Resumable: true}}, p, Options{ScrollbackBytes: 4096, Model: true, OnTermText: idx})
	t.Cleanup(func() {
		_ = s.Stop(context.Background())
		p.exit()
	})
	w := newPumpedWriter(t, s, p)
	for i := range 40 {
		w.write(fmt.Sprintf("the first terminal's line %d\r\n", i))
	}
	w.write(strings.Repeat("y", 120))
	w.write(strings.Repeat("\r\n", 24))
	before := feederOf(s)
	s.SetAttention(AttentionDone, "a turn of its own", SourceAPI)
	if !before.open || len(before.places) == 0 {
		t.Fatalf("the first terminal's stream: open %v, %d places", before.open, len(before.places))
	}
	ts := &terminals{}
	ts.cleanup(t)
	toChat(t, s, sessiontest.NewFakeProtocol(), ts)
	if _, err := s.SwapWay(WayTerminal, MoveStarts{Terminal: ts.start, Gone: GroupGone}); err != nil {
		t.Fatal(err)
	}
	settled(t, s)
	idx.mu.Lock()
	renewals := idx.renewals
	idx.mu.Unlock()
	if renewals != 1 {
		t.Fatalf("the index was told of %d terminals started again", renewals)
	}
	ts.mu.Lock()
	fresh := ts.procs[len(ts.procs)-1]
	ts.mu.Unlock()
	w2 := newPumpedWriter(t, s, fresh)
	w2.write("the new terminal's first words\r\n")
	_, _, copies := idx.snapshot()
	idx.mu.Lock()
	cp, keep := "", 0
	if copies > 0 {
		cp, keep = string(idx.copies[copies-1]), idx.keeps[len(idx.keeps)-1]
	}
	idx.mu.Unlock()
	if copies != 1 || cp != "\n" {
		t.Fatalf("the new terminal's first write: %d copies, the last %q", copies, cp)
	}
	if reach := before.stream + 1 - before.places[0].off; int64(keep) < reach {
		t.Fatalf("the copy's allowance %d does not reach back to the old rows (%d)", keep, reach)
	}
	for i := range 30 {
		w2.write(fmt.Sprintf("the new terminal's line %d\r\n", i))
	}
	stream, _, _ := idx.snapshot()
	if now, _, _ := heldRows(s); !strings.HasSuffix(stream, "\n"+now) || !strings.HasPrefix(now, "the new terminal's first words\n") {
		t.Fatalf("the new rows %q do not follow the copy in %q", now, stream[max(0, len(stream)-200):])
	}
}

// Every held row the feeder fed lies inside the allowance of the last feed
// or copy the index took, and, while no copy is due, the rows fed and still
// held are exactly the held rows but the newest, each with the text the
// model gives it now: through lines, long lines, resizes, a cleared
// history, a reset, a history past the model's lines, and captures.
func FuzzFeederWindow(f *testing.F) {
	f.Add([]byte{0, 6, 1, 2, 12, 5, 3, 0, 7, 8, 9})
	f.Add([]byte{1, 7, 13, 2, 8, 1, 14, 5, 0})
	f.Add([]byte{4, 250, 2, 10, 5, 4, 0, 11})
	f.Add([]byte{0, 0, 2, 3, 26, 5, 1, 9, 15})
	f.Fuzz(func(t *testing.T, ops []byte) {
		idx := &fakeTermIndex{}
		s, p := newModelSession(t, Options{OnTermText: idx})
		w := newPumpedWriter(t, s, p)
		owner, err := s.AttachWith(AttachOptions{ID: "va", Role: RoleControl, Name: "Ada", Cols: 80, Rows: 24}, newChanSink(false))
		if err != nil {
			t.Fatal(err)
		}
		defer s.Detach(owner)
		for i, op := range ops[:min(len(ops), 24)] {
			switch op % 7 {
			case 0:
				var c strings.Builder
				for j := range int(op/7)%30 + 1 {
					fmt.Fprintf(&c, "step %d line %d %s\r\n", i, j, strings.Repeat("w", (int(op)*j)%90))
				}
				w.write(c.String())
			case 1:
				w.write(fmt.Sprintf("step %d %s", i, strings.Repeat("z", (int(op)*13)%700)))
			case 2:
				if err := s.ResizeWith(owner, uint16(20+int(op)%100), uint16(5+int(op/3)%25), false); err != nil {
					t.Fatal(err)
				}
			case 3:
				w.write("\x1b[3J")
			case 4:
				n := 200
				if op > 200 {
					n = 5100
				}
				for j := 0; j < n; j += 400 {
					var c strings.Builder
					for k := j; k < min(n, j+400); k++ {
						fmt.Fprintf(&c, "bulk %d\r\n", k)
					}
					w.write(c.String())
				}
			case 5:
				captured(t, s, true)
			case 6:
				if op > 240 {
					w.write("\x1bc")
				} else {
					w.write("\r\n")
				}
			}
			feederWindowHolds(t, s, idx)
		}
	})
}

// feederWindowHolds checks FuzzFeederWindow's property now.
func feederWindowHolds(t *testing.T, s *Local, idx *fakeTermIndex) {
	t.Helper()
	s.lockVT()
	defer s.unlockVT()
	f := *s.feeder
	top, count, _ := s.vt.HistoryState()
	idx.mu.Lock()
	stream := string(idx.stream)
	keep := 0
	if n := len(idx.keeps); n > 0 {
		keep = idx.keeps[n-1]
	}
	idx.mu.Unlock()
	if f.stream != int64(len(stream)) {
		t.Fatalf("the feeder counts %d bytes, the index took %d", f.stream, len(stream))
	}
	var held []termPlace
	for _, p := range f.places {
		if p.row >= top {
			held = append(held, p)
			if f.stream-p.off > int64(keep) {
				t.Fatalf("row %d at %d lies outside the last allowance %d of a stream of %d", p.row, p.off, keep, f.stream)
			}
		}
	}
	if f.due != f.fedDue {
		return
	}
	end := top
	if count > 0 {
		end = top + count - 1
	}
	if len(held) > 0 && held[0].row > top {
		t.Fatalf("the rows fed and held begin at %d, the history at %d", held[0].row, top)
	}
	if uint64(len(held)) != end-max(top, func() uint64 {
		if len(held) > 0 {
			return held[0].row
		}
		return end
	}()) {
		t.Fatalf("%d rows fed and held, the history holds %d to %d", len(held), top, end)
	}
	for i, p := range held {
		if p.row != held[0].row+uint64(i) {
			t.Fatalf("the rows fed skip at %d", p.row)
		}
		text, _, _ := rows(s.vt, p.row, p.row+1, p.off, nil)
		if !strings.HasPrefix(stream[p.off:], string(text)) {
			t.Fatalf("row %d fed as %q, the model holds %q", p.row, stream[p.off:min(len(stream), int(p.off)+len(text))], text)
		}
	}
}

// retentionsOf is the session's retentions, read under the model's lock.
func retentionsOf(s *Local) map[int]int {
	s.lockVT()
	defer s.unlockVT()
	return maps.Clone(s.retentions)
}

// A capture reads the first line a window shows at each retention of an
// attached window that was sent a state, where its top cuts a line: two
// windows that asked for the same lines count once, one leaving keeps the
// number, the last leaving takes it; a window sent no state counts for
// none.
func TestTheHeadsAreReadAtTheRetentionsOfTheWindowsSentAState(t *testing.T) {
	s, w, _ := newFedSession(t)
	head := "abcdefghijklmnopqrst"
	// Rows of 80: 0 "first", 1 the P's, 2 head (the P's line), 3 "next",
	// then 53 lines: 34 rows of history, the screen after them.
	w.write("first\r\n" + strings.Repeat("P", 80) + head + "\r\nnext\r\n")
	var b strings.Builder
	for i := range 53 {
		fmt.Fprintf(&b, "a line of the session's own %d\r\n", i)
	}
	w.write(b.String())
	_, top, end := heldRows(s)
	if top != 0 || end+1 != 34 {
		t.Fatalf("history rows %d to %d: the test proves nothing", top, end)
	}
	const back = 32 // the window's top, once it holds 32 rows: head's row
	heads := func() []string { return captured(t, s, false).Heads }
	if h := heads(); len(h) != 0 {
		t.Fatalf("heads with no window: %q", h)
	}
	raw, err := s.AttachWith(AttachOptions{Role: RoleView, Name: "Bo"}, discardSink{})
	if err != nil {
		t.Fatal(err)
	}
	if h := heads(); len(h) != 0 || len(retentionsOf(s)) != 0 {
		t.Fatalf("a window sent no state: heads %q, retentions %v", h, retentionsOf(s))
	}
	var subs []*Subscription
	for range 2 {
		sub, err := s.AttachWith(AttachOptions{Role: RoleView, Name: "Bo", State: askFor(back)}, discardSink{})
		if err != nil {
			t.Fatal(err)
		}
		subs = append(subs, sub)
	}
	if r := retentionsOf(s); len(r) != 1 || r[back] != 2 {
		t.Fatalf("two windows asking %d: retentions %v", back, r)
	}
	if h := heads(); !slices.Equal(h, []string{head}) {
		t.Fatalf("heads with windows keeping %d rows: %q", back, h)
	}
	s.Detach(subs[0])
	s.Detach(raw)
	if h := heads(); !slices.Equal(h, []string{head}) {
		t.Fatalf("heads once one of the two left: %q", h)
	}
	s.Detach(subs[1])
	if h := heads(); len(h) != 0 || len(retentionsOf(s)) != 0 {
		t.Fatalf("once the last left: heads %q, retentions %v", h, retentionsOf(s))
	}
}
