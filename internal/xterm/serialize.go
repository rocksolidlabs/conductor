package xterm

import "strconv"

// The writer: the state as bytes that bring a FRESH xterm.js 6.0.0 of the
// same size (and the same scrollback option), or one the page has just reset
// (its begin: CAN, then reset() and resize()), to the same state. Its order
// follows xterm.js 6.0.0's serialize addon (addons/addon-serialize, read at
// the 6.0.0 tag): the normal screen with what scrolled away, a wrapped line
// joined to the one before by autowrap, then the alternate screen, then the
// modes. It writes what the addon leaves out where a fresh terminal would
// differ: every cell's attributes as xterm holds them (colours by kind,
// underline styles and colours, links, the bits a restored cursor leaves),
// empty cells that carry a pen, the scroll regions, the tab stops, both saved
// cursors, the pen, the character sets, the cursor's pending wrap, the
// character a mark after the cut joins, the colours a program set, the title
// and the sequence or character the stream was cut in.
//
// Every byte is something xterm.js parses to exactly the state; what the
// writer cannot bring a fresh xterm.js to exactly is named in the result's
// Inexact (the limits are listed in the package's doc), never written as an
// approximation.
//
// What the writer sends that could destroy something, each safe because the
// terminal it writes for is a fresh or just reset xterm.js of the same size
// (the attach proves the viewer is one before it is sent):
//
//   - CSI 3 J (erase the history): once, while the history holds only the
//     line the writer drew above the first one so that it continues it;
//   - CSI ? 47 h and l (the alternate screen, the cursor not saved): where
//     the alternate screen holds nothing the state keeps; leaving it clears
//     it, which is the point (its saved cursor is written last);
//   - CSI 4 h (insert mode): around one print at the end of a row, where what
//     it pushes out of the row is a placeholder;
//   - CSI M (delete a line): on the alternate screen's last row while that
//     row is still blank;
//   - ESC 8 (restore the cursor): only from a save the writer made, at the
//     same place;
//   - CSI ? 25 l, CSI ? 2026 h and the modes: the state's own, sent last.
//
// It sends no query (nothing makes xterm answer), no RIS, no window
// operation.

type writer struct {
	t     *Terminal
	b     out
	limit int // past this many bytes the write gives up (0: no limit)

	pen    attr  // the fresh terminal's pen (its urlID is the model's number, or deadMark)
	penURL int64 // the fresh pen's link: urlNone, urlDead or the model's number
	opened map[uint32]int

	x, row int // the fresh terminal's cursor: column (-1 unknown) and screen row
	inAlt  bool
	fill   uint32 // the bg colour the current row's erased cells were made with
	dirtyA int    // cells [dirtyA, dirtyB) of the current row hold placeholders
	dirtyB int

	created       int                     // lines the fresh normal screen has made (its rows to start with)
	marks         map[uint32]map[int]bool // the fresh normal screen's links' marked lines, by line id
	altMarks      map[uint32]map[int]bool // the alternate screen's, by row
	keyedAt       map[bool]map[int][]uint32
	altFill       []uint32 // each alternate row's fill
	altSavedDirty bool     // the alternate screen's saved cursor was used
	origin        bool     // origin mode is on: rows count from the region's top
	late          bool     // both saved cursors are written: no restore may be used
	drawn         int      // the normal screen's lines the writer drew (its history and its screen)

	notes []string
}

const (
	urlNone    = 0
	urlDead    = -1
	urlScratch = -2 // a link the writer opened for its own ends: matches nothing
	deadMark   = 1 << 31
)

// write writes the terminal's state; ok is false when it passed limit.
func (t *Terminal) write(limit int) (out []byte, notes []string, ok bool) {
	w := &writer{t: t, limit: limit, opened: map[uint32]int{}, created: t.rows, marks: map[uint32]map[int]bool{}, altMarks: map[uint32]map[int]bool{}}
	w.b.limit = limit
	w.run()
	if limit > 0 && w.b.Len() > limit {
		return nil, w.notes, false
	}
	return w.b.buf, w.notes, true
}

func (w *writer) run() {
	t := w.t
	w.preamble()
	w.normalBuffer()
	if t.active == t.alt {
		w.toNormalCursor()
		w.altBuffer()
	} else {
		w.regionAndTabs(t.normal)
		w.altSavedInactive()
	}
	w.finish()
}

func (w *writer) note(what string) {
	for _, n := range w.notes {
		if n == what {
			return
		}
	}
	w.notes = append(w.notes, what)
}

func (w *writer) full() bool { return w.limit > 0 && w.b.Len() > w.limit }

func (w *writer) csi(s string) {
	w.b.WriteString("\x1b[")
	w.b.WriteString(s)
}

func itoa(n int) string { return strconv.Itoa(n) }

// cha moves the cursor to column c of the current row.
func (w *writer) cha(c int) {
	if w.x != c {
		w.csiN(c+1, 'G')
		w.x = c
	}
}

// csiN writes CSI n final, n in decimal.
func (w *writer) csiN(n int, final byte) {
	var d [24]byte
	i := len(d)
	i--
	d[i] = final
	for {
		i--
		d[i] = byte('0' + n%10)
		n /= 10
		if n == 0 {
			break
		}
	}
	i -= 2
	d[i], d[i+1] = 0x1b, '['
	_, _ = w.b.Write(d[i:])
}

// cup moves the cursor to (c, r) of the screen (origin mode is off while the
// writer draws).
func (w *writer) cup(c, r int) {
	if w.origin {
		w.csi(itoa(r-w.t.active.scrollTop+1) + ";" + itoa(c+1) + "H")
	} else {
		w.csi(itoa(r+1) + ";" + itoa(c+1) + "H")
	}
	w.x, w.row = c, r
}

// ---- Cells ----

// The kinds of cell, by what makes one.
const (
	kContent = iota // a character: printed
	kPadding        // no width and no character: a wide character's second half, or one left alone
	kErase          // no character, the attributes an erase gives: ECH
	kPen            // no character, width 1, any other attributes: xterm's own ways
	kOther          // no character and a width print never leaves
)

func cellKind(l *line, c int) int {
	ct := l.content(c)
	switch {
	case ct&contentHasContent != 0:
		return kContent
	case ct>>contentWidthShift == 0:
		return kPadding
	case ct != blankContent:
		return kOther
	case l.fg(c) == 0 && l.bg(c)&0xFC000000 == 0:
		return kErase
	}
	return kPen
}

// cellAttr is a cell's attributes, its extended ones only where it holds
// them.
func cellAttr(l *line, c int) attr {
	a := attr{fg: l.fg(c), bg: l.bg(c)}
	if a.bg&bgHasExtended != 0 {
		a.ext = l.ext[c]
	}
	return a
}

// colorValue is the part of a colour its kind reads.
func colorValue(v uint32) uint32 {
	switch v & attrCMMask {
	case attrCMP16, attrCMP256:
		return v & attrPColorMask
	case attrCMRGB:
		return v & attrRGBMask
	}
	return 0
}

func sameColor(a, b uint32) bool {
	return a&attrCMMask == b&attrCMMask && colorValue(a) == colorValue(b)
}

// sameLook compares two pens' colours by kind and value, their flags (the
// extended bit among them) and their underline's style and colour; links
// are compared apart.
func sameLook(a, b attr) bool {
	const flags = 0xFC000000
	return a.fg&flags == b.fg&flags && a.bg&flags == b.bg&flags && sameColor(a.fg, b.fg) && sameColor(a.bg, b.bg) &&
		a.ext.ext&extUnderlineStyle == b.ext.ext&extUnderlineStyle && sameColor(a.ext.underlineColor(), b.ext.underlineColor())
}

// natural says SGR and OSC 8 alone make the pen: the extended bit set
// exactly when there is an underline style or a link, the underline flag
// exactly when there is a style. Any other pen came from a restored cursor
// (which restores colours and flags, never the extended attributes).
func natural(a attr) bool {
	style := a.ext.ext&extUnderlineStyle != 0
	if (a.bg&bgHasExtended != 0) != (style || a.ext.urlID != 0) {
		return false
	}
	if (a.fg&fgUnderline != 0) != style {
		return false
	}
	return a.ext.underlineColor()&attrCMMask != attrCMP16
}

func colorSGR(v uint32, base, bright, ext int) string {
	switch v & attrCMMask {
	case attrCMP16:
		c := int(v & attrPColorMask)
		if c&8 != 0 {
			return ";" + itoa(bright+c&7)
		}
		return ";" + itoa(base+c&7)
	case attrCMP256:
		return ";" + itoa(ext) + ";5;" + itoa(int(v&attrPColorMask))
	case attrCMRGB:
		return ";" + itoa(ext) + ";2;" + itoa(int(v>>16)&255) + ";" + itoa(int(v>>8)&255) + ";" + itoa(int(v)&255)
	}
	return ""
}

// sgrFor is the SGR (after CSI, before m) that takes any pen to a's colours,
// flags, underline style and colour; the extended bit then follows the style
// and the pen's link. An underline flag with no style is SGR 4 (style 1).
func sgrFor(a attr) string {
	s := "0" + colorSGR(a.fg, 30, 90, 38) + colorSGR(a.bg, 40, 100, 48)
	for _, f := range [...]struct {
		on   bool
		code string
	}{
		{a.fg&fgBold != 0, ";1"}, {a.bg&bgDim != 0, ";2"}, {a.bg&bgItalic != 0, ";3"},
		{a.fg&fgBlink != 0, ";5"}, {a.fg&fgInverse != 0, ";7"}, {a.fg&fgInvisible != 0, ";8"},
		{a.fg&fgStrikethrough != 0, ";9"}, {a.bg&bgOverline != 0, ";53"},
	} {
		if f.on {
			s += f.code
		}
	}
	if st := (a.ext.ext & extUnderlineStyle) >> 26; st != 0 {
		s += ";4:" + itoa(int(st))
	} else if a.fg&fgUnderline != 0 {
		s += ";4"
	}
	if uc := a.ext.underlineColor(); uc&attrCMMask != 0 {
		s += colorSGR(uc, 0, 0, 58)
	}
	return s
}

// sgr writes sgrFor(a), and DECSCA where the pen protects what it prints,
// and notes the pen it leaves.
func (w *writer) sgr(a attr) {
	w.csi(sgrFor(a) + "m")
	if a.bg&bgProtected != 0 {
		w.csi("1\"q")
	}
	style := a.ext.ext & extUnderlineStyle
	if style == 0 && a.fg&fgUnderline != 0 {
		style = 1 << 26
	}
	w.pen.fg = a.fg
	w.pen.bg = a.bg &^ bgHasExtended
	w.pen.ext.ext = style | a.ext.ext&(attrCMMask|attrRGBMask)
	w.pen.updateExtended()
}

// setPen makes the fresh terminal's pen a (its link the model's number in
// a.ext.urlID). A pen SGR and OSC 8 cannot make is made by a restored cursor.
func (w *writer) setPen(a attr) {
	if !natural(a) {
		if !sameLook(w.pen, a) || !w.urlMatches(a.ext.urlID) {
			w.penTrick(a)
		}
		return
	}
	want := a
	want.bg &^= bgHasExtended
	have := w.pen
	have.bg &^= bgHasExtended
	// The extended bit follows the style and the link: SGR or OSC 8 sets
	// it again; with the link as it is, only SGR can.
	if !sameLook(have, want) || w.urlMatches(a.ext.urlID) && w.pen.bg&bgHasExtended != a.bg&bgHasExtended {
		w.sgr(a)
	}
	w.setURL(a.ext.urlID)
}

// urlMatches says the fresh pen's link is the model's link num.
func (w *writer) urlMatches(num uint32) bool {
	if num == 0 {
		return w.penURL == urlNone
	}
	if _, ok := w.t.linkOf(num); !ok {
		return w.penURL == urlDead
	}
	return w.penURL == int64(num)
}

// setURL makes the fresh pen's link the model's link num: none, an open of
// it, or a link xterm has let go.
func (w *writer) setURL(num uint32) {
	if w.urlMatches(num) {
		return
	}
	if num == 0 {
		w.b.WriteString("\x1b]8;;\x1b\\")
		w.penURL = urlNone
		w.pen.ext.urlID = 0
		w.pen.updateExtended()
		return
	}
	l, ok := w.t.linkOf(num)
	if !ok {
		w.deadURL()
		return
	}
	back, row := w.x, w.row
	moved := false
	if w.late && w.x < w.t.cols {
		// The open marks the line the cursor is on: one the model marked,
		// and the cursor comes back.
		if r := w.markedRow(num); r >= 0 && r != w.row {
			w.cup(0, r)
			moved = true
		}
	}
	defer func() {
		if moved {
			w.cup(max(back, 0), row)
			if back < 0 {
				w.x = -1
			}
		}
	}()
	params := ""
	if l.id != "" {
		params = "id=" + l.id
	} else {
		w.opened[num]++
		if w.opened[num] > 1 {
			w.note(NoteLinkRuns)
		}
	}
	w.b.WriteString("\x1b]8;" + params + ";" + l.uri + "\x1b\\")
	w.penURL = int64(num)
	w.mark()
	w.pen.ext.urlID = num
	w.pen.updateExtended()
}

// The notes after which the written state is still exact as it stands:
// only later bytes can show the difference (and NoteLinkRuns, none).
const (
	noteAltRoom  = "an alternate screen with room for more rows than the screen"
	noteTabsPast = "tab stops a wider size left past the last column"
	// noteStringCut: the stream was cut inside an OSC string past the model's
	// bound, which the model let go of. The late window is inside a string as
	// the watching one is; at its end the watching window's handler acts on
	// it, and the late window's string does nothing.
	noteStringCut = "an OSC string past the model's bound, cut before its end: a late window takes the rest of it and does nothing with it"
)

// The notes after which what shows is exact (every row of both screens as
// xterm's renderer reads it, the cursors, the regions, the saved cursors,
// the tab stops, the active screen, the modes, the pen) and the lists hold
// otherwise: rows kept out of view, which only a later growth can show.
const (
	noteAltKept   = "rows the alternate screen keeps out of view"
	noteBelow     = "lines kept below the screen"
	noteShortList = "a screen whose last rows read past its list's end"
)

// noteAltSavedPast is the alternate screen's saved cursor past its rows
// while the screen is not up: read only by a restore after the screen is
// entered again with no save between, not by what shows.
const noteAltSavedPast = "the alternate screen's saved cursor past its rows, while it is not up"

// noteHiddenCells: the alternate screen's lines keep cells past a narrower
// width (xterm sizes them only to grow), which do not show; a later widening
// shows them in a watching window. noteWideLast: a wide character in the
// last column, its second half past the width, which no print can put
// there: drawn blank.
const (
	noteHiddenCells = "cells the alternate screen keeps past its width"
	noteWideLast    = "a wide character the last column cannot hold"
)

// noteNoLine is a row that shows a slot holding no line: drawn blank.
const noteNoLine = "a row of the screen with no line in its slot"

// exactNow says a written state with these notes is exact at the cut;
// exactAfter, that it stays so whatever follows; exactShown, that what
// shows is exact at the cut (and exactNow or what the lists keep out of
// view).
func exactNow(inexact []string) bool {
	for _, s := range inexact {
		if s != NoteLinkRuns && s != noteAltRoom && s != noteTabsPast && s != noteLinkMarks && s != noteStringCut {
			return false
		}
	}
	return true
}

func exactShown(inexact []string) bool {
	for _, s := range inexact {
		if !exactNow([]string{s}) && s != noteAltKept && s != noteBelow && s != noteShortList && s != noteAltSavedPast && s != noteHiddenCells {
			return false
		}
	}
	return true
}

// shownAfter says what shows stays exact through later bytes that resize
// nothing: the lists' rows out of view come into view only by a growth. (An
// alternate screen's room is not among them: a cursor saved before it
// scrolls into the room is restored on another row.)
func shownAfter(inexact []string) bool {
	for _, s := range inexact {
		if s != NoteLinkRuns && s != noteAltKept && s != noteBelow && s != noteShortList && s != noteAltSavedPast {
			return false
		}
	}
	return true
}

func exactAfter(inexact []string) bool {
	for _, s := range inexact {
		if s != NoteLinkRuns {
			return false
		}
	}
	return true
}

// NoteLinkRuns is the one limit no buffer shows: a link without an id whose
// cells the writer reaches in more than one run is numbered once a run by
// the fresh terminal, so hovering lights one run of it.
const NoteLinkRuns = "a link without an id written in more than one run (hovering lights one run)"

// deadURL gives the fresh pen the number of a link xterm has let go (cells
// keep the number of a link whose last marker went): a link opened on the
// alternate screen, which leaving it lets go.
func (w *writer) deadURL() {
	if w.inAlt {
		w.deadURLInAlt()
		return
	}
	w.csi("?47h")
	w.b.WriteString("\x1b]8;;d\x1b\\")
	w.csi("?47l")
	w.penURL = urlDead
	w.pen.ext.urlID = deadMark
	w.pen.updateExtended()
}

// deadURLInAlt does it on the alternate screen: the link is opened on the
// last row while that row is still blank, and the row deleted (which lets its
// marker go) and made again blank.
func (w *writer) deadURLInAlt() {
	t := w.t
	last := t.rows - 1
	if w.row >= last || w.late {
		w.note("a link xterm let go, on the alternate screen's last row")
		return
	}
	back, row := w.x, w.row
	w.cup(0, last)
	w.b.WriteString("\x1b]8;;d\x1b\\")
	w.penURL = urlDead
	w.pen.ext.urlID = deadMark
	w.pen.updateExtended()
	w.csi("M")
	w.altFill[last] = w.pen.bg & (attrCMMask | attrRGBMask)
	w.cup(max(back, 0), row)
}

// penTrick makes a pen only a restored cursor makes: its colours and flags
// saved with the extended bit as wanted, its underline style and colour set
// after, then the cursor restored, which restores colours and flags and keeps
// the rest. On the normal screen the alternate screen's saved cursor is used
// (written last); on the alternate screen its own (written after its cells).
func (w *writer) penTrick(a attr) {
	if w.late {
		w.note("a pen only a restored cursor makes, printed last")
		return
	}
	// A restore puts a cursor past the last column back on it: every caller
	// moves the cursor after, but the one that needs it past (the wrap's
	// print), which never asks for this pen.
	if a.fg&fgUnderline != 0 && a.bg&bgHasExtended == 0 {
		w.note("an underline with no extended attributes")
		return
	}
	if !w.inAlt {
		w.csi("?47h")
	}
	w.altSavedDirty = true
	w.sgr(attr{fg: a.fg, bg: a.bg})
	if a.bg&bgHasExtended != 0 && w.pen.bg&bgHasExtended == 0 {
		w.b.WriteString("\x1b]8;;t\x1b\\")
	} else if a.bg&bgHasExtended == 0 && w.pen.bg&bgHasExtended != 0 {
		w.b.WriteString("\x1b]8;;\x1b\\")
	}
	w.b.WriteString("\x1b7")
	ext := "0"
	if st := (a.ext.ext & extUnderlineStyle) >> 26; st != 0 {
		ext += ";4:" + itoa(int(st))
	}
	if uc := a.ext.underlineColor(); uc&attrCMMask != 0 {
		if uc&attrCMMask == attrCMP16 {
			w.note("an underline colour of the 16 colours")
		}
		ext += colorSGR(uc, 0, 0, 58)
	}
	w.csi(ext + "m")
	w.b.WriteString("\x1b]8;;\x1b\\\x1b8")
	if !w.inAlt {
		w.csi("?47l")
	}
	w.x = min(w.x, w.t.cols-1)
	w.penURL = urlNone
	w.pen = attr{fg: a.fg, bg: a.bg, ext: extAttrs{ext: a.ext.ext & (extUnderlineStyle | attrCMMask | attrRGBMask)}}
	if a.ext.urlID != 0 {
		// OSC 8 sets the extended bit, which a cell with a link has.
		w.setURL(a.ext.urlID)
	}
}
