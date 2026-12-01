package xterm

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// L2's bounds and gates: ScreenBound holds for every state the corpora and
// the generated cases reach and for the worst screens; the costs are said
// before a snapshot is taken; a snapshot and a written state of the largest
// model within their gates (XTERM_PERF_GATE=1; reported otherwise).

// TestScreenBoundHoldsEverywhere: what Serialize writes with no history is
// never past ScreenBound, at every cut of every case.
func TestScreenBoundHoldsEverywhere(t *testing.T) {
	n := 2000
	if testing.Short() {
		n = 200
	}
	worst := 0.0
	for _, c := range allCases(n) {
		for _, k := range c.Cuts {
			m := New(Options{Cols: c.Cols, Rows: c.Rows, Scrollback: c.Scrollback})
			for _, s := range c.Steps[:k.At] {
				apply(m, s)
			}
			snap := m.Snapshot()
			got, _ := snap.withHistory(0, 0)
			if bound := snap.ScreenBound(); len(got.Bytes) > bound {
				t.Errorf("%s, %s: %d bytes written past the bound %d", c.Name, k.Why, len(got.Bytes), bound)
			} else {
				worst = max(worst, float64(len(got.Bytes))/float64(bound))
			}
			// With history, the lines' bounds and the slack hold too.
			all, _ := snap.withHistory(m.normal.ybase, 0)
			sum := len(got.Bytes) + historySlack(m)
			for i := 0; i < m.normal.ybase; i++ {
				sum += lineBound(m, m.normal.lines.get(i))
			}
			if len(all.Bytes) > sum {
				t.Errorf("%s, %s: %d bytes with history past %d", c.Name, k.Why, len(all.Bytes), sum)
			}
		}
	}
	t.Logf("the most written of the bound: %.2f", worst)
}

// worstScreens is a 500 x 500 terminal whose screens hold what costs the
// writer most: a pen of its own for every cell (pens only a restored cursor
// makes among them), links with long addresses, empty cells with pens, wide
// characters, marks; the alternate screen up likewise.
func worstScreens() *Terminal {
	m := New(Options{Cols: 500, Rows: 500, Scrollback: 0})
	var b strings.Builder
	draw := func() {
		for r := 0; r < 500; r++ {
			fmt.Fprintf(&b, "\x1b[%d;1H", r+1)
			for c := 0; c < 250; c++ {
				fmt.Fprintf(&b, "\x1b[38;2;%d;%d;1;48;5;%d;1;3;4:%d;58;2;9;%d;9m", r%256, c%256, (r+c)%256, 1+c%5, c%256)
				switch c % 4 {
				case 0:
					fmt.Fprintf(&b, "\x1b]8;id=%d;http://example.com/%s\x1b\\\u65e5\x1b]8;;\x1b\\", (r*250+c)%2000, strings.Repeat("u", 60))
				case 1:
					b.WriteString("\x1b7\x1b[24m\x1b8e\u0301\u0302")
				case 2:
					b.WriteString("\u65e5\x1b[D\x1b[Dx")
				default:
					b.WriteString("ab")
				}
			}
		}
	}
	draw()
	b.WriteString("\x1b[?1049h")
	draw()
	m.Write([]byte(b.String()))
	return m
}

func TestScreenBoundHoldsForTheWorstScreens(t *testing.T) {
	if testing.Short() {
		t.Skip("a large state")
	}
	m := worstScreens()
	snap := m.Snapshot()
	got, _ := snap.withHistory(0, 0)
	bound := snap.ScreenBound()
	t.Logf("the worst screens: %d bytes written, bound %d", len(got.Bytes), bound)
	if len(got.Bytes) > bound {
		t.Fatalf("%d bytes past the bound %d", len(got.Bytes), bound)
	}
	// An ordinary screen: the bound is not wildly loose.
	o := New(Options{Cols: 200, Rows: 50, Scrollback: 0})
	o.Write(typicalOutput(60))
	osnap := o.Snapshot()
	og, _ := osnap.withHistory(0, 0)
	t.Logf("an ordinary screen: %d bytes written, bound %d", len(og.Bytes), osnap.ScreenBound())
	if osnap.ScreenBound() > 40*len(og.Bytes) {
		t.Errorf("the bound %d is %dx what an ordinary screen writes", osnap.ScreenBound(), osnap.ScreenBound()/len(og.Bytes))
	}
}

// largest is the model at its largest: 500 x 500, the history the budget
// holds, densely styled.
func largest() *Terminal {
	m := New(Options{Cols: 500, Rows: 500, Scrollback: 5000})
	var b strings.Builder
	for i := 0; i < 6000; i++ {
		for k := 0; k < 25; k++ {
			fmt.Fprintf(&b, "\x1b[38;5;%d;48;2;%d;%d;40m%s", (i+k)%256, k*9, i%256, strings.Repeat(string(rune('a'+k)), 19))
			b.WriteString("\x1b[1;4m\u65e5\x1b[22;24m")
		}
		b.WriteString("\x1b[0m\r\n")
		if b.Len() > 1<<20 {
			m.Write([]byte(b.String()))
			b.Reset()
		}
	}
	m.Write([]byte(b.String()))
	return m
}

func TestTheCostsBoundWhatIsTaken(t *testing.T) {
	if testing.Short() {
		t.Skip("a large state")
	}
	m := largest()
	cost := m.SnapshotCost()
	snap := m.Snapshot()
	if held := snap.Held(); held > cost {
		t.Fatalf("a snapshot holds %d, past its cost %d", held, cost)
	}
	t.Logf("the largest: %d rows of history, snapshot cost %d (budget %d, screens' allowance %d), serialize cost %d", m.normal.ybase, cost, DefaultMaxBytes, ScreensAllowance, m.SerializeCost(MaxStateBytes))
	if cost > DefaultMaxBytes+ScreensAllowance+(1<<20) {
		t.Errorf("snapshot cost %d past the budget and the screens", cost)
	}
	res := snap.Serialize(MaxStateBytes, 5000)
	if res.Outcome == None || len(res.Bytes) > MaxStateBytes {
		t.Fatalf("outcome %v, %d bytes", res.Outcome, len(res.Bytes))
	}
	t.Logf("written: %d bytes, %d lines of history left out", len(res.Bytes), res.Omitted)
	if c := m.SerializeCost(MaxStateBytes); c > 5<<20 {
		t.Errorf("serialize cost %d past 5 MiB", c)
	}
}

// TestTheGates: a snapshot of the largest model in 2 ms; Serialize in 250 ms
// for 4 MiB written.
func TestTheGates(t *testing.T) {
	if testing.Short() || raceOn {
		t.Skip("timing means nothing here")
	}
	m := largest()
	snapBest, serBest := time.Hour, time.Hour
	var n int
	for i := 0; i < 5; i++ {
		start := time.Now()
		snap := m.Snapshot()
		snapBest = min(snapBest, time.Since(start))
		start = time.Now()
		res := snap.Serialize(MaxStateBytes, 5000)
		serBest = min(serBest, time.Since(start))
		n = len(res.Bytes)
	}
	t.Logf("the largest model: snapshot %v, serialize %v for %d bytes", snapBest, serBest, n)
	if os.Getenv("XTERM_PERF_GATE") == "1" {
		if snapBest > 2*time.Millisecond {
			t.Errorf("snapshot %v past 2 ms", snapBest)
		}
		if serBest > 250*time.Millisecond {
			t.Errorf("serialize %v past 250 ms", serBest)
		}
	}
}
