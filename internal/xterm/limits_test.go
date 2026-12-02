package xterm

import (
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// The limits of the promise (doc.go), each as a late window shows it. For
// every cut of the corpora and the generated cases whose written state the
// writer says is not exact at the cut, a fresh terminal fed that state (the
// late window) is compared with the terminal that watched from the start:
// they differ only in the parts of the state the limits named in Inexact
// say, and as doc.go says a late window shows them. Every limit doc.go lists
// as not written exactly has a cut that reaches it. The model is the port the
// browser's differential spec holds to xterm.js at every one of these cuts, so
// the late window here is xterm.js's.

// A limit: the notes that name it, the parts of the state a late window may
// show otherwise, and what doc.go says it shows there ("" when it does).
type limit struct {
	words string
	notes []string
	parts []string
	shows func(w, l *Terminal, dw, dl dump) string
}

var screens = []string{"normal.lines", "alt.lines"}

var limits = []limit{
	{
		words: "cells a late window shows blank or as print makes them",
		notes: []string{"a wide character the last column cannot hold", "a wide character without its second half", "a wide character whose second half has other attributes", "a wide character's second half alone", "a row of empty cells with a pen to its end", "cells with a pen beside a row's end", "a cell whose characters print would not give its width", "a cell print never leaves"},
		parts: screens,
		shows: blankOrAsPrinted,
	},
	{
		words: "the cursor past the last column: a late window has it on the screen's edge",
		notes: []string{"the cursor past the last column over a cell emptied since", "a cursor further past the last column than one, left by a wider size"},
		parts: []string{"normal.x", "alt.x"},
		shows: func(w, l *Terminal, _, _ dump) string {
			for i, b := range []*buffer{w.normal, w.alt} {
				lb := []*buffer{l.normal, l.alt}[i]
				if b.x > w.cols-1 && lb.x != b.x && lb.x != w.cols-1 && lb.x != w.cols {
					return fmt.Sprintf("a late cursor at column %d of %d, the watching one's at %d", lb.x, w.cols, b.x)
				}
			}
			return ""
		},
	},
	{
		words: "a saved cursor below the last line: a late window has one on the screen",
		notes: []string{"a saved cursor below the last line"},
		parts: []string{"normal.saved", "alt.saved", "charset"},
		shows: func(w, l *Terminal, _, _ dump) string {
			for i, b := range []*buffer{w.normal, w.alt} {
				lb := []*buffer{l.normal, l.alt}[i]
				if b.savedY >= w.rows && lb.savedY != b.savedY && lb.savedY >= w.rows {
					return fmt.Sprintf("a late saved cursor on row %d of %d, the watching one's on %d", lb.savedY, w.rows, b.savedY)
				}
			}
			return ""
		},
	},
	{
		words: "a character a mark joins, printed again under insert mode: a late window shows it twice, the rest of its line one place on",
		notes: []string{"a character to join printed again under insert mode"},
		parts: screens,
		shows: printedTwice,
	},
	{
		words: "a character to join that the cursor has left, or whose cell has another pen than the pen: the mark lands as a late window's print puts it",
		notes: []string{"a character to join that the cursor has left", "a character to join with another pen than the pen"},
		parts: []string{"normal.x", "alt.x", "join"},
	},
	{
		words: "a pen or character set only a restored cursor makes: the pen's colours as SGR makes them, the character set as designated",
		notes: []string{"a pen only a restored cursor makes, other than the saved one", "a pen only a restored cursor makes, printed last", "a pen or character set only a restored cursor makes, with the cursor past the last column", "a character set only a restored cursor makes, other than the saved one"},
		parts: append([]string{"pen", "charset"}, screens...),
		shows: func(w, l *Terminal, dw, dl dump) string {
			if l.charset != l.gcharsets[l.glevel] {
				return "the late character set is not the one designated"
			}
			return sameCharacters(dw, dl)
		},
	},
	{
		words: "a link xterm let go on the alternate screen's last row: the link reads as the cells' own",
		notes: []string{"a link xterm let go, on the alternate screen's last row"},
		parts: append([]string{"pen"}, screens...),
		shows: func(_, _ *Terminal, dw, dl dump) string { return sameCharacters(dw, dl) },
	},
	{
		words: "a wrapped line on a terminal of one row: as the program last drew it",
		notes: []string{"a wrapped line on a terminal of one row"},
		parts: append([]string{"normal.ybase", "normal.saved"}, screens...),
	},
	{
		words: "a write that threw in xterm: the watching window parses nothing more, a late one goes on",
		notes: []string{"a write that threw in xterm, after which it parses nothing"},
		parts: []string{"wedged"},
		shows: func(_, _ *Terminal, dw, dl dump) string {
			if !dw.Wedged || dl.Wedged {
				return "the watching window not wedged, or the late one wedged"
			}
			return ""
		},
	},
}

// unreached are the limits doc.go names that no input reaches, with why.
var unreached = map[string]string{
	// The join is let go by every sequence but a print (an execute, an ESC or
	// CSI dispatch, a string's end), and so by every change of the character
	// set: a character to join was printed through the set the terminal has,
	// and the writer finds the key that gives it.
	"a character to join under a character set that maps another onto it": "the character set cannot change while a character waits to be joined",
	// A row past a list's end shows the slot the push that trimmed the full list wrote (xterm's own quirk), which holds a
	// line. No case of the corpora, the generated ones or the fuzzers' seeds reaches one that holds none, or one whose
	// line the model let go; one that does is named by a note no limit lists, and fails here until it is stated.
	noteNoLine: "no case reaches a row of the screen whose slot holds no line",
}

func TestTheLimitsAsALateWindowShowsThem(t *testing.T) {
	n := 2000
	if testing.Short() {
		n = 200
	}
	byNote := map[string]int{}
	for i, lim := range limits {
		for _, note := range lim.notes {
			byNote[note] = i
		}
	}
	met := make([]int, len(limits))
	var fails []string
	for _, c := range allCases(n) {
		for _, k := range c.Cuts {
			w := New(Options{Cols: c.Cols, Rows: c.Rows, Scrollback: c.Scrollback})
			for _, s := range c.Steps[:k.At] {
				apply(w, s)
			}
			if len(w.over) > 0 {
				continue // over a bound of the model's: bounds_test.go
			}
			res := serializeSafe(w)
			if exactShown(res.Inexact) {
				continue // judged by TestTheWriterOverEveryCase
			}
			cols, rows := w.Size()
			l := New(Options{Cols: cols, Rows: rows, Scrollback: c.Scrollback})
			l.Write(res.Bytes)
			dw, dl := dumpTerminal(w), dumpTerminal(l)
			for _, note := range res.Inexact {
				if !exactNow([]string{note}) && exactShown([]string{note}) {
					// A list keeps rows out of view: what shows is judged.
					dw, dl = shownDump(w), shownDump(l)
				}
			}
			where := c.Name + ", " + k.Why
			allowed := map[string]bool{}
			mine := map[int]bool{}
			for _, note := range res.Inexact {
				if exactShown([]string{note}) {
					continue
				}
				i, ok := byNote[note]
				if !ok {
					fails = append(fails, fmt.Sprintf("%s: %q is no limit doc.go lists", where, note))
					continue
				}
				met[i]++
				mine[i] = true
				for _, p := range limits[i].parts {
					allowed[p] = true
				}
			}
			for _, p := range dumpParts(dw, dl) {
				if !allowed[p] {
					fails = append(fails, fmt.Sprintf("%s (%v): a late window differs in %s, which none of its limits names: %s", where, res.Inexact, p, dumpDiff(dw, dl)))
				}
			}
			// What a limit shows is judged where it is the cut's one limit: where several meet, each changes what the others
			// show, and the parts alone are judged.
			if len(mine) == 1 {
				for i := range mine {
					if lim := limits[i]; lim.shows != nil {
						if why := lim.shows(w, l, dw, dl); why != "" {
							fails = append(fails, fmt.Sprintf("%s (%v): not as doc.go says (%s): %s", where, res.Inexact, lim.words, why))
						}
					}
				}
			}
		}
	}
	var counts []string
	for i, lim := range limits {
		counts = append(counts, fmt.Sprintf("%5d %s", met[i], lim.words))
		// The generated cases that reach some limits are past the first 200:
		// a short run judges the cuts it has, and says what it did not reach.
		if met[i] == 0 && testing.Short() {
			t.Logf("no case of a short run reaches: %s", lim.words)
		} else if met[i] == 0 {
			fails = append(fails, "no case reaches: "+lim.words)
		}
	}
	sort.Strings(counts)
	t.Logf("cuts that reach each limit:\n%s", strings.Join(counts, "\n"))
	for note, why := range unreached {
		if _, ok := byNote[note]; ok {
			t.Errorf("%q is both reached and not", note)
		}
		t.Logf("not reached: %s (%s)", note, why)
	}
	for i, f := range fails {
		if i >= 30 {
			t.Errorf("... and %d more", len(fails)-i)
			break
		}
		t.Error(f)
	}
}

// dumpParts names the parts of two dumps that differ.
func dumpParts(a, b dump) []string {
	var out []string
	add := func(p string, x, y any) {
		if !reflect.DeepEqual(x, y) {
			out = append(out, p)
		}
	}
	add("cols", a.Cols, b.Cols)
	add("rows", a.Rows, b.Rows)
	add("active", a.Active, b.Active)
	for _, s := range []struct {
		name string
		x, y bufDump
	}{{"normal", a.Normal, b.Normal}, {"alt", a.Alt, b.Alt}} {
		add(s.name+".length", s.x.Length, s.y.Length)
		add(s.name+".ybase", s.x.Ybase, s.y.Ybase)
		add(s.name+".x", s.x.X, s.y.X)
		add(s.name+".y", s.x.Y, s.y.Y)
		add(s.name+".region", [2]int{s.x.Top, s.x.Bottom}, [2]int{s.y.Top, s.y.Bottom})
		add(s.name+".saved", s.x.Saved, s.y.Saved)
		add(s.name+".tabs", s.x.Tabs, s.y.Tabs)
		add(s.name+".lines", s.x.Lines, s.y.Lines)
	}
	add("modes", a.Modes, b.Modes)
	add("pen", a.Pen, b.Pen)
	add("charset", a.Charset, b.Charset)
	add("title", a.Title, b.Title)
	add("icon", a.Icon, b.Icon)
	add("join", a.Join, b.Join)
	add("parser", a.Parser, b.Parser)
	add("palette", a.Palette, b.Palette)
	add("wedged", a.Wedged, b.Wedged)
	return out
}

// cellOf is one cell of a dumped line: its characters, its width and its pen.
type cellOf struct{ chars, width, pen string }

// cellsOf reads a dumped line's runs back into its cells (lineKey's format),
// and says whether cells past the width were kept.
func cellsOf(key string) ([]cellOf, bool) {
	runs := strings.Split(key, " ")
	hidden := strings.Contains(runs[0], "+hidden")
	var out []cellOf
	for _, r := range runs[1:] {
		star := strings.IndexByte(r, '*')
		n, _ := strconv.Atoi(r[:star])
		parts := strings.SplitN(r[star+1:], "#", 3)
		for ; n > 0; n-- {
			out = append(out, cellOf{parts[0], parts[1], parts[2]})
		}
	}
	return out, hidden
}

func blank(c cellOf) bool { return c.chars == "" || c.chars == "20" }

// eachLine calls fn with the lines that differ between two dumps, by screen.
func eachLine(dw, dl dump, fn func(where string, w, l []cellOf) string) string {
	for _, s := range []struct {
		name string
		x, y []string
	}{{"normal", dw.Normal.Lines, dl.Normal.Lines}, {"alt", dw.Alt.Lines, dl.Alt.Lines}} {
		for i := 0; i < min(len(s.x), len(s.y)); i++ {
			if s.x[i] == s.y[i] {
				continue
			}
			cw, _ := cellsOf(s.x[i])
			cl, _ := cellsOf(s.y[i])
			if why := fn(fmt.Sprintf("%s line %d", s.name, i), cw, cl); why != "" {
				return why
			}
		}
	}
	return ""
}

// blankOrAsPrinted: every cell a late window shows otherwise is blank, or holds
// the watching window's characters as a print of them makes the cell.
func blankOrAsPrinted(_, _ *Terminal, dw, dl dump) string {
	return eachLine(dw, dl, func(where string, w, l []cellOf) string {
		for i := 0; i < min(len(w), len(l)); i++ {
			if w[i] != l[i] && !blank(l[i]) && l[i].chars != w[i].chars {
				return fmt.Sprintf("%s, cell %d: %q where the watching window has %q", where, i, l[i].chars, w[i].chars)
			}
		}
		return ""
	})
}

// sameCharacters: every cell holds the watching window's characters; only
// pens differ.
func sameCharacters(dw, dl dump) string {
	return eachLine(dw, dl, func(where string, w, l []cellOf) string {
		for i := 0; i < min(len(w), len(l)); i++ {
			if w[i].chars != l[i].chars && !(blank(w[i]) && blank(l[i])) {
				return fmt.Sprintf("%s, cell %d: %q where the watching window has %q", where, i, l[i].chars, w[i].chars)
			}
		}
		return ""
	})
}

// printedTwice: a line a late window shows otherwise holds the watching
// window's line with one cell copied after itself, the rest one place on.
func printedTwice(_, _ *Terminal, dw, dl dump) string {
	return eachLine(dw, dl, func(where string, w, l []cellOf) string {
		i := 0
		for i < len(w) && i < len(l) && w[i] == l[i] {
			i++
		}
		if i == 0 || i >= len(l) {
			return where + ": no cell printed again"
		}
		// The character before the first cell that differs: one cell, or a wide one's two.
		k := 1
		if w[i-1].width == "0" && i >= 2 {
			k = 2
		}
		for j := i; j < min(i+k, len(l)); j++ {
			if l[j].chars != w[j-k].chars {
				return fmt.Sprintf("%s, cell %d: %q, not the character before it printed again (%q)", where, j, l[j].chars, w[j-k].chars)
			}
		}
		for j := i + k; j < len(l); j++ {
			if l[j] != w[j-k] {
				return fmt.Sprintf("%s, cell %d: the rest is not %d place(s) on", where, j, k)
			}
		}
		return ""
	})
}

// TestAnOSCStringCutPastTheBoundIsWrittenToDoNothing: the limit of an OSC
// string past the model's bound, cut before its end (doc.go). The state at
// the cut is exact (a late window is inside a string as the watching one is)
// and names the limit; the string it writes takes the rest to its end and
// dispatches nothing (its number aborted, as xterm's parser aborts it), so
// that what follows is never read as a string of its own: the browser's
// differential spec holds a late xterm.js to say nothing back and to end as
// the watching one but for what the whole string does there. A whole string
// past the bound is named over the model's bound at its end.
func TestAnOSCStringCutPastTheBoundIsWrittenToDoNothing(t *testing.T) {
	judged := 0
	for _, c := range stringCutCases() {
		if !strings.Contains(c.Name, "OSC") || strings.Contains(c.Name, "no handler") || strings.Contains(c.Name, "aborted") {
			continue
		}
		judged++
		k := c.Cuts[0]
		w := New(Options{Cols: c.Cols, Rows: c.Rows, Scrollback: c.Scrollback})
		for _, s := range c.Steps[:k.At] {
			apply(w, s)
		}
		res := serializeSafe(w)
		if !reflect.DeepEqual(res.Inexact, []string{noteStringCut}) || !exactNow(res.Inexact) || exactAfter(res.Inexact) {
			t.Errorf("%s: the state names %v", c.Name, res.Inexact)
		}
		l := New(Options{Cols: c.Cols, Rows: c.Rows, Scrollback: c.Scrollback})
		l.Write(res.Bytes)
		if d := dumpDiff(dumpTerminal(w), dumpTerminal(l)); d != "" {
			t.Errorf("%s: a late window differs at the cut: %s", c.Name, d)
		}
		if l.parser.state != stOSCString || l.parser.oscState != oscAbort {
			t.Errorf("%s: a late window's string is not one that does nothing (state %d, its string's %d)", c.Name, l.parser.state, l.parser.oscState)
		}
		for _, s := range c.Steps[k.At:] {
			apply(w, s)
			apply(l, s)
		}
		if !slices.Contains(w.over, "an OSC string") {
			t.Errorf("%s: the whole string past the bound is not named: %v", c.Name, w.over)
		}
		if len(l.over) != 0 {
			t.Errorf("%s: a late window's string met a bound: %v", c.Name, l.over)
		}
	}
	if judged < 13 {
		t.Fatalf("%d cases judged", judged)
	}
}
