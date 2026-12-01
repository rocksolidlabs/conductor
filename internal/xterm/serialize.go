package xterm

import (
	"strconv"
	"strings"
)

// The writer: the state as bytes that bring a FRESH xterm.js 6.0.0 of the
// same size (and the same scrollback option) to the same state. Its order
// follows xterm.js 6.0.0's serialize addon (addons/addon-serialize, read at
// the 6.0.0 tag: the normal screen with what scrolled away, a wrapped line
// joined to the one before by autowrap, then the alternate screen, then the
// modes), and writes what the addon leaves out where a fresh terminal would
// differ: the scroll region, the saved cursor, the pen with its underline
// style and colour and its link, the cursor's pending wrap, the character
// that a mark after the cut joins, the character sets, the title and the
// sequence or character the stream was cut in.
//
// This is leg 0's slice: what Inexact names is not yet written exactly.

type writer struct {
	t       *Terminal
	b       strings.Builder
	pen     attr // the fresh terminal's pen
	penLink uint32
	x       int // its cursor's column on the line being drawn (cols: pending wrap)
	dirty   int // a cell a recipe wrote over, drawn again even where the fresh line had it
	inexact []string
}

// write writes the terminal's state for a fresh xterm.js of its size, and
// what it does not write exactly (Snapshot.Serialize gives it out).
func (t *Terminal) write() ([]byte, []string) {
	w := &writer{t: t, dirty: -1}
	w.screen(t.normal, true)
	if t.active == t.alt {
		w.region(t.normal)
		w.setPen(attr{}, 0)
		w.csi("?47h")
		w.screen(t.alt, false)
		if a := t.alt; a.savedY < t.rows {
			w.csi(itoa(a.savedY+1) + ";1H")
			w.x = 0
			w.savedHere(a, a.savedY, 0)
		}
	}
	b := t.active
	w.region(b)
	w.tabs(t.normal)
	w.tabs(b)
	if t.dec.origin {
		w.csi("?6h")
	}
	join := t.parser.precedingJoinState
	pendingWrap := b.x >= t.cols
	if pendingWrap && join == 0 {
		// The cursor waits past the last column: only a print there puts
		// it there. The last cell is printed again with its own pen, before
		// the character sets and insert mode, which would change it.
		w.reprint(b, t.cols)
		w.modesAndPen()
	} else if join != 0 {
		// The last thing was a print: a mark that comes next joins its
		// character. Printing that character again, last, gives the fresh
		// terminal the same; its pen is the pen (nothing changed it since).
		w.modesAndPen()
		if t.insertMode {
			w.note("a character to join printed again under insert mode")
		}
		cellAt := b.x - int(propWidth(join))
		if pendingWrap {
			w.reprint(b, t.cols)
		} else if cellAt >= 0 {
			w.reprintAt(b, cellAt)
		}
	} else {
		w.cup(b, b.x, b.y)
		w.modesAndPen()
	}
	w.pending()
	for _, c := range t.pal {
		if c.set {
			w.note("colours a program set (leg 3 writes them)")
			break
		}
	}
	if t.wedged {
		w.note("a write that threw in xterm, after which it parses nothing")
	}
	for _, o := range t.over {
		w.note("over the model's bound: " + o)
	}
	return []byte(w.b.String()), w.inexact
}

func (w *writer) note(what string) { w.inexact = append(w.inexact, what) }

func (w *writer) csi(s string) {
	w.b.WriteString("\x1b[")
	w.b.WriteString(s)
}

func itoa(n int) string { return strconv.Itoa(n) }

// cup moves the cursor to (x, y) of the screen, under origin mode as the
// terminal has it.
func (w *writer) cup(b *buffer, x, y int) {
	if w.t.dec.origin {
		y -= b.scrollTop
	}
	w.csi(itoa(y+1) + ";" + itoa(x+1) + "H")
}

// screen draws a buffer's lines top to bottom into the fresh terminal: the
// normal one with what scrolled away (each line past the screen scrolls the
// one at the top away, as the program's did), the alternate one, which has
// none.
func (w *writer) screen(b *buffer, normal bool) {
	t := w.t
	n := b.lines.length
	fillBg := uint32(0) // the erase bg the fresh terminal made the current line with
	w.x = 0
	row := 0
	if !normal {
		w.csi("H")
	}
	from := 0
	// The absolute line index the fresh terminal draws each line at: one
	// more than the program's while a line drawn first for the first line to
	// continue is still kept.
	offset := 0
	ed3At := -1
	if first := b.lines.get(0); first != nil && first.wrapped {
		// The first line continues one the buffer let go. A line is drawn
		// before it for it to continue; the normal screen lets it go with
		// ED 3 once the screen holds the rest (ED 3 drops what is above the
		// screen, that line alone then), the alternate one, always full,
		// as it draws its last line.
		offset = 1
		if normal {
			ed3At = t.rows - 1
		}
		w.setPen(attr{}, 0)
		w.b.WriteString(strings.Repeat(" ", t.cols))
		w.x = t.cols
		from, fillBg = w.wrapFirst(first, t.rows == 1)
		if t.rows > 1 {
			row = 1
		}
	}
	for i := 0; i < n; i++ {
		l := b.lines.get(i)
		if i == ed3At {
			w.csi("3J")
			offset = 0
			if b.savedY < i {
				// The saved cursor's line was drawn while the first line
				// was still kept: its index is right only now.
				w.csi(itoa(b.savedY+1) + ";1H")
				w.x = 0
				w.savedHere(b, b.savedY, 0)
				w.csi(itoa(row+1) + ";" + itoa(from+1) + "H")
				w.x = from
			}
		}
		if normal && offset == 0 {
			w.savedHere(b, i, from)
		}
		tail := contentEnd(l, t.cols)
		w.drawCells(l, from, tail, fillBg)
		var next *line
		if i+1 < n {
			next = b.lines.get(i + 1)
		}
		atBottom := row == t.rows-1
		if next == nil || !next.wrapped {
			w.drawNulls(l, max(tail, from), t.cols, fillBg, true)
			if next == nil {
				break
			}
			if w.pen.bg&(attrCMMask|attrRGBMask) != 0 {
				w.setPen(attr{}, w.penLink)
			}
			w.b.WriteString("\r\n")
			w.x, fillBg, from = 0, 0, 0
		} else {
			from, fillBg = w.wrapInto(l, next, tail, atBottom, fillBg)
		}
		if !atBottom {
			row++
		}
	}
}

// contentEnd is the column after a line's last cell with a character.
func contentEnd(l *line, cols int) int {
	for c := min(cols, l.length) - 1; c >= 0; c-- {
		if l.hasContent(c) {
			return c + max(l.getWidth(c), 1)
		}
	}
	return 0
}

// eraseLike says a cell holds no character and the attributes an erase
// gives (no fg, the bg's colour alone): ECH makes it.
func eraseLike(l *line, c int) bool {
	return l.content(c) == 1<<contentWidthShift && l.fg(c) == 0 && l.bg(c)&0xFC000000 == 0
}

// fillEqual says a cell is what the fresh terminal made the line with.
func fillEqual(l *line, c int, fillBg uint32) bool {
	return eraseLike(l, c) && sameColor(l.bg(c), fillBg)
}

func sameColor(a, b uint32) bool {
	return a&attrCMMask == b&attrCMMask && colorValue(a) == colorValue(b)
}

func colorValue(v uint32) uint32 {
	switch v & attrCMMask {
	case attrCMP16, attrCMP256:
		return v & attrPColorMask
	case attrCMRGB:
		return v & attrRGBMask
	}
	return 0
}

// drawCells draws a line's cells in [from, to), skipping empty ones the
// fresh line already has.
func (w *writer) drawCells(l *line, from, to int, fillBg uint32) {
	for c := from; c < to; {
		if l.hasContent(c) {
			w.printCell(l, c)
			c += max(l.getWidth(c), 1)
			continue
		}
		e := c + 1
		for e < to && !l.hasContent(e) {
			e++
		}
		w.drawNulls(l, c, e, fillBg, true)
		c = e
	}
}

// drawNulls draws the cells with no character in [from, to): runs that an
// erase gives by ECH with their bg; with skipFill, those the fresh line
// already holds are left.
func (w *writer) drawNulls(l *line, from, to int, fillBg uint32, skipFill bool) {
	for c := from; c < to; {
		if l.getWidth(c) == 0 {
			w.note("a cell of no width with no character")
			c++
			continue
		}
		if skipFill && fillEqual(l, c, fillBg) && c != w.dirty {
			c++
			continue
		}
		if !eraseLike(l, c) {
			e := c
			for e < to && !l.hasContent(e) && l.getWidth(e) != 0 && !eraseLike(l, e) {
				e++
			}
			if e == w.t.cols {
				w.penRunToEnd(l, c)
			} else {
				for k := c; k < e; k++ {
					w.emptyWithPen(l, k)
				}
			}
			c = e
			continue
		}
		run := 1
		for c+run < to && eraseLike(l, c+run) && sameColor(l.bg(c+run), l.bg(c)) && !(skipFill && fillEqual(l, c+run, fillBg) && c+run != w.dirty) {
			run++
		}
		w.moveTo(c)
		w.setPen(attr{bg: l.bg(c) & (attrCMMask | attrRGBMask)}, w.penLink)
		w.csi(itoa(run) + "X")
		c += run
	}
}

// placeholderWide is the wide character the recipes below print and then
// take apart.
const placeholderWide = "\u4e00"

// The cells with no character and attributes an erase does not give (a wide
// character's padding, a cell a print cut out of a wide one) are made the
// ways xterm makes them, on purpose.
//
// emptyWithPen, for a cell before the last column: a wide character over c
// and c+1, then a print at c+1 with the cell's pen, which empties c with
// that pen (InputHandler.print's first step); c+1 is drawn again after
// (dirty).
func (w *writer) emptyWithPen(l *line, c int) {
	a, link := cellAttr(l, c)
	w.x = -1
	w.moveTo(c)
	w.b.WriteString(placeholderWide)
	w.x = -1
	w.moveTo(c + 1)
	w.setPen(a, link)
	w.b.WriteString("x")
	w.x = c + 2
	w.dirty = c + 1
}

// penRunToEnd makes the cells from s to the last column such cells, right
// to left. The last: a wide character over the last two, then under insert
// mode a print before it with the cell's pen, which pushes the wide
// character's first half into the last column and empties it with that pen
// (BufferLine.insertCells' last step). Each one before: a wide character over
// it and the cell before, then a print at the cell before with its pen,
// which empties the wide character's second half with that pen
// (InputHandler.print's last step). The cell before s is drawn again after.
func (w *writer) penRunToEnd(l *line, s int) {
	cols := w.t.cols
	w.x = -1
	a, link := cellAttr(l, cols-1)
	w.moveTo(cols - 2)
	w.b.WriteString(placeholderWide)
	w.x = -1
	w.moveTo(cols - 2)
	w.setPen(a, link)
	w.csi("4h")
	w.b.WriteString("x")
	w.csi("4l")
	for c := cols - 2; c >= s; c-- {
		if c == 0 {
			w.note("a whole line of empty cells with a pen")
			break
		}
		a, link := cellAttr(l, c)
		w.x = -1
		w.moveTo(c - 1)
		w.b.WriteString(placeholderWide)
		w.x = -1
		w.moveTo(c - 1)
		w.setPen(a, link)
		w.b.WriteString("x")
	}
	w.x = -1
	if s < 1 {
		return
	}
	switch {
	case l.hasContent(s - 1):
		w.printCell(l, s-1)
	case l.getWidth(s-1) == 0 && s >= 2 && l.hasContent(s-2):
		w.printCell(l, s-2)
	default:
		w.dirty = s - 1
		w.drawNulls(l, s-1, s, 0, false)
	}
	w.x = -1
}

// moveTo puts the cursor at column c of the line being drawn.
func (w *writer) moveTo(c int) {
	if w.x != c {
		w.csi(itoa(c+1) + "G")
		w.x = c
	}
}

func cellAttr(l *line, c int) (attr, uint32) {
	a := attr{fg: l.fg(c), bg: l.bg(c)}
	var link uint32
	if a.bg&bgHasExtended != 0 {
		a.ext = l.ext[c]
		link = a.ext.urlID
	}
	return a, link
}

// printCell prints the character of cell c with its attributes.
func (w *writer) printCell(l *line, c int) {
	s := l.getString(c)
	r := []rune(s)
	if w.x != c || wcwidth(r[0]) == 0 {
		// A character of no width is printed after a sequence, so that it
		// takes a cell of its own as it did, rather than joining the one
		// before.
		w.csi(itoa(c+1) + "G")
	}
	a, link := cellAttr(l, c)
	w.setPen(a, link)
	w.b.WriteString(s)
	w.x = c + max(l.getWidth(c), 1)
}

// wrapInto goes from line l, drawn up to tail (the column after its last
// character), to the next line, which continues it: the fresh terminal's
// autowrap marks the next line wrapped, as the program's did. It returns
// where the next line's drawing goes on and the erase bg it was made with.
func (w *writer) wrapInto(l, next *line, tail int, atBottom bool, fillBg uint32) (int, uint32) {
	cols := w.t.cols
	if tail == cols {
		return w.wrapFirst(next, atBottom)
	}
	firstWide := next.hasContent(0) && next.getWidth(0) == 2
	if tail == cols-1 && firstWide {
		// The wide character did not fit: printed at the last column, it
		// wraps and leaves its padding there with its own pen, as it did.
		w.moveTo(cols - 1)
		a, link := cellAttr(next, 0)
		w.setPen(a, link)
		w.b.WriteString(next.getString(0))
		w.x = 2
		nf := uint32(0)
		if atBottom {
			nf = w.pen.bg & (attrCMMask | attrRGBMask)
		}
		pa, plink := cellAttr(l, cols-1)
		if !sameAttr(pa, a) || plink != link {
			w.fixUp(l, cols-1)
		}
		return 2, nf
	}
	// Spaces to the end, the wrap, then the line's empty tail drawn again
	// over the spaces from the row above.
	w.moveTo(tail)
	w.setPen(attr{}, 0)
	w.b.WriteString(strings.Repeat(" ", cols-tail))
	w.x = cols
	from, nf := w.wrapFirst(next, atBottom)
	w.fixUp(l, tail)
	return from, nf
}

// fixUp draws line l's empty cells from column from again, from the row
// below it (the line it wrapped into), and comes back.
func (w *writer) fixUp(l *line, from int) {
	if w.t.rows < 2 {
		w.note("a wrapped line on a terminal of one row")
		return
	}
	back := w.x
	w.csi("A")
	w.x = -1
	w.drawNulls(l, from, w.t.cols, 0, false)
	w.csi("B")
	w.x = -1
	w.moveTo(back)
}

// wrapFirst prints the next line's first cell with the cursor past the last
// column, which wraps; a first cell with no character is made by a space
// printed and stepped back over.
func (w *writer) wrapFirst(next *line, atBottom bool) (int, uint32) {
	if next.hasContent(0) {
		a, link := cellAttr(next, 0)
		w.setPen(a, link)
		fill := uint32(0)
		if atBottom {
			fill = w.pen.bg & (attrCMMask | attrRGBMask)
		}
		w.b.WriteString(next.getString(0))
		w.x = max(next.getWidth(0), 1)
		return w.x, fill
	}
	w.setPen(attr{}, 0)
	w.b.WriteString(" \b")
	w.x = 0
	return 0, 0
}

// setPen makes the fresh terminal's pen a (its colours by kind, its flags,
// its underline style and colour, kept even where no cell shows them) and
// its link.
func (w *writer) setPen(a attr, link uint32) {
	if sameAttr(w.pen, a) && w.penLink == link {
		return
	}
	if !sameAttr(w.pen, a) {
		w.csi(sgrFor(a) + "m")
		if a.bg&bgProtected != 0 {
			w.csi("1\"q")
		}
		w.pen = a
		w.pen.ext.urlID = w.penLink
	}
	if w.penLink != link {
		if link == 0 {
			w.b.WriteString("\x1b]8;;\x1b\\")
		} else {
			l, _ := w.t.linkOf(link)
			params := ""
			if l.id != "" {
				params = "id=" + l.id
			}
			w.b.WriteString("\x1b]8;" + params + ";" + l.uri + "\x1b\\")
		}
		w.penLink = link
		w.pen.ext.urlID = link
	}
}

// sameAttr compares what a viewer sees of two pens: colours by kind and
// value, flags, and the underline's style and colour.
func sameAttr(a, b attr) bool {
	const flags = 0xFC000000
	if a.fg&flags != b.fg&flags || a.bg&flags&^bgHasExtended != b.bg&flags&^bgHasExtended {
		return false
	}
	if !sameColor(a.fg, b.fg) || !sameColor(a.bg, b.bg) {
		return false
	}
	return a.ext.ext&extUnderlineStyle == b.ext.ext&extUnderlineStyle && sameColor(a.ext.underlineColor(), b.ext.underlineColor())
}

func colorSGR(v uint32, base, bright, ext int) []string {
	switch v & attrCMMask {
	case attrCMP16:
		c := int(v & attrPColorMask)
		if c&8 != 0 {
			return []string{itoa(bright + c&7)}
		}
		return []string{itoa(base + c&7)}
	case attrCMP256:
		return []string{itoa(ext), "5", itoa(int(v & attrPColorMask))}
	case attrCMRGB:
		return []string{itoa(ext), "2", itoa(int(v>>16) & 255), itoa(int(v>>8) & 255), itoa(int(v) & 255)}
	}
	return nil
}

// sgrFor is the SGR that takes any pen to a: SGR 0 first, then each part.
func sgrFor(a attr) string {
	p := []string{"0"}
	p = append(p, colorSGR(a.fg, 30, 90, 38)...)
	p = append(p, colorSGR(a.bg, 40, 100, 48)...)
	for _, f := range []struct {
		on   bool
		code string
	}{
		{a.fg&fgBold != 0, "1"}, {a.bg&bgDim != 0, "2"}, {a.bg&bgItalic != 0, "3"},
		{a.fg&fgBlink != 0, "5"}, {a.fg&fgInverse != 0, "7"}, {a.fg&fgInvisible != 0, "8"},
		{a.fg&fgStrikethrough != 0, "9"}, {a.bg&bgOverline != 0, "53"},
	} {
		if f.on {
			p = append(p, f.code)
		}
	}
	if s := (a.ext.ext & extUnderlineStyle) >> 26; s != 0 && a.fg&fgUnderline != 0 {
		p = append(p, "4:"+itoa(int(s)))
	}
	if uc := a.ext.underlineColor(); uc != 0 {
		p = append(p, colorSGR(uc, 0, 0, 58)...)
	}
	return strings.Join(p, ";")
}

// region writes the scroll region where it is not the whole screen.
func (w *writer) region(b *buffer) {
	if b.scrollTop != 0 || b.scrollBottom != w.t.rows-1 {
		w.csi(itoa(b.scrollTop+1) + ";" + itoa(b.scrollBottom+1) + "r")
	}
}

func (w *writer) tabs(b *buffer) {
	for c := 0; c < w.t.cols; c++ {
		if b.tab(c) != (c%tabStopWidth == 0) {
			w.note("tab stops other than every 8 columns")
			return
		}
	}
}

// savedHere makes the fresh terminal's saved cursor the buffer's, when the
// line being drawn is at the absolute index the saved cursor holds (an
// index, which may be a line that scrolled away: DECSC saves the index its
// line has as it is drawn). The cursor comes back to where the drawing is.
func (w *writer) savedHere(b *buffer, index, back int) {
	if index != b.savedY || b.savedX == 0 && b.savedY == 0 && b.savedAttr == (attr{}) && b.savedCharset == nil {
		return
	}
	if b.savedCharset != nil {
		w.note("a saved cursor with a character set")
	}
	if b.savedX >= w.t.cols {
		w.note("a saved cursor past the last column")
	}
	w.x = -1
	w.moveTo(min(b.savedX, w.t.cols-1))
	w.setPen(attr{fg: b.savedAttr.fg, bg: b.savedAttr.bg}, w.penLink)
	w.b.WriteString("\x1b7")
	w.x = -1
	w.moveTo(back)
}

// reprint prints again the last cell of the cursor's row, which leaves the
// cursor past the last column.
func (w *writer) reprint(b *buffer, cols int) {
	l := b.lines.get(b.ybase + b.y)
	c := cols - 1
	if l.getWidth(c) == 0 && c > 0 && l.getWidth(c-1) == 2 {
		c--
	}
	if !l.hasContent(c) {
		w.note("the cursor past the last column over an empty cell")
		w.cup(b, cols-1, b.y)
		return
	}
	w.reprintAt(b, c)
}

func (w *writer) reprintAt(b *buffer, c int) {
	l := b.lines.get(b.ybase + b.y)
	if !l.hasContent(c) {
		w.note("the character to join is gone")
		w.cup(b, c, b.y)
		return
	}
	w.cup(b, c, b.y)
	a, link := cellAttr(l, c)
	w.setPen(a, link)
	w.b.WriteString(l.getString(c))
}

// modesAndPen writes everything that does not move the cursor: the pen, the
// modes, the cursor's shape, the title.
func (w *writer) modesAndPen() {
	t := w.t
	var m []string
	add := func(on bool, s string) {
		if on {
			m = append(m, s)
		}
	}
	add(t.dec.applicationCursorKeys, "?1h")
	add(t.dec.applicationKeypad, "?66h")
	add(t.dec.bracketedPaste, "?2004h")
	add(t.convertEol, "20h")
	add(t.dec.reverseWraparound, "?45h")
	add(t.dec.sendFocus, "?1004h")
	add(!t.dec.wraparound, "?7l")
	add(t.cursorHidden, "?25l")
	add(t.dec.synchronizedOutput, "?2026h")
	add(t.cursorBlinkOpt == 2, "?12h")
	add(t.cursorBlinkOpt == 1, "?12l")
	switch t.mouseProtocol {
	case mouseX10:
		m = append(m, "?9h")
	case mouseVT200:
		m = append(m, "?1000h")
	case mouseDrag:
		m = append(m, "?1002h")
	case mouseAny:
		m = append(m, "?1003h")
	}
	switch t.mouseEncoding {
	case encSGR:
		m = append(m, "?1006h")
	case encSGRPixels:
		m = append(m, "?1016h")
	}
	if t.dec.cursorStyle != shapeNone {
		v := 2 * t.dec.cursorStyle
		if t.dec.cursorBlink == 2 {
			v--
		}
		m = append(m, itoa(v)+" q")
	}
	for _, s := range m {
		w.csi(s)
	}
	if t.title != "" {
		w.b.WriteString("\x1b]2;" + t.title + "\x1b\\")
	}
	if t.iconName != "" {
		w.b.WriteString("\x1b]1;" + t.iconName + "\x1b\\")
	}
	if t.glevel != 0 || t.gcharsets != [4]*charset{} {
		w.note("character sets")
	}
	w.setPen(t.curAttr, t.curAttr.ext.urlID)
	if t.insertMode {
		w.csi("4h")
	}
}

// pending writes what the stream was cut in: the sequence the parser is in
// (made again from its state) and the bytes of a character not yet whole.
func (w *writer) pending() {
	p := &w.t.parser
	switch p.state {
	case stGround:
	case stEscape:
		w.b.WriteString("\x1b")
	case stEscapeIntermediate:
		w.b.WriteString("\x1b")
		w.collected(p.collect)
	case stCSIIgnore:
		// Nothing a CSI being ignored holds matters: it dispatches nothing.
		w.b.WriteString("\x1b[0<")
	case stCSIEntry, stCSIParam, stCSIIntermediate:
		w.b.WriteString("\x1b[")
		prefix, inter := splitCollect(p.collect)
		if prefix != 0 {
			w.b.WriteByte(prefix)
		}
		if p.state != stCSIEntry {
			w.b.WriteString(paramsText(&p.params))
		}
		w.collected(inter)
	case stOSCString:
		w.b.WriteString("\x1b]")
		if p.oscID >= 0 {
			w.b.WriteString(itoa(p.oscID))
		}
		if p.oscState == oscPayload {
			w.b.WriteString(";" + string(p.oscData))
		}
		if p.oscState == oscAbort || p.oscOver {
			w.note("a string cut where the model keeps none of it")
		}
	default:
		w.note("a device control or other string cut")
	}
	w.b.Write(w.t.decoder.pending())
}

func (w *writer) collected(c uint32) {
	var bs []byte
	for ; c != 0; c >>= 8 {
		bs = append([]byte{byte(c)}, bs...)
	}
	w.b.Write(bs)
}

// splitCollect separates a CSI's prefix (one of < = > ?, collected first)
// from its intermediates.
func splitCollect(c uint32) (byte, uint32) {
	var bs []byte
	for ; c != 0; c >>= 8 {
		bs = append([]byte{byte(c)}, bs...)
	}
	if len(bs) > 0 && bs[0] >= 0x3c && bs[0] <= 0x3f {
		var rest uint32
		for _, b := range bs[1:] {
			rest = rest<<8 | uint32(b)
		}
		return bs[0], rest
	}
	return 0, c
}

// paramsText writes parameters that a parser reading them reaches the same
// params with: each value (held at its bound), its sub-parameters (":" for
// one with no digits yet), and one more separator where digits were refused.
func paramsText(p *params) string {
	var s strings.Builder
	for i := 0; i < p.length; i++ {
		if i > 0 {
			s.WriteByte(';')
		}
		if v := p.params[i]; v != 0 {
			s.WriteString(itoa(int(v)))
		}
		for _, sv := range p.subParams(i) {
			s.WriteByte(':')
			if sv >= 0 {
				s.WriteString(itoa(int(sv)))
			}
		}
	}
	if p.rejectDigits {
		s.WriteByte(';')
	}
	if p.rejectSubDigits {
		s.WriteByte(':')
	}
	return s.String()
}
