package xterm

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/rocksolidlabs/conductor/internal/proto"
)

// A written state is sent in SCROLLBACK frames of at most proto.MaxOutput
// bytes (internal/session's writeReplay, through FrameEnd), and the page
// writes each frame to its terminal as it comes. xterm.js 6.0.0's decoder
// keeps the bytes of a character two writes split, and reads a kept
// continuation byte with no bits of its own (0x80) as missing: the character
// is dropped. A frame therefore ends on a whole character.

// edgeChars are characters with such a byte: a letter of three bytes (the
// review's), a dash and a wide character of four bytes, everyday text.
var edgeChars = []struct{ name, s string }{
	{"a three-byte letter", "\u1001"},
	{"a dash", "\u2014"},
	{"a wide character of four bytes", "\U00020000"},
}

// edgeCase is a stream whose written state, at 40 x 4, has c's bytes
// across a frame's edge, the edge after its first at bytes: lines of
// history of a two-byte letter, then a line of as many plain letters as it
// takes, c, and text. ok is false when no such stream was found.
func edgeCase(c string, at int) (corpusCase, bool) {
	const cols, rows = 40, 4
	stream := func(lines, pad int) string {
		return strings.Repeat(strings.Repeat("\u00e9", cols), lines) + strings.Repeat("a", pad) + c + "ABC words"
	}
	offset := func(s string) int {
		m := New(Options{Cols: cols, Rows: rows, Scrollback: 500})
		m.Write([]byte(s))
		return bytes.Index(m.Snapshot().Serialize(MaxStateBytes, 500).Bytes, []byte(c))
	}
	target := proto.MaxOutput - at
	for lines := 150; lines < 200; lines++ {
		// A plain letter adds a byte; a row it wraps onto adds a few more.
		est := target - offset(stream(lines, 0))
		for pad := min(est, 2*cols); pad >= max(est-12, 0); pad-- {
			s := stream(lines, pad)
			if offset(s) != target {
				continue
			}
			cc := corpusCase{Name: fmt.Sprintf("a character at a frame's edge: %s, the edge after its byte %d", c, at), Cols: cols, Rows: rows, Scrollback: 500}
			add(&cc, s)
			cuts(&cc, "the character across the edge")
			add(&cc, " more\r\nwords after")
			return cc, true
		}
	}
	return corpusCase{}, false
}

// frameCases are the review's sequence (a title of two-byte letters puts a
// three-byte letter at byte 16,382 of the state), a character of each kind
// with the edge after each of its bytes but the last, and a state that ends
// inside a character (the stream cut after its second byte, a 0x80).
func frameCases() []corpusCase {
	review := corpusCase{Name: "a character at a frame's edge: the review's title of two-byte letters", Cols: 20, Rows: 4, Scrollback: 5}
	add(&review, "\x1b]0;"+strings.Repeat("\u00e9", 8168)+"A\x1b\\\u1001ABC\x1b[H")
	cuts(&review, "after the title and the letters")
	add(&review, "\x1b[2;1Hwords after")
	out := []corpusCase{review}
	for _, c := range edgeChars {
		for at := 1; at < len(c.s); at++ {
			if cc, ok := edgeCase(c.s, at); ok {
				out = append(out, cc)
			}
		}
	}
	frag := corpusCase{Name: "a character at a frame's edge: a state that ends inside a dash", Cols: 40, Rows: 4, Scrollback: 500}
	add(&frag, strings.Repeat("\u00e9", 40*203)+"words "+"\u2014"[:2])
	cuts(&frag, "the stream cut after the dash's second byte")
	add(&frag, "\u2014"[2:]+" after", " and a dash \u2014 whole")
	return append(out, frag)
}

// The frames of every state: at most proto.MaxOutput bytes each, the whole
// state in order, each ending on a whole character but a fragment the state
// itself ends with; a terminal written the frames one by one holds what one
// written the state at once holds, and what the watching terminal holds.
func TestAStateIsSentInFramesOfWholeCharacters(t *testing.T) {
	cases := frameCases()
	// Each character with the edge after each of its bytes but the last.
	want := 1
	for _, c := range edgeChars {
		want += len(c.s) - 1
	}
	if got := len(cases) - 1; got != want {
		t.Fatalf("%d cases put a character across a frame's edge, of %d", got, want)
	}
	for _, c := range cases {
		m := New(Options{Cols: c.Cols, Rows: c.Rows, Scrollback: c.Scrollback})
		for _, s := range c.Steps[:c.Cuts[0].At] {
			apply(m, s)
		}
		res := m.Snapshot().Serialize(MaxStateBytes, c.Scrollback)
		if len(res.Bytes) <= proto.MaxOutput {
			t.Fatalf("%s: a state of %d bytes is one frame", c.Name, len(res.Bytes))
		}
		var joined []byte
		frames := 0
		for b := res.Bytes; len(b) > 0; frames++ {
			n := FrameEnd(b, proto.MaxOutput)
			if n <= 0 || n > proto.MaxOutput {
				t.Fatalf("%s: a frame of %d bytes", c.Name, n)
			}
			if n < len(b) && !utf8.Valid(b[:n]) {
				t.Errorf("%s: frame %d does not end on a whole character: %q", c.Name, frames, b[max(n-4, 0):n])
			}
			joined = append(joined, b[:n]...)
			b = b[n:]
		}
		if !bytes.Equal(joined, res.Bytes) {
			t.Fatalf("%s: the frames are not the state", c.Name)
		}
		framed := New(Options{Cols: c.Cols, Rows: c.Rows, Scrollback: c.Scrollback})
		for _, f := range frames64(res.Bytes) {
			framed.Write(f)
		}
		whole := New(Options{Cols: c.Cols, Rows: c.Rows, Scrollback: c.Scrollback})
		whole.Write(res.Bytes)
		if d := dumpDiff(dumpTerminal(whole), dumpTerminal(framed)); d != "" {
			t.Errorf("%s: the state written in frames against the state written at once: %s", c.Name, d)
		}
		if d := dumpDiff(dumpTerminal(m), dumpTerminal(framed)); d != "" {
			t.Errorf("%s: the state written in frames against the watching terminal: %s", c.Name, d)
		}
		for _, s := range c.Steps[c.Cuts[0].At:] {
			apply(m, s)
			apply(framed, s)
		}
		if d := dumpDiff(dumpTerminal(m), dumpTerminal(framed)); d != "" {
			t.Errorf("%s: at the end: %s", c.Name, d)
		}
	}
}

// frames64 is frames' cut of b, the bytes themselves.
func frames64(b []byte) [][]byte {
	var out [][]byte
	for len(b) > 0 {
		n := FrameEnd(b, proto.MaxOutput)
		out = append(out, b[:n])
		b = b[n:]
	}
	return out
}

// A state no longer than a frame is one frame; a longer one is cut at the
// frame's bound where a character begins there, and before the character
// the bound would cut otherwise; a fragment a state ends with is not cut
// from the frame before it unless the bound falls inside it.
func TestFrameEnd(t *testing.T) {
	for _, c := range []struct {
		b    string
		max  int
		want int
	}{
		{"abcd", 4, 4},
		{"abcde", 4, 4},
		{"ab\u1001", 4, 2},
		{"abc\u1001", 4, 3},
		{"a\u1001b", 4, 4},
		{"\U00020000\U00020000", 5, 4},
		{"abcd\U00020000", 7, 4},
		{"abcde\xe2\x80", 6, 5},
		{"abcde\xe2\x80", 7, 7},
	} {
		if got := FrameEnd([]byte(c.b), c.max); got != c.want {
			t.Errorf("FrameEnd(%q, %d) = %d, want %d", c.b, c.max, got, c.want)
		}
	}
}
