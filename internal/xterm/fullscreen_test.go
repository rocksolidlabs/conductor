package xterm

import (
	"fmt"
	"strings"
	"testing"
)

// A full-screen program (an editor, a pager, an agent's own full-screen
// view) up on the alternate screen while the window changes size: the
// everyday sequences that leave the alternate screen's list longer than what
// shows. A window that opens at any of their cuts must be on the alternate
// screen with the picture that shows, and stay so through the program's next
// full redraw. The cases run in the browser's differential spec as well
// (corpora), judged against xterm.js itself.

// fullScreen is a program's full redraw of a screen of rows rows: every row
// in its own colours, a status line in inverse on the last, updated with the
// cursor saved and restored around it, the cursor left on the last row.
func fullScreen(rows int, tag string) string {
	var b strings.Builder
	b.WriteString("\x1b[H\x1b[2J")
	for r := 1; r < rows; r++ {
		fmt.Fprintf(&b, "\x1b[%d;1H\x1b[3%d;4%dm%s row %02d\x1b[0m", r, r%8, (r+3)%8, tag, r)
	}
	fmt.Fprintf(&b, "\x1b[%d;1H\x1b7\x1b[%d;1H\x1b[7m%s status\x1b[0m\x1b8", rows, rows, tag)
	return b.String()
}

// scrollLines prints n lines at the cursor, each after a line feed: at the
// last row (or a region's) each scrolls the screen up a row.
func scrollLines(n int, tag string) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "\n\r\x1b[32m%s line %d\x1b[0m", tag, i)
	}
	return b.String()
}

// shellLines is what a shell printed before the program: lines of history.
func shellLines(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "\x1b[1;34m$\x1b[0m echo plain %d\r\nplain %d\r\n", i, i)
	}
	return b.String()
}

// fullScreenCase builds a case from its steps; a step marked redraw is the
// program's full redraw. Every step is followed by a cut.
type fsStep struct {
	s      step
	redraw bool
	why    string
}

func fullScreenCase(name string, steps []fsStep) corpusCase {
	c := corpusCase{Name: name, Cols: 80, Rows: 30, Scrollback: 1000}
	for _, st := range steps {
		c.Steps = append(c.Steps, st.s)
		c.Cuts = append(c.Cuts, cut{At: len(c.Steps), Why: st.why})
	}
	for k := range c.Cuts {
		for i := c.Cuts[k].At; i < len(steps); i++ {
			if steps[i].redraw {
				c.Cuts[k].Redraw = i + 1 - c.Cuts[k].At
				break
			}
		}
	}
	return c
}

func fullScreenCases() []corpusCase {
	up := fsStep{s: w(shellLines(40) + "\x1b[?1049h" + fullScreen(30, "editor")), redraw: true, why: "a full-screen program up"}
	return []corpusCase{
		fullScreenCase("a full-screen program, the window made shorter with the cursor on the last row", []fsStep{
			up,
			{s: resize(80, 20), why: "the window made shorter"},
			{s: w(fullScreen(20, "after")), redraw: true, why: "the program's redraw at the new size"},
			{s: w("\x1b[?1049l"), why: "the program left"},
		}),
		fullScreenCase("a full-screen program, the window made shorter then taller", []fsStep{
			up,
			{s: resize(80, 20), why: "the window made shorter"},
			{s: w(fullScreen(20, "short")), redraw: true, why: "the program's redraw, shorter"},
			{s: resize(80, 30), why: "the window made taller"},
			{s: w(fullScreen(30, "tall")), redraw: true, why: "the program's redraw, taller"},
			{s: w("\x1b[?1049l"), why: "the program left"},
		}),
		fullScreenCase("a terminal once taller, then a full-screen program that scrolls by line feeds at its last row", []fsStep{
			{s: w(shellLines(40)), why: "a shell's output"},
			{s: resize(80, 20), why: "the window made shorter"},
			{s: w("\x1b[?1049h" + fullScreen(20, "pager")), redraw: true, why: "a full-screen program up"},
			{s: w("\x1b[20;1H" + scrollLines(5, "pager")), why: "five lines scrolled at the last row"},
			{s: w(scrollLines(7, "more")), why: "seven more, past the room the taller window left"},
			{s: w(fullScreen(20, "again")), redraw: true, why: "the program's full redraw"},
			{s: w("\x1b[5;1Hmoved\x1b[5;3H"), why: "the cursor moved up"},
			{s: resize(80, 26), why: "the window made taller with the cursor high"},
			{s: w(fullScreen(26, "taller")), redraw: true, why: "the program's redraw, taller"},
			{s: w("\x1b[26;1H" + scrollLines(3, "end")), why: "three more lines scrolled"},
			{s: w("\x1b[?1049l$ "), why: "the program left"},
		}),
		fullScreenCase("a terminal once taller, then a full-screen program that scrolls a region by line feeds", []fsStep{
			{s: w(shellLines(40)), why: "a shell's output"},
			{s: resize(80, 20), why: "the window made shorter"},
			{s: w("\x1b[?1049h" + fullScreen(20, "log") + "\x1b[1;18r\x1b[18;1H"), redraw: true, why: "a full-screen program up with a region above its status rows"},
			{s: w(scrollLines(4, "log") + "\x1b7\x1b[19;1H\x1b[44mprogress 4\x1b[0m\x1b8"), why: "four lines scrolled in the region, the status updated"},
			{s: w(scrollLines(9, "more")), why: "nine more, past the room the taller window left"},
			{s: w("\x1b[r" + fullScreen(20, "again") + "\x1b[1;18r\x1b[18;1H"), redraw: true, why: "the program's full redraw"},
			{s: resize(80, 24), why: "the window made taller"},
			{s: w("\x1b[r" + fullScreen(24, "taller") + "\x1b[1;22r\x1b[22;1H"), redraw: true, why: "the program's redraw, taller"},
			{s: w("\x1b[r\x1b[?1049l$ "), why: "the program left"},
		}),
	}
}

// TestAFullScreenProgramIsDrawnAsItShows: at every cut of the everyday
// sequences, a window fed the written state is on the screen the watching
// one is on, with what shows the same (every row's cells, the cursor, the
// regions, the saved cursors as a restore puts them, the modes, the pen),
// and stays the same through the program's next full redraw. The cuts where
// the alternate screen's list keeps rows out of view are among them.
func TestAFullScreenProgramIsDrawnAsItShows(t *testing.T) {
	kept := 0
	for _, c := range fullScreenCases() {
		for _, k := range c.Cuts {
			a := New(Options{Cols: c.Cols, Rows: c.Rows, Scrollback: c.Scrollback})
			for _, s := range c.Steps[:k.At] {
				apply(a, s)
			}
			res := serializeSafe(a)
			where := c.Name + ", " + k.Why
			if !exactShown(res.Inexact) {
				t.Errorf("%s: written inexactly: %v", where, res.Inexact)
				continue
			}
			for _, n := range res.Inexact {
				if n == noteAltKept {
					kept++
				}
			}
			cols, rows := a.Size()
			b := New(Options{Cols: cols, Rows: rows, Scrollback: c.Scrollback})
			b.Write(res.Bytes)
			if (a.active == a.alt) != (b.active == b.alt) {
				t.Errorf("%s: the late window is on the other screen", where)
			}
			if d := dumpDiff(shownDump(a), shownDump(b)); d != "" {
				t.Errorf("%s: what shows at the cut: %s", where, d)
			}
			if exactNow(res.Inexact) {
				if d := dumpDiff(dumpTerminal(a), dumpTerminal(b)); d != "" {
					t.Errorf("%s: at the cut: %s", where, d)
				}
			}
			if k.Redraw == 0 {
				continue
			}
			for _, s := range c.Steps[k.At : k.At+k.Redraw] {
				apply(a, s)
				apply(b, s)
			}
			if d := dumpDiff(shownDump(a), shownDump(b)); d != "" {
				t.Errorf("%s: what shows after the program's next full redraw: %s", where, d)
			}
		}
	}
	if kept < 6 {
		t.Errorf("only %d cuts keep rows of the alternate screen out of view: the cases no longer reach what they are for", kept)
	}
	t.Logf("%d cuts keep rows of the alternate screen out of view", kept)
}
