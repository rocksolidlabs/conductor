package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/crew/ledger"
	"github.com/rocksolidlabs/conductor/internal/dispatch"
)

// What the copied-output check covers of a session's terminal history at
// its edges: the newest row, a feed the index let go, a model that failed,
// a line that never ends, and a copy due while its source's feed waits.

// row80 is a row of 80 bytes of words, a letter at each end.
func row80(r *rand.Rand) string {
	b := []byte(words(r, 80))
	b[0], b[79] = 'q', 'z'
	return string(b)
}

// The history's tail holds 64 bytes as folded before its newest row: a run
// of the last row fed and the newest (which is not fed), across a line's
// end or a soft wrap, is read in the model's capture once the ring and the
// screen's snapshots have let both rows go.
func TestARunAcrossTheLastRowFedAndTheNewest(t *testing.T) {
	for _, c := range []struct {
		name string
		wrap bool
	}{{"a line's end", false}, {"a soft wrap", true}} {
		t.Run(c.name, func(t *testing.T) {
			e := termEnv(t, 4096)
			s := newFedTermSession(t, e, "newest", 80, 24)
			r := rand.New(rand.NewPCG(1541, 1542))
			first, second := row80(r), row80(r)
			between, quote := "\r\n", "pasted: "+first[48:]+"\n"+second[:31]+" and more"
			if c.wrap {
				between, quote = "", "pasted: "+first[48:]+second[:32]+" and more"
			}
			// The two rows end at the screen's bottom; 23 line feeds scroll the
			// second out as the history's newest row, the first before it.
			s.print(strings.Repeat("filler line\r\n", 30) + first + between + second + "\r\n" + strings.Repeat("\r\n", 23))
			s.redraws(200)
			id := s.l.Info().ID
			x := e.srv.outputs
			indexDrained(x)
			if !sourceHolds(x, "term:"+id, first) || sourceHolds(x, "term:"+id, second[:40]) {
				t.Fatal("the first row is not the last fed, or the second was fed: the test proves nothing")
			}
			if screen := strings.Join(e.srv.screenOf(id), "\n"); strings.Contains(screen, second[:40]) || strings.Contains(screen, first[:40]) {
				t.Fatal("a row is still on the screen")
			}
			for _, src := range []string{"ring:", "screen:"} {
				if sourceHolds(x, src+id, first[48:]) || sourceHolds(x, src+id, second[:31]) {
					t.Fatalf("%s holds a row: the test proves nothing", src)
				}
			}
			if now, waiting := judgeBoth(e, quote); now != verdictOutput || waiting != verdictOutput {
				t.Fatalf("a run across the last row fed and the newest: %s and %s", now, waiting)
			}
		})
	}
}

// A feed of the history the index lets go (the queue full across sources)
// makes a copy due: a quote of a row it let go is pending while the copy is
// due, and output once the copy is taken, however much more the session
// prints; never clean.
func TestADroppedHistoryFeedMakesACopyDue(t *testing.T) {
	e := termEnv(t, 4096)
	s := newFedTermSession(t, e, "dropped", 80, 24)
	r := rand.New(rand.NewPCG(1543, 1544))
	var filler []string
	for range 30 {
		filler = append(filler, words(r, 70))
	}
	s.lines(filler, 0)
	x := e.srv.outputs
	indexDrained(x)
	id := s.l.Info().ID
	release := holdIndex(t, x)
	// Another source takes the queue; what is left is less than a hundred
	// rows.
	x.feed("ring:other", []byte(words(r, 4096)), 1<<20)
	x.mu.Lock()
	x.maxQueued = x.queued + 1024
	x.mu.Unlock()
	var lost []string
	for range 100 {
		lost = append(lost, words(r, 70))
	}
	s.lines(lost, 24)
	x.mu.Lock()
	_, holed := x.holes["term:"+id]
	x.mu.Unlock()
	if !holed {
		t.Fatal("the history's feed was not let go: the test proves nothing")
	}
	release()
	indexDrained(x)
	x.mu.Lock()
	x.maxQueued = defaultMaxQueued
	x.mu.Unlock()
	quote := "pasted: " + strings.TrimSpace(lost[50]) + " " + lost[51][:20]
	if now := e.srv.copyCheck.JudgeNow(context.Background(), quote, false); now != verdictPending {
		t.Errorf("a quote of a row let go, the copy due: %s", now)
	}
	var more []string
	for range 1100 {
		more = append(more, words(r, 70))
	}
	s.lines(more, 0)
	indexDrained(x)
	for _, src := range []string{"ring:", "screen:"} {
		if sourceHolds(x, src+id, lost[50]) {
			t.Fatalf("%s holds the row let go: the test proves nothing", src)
		}
	}
	if now, waiting := judgeBoth(e, quote); now != verdictOutput || waiting != verdictOutput {
		t.Fatalf("a quote of a row let go, after %d more rows: %s and %s", len(more), now, waiting)
	}
	if s.due() || !sourceHolds(x, "term:"+id, lost[50]) {
		t.Fatal("the copy was not taken")
	}
}

// A session whose model failed (dropped here: the copy it owed panicked,
// with rows printed and not fed) keeps every text pending, and the status
// says why, until the session is removed; then the verdict is what the
// other sources give: clean for a quote they do not hold, output once one
// holds it.
func TestAFailedModelKeepsTextsPendingUntilItsSessionIsRemoved(t *testing.T) {
	e := termEnv(t, 4096)
	s := newFedTermSession(t, e, "failed", 80, 24)
	sub := s.attach()
	r := rand.New(rand.NewPCG(1545, 1546))
	s.lines([]string{"a line of the session's own before the resize"}, 30)
	x := e.srv.outputs
	indexDrained(x)
	s.resize(sub, 70, 24)
	if !s.due() {
		t.Fatal("the resize made no copy due")
	}
	fault := func(string) { panic("a fault of the test's") }
	e.srv.termText.beforeWhole.Store(&fault)
	lines, passage := passageLines(r, 400, 60)
	s.lines(lines, 30)
	e.srv.termText.beforeWhole.Store(nil)
	if c, ok := s.l.CaptureTerm(context.Background(), false, 2, indexMatch, foldedLen, foldedLen); !ok || !c.Failed {
		t.Fatalf("the model was not dropped: %+v", c)
	}
	s.redraws(200)
	id := s.l.Info().ID
	indexDrained(x)
	quote := "pasted: " + passage[100:220]
	for _, src := range []string{"ring:", "screen:", "term:"} {
		if sourceHolds(x, src+id, passage[100:220]) {
			t.Fatalf("%s holds the passage: the test proves nothing", src)
		}
	}
	own := "words of a person's own, long enough to be judged by the rule of sixty-four bytes"
	for _, text := range []string{quote, own} {
		if now, waiting := judgeBoth(e, text); now != verdictPending || waiting != verdictPending {
			t.Fatalf("%q with the session's model failed: %s and %s", text, now, waiting)
		}
	}
	if x.state() != termFailedWords {
		t.Fatalf("the status: %q", x.state())
	}
	s.proc.End(0)
	e.srv.registry.Remove(id)
	indexDrained(x)
	for _, text := range []string{quote, own} {
		if now, waiting := judgeBoth(e, text); now != verdictClean || waiting != verdictClean {
			t.Fatalf("%q once the session is removed: %s and %s", text, now, waiting)
		}
	}
	if x.state() != "" {
		t.Fatalf("the status once the session is removed: %q", x.state())
	}
	x.feed("ring:other", []byte(strings.Join(lines, "\r\n")+"\r\n"+own+"\r\n"), 1<<20)
	for _, text := range []string{quote, own} {
		if now, waiting := judgeBoth(e, text); now != verdictOutput || waiting != verdictOutput {
			t.Fatalf("%q once another source holds it: %s and %s", text, now, waiting)
		}
	}
}

// heapAfterCollection is the bytes the heap holds after a collection.
func heapAfterCollection() uint64 {
	var m runtime.MemStats
	runtime.GC()
	runtime.GC()
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

// A line that never ends (a carriage return and 81 letters at 80 columns,
// again and again: each a row the next continues) holds bounded room in the
// index: once the history has turned over, megabytes more of it leave the
// heap where it was, and what the index holds for the source is its text's
// allowance and that text's fingerprints.
func TestALineThatNeverEndsHoldsBoundedRoom(t *testing.T) {
	e := termEnv(t, 4096)
	s := newFedTermSession(t, e, "unended", 80, 24)
	r := rand.New(rand.NewPCG(1547, 1548))
	letters := make([]byte, 81)
	chunk := func() string {
		var b strings.Builder
		for range 400 {
			for i := range letters {
				letters[i] = byte('a' + r.IntN(26))
			}
			b.WriteByte('\r')
			b.Write(letters)
		}
		return b.String()
	}
	x := e.srv.outputs
	id := s.l.Info().ID
	// Printed at a pace the index keeps up with (each print indexed before
	// the next): the source is fed every row, never cut by its queue.
	print := func() {
		s.print(chunk())
		indexDrained(x)
	}
	// The model's 5,000 rows and the source's allowance turned over.
	for range 40 {
		print()
	}
	capacity, held := liveOf(x, "term:"+id)
	if capacity <= 0 || held < capacity {
		t.Fatalf("the source has not turned over: allowance %d, %d bytes held", capacity, held)
	}
	before := heapAfterCollection()
	const more = 3 << 20
	for n := 0; n < more; n += 400 * 82 {
		print()
	}
	after := heapAfterCollection()
	if after > before && after-before > 1<<20 {
		t.Fatalf("the heap grew by %d bytes over %d bytes more of a line that never ends", after-before, more)
	}
	// What the index holds for the source: the heap with it, less the heap
	// once it is let go.
	x.mu.Lock()
	fingerprints := len(x.live["term:"+id].refs)
	x.mu.Unlock()
	with := heapAfterCollection()
	x.dropSource("term:"+id, -1)
	without := heapAfterCollection()
	bound := termSourceBound(capacity, fingerprints)
	if source := int64(with) - int64(without); source > int64(bound) {
		t.Fatalf("the index holds %d bytes for the source, past %d for an allowance of %d and %d fingerprints", source, bound, capacity, fingerprints)
	}
	t.Logf("allowance %d, %d fingerprints; the heap %d -> %d over %d bytes more; the source %d bytes of %d", capacity, fingerprints,
		before, after, more, int64(with)-int64(without), bound)
}

// termSourceBound is the most the index holds for a live source of
// allowance capacity holding fingerprints fingerprints: its text, at most
// the allowance and a quarter, in a slice grown to at most twice that, and
// 256 bytes for each fingerprint (its entry in the source's list and in the
// index's map, each in storage grown to at most twice it); nothing for the
// line it is reading, however long.
func termSourceBound(capacity, fingerprints int) int {
	return 2*(capacity+capacity/4) + 256*fingerprints
}

// A round of a waiting check in which a copy was due waits for the index
// before the next: a copy due while its source's feed is queued is taken in
// the second round, and the check judges in the third; a pin's name judged
// right after a resize is clean and delivered.
func TestADueRoundWaitsForTheIndex(t *testing.T) {
	for _, via := range []string{"a check", "a pin's name"} {
		t.Run(via, func(t *testing.T) {
			e := termEnv(t, 4096)
			s := newFedTermSession(t, e, "resized", 80, 24)
			sub := s.attach()
			r := rand.New(rand.NewPCG(1549, 1550))
			lines, passage := passageLines(r, 400, 70)
			s.lines(lines, 30)
			x := e.srv.outputs
			indexDrained(x)
			id := s.l.Info().ID
			release := holdIndex(t, x)
			s.lines([]string{"one more line of the session's own"}, 2)
			x.mu.Lock()
			queued := x.rings["term:"+id] != nil
			x.mu.Unlock()
			if !queued {
				t.Fatal("no feed of the history queued: the test proves nothing")
			}
			s.resize(sub, 70, 24)
			if !s.due() {
				t.Fatal("the resize made no copy due")
			}
			g := e.srv.copyCheck
			var mu sync.Mutex
			var rounds []bool
			seen := func() []bool {
				mu.Lock()
				defer mu.Unlock()
				return slices.Clone(rounds)
			}
			done := make(chan struct{})
			t.Cleanup(func() { close(done) })
			g.afterCapture = func(round int, due bool) {
				mu.Lock()
				rounds = append(rounds, due)
				mu.Unlock()
				if round != 0 {
					return
				}
				// The index's worker is let go once the check waits for it.
				waits := x.waited.Load()
				go func() {
					for x.waited.Load() == waits {
						select {
						case <-done:
							return
						case <-time.After(time.Millisecond):
						}
					}
					release()
				}()
			}
			name := "a pin's name of a person's own words, long enough to quote what a terminal printed"
			switch via {
			case "a check":
				if v := g.Check(context.Background(), "pasted: "+passage[100:220]); v != verdictOutput {
					t.Fatalf("a copy due while its source's feed is queued: %s, rounds %v", v, seen())
				}
			case "a pin's name":
				pin := map[string]any{"session": id, "name": name, "agent": "claude", "at": 1_700_000_000_000}
				putUIDoc(t, e, "pins", map[string]any{"v": 1, "pins": []any{pin}}, http.StatusOK)
				raw, err := os.ReadFile(filepath.Join(e.srv.store.Dir(), "ui", "pins.json"))
				if err != nil {
					t.Fatal(err)
				}
				var out uiPinsDoc
				if err := json.Unmarshal(deliveredUIDoc("ui/pins.json", raw), &out); err != nil || len(out.Pins) != 1 || out.Pins[0].Name != name {
					t.Fatalf("the pin delivered: %+v %v, rounds %v", out.Pins, err, seen())
				}
			}
			g.afterCapture = nil
			if got := seen(); len(got) != 3 || !got[0] || !got[1] || got[2] {
				t.Fatalf("the rounds' copies due: %v", got)
			}
			if via == "a pin's name" {
				x.feed("ring:other", []byte(name+"\r\n"), 1<<20)
				if v := g.Check(context.Background(), name); v != verdictOutput {
					t.Fatalf("the name once another source holds it: %s", v)
				}
			}
		})
	}
}

// The first line a window shows, when the rows let go at the top took its
// wrapped start, is read as the window shows it: a row of 80 letters whose
// line goes on with 20 more, a second line of 20, then enough short lines
// that only the first row has left the model's 5,000; the two short lines
// quoted together are output by both checks, though the index holds the
// first as part of the hundred.
func TestTheFirstLineAWindowShowsIsReadWhenTheTopCutItsStart(t *testing.T) {
	e := termEnv(t, 4096)
	s := newFedTermSession(t, e, "headcut", 80, 24)
	head, next := "abcdefghijklmnopqrst", "uvwxyzABCDEFGHIJKLMN"
	var b strings.Builder
	b.WriteString(strings.Repeat("P", 80) + head + "\r\n" + next + "\r\n")
	for i := range 5021 {
		fmt.Fprintf(&b, "f%d\r\n", i)
	}
	s.print(b.String())
	id := s.l.Info().ID
	x := e.srv.outputs
	indexDrained(x)
	if !sourceHolds(x, "term:"+id, strings.Repeat("P", 80)+head) {
		t.Fatal("the history's source does not hold the hundred as one line: the test proves nothing")
	}
	for _, src := range []string{"ring:", "screen:"} {
		if sourceHolds(x, src+id, head) || sourceHolds(x, src+id, next) {
			t.Fatalf("%s holds a short line: the test proves nothing", src)
		}
	}
	if now, waiting := judgeBoth(e, head+"\n"+next); now != verdictOutput || waiting != verdictOutput {
		t.Fatalf("the first two lines a window shows, quoted together: %s and %s", now, waiting)
	}
	if now, waiting := judgeBoth(e, head+"\nwords of a person's own"); now != verdictClean || waiting != verdictClean {
		t.Fatalf("the first line a window shows and words of a person's own: %s and %s", now, waiting)
	}
}

// Rows that leave the history before they were fed (one chunk scrolls more
// rows through it than it holds, the last row fed an unfinished line) make
// a whole copy due: the two short lines after them, quoted together, are
// pending while the copy waits for room and output once it is taken; never
// clean.
func TestRowsThatLeftBeforeTheyWereFedMakeACopyDue(t *testing.T) {
	e := termEnv(t, 4096)
	s := newFedTermSession(t, e, "skipped", 80, 24)
	head, next := "abcdefghijklmnopqrst", "uvwxyzABCDEFGHIJKLMN"
	// Two history rows fed, the line they begin not ended.
	s.print(strings.Repeat("P", 2081))
	id := s.l.Info().ID
	x := e.srv.outputs
	indexDrained(x)
	if !sourceHolds(x, "term:"+id, strings.Repeat("P", 160)) || sourceHolds(x, "term:"+id, strings.Repeat("P", 161)) {
		t.Fatal("the history's source does not hold the two rows alone: the test proves nothing")
	}
	// Room for an ordinary feed of the burst, none for a whole copy.
	x.mu.Lock()
	x.maxQueued = x.queued + 200<<10
	x.mu.Unlock()
	var b strings.Builder
	b.WriteString("\r\n" + head + "\r\n" + next + "\r\n")
	b.WriteString(strings.Repeat("f\r\n", 5021))
	if b.Len() > 16<<10 {
		t.Fatalf("the burst is %d bytes: more than one chunk", b.Len())
	}
	// One print, so one chunk reaches the model; the empty one returns once
	// the session has taken it.
	if err := s.proc.Print(b.String()); err != nil {
		t.Fatal(err)
	}
	if err := s.proc.Print(""); err != nil {
		t.Fatal(err)
	}
	indexDrained(x)
	for _, src := range []string{"ring:", "screen:"} {
		if sourceHolds(x, src+id, head) || sourceHolds(x, src+id, next) {
			t.Fatalf("%s holds a short line: the test proves nothing", src)
		}
	}
	quote := head + "\n" + next
	if now, waiting := judgeBoth(e, quote); now != verdictPending || waiting != verdictPending {
		t.Fatalf("the two short lines after rows that left unfed, the copy waiting for room: %s and %s", now, waiting)
	}
	x.mu.Lock()
	x.maxQueued = defaultMaxQueued
	x.mu.Unlock()
	g := e.srv.copyCheck
	if v := g.Check(context.Background(), quote); v != verdictOutput {
		t.Fatalf("the two short lines once the copy can be taken: %s", v)
	}
	if v := g.JudgeNow(context.Background(), quote, false); v != verdictOutput {
		t.Fatalf("the two short lines once the copy is taken, the check that never waits: %s", v)
	}
	if s.due() {
		t.Fatal("the copy was not taken")
	}
}

// holedWithACopyDue lets go of a feed of the session's history while its
// ring stays whole, runs written, if set, while the index's worker is held,
// then lets the worker go: the history's source is holed and its copy due,
// with nothing more printed. The ring's feed is queued first at what it may
// hold (redraws, which move no row into the history), and the queue left
// with room for that and less than the history's rows: the history's feed
// is cut, the ring's only held to its own allowance.
func holedWithACopyDue(t *testing.T, e *testEnv, s *fedSession, r *rand.Rand, written func()) {
	t.Helper()
	var filler []string
	for range 30 {
		filler = append(filler, words(r, 70))
	}
	s.lines(filler, 0)
	x := e.srv.outputs
	indexDrained(x)
	release := holdIndex(t, x)
	if written != nil {
		written()
	}
	id := s.l.Info().ID
	full := func() bool {
		x.mu.Lock()
		defer x.mu.Unlock()
		ring := x.rings["ring:"+id]
		return ring != nil && len(ring.buf) == e.srv.cfg.ScrollbackBytes+e.srv.cfg.ScrollbackBytes/4
	}
	for i := 0; !full(); i++ {
		if i == 200 {
			t.Fatal("the ring's feed is not queued at its allowance: the test proves nothing")
		}
		s.redraws(400)
	}
	x.mu.Lock()
	x.maxQueued = x.queued + 2048
	x.mu.Unlock()
	var lost []string
	for range 100 {
		lost = append(lost, words(r, 70))
	}
	s.lines(lost, 24)
	x.mu.Lock()
	_, holed := x.holes["term:"+id]
	_, ringHoled := x.holes["ring:"+id]
	x.mu.Unlock()
	if !holed || ringHoled {
		t.Fatalf("the history's source holed %v, the ring holed %v: the test proves nothing", holed, ringHoled)
	}
	// Due before the worker goes: no copy is made while the history's feed
	// is queued, and the server's own settle may make it once it is not.
	if !s.due() {
		t.Fatal("no copy due: the test proves nothing")
	}
	release()
	indexDrained(x)
	x.mu.Lock()
	x.maxQueued = defaultMaxQueued
	x.mu.Unlock()
}

// A history's source holed by a feed the index let go, its session silent
// after it: a settle makes the copy before it asks whether the index is
// whole, and the row or decision part written meanwhile settles with no
// further output and no other check; the check that never waits makes it
// where it answers pending for the hole.
func TestACopyAHoleWaitsForIsMadeWithNoFurtherOutput(t *testing.T) {
	own := "a comment of a person's own words, long enough to be judged"
	t.Run("a Dispatch row", func(t *testing.T) {
		e := termEnv(t, 4096)
		e.newDispatchProject(t, "CND", nil)
		key := e.newDispatchTicket(t, "CND", "The ticket", nil)["key"].(string)
		s := newFedTermSession(t, e, "silent", 80, 24)
		holedWithACopyDue(t, e, s, rand.New(rand.NewPCG(1551, 1552)), func() {
			if rc, err := e.srv.dispatch.AddComment(context.Background(), adminOp(""), key, own); err != nil || rc.Status != dispatch.StatusDone {
				t.Fatalf("the comment: %+v %v", rc, err)
			}
		})
		e.srv.settlePending(context.Background())
		if s.due() {
			t.Fatal("the settle left the copy due")
		}
		if v := settledVerdict(t, e, own); v == verdictPending {
			t.Fatalf("the settled verdict: %s", v)
		}
	})
	t.Run("a decision part", func(t *testing.T) {
		f := newHeldFixture(t)
		s := newFedTermSession(t, f.testEnv, "silent", 80, 24)
		holedWithACopyDue(t, f.testEnv, s, rand.New(rand.NewPCG(1553, 1554)), func() { f.openWithContext(t, "q1") })
		if v, _, _ := f.srv.ledger.OutputVerdicts(t.Context(), 1); v[ledger.PartContext] != verdictPending {
			t.Fatalf("the context written with the index held: %v", v)
		}
		f.srv.settleDecisionParts(t.Context())
		if s.due() {
			t.Fatal("the settle left the copy due")
		}
		waitUntil(t, "the context settled", func() bool {
			f.srv.settleDecisionParts(t.Context())
			v, _, _ := f.srv.ledger.OutputVerdicts(t.Context(), 1)
			return v[ledger.PartContext] != verdictPending
		})
	})
	t.Run("the check that never waits", func(t *testing.T) {
		e := termEnv(t, 4096)
		s := newFedTermSession(t, e, "silent", 80, 24)
		// The server's own settles wait for the guard's turn, held here: the
		// copy is the check's to make.
		g := e.srv.copyCheck
		if err := g.takeTurn(context.Background()); err != nil {
			t.Fatal(err)
		}
		defer g.giveTurn()
		holedWithACopyDue(t, e, s, rand.New(rand.NewPCG(1555, 1556)), nil)
		if !s.due() {
			t.Fatal("the copy was made before the check: the test proves nothing")
		}
		if v := g.JudgeNow(context.Background(), own, false); v != verdictPending {
			t.Fatalf("with the source holed: %s", v)
		}
		if s.due() {
			t.Fatal("the check that never waits left the copy due")
		}
	})
}

// turnHeld says a waiting check holds the guard's turn.
func turnHeld(g *outputGuard) bool { return len(g.turnSlot()) == 1 }

// A waiting check whose context ends while another holds the turn returns
// at once, pending: the first, its capture waiting for a model whose pump
// is held at the feeder's seam, keeps the turn meanwhile.
func TestACheckWaitingForItsTurnReturnsWhenItsContextEnds(t *testing.T) {
	e := termEnv(t, 4096)
	s := newFedTermSession(t, e, "held", 80, 24)
	s.lines([]string{"a line of the session's own"}, 30)
	x := e.srv.outputs
	indexDrained(x)
	gate := make(chan struct{})
	var open sync.Once
	t.Cleanup(func() { open.Do(func() { close(gate) }) })
	entered := make(chan struct{}, 1)
	hold := func(string) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-gate
	}
	e.srv.termText.beforeFeed.Store(&hold)
	if err := s.proc.Print("held here\r\n"); err != nil {
		t.Fatal(err)
	}
	<-entered
	g := e.srv.copyCheck
	text := "words of a person's own, long enough to be judged"
	first := make(chan string, 1)
	go func() { first <- g.Check(context.Background(), text) }()
	waitUntil(t, "the first check holding the turn", func() bool { return turnHeld(g) })
	ctx, cancel := context.WithCancel(context.Background())
	second := make(chan string, 1)
	go func() { second <- g.Check(ctx, text) }()
	cancel()
	select {
	case v := <-second:
		if v != verdictPending {
			t.Fatalf("the second check, its context ended: %s", v)
		}
	case <-time.After(testWait):
		t.Fatal("the second check did not return while the first held the turn")
	}
	select {
	case v := <-first:
		t.Fatalf("the first check returned with the model held: %s", v)
	default:
	}
	if err := g.takeTurn(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("the turn taken with the second's context: %v", err)
	}
	e.srv.termText.beforeFeed.Store(nil)
	open.Do(func() { close(gate) })
	<-first
}

// The status's sentences follow the sessions: each, set by a check, goes
// when its cause does, with no further check: the copy waiting for the
// index once the session's own write takes it, or the session's removal;
// the model that could not be followed once its session is removed or its
// terminal starts again.
func TestTheStatusFollowsTheSessionsNotTheLastCheck(t *testing.T) {
	waiting := func(t *testing.T) (*testEnv, *fedSession) {
		e := termEnv(t, 4096)
		s := newFedTermSession(t, e, "waits", 80, 24)
		sub := s.attach()
		r := rand.New(rand.NewPCG(1557, 1558))
		lines, _ := passageLines(r, 300, 70)
		s.lines(lines, 30)
		x := e.srv.outputs
		indexDrained(x)
		release := holdIndex(t, x)
		x.mu.Lock()
		x.maxQueued = 64 << 10
		x.mu.Unlock()
		x.feed("ring:other", []byte(words(r, 64<<10)), 1<<20)
		s.resize(sub, 60, 24)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if v := e.srv.copyCheck.Check(ctx, "words of a person's own, long enough to be judged"); v != verdictPending {
			t.Fatalf("with the copy due and no room: %s", v)
		}
		if x.state() != termWaitingWords {
			t.Fatalf("the status: %q", x.state())
		}
		release()
		indexDrained(x)
		x.mu.Lock()
		x.maxQueued = defaultMaxQueued
		x.mu.Unlock()
		return e, s
	}
	failed := func(t *testing.T) (*testEnv, *fedSession) {
		e := termEnv(t, 4096)
		s := newFedTermSession(t, e, "failed", 80, 24)
		sub := s.attach()
		s.lines([]string{"a line of the session's own before the resize"}, 30)
		indexDrained(e.srv.outputs)
		s.resize(sub, 70, 24)
		fault := func(string) { panic("a fault of the test's") }
		e.srv.termText.beforeWhole.Store(&fault)
		s.lines([]string{"a line that makes the copy"}, 2)
		e.srv.termText.beforeWhole.Store(nil)
		if now, _ := judgeBoth(e, "words of a person's own, long enough to be judged"); now != verdictPending {
			t.Fatalf("with the model failed: %s", now)
		}
		if e.srv.outputs.state() != termFailedWords {
			t.Fatalf("the status: %q", e.srv.outputs.state())
		}
		return e, s
	}
	removed := func(e *testEnv, s *fedSession) {
		s.proc.End(0)
		e.srv.registry.Remove(s.l.Info().ID)
	}
	for _, c := range []struct {
		name string
		set  func(*testing.T) (*testEnv, *fedSession)
		gone func(*testEnv, *fedSession)
	}{
		{"waiting, the copy taken at a write", waiting, func(e *testEnv, s *fedSession) { s.print("one more line\r\n") }},
		{"waiting, the session removed", waiting, removed},
		{"could not be followed, the session removed", failed, removed},
		{"could not be followed, the terminal started again", failed, func(e *testEnv, s *fedSession) {
			e.srv.termText.Renewed("term:" + s.l.Info().ID)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			e, s := c.set(t)
			c.gone(e, s)
			indexDrained(e.srv.outputs)
			if st := e.srv.outputs.state(); st != "" {
				t.Fatalf("the status once the cause is gone: %q", st)
			}
		})
	}
}

// A check's note for the status is let go where the session's copy was taken
// or its terminal started again after the check saw the cause: a check whose
// own capture took the copy, cancelled before the index took it, leaves no
// sentence once it is taken; a model's failure seen before a renewal leaves
// none after it.
func TestANoteOlderThanTheCopyOrRenewalThatAnsweredItIsNotKept(t *testing.T) {
	t.Run("a copy taken, then the check cancelled", func(t *testing.T) {
		e := termEnv(t, 4096)
		s := newFedTermSession(t, e, "copied", 80, 24)
		sub := s.attach()
		r := rand.New(rand.NewPCG(1561, 1562))
		lines, _ := passageLines(r, 300, 70)
		s.lines(lines, 30)
		x := e.srv.outputs
		indexDrained(x)
		release := holdIndex(t, x)
		s.resize(sub, 60, 24)
		if !s.due() {
			t.Fatal("the resize made no copy due")
		}
		g := e.srv.copyCheck
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		g.afterCapture = func(round int, due bool) {
			if round == 0 && due {
				// The round took the copy (the index's worker held, its queue
				// with room) and says due; the check ends before the index
				// has taken it.
				cancel()
			}
		}
		if v := g.Check(ctx, "words of a person's own, long enough to be judged"); v != verdictPending {
			t.Fatalf("a check cancelled after its round took the copy: %s", v)
		}
		g.afterCapture = nil
		if s.due() {
			t.Fatal("the check's round did not take the copy: the test proves nothing")
		}
		release()
		indexDrained(x)
		if st := x.state(); st != "" {
			t.Fatalf("the status once the copy is indexed: %q", st)
		}
	})
	t.Run("a renewal before a could-not-be-followed note", func(t *testing.T) {
		e := termEnv(t, 4096)
		s := newFedTermSession(t, e, "renewed", 80, 24)
		sub := s.attach()
		s.lines([]string{"a line of the session's own before the resize"}, 30)
		indexDrained(e.srv.outputs)
		s.resize(sub, 70, 24)
		fault := func(string) { panic("a fault of the test's") }
		e.srv.termText.beforeWhole.Store(&fault)
		s.lines([]string{"a line that makes the copy"}, 2)
		e.srv.termText.beforeWhole.Store(nil)
		if c, ok := s.l.CaptureTerm(context.Background(), false, 2, indexMatch, foldedLen, foldedLen); !ok || !c.Failed {
			t.Fatalf("the model was not dropped: %+v", c)
		}
		g := e.srv.copyCheck
		name := "term:" + s.l.Info().ID
		var once sync.Once
		renewed := make(chan struct{})
		renew := func(n string, failed bool) {
			if n == name && failed {
				// Between the check's read of the failed model and its note:
				// the terminal starts again.
				once.Do(func() {
					e.srv.termText.Renewed(name)
					close(renewed)
				})
			}
		}
		g.beforeNote.Store(&renew)
		defer g.beforeNote.Store(nil)
		indexDrained(e.srv.outputs)
		if v := g.JudgeNow(context.Background(), "words of a person's own, long enough to be judged", false); v != verdictPending {
			t.Fatalf("with the model failed: %s", v)
		}
		select {
		case <-renewed:
		default:
			t.Fatal("the check noted nothing: the test proves nothing")
		}
		if st := e.srv.outputs.state(); st != "" {
			t.Fatalf("the status after a renewal the note was older than: %q", st)
		}
	})
}

// A session removed while a check that ends pending for its copy is still
// running leaves no sentence behind: what the check notes after the
// removal is let go again.
func TestASessionRemovedDuringACheckLeavesNoStatus(t *testing.T) {
	e := termEnv(t, 4096)
	s := newFedTermSession(t, e, "removed", 80, 24)
	sub := s.attach()
	r := rand.New(rand.NewPCG(1559, 1560))
	lines, _ := passageLines(r, 300, 70)
	s.lines(lines, 30)
	x := e.srv.outputs
	indexDrained(x)
	release := holdIndex(t, x)
	x.mu.Lock()
	x.maxQueued = 64 << 10
	x.mu.Unlock()
	x.feed("ring:other", []byte(words(r, 64<<10)), 1<<20)
	s.resize(sub, 60, 24)
	g := e.srv.copyCheck
	ctx, cancel := context.WithCancel(context.Background())
	g.afterCapture = func(round int, due bool) {
		if round == 0 && due {
			// Between the round's read and its note: the session removed,
			// and the check's time ended.
			s.proc.End(0)
			e.srv.registry.Remove(s.l.Info().ID)
			cancel()
		}
	}
	if v := g.Check(ctx, "words of a person's own, long enough to be judged"); v != verdictPending {
		t.Fatalf("with the copy due and no room: %s", v)
	}
	g.afterCapture = nil
	release()
	indexDrained(x)
	x.mu.Lock()
	x.maxQueued = defaultMaxQueued
	x.mu.Unlock()
	if st := x.state(); st != "" {
		t.Fatalf("the status once the session is removed: %q", st)
	}
}
