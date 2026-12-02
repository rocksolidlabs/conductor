package xterm

import (
	"slices"
	"unicode/utf8"
)

// Not a port: what the model gives out. A Snapshot is the terminal's state
// at one moment, which nothing changes after: it shares the lines' storage
// with the live terminal (each side copies a line before it writes to it), so
// taking one copies the lines' headers and not their cells, and it can be
// written out with no lock held.

// MaxStateBytes is the most Serialize may be asked to write.
const MaxStateBytes = 4 << 20

// Outcome says what a written state is.
type Outcome int

const (
	// Whole: everything, with as much history as the view keeps.
	Whole Outcome = iota
	// WholeLessHistory: everything but the oldest lines of history (Omitted
	// of them), left out to fit the bytes allowed or to begin on a line's
	// first row (lineStart).
	WholeLessHistory
	// None: not even the screen and what restores the modes fit. No bytes.
	None
)

// SerializeResult is the written state and what it is.
type SerializeResult struct {
	Outcome Outcome
	Bytes   []byte
	// Omitted is the lines of history left out of those asked, to fit the
	// bytes allowed or to begin on a line's first row (those past the
	// view's lines are not counted: the view keeps none).
	Omitted int
	// Inexact names what the bytes do not bring a fresh xterm.js to exactly.
	Inexact []string
}

// FrameEnd is where the first frame of a written state b ends when b is sent
// in frames of at most max bytes (at least utf8.UTFMax): at max, or before
// the character max would cut, so that each frame ends on a whole character.
// xterm.js 6.0.0 drops a character whose bytes two writes split after a
// continuation byte with no bits of its own (0x80): the decoder keeps the
// bytes and reads that one as missing. A fragment the state ends with (the
// stream was cut inside a character) is sent as it is, in the last frame.
func FrameEnd(b []byte, max int) int {
	if len(b) <= max {
		return len(b)
	}
	n := max
	for k := 1; k < utf8.UTFMax && !utf8.RuneStart(b[n]); k++ {
		n--
	}
	return n
}

// Snapshot is a terminal's state at one moment.
type Snapshot struct {
	t *Terminal
}

// Snapshot takes the terminal's state as it is now. It costs a header a line
// (about 150 bytes), a copy of the links' entries and their markers' index;
// the lines' cells are shared until either side writes to them.
func (t *Terminal) Snapshot() *Snapshot {
	c := *t
	c.runes, c.repBuf = nil, nil
	c.over = slices.Clone(t.over)
	c.parser.oscData = slices.Clone(t.parser.oscData)
	// The links' entries are the snapshot's own (an entry's markers change as
	// the terminal writes): what it needs of each, its number, id and address;
	// its markers' lines and count are in its index.
	c.lt = linkTable{t: &c, byNum: make(map[uint32]*linkEntry, len(t.lt.byNum)), byKey: map[string]*linkEntry{}, next: t.lt.next}
	entries := make([]linkEntry, len(t.lt.byNum))
	i := 0
	for num, e := range t.lt.byNum {
		entries[i] = linkEntry{num: e.num, data: e.data, key: e.key}
		c.lt.byNum[num] = &entries[i]
		i++
	}
	c.marks = t.indexMarks()
	c.normal = t.normal.snapshot(&c)
	c.alt = t.alt.snapshot(&c)
	c.active = c.normal
	if t.active == t.alt {
		c.active = c.alt
	}
	return &Snapshot{t: &c}
}

func (b *buffer) snapshot(t *Terminal) *buffer {
	nb := *b
	nb.t = t
	nb.markers = nil
	nb.tabs = slices.Clone(b.tabs)
	n := b.lines.length
	nb.lines = &circular{arr: make([]*line, max(b.lines.maxLength, n)), length: n, maxLength: b.lines.maxLength, b: &nb}
	headers := make([]line, n)
	for i := 0; i < n; i++ {
		l := b.lines.get(i)
		if l == nil {
			continue
		}
		l.shared = true
		headers[i] = *l
		headers[i].t = t
		nb.lines.arr[i] = &headers[i]
	}
	// The rows that show past the list's end (xterm's own, after a growth
	// into a full list) read the slot the live list has there: the same line
	// where the slot is one the list holds, and copied where it is not.
	for i := n; i < b.ybase+t.rows && i < nb.lines.maxLength; i++ {
		if l := b.lines.get(i); l != nil && l != staleLine {
			l.shared = true
			h := *l
			h.t = t
			nb.lines.arr[i] = &h
		}
	}
	return &nb
}

// Size is the snapshot's columns and rows.
func (s *Snapshot) Size() (cols, rows int) { return s.t.cols, s.t.rows }

// Serialize writes the snapshot for a fresh xterm.js of its size (or one
// the page has just reset), in at most maxBytes (MaxStateBytes when 0 or
// more), with at most maxLines lines of history (rows above the screen at
// the snapshot's size; the view keeps no more; negative: none), the first
// written beginning a line where the history is cut (lineStart). It needs no
// lock: nothing changes a snapshot.
func (s *Snapshot) Serialize(maxBytes, maxLines int) SerializeResult {
	if maxBytes <= 0 || maxBytes > MaxStateBytes {
		maxBytes = MaxStateBytes
	}
	maxLines = max(maxLines, 0)
	t := s.t
	if t.gaveUp {
		return SerializeResult{Outcome: None, Inexact: []string{"the model gave up: " + t.WhyUnusable()}}
	}
	keep := min(t.normal.ybase, maxLines)
	// The bounds plan it: the whole in one write where they say it fits.
	// They are taken newest first, only as far as they are needed.
	bounds := make([]int, 0, min(keep, 1024))
	bound := func(i int) int {
		for len(bounds) <= i {
			bounds = append(bounds, lineBound(t, t.normal.lines.get(t.normal.ybase-1-len(bounds))))
		}
		return bounds[i]
	}
	screens := t.ScreenBound()
	total, fits := screens, true
	for i := 0; i < keep && fits; i++ {
		total += bound(i)
		fits = total <= maxBytes
	}
	if fits {
		if n := t.lineStart(keep); n == keep {
			if res, ok := s.withHistory(keep, maxBytes); ok {
				return res
			}
		} else if res, ok := s.withHistory(n, maxBytes); ok {
			res.Outcome, res.Omitted = WholeLessHistory, keep-n
			return res
		}
	}
	none, ok := s.withHistory(0, maxBytes)
	if !ok {
		return SerializeResult{Outcome: None, Inexact: none.Inexact}
	}
	// The newest lines that fit by their bounds, which are never less than
	// what the writer spends on them, beside what the screens took.
	room := maxBytes - len(none.Bytes) - historySlack(t)
	none.Bytes = nil
	n := 0
	for n < keep && room-bound(n) >= 0 {
		room -= bound(n)
		n++
	}
	n = t.lineStart(n)
	res, ok := s.withHistory(n, maxBytes)
	for !ok && n > 0 {
		// Not reached while the bounds hold (a test says they do).
		n = t.lineStart(n / 2)
		res, ok = s.withHistory(n, maxBytes)
	}
	if !ok {
		return SerializeResult{Outcome: None, Inexact: none.Inexact}
	}
	if n < keep {
		res.Outcome = WholeLessHistory
		res.Omitted = keep - n
	}
	return res
}

// lineStart is n, the newest lines of history a state is to hold, made the
// most that begins on a line's first row: where the server cuts the history
// (n of more), the first row it keeps is never one that continues a row it
// leaves out, so a window that opens begins on a whole line. It leaves out
// at most one wrapped line's rows less one. The history's own first row
// (n all of it) is the model's, as xterm.js holds it. Where every row kept
// continues the one before and the screen's first row does too (one line
// longer than the rows kept), no row begins a line: n is kept, the cut
// inside that line.
func (t *Terminal) lineStart(n int) int {
	b := t.normal
	if n <= 0 || n >= b.ybase {
		return n
	}
	for m := n; m > 0; m-- {
		if l := b.lines.get(b.ybase - m); l == nil || !l.wrapped {
			return m
		}
	}
	if l := b.lines.get(b.ybase); l != nil && l.wrapped {
		return n
	}
	return 0
}

// withHistory writes the state with the newest n lines of history, giving
// up past maxBytes.
func (s *Snapshot) withHistory(n, maxBytes int) (SerializeResult, bool) {
	t := s.t
	drop := t.normal.ybase - n
	if drop <= 0 {
		b, inexact, ok := t.write(maxBytes)
		return SerializeResult{Outcome: Whole, Bytes: b, Inexact: inexact}, ok
	}
	c := *t
	c.markShift = drop
	c.normal = t.normal.withoutOldest(&c, drop)
	c.alt = t.alt
	c.active = c.normal
	if t.active == t.alt {
		c.active = c.alt
	}
	b, inexact, ok := c.write(maxBytes)
	if t.normal.savedY < drop && !defaultSaved(t.normal) {
		inexact = append(inexact, "a saved cursor on a line of history left out")
	}
	return SerializeResult{Outcome: Whole, Bytes: b, Inexact: inexact}, ok
}

// withoutOldest is the buffer with its oldest n lines left out.
func (b *buffer) withoutOldest(t *Terminal, n int) *buffer {
	nb := *b
	nb.t = t
	c := *b.lines
	c.b = &nb
	c.start += n
	c.length -= n
	nb.lines = &c
	nb.ybase -= n
	nb.ydisp = max(nb.ydisp-n, 0)
	nb.savedY = max(nb.savedY-n, 0)
	return &nb
}
