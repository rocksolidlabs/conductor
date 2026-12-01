package xterm

import (
	"maps"
	"slices"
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
	// of them), left out to fit the bytes allowed.
	WholeLessHistory
	// None: not even the screen and what restores the modes fit. No bytes.
	None
)

// SerializeResult is the written state and what it is.
type SerializeResult struct {
	Outcome Outcome
	Bytes   []byte
	// Omitted is the lines of history left out to fit the bytes allowed
	// (those past the view's lines are not counted: the view keeps none).
	Omitted int
	// Inexact names what the bytes do not bring a fresh xterm.js to exactly.
	Inexact []string
}

// Snapshot is a terminal's state at one moment.
type Snapshot struct {
	t *Terminal
}

// Snapshot takes the terminal's state as it is now. It costs a header a line
// (about 150 bytes) and the links' table's index; the lines' cells are
// shared until either side writes to them.
func (t *Terminal) Snapshot() *Snapshot {
	c := *t
	c.runes, c.repBuf = nil, nil
	c.over = slices.Clone(t.over)
	c.parser.oscData = slices.Clone(t.parser.oscData)
	c.lt = linkTable{t: &c, byNum: maps.Clone(t.lt.byNum), byKey: map[string]*linkEntry{}, next: t.lt.next}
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
	return &nb
}

// Size is the snapshot's columns and rows.
func (s *Snapshot) Size() (cols, rows int) { return s.t.cols, s.t.rows }

// Serialize writes the snapshot for a fresh xterm.js of its size, in at most
// maxBytes (MaxStateBytes when 0 or more), with at most maxLines lines of
// history (the view keeps no more; negative: none).
func (s *Snapshot) Serialize(maxBytes, maxLines int) SerializeResult {
	if maxBytes <= 0 || maxBytes > MaxStateBytes {
		maxBytes = MaxStateBytes
	}
	maxLines = max(maxLines, 0)
	history := s.t.normal.ybase
	keep := min(history, maxLines)
	res := s.withHistory(keep)
	if len(res.Bytes) <= maxBytes {
		return res
	}
	// The screen and the modes come first: with no history, does it fit?
	if none := s.withHistory(0); len(none.Bytes) > maxBytes {
		return SerializeResult{Outcome: None, Inexact: none.Inexact}
	}
	lo, hi := 0, keep // lo fits, hi does not
	for hi-lo > 1 {
		mid := (lo + hi) / 2
		if r := s.withHistory(mid); len(r.Bytes) <= maxBytes {
			lo = mid
		} else {
			hi = mid
		}
	}
	res = s.withHistory(lo)
	res.Outcome = WholeLessHistory
	res.Omitted = keep - lo
	return res
}

// withHistory writes the state with the newest n lines of history.
func (s *Snapshot) withHistory(n int) SerializeResult {
	t := s.t
	drop := t.normal.ybase - n
	if drop <= 0 {
		b, inexact := t.write()
		return SerializeResult{Outcome: Whole, Bytes: b, Inexact: inexact}
	}
	c := *t
	c.normal = t.normal.withoutOldest(&c, drop)
	c.alt = t.alt
	c.active = c.normal
	if t.active == t.alt {
		c.active = c.alt
	}
	b, inexact := c.write()
	if t.normal.savedY < drop {
		inexact = append(inexact, "a saved cursor on a line of history left out")
	}
	return SerializeResult{Outcome: Whole, Bytes: b, Inexact: inexact}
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
