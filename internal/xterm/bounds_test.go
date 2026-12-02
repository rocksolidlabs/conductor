package xterm

import (
	"fmt"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// checkInvariants holds what every state the model reaches keeps: the
// cursor and the lines where xterm keeps them, every line there, and the
// budget spent within the budget and equal to what a count gives.
func checkInvariants(t testing.TB, m *Terminal) {
	t.Helper()
	for _, b := range []*buffer{m.normal, m.alt} {
		if b != m.active && b == m.alt {
			continue
		}
		// The cursor's column can pass the last one: a character of no
		// width that joins nothing, printed with the cursor waiting past
		// the last column, moves it one further each time (xterm's print).
		if b.x < 0 || b.y < 0 || b.y >= m.rows {
			t.Fatalf("cursor %d,%d outside %dx%d", b.x, b.y, m.cols, m.rows)
		}
		if b.ybase < 0 || b.ybase+m.rows > b.lines.length || b.lines.length > b.lines.maxLength {
			t.Fatalf("ybase %d, %d lines of %d, %d rows", b.ybase, b.lines.length, b.lines.maxLength, m.rows)
		}
		for i := 0; i < b.lines.length; i++ {
			l := b.lines.get(i)
			if l == nil || l.length < m.cols || len(l.data) > l.length*cellSize {
				t.Fatalf("line %d of %d: %v", i, b.lines.length, l == nil)
			}
		}
		for i := 1; i < len(b.markers); i++ {
			if b.markers[i-1].pos > b.markers[i].pos {
				t.Fatalf("markers out of order")
			}
		}
	}
	if m.used > m.maxBytes {
		t.Fatalf("the budget spent %d over %d", m.used, m.maxBytes)
	}
	used := m.used
	m.recount()
	if m.used != used {
		t.Fatalf("the budget spent %d, counted %d", used, m.used)
	}
}

// lineText is a line's characters, an empty cell a space.
func lineText(l *line) string {
	var b strings.Builder
	for c := 0; c < l.length; c += max(l.getWidth(c), 1) {
		if s := l.getString(c); s != "" {
			b.WriteString(s)
		} else {
			b.WriteByte(' ')
		}
	}
	return strings.TrimRight(b.String(), " ")
}

func writeChunks(m *Terminal, s string) {
	for len(s) > 0 {
		n := min(len(s), 16<<10)
		m.Write([]byte(s[:n]))
		s = s[n:]
	}
}

// TestTheBudgetHoldsForEachKind fills each kind of thing the model keeps
// beside the screens to the budget: what it says leaves first leaves first,
// the screen never does, and the budget holds.
func TestTheBudgetHoldsForEachKind(t *testing.T) {
	const budget = 1 << 20
	t.Run("lines above the screen", func(t *testing.T) {
		m := New(Options{Cols: 200, Rows: 50, Scrollback: 5000, MaxBytes: budget})
		var b strings.Builder
		const total = 8000
		for i := 0; i < total; i++ {
			fmt.Fprintf(&b, "%06d %s\r\n", i, strings.Repeat("ab", 90))
		}
		writeChunks(m, b.String())
		checkInvariants(t, m)
		nb := m.normal
		if nb.ybase == 0 || nb.ybase >= 5000 {
			t.Fatalf("history of %d lines: the budget should keep some and not all", nb.ybase)
		}
		// The oldest left first: what is kept is the newest, in order, up to
		// the screen.
		first := total - (nb.lines.length - 1) // the screen's last row is the empty one after the last line
		for i := 0; i < nb.lines.length-1; i++ {
			want := fmt.Sprintf("%06d", first+i)
			if got := lineText(nb.lines.get(i)); !strings.HasPrefix(got, want) {
				t.Fatalf("line %d reads %.10q, want %s", i, got, want)
			}
		}
		if !slices.Contains(m.over, "memory") {
			t.Fatalf("the state does not say lines left for memory: %v", m.over)
		}
	})
	t.Run("marks on every cell", func(t *testing.T) {
		m := New(Options{Cols: 80, Rows: 24, Scrollback: 100, MaxBytes: budget})
		mark := strings.Repeat("́", 40)
		writeChunks(m, strings.Repeat("e"+mark, 80*24))
		checkInvariants(t, m)
		if !slices.Contains(m.over, "combining marks") {
			t.Fatalf("marks past a cell's bound are not said: %v", m.over)
		}
		if got := len([]rune(m.normal.lines.get(0).getString(0))); got != maxCombined {
			t.Fatalf("a cell holds %d code points, want %d", got, maxCombined)
		}
	})
	t.Run("thousands of distinct long links", func(t *testing.T) {
		m := New(Options{Cols: 80, Rows: 24, Scrollback: 5000, MaxBytes: budget})
		var b strings.Builder
		for i := 0; i < 4000; i++ {
			fmt.Fprintf(&b, "\x1b]8;id=%d;http://example.com/%s/%d\x1b\\link\x1b]8;;\x1b\\\r\n", i, strings.Repeat("p", 1500), i)
		}
		writeChunks(m, b.String())
		checkInvariants(t, m)
		if !slices.Contains(m.over, "links") && !slices.Contains(m.over, "memory") {
			t.Fatalf("links past the budget are not said: %v", m.over)
		}
	})
	t.Run("a title", func(t *testing.T) {
		m := New(Options{Cols: 80, Rows: 24, Scrollback: 0, MaxBytes: 4 << 10})
		writeChunks(m, "\x1b]2;"+strings.Repeat("t", 8000)+"\x07")
		checkInvariants(t, m)
		if m.title != "" || !slices.Contains(m.over, "title") {
			t.Fatalf("a title past the budget kept (%d bytes), said %v", len(m.title), m.over)
		}
	})
	t.Run("overwrites without scrolling", func(t *testing.T) {
		m := New(Options{Cols: 200, Rows: 50, Scrollback: 5000, MaxBytes: budget})
		var b strings.Builder
		for k := 0; k < 30; k++ {
			b.WriteString("\x1b[H")
			for r := 0; r < 50; r++ {
				fmt.Fprintf(&b, "\x1b[%d;1H\x1b[4:%dm\x1b]8;;http://example.com/%d/%d\x1b\\%s\x1b]8;;\x1b\\", r+1, 1+k%5, k, r, strings.Repeat("ó", 199))
			}
		}
		writeChunks(m, b.String())
		checkInvariants(t, m)
		used := m.used
		writeChunks(m, b.String())
		checkInvariants(t, m)
		if m.used > used+used/10 {
			t.Fatalf("overwriting the screen grew the budget spent from %d to %d", used, m.used)
		}
	})
}

// TestTheFootprintStaysUnderTheBudget measures the heap a terminal holds at
// its bound against the budget and the screens' allowance at its size.
func TestTheFootprintStaysUnderTheBudget(t *testing.T) {
	const budget = 4 << 20
	const cols, rows = 300, 60
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	m := New(Options{Cols: cols, Rows: rows, Scrollback: 5000, MaxBytes: budget})
	var b strings.Builder
	for i := 0; i < 6000; i++ {
		fmt.Fprintf(&b, "\x1b[3%d;4:2m%06d\x1b]8;id=%d;http://example.com/%d\x1b\\%s\x1b]8;;\x1b\\ é̂ %s\x1b[0m\r\n", i%8, i, i, i, strings.Repeat("w", 100), strings.Repeat("日", 90))
	}
	writeChunks(m, b.String())
	writeChunks(m, "\x1b[H"+strings.Repeat("a"+strings.Repeat("́", 40), cols*rows/2))
	checkInvariants(t, m)
	runtime.GC()
	runtime.ReadMemStats(&after)
	held := int64(after.HeapAlloc) - int64(before.HeapAlloc)
	screens := int64(2 * rows * (cols*cellSize*4 + lineBytes))
	allowed := int64(budget) + screens + 1<<20 // the parser's buffers, the circular arrays, the maps' overhead
	t.Logf("held %d bytes: budget %d, screens %d, spent %d", held, budget, screens, m.used)
	if held > allowed {
		t.Fatalf("the terminal holds %d bytes, past %d", held, allowed)
	}
	runtime.KeepAlive(m)
}

// TestErasedLinesKeepNoMapStorageTheBudgetDoesNotCount: a line's maps
// (extended attributes, combined characters) are let go where their charge
// is given back. A row of 500 underlined letters (each an extended
// attribute), erased and fed into a history of 5,000 lines, 5,000 times: the
// heap the terminal then holds (allocated bytes after a collection) stays
// within its budget and the screens.
func TestErasedLinesKeepNoMapStorageTheBudgetDoesNotCount(t *testing.T) {
	const cols, rows = 500, 1
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	m := New(Options{Cols: cols, Rows: rows, Scrollback: 5000})
	row := "\x1b[4m" + strings.Repeat("é", cols) + "\x1b[0m\x1b[2J\r\n"
	var b strings.Builder
	for i := 0; i < 5000; i++ {
		b.WriteString(row)
	}
	writeChunks(m, b.String())
	checkInvariants(t, m)
	runtime.GC()
	runtime.ReadMemStats(&after)
	held := int64(after.HeapAlloc) - int64(before.HeapAlloc)
	screens := int64(2 * rows * (cols*cellSize*4 + lineBytes))
	allowed := int64(DefaultMaxBytes) + screens + 1<<20
	t.Logf("held %d bytes: spent %d of the budget's %d, screens %d", held, m.used, DefaultMaxBytes, screens)
	if held > allowed {
		t.Fatalf("the terminal holds %d bytes, past %d", held, allowed)
	}
	runtime.KeepAlive(m)
}

// The worst chunks a program can send, each 16 KiB, at the largest size a
// session can have (500 x 500) with a full history: the work one may cost.

func worstChunk(seq string) string {
	var b strings.Builder
	for b.Len()+len(seq) <= 16<<10 {
		b.WriteString(seq)
	}
	return b.String()
}

type worst struct {
	name, setup, chunk string
}

func worstCases() []worst {
	return []worst{
		{"repeat", "", worstChunk("a\x1b[" + huge + "bb\x1b[" + huge + "b")},
		{"repeat with a link", "\x1b]8;;http://example.com\x1b\\", worstChunk("a\x1b[" + huge + "b")},
		{"repeat under insert mode", "\x1b[4h", worstChunk("a\x1b[" + huge + "bb\x1b[" + huge + "b")},
		{"repeat in a region", "\x1b[2;400r\x1b[100;1H", worstChunk("a\x1b[" + huge + "bb\x1b[" + huge + "b")},
		{"erase in a colour", "\x1b[41m", worstChunk("\x1b[2J")},
		{"selective erase over protected cells", "\x1b[1\"q" + strings.Repeat("p", 500*250) + "\x1b[0\"q", worstChunk("\x1b[?2J")},
		{"erase to the cursor", "\x1b[500;499H", worstChunk("\x1b[1K\x1b[1J")},
		{"lines inserted and deleted", "\x1b[H", worstChunk("\x1b[500L\x1b[500M")},
		{"scroll up and down in a region", "\x1b[2;499r", worstChunk("\x1b[500S\x1b[500T")},
		{"screen alignment", "", worstChunk("\x1b#8")},
		{"reverse index at the top", "\x1b[H", worstChunk("\x1bM")},
		{"characters inserted and deleted", "\x1b[H", worstChunk("\x1b[500@\x1b[500P")},
		{"printing under insert mode", "\x1b[4h\x1b[H", worstChunk("x")},
		{"combining marks", "", worstChunk("é̂̃")},
		{"line feeds in a region", "\x1b[2;499r\x1b[499;1H", worstChunk("\n")},
		{"tabs", "", worstChunk("\x1b[500I\x1b[500Z")},
		{"distinct links", "", worstChunk(fmt.Sprintf("\x1b]8;id=%s;http://example.com/%s\x1b\\x", "i", strings.Repeat("u", 40)))},
		{"wide characters at the edge", "", worstChunk("\x1b[499G日")},
		{"erase characters", "\x1b[H", worstChunk("\x1b[500X")},
	}
}

func fullAtLargest() *Terminal {
	m := New(Options{Cols: 500, Rows: 500, Scrollback: 5000})
	var b strings.Builder
	for i := 0; i < 5600; i++ {
		fmt.Fprintf(&b, "\x1b[3%dm%06d %s\x1b[0m\r\n", i%8, i, strings.Repeat("hist ", 98))
	}
	writeChunks(m, b.String())
	return m
}

// TestTheWorstChunksAreBounded runs each worst chunk once and the resize of
// a full history back and forth, and reports the time each took. With
// XTERM_PERF_GATE=1 a step past 250 ms fails (a gate for a quiet machine; on a
// loaded one the numbers are reported, not judged); a chunk that ends at the
// bound of work (the repeat with a link) is held to the gate of a call that
// gives up, 1 s.
func TestTheWorstChunksAreBounded(t *testing.T) {
	if testing.Short() || raceOn {
		t.Skip("builds a full history at 500 x 500")
	}
	gate := os.Getenv("XTERM_PERF_GATE") == "1"
	base := fullAtLargest()
	judge := func(name string, d time.Duration, m *Terminal) {
		limit := 250 * time.Millisecond
		if !m.Usable() {
			limit = giveUpTime
			name += " (ends at the bound of work)"
		}
		t.Logf("%-40s %v", name, d)
		if gate && d > limit {
			t.Errorf("%s took %v, past %v", name, d, limit)
		}
	}
	for _, c := range worstCases() {
		m := base.clone()
		m.Write([]byte(c.setup))
		start := time.Now()
		m.Write([]byte(c.chunk))
		judge(c.name, time.Since(start), m)
		checkInvariants(t, m)
	}
	m := base.clone()
	for _, sz := range [][2]int{{250, 500}, {500, 500}, {2, 500}, {500, 2}, {500, 500}} {
		start := time.Now()
		m.Resize(sz[0], sz[1])
		judge(fmt.Sprintf("resize to %d x %d", sz[0], sz[1]), time.Since(start), m)
		checkInvariants(t, m)
	}
}

// clone is a deep enough copy for a test to write to: a snapshot's lines
// share storage copy-on-write, so the clone writes its own.
func (t *Terminal) clone() *Terminal {
	c := t.Snapshot().t
	c.marks = nil
	c.lt.byKey = map[string]*linkEntry{}
	for _, e := range c.lt.byNum {
		if e.key != "" {
			c.lt.byKey[e.key] = e
		}
	}
	return c
}

func BenchmarkWorstChunk(b *testing.B) {
	base := fullAtLargest()
	for _, c := range worstCases() {
		b.Run(c.name, func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				m := base.clone()
				m.Write([]byte(c.setup))
				b.StartTimer()
				m.Write([]byte(c.chunk))
			}
		})
	}
}

// TestARepeatLeavesWhatItsCopiesLeave: a repeat leaves what its copies
// printed one by one leave (what xterm does), where the cell before the
// cursor is a plain, wide or combined character, and where a narrowing left
// there another character than the join holds: a wide one, or a lone mark
// that every copy joins. FuzzHistory found both of the last two printed
// copy by copy whatever the count (minutes a chunk); the largest count now
// takes the bounded path.
func TestARepeatLeavesWhatItsCopiesLeave(t *testing.T) {
	setups := []struct {
		name       string
		cols, rows int
		pre        string
		resize     []int
	}{
		{"a wide character a narrowing left before the cursor", 9, 4, "000\u11000", []int{5, 48}},
		{"a lone mark a narrowing left before the cursor", 9, 4, "\u05930", []int{1, 4}},
		{"a plain character", 9, 4, "ab", nil},
		{"a wide character", 9, 4, "\u65e5", nil},
		{"a wide character on an odd width", 7, 5, "x\u65e5", nil},
		{"a combined character", 10, 3, "e\u0301", nil},
		{"wide characters, then a narrowing", 12, 6, "\u65e5\u672c", []int{5, 6}},
	}
	for _, s := range setups {
		mk := func() *Terminal {
			m := New(Options{Cols: s.cols, Rows: s.rows, Scrollback: 20})
			m.Write([]byte(s.pre))
			if s.resize != nil {
				m.Resize(s.resize[0], s.resize[1])
			}
			return m
		}
		for _, n := range []int{1, 2, 7, 40, 41, 333, 1001, 5003} {
			a := mk()
			a.Write([]byte("\x1b[" + strconv.Itoa(n) + "b"))
			b := mk()
			bb := b.active
			text := []rune(bb.lines.get(bb.ybase + bb.y).getString(bb.x - int(propWidth(b.parser.precedingJoinState))))
			buf := make([]rune, 0, n*len(text))
			for i := 0; i < n; i++ {
				buf = append(buf, text...)
			}
			b.print(buf, 0, len(buf))
			b.parser.precedingJoinState = 0 // the CSI that carries a repeat ends the join
			if d := dumpDiff(dumpTerminal(b), dumpTerminal(a)); d != "" {
				t.Errorf("%s, REP %d: %s", s.name, n, d)
			}
		}
		// The largest count a repeat may carry before xterm cannot make it, at once.
		mk().Write([]byte("\x1b[" + strconv.Itoa(1<<28-1) + "b"))
	}
}
