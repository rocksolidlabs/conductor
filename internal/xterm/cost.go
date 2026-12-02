package xterm

import (
	"unicode/utf8"
	"unsafe"
)

// Not a port: the bounds the session reads before it takes a snapshot or
// has one written (DESIGN-T4 section 7): upper bounds in bytes, known
// without writing.

// out is the writer's output: it never holds more than its limit and a
// little, so that a write past the limit costs no more memory than the
// limit (it counts on, keeping nothing more).
type out struct {
	buf   []byte
	n     int // bytes written, kept or not
	limit int // 0: no limit
}

// outSlack is how far past its limit out may hold bytes.
const outSlack = 64 << 10

func (o *out) room(k int) bool {
	o.n += k
	if o.limit <= 0 {
		return true
	}
	if o.n > o.limit {
		return false
	}
	if need := len(o.buf) + k; need > cap(o.buf) {
		c := min(max(2*cap(o.buf), need, 4096), o.limit+outSlack)
		nb := make([]byte, len(o.buf), c)
		copy(nb, o.buf)
		o.buf = nb
	}
	return true
}

func (o *out) WriteString(s string) {
	if o.room(len(s)) {
		o.buf = append(o.buf, s...)
	}
}

func (o *out) WriteByte(c byte) error {
	if o.room(1) {
		o.buf = append(o.buf, c)
	}
	return nil
}

func (o *out) Write(p []byte) (int, error) {
	if o.room(len(p)) {
		o.buf = append(o.buf, p...)
	}
	return len(p), nil
}

// WriteRune writes r as UTF-8.
func (o *out) WriteRune(r rune) {
	if r < 0x80 {
		_ = o.WriteByte(byte(r))
		return
	}
	if o.room(utf8.RuneLen(r)) {
		o.buf = utf8.AppendRune(o.buf, r)
	}
}

// Len is the bytes written, kept or not.
func (o *out) Len() int { return o.n }

// digits is the length of n written in decimal.
func digits(n uint32) int {
	d := 1
	for n >= 10 {
		n /= 10
		d++
	}
	return d
}

// colorLen is the length of colorSGR(v, ...) for a colour of base 30 or 40.
func colorLen(v uint32, bg bool) int {
	switch v & attrCMMask {
	case attrCMP16:
		if bg && v&8 != 0 {
			return 4
		}
		return 3
	case attrCMP256:
		return 6 + digits(v&attrPColorMask)
	case attrCMRGB:
		return 8 + digits(v>>16&255) + digits(v>>8&255) + digits(v&255)
	}
	return 0
}

// sgrLen is the length of what sgr writes for a: CSI, sgrFor(a), m, and
// DECSCA where it protects.
func sgrLen(a attr) int {
	n := 3 + 1 + colorLen(a.fg, false) + colorLen(a.bg, true)
	for _, on := range [...]bool{a.fg&fgBold != 0, a.bg&bgDim != 0, a.bg&bgItalic != 0, a.fg&fgBlink != 0, a.fg&fgInverse != 0, a.fg&fgInvisible != 0, a.fg&fgStrikethrough != 0} {
		if on {
			n += 2
		}
	}
	if a.bg&bgOverline != 0 {
		n += 3
	}
	if a.ext.ext&extUnderlineStyle != 0 {
		n += 4
	} else if a.fg&fgUnderline != 0 {
		n += 2
	}
	if uc := a.ext.underlineColor(); uc&attrCMMask != 0 {
		n += colorLen(uc, false)
	}
	if a.bg&bgProtected != 0 {
		n += 5
	}
	return n
}

// penBound is the most the writer spends to make pen a: its SGR, the link
// before it closed and its own opened (or one let go made), the dance a pen
// SGR cannot make takes.
func penBound(t *Terminal, a attr) int {
	n := sgrLen(a) + 8
	if !natural(a) {
		n += 2*sgrLen(a) + 96
	}
	if a.ext.urlID != 0 {
		if l, ok := t.linkOf(a.ext.urlID); ok {
			n += len(l.id) + len(l.uri) + 24
		} else {
			n += 40
		}
	}
	return n
}

// cellBytes is the bytes a cell's characters take.
func cellBytes(l *line, c int) int {
	ct := l.content(c)
	if ct&contentIsCombined != 0 {
		if s, ok := l.combined[c]; ok {
			return len(s)
		}
		return 9
	}
	return utf8.RuneLen(rune(ct & contentCodepointMask))
}

// lineBound is the most the writer spends on a line: each run of one pen
// its pen made anew, each cell its characters (and a move) or the prints a
// recipe takes; the way into the next line with the cells it draws again.
func lineBound(t *Terminal, l *line) int {
	cols := min(t.cols, l.length)
	n, most, pb := 0, 0, 0
	prev := attr{fg: ^uint32(0)}
	for c := 0; c < cols; c++ {
		a := cellAttr(l, c)
		changed := !sameLookLink(a, prev)
		if changed {
			pb = penBound(t, a)
			prev = a
		}
		cb := cellBytes(l, c)
		switch cellKind(l, c) {
		case kContent:
			n += cb
			if changed {
				n += pb
			}
			if l.getWidth(c) == 0 {
				n += 8
			}
		case kErase:
			if changed {
				n += 16 + sgrLen(attr{bg: a.bg})
			}
		case kPen:
			n += 40 + pb
		default:
			n += 48 + pb + sgrLen(attr{bg: a.bg})
		}
		most = max(most, cb+pb+48)
	}
	return n + 4*most + 3*sgrMax + 128
}

// sgrMax is the most a pen's SGR takes.
const sgrMax = 3 + 1 + 2*20 + 7*2 + 3 + 4 + 18 + 5

// historySlack is what a written state may spend beside its lines' bounds
// when it keeps history: the line drawn before the first, CSI 3 J, the saved
// cursor written once that is let go.
func historySlack(t *Terminal) int {
	return t.cols + 3*sgrMax + 256
}

// fixedBound is the most the writer spends on all but the rows: the
// preamble, the modes, the colours a program set, the titles, both saved
// cursors, the tab stops and regions of both screens, entering the
// alternate screen, the pen, the character sets, the cursor (printed past
// the last column), the opens that mark lines for links with an id, and the
// sequence and character the stream was cut in.
func fixedBound(t *Terminal) int {
	n := 512
	n += 2 * (len(t.title) + len(t.iconName) + 16)
	for _, c := range t.pal {
		if c.set {
			n += 32
		}
	}
	n += 2 * (2*sgrMax + 2*48 + 128)
	n += 2 * (t.cols*8 + 32)
	n += 2*penBound(t, t.curAttr) + 2*sgrMax + 128
	if l := t.active.lines.get(t.active.ybase + min(t.active.y, t.rows-1)); l != nil && t.cols >= 2 {
		n += 2 * lineEndBound(t, l)
	}
	if l := t.normal.lines.get(t.normal.ybase + min(t.normal.y, t.rows-1)); l != nil && t.cols >= 2 {
		n += lineEndBound(t, l)
	}
	n += 4*len(t.parser.oscData) + 2*paramMaxLength*12 + 64
	for _, e := range t.lt.byNum {
		if e.key != "" {
			n += t.markerCount(e) * (len(e.data.id) + len(e.data.uri) + 16)
		}
	}
	return n + historySlack(t)
}

// lineEndBound is the most printing a row's last cells again takes.
func lineEndBound(t *Terminal, l *line) int {
	n := 0
	for c := max(t.cols-2, 0); c < t.cols; c++ {
		n += cellBytes(l, c) + penBound(t, cellAttr(l, c)) + 32
	}
	return n
}

// ScreenBound is an upper bound of the bytes Serialize writes with no
// history: the screens and what restores the modes. A written state is
// asked of a snapshot only when this fits the bytes allowed, so that
// Serialize never answers None (a test fills the worst screens and holds
// it to this).
func (t *Terminal) ScreenBound() int {
	n := fixedBound(t)
	for y := 0; y < t.rows; y++ {
		if l := t.normal.lines.get(t.normal.ybase + y); l != nil {
			n += lineBound(t, l)
		}
	}
	if t.active == t.alt {
		for y := 0; y < t.rows; y++ {
			if l := t.alt.lines.get(t.alt.ybase + y); l != nil && l != staleLine {
				n += lineBound(t, l)
			}
		}
	}
	return n
}

// ScreenBound is the terminal's, at the snapshot's moment.
func (s *Snapshot) ScreenBound() int { return s.t.ScreenBound() }

var (
	lineHeaderBytes = int(unsafe.Sizeof(line{}))
	terminalBytes   = int(unsafe.Sizeof(Terminal{})) + 2*int(unsafe.Sizeof(buffer{}))
	// linkCopyBytes is what a snapshot holds for a link: its copy of the
	// entry, and the entry's place in its table and its index.
	linkCopyBytes = int(unsafe.Sizeof(linkEntry{})) + 64
)

// SnapshotCost is an upper bound of the memory a snapshot taken now holds
// for as long as it lives: the lines' headers it copies, the tables it
// clones, and the cells the live terminal copies before it writes to a line
// the snapshot shares (at most every cell the terminal holds: the budget
// spent and the screens). At the bounds, DefaultMaxBytes and the screens'
// allowance and the headers.
func (t *Terminal) SnapshotCost() int {
	lines := t.normal.lines.length + t.alt.lines.length
	n := terminalBytes + lines*(lineHeaderBytes+8) + 8*(t.normal.lines.maxLength+t.alt.lines.maxLength)
	n += len(t.normal.tabs) + len(t.alt.tabs) + 4*len(t.parser.oscData)
	n += len(t.lt.byNum) * linkCopyBytes
	n += t.screensBytes() + t.pastEndBytes()
	n += t.used
	return n
}

// pastEndBytes is what a snapshot copies of the rows that show past a
// list's end: a header and the line it keeps alive.
func (t *Terminal) pastEndBytes() int {
	n := 0
	for _, b := range []*buffer{t.normal, t.alt} {
		for y := b.lines.length; y < b.ybase+t.rows && y < b.lines.maxLength; y++ {
			if l := b.lines.get(y); l != nil && l != staleLine {
				n += lineHeaderBytes + cap(l.data)*4 + l.mapBytes
			}
		}
	}
	return n
}

// screensBytes is what the screens' cells hold.
func (t *Terminal) screensBytes() int {
	n := 0
	for _, b := range []*buffer{t.normal, t.alt} {
		for y := b.ybase; y < b.lines.length; y++ {
			if l := b.lines.get(y); l != nil {
				n += cap(l.data)*4 + l.mapBytes
			}
		}
	}
	return n
}

// SerializeCost is an upper bound of the working memory Serialize takes for
// at most maxBytes: its output (which never grows past maxBytes and a
// little), the copies of a buffer's header a shorter history makes, the
// writer's tables. At MaxStateBytes about 4.1 MiB.
func (t *Terminal) SerializeCost(maxBytes int) int {
	if maxBytes <= 0 || maxBytes > MaxStateBytes {
		maxBytes = MaxStateBytes
	}
	return maxBytes + outSlack + terminalBytes + 64<<10
}

// SerializeCost is the terminal's, at the snapshot's moment.
func (s *Snapshot) SerializeCost(maxBytes int) int { return s.t.SerializeCost(maxBytes) }

// SnapshotCost is the terminal's.
func (s *Snapshot) SnapshotCost() int { return s.t.SnapshotCost() }

// Held is what the snapshot holds of its own: the lines' headers, the
// tables it cloned, and the cells it shares (counted, since the snapshot
// keeps them alive while the terminal goes on).
func (s *Snapshot) Held() int {
	t := s.t
	return terminalBytes + (t.normal.lines.length+t.alt.lines.length)*(lineHeaderBytes+8) + len(t.lt.byNum)*linkCopyBytes + t.screensBytes() + t.pastEndBytes() + t.used
}
