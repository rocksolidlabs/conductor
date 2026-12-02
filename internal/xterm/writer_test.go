package xterm

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// The writer judged in Go over every case: each cut's written state fed to a
// fresh model of the same size, compared with the model at the cut and, after
// the same bytes and resizes, at the end. The model is the port the browser's
// differential spec holds to xterm.js, so this is the writer's judge without a
// browser; the browser judges the same cuts against xterm.js itself.

type writerVerdict struct {
	where   string
	inexact []string
	atCut   string
	atEnd   string
	// What shows of the two, at the cut and at the end; resized says the
	// steps after the cut resize the terminal.
	shownCut, shownEnd string
	resized            bool
}

func judgeWriter(c corpusCase) []writerVerdict {
	var out []writerVerdict
	for _, k := range c.Cuts {
		a := New(Options{Cols: c.Cols, Rows: c.Rows, Scrollback: c.Scrollback})
		for _, s := range c.Steps[:k.At] {
			apply(a, s)
		}
		v := writerVerdict{where: c.Name + ", " + k.Why}
		if len(a.over) > 0 {
			continue
		}
		res := serializeSafe(a)
		v.inexact = res.Inexact
		cols, rows := a.Size()
		b := New(Options{Cols: cols, Rows: rows, Scrollback: c.Scrollback})
		b.Write(res.Bytes)
		v.atCut = dumpDiff(dumpTerminal(a), dumpTerminal(b))
		v.shownCut = dumpDiff(shownDump(a), shownDump(b))
		v.resized = restResizes(c.Steps[k.At:])
		for _, s := range c.Steps[k.At:] {
			apply(a, s)
			apply(b, s)
		}
		if len(a.over) == 0 {
			v.atEnd = dumpDiff(dumpTerminal(a), dumpTerminal(b))
			v.shownEnd = dumpDiff(shownDump(a), shownDump(b))
		}
		out = append(out, v)
	}
	return out
}

func dumpDiff(a, b dump) string {
	if reflect.DeepEqual(a, b) {
		return ""
	}
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	return firstDiff(a, b, string(ja), string(jb))
}

func allCases(gen int) []corpusCase {
	return append(append(corpora(), handlerCorpora()...), generatedCases(generatedSeed, gen)...)
}

// TestTheWriterOverEveryCase: every cut of every case that the writer says it
// writes exactly brings a fresh terminal to the model's state, and keeps it so
// through the rest of the stream; every cut it says it writes exactly but for
// rows a list keeps out of view brings it to what shows, and keeps that so
// through the rest where nothing resizes the terminal.
func TestTheWriterOverEveryCase(t *testing.T) {
	n := 2000
	if testing.Short() {
		n = 200
	}
	if v := os.Getenv("XTERM_GEN"); v != "" {
		fmt.Sscan(v, &n)
	}
	judged, shown, shownEnds := 0, 0, 0
	inexact := map[string]int{}
	var fails []string
	for _, c := range allCases(n) {
		for _, v := range judgeWriter(c) {
			for _, s := range v.inexact {
				inexact[s]++
			}
			switch {
			case exactNow(v.inexact):
				judged++
				if v.atCut != "" {
					fails = append(fails, v.where+": at the cut: "+v.atCut)
				} else if v.atEnd != "" && exactAfter(v.inexact) {
					fails = append(fails, v.where+": at the end: "+v.atEnd)
				}
			case exactShown(v.inexact):
				shown++
				if v.shownCut != "" {
					fails = append(fails, v.where+": what shows at the cut: "+v.shownCut)
				}
			default:
				continue
			}
			if shownAfter(v.inexact) && !v.resized && !exactAfter(v.inexact) {
				shownEnds++
				if v.shownEnd != "" {
					fails = append(fails, v.where+": what shows at the end: "+v.shownEnd)
				}
			}
		}
	}
	t.Logf("judged on what shows: %d cuts, %d ends", shown, shownEnds)
	var kinds []string
	for k, n := range inexact {
		kinds = append(kinds, fmt.Sprintf("%5d %s", n, k))
	}
	sort.Strings(kinds)
	t.Logf("judged %d cuts; written inexactly:\n%s", judged, strings.Join(kinds, "\n"))
	if p := os.Getenv("XTERM_WRITER_LOG"); p != "" {
		_ = os.WriteFile(p, []byte(strings.Join(fails, "\n----\n")), 0o600)
	}
	for i, f := range fails {
		if i >= 40 {
			t.Errorf("... and %d more", len(fails)-i)
			break
		}
		t.Errorf("%s", f)
	}
}

// TestWriterDebug prints one cut's written state and both dumps line by line
// (XTERM_DEBUG_CASE names the case, XTERM_DEBUG_CUT the cut's index).
func TestWriterDebug(t *testing.T) {
	name := os.Getenv("XTERM_DEBUG_CASE")
	if name == "" {
		t.Skip("XTERM_DEBUG_CASE not set")
	}
	why := os.Getenv("XTERM_DEBUG_CUT")
	for _, c := range allCases(2000) {
		if c.Name != name {
			continue
		}
		var cu cut
		for _, k := range c.Cuts {
			if k.Why == why {
				cu = k
			}
		}
		a := New(Options{Cols: c.Cols, Rows: c.Rows, Scrollback: c.Scrollback})
		for i, s := range c.Steps[:cu.At] {
			t.Logf("step %d: %q %v", i, s.W, s.Resize)
			apply(a, s)
		}
		res := serializeSafe(a)
		t.Logf("state %q inexact %v", res.Bytes, res.Inexact)
		cols, rows := a.Size()
		b := New(Options{Cols: cols, Rows: rows, Scrollback: c.Scrollback})
		b.Write(res.Bytes)
		da, db := dumpTerminal(a), dumpTerminal(b)
		if os.Getenv("XTERM_DEBUG_END") == "1" {
			// The rest in pieces cut before each ESC: the first piece after
			// which the two differ is named.
		steps:
			for i, s := range c.Steps[cu.At:] {
				if s.Resize != nil {
					apply(a, s)
					apply(b, s)
					continue
				}
				for p := s.W; len(p) > 0; {
					k := 1
					for k < len(p) && p[k] != 0x1b {
						k++
					}
					if os.Getenv("XTERM_DEBUG_TRACE") == "1" {
						t.Logf("piece %q: A %s %d/%d y%d, B %s %d/%d y%d", p[:k], dumpTerminal(a).Active, a.normal.lines.length, a.normal.ybase, a.active.y, dumpTerminal(b).Active, b.normal.lines.length, b.normal.ybase, b.active.y)
					}
					a.Write(p[:k])
					b.Write(p[:k])
					if !sameDump(dumpTerminal(a), dumpTerminal(b)) {
						t.Logf("after: step %d differs after %q: A %s %d/%d alt %d, B %s %d/%d alt %d", i, p[:k], dumpTerminal(a).Active, a.normal.lines.length, a.normal.ybase, a.alt.lines.length, dumpTerminal(b).Active, b.normal.lines.length, b.normal.ybase, b.alt.lines.length)
						break steps
					}
					p = p[k:]
				}
			}
			da, db = dumpTerminal(a), dumpTerminal(b)
		}
		ja, _ := json.MarshalIndent(da, "", " ")
		jb, _ := json.MarshalIndent(db, "", " ")
		la, lb := strings.Split(string(ja), "\n"), strings.Split(string(jb), "\n")
		for i := 0; i < max(len(la), len(lb)); i++ {
			x, y := "", ""
			if i < len(la) {
				x = la[i]
			}
			if i < len(lb) {
				y = lb[i]
			}
			if x != y {
				t.Logf("A %s\nB %s", x, y)
			}
		}
	}
}

// goldensFile is xterm.js's own dumps of the corpora at every cut and end
// (and of the first 300 generated cases), written by the browser's spec
// with XTERM_GOLDEN naming it: made-up words only.
const goldensFile = "testdata/xterm-goldens.json"

// TestTheGoldens judges the port and the writer against xterm.js without a
// browser: the model's dump at each cut and at the end against xterm.js's,
// and a fresh model fed the written state against xterm.js's at the cut
// where the writer says the state is exact.
func TestTheGoldens(t *testing.T) {
	raw, err := os.ReadFile(goldensFile)
	if os.IsNotExist(err) {
		t.Skip(goldensFile + " not written yet: XTERM_GOLDEN=$PWD/internal/xterm/" + goldensFile + " on the browser's spec writes it")
	}
	if err != nil {
		t.Fatal(err)
	}
	var g struct {
		Cases []struct {
			Name string `json:"name"`
			Cuts []struct {
				Why  string `json:"why"`
				Dump dump   `json:"dump"`
			} `json:"cuts"`
			End dump `json:"end"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	byName := map[string]corpusCase{}
	for _, c := range allCases(300) {
		byName[c.Name] = c
	}
	judged := 0
	for _, gc := range g.Cases {
		c, ok := byName[gc.Name]
		if !ok {
			t.Errorf("a golden case the corpora do not hold: %s", gc.Name)
			continue
		}
		for i, gk := range gc.Cuts {
			k := c.Cuts[i]
			if k.Why != gk.Why {
				t.Fatalf("%s: cut %d is %q, the golden's %q", c.Name, i, k.Why, gk.Why)
			}
			m := New(Options{Cols: c.Cols, Rows: c.Rows, Scrollback: c.Scrollback})
			for _, s := range c.Steps[:k.At] {
				apply(m, s)
			}
			if len(m.over) > 0 {
				continue
			}
			judged++
			if d := dumpDiff(gk.Dump, dumpTerminal(m)); d != "" {
				t.Errorf("%s, %s: the model against xterm.js: %s", c.Name, k.Why, d)
			}
			res := serializeSafe(m)
			if !exactNow(res.Inexact) {
				continue
			}
			cols, rows := m.Size()
			b := New(Options{Cols: cols, Rows: rows, Scrollback: c.Scrollback})
			b.Write(res.Bytes)
			if d := dumpDiff(gk.Dump, dumpTerminal(b)); d != "" {
				t.Errorf("%s, %s: the written state against xterm.js: %s", c.Name, k.Why, d)
			}
		}
		m := New(Options{Cols: c.Cols, Rows: c.Rows, Scrollback: c.Scrollback})
		for _, s := range c.Steps {
			apply(m, s)
		}
		if len(m.over) == 0 {
			if d := dumpDiff(gc.End, dumpTerminal(m)); d != "" {
				t.Errorf("%s: the model at the end against xterm.js: %s", c.Name, d)
			}
		}
	}
	t.Logf("%d golden cases, %d cuts judged", len(g.Cases), judged)
}
