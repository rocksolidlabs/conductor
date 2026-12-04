package api

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/ext"
	"github.com/rocksolidlabs/conductor/ext/local"
	"github.com/rocksolidlabs/conductor/internal/config"
	"github.com/rocksolidlabs/conductor/internal/dispatch"
	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// termEnv is a server with a sync store, so with the copied-output check,
// whose sessions' rings hold scrollback bytes, and whose settle loops tick
// an hour apart. Each settle pass makes the sessions' due copies first
// (settleCopies): a pass of Dispatch's settle loop on its own two-second
// round, run between a test's resize and its read of the copy due, made
// the copy the test then read as never due
// (TestAGrownHistoryIsCopiedByOneWaitingCheck), and one run before a
// waiting check's first round takes the round the test watches. The loops
// still run when a write leaves a verdict pending (rowsWake, pokeSettle);
// a test that needs a settle otherwise runs it (settlePending,
// settleDecisionParts).
func termEnv(t *testing.T, scrollback int, opts ...Option) *testEnv {
	t.Helper()
	f := newFakeSync()
	providers := local.Fill(ext.Providers{Continuity: f, All: []ext.Entry{{Kind: ext.KindSync, Name: f.Name(), Value: f}}})
	return newTestEnvAgents(t, func(c *config.Config) {
		c.DataDir = syncDataDir(t)
		c.ScrollbackBytes = scrollback
	}, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, append([]Option{WithExtensions(providers), withSettleTick(time.Hour)}, opts...)...)
}

// fedSession is a session on a fake process of cols x rows, made with the
// options the server registers a session with, its output arriving as a
// registered session's does, and registered.
type fedSession struct {
	t    *testing.T
	l    *session.Local
	proc *sessiontest.FakeProc
}

func newFedTermSession(t *testing.T, e *testEnv, name string, cols, rows uint16) *fedSession {
	t.Helper()
	id := sessionHex(name)
	proc := sessiontest.NewFakeProc()
	opts := e.srv.registeredOptions(session.Options{ScrollbackBytes: e.srv.cfg.ScrollbackBytes, OnOutput: e.srv.outputArrived,
		Log: slog.New(slog.DiscardHandler)})
	l := session.NewLocal(session.Info{ID: id, Name: name, Cwd: e.root, Cols: cols, Rows: rows, Status: session.StatusRunning}, proc, opts)
	if err := e.srv.registry.Add(l); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { proc.End(0) })
	return &fedSession{t: t, l: l, proc: proc}
}

// print writes s as the program's output and returns once the session has
// taken it whole (the model, its feeder, the ring and the viewers): the
// pump reads again only then.
func (f *fedSession) print(s string) {
	f.t.Helper()
	for len(s) > 0 {
		n := min(len(s), 8<<10)
		if err := f.proc.Print(s[:n]); err != nil {
			f.t.Fatal(err)
		}
		s = s[n:]
	}
	if err := f.proc.Print(""); err != nil {
		f.t.Fatal(err)
	}
}

// lines prints the lines, each ended, then n line feeds more: the lines
// scroll into the history.
func (f *fedSession) lines(lines []string, n int) {
	f.t.Helper()
	f.print(strings.Join(lines, "\r\n") + "\r\n" + strings.Repeat("\r\n", n))
}

// redraws draws a box in place n times, a counter in it, the way an
// agent's interface redraws while it works: the ring fills with redraws
// alone and the history does not move.
func (f *fedSession) redraws(n int) {
	f.t.Helper()
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "\x1b[20;1H\x1b[J\x1b[36m+-- working %d --+\x1b[0m\r\n| a status line of the agent's own, drawn again %d |\r\n+----------------+", i, i)
		if b.Len() > 6<<10 {
			f.print(b.String())
			b.Reset()
		}
	}
	f.print(b.String())
}

// passageLines is a passage of words as lines of at most width bytes.
func passageLines(r *rand.Rand, n, width int) ([]string, string) {
	text := words(r, n)
	var lines []string
	for len(text) > 0 {
		k := min(len(text), width)
		lines = append(lines, strings.TrimSpace(text[:k]))
		text = text[k:]
	}
	return lines, strings.Join(lines, "\n")
}

// sourceHolds says the index's live source name holds text (folded).
func sourceHolds(x *outputIndex, name, text string) bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	s := x.live[name]
	return s != nil && strings.Contains(string(s.text), foldString(text))
}

// A passage that scrolled into a session's history and then out of its
// ring (an agent's interface redrawing in place while it works, the ring
// filled with redraws alone), no longer on its screen, is still output: a
// window that opens late is written that history, and the check keeps it.
func TestTermKeepsAPassagePastTheRing(t *testing.T) {
	e := termEnv(t, 4096)
	s := newFedTermSession(t, e, "printer", 80, 24)
	r := rand.New(rand.NewPCG(1501, 1502))
	lines, passage := passageLines(r, 600, 70)
	s.lines(lines, 30)
	s.redraws(200)
	x := e.srv.outputs
	indexDrained(x)
	quote := "it printed this: " + passage[200:320] + " and stopped"
	id := s.l.Info().ID
	if sourceHolds(x, "ring:"+id, passage[200:320]) || sourceHolds(x, "screen:"+id, passage[200:320]) {
		t.Fatal("the ring or the screen's snapshots still hold the passage: the test proves nothing")
	}
	if strings.Contains(strings.Join(e.srv.screenOf(id), "\n"), passage[200:240]) {
		t.Fatal("the passage is still on the screen")
	}
	g := e.srv.copyCheck
	if v := g.Check(context.Background(), quote); v != verdictOutput {
		t.Fatalf("a quote of the history past the ring, the waiting check: %s", v)
	}
	if v := g.JudgeNow(context.Background(), quote, false); v != verdictOutput {
		t.Fatalf("a quote of the history past the ring, the check that never waits: %s", v)
	}
}

// A session the server registers with a check feeds it its terminal's
// history; its side shell does not.
func TestARegisteredSessionFeedsTheCheckItsSideShellDoesNot(t *testing.T) {
	e := syncEnv(t, syncDataDir(t), newFakeSync())
	shellStub(t, e)
	resp, out := e.do("POST", "/api/sessions", adminToken, map[string]any{"agentId": "cat"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("launch: %d %v", resp.StatusCode, out)
	}
	id := out["id"].(string)
	t.Cleanup(func() {
		if d, ok := e.srv.registry.Get(id); ok {
			_ = d.Stop(context.Background())
		}
	})
	d, _ := e.srv.registry.Get(id)
	if l, ok := d.(*session.Local); !ok || !l.FeedsTerm() {
		t.Fatalf("the registered session does not feed the check its history (%T)", d)
	}
	e.startShell(t, id)
	e.srv.shells.mu.Lock()
	sh := e.srv.shells.by[id]
	e.srv.shells.mu.Unlock()
	if sh == nil || sh.local.FeedsTerm() {
		t.Fatal("the side shell feeds the check")
	}
	plain := newTestEnv(t, nil)
	resp, out = plain.do("POST", "/api/sessions", adminToken, map[string]any{"agentId": "cat"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("launch: %d %v", resp.StatusCode, out)
	}
	pid := out["id"].(string)
	t.Cleanup(func() {
		if d, ok := plain.srv.registry.Get(pid); ok {
			_ = d.Stop(context.Background())
		}
	})
	if d, _ := plain.srv.registry.Get(pid); d.(*session.Local).FeedsTerm() {
		t.Fatal("a session of a server with no check feeds one")
	}
}

// attach is a controlling viewer of the session, which sizes it.
func (f *fedSession) attach() *session.Subscription {
	f.t.Helper()
	cols, rows := f.l.Info().Cols, f.l.Info().Rows
	sub, err := f.l.AttachWith(session.AttachOptions{Role: session.RoleControl, Name: "Ada", Cols: cols, Rows: rows}, &gapSink{})
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { f.l.Detach(sub) })
	return sub
}

// resize sizes the session's terminal through its controlling viewer.
func (f *fedSession) resize(sub *session.Subscription, cols, rows uint16) {
	f.t.Helper()
	if err := f.l.ResizeWith(sub, cols, rows, false); err != nil {
		f.t.Fatal(err)
	}
}

// due says the session's copy of its history is due.
func (f *fedSession) due() bool {
	f.t.Helper()
	c, ok := f.l.CaptureTerm(context.Background(), false, 2, indexMatch, foldedLen, foldedLen)
	if !ok {
		f.t.Fatal("not captured")
	}
	return c.Due
}

// judgeBoth is the verdicts of text by the check that never waits (the
// index drained first: what it answers then is the model's doing) and by
// the waiting check, in that order.
func judgeBoth(e *testEnv, text string) (now, waiting string) {
	indexDrained(e.srv.outputs)
	g := e.srv.copyCheck
	now = g.JudgeNow(context.Background(), text, false)
	return now, g.Check(context.Background(), text)
}

// A waiting check looks a text up with the capture its own wait followed:
// a round in which a session's copy was due begins a new one; a passage
// printed in another session and scrolled past its tail after that round,
// its feed held behind the index's worker, keeps the next round's wait
// waiting, and the check pending while the feed is held; once it is
// indexed the passage is output.
func TestACaptureIsFollowedByItsOwnWhole(t *testing.T) {
	e := termEnv(t, 4096)
	a := newFedTermSession(t, e, "resized", 80, 24)
	b := newFedTermSession(t, e, "printer", 80, 24)
	r := rand.New(rand.NewPCG(1511, 1512))
	a.lines([]string{"a line of the resized session's own, long enough"}, 30)
	b.lines([]string{"a line of the printing session's own, long enough"}, 30)
	a.resize(a.attach(), 70, 24)
	if !a.due() {
		t.Fatal("the resize made no copy due")
	}
	x := e.srv.outputs
	indexDrained(x)
	lines, passage := passageLines(r, 400, 70)
	var release func()
	g := e.srv.copyCheck
	g.afterCapture = func(round int, due bool) {
		if round == 0 && due {
			release = holdIndex(t, x)
			b.lines(lines, 40)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	waits := x.waited.Load()
	go func() {
		waitUntil(t, "the check's wait for the held feed", func() bool { return x.waited.Load() > waits })
		cancel()
	}()
	quote := "pasted: " + passage[100:220]
	if v := g.Check(ctx, quote); v != verdictPending {
		t.Fatalf("with the passage's feed held behind the index's worker: %s", v)
	}
	g.afterCapture = nil
	if release == nil {
		t.Fatal("no round had a copy due")
	}
	release()
	if v := g.Check(context.Background(), quote); v != verdictOutput {
		t.Fatalf("once the passage's feed is indexed: %s", v)
	}
}

// A history grown by a resize past what its source was allowed (the screen
// made shorter, its rows let into the history at once), the session silent
// after it: one waiting check makes the copy, room counted on the whole
// queue's free space, and finds the passage, with no further write.
func TestAGrownHistoryIsCopiedByOneWaitingCheck(t *testing.T) {
	e := termEnv(t, 4096)
	s := newFedTermSession(t, e, "tall", 400, 400)
	sub := s.attach()
	r := rand.New(rand.NewPCG(1513, 1514))
	var rows []string
	for range 380 {
		rows = append(rows, words(r, 390))
	}
	s.print(strings.Join(rows, "\r\n"))
	x := e.srv.outputs
	indexDrained(x)
	s.resize(sub, 400, 24)
	if !s.due() {
		t.Fatal("the resize made no copy due")
	}
	quote := "it said: " + rows[100][50:170]
	g := e.srv.copyCheck
	var rounds []bool
	g.afterCapture = func(_ int, due bool) { rounds = append(rounds, due) }
	now, _ := judgeBoth(e, quote)
	g.afterCapture = nil
	if now != verdictPending {
		t.Fatalf("the check that never waits, with a copy due: %s", now)
	}
	// judgeBoth's waiting check made the copy, in its first round: its next
	// finds none due, and a later read finds it taken.
	if len(rounds) < 2 || !rounds[0] || rounds[1] {
		t.Fatalf("the waiting check's rounds' copies due: %v", rounds)
	}
	if s.due() {
		t.Fatal("a waiting check left the copy due")
	}
	// The copy indexed (the check's own wait is the product's 2 s).
	indexDrained(x)
	if !sourceHolds(x, "term:"+s.l.Info().ID, rows[100]) {
		t.Fatal("the copy does not hold the rows the resize let in")
	}
	if v := e.srv.copyCheck.Check(context.Background(), quote); v != verdictOutput {
		t.Fatalf("a quote of the rows the resize let in: %s", v)
	}
}

// A copy the index refused (the queue filled between the read of its room
// and the copy) is taken whole at the next try: then two short lines of the
// history, each a line of its own, are found together.
func TestAResyncNotTakenIsTakenWholeAtTheNextTry(t *testing.T) {
	e := termEnv(t, 4096)
	s := newFedTermSession(t, e, "short", 80, 24)
	sub := s.attach()
	one, two := "first short line of mine", "second short line here"
	s.lines([]string{one, "words between them", two}, 30)
	x := e.srv.outputs
	indexDrained(x)
	s.resize(sub, 60, 24)
	tries := 0
	var release func()
	fill := func(name string) {
		if !strings.HasPrefix(name, "term:") {
			return
		}
		tries++
		if tries == 1 {
			// Between the read of the room and the copy: another source's
			// feed takes the queue.
			release = holdIndex(t, x)
			x.feed("ring:other", []byte(strings.Repeat("filler ", 300)), 1<<20)
			x.mu.Lock()
			x.maxQueued = x.queued + 16
			x.mu.Unlock()
		}
	}
	e.srv.termText.beforeWhole.Store(&fill)
	text := "my note\n" + one + "\n" + two
	if v := e.srv.copyCheck.Check(context.Background(), text); v != verdictPending {
		t.Fatalf("with the copy refused: %s", v)
	}
	if !s.due() {
		t.Fatal("the refused copy is not due")
	}
	release()
	indexDrained(x)
	x.mu.Lock()
	x.maxQueued = defaultMaxQueued
	x.mu.Unlock()
	if v := e.srv.copyCheck.Check(context.Background(), text); v != verdictOutput {
		t.Fatalf("the two short lines once the copy is taken: %s", v)
	}
	if v := e.srv.copyCheck.Check(context.Background(), "my note\n"+one+"\nand words of my own"); v != verdictClean {
		t.Fatalf("one of them: %s", v)
	}
}

// While another source fills the queue the copy stays due: every check is
// pending (and the status says why); with room made, a later check takes
// the copy and finds the passage.
func TestResyncStaysDueWithoutRoom(t *testing.T) {
	e := termEnv(t, 4096)
	s := newFedTermSession(t, e, "waits", 80, 24)
	sub := s.attach()
	r := rand.New(rand.NewPCG(1515, 1516))
	lines, passage := passageLines(r, 500, 70)
	s.lines(lines, 30)
	x := e.srv.outputs
	indexDrained(x)
	release := holdIndex(t, x)
	x.mu.Lock()
	x.maxQueued = 64 << 10
	x.mu.Unlock()
	x.feed("ring:other", []byte(words(r, 64<<10)), 1<<20)
	s.resize(sub, 60, 24)
	quote := "pasted: " + passage[50:170]
	g := e.srv.copyCheck
	if v := g.JudgeNow(context.Background(), quote, false); v != verdictPending {
		t.Fatalf("the check that never waits with the copy due: %s", v)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if v := g.Check(ctx, quote); v != verdictPending {
		t.Fatalf("the waiting check with no room: %s", v)
	}
	if v := g.Check(ctx, "words of a person's own, long enough to be judged"); v != verdictPending {
		t.Fatalf("a person's own words with the copy due: %s", v)
	}
	if x.state() != termWaitingWords {
		t.Fatalf("the status: %q", x.state())
	}
	release()
	indexDrained(x)
	x.mu.Lock()
	x.maxQueued = defaultMaxQueued
	x.mu.Unlock()
	if v := g.Check(context.Background(), quote); v != verdictOutput {
		t.Fatalf("with room made: %s", v)
	}
	if x.state() != "" {
		t.Fatalf("the status once the copy is taken: %q", x.state())
	}
}

// The check that never waits reads the models within judgeNowWait in all:
// with two sessions' models held for the whole call (their pumps held in
// their feeds) it answers pending, having made one wait for all of them;
// with them free it answers by what they hold.
func TestJudgeNowWaitsFiveMsInAll(t *testing.T) {
	e := termEnv(t, 4096)
	r := rand.New(rand.NewPCG(1517, 1518))
	var sessions []*fedSession
	for _, name := range []string{"one", "two"} {
		sessions = append(sessions, newFedTermSession(t, e, name, 80, 24))
	}
	lines, passage := passageLines(r, 300, 70)
	sessions[0].lines(lines, 30)
	sessions[1].lines([]string{"the other session's own line"}, 30)
	x := e.srv.outputs
	indexDrained(x)
	// Each session's next line lets a row into its history: its pump, in
	// the hold of its model's lock, waits at the feed until the gate opens.
	gate := make(chan struct{})
	var open sync.Once
	t.Cleanup(func() { open.Do(func() { close(gate) }) })
	entered := make(chan string, 4)
	hold := func(name string) {
		entered <- name
		<-gate
	}
	e.srv.termText.beforeFeed.Store(&hold)
	for i, s := range sessions {
		if err := s.proc.Print(fmt.Sprintf("held %d\r\n", i)); err != nil {
			t.Fatal(err)
		}
		<-entered
	}
	// The prints' own feeds (the ring's, the screen's) need no model: the
	// index takes them, so the check reaches the models.
	indexDrained(x)
	waits := 0
	g := e.srv.copyCheck
	g.nowWait = func(ctx context.Context) (context.Context, context.CancelFunc) {
		waits++
		return context.WithTimeout(ctx, judgeNowWait)
	}
	quote := "pasted: " + passage[40:160]
	if v := g.JudgeNow(context.Background(), quote, false); v != verdictPending || waits != 1 {
		t.Fatalf("with the models held: %s, %d waits made", v, waits)
	}
	e.srv.termText.beforeFeed.Store(nil)
	open.Do(func() { close(gate) })
	for _, s := range sessions {
		s.print("")
	}
	indexDrained(x)
	if v := g.JudgeNow(context.Background(), quote, false); v != verdictOutput {
		t.Fatalf("with the models free: %s", v)
	}
}

// One whole line in the session's history and one on its screen are two:
// the history's fed to the index, the screen read from the model, counted
// together by the value's lines; either alone is one.
func TestTwoShortLinesHistoryAndScreen(t *testing.T) {
	e := termEnv(t, 4096)
	s := newFedTermSession(t, e, "lines", 80, 24)
	inHistory, onScreen := "a line that scrolled away", "a line still on the screen"
	s.lines([]string{inHistory}, 30)
	s.print("\x1b[2;1H" + onScreen)
	s.redraws(200)
	id := s.l.Info().ID
	x := e.srv.outputs
	indexDrained(x)
	if sourceHolds(x, "ring:"+id, inHistory) || sourceHolds(x, "screen:"+id, inHistory) {
		t.Fatal("the ring or the screen's snapshots still hold the history's line")
	}
	for _, c := range []struct{ text, want string }{
		{"my note\n" + inHistory + "\n" + onScreen, verdictOutput},
		{"my note\n" + inHistory + "\nwords of my own", verdictClean},
		{"my note\n" + onScreen + "\nwords of my own", verdictClean},
	} {
		if now, waiting := judgeBoth(e, c.text); now != c.want || waiting != c.want {
			t.Errorf("%q: %s and %s, want %s", c.text, now, waiting, c.want)
		}
	}
}

// One whole line in a ring and one on a live screen are two.
func TestRingLineAndScreenLine(t *testing.T) {
	x := testIndex(t, "", 0)
	x.feed("ring:a", []byte("before it\r\na line the ring holds alone\r\nafter it\r\n"), 1<<20)
	x.watchScreens(func() map[string][]string {
		return map[string][]string{"screen:b": {"a prompt", "a line a screen shows alone", ""}}
	})
	if !quotesOf(t, x, "my note\na line the ring holds alone\na line a screen shows alone") {
		t.Fatal("a ring's line and a screen's line not counted together")
	}
	if quotesOf(t, x, "my note\na line the ring holds alone\nwords of my own") {
		t.Fatal("one line caught")
	}
}

// One of the value's lines found in two places is one line.
func TestOneLineInTwoPlacesIsOne(t *testing.T) {
	x := testIndex(t, "", 0)
	x.feed("ring:a", []byte("a line in both places at once\r\nanother line the ring holds\r\n"), 1<<20)
	x.watchScreens(func() map[string][]string {
		return map[string][]string{"screen:b": {"a line in both places at once"}}
	})
	if quotesOf(t, x, "my note\na line in both places at once\nwords of my own") {
		t.Fatal("one line found in two places counted twice")
	}
	if !quotesOf(t, x, "my note\na line in both places at once\nanother line the ring holds") {
		t.Fatal("two lines not caught")
	}
	if hit, _, _ := x.quotesIf("my note\na line of a model's own screen\nanother line the ring holds", true,
		[][]string{{"a line of a model's own screen"}}); !hit {
		t.Fatal("a model's line and a ring's line not counted together")
	}
}

// A long line wrapped across the history's end and the screen's top: a
// run of 64 bytes across the two is read in the model's capture, the
// history's tail continuous with the screen.
func TestSixtyFourBytesAcrossASoftWrapAtTheScreensTop(t *testing.T) {
	e := termEnv(t, 4096)
	s := newFedTermSession(t, e, "wrap", 80, 24)
	r := rand.New(rand.NewPCG(1519, 1520))
	long := words(r, 160)
	// The line's first row is the history's newest, its second the
	// screen's top.
	s.print(strings.Repeat("filler line\r\n", 30) + long + "\r\n" + strings.Repeat("\r\n", 21))
	s.redraws(200)
	id := s.l.Info().ID
	x := e.srv.outputs
	indexDrained(x)
	quote := "across: " + long[40:120]
	if sourceHolds(x, "ring:"+id, long[40:120]) || sourceHolds(x, "screen:"+id, long[40:120]) || sourceHolds(x, "term:"+id, long[40:120]) {
		t.Fatal("a source holds the run across the wrap: the test proves nothing")
	}
	if now, waiting := judgeBoth(e, quote); now != verdictOutput || waiting != verdictOutput {
		t.Fatalf("a run across a soft wrap at the screen's top: %s and %s", now, waiting)
	}
}

// The history's tail reaches back over rows that fold to nothing (rows of
// spaces, blank rows) to the words before them: a run across those words,
// the rows of spaces and the screen's top is read in the capture.
func TestTailAcrossRowsOfSpaces(t *testing.T) {
	e := termEnv(t, 4096)
	s := newFedTermSession(t, e, "spaces", 80, 24)
	r := rand.New(rand.NewPCG(1521, 1522))
	before, after := words(r, 150), words(r, 60)
	s.print(before + "\r\n" + strings.Repeat(strings.Repeat(" ", 30)+"\r\n", 3) + "\r\n\r\n" + after + "\r\n" + strings.Repeat("\r\n", 22))
	s.redraws(200)
	id := s.l.Info().ID
	x := e.srv.outputs
	indexDrained(x)
	quote := "across: " + before[110:] + " " + after[:40]
	for _, src := range []string{"ring:", "screen:", "term:"} {
		if sourceHolds(x, src+id, before[110:]+" "+after[:40]) {
			t.Fatalf("%s holds the run: the test proves nothing", src)
		}
	}
	if now, waiting := judgeBoth(e, quote); now != verdictOutput || waiting != verdictOutput {
		t.Fatalf("a run across rows of spaces: %s and %s", now, waiting)
	}
}

// A resize narrower, then wider: each makes the copy due, and no text is
// judged clean meanwhile; the passage is output at each step.
func TestResizeNarrowerThenWiderNeverClean(t *testing.T) {
	e := termEnv(t, 4096)
	s := newFedTermSession(t, e, "resizes", 80, 24)
	sub := s.attach()
	r := rand.New(rand.NewPCG(1523, 1524))
	lines, passage := passageLines(r, 600, 75)
	s.lines(lines, 30)
	quote := "pasted: " + passage[200:320]
	own := "words of a person's own, long enough to be judged"
	for _, cols := range []uint16{40, 120} {
		s.resize(sub, cols, 24)
		if !s.due() {
			t.Fatalf("a resize to %d columns made no copy due", cols)
		}
		if now := e.srv.copyCheck.JudgeNow(context.Background(), own, false); now != verdictPending {
			t.Fatalf("at %d columns, own words, the check that never waits with the copy due: %s", cols, now)
		}
		// As a settle does: the index waited for first, then the check
		// (which makes the copy).
		e.srv.outputs.whole(context.Background())
		if waiting := e.srv.copyCheck.Check(context.Background(), quote); waiting != verdictOutput {
			t.Fatalf("at %d columns, the passage: %s", cols, waiting)
		}
		if now, waiting := judgeBoth(e, quote); now != verdictOutput || waiting != verdictOutput {
			t.Fatalf("at %d columns once copied, the passage: %s and %s", cols, now, waiting)
		}
		if now, waiting := judgeBoth(e, own); now != verdictClean || waiting != verdictClean {
			t.Fatalf("at %d columns once copied, own words: %s and %s", cols, now, waiting)
		}
	}
}

// A session printing faster than the index takes it, past what the index
// may queue: its history's source is holed, every check is pending and the
// status says so, until a copy of its history is taken (its ring turned over
// past its own cut); then the index is whole again.
func TestFloodOutrunsTheIndex(t *testing.T) {
	e := termEnv(t, 4096)
	s := newFedTermSession(t, e, "flood", 80, 24)
	r := rand.New(rand.NewPCG(1525, 1526))
	x := e.srv.outputs
	release := holdIndex(t, x)
	x.mu.Lock()
	x.maxQueued = 96 << 10
	x.mu.Unlock()
	var flood []string
	for range 3000 {
		flood = append(flood, words(r, 70))
	}
	s.lines(flood, 0)
	id := s.l.Info().ID
	x.mu.Lock()
	_, holed := x.holes["term:"+id]
	x.mu.Unlock()
	if !holed {
		t.Fatal("the history's source not holed by the flood")
	}
	release()
	indexDrained(x)
	quote := "pasted: " + strings.TrimSpace(flood[2900]) + " " + flood[2901][:30]
	if now, waiting := judgeBoth(e, quote); now != verdictPending || waiting != verdictPending {
		t.Fatalf("while holed: %s and %s", now, waiting)
	}
	if x.state() == "" {
		t.Fatal("the status says nothing of the hole")
	}
	x.mu.Lock()
	x.maxQueued = defaultMaxQueued
	x.mu.Unlock()
	// Printed until no source of the session is holed (the history's copy
	// taken at a write, the ring turned over past its cut), the test's
	// timeout bounding a hang.
	var more []string
	for {
		x.mu.Lock()
		holed := x.holedLocked()
		x.mu.Unlock()
		if !holed {
			break
		}
		more = more[:0]
		for range 2000 {
			more = append(more, words(r, 70))
		}
		s.lines(more, 0)
		indexDrained(x)
	}
	if !x.whole(context.Background()) {
		t.Fatalf("the index after the history turned over: %s", x.state())
	}
	if now, waiting := judgeBoth(e, "pasted: "+strings.TrimSpace(more[1500])+" "+more[1501][:30]); now != verdictOutput || waiting != verdictOutput {
		t.Fatalf("a quote of the history once whole: %s and %s", now, waiting)
	}
}

// A session removed takes its history's source with it, the prune
// recorded; a server started again holds none of the sessions' histories
// of the one before (TestATerminalsHistoryIsReadFromMemoryAlone).
func TestRemovalLetsTheHistoryGo(t *testing.T) {
	e := termEnv(t, 4096)
	s := newFedTermSession(t, e, "removed", 80, 24)
	r := rand.New(rand.NewPCG(1527, 1528))
	lines, passage := passageLines(r, 400, 70)
	s.lines(lines, 30)
	quote := "pasted: " + passage[100:220]
	if now, waiting := judgeBoth(e, quote); now != verdictOutput || waiting != verdictOutput {
		t.Fatalf("before the removal: %s and %s", now, waiting)
	}
	id := s.l.Info().ID
	before := time.Now().Add(-time.Second)
	s.proc.End(0)
	e.srv.registry.Remove(id)
	x := e.srv.outputs
	indexDrained(x)
	if c, _ := liveOf(x, "term:"+id); c != -1 {
		t.Fatal("the removed session's history still held")
	}
	if pruned, err := x.prunedSince(before); err != nil || !pruned {
		t.Fatalf("the removal's prune: %v %v", pruned, err)
	}
}

// The history a model lets go all at once (an erase of it) is found until
// the next feed's cut: a quote of it is output after the erase, as before
// it; a later feed's cut lets it go. A check that began before the erase
// is judged against the history after it.
func TestEdgeHistoryLetGoAtOnce(t *testing.T) {
	e := termEnv(t, 4096)
	s := newFedTermSession(t, e, "erased", 80, 24)
	r := rand.New(rand.NewPCG(1529, 1530))
	lines, passage := passageLines(r, 600, 70)
	s.lines(lines, 30)
	var bulk []string
	for range 1500 {
		bulk = append(bulk, words(r, 70))
	}
	s.lines(bulk, 0)
	quote := "pasted: " + passage[200:320]
	if now, waiting := judgeBoth(e, quote); now != verdictOutput || waiting != verdictOutput {
		t.Fatalf("before the erase: %s and %s", now, waiting)
	}
	g := e.srv.copyCheck
	erased := false
	g.afterCapture = func(round int, due bool) {
		if erased {
			return
		}
		erased = true
		// Between this check's read of the model and its wait: the history
		// erased, and the next rows' feed cutting it.
		s.print("\x1b[3J")
		s.lines([]string{"after the erase", "more after the erase"}, 30)
		// Their copy and feed indexed before the check's wait (the product's
		// 2 s is not this test's bound).
		indexDrained(e.srv.outputs)
	}
	if v := g.Check(context.Background(), quote); v != verdictClean {
		// The stated edge: a check begun before the erase is judged against
		// the history after it, once the next feed's cut is indexed.
		t.Fatalf("a check begun before the erase, judged after the cut: %s", v)
	}
	g.afterCapture = nil
	if now, waiting := judgeBoth(e, quote); now != verdictClean || waiting != verdictClean {
		t.Fatalf("after the erase and the next feed's cut: %s and %s", now, waiting)
	}
}

// A Dispatch row written while a session's copy of its history is due is
// pending (the check inside the write makes no copy); the settle waits for
// the index, then its check makes the copy and judges the row output.
// The server's own settle (every two seconds, and woken by the write's
// commit) makes a due copy in the guard's turn, as every waiting check
// does: the test holds the turn from before the resize that makes the copy
// due until it has read the copy still due after the write, so that what
// it reads is the write's check's doing alone.
func TestASettleMakesTheDueCopyAndJudges(t *testing.T) {
	e := termEnv(t, 4096)
	e.newDispatchProject(t, "CND", nil)
	key := e.newDispatchTicket(t, "CND", "The ticket", nil)["key"].(string)
	s := newFedTermSession(t, e, "tall", 200, 200)
	sub := s.attach()
	r := rand.New(rand.NewPCG(1531, 1532))
	var rows []string
	for range 190 {
		rows = append(rows, words(r, 190))
	}
	s.print(strings.Join(rows, "\r\n"))
	indexDrained(e.srv.outputs)
	body := "pasted: " + rows[60][20:140]
	func() {
		g := e.srv.copyCheck
		if err := g.takeTurn(context.Background()); err != nil {
			t.Fatal(err)
		}
		defer g.giveTurn()
		s.resize(sub, 200, 24)
		if rc, err := e.srv.dispatch.AddComment(context.Background(), adminOp(""), key, body); err != nil || rc.Status != dispatch.StatusDone {
			t.Fatalf("the comment: %+v %v", rc, err)
		}
		if !s.due() {
			t.Fatal("the write made the copy")
		}
	}()
	if v := settledVerdict(t, e, body); v != verdictOutput {
		t.Fatalf("the settled verdict: %s", v)
	}
	if s.due() || !sourceHolds(e.srv.outputs, "term:"+s.l.Info().ID, rows[60]) {
		t.Fatal("the settle did not make the copy")
	}
}
