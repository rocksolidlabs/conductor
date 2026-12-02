package xterm

import (
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// M3 (RULING-T12): a hard bound of work for every call. The gated worst
// chunks and resizes stay under it with room; one call of each kind of work
// that passes it gives the model up, which then holds next to nothing and
// takes no more bytes, and the call returns within the gates' time
// (XTERM_PERF_GATE=1; reported otherwise).

// giveUpTime is what a call that meets the bound may take: the gated cases
// may take U4's 250 ms each and stay under the bound with room, so the bound
// is past 250 ms of work; a call that meets it ends within a second, under
// the 1.5 s stated for the repeat with a link pen (RULING-T9, Q1).
const giveUpTime = time.Second

// TestTheGatedCasesStayUnderTheBound: every worst chunk of U4 and the resizes
// of a full history at the largest size cost under half of WorkBound,
// but the repeat with a link pen (RULING-T9's stated 1.07 s), which may end
// at the bound instead.
func TestTheGatedCasesStayUnderTheBound(t *testing.T) {
	if testing.Short() || raceOn {
		t.Skip("builds a full history at 500 x 500")
	}
	base := fullAtLargest()
	most := 0
	for _, c := range worstCases() {
		m := base.clone()
		m.Write([]byte(c.setup))
		start := time.Now()
		m.Write([]byte(c.chunk))
		d := time.Since(start)
		t.Logf("%-40s %10d units %10v %5.2f ns a unit, usable %v", c.name, m.work, d, float64(d.Nanoseconds())/float64(max(m.work, 1)), m.Usable())
		if c.name == "repeat with a link" {
			continue
		}
		most = max(most, m.work)
		if !m.Usable() || m.work > WorkBound/2 {
			t.Errorf("%s: %d units of %d, usable %v", c.name, m.work, WorkBound, m.Usable())
		}
	}
	m := base.clone()
	for _, sz := range [][2]int{{250, 500}, {500, 500}, {2, 500}, {500, 2}, {500, 500}} {
		start := time.Now()
		m.Resize(sz[0], sz[1])
		d := time.Since(start)
		t.Logf("resize to %3d x %3d %29d units %10v", sz[0], sz[1], m.work, d)
		most = max(most, m.work)
		if !m.Usable() || m.work > WorkBound/2 {
			t.Errorf("resize to %d x %d: %d units of %d", sz[0], sz[1], m.work, WorkBound)
		}
	}
	t.Logf("the most a gated case costs: %d units, %.1f%% of the bound", most, 100*float64(most)/WorkBound)
}

// kinds are a call of each kind of work that passes the bound: one write of
// many chunks' worth (the session's own chunks stay under it: above). The
// characters a write parses and prints cost 8 units each, bounded by the
// write's own length; a resize and the check's reads cannot reach the bound
// at the largest size (the costliest resize is under half of it) and are
// shown with a bound of the test's own (TestAResizeAndAReadGiveUpAtTheBound).
func kinds() []worst {
	many := func(seq string, n int) string { return strings.Repeat(seq, n) }
	return []worst{
		{"cells: erases in a colour", "\x1b[41m", many("\x1b[2J", 400_000)},
		{"cells: characters inserted and deleted", "\x1b[H" + strings.Repeat("x", 500), many("\x1b[500@\x1b[500P", 1_400_000)},
		{"cells: repeats", "", many("a\x1b["+huge+"b", 20_000)},
		{"lines: inserted and deleted", "\x1b[H", many("\x1b[500L\x1b[500M", 40_000)},
		{"lines: line feeds in a region", "\x1b[2;499r\x1b[499;1H", many("\n", 400_000)},
		{"markers: a repeat with a link", "\x1b]8;;http://example.com\x1b\\", many("a\x1b["+huge+"b", 2000)},
		{"tab stops", "", many("\x1b[500I\x1b[500Z", 300_000)},
	}
}

// TestEachKindOfWorkGivesUpAtTheBound: one call of each kind passes the
// bound, and the model gives up: no more bytes taken, what it held let go,
// why said; the call returns within the gate's time.
func TestEachKindOfWorkGivesUpAtTheBound(t *testing.T) {
	if testing.Short() || raceOn {
		t.Skip("builds a full history at 500 x 500")
	}
	gate := os.Getenv("XTERM_PERF_GATE") == "1"
	base := fullAtLargest()
	for _, k := range kinds() {
		m := base.clone()
		m.Write([]byte(k.setup))
		if !m.Usable() {
			t.Fatalf("%s: unusable before", k.name)
		}
		chunk := []byte(k.chunk)
		start := time.Now()
		m.Write(chunk)
		d := time.Since(start)
		t.Logf("%-42s %10v, %5.2f ns a unit: %s", k.name, d, float64(d.Nanoseconds())/float64(WorkBound), m.WhyUnusable())
		if m.Usable() || !strings.Contains(m.WhyUnusable(), "a write past its bound of work") {
			t.Errorf("%s: usable %v, why %q", k.name, m.Usable(), m.WhyUnusable())
			continue
		}
		if gate && d > giveUpTime {
			t.Errorf("%s: the call took %v, past %v", k.name, d, giveUpTime)
		}
		heldAfterGivingUp(t, k.name, m)
	}
}

// heldAfterGivingUp: a model that gave up holds next to nothing, takes no
// more bytes, answers every call, and its written state is None.
func heldAfterGivingUp(t *testing.T, name string, m *Terminal) {
	t.Helper()
	if c := m.SnapshotCost(); c > ScreensAllowance/8 {
		t.Errorf("%s: a model that gave up still holds %d bytes", name, c)
	}
	_, _, changed := m.HistoryState()
	m.Write([]byte("more output\r\n"))
	if lineText(m.normal.lines.get(0)) != "" {
		t.Errorf("%s: a model that gave up took bytes", name)
	}
	if n, a := m.Capture(2, 64, func(s string) int { return len(s) }); n != nil || a != nil {
		t.Errorf("%s: Capture answered %d lines", name, len(n)+len(a))
	}
	m.HistoryRows(0, 1<<40, func(string, bool) { t.Errorf("%s: HistoryRows read a row", name) })
	if res := m.Snapshot().Serialize(0, 5000); res.Outcome != None || len(res.Bytes) != 0 {
		t.Errorf("%s: Serialize answered %v with %d bytes", name, res.Outcome, len(res.Bytes))
	}
	m.Resize(80, 24)
	if _, _, c := m.HistoryState(); c < changed || m.Usable() {
		t.Errorf("%s: usable again after a resize", name)
	}
}

// TestAResizeAndAReadGiveUpAtTheBound: a resize and the check's reads count
// their work the same way. At the largest size a resize costs well under the
// bound (above), so a bound of the test's own shows the step.
func TestAResizeAndAReadGiveUpAtTheBound(t *testing.T) {
	mk := func() *Terminal {
		m := New(Options{Cols: 200, Rows: 50, Scrollback: 5000})
		var b strings.Builder
		for i := 0; i < 3000; i++ {
			fmt.Fprintf(&b, "%06d %ś̂\r\n", i, strings.Repeat("wrapped words ", 30))
		}
		writeChunks(m, b.String())
		if !m.Usable() {
			t.Fatal("unusable before")
		}
		m.workBound = 100_000
		return m
	}
	m := mk()
	m.Resize(37, 50)
	if m.Usable() || !strings.Contains(m.WhyUnusable(), "a resize past its bound of work") {
		t.Fatalf("a resize past the bound: usable %v, why %q", m.Usable(), m.WhyUnusable())
	}
	heldAfterGivingUp(t, "a resize", m)

	m = mk()
	if n, _ := m.Capture(1<<30, 1<<30, func(s string) int { return len(s) }); n != nil {
		t.Fatalf("a read past the bound answered %d lines", len(n))
	}
	if m.Usable() || !strings.Contains(m.WhyUnusable(), "a read of the history past its bound of work") {
		t.Fatalf("a read past the bound: usable %v, why %q", m.Usable(), m.WhyUnusable())
	}
	heldAfterGivingUp(t, "a read", m)

	m = mk()
	rows := 0
	m.HistoryRows(0, 1<<40, func(string, bool) { rows++ })
	if m.Usable() || rows == 0 || rows >= 3000 {
		t.Fatalf("HistoryRows past the bound: usable %v after %d rows", m.Usable(), rows)
	}
	heldAfterGivingUp(t, "HistoryRows", m)

	// Under the bound nothing changes: the same read with the bound of the
	// package answers every line the history holds (rows of three each).
	m = mk()
	m.workBound = 0
	if n, _ := m.Capture(1<<30, 1<<30, func(s string) int { return len(s) }); len(n) < 5000/3 || !m.Usable() {
		t.Fatalf("a read under the bound: %d lines, usable %v", len(n), m.Usable())
	}
}

// TestAPanicThatIsNotTheBoundsGoesOn: a call that unwinds for another reason
// is not taken for the bound (the caller's own panic in a read's callback).
func TestAPanicThatIsNotTheBoundsGoesOn(t *testing.T) {
	m := New(Options{Cols: 20, Rows: 4, Scrollback: 10})
	writeChunks(m, strings.Repeat("row\r\n", 10))
	func() {
		defer func() {
			if r := recover(); r != "the caller's" {
				t.Fatalf("recovered %v", r)
			}
		}()
		m.HistoryRows(0, 10, func(string, bool) { panic("the caller's") })
	}()
	if !m.Usable() || m.workLimit != 0 {
		t.Fatalf("usable %v, limit %d after the caller's panic", m.Usable(), m.workLimit)
	}
}

// TestASnapshotAtTheTablesBounds: what a snapshot copies beside the lines'
// headers (a fixed number: the history and the screens) is the links' table
// and the index of their markers, whose sizes depend on what was printed.
// Each is held to its bound (maxLinks links, maxMarkers markers), so a
// snapshot's work is bounded; taken with the tables as full as the budget
// lets a session make them, its time is said, and gated at 40 ms
// (XTERM_PERF_GATE=1): one attach's hold of the model's lock, at a history
// of some 45,000 distinct links.
func TestASnapshotAtTheTablesBounds(t *testing.T) {
	if testing.Short() || raceOn {
		t.Skip("fills the links' table")
	}
	m := New(Options{Cols: 500, Rows: 500, Scrollback: 5000})
	var b strings.Builder
	id := 0
	for r := 0; r < 6000; r++ {
		for k := 0; k < 60; k++ {
			fmt.Fprintf(&b, "\x1b]8;id=%d;http://example.com/%d\x1b\\x\x1b]8;;\x1b\\", id%(maxLinks+100), id%(maxLinks+100))
			id++
		}
		b.WriteString("\r\n")
		if b.Len() > 1<<20 {
			writeChunks(m, b.String())
			b.Reset()
		}
	}
	writeChunks(m, b.String())
	links, markers := len(m.lt.byNum), m.lt.markers
	best := time.Hour
	for i := 0; i < 5; i++ {
		start := time.Now()
		_ = m.Snapshot()
		best = min(best, time.Since(start))
	}
	t.Logf("a snapshot with %d links (bound %d) and %d markers (bound %d): %v", links, maxLinks, markers, maxMarkers, best)
	if markers < maxMarkers/4 {
		t.Errorf("the markers reached %d of %d: the test does not fill them", markers, maxMarkers)
	}
	if os.Getenv("XTERM_PERF_GATE") == "1" && best > 40*time.Millisecond {
		t.Errorf("a snapshot at the tables' bounds took %v, past 40 ms", best)
	}
}

// TestANarrowingThroughALongWrappedLineCountsWhatItDoes: a narrowing walks
// a wrapped line's rows once, and what it allocates for them it counts
// before it allocates. One letter repeated to fill a whole history of 3
// columns and one row (one wrapped line, the cursor on it), then a narrowing
// to 2 columns: at the session's own largest history the call allocates in
// proportion to the rows and counts what it does, the cursor on the line (the
// narrowing leaves it as it is) or below it (the narrowing wraps it again);
// with a history of 100,000 it returns within the gate's time
// (XTERM_PERF_GATE=1; reported otherwise) or gives the model up at the bound.
func TestANarrowingThroughALongWrappedLineCountsWhatItDoes(t *testing.T) {
	gate := os.Getenv("XTERM_PERF_GATE") == "1"
	for _, c := range []struct {
		name       string
		scrollback int
		after      string
	}{
		{"the session's largest history", 5000, ""},
		{"the session's largest history, the cursor below the line", 5000, "\r\n"},
		{"a history of 100,000", 100_000, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.scrollback > 5000 && (testing.Short() || raceOn) {
				t.Skip("a history of 100,000 lines")
			}
			m := New(Options{Cols: 3, Rows: 1, Scrollback: c.scrollback})
			m.Write([]byte("x\x1b[" + strconv.Itoa(3*(c.scrollback+1)-1) + "b" + c.after))
			rows := m.normal.lines.length
			if rows != c.scrollback+1 || !m.Usable() {
				t.Fatalf("%d rows, usable %v", rows, m.Usable())
			}
			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			start := time.Now()
			m.Resize(2, 1)
			d := time.Since(start)
			runtime.ReadMemStats(&after)
			allocated := after.TotalAlloc - before.TotalAlloc
			t.Logf("%d rows: %v, %d units (%.2f ns a unit), %d bytes allocated, usable %v", rows, d, m.work, float64(d.Nanoseconds())/float64(max(m.work, 1)), allocated, m.Usable())
			if m.Usable() && m.work > WorkBound {
				t.Errorf("%d units past the bound and still usable", m.work)
			}
			// The rows wrapped again are new lines of their cells.
			if limit := uint64(512*rows + 1<<20); allocated > limit {
				t.Errorf("the narrowing allocated %d bytes for %d rows, past %d", allocated, rows, limit)
			}
			if gate && d > giveUpTime {
				t.Errorf("the narrowing took %v, past %v", d, giveUpTime)
			}
		})
	}
}
