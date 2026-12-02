package xterm

import (
	"fmt"
	"strings"
	"testing"
)

// A cut inside a sequence: the writer makes the parser's state again from
// what it holds (finish.go, pending), and a late window must then read
// whatever follows as the stream goes on. For a cut inside every kind of
// sequence the parser can be in (each of its states, with and without a
// prefix, parameters and intermediates, entered by ESC and by C1), a fresh
// terminal fed the written state and then any next character (every code
// point to 0x9f, a letter of two bytes and one of three), then a second one
// of a few that move the parser on, then text and a string's end, holds at
// each step what the terminal that read the stream whole holds. The model is
// the port the browser's differential spec holds to xterm.js, and the
// sequences the reviews named are in the corpora (handlers_test.go,
// ignoreCutCases) for the browser.

var pendingPrefixes = []string{
	// ESC and its intermediates.
	"\x1b", "\x1b(", "\x1b !", "\x1b$(",
	// CSI: entry, parameters, sub-parameters, a prefix, intermediates.
	"\x1b[", "\x1b[0", "\x1b[00", "\x1b[1", "\x1b[;", "\x1b[:", "\x1b[1:", "\x1b[1:2", "\x1b[?", "\x1b[?0", "\x1b[>1;2",
	"\x1b[$", "\x1b[0$", "\x1b[1$", "\x1b[? $", "\x1b[!", "\u009b", "\u009b0", "\u009b?",
	// CSI ignored: a prefix byte after parameters, a parameter byte after an intermediate.
	"\x1b[0<", "\x1b[0?", "\x1b[0>", "\x1b[0=", "\x1b[00<", "\x1b[<<", "\x1b[?<", "\x1b[1<", "\x1b[;<", "\x1b[:<", "\x1b[1:<",
	"\x1b[$0", "\x1b[$<", "\x1b[1$0", "\x1b[?$0", "\x1b[0<1;2", "\x1b[0<\x01", "\x1b[0<\x7f", "\u009b0<", "\u009b<<",
	// DCS: entry, parameters, a prefix, intermediates, a string no handler takes.
	"\x1bP", "\x1bP0", "\x1bP1", "\x1bP;", "\x1bP?", "\x1bP?0", "\x1bP$", "\x1bP0$", "\x1bP1;2|", "\x1bPp", "\x1bPpab", "\u0090", "\u00900",
	// DCS ignored.
	"\x1bP0<", "\x1bP0?", "\x1bP00<", "\x1bP<<", "\x1bP?<", "\x1bP1<", "\x1bP;<", "\x1bP:<", "\x1bP$0", "\x1bP$<", "\x1bP1$0",
	"\x1bP0<\x01", "\u00900<",
	// OSC, SOS, PM, APC; and strings a C1 control opens inside another sequence.
	"\x1b]", "\x1b]2", "\x1b]2;ab", "\x1b]1x", "\u009d", "\u009d2;t", "\x1bX", "\x1b^ab", "\x1b_",
	"\x1b[1;2\u009d", "\x1b[0<\u009d", "\x1bP0<\u009d2;t", "\x1b(\u0098", "\x1b[?1\u009f",
}

// pendingNext are the characters a second step takes: ones that move the
// parser from where the first left it.
var pendingNext = []string{"0", ";", ":", "<", "?", "$", " ", "m", "q", "p", "X", "\\", "\x07", "\x1b", "\u009c", "\u00e9"}

// pendingFirst are the next characters that a second step follows: one of
// each class the parser's table tells apart.
var pendingFirst = []string{"\x00", "\x07", "\x0a", "\x18", "\x1a", "\x1b", "\x1c", " ", "!", "$", "0", "9", ":", ";", "<", "?", "@", "P", "X", "[", "\\", "]", "^", "_", "m", "p", "q", "~", "\x7f", "\u0080", "\u0090", "\u0098", "\u009b", "\u009c", "\u009d", "\u00e9", "\u1001"}

// parserKey is the parser's state as what follows reads it: the state, the
// parameters (with what they refuse), what was collected.
func parserKey(t *Terminal) string {
	p := &t.parser
	return fmt.Sprintf("%d|%s|%d|%v|%v|%v", p.state, paramsArray(&p.params), p.collect, p.params.rejectDigits, p.params.rejectSubDigits, p.params.digitIsSub)
}

func TestACutInsideASequenceGoesOnAsTheStream(t *testing.T) {
	const tail = "1;2mX\x1b\\Z\x07Y"
	var rests [][]string
	for c := rune(0); c < 0xa0; c++ {
		rests = append(rests, []string{string(c), tail})
	}
	for _, f := range pendingFirst {
		for _, n := range pendingNext {
			rests = append(rests, []string{f, n, tail})
		}
	}
	rests = append(rests, []string{"\u00e9", "123mX"}, []string{"\u00e9", "123mX\x1b\\Z"})
	states := map[int]bool{}
	judged := 0
	for _, pre := range pendingPrefixes {
		head := "words\r\n" + pre
		a := New(Options{Cols: 12, Rows: 3})
		a.Write([]byte(head))
		states[a.parser.state] = true
		res := a.Snapshot().Serialize(MaxStateBytes, 0)
		if !exactAfter(res.Inexact) {
			t.Logf("%q: written inexactly (%v): not judged", pre, res.Inexact)
			continue
		}
		judged++
		var first string
		n := 0
		for _, rest := range rests {
			w := New(Options{Cols: 12, Rows: 3})
			l := New(Options{Cols: 12, Rows: 3})
			w.Write([]byte(head))
			l.Write(res.Bytes)
			d := ""
			if kw, kl := parserKey(w), parserKey(l); kw != kl {
				d = "at the cut: the parser " + kw + " against " + kl
			}
			for i := 0; d == "" && i < len(rest); i++ {
				w.Write([]byte(rest[i]))
				l.Write([]byte(rest[i]))
				if kw, kl := parserKey(w), parserKey(l); kw != kl {
					d = fmt.Sprintf("then %q: the parser %s against %s", strings.Join(rest[:i+1], ""), kw, kl)
				}
			}
			if d == "" {
				if x := dumpDiff(dumpTerminal(w), dumpTerminal(l)); x != "" {
					d = fmt.Sprintf("then %q: %s", strings.Join(rest, ""), x)
				}
			}
			if d != "" {
				if n == 0 {
					first = d
				}
				n++
			}
		}
		if n > 0 {
			t.Errorf("a cut after %q, written %q: %d of %d continuations differ; the first %s", pre, pendingOf(res.Bytes), n, len(rests), first)
		}
	}
	for s := stGround + 1; s <= stDCSPassthrough; s++ {
		if !states[s] {
			t.Errorf("no prefix reaches the parser's state %d", s)
		}
	}
	t.Logf("%d cuts judged, %d continuations each", judged, len(rests))
}

// pendingOf is the written state's last bytes, from its last ESC or C1 start.
func pendingOf(b []byte) string {
	s := string(b)
	i := strings.LastIndexAny(s, "\x1b\u0090\u009b\u009d\u0098\u009e\u009f")
	if i < 0 {
		return ""
	}
	return s[i:]
}
