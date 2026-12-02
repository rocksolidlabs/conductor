package xterm

import (
	"fmt"
	"strings"
	"testing"
)

// The everyday sequences the limits are read against (RULING-T12, M2): each
// cut after every step; a window that opens at any cut must show what a
// watching one shows. A cut whose written state names a limit not written
// exactly is reported with what a late window then shows otherwise.

func everydayCases() []corpusCase {
	mk := func(name string, cols, rows int, steps ...step) corpusCase {
		c := corpusCase{Name: name, Cols: cols, Rows: rows, Scrollback: 1000}
		for _, s := range steps {
			c.Steps = append(c.Steps, s)
			c.Cuts = append(c.Cuts, cut{At: len(c.Steps), Why: fmt.Sprintf("after step %d", len(c.Steps)-1)})
		}
		return c
	}
	wide := "\x1b[1;33m⚡ build 日本語 \U0001f680\x1b[0m"
	var bar []step
	for i := 0; i <= 10; i++ {
		bar = append(bar, w(fmt.Sprintf("\r\x1b[2K\x1b[42m%s\x1b[0m%s %d%%", strings.Repeat(" ", i*4), strings.Repeat("░", 40-i*4), i*10)))
	}
	return []corpusCase{
		mk("a resize while a full-screen program shows wide characters", 41, 12,
			w("$ ls\r\n\x1b[?1049h\x1b[H\x1b[2J"+strings.Repeat("日本語の文字列です。幅の広い文字。それです。最後\r\n", 11)),
			resize(40, 12), resize(39, 12), w("\x1b[H\x1b[2Jredrawn"), resize(41, 12), w("\x1b[?1049l")),
		mk("a prompt with wide characters and emoji at the last column", 20, 6,
			w("$ "+strings.Repeat("x", 16)+"日"), w("\U0001f680"), w("\r\n"+strings.Repeat("y", 19)+"\U0001f680 next"),
			w("\r\n\x1b[19G✅"), w("\r\n\x1b[20G日")),
		mk("a status line with wide characters at the last column", 30, 6,
			w("\x1b[6;1H\x1b[7m"+strings.Repeat(" ", 28)+"日\x1b[0m\x1b[1;1H"), w("\x1b7\x1b[6;29H\U0001f680\x1b8"), w("\x1b7\x1b[6;1H\x1b[44m"+wide+"\x1b[K\x1b8")),
		mk("a progress bar redrawn in place", 50, 4, bar...),
		mk("a line erased with a coloured background", 30, 5,
			w("text \x1b[41m\x1b[K\x1b[0m\r\n"), w("\x1b[44mabc\x1b[1K\x1b[0m"), w("\r\n\x1b[45m\x1b[2K\x1b[0mrest"), w("\x1b[3;10H\x1b[46m\x1b[5X\x1b[0m"),
			w("\x1b[41m\x1b[J\x1b[0m"), w("\x1b[4;1H\x1b[42m\x1b[1J\x1b[0m")),
		mk("text inserted with insert mode", 20, 4,
			w("0123456789abcdefghij"), w("\x1b[1;5H\x1b[4h"), w("XY"), w("日"), w("e"), w("́"), w("\x1b[4l"), w("\x1b[2;1Habc\x1b[4h\x1b[1;1HZ\x1b[4l")),
		mk("a program that saves and restores the cursor around a status line", 40, 8,
			w("\x1b[1;7r\x1b[7;1H"), w("line 1\r\n"), w("\x1b7\x1b[8;1H\x1b[7mstatus 1\x1b[0m\x1b8"), w("line 2\r\nline 3\r\n"),
			w("\x1b7\x1b[8;1H\x1b[7mstatus 2 日\x1b[0m\x1b8"), w("\x1b[1;31mred"), w("\x1b7\x1b[8;40H\x1b[7m!\x1b[0m\x1b8 more"), w("\x1b[r")),
		mk("a resize of the normal screen with wide characters wrapped", 21, 6,
			w(strings.Repeat("日本 ", 12)+"\r\n$ "), resize(20, 6), resize(13, 6), resize(30, 6), w("ok\r\n")),
	}
}

func TestEverydaySequencesAgainstTheLimits(t *testing.T) {
	for _, c := range everydayCases() {
		for _, k := range c.Cuts {
			a := New(Options{Cols: c.Cols, Rows: c.Rows, Scrollback: c.Scrollback})
			for _, s := range c.Steps[:k.At] {
				apply(a, s)
			}
			res := serializeSafe(a)
			cols, rows := a.Size()
			b := New(Options{Cols: cols, Rows: rows, Scrollback: c.Scrollback})
			b.Write(res.Bytes)
			where := c.Name + ", " + k.Why
			d := dumpDiff(shownDump(a), shownDump(b))
			switch {
			case exactShown(res.Inexact) && d != "":
				t.Errorf("%s: what shows differs: %s", where, d)
			case !exactShown(res.Inexact):
				t.Logf("%s: %v; what shows: %s", where, res.Inexact, d)
			}
		}
	}
}
