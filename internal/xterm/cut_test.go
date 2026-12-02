package xterm

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
)

// cutCase is a terminal whose history holds lines of one to five rows.
func cutCase() *Terminal {
	m := New(Options{Cols: 20, Rows: 4, Scrollback: 200})
	var b strings.Builder
	for i := 0; i < 60; i++ {
		fmt.Fprintf(&b, "line %02d %s\r\n", i, strings.Repeat("w", (i*13)%90))
	}
	b.WriteString("the screen's last")
	m.Write([]byte(b.String()))
	return m
}

// lineRows is the rows of the line row i of b is part of.
func lineRows(b *buffer, i int) int {
	first := i
	for first > 0 && b.lines.get(first).wrapped {
		first--
	}
	last := i
	for last+1 < b.lines.length && b.lines.get(last+1).wrapped {
		last++
	}
	return last - first + 1
}

// written is a fresh terminal of m's size, keeping retention lines, fed res.
func written(m *Terminal, res SerializeResult, retention int) *Terminal {
	cols, rows := m.Size()
	f := New(Options{Cols: cols, Rows: rows, Scrollback: retention})
	f.Write(res.Bytes)
	return f
}

// heldText is the history's rows as text, oldest first.
func heldText(m *Terminal, from int) []string {
	top, count, _ := m.HistoryState()
	var out []string
	m.HistoryRows(top+uint64(from), top+count, func(text string, _ bool) { out = append(out, text) })
	return out
}

// checkCut holds one written state to the rule: the newest rows of the
// history, the first a line's first row; cut by the lines asked (byLines),
// at most one wrapped line's rows less one fewer than want.
func checkCut(t *testing.T, m *Terminal, res SerializeResult, want, retention int, byLines bool, what string) {
	t.Helper()
	if res.Outcome == None {
		t.Fatalf("%s: nothing written: %v", what, res.Inexact)
	}
	f := written(m, res, retention)
	_, n, _ := f.HistoryState()
	b := m.normal
	if int(n)+res.Omitted != want {
		t.Fatalf("%s: %d rows written and %d left out, of %d", what, n, res.Omitted, want)
	}
	if n > 0 && f.normal.lines.get(0).wrapped {
		t.Fatalf("%s: the first row written continues a row left out", what)
	}
	if short := want - int(n); short > 0 && byLines {
		if cut := b.ybase - want; !b.lines.get(cut).wrapped || short > lineRows(b, cut)-1 {
			t.Fatalf("%s: %d rows short of %d, the cut's row wrapped %v in a line of %d rows", what, short, want, b.lines.get(cut).wrapped, lineRows(b, cut))
		}
	}
	got, all := heldText(f, 0), heldText(m, 0)
	if strings.Join(got, "\n") != strings.Join(all[len(all)-len(got):], "\n") {
		t.Fatalf("%s: the rows written are not the history's newest", what)
	}
}

// A state cut by the lines asked begins on a line's first row: a cut inside
// a wrapped line moves to the next line's first row, at most that line's
// rows less one fewer than asked; a cut on a line's first row holds every
// line asked.
func TestAStateCutByTheLinesAskedBeginsOnALinesFirstRow(t *testing.T) {
	m := cutCase()
	b := m.normal
	moved := 0
	for want := 1; want < b.ybase; want++ {
		res := m.Snapshot().Serialize(0, want)
		checkCut(t, m, res, want, want, true, fmt.Sprintf("%d lines asked", want))
		if res.Omitted > 0 {
			moved++
		}
	}
	if moved == 0 {
		t.Fatal("no cut fell inside a wrapped line: the test proves nothing")
	}
}

// A state cut by the bytes allowed begins on a line's first row too, at
// every cut the bytes make through the history.
func TestAStateCutByItsBytesBeginsOnALinesFirstRow(t *testing.T) {
	m := cutCase()
	b := m.normal
	// From the least a state takes to past what the lines' bounds plan.
	least := len(m.Snapshot().Serialize(0, 0).Bytes)
	most := m.ScreenBound() + historySlack(m)
	for i := 0; i < b.ybase; i++ {
		most += lineBound(m, b.lines.get(i))
	}
	cuts := map[int]bool{}
	step := max(1, (most-least)/2000)
	for allowed := least; allowed < most+64; allowed += step {
		res := m.Snapshot().Serialize(allowed, b.ybase)
		checkCut(t, m, res, b.ybase, b.ybase, false, fmt.Sprintf("%d bytes allowed", allowed))
		if res.Omitted > 0 && res.Omitted < b.ybase {
			cuts[res.Omitted] = true
		}
	}
	if len(cuts) < 20 {
		t.Fatalf("the bytes cut the history at %d rows only: the test proves little", len(cuts))
	}
}

// Where every row kept continues the one before and the screen's first row
// does too, no row kept begins a line: the cut stays where it was.
func TestACutInsideALineLongerThanTheRowsKeptStays(t *testing.T) {
	m := New(Options{Cols: 10, Rows: 3, Scrollback: 50})
	m.Write([]byte("short\r\n" + strings.Repeat("x", 10*30) + "end"))
	b := m.normal
	if !b.lines.get(b.ybase).wrapped {
		t.Fatal("the screen's first row begins a line: the test proves nothing")
	}
	res := m.Snapshot().Serialize(0, 5)
	if res.Omitted != 0 {
		t.Fatalf("%d of 5 rows left out", res.Omitted)
	}
	if f := written(m, res, 5); !f.normal.lines.get(0).wrapped {
		t.Fatal("the cut inside the line moved")
	}
}

// trimDump is d with the normal screen's oldest drop lines left out, as a
// fresh terminal written a state of the newest rows holds it: the lines'
// numbers and the saved cursor's line counted from the first kept.
func trimDump(d dump, drop int) dump {
	n := d.Normal
	n.Lines = append([]string(nil), n.Lines[drop:]...)
	n.Length -= drop
	n.Ybase -= drop
	var x, y int
	var rest string
	if k, err := fmt.Sscanf(n.Saved, "%d,%d,", &x, &y); err == nil && k == 2 {
		parts := strings.SplitN(n.Saved, ",", 3)
		rest = parts[2]
		n.Saved = fmt.Sprintf("%d,%d,%s", x, max(y-drop, 0), rest)
	}
	d.Normal = n
	return d
}

// A state written for a window that asks for fewer lines than the history
// holds brings a fresh terminal keeping that many to the newest rows of
// the history, the first a line's first row, at every cut of the corpora
// where the writer says it is exact (the browser's spec holds the same to
// xterm.js).
func TestAStateWithFewerLinesIsTheNewestRows(t *testing.T) {
	n := 2000
	if testing.Short() {
		n = 200
	}
	judged, moved := 0, 0
	for _, c := range allCases(n) {
		for _, k := range c.Cuts {
			m := New(Options{Cols: c.Cols, Rows: c.Rows, Scrollback: c.Scrollback})
			for _, s := range c.Steps[:k.At] {
				apply(m, s)
			}
			lines := fewerLines(m)
			if lines == 0 {
				continue
			}
			f := writeFewer(m, lines)
			if !f.JudgeCut {
				continue
			}
			cols, rows := m.Size()
			b := New(Options{Cols: cols, Rows: rows, Scrollback: lines})
			for _, fr := range f.State {
				raw, _ := base64.StdEncoding.DecodeString(fr)
				b.Write(raw)
			}
			where := fmt.Sprintf("%s, %s, %d lines asked", c.Name, k.Why, lines)
			judged++
			if f.Held < lines {
				moved++
			}
			if f.Held > 0 && b.normal.lines.get(0).wrapped != f.Inside {
				t.Errorf("%s: the first row written continues one left out: %v, inside a line longer than the rows kept: %v", where, b.normal.lines.get(0).wrapped, f.Inside)
			}
			compareDumps(t.Errorf, where, trimDump(dumpTerminal(m), m.normal.ybase-f.Held), dumpTerminal(b))
		}
	}
	t.Logf("%d states with fewer lines judged, %d of them cut to a line's first row", judged, moved)
	if judged == 0 || moved == 0 {
		t.Fatal("no state with fewer lines judged, or none cut inside a wrapped line: the test proves nothing")
	}
}
