package xterm

import (
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// selectionOf is what xterm.js's selection of every line of the active
// screen gives (selectLines over the buffer, then selectionText), made from
// HistoryRows and the screen's rows: the browser's spec holds it to xterm.js.
func selectionOf(t *Terminal) string {
	var lines []string
	join := false
	if t.active == t.normal {
		top, count, _ := t.HistoryState()
		t.HistoryRows(top, top+count, func(text string, continued bool) {
			if join && len(lines) > 0 {
				lines[len(lines)-1] += text
			} else {
				lines = append(lines, text)
			}
			join = continued
		})
	}
	var sb strings.Builder
	b := t.active
	from := 0
	if b == t.normal {
		from = b.ybase
	}
	for i := from; i < b.lines.length; i++ {
		l := b.lines.get(i)
		text := rowText(l, &sb)
		if i > 0 && l.wrapped && len(lines) > 0 {
			lines[len(lines)-1] += text
		} else {
			lines = append(lines, text)
		}
	}
	return strings.Join(lines, "\n")
}

func fill1(m *Terminal, s string) { m.Write([]byte(s)) }

func TestHistoryRowsGiveTheTextAndTheJoins(t *testing.T) {
	m := New(Options{Cols: 10, Rows: 3, Scrollback: 50})
	fill1(m, "one\r\ntwo  \u00a0x\r\n"+strings.Repeat("w", 25)+"\r\n\u65e5\u672c\r\ne\u0301nd\r\nlast\r\nscreen")
	top, count, _ := m.HistoryState()
	if top != 0 || count != 6 {
		t.Fatalf("top %d count %d", top, count)
	}
	var got []string
	m.HistoryRows(top, top+count, func(text string, continued bool) {
		got = append(got, fmt.Sprintf("%q %v", text, continued))
	})
	want := []string{`"one" false`, `"two   x" false`, `"wwwwwwwwww" true`, `"wwwwwwwwww" true`, `"wwwww" false`, "\"\u65e5\u672c\" false"}
	if !slices.Equal(got, want) {
		t.Fatalf("rows:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// Rows past those held are not given.
	n := 0
	m.HistoryRows(4, 100, func(string, bool) { n++ })
	if n != 2 {
		t.Fatalf("rows 5 to 100: %d given", n)
	}
}

func TestCaptureWalksBackOnlyAsFarAsItNeeds(t *testing.T) {
	m := New(Options{Cols: 10, Rows: 2, Scrollback: 100})
	fill1(m, "alpha\r\nbeta\r\n\r\n\r\n"+strings.Repeat("z", 35)+"\r\ngamma\r\nscreen one\r\nscreen two")
	bytes := func(s string) int { return len(strings.TrimSpace(s)) }
	normal, alt := m.Capture(2, 6, bytes)
	if alt != nil {
		t.Fatalf("alt %q with the normal screen up", alt)
	}
	// Walked back: gamma (5 bytes, one end), then the long line, which
	// brings the bytes past 6 in its last row: the two ends are gamma's and
	// the long line's start, reached by its rows' flags alone.
	want := []string{"zzzzz", "gamma", "screen one", "screen two"}
	if !slices.Equal(normal, want) {
		t.Fatalf("normal %q, want %q", normal, want)
	}
	// Past the bytes needed, rows are walked for their ends alone: blank
	// rows fold to nothing and the walk reaches over them.
	normal, _ = m.Capture(4, 20, bytes)
	if want := []string{"", "", strings.Repeat("z", 15), "gamma", "screen one", "screen two"}; !slices.Equal(normal, want) {
		t.Fatalf("over blank rows: %q, want %q", normal, want)
	}
	// The history's start ends the walk.
	normal, _ = m.Capture(100, 1<<20, bytes)
	if normal[0] != "alpha" || len(normal) != 8 {
		t.Fatalf("to the start: %q", normal)
	}
	// The alternate screen while it is up, the normal one as it was.
	fill1(m, "\x1b[?1049halt row\r\nnext")
	normal, alt = m.Capture(1, 1, bytes)
	if want := []string{"alt row", "next"}; !slices.Equal(alt, want) {
		t.Fatalf("alt %q", alt)
	}
	if normal[len(normal)-1] != "screen two" {
		t.Fatalf("normal under the alternate screen: %q", normal)
	}
}

// The first held line, when the rows let go at the top took its start, is
// given as a window's selection shows it, while it is shorter than the
// measure; a first row that begins its line, and a line past the measure,
// give nothing.
func TestHeadLineIsTheFirstLineAWindowShowsWhenItsStartLeft(t *testing.T) {
	bytes := func(s string) int { return len(strings.TrimSpace(s)) }
	own := func(m *Terminal, measure int) string { return m.HeadLines([]int{math.MaxInt}, measure, bytes)[0] }
	m := New(Options{Cols: 10, Rows: 2, Scrollback: 2})
	fill1(m, "first\r\n")
	if h := own(m, 64); h != "" {
		t.Fatalf("a first row that begins its line: %q", h)
	}
	// Rows of 10: "PPPPPPPPPP" leaves at the top, "abcdefghij" and "klm"
	// stay, the line's start gone.
	fill1(m, strings.Repeat("P", 10)+"abcdefghijklm\r\nnext\r\nscreen")
	top, count, _ := m.HistoryState()
	var first string
	m.HistoryRows(top, top+1, func(text string, _ bool) { first = text })
	if top == 0 || count == 0 || first != "abcdefghij" {
		t.Fatalf("the history: top %d, %d held, first %q: the test proves nothing", top, count, first)
	}
	if h := own(m, 64); h != "abcdefghijklm" || !strings.HasPrefix(selectionOf(m), h+"\n") {
		t.Fatalf("the head line %q, the selection %q", h, selectionOf(m))
	}
	if h := own(m, 12); h != "" {
		t.Fatalf("a line past the measure: %q", h)
	}
}

// The line a window that keeps back rows of history shows first, its top
// that many rows before the history's end: where that row continues one the
// window let go, the line from it to its end, as that window's selection
// gives it; nothing where the row begins its line or the line reaches the
// measure. Several backs are read in one walk, each as it would be alone.
func TestHeadLinesAreTheFirstLinesWindowsOfEachRetentionShow(t *testing.T) {
	bytes := func(s string) int { return len(strings.TrimSpace(s)) }
	m := New(Options{Cols: 10, Rows: 2, Scrollback: 100})
	// Rows: 0 "one", 1-3 a line of 25 (its rows 10, 10, 5), 4 "two", 5-6 a
	// line of 13 (10 and 3), 7 "three", then the screen.
	fill1(m, "one\r\n"+strings.Repeat("a", 20)+"bcdef\r\ntwo\r\n"+strings.Repeat("c", 10)+"xyz\r\nthree\r\nscreen\r\nlast")
	_, held, _ := m.HistoryState()
	if held != 8 {
		t.Fatalf("%d rows held: the test proves nothing", held)
	}
	backs := []int{6, 7, 5, 8, 2, 3, 0, math.MaxInt, -1}
	want := []string{strings.Repeat("a", 10) + "bcdef", "", "bcdef", "", "xyz", "", "", "", ""}
	got := m.HeadLines(backs, 64, bytes)
	if !slices.Equal(got, want) {
		t.Fatalf("heads %q, want %q", got, want)
	}
	for i, back := range backs {
		if alone := m.HeadLines([]int{back}, 64, bytes)[0]; alone != got[i] {
			t.Fatalf("back %d alone %q, with the others %q", back, alone, got[i])
		}
	}
	// A window that keeps 6 rows: its selection's first line is the head.
	w := New(Options{Cols: 10, Rows: 2, Scrollback: 6})
	fill1(w, "one\r\n"+strings.Repeat("a", 20)+"bcdef\r\ntwo\r\n"+strings.Repeat("c", 10)+"xyz\r\nthree\r\nscreen\r\nlast")
	if sel := selectionOf(w); !strings.HasPrefix(sel, got[0]+"\n") {
		t.Fatalf("a window keeping 6 rows selects %q, the head %q", sel, got[0])
	}
	// Past the measure the line gives nothing; a measure past it, the line.
	if h := m.HeadLines([]int{6}, 15, bytes)[0]; h != "" {
		t.Fatalf("a line past the measure: %q", h)
	}
}

// historyView is the held rows' text and own wrap flags, by row number.
func historyView(m *Terminal) (uint64, uint64, uint64, []string) {
	top, count, changed := m.HistoryState()
	var rows []string
	var sb strings.Builder
	for i := 0; i < int(count); i++ {
		l := m.normal.lines.get(i)
		rows = append(rows, fmt.Sprintf("%v|%s", l.wrapped, rowText(l, &sb)))
	}
	return top, count, changed, rows
}

// checkHistoryStep holds one step to the rule: changed moved, or the rows
// held before and now are the same rows, shifted by what left at the top,
// and count grew by what entered at the bottom.
func checkHistoryStep(t testing.TB, before, after func() (uint64, uint64, uint64, []string), step func()) {
	t.Helper()
	top0, count0, ch0, rows0 := before()
	step()
	top1, count1, ch1, rows1 := after()
	if ch1 != ch0 {
		return
	}
	if top1 < top0 {
		t.Fatalf("top went back from %d to %d with changed unmoved", top0, top1)
	}
	left := top1 - top0
	if count1+left < count0 {
		t.Fatalf("rows held went from %d to %d with %d left at the top and changed unmoved", count0, count1, left)
	}
	for k := top1; k < top0+count0; k++ {
		if rows0[k-top0] != rows1[k-top1] {
			t.Fatalf("row %d (of %d from %d) changed with changed unmoved: %q, now %q", k, count0, top0, rows0[k-top0], rows1[k-top1])
		}
	}
}

// TestHistoryChangedMovesOnEveryOtherChange runs the rule over every step of
// the corpora and the generated cases (their resizes and erases among them).
func TestHistoryChangedMovesOnEveryOtherChange(t *testing.T) {
	n := 2000
	if testing.Short() {
		n = 200
	}
	for _, c := range allCases(n) {
		m := New(Options{Cols: c.Cols, Rows: c.Rows, Scrollback: c.Scrollback})
		view := func() (uint64, uint64, uint64, []string) { return historyView(m) }
		t.Logf("case %s", c.Name)
		for _, s := range c.Steps {
			if s.Resize != nil {
				checkHistoryStep(t, view, view, func() { apply(m, s) })
				continue
			}
			// Byte by byte where the step is short: every handler alone.
			if len(s.W) < 400 {
				for i := range s.W {
					checkHistoryStep(t, view, view, func() { m.Write(s.W[i : i+1]) })
				}
				continue
			}
			checkHistoryStep(t, view, view, func() { apply(m, s) })
		}
	}
}

// FuzzHistory holds the rule after any bytes and resizes (FuzzTerminal's
// reading of its input).
func FuzzHistory(f *testing.F) {
	seeds(f)
	f.Add([]byte("long line of words that wraps\xfe\x05\x03more\x1b[3J\x1b[2Jx\xfe\x30\x10\x1b[?1049hx\xfe\x02\x01y\x1b[1J\x1bc"))
	f.Fuzz(func(t *testing.T, input []byte) {
		m := New(Options{Cols: 9, Rows: 4, Scrollback: 12, MaxBytes: 64 << 10})
		view := func() (uint64, uint64, uint64, []string) { return historyView(m) }
		for i := 0; i < len(input); {
			if input[i] == 0xfe && i+2 < len(input) {
				c, r := int(input[i+1]%64), int(input[i+2]%64)
				checkHistoryStep(t, view, view, func() { m.Resize(c, r) })
				i += 3
				continue
			}
			k := i + 1
			for k < len(input) && k-i < 8 && input[k] != 0xfe {
				k++
			}
			checkHistoryStep(t, view, view, func() { m.Write(input[i:k]) })
			i = k
		}
	})
}

// The capture's gates: one line wrapped over the whole history, the whole
// history blank, combining text; 500 x 500 with the history the budget holds.
func captureCase(kind string) *Terminal {
	m := New(Options{Cols: 500, Rows: 500, Scrollback: 5000})
	switch kind {
	case "wrapped":
		m.Write([]byte(strings.Repeat("w", 500*5400)))
	case "blank":
		m.Write([]byte(strings.Repeat("\r\n", 5600)))
	case "combining":
		row := strings.Repeat("e\u0301a\u0308", 125)
		var b strings.Builder
		for i := 0; i < 5400; i++ {
			b.WriteString(row + "\r\n")
		}
		m.Write([]byte(b.String()))
	}
	return m
}

func foldedLen(s string) int { return len(strings.Join(strings.Fields(s), " ")) }

func BenchmarkCapture(b *testing.B) {
	backs := captureBacks(32)
	for _, kind := range []string{"wrapped", "blank", "combining"} {
		m := captureCase(kind)
		b.Run(kind, func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				m.Capture(2, 64, foldedLen)
				m.HeadLines(backs, 64, foldedLen)
			}
		})
	}
}

// captureBacks is where a session reads the heads with n windows sent a
// state attached, each asking for its own number of lines: the model's own
// top and n retentions spread over the history.
func captureBacks(n int) []int {
	backs := []int{math.MaxInt}
	for i := 0; i < n; i++ {
		backs = append(backs, i*5)
	}
	return backs
}

// TestCaptureIsFastEnough is the gate: 2 ms at the largest, and 10 ms where
// every cell of the screen holds a combining mark (a map lookup a cell, as
// xterm keeps them), under XTERM_PERF_GATE=1; reported otherwise. A capture
// is the session's: the tail and the screens, and the heads at the model's
// own top and at a retention for each window of the viewers' default limit
// (32); at the most a session may be configured to hold (1,000), reported.
func TestCaptureIsFastEnough(t *testing.T) {
	if testing.Short() || raceOn {
		t.Skip("timing means nothing here")
	}
	for _, kind := range []string{"wrapped", "blank", "combining"} {
		m := captureCase(kind)
		_, count, _ := m.HistoryState()
		took := func(backs []int) time.Duration {
			best := time.Hour
			for i := 0; i < 20; i++ {
				start := time.Now()
				m.Capture(2, 64, foldedLen)
				m.HeadLines(backs, 64, foldedLen)
				best = min(best, time.Since(start))
			}
			return best
		}
		best, most := took(captureBacks(32)), took(captureBacks(1000))
		t.Logf("capture, %s, %d rows of history at 500 x 500: %v with 32 retentions, %v with 1,000", kind, count, best, most)
		gate := 2 * time.Millisecond
		if kind == "combining" {
			gate = 10 * time.Millisecond
		}
		if os.Getenv("XTERM_PERF_GATE") == "1" && best > gate {
			t.Errorf("capture, %s: %v, past the %v gate", kind, best, gate)
		}
	}
}

// TestUsableTurnsFalseWhenTheBudgetDropsSomethingOnTheScreen: the history
// goes first; once none is left, a link opened on the screen cannot be kept
// and the model says it is no longer what xterm.js holds, until made anew.
func TestUsableTurnsFalseWhenTheBudgetDropsSomethingOnTheScreen(t *testing.T) {
	m := New(Options{Cols: 40, Rows: 5, Scrollback: 50, MaxBytes: 16 << 10})
	for i := 0; i < 80; i++ {
		fmt.Fprintf(writerOf(m), "history line %d\r\n", i)
	}
	if !m.Usable() {
		t.Fatal("unusable while only history left")
	}
	for i := 0; i < 400 && m.Usable(); i++ {
		fmt.Fprintf(writerOf(m), "\x1b]8;;http://example.com/%04d/%s\x1b\\x\x1b]8;;\x1b\\", i, strings.Repeat("p", 200))
	}
	if m.Usable() {
		t.Fatal("still usable with links past the budget on the screen")
	}
	if _, count, _ := m.HistoryState(); count != 0 {
		t.Fatalf("%d rows of history kept while the screen's links were dropped", count)
	}
	fill1(m, "\x1bc more")
	if m.Usable() {
		t.Fatal("usable again before the terminal is made anew")
	}
	if !New(Options{Cols: 40, Rows: 5}).Usable() {
		t.Fatal("a new terminal unusable")
	}
}

type termWriter struct{ m *Terminal }

func (w termWriter) Write(p []byte) (int, error) { w.m.Write(p); return len(p), nil }

func writerOf(m *Terminal) termWriter { return termWriter{m} }
