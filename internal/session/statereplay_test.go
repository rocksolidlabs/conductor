package session

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
	"weak"

	"github.com/rocksolidlabs/conductor/internal/proto"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
	"github.com/rocksolidlabs/conductor/internal/xterm"
)

// askFor is a hello's ask for the state with lines of history.
func askFor(lines int) *proto.StateAsk {
	return &proto.StateAsk{Format: proto.StateFormat, Lines: &lines}
}

// ownBudgets gives s budgets of its own, so that what the test reads of
// them is its alone: the session's whole and a process's of its own.
func ownBudgets(s *Local) {
	s.budgets = [2]*stateBudget{newStateBudget(sessionStateBudget), newStateBudget(processStateBudget)}
}

// budgetsWhole says both of s's budgets hold all they began with.
func budgetsWhole(s *Local) bool {
	return s.budgets[0].left.Load() == sessionStateBudget && s.budgets[1].left.Load() == processStateBudget
}

// stepSink hands each frame it is written to the test (frames) and takes
// the next only once the test says so (next); its Close runs closing, then
// says the reason. Its cleanup lets every write and close through.
type stepSink struct {
	frames  chan []byte
	next    chan struct{}
	stop    chan struct{}
	closed  chan error
	closing func()
}

func newStepSink(t *testing.T) *stepSink {
	s := &stepSink{frames: make(chan []byte), next: make(chan struct{}), stop: make(chan struct{}), closed: make(chan error, 1)}
	t.Cleanup(func() { close(s.stop) })
	return s
}

func (s *stepSink) WriteFrame(f []byte) error {
	select {
	case s.frames <- f:
	case <-s.stop:
		return nil
	}
	select {
	case <-s.next:
	case <-s.stop:
	}
	return nil
}

func (s *stepSink) Close(reason error) {
	if s.closing != nil {
		s.closing()
	}
	s.closed <- reason
}

// take answers the frame being written, which then waits for let.
func (s *stepSink) take(t *testing.T) proto.Frame {
	t.Helper()
	select {
	case f := <-s.frames:
		d, err := proto.Decode(f)
		if err != nil {
			t.Fatal(err)
		}
		return d
	case <-time.After(10 * time.Second):
		t.Fatal("no frame was written")
		return proto.Frame{}
	}
}

func (s *stepSink) let() { s.next <- struct{}{} }

// reason waits for the sink's Close and answers its reason.
func (s *stepSink) reason(t *testing.T) error {
	t.Helper()
	select {
	case r := <-s.closed:
		return r
	case <-time.After(10 * time.Second):
		t.Fatal("the sink was never closed")
		return nil
	}
}

// stateWelcome decodes a welcome frame.
func stateWelcome(t *testing.T, f proto.Frame) proto.Welcome {
	t.Helper()
	var w proto.Welcome
	if f.Type != proto.TypeControl || json.Unmarshal(f.Payload, &w) != nil || w.T != proto.CtlWelcome {
		t.Fatalf("not a welcome: %d %q", f.Type, f.Payload)
	}
	return w
}

// framesOf decodes every frame sink was written.
func framesOf(t *testing.T, sink *chanSink) []proto.Frame {
	t.Helper()
	out := make([]proto.Frame, 0, sink.count())
	for i := range sink.count() {
		f, err := proto.Decode(sink.frame(i))
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, f)
	}
	return out
}

func ctlType(f proto.Frame) string {
	if f.Type != proto.TypeControl {
		return ""
	}
	var m struct {
		T string `json:"t"`
	}
	_ = json.Unmarshal(f.Payload, &m)
	return m.T
}

// picture is what a terminal of the app holds that was given frames as the
// page gives them: begun at the welcome's size, the state written, then
// every output and resize in order.
func picture(t *testing.T, frames []proto.Frame) []byte {
	t.Helper()
	var term *xterm.Terminal
	for _, f := range frames {
		switch {
		case ctlType(f) == proto.CtlWelcome:
			w := stateWelcome(t, f)
			term = xterm.New(xterm.Options{Cols: int(w.Cols), Rows: int(w.Rows), Scrollback: modelLines})
		case term == nil:
		case f.Type == proto.TypeScrollback, f.Type == proto.TypeOutput:
			term.Write(f.Payload)
		case ctlType(f) == proto.CtlResize:
			var r proto.Resize
			_ = json.Unmarshal(f.Payload, &r)
			term.Resize(int(r.Cols), int(r.Rows))
		}
	}
	if term == nil {
		t.Fatal("no welcome")
	}
	return term.Snapshot().Serialize(xterm.MaxStateBytes, modelLines).Bytes
}

// printHistory writes n lines of styled history through the pump.
func printHistory(w *pumpedWriter, n int) {
	var c strings.Builder
	for i := range n {
		fmt.Fprintf(&c, "\x1b[3%d;1mline %d\x1b[0m of the history, \x1b[4msome words\x1b[24m and more words\r\n", i%8, i)
		if c.Len() > proto.MaxOutput-200 {
			w.write(c.String())
			c.Reset()
		}
	}
	if c.Len() > 0 {
		w.write(c.String())
	}
}

// A window that asks is sent the welcome at the snapshot's size, the state
// as SCROLLBACK frames, a resize to the size its own attach gave the
// terminal, then the ready and the live output: and a terminal given those
// holds what the model holds.
func TestAskerFramesInOrder(t *testing.T) {
	s, p := newModelSession(t, Options{})
	ownBudgets(s)
	w := newPumpedWriter(t, s, p)
	printHistory(w, 300)
	sink := newChanSink(false)
	sub, err := s.AttachWith(AttachOptions{Role: RoleControl, Name: "Ada", Cols: 100, Rows: 30, State: askFor(5000)}, sink)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Detach(sub)
	w.write("\x1b[32mlive words\x1b[0m\r\n")
	if !waitFor(10*time.Second, func() bool { return sub.drained() && sink.count() > 0 }) {
		t.Fatal("the window was never handed what it was sent")
	}
	frames := framesOf(t, sink)
	wel := stateWelcome(t, frames[0])
	if wel.Replay != proto.ReplayState || wel.Cols != 80 || wel.Rows != 24 {
		t.Fatalf("the welcome says %q at %dx%d", wel.Replay, wel.Cols, wel.Rows)
	}
	i := 1
	for i < len(frames) && frames[i].Type == proto.TypeScrollback {
		if len(frames[i].Payload) > proto.MaxOutput {
			t.Fatalf("a state frame of %d bytes", len(frames[i].Payload))
		}
		i++
	}
	if i < 3 {
		t.Fatalf("the state in %d frames", i-1)
	}
	if ctlType(frames[i]) != proto.CtlResize || ctlType(frames[i+1]) != proto.CtlReady {
		t.Fatalf("after the state: %q, %q", ctlType(frames[i]), ctlType(frames[i+1]))
	}
	for _, f := range frames[:i+1] {
		if f.Type == proto.TypeOutput {
			t.Fatal("output before the ready")
		}
	}
	want, cols, rows := modelOf(s)
	if cols != 100 || rows != 30 {
		t.Fatalf("the model is %dx%d", cols, rows)
	}
	if got := picture(t, frames); !bytes.Equal(got, want) {
		t.Fatalf("the window's terminal differs from the model:\n got  %.400q\n want %.400q", got, want)
	}
	if !budgetsWhole(s) {
		t.Fatal("the budgets were not given back")
	}
}

// A state's frames end on whole characters: the review's sequence at 20 x 4
// (a title of 8,168 two-byte letters, then a three-byte letter whose second
// byte is 0x80) puts the letter across 16 KiB of the state, where frames of
// a fixed size cut it and the page's terminal drops it (xterm.js 6.0.0's
// decoder reads a kept 0x80 as missing). Every frame is within its bound,
// the frames are the state, and a terminal written them one by one holds
// what the model holds.
func TestAStatesFramesEndOnWholeCharacters(t *testing.T) {
	s, p := newModelSession(t, Options{})
	ownBudgets(s)
	w := newPumpedWriter(t, s, p)
	sizer, err := s.Attach("", RoleControl, "", 20, 4, newChanSink(false))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Detach(sizer)
	letter := "\u1001"
	w.write("\x1b]0;" + strings.Repeat("\u00e9", 8168) + "A\x1b\\" + letter + "ABC\x1b[H")
	want, cols, rows := modelOf(s)
	if cols != 20 || rows != 4 {
		t.Fatalf("the model is %dx%d", cols, rows)
	}
	// What the test is for: the letter's bytes across a frame's bound.
	if at := bytes.Index(want, []byte(letter)); at >= proto.MaxOutput || at+len(letter) <= proto.MaxOutput {
		t.Fatalf("the letter at byte %d of the state: not across %d", at, proto.MaxOutput)
	}
	sink := newChanSink(false)
	sub, err := s.AttachWith(AttachOptions{Role: RoleView, Name: "Ada", Cols: 20, Rows: 4, State: askFor(5000)}, sink)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Detach(sub)
	if !waitFor(10*time.Second, func() bool { return sub.drained() && sink.count() > 0 }) {
		t.Fatal("the window was never handed what it was sent")
	}
	frames := framesOf(t, sink)
	var state []byte
	for i, f := range frames {
		if f.Type != proto.TypeScrollback {
			continue
		}
		if len(f.Payload) > proto.MaxOutput {
			t.Fatalf("a state frame of %d bytes", len(f.Payload))
		}
		if i+1 < len(frames) && frames[i+1].Type == proto.TypeScrollback && !utf8.Valid(f.Payload) {
			t.Errorf("state frame %d ends inside a character: %q", i, f.Payload[max(len(f.Payload)-4, 0):])
		}
		state = append(state, f.Payload...)
	}
	if !bytes.Equal(state, want) {
		t.Fatalf("the frames are not the state: %d bytes of %d", len(state), len(want))
	}
	if got := picture(t, frames); !bytes.Equal(got, want) {
		t.Fatalf("a terminal written the frames differs from the model:\n got  %.200q\n want %.200q", got[len(got)-200:], want[len(want)-200:])
	}
}

// An asker has every byte once, in order, whichever of the pump and the
// attach holds the model's lock first: its snapshot and its joining the
// viewers are one hold. First the pump holds the lock with a chunk while
// the attach waits; then the attach holds it, inside its snapshot, while
// the pump has read the next chunk.
func TestEveryByteOnceForAnAsker(t *testing.T) {
	t.Run("the pump first", func(t *testing.T) {
		s, p := newModelSession(t, Options{})
		w := newPumpedWriter(t, s, p)
		printHistory(w, 100)
		held, release := make(chan struct{}), make(chan struct{})
		hold := func(chunk []byte) {
			if string(chunk) == "held words\r\n" {
				close(held)
				<-release
			}
		}
		s.pumpHoldsVT.Store(&hold)
		waiting := make(chan struct{}, 1)
		seam := func(time.Duration) <-chan time.Time {
			waiting <- struct{}{}
			return nil
		}
		s.vtWaitAfter.Store(&seam)
		go p.outW.Write([]byte("held words\r\n"))
		<-held
		sink := newChanSink(false)
		attached := make(chan *Subscription, 1)
		go func() {
			sub, err := s.AttachWith(AttachOptions{Role: RoleView, Name: "Bo", State: askFor(5000)}, sink)
			if err != nil {
				t.Error(err)
			}
			attached <- sub
		}()
		<-waiting
		close(release)
		<-w.pumped
		sub := <-attached
		if sub == nil {
			return
		}
		defer s.Detach(sub)
		w.write("after words\r\n")
		judgeOnce(t, s, sub, sink, "after words\r\n", "held words\r\n")
	})
	t.Run("the attach first", func(t *testing.T) {
		s, p := newModelSession(t, Options{})
		w := newPumpedWriter(t, s, p)
		printHistory(w, 100)
		inSnapshot, release := make(chan struct{}), make(chan struct{})
		hook := func(call string) {
			if call == "snapshot" {
				close(inSnapshot)
				<-release
			}
		}
		s.beforeModel.Store(&hook)
		sink := newChanSink(false)
		attached := make(chan *Subscription, 1)
		go func() {
			sub, err := s.AttachWith(AttachOptions{Role: RoleView, Name: "Bo", State: askFor(5000)}, sink)
			if err != nil {
				t.Error(err)
			}
			attached <- sub
		}()
		<-inSnapshot
		// The pump has the chunk once the write returns, and waits for the
		// lock the attach holds.
		if _, err := p.outW.Write([]byte("raced words\r\n")); err != nil {
			t.Fatal(err)
		}
		close(release)
		sub := <-attached
		if sub == nil {
			return
		}
		defer s.Detach(sub)
		select {
		case <-w.pumped:
		case <-time.After(10 * time.Second):
			t.Fatal("the pump never handed the chunk on")
		}
		judgeOnce(t, s, sub, sink, "raced words\r\n", "")
	})
}

// judgeOnce waits for the asker to have been handed live, and judges its
// picture against the model's, and that never is not among its output.
func judgeOnce(t *testing.T, s *Local, sub *Subscription, sink *chanSink, live, never string) {
	t.Helper()
	var frames []proto.Frame
	if !waitFor(10*time.Second, func() bool {
		if !sub.drained() {
			return false
		}
		frames = framesOf(t, sink)
		for _, f := range frames {
			if f.Type == proto.TypeOutput && string(f.Payload) == live {
				return true
			}
		}
		return false
	}) {
		t.Fatal("the asker never had the live chunk")
	}
	for _, f := range frames {
		if never != "" && f.Type == proto.TypeOutput && string(f.Payload) == never {
			t.Fatalf("%q, in the state, came live too", never)
		}
	}
	want, _, _ := modelOf(s)
	if got := picture(t, frames); !bytes.Equal(got, want) {
		t.Fatalf("the asker's terminal differs from the model:\n got  %.400q\n want %.400q", got, want)
	}
}

// At most MaxViewers + attachesOverViewers attaches wait for the model's
// lock: the next is refused at once, as for no room, with no snapshot taken
// and no wait for the lock.
func TestAttachesInFlight(t *testing.T) {
	s, _ := newModelSession(t, Options{MaxViewers: 2})
	ownBudgets(s)
	var snapshots atomic.Int32
	hook := func(call string) {
		if call == "snapshot" {
			snapshots.Add(1)
		}
	}
	s.beforeModel.Store(&hook)
	waiting := make(chan struct{}, 16)
	seam := func(time.Duration) <-chan time.Time {
		waiting <- struct{}{}
		return nil
	}
	s.vtWaitAfter.Store(&seam)
	s.lockVT()
	n := 2 + attachesOverViewers
	results := make(chan error, n)
	for range n {
		go func() {
			sub, err := s.AttachWith(AttachOptions{Role: RoleView, Name: "Bo", State: askFor(100)}, newChanSink(false))
			if err == nil {
				t.Cleanup(func() { s.Detach(sub) })
			}
			results <- err
		}()
	}
	for range n {
		<-waiting
	}
	if _, err := s.AttachWith(AttachOptions{Role: RoleView, Name: "Cy", State: askFor(100)}, newChanSink(false)); !errors.Is(err, ErrTooManyViewers) {
		t.Fatalf("the attach past the bound: %v", err)
	}
	if len(waiting) != 0 || snapshots.Load() != 0 {
		t.Fatalf("the refused attach waited (%d) or took a snapshot (%d)", len(waiting), snapshots.Load())
	}
	s.unlockVT()
	in := 0
	for range n {
		if err := <-results; err == nil {
			in++
		} else if !errors.Is(err, ErrTooManyViewers) {
			t.Fatal(err)
		}
	}
	if in != 2 {
		t.Fatalf("%d attached, want the 2 the limit lets in", in)
	}
	if !waitFor(10*time.Second, func() bool { return budgetsWhole(s) }) {
		t.Fatal("the budgets were not given back")
	}
}

// A window that does not ask has its writer started where it was started
// before the model, as its subscription is made: it is written its welcome
// while its attach still holds the session's lock, so a raw replay past the
// queue's high-water mark is drained as it is queued.
func TestRawWriterStartsAsToday(t *testing.T) {
	s, _ := newModelSession(t, Options{})
	sink := newChanSink(false)
	written := false
	readySent = func() {
		written = waitFor(10*time.Second, func() bool { return sink.count() > 0 })
	}
	t.Cleanup(func() { readySent = nil })
	sub, err := s.AttachWith(AttachOptions{Role: RoleView, Name: "Bo"}, sink)
	readySent = nil
	if err != nil {
		t.Fatal(err)
	}
	defer s.Detach(sub)
	if !written {
		t.Fatal("the writer of a window that did not ask was not running inside its attach")
	}
}

// The state is given back before the window's sink is closed: the sink's
// Close finds the budgets whole.
func TestReplayReleasedBeforeSinkClose(t *testing.T) {
	s, p := newModelSession(t, Options{})
	ownBudgets(s)
	w := newPumpedWriter(t, s, p)
	printHistory(w, 200)
	sink := newStepSink(t)
	var whole atomic.Bool
	sink.closing = func() { whole.Store(budgetsWhole(s)) }
	sub, err := s.AttachWith(AttachOptions{Role: RoleView, Name: "Bo", State: askFor(5000)}, sink)
	if err != nil {
		t.Fatal(err)
	}
	if stateWelcome(t, sink.take(t)).Replay != proto.ReplayState {
		t.Fatal("no state")
	}
	if budgetsWhole(s) {
		t.Fatal("a state being written holds nothing of the budgets")
	}
	sub.closeWith(ErrSlowConsumer)
	sink.let()
	if r := sink.reason(t); !errors.Is(r, ErrSlowConsumer) {
		t.Fatalf("closed for %v", r)
	}
	if !whole.Load() {
		t.Fatal("the sink was closed before the state was given back")
	}
}

// A state is taken only when the screens and what restores the modes fit
// the state's bytes: a window that asks of a terminal whose screen is past
// that is sent the raw replay, and nothing is held.
func TestStateOnlyWhenTheScreenFits(t *testing.T) {
	s, p := newModelSession(t, Options{})
	ownBudgets(s)
	w := newPumpedWriter(t, s, p)
	big, err := s.AttachWith(AttachOptions{Role: RoleControl, Name: "Ada", Cols: 500, Rows: 300}, newChanSink(false))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Detach(big)
	var c strings.Builder
	for i := range 500 * 300 {
		fmt.Fprintf(&c, "\x1b[38;2;%d;%d;%dm\x1b[48;5;%dm%c", i%251, i%241, i%239, i%256, 'a'+i%26)
		if c.Len() > proto.MaxOutput-64 {
			w.write(c.String())
			c.Reset()
		}
	}
	w.write(c.String())
	s.lockVT()
	bound := s.vt.ScreenBound()
	s.unlockVT()
	if bound <= stateBytes {
		t.Fatalf("the screen's bound is %d, not past %d", bound, stateBytes)
	}
	sink := newChanSink(false)
	sub, err := s.AttachWith(AttachOptions{Role: RoleView, Name: "Bo", State: askFor(5000)}, sink)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Detach(sub)
	sink.waitFrames(t, 1)
	if r := stateWelcome(t, framesOf(t, sink)[0]).Replay; r != proto.ReplayRaw {
		t.Fatalf("the welcome says %q", r)
	}
	if !budgetsWhole(s) {
		t.Fatal("a raw replay holds of the budgets")
	}
}

// A replay cut between two frames (the window dropped as a slow consumer)
// writes nothing more, and gives its state back before the sink's close.
func TestReplayCutBetweenFrames(t *testing.T) {
	s, p := newModelSession(t, Options{})
	ownBudgets(s)
	w := newPumpedWriter(t, s, p)
	printHistory(w, 600)
	sink := newStepSink(t)
	sub, err := s.AttachWith(AttachOptions{Role: RoleView, Name: "Bo", State: askFor(5000)}, sink)
	if err != nil {
		t.Fatal(err)
	}
	sink.take(t)
	sink.let()
	if f := sink.take(t); f.Type != proto.TypeScrollback {
		t.Fatalf("the first state frame is %d", f.Type)
	}
	sub.closeWith(ErrSlowConsumer)
	sink.let()
	if r := sink.reason(t); !errors.Is(r, ErrSlowConsumer) {
		t.Fatalf("closed for %v", r)
	}
	select {
	case f := <-sink.frames:
		t.Fatalf("a frame after the cut: %q", f)
	default:
	}
	if !budgetsWhole(s) {
		t.Fatal("the cut replay held on to its state")
	}
}

// A window the session's end closed (ErrSessionEnded) while its state was
// being written is written the whole of it, then what it is owed.
func TestReplayGoesOnAtTheEnd(t *testing.T) {
	s, p := newModelSession(t, Options{})
	ownBudgets(s)
	w := newPumpedWriter(t, s, p)
	printHistory(w, 600)
	sink := newStepSink(t)
	sub, err := s.AttachWith(AttachOptions{Role: RoleView, LinkID: "L", Name: "Bo", State: askFor(5000)}, sink)
	if err != nil {
		t.Fatal(err)
	}
	sink.take(t)
	sink.let()
	sink.take(t)
	sub.closeWith(ErrSessionEnded)
	sink.let()
	states, ready := 1, false
	for !ready {
		f := sink.take(t)
		switch {
		case f.Type == proto.TypeScrollback:
			states++
		case ctlType(f) == proto.CtlReady:
			ready = true
		}
		sink.let()
	}
	if states < 3 {
		t.Fatalf("%d state frames", states)
	}
	go func() {
		for {
			select {
			case <-sink.frames:
				sink.next <- struct{}{}
			case <-sink.stop:
				return
			}
		}
	}()
	if r := sink.reason(t); !errors.Is(r, ErrSessionEnded) {
		t.Fatalf("closed for %v", r)
	}
	if !budgetsWhole(s) {
		t.Fatal("the state was not given back")
	}
}

// A panic in the state's writer closes the window (ErrReplayFailed), gives
// the state back, is logged once, and drops the model at its next hold.
func TestReplayPanicReleases(t *testing.T) {
	logs := &logRecords{}
	s, p := newModelSession(t, Options{Log: slog.New(logs)})
	ownBudgets(s)
	w := newPumpedWriter(t, s, p)
	printHistory(w, 50)
	hook := func() { panic("a word of the panic, zebra") }
	s.beforeSerialize.Store(&hook)
	sink := newStepSink(t)
	if _, err := s.AttachWith(AttachOptions{Role: RoleView, Name: "Bo", State: askFor(5000)}, sink); err != nil {
		t.Fatal(err)
	}
	sink.take(t)
	sink.let()
	if r := sink.reason(t); !errors.Is(r, ErrReplayFailed) {
		t.Fatalf("closed for %v", r)
	}
	if !budgetsWhole(s) {
		t.Fatal("the state was not given back")
	}
	if state, _, _ := modelOf(s); state != nil {
		t.Fatal("the model whose snapshot's writer panicked was kept")
	}
	errs := logs.errors()
	if len(errs) != 1 || !strings.Contains(errs[0], "call=serialize") || strings.Contains(errs[0], "zebra") {
		t.Fatalf("logged %q", errs)
	}
	s.beforeSerialize.Store(nil)
	sink2 := newChanSink(false)
	sub, err := s.AttachWith(AttachOptions{Role: RoleView, Name: "Cy", State: askFor(5000)}, sink2)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Detach(sub)
	sink2.waitFrames(t, 1)
	if r := stateWelcome(t, framesOf(t, sink2)[0]).Replay; r != proto.ReplayRaw {
		t.Fatalf("after the drop, the welcome says %q", r)
	}
}

// A replay past its deadline (replayDeadline from its attach, through the
// timer's seam) closes the window as a slow consumer and gives its state
// back.
func TestReplayDeadline(t *testing.T) {
	s, p := newModelSession(t, Options{})
	ownBudgets(s)
	w := newPumpedWriter(t, s, p)
	printHistory(w, 200)
	var deadline func()
	var armed time.Duration
	var stopped atomic.Bool
	seam := func(d time.Duration, f func()) func() bool {
		armed, deadline = d, f
		return func() bool { stopped.Store(true); return true }
	}
	s.replayAfter.Store(&seam)
	sink := newStepSink(t)
	if _, err := s.AttachWith(AttachOptions{Role: RoleView, Name: "Bo", State: askFor(5000)}, sink); err != nil {
		t.Fatal(err)
	}
	sink.take(t)
	if armed != replayDeadline || deadline == nil {
		t.Fatalf("the deadline armed at %v", armed)
	}
	deadline()
	sink.let()
	if r := sink.reason(t); !errors.Is(r, ErrSlowConsumer) {
		t.Fatalf("closed for %v", r)
	}
	if !budgetsWhole(s) || !stopped.Load() {
		t.Fatalf("the state was not given back (whole %v, timer stopped %v)", budgetsWhole(s), stopped.Load())
	}
}

// A state that does not fit the budgets is not taken: the window is sent
// the raw replay, counted as any raw replay is, and the budgets keep what
// they had.
func TestBudgetFullSendsRawCounted(t *testing.T) {
	s, p := newModelSession(t, Options{})
	s.budgets = [2]*stateBudget{newStateBudget(4096), newStateBudget(processStateBudget)}
	w := newPumpedWriter(t, s, p)
	w.write("some words\r\n")
	sink := newChanSink(false)
	sub, err := s.AttachWith(AttachOptions{Role: RoleView, Name: "Bo", State: askFor(5000)}, sink)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Detach(sub)
	if !waitFor(10*time.Second, func() bool { return sub.drained() && sink.count() >= 3 }) {
		t.Fatal("the window was never handed what it was sent")
	}
	frames := framesOf(t, sink)
	if r := stateWelcome(t, frames[0]).Replay; r != proto.ReplayRaw {
		t.Fatalf("the welcome says %q", r)
	}
	if frames[1].Type != proto.TypeScrollback || string(frames[1].Payload) != "some words\r\n" || ctlType(frames[2]) != proto.CtlReady {
		t.Fatalf("after the welcome: %d %q", frames[1].Type, frames[1].Payload)
	}
	if s.budgets[0].left.Load() != 4096 || s.budgets[1].left.Load() != processStateBudget {
		t.Fatal("a raw replay holds of the budgets")
	}
}

// An attach the first look refuses (a session retired or shut, no room)
// takes no snapshot and does not wait for the model's lock.
func TestFirstLookTakesNoSnapshot(t *testing.T) {
	cases := []struct {
		name string
		set  func(s *Local)
		want error
	}{
		{"no room", func(s *Local) {
			sub, err := s.AttachWith(AttachOptions{Role: RoleView, Name: "Ada"}, newChanSink(false))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { s.Detach(sub) })
		}, ErrTooManyViewers},
		{"shut", func(s *Local) { s.CloseAllBy(errors.New("the server stops"), time.Now()) }, nil},
		{"retired", func(s *Local) { s.Retire() }, ErrSessionEnded},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, _ := newModelSession(t, Options{MaxViewers: 1})
			c.set(s)
			var snapshots atomic.Int32
			hook := func(call string) {
				if call == "snapshot" {
					snapshots.Add(1)
				}
			}
			s.beforeModel.Store(&hook)
			var waits atomic.Int32
			seam := func(time.Duration) <-chan time.Time {
				waits.Add(1)
				ch := make(chan time.Time, 1)
				ch <- time.Time{}
				return ch
			}
			s.vtWaitAfter.Store(&seam)
			s.lockVT()
			defer s.unlockVT()
			for range 20 {
				_, err := s.AttachWith(AttachOptions{Role: RoleView, Name: "Bo", State: askFor(5000)}, newChanSink(false))
				if err == nil || c.want != nil && !errors.Is(err, c.want) {
					t.Fatalf("attach: %v, want %v", err, c.want)
				}
			}
			if snapshots.Load() != 0 || waits.Load() != 0 {
				t.Fatalf("%d snapshots, %d waits for the lock", snapshots.Load(), waits.Load())
			}
		})
	}
}

// A session that has ended still attaches a window that asks, with its
// state: its terminal as it last was.
func TestEndedSessionAttachesWithState(t *testing.T) {
	s, p := newModelSession(t, Options{})
	ownBudgets(s)
	w := newPumpedWriter(t, s, p)
	printHistory(w, 80)
	w.write("\x1b[1mthe last words\x1b[0m")
	p.exit()
	if !waitFor(10*time.Second, func() bool { return s.Info().Status.Ended() }) {
		t.Fatal("the session never ended")
	}
	sink := newChanSink(false)
	sub, err := s.AttachWith(AttachOptions{Role: RoleView, Name: "Bo", State: askFor(5000)}, sink)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Detach(sub)
	if !waitFor(10*time.Second, func() bool { return sub.drained() && sink.count() > 2 }) {
		t.Fatal("the window was never handed what it was sent")
	}
	frames := framesOf(t, sink)
	wel := stateWelcome(t, frames[0])
	if wel.Replay != proto.ReplayState || !Status(wel.Status).Ended() {
		t.Fatalf("the welcome says %q, %q", wel.Replay, wel.Status)
	}
	want, _, _ := modelOf(s)
	if got := picture(t, frames); !bytes.Equal(got, want) {
		t.Fatal("the window's terminal differs from the ended session's model")
	}
}

// An attach refused after its Replaces handed the size on applies the size
// the model owes as it lets the model's lock go: the model is never left
// at a size the terminal no longer has.
func TestRefusalAfterHandOverAppliesOwedSize(t *testing.T) {
	s, _ := newModelSession(t, Options{MaxViewers: 2})
	_, subA := attachHeld(t, s, AttachOptions{ID: "va", Role: RoleControl, Name: "Ada", Cols: 100, Rows: 30})
	subC, err := s.AttachWith(AttachOptions{ID: "vc", Role: RoleControl, Name: "Cy", Cols: 70, Rows: 25}, newChanSink(false))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Detach(subC)
	if _, cols, rows := modelOf(s); cols != 100 || rows != 30 {
		t.Fatalf("the model is %dx%d", cols, rows)
	}
	waiting := make(chan struct{}, 1)
	seam := func(time.Duration) <-chan time.Time {
		waiting <- struct{}{}
		return nil
	}
	s.vtWaitAfter.Store(&seam)
	s.lockVT()
	done := make(chan error, 1)
	go func() {
		_, err := s.AttachWith(AttachOptions{ID: "vb", Role: RoleControl, Name: "Bo", Cols: 90, Rows: 20, Replaces: subA}, newChanSink(false))
		done <- err
	}()
	<-waiting
	// Room went while it waited: its section hands the size on, then
	// refuses it.
	s.opts.MaxViewers = 1
	s.unlockVT()
	if err := <-done; !errors.Is(err, ErrTooManyViewers) {
		t.Fatalf("the attach: %v", err)
	}
	s.lockVT()
	cols, rows := s.vt.Size()
	s.unlockVT()
	if cols != 70 || rows != 25 {
		t.Fatalf("the model is %dx%d after the hand-over to a 70x25 window", cols, rows)
	}
}

// A window whose state is still being written is not drained: what waits
// on its viewers' frames (a host's close) waits for its state too.
func TestDrainedWaitsForALiveReplay(t *testing.T) {
	s, p := newModelSession(t, Options{})
	w := newPumpedWriter(t, s, p)
	printHistory(w, 100)
	sink := newStepSink(t)
	sub, err := s.AttachWith(AttachOptions{Role: RoleView, Name: "Bo", State: askFor(5000)}, sink)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Detach(sub)
	sink.take(t)
	if sub.drained() || s.Drained() {
		t.Fatal("drained while the state is being written")
	}
	sink.let()
	for {
		f := sink.take(t)
		if f.Type != proto.TypeScrollback {
			if sub.drained() {
				t.Fatal("drained with a frame being written")
			}
			sink.let()
			break
		}
		if sub.drained() || s.Drained() {
			t.Fatal("drained while the state is being written")
		}
		sink.let()
	}
	go func() {
		for {
			select {
			case <-sink.frames:
				sink.next <- struct{}{}
			case <-sink.stop:
				return
			}
		}
	}()
	if !waitFor(10*time.Second, s.Drained) {
		t.Fatal("never drained once the state was written")
	}
}

// What follows the welcome, to a client that asked: the state where the
// session keeps a usable model and runs in its terminal; the raw replay for
// an ask the session cannot take, a session with no model (a side shell),
// or a model dropped; nothing for a quiet connection or a chat. A client
// that did not ask is told nothing.
func TestWhatFollowsTheWelcome(t *testing.T) {
	replayOf := func(t *testing.T, s *Local, o AttachOptions) (string, bool) {
		t.Helper()
		sink := newChanSink(false)
		sub, err := s.AttachWith(o, sink)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Detach(sub) })
		sink.waitFrames(t, 1)
		f, _ := proto.Decode(sink.frame(0))
		var m map[string]any
		_ = json.Unmarshal(f.Payload, &m)
		r, ok := m["replay"].(string)
		return r, ok
	}
	model := func(t *testing.T) *Local {
		s, p := newModelSession(t, Options{})
		newPumpedWriter(t, s, p).write("words\r\n")
		return s
	}
	tooMany := 5001
	cases := []struct {
		name string
		s    func(t *testing.T) *Local
		o    AttachOptions
		want string
	}{
		{"asks", model, AttachOptions{State: askFor(5000)}, proto.ReplayState},
		{"asks for no history", model, AttachOptions{State: askFor(0)}, proto.ReplayState},
		{"does not ask", model, AttachOptions{}, ""},
		{"too many lines", model, AttachOptions{State: &proto.StateAsk{Format: proto.StateFormat, Lines: &tooMany}}, proto.ReplayRaw},
		{"no lines", model, AttachOptions{State: &proto.StateAsk{Format: proto.StateFormat}}, proto.ReplayRaw},
		{"another format", model, AttachOptions{State: &proto.StateAsk{Format: "xterm-5.5.0", Lines: &tooMany}}, proto.ReplayRaw},
		{"quiet", model, AttachOptions{State: askFor(5000), ChatOnly: true}, proto.ReplayNone},
		{"no model", func(t *testing.T) *Local { s, _ := newLocalWith(t, Options{}); return s }, AttachOptions{State: askFor(5000)}, proto.ReplayRaw},
		{"a model dropped", func(t *testing.T) *Local {
			s := model(t)
			s.lockVT()
			s.vt = nil
			s.unlockVT()
			return s
		}, AttachOptions{State: askFor(5000)}, proto.ReplayRaw},
		{"a chat", func(t *testing.T) *Local {
			p := newFakeProc()
			s := NewLocal(Info{ID: "sess", Kind: KindServer, Cwd: realDir(t, t.TempDir()), Cols: 80, Rows: 24,
				AgentSession: &AgentSession{ID: "conv-1", Resumable: true}}, p, Options{Model: true})
			t.Cleanup(func() {
				_ = s.Stop(t.Context())
				p.exit()
			})
			s.SetAttention(AttentionDone, "a turn of its own", SourceAPI)
			ts := &terminals{}
			ts.cleanup(t)
			toChat(t, s, sessiontest.NewFakeProtocol(), ts)
			return s
		}, AttachOptions{State: askFor(5000)}, proto.ReplayNone},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := c.s(t)
			c.o.Role, c.o.Name = RoleView, "Bo"
			got, said := replayOf(t, s, c.o)
			if got != c.want || said != (c.want != "") {
				t.Fatalf("replay %q (said %v), want %q", got, said, c.want)
			}
		})
	}
}

// BenchmarkAnAskingAttachHoldsTheModel is how long an attach that asks for
// the state holds the model's lock (the costs, the snapshot and the attach's
// section, which the whole attach bounds), at two sizes with a full history
// of styled lines: what a chunk of output waits for behind it at most.
func BenchmarkAnAskingAttachHoldsTheModel(b *testing.B) {
	for _, size := range [][2]uint16{{200, 50}, {500, 500}} {
		b.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(b *testing.B) {
			p := newFakeProc()
			s := NewLocal(Info{ID: "bench", Cwd: b.TempDir(), Cols: size[0], Rows: size[1]}, p, Options{Model: true})
			defer p.exit()
			pumped := make(chan struct{}, 1)
			hook := func([]byte) { pumped <- struct{}{} }
			s.afterBroadcast.Store(&hook)
			var c strings.Builder
			for i := range modelLines + int(size[1]) {
				fmt.Fprintf(&c, "\x1b[3%d;1mline %d\x1b[0m of the history, \x1b[4msome words\x1b[24m and more words\r\n", i%8, i)
				if c.Len() > proto.MaxOutput-200 {
					p.outW.Write([]byte(c.String()))
					<-pumped
					c.Reset()
				}
			}
			var held time.Duration
			lines := 5000
			b.ResetTimer()
			for range b.N {
				start := time.Now()
				sub, err := s.AttachWith(AttachOptions{Role: RoleView, Name: "Bo", State: &proto.StateAsk{Format: proto.StateFormat, Lines: &lines}}, discardSink{})
				held += time.Since(start)
				if err != nil {
					b.Fatal(err)
				}
				b.StopTimer()
				s.Detach(sub)
				waitFor(10*time.Second, func() bool { return s.Viewers() == 0 })
				b.StartTimer()
			}
			b.ReportMetric(float64(held.Microseconds())/float64(b.N), "us/attach")
		})
	}
}

// A replay that has ended holds nothing of the model it was taken from:
// windows that asked are written the state and stay; the terminal is started
// again after a chat (its model renewed); after a collection the model they
// were written from is gone (a weak pointer to it reads nil).
func TestAnEndedReplayHoldsNothingOfItsModel(t *testing.T) {
	p := newFakeProc()
	s := NewLocal(Info{ID: "sess", Kind: KindServer, Cwd: realDir(t, t.TempDir()), Cols: 80, Rows: 24,
		AgentSession: &AgentSession{ID: "conv-1", Resumable: true}}, p, Options{ScrollbackBytes: 4096, Model: true})
	t.Cleanup(func() {
		_ = s.Stop(context.Background())
		p.exit()
	})
	ownBudgets(s)
	s.SetAttention(AttentionDone, "a turn of its own", SourceAPI)
	w := newPumpedWriter(t, s, p)
	printHistory(w, 100)
	s.afterBroadcast.Store(nil)
	for i := range 3 {
		sink := newChanSink(false)
		sub, err := s.AttachWith(AttachOptions{Role: RoleView, Name: fmt.Sprintf("Bo %d", i), State: askFor(5000)}, sink)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Detach(sub)
		if !waitFor(10*time.Second, func() bool { return sub.drained() && sink.count() > 0 }) {
			t.Fatal("the window was never handed its state")
		}
		if stateWelcome(t, framesOf(t, sink)[0]).Replay != proto.ReplayState {
			t.Fatal("no state")
		}
	}
	if !budgetsWhole(s) {
		t.Fatal("the budgets were not given back")
	}
	s.lockVT()
	old := weak.Make(s.vt)
	s.unlockVT()
	ts := &terminals{}
	ts.cleanup(t)
	toChat(t, s, sessiontest.NewFakeProtocol(), ts)
	if _, err := s.SwapWay(WayTerminal, MoveStarts{Terminal: ts.start, Gone: GroupGone}); err != nil {
		t.Fatal(err)
	}
	settled(t, s)
	s.lockVT()
	renewed := s.vt != nil && s.vt != old.Value()
	s.unlockVT()
	if !renewed {
		t.Fatal("the model was not renewed")
	}
	runtime.GC()
	runtime.GC()
	if old.Value() != nil {
		t.Fatal("the model the windows were written from is still held after a renewal and a collection")
	}
}
