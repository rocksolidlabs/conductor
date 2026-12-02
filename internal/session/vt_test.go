package session

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/proto"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
	"github.com/rocksolidlabs/conductor/internal/xterm"
)

// pumpedWriter writes chunks into a fake process and waits for the pump to
// have handed each to the viewers (the model has it then: it takes a chunk
// before the viewers do).
type pumpedWriter struct {
	t      *testing.T
	p      *fakeProc
	pumped chan []byte
}

func newPumpedWriter(t *testing.T, s *Local, p *fakeProc) *pumpedWriter {
	w := &pumpedWriter{t: t, p: p, pumped: make(chan []byte, 64)}
	hook := func(chunk []byte) { w.pumped <- chunk }
	s.afterBroadcast.Store(&hook)
	return w
}

// write writes chunk, at most proto.MaxOutput bytes: the pump reads it whole.
func (w *pumpedWriter) write(chunk string) {
	w.t.Helper()
	if _, err := w.p.outW.Write([]byte(chunk)); err != nil {
		w.t.Fatal(err)
	}
	select {
	case got := <-w.pumped:
		if string(got) != chunk {
			w.t.Fatalf("the pump read %q of a write of %q", got, chunk)
		}
	case <-time.After(10 * time.Second):
		w.t.Fatal("the pump never handed the chunk on")
	}
}

// modelOf answers the session's model as written for a fresh terminal, and
// its size; nil when it has none.
func modelOf(s *Local) (state []byte, cols, rows int) {
	s.lockVT()
	vt := s.vt
	var snap *xterm.Snapshot
	if vt != nil {
		snap = vt.Snapshot()
		cols, rows = vt.Size()
	}
	s.unlockVT()
	if snap == nil {
		return nil, 0, 0
	}
	return snap.Serialize(xterm.MaxStateBytes, modelLines).Bytes, cols, rows
}

func newModelSession(t *testing.T, opts Options) (*Local, *fakeProc) {
	t.Helper()
	opts.Model = true
	return newLocalWith(t, opts)
}

// The model takes every chunk the viewers take, and every size the terminal
// is given (an attach that sizes it, a resize, a leave that hands the size
// on), at the point of the stream where the viewers take theirs: it holds
// what a terminal fed the same holds.
func TestTheModelFollowsTheStreamAndItsSizes(t *testing.T) {
	s, p := newModelSession(t, Options{})
	w := newPumpedWriter(t, s, p)
	ref := xterm.New(xterm.Options{Cols: 80, Rows: 24, Scrollback: modelLines})
	out := func(chunk string) {
		t.Helper()
		w.write(chunk)
		ref.Write([]byte(chunk))
	}
	for i := range 40 {
		out(fmt.Sprintf("\x1b[3%dma line of words %d\x1b[0m that runs on past the edge of a narrow window\r\n", i%8, i))
	}
	a := newChanSink(false)
	subA, err := s.AttachWith(AttachOptions{ID: "va", Role: RoleControl, Name: "Ada", Cols: 100, Rows: 30}, a)
	if err != nil {
		t.Fatal(err)
	}
	ref.Resize(100, 30)
	out("\x1b[1mafter the first window\x1b[0m\r\n")
	if err := s.ResizeWith(subA, 60, 20, false); err != nil {
		t.Fatal(err)
	}
	ref.Resize(60, 20)
	out("\x1b[?1049h\x1b[Hon the other screen")
	b := newChanSink(false)
	subB, err := s.AttachWith(AttachOptions{ID: "vb", Role: RoleControl, Name: "Bo", Cols: 70, Rows: 25}, b)
	if err != nil {
		t.Fatal(err)
	}
	s.Detach(subA)
	ref.Resize(70, 25)
	out("\x1b[?1049l\x1b[32mback\x1b[0m\r\n")
	defer s.Detach(subB)
	got, cols, rows := modelOf(s)
	if cols != 70 || rows != 25 {
		t.Fatalf("the model is %dx%d, the terminal 70x25", cols, rows)
	}
	want := ref.Snapshot().Serialize(xterm.MaxStateBytes, modelLines).Bytes
	if !bytes.Equal(got, want) {
		t.Fatalf("the model differs from a terminal fed the same:\n got  %q\n want %q", got, want)
	}
}

// Every path that sizes the terminal takes the model's lock, and the size it
// owes is applied as the lock is let go: an attach that does not ask for a
// state but sizes the terminal, a resize, a leave that hands the size on.
func TestEverySizingPathAppliesTheOwedSize(t *testing.T) {
	s, _ := newModelSession(t, Options{})
	var mu sync.Mutex
	var calls []string
	hook := func(call string) {
		mu.Lock()
		calls = append(calls, call)
		mu.Unlock()
	}
	s.beforeModel.Store(&hook)
	resized := func(what string, cols, rows int) {
		t.Helper()
		mu.Lock()
		got := slices0(calls)
		calls = nil
		mu.Unlock()
		if len(got) != 1 || got[0] != "resize" {
			t.Fatalf("%s: the model's calls %v, want one resize", what, got)
		}
		if _, c, r := modelOf(s); c != cols || r != rows {
			t.Fatalf("%s: the model is %dx%d, want %dx%d", what, c, r, cols, rows)
		}
		if info := s.Info(); int(info.Cols) != cols || int(info.Rows) != rows {
			t.Fatalf("%s: the session is %dx%d", what, info.Cols, info.Rows)
		}
	}
	subA, err := s.AttachWith(AttachOptions{ID: "va", Role: RoleControl, Name: "Ada", Cols: 100, Rows: 30}, newChanSink(false))
	if err != nil {
		t.Fatal(err)
	}
	resized("an attach that sizes", 100, 30)
	if err := s.ResizeWith(subA, 90, 20, false); err != nil {
		t.Fatal(err)
	}
	resized("a resize", 90, 20)
	subB, err := s.AttachWith(AttachOptions{ID: "vb", Role: RoleControl, Name: "Bo", Cols: 70, Rows: 25}, newChanSink(false))
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if len(calls) != 0 {
		t.Fatalf("an attach that sized nothing called the model: %v", calls)
	}
	mu.Unlock()
	s.Detach(subA)
	resized("a leave that hands the size on", 70, 25)
	s.Detach(subB)
}

func slices0(s []string) []string { return append([]string(nil), s...) }

// An attach waits for the model's lock at most attachVTWait, and past it is
// refused as for no room; one whose wait the lock's release ends attaches.
func TestAnAttachWaitsForTheModelsLockWithinItsBound(t *testing.T) {
	s, _ := newModelSession(t, Options{})
	waiting := make(chan time.Duration, 1)
	fire := make(chan time.Time)
	seam := func(d time.Duration) <-chan time.Time {
		waiting <- d
		return fire
	}
	s.vtWaitAfter.Store(&seam)
	attach := func() <-chan error {
		done := make(chan error, 1)
		go func() {
			sub, err := s.AttachWith(AttachOptions{Role: RoleView, Name: "Bo"}, newChanSink(false))
			if err == nil {
				s.Detach(sub)
			}
			done <- err
		}()
		return done
	}
	s.lockVT()
	done := attach()
	if d := <-waiting; d != attachVTWait {
		t.Fatalf("the wait is bounded at %v, want %v", d, attachVTWait)
	}
	fire <- time.Time{}
	if err := <-done; err != ErrTooManyViewers {
		t.Fatalf("an attach past its wait: %v, want ErrTooManyViewers", err)
	}
	done = attach()
	<-waiting
	s.unlockVT()
	if err := <-done; err != nil {
		t.Fatalf("an attach the lock's release let in: %v", err)
	}
}

// logRecords is a slog handler that keeps every record as text.
type logRecords struct {
	mu   sync.Mutex
	recs []string
}

func (l *logRecords) Enabled(context.Context, slog.Level) bool { return true }
func (l *logRecords) Handle(_ context.Context, r slog.Record) error {
	var b strings.Builder
	b.WriteString(r.Level.String() + " " + r.Message)
	r.Attrs(func(a slog.Attr) bool {
		b.WriteString(" " + a.Key + "=" + a.Value.String())
		return true
	})
	l.mu.Lock()
	l.recs = append(l.recs, b.String())
	l.mu.Unlock()
	return nil
}
func (l *logRecords) WithAttrs([]slog.Attr) slog.Handler { return l }
func (l *logRecords) WithGroup(string) slog.Handler      { return l }

func (l *logRecords) errors() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []string
	for _, r := range l.recs {
		if strings.HasPrefix(r, "ERROR") {
			out = append(out, r)
		}
	}
	return out
}

// A panic in the model is contained where the session calls it: the chunk
// it was writing and the next reach the viewer, the model is dropped (a
// window that asks is sent the raw replay), and it is logged once, with
// none of the output's bytes and none of the panic's own words.
func TestAPanicInTheModelDropsItAndTheOutputGoesOn(t *testing.T) {
	logs := &logRecords{}
	s, p := newModelSession(t, Options{Log: slog.New(logs)})
	w := newPumpedWriter(t, s, p)
	sink := newChanSink(false)
	sub, err := s.AttachWith(AttachOptions{Role: RoleView, Name: "Bo"}, sink)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Detach(sub)
	var once sync.Once
	hook := func(call string) {
		if call == "write" {
			once.Do(func() { panic("a word of the panic, zebra") })
		}
	}
	s.beforeModel.Store(&hook)
	w.write("first words, walrus\r\n")
	w.write("second words\r\n")
	var outs []string
	if !waitFor(10*time.Second, func() bool {
		outs = outs[:0]
		for i := range sink.count() {
			if f, _ := proto.Decode(sink.frame(i)); f.Type == proto.TypeOutput {
				outs = append(outs, string(f.Payload))
			}
		}
		return len(outs) == 2
	}) {
		t.Fatalf("the viewer has %q", outs)
	}
	if outs[0] != "first words, walrus\r\n" || outs[1] != "second words\r\n" {
		t.Fatalf("the viewer has %q", outs)
	}
	if state, _, _ := modelOf(s); state != nil {
		t.Fatal("the model that panicked was kept")
	}
	errs := logs.errors()
	if len(errs) != 1 || !strings.Contains(errs[0], "call=write") || !strings.Contains(errs[0], "panic=string") {
		t.Fatalf("logged %q, want one error naming the call and the panic's kind", errs)
	}
	if strings.Contains(errs[0], "walrus") || strings.Contains(errs[0], "zebra") {
		t.Fatalf("the log holds the output's or the panic's words: %q", errs[0])
	}
}

// The way message of a terminal started again after a chat reaches every
// viewer before anything the new terminal printed: the session sends it in
// the hold that renews the model, before the new terminal's pump runs.
// That way message still says the move is under way. The move's own
// notice is held until the new terminal's first output has gone out, so
// the way message at the move's end, without moving, comes after it.
func TestWayFrameBeforeTheNewPumpsOutput(t *testing.T) {
	p := newFakeProc()
	s := NewLocal(Info{ID: "sess", Kind: KindServer, Cwd: realDir(t, t.TempDir()), Cols: 80, Rows: 24,
		AgentSession: &AgentSession{ID: "conv-1", Resumable: true}}, p, Options{ScrollbackBytes: 4096, Model: true})
	t.Cleanup(func() {
		_ = s.Stop(context.Background())
		p.exit()
	})
	s.SetAttention(AttentionDone, "a turn of its own", SourceAPI)
	ts := &terminals{}
	ts.cleanup(t)
	f := sessiontest.NewFakeProtocol()
	toChat(t, s, f, ts)
	sink := newChanSink(false)
	sub, err := s.AttachWith(AttachOptions{Role: RoleView, Name: "Bo"}, sink)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Detach(sub)
	const fresh = "the new terminal's first words\r\n"
	printed := make(chan struct{})
	var printedOnce sync.Once
	broadcast := func(chunk []byte) {
		if string(chunk) == fresh {
			printedOnce.Do(func() { close(printed) })
		}
	}
	s.afterBroadcast.Store(&broadcast)
	held := func(event string) {
		if event == "moved" {
			select {
			case <-printed:
			case <-time.After(30 * time.Second):
			}
		}
	}
	s.afterApply.Store(&held)
	start := func(ctx context.Context, conv string, c, r uint16) (Process, error) {
		proc, err := ts.start(ctx, conv, c, r)
		if err == nil {
			go proc.(*fakeProc).outW.Write([]byte(fresh))
		}
		return proc, err
	}
	if _, err := s.SwapWay(WayTerminal, MoveStarts{Terminal: start, Gone: GroupGone}); err != nil {
		t.Fatal(err)
	}
	settled(t, s)
	wayAt, outAt := -1, -1
	if !waitFor(10*time.Second, func() bool {
		wayAt, outAt = -1, -1
		for i := range sink.count() {
			f, _ := proto.Decode(sink.frame(i))
			switch {
			case f.Type == proto.TypeOutput && string(f.Payload) == fresh && outAt < 0:
				outAt = i
			case f.Type == proto.TypeControl && wayAt < 0 && bytes.Contains(f.Payload, []byte(`"t":"way"`)) && bytes.Contains(f.Payload, []byte(`"way":"terminal"`)):
				wayAt = i
			}
		}
		return wayAt >= 0 && outAt >= 0
	}) {
		t.Fatalf("the viewer has no way message (%d) or no output (%d)", wayAt, outAt)
	}
	if wayAt > outAt {
		t.Fatalf("the way message (frame %d) came after the new terminal's output (frame %d)", wayAt, outAt)
	}
	// That way message is the move's, still under way: a window sends no
	// size and no keys on it. The move's end is told after the output, by
	// a way message without moving.
	if f, _ := proto.Decode(sink.frame(wayAt)); !bytes.Contains(f.Payload, []byte(`"moving":true`)) {
		t.Fatalf("the way message before the output does not say the move is under way: %s", f.Payload)
	}
	if !waitFor(10*time.Second, func() bool {
		for i := outAt + 1; i < sink.count(); i++ {
			f, _ := proto.Decode(sink.frame(i))
			if f.Type == proto.TypeControl && bytes.Contains(f.Payload, []byte(`"t":"way"`)) && bytes.Contains(f.Payload, []byte(`"way":"terminal"`)) && !bytes.Contains(f.Payload, []byte(`"moving"`)) {
				return true
			}
		}
		return false
	}) {
		t.Fatal("no way message without moving told the move over after the new terminal's output")
	}
	if _, cols, rows := modelOf(s); cols != 80 || rows != 24 {
		t.Fatalf("the new model is %dx%d", cols, rows)
	}
}

// Every call of the session's into the model is contained, each where it
// is made: a panic in a resize, in the costs an asking attach reads, or in
// its snapshot drops the model, and what made the call goes on as it would
// without one (the terminal resized, the window attached with the raw
// replay).
func TestEveryCallIntoTheModelIsContained(t *testing.T) {
	for _, call := range []string{"resize", "cost", "snapshot"} {
		t.Run(call, func(t *testing.T) {
			logs := &logRecords{}
			s, p := newModelSession(t, Options{Log: slog.New(logs)})
			newPumpedWriter(t, s, p).write("words\r\n")
			var once sync.Once
			hook := func(c string) {
				if c == call {
					once.Do(func() { panic("a word of the panic") })
				}
			}
			s.beforeModel.Store(&hook)
			owner, err := s.AttachWith(AttachOptions{ID: "va", Role: RoleControl, Name: "Ada", Cols: 80, Rows: 24}, newChanSink(false))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Detach(owner)
			if err := s.ResizeWith(owner, 100, 30, false); err != nil {
				t.Fatalf("a resize: %v", err)
			}
			if info := s.Info(); info.Cols != 100 || info.Rows != 30 {
				t.Fatalf("the terminal is %dx%d", info.Cols, info.Rows)
			}
			lines := 5000
			sink := newChanSink(false)
			sub, err := s.AttachWith(AttachOptions{Role: RoleView, Name: "Bo", State: &proto.StateAsk{Format: proto.StateFormat, Lines: &lines}}, sink)
			if err != nil {
				t.Fatalf("an asking attach: %v", err)
			}
			defer s.Detach(sub)
			sink.waitFrames(t, 2)
			var w proto.Welcome
			f, _ := proto.Decode(sink.frame(0))
			_ = json.Unmarshal(f.Payload, &w)
			if w.Replay != proto.ReplayRaw {
				t.Fatalf("after the model's panic in %s, the welcome says %q", call, w.Replay)
			}
			if f, _ := proto.Decode(sink.frame(1)); f.Type != proto.TypeScrollback || string(f.Payload) != "words\r\n" {
				t.Fatalf("the raw replay %q", f.Payload)
			}
			if errs := logs.errors(); len(errs) != 1 || !strings.Contains(errs[0], "call="+call) {
				t.Fatalf("logged %q", errs)
			}
		})
	}
}
