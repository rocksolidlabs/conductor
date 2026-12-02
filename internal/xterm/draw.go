package xterm

import "unicode/utf8"

// The writer's drawing of the two screens (serialize.go says what it is for).
// A row is drawn left to right onto a row of erased cells; the cells xterm
// makes only as a side effect of a print (empty cells with a pen, a wide
// character's second half left alone) are made by those very prints, on
// purpose, with what they disturb drawn again after.

// placeholderWide is the wide character the recipes print and take apart.
const placeholderWide = "\u4e00"

// ---- Printing a cell ----

// cellText is what printing a cell's characters gives back: the string, the
// width print gives it, and whether print gives exactly the cell.
func cellText(l *line, c int) (string, int, bool) {
	s := l.getString(c)
	r0, n := utf8.DecodeRuneInString(s)
	w0 := wcwidth(r0)
	for _, r := range s[n:] {
		if wcwidth(r) != 0 {
			return s, w0, false
		}
	}
	if w0 == 0 && len(s) > n {
		// Marks after a character of no width do not join it.
		return s, w0, false
	}
	return s, w0, w0 == l.getWidth(c)
}

// printable says a cell's characters print back to it, within the row.
func printable(l *line, c, cols int) bool {
	_, wd, ok := cellText(l, c)
	return ok && c+max(wd, 1) <= cols
}

// asCell is what a cell printed with pen a holds: its extended attributes
// only where the pen has the extended bit.
func asCell(a attr) attr {
	if a.bg&bgHasExtended == 0 {
		a.ext = extAttrs{}
	}
	return a
}

func sameLookLink(a, b attr) bool { return sameLook(a, b) && a.ext.urlID == b.ext.urlID }

// blankCell erases cell c of line l on the current row in the cell's pen,
// the cursor left on it: a wide character in the last column, which no print
// can put there, shows blank in a fresh terminal (not what the row held
// before, such as the writer's own fill that made it wrap).
func (w *writer) blankCell(l *line, c int) {
	w.setPen(cellAttr(l, c))
	if w.x != c {
		w.x = -1
		w.cha(c)
	}
	w.csi("X")
	w.x = c
}

// printCell prints cell c of line l on the current row, its pen made first
// (where the cursor is), then a move to it unless the cursor is there.
func (w *writer) printCell(l *line, c int, move bool) {
	if ct := l.content(c); ct&contentIsCombined == 0 {
		// One character: no string made.
		r := rune(ct & contentCodepointMask)
		wd := wcwidth(r)
		if wd != int(ct>>contentWidthShift) {
			w.note("a cell whose characters print would not give its width")
		}
		if wd == 2 && c+1 >= w.t.cols {
			w.note("cells the alternate screen keeps past its width")
			w.blankCell(l, c)
			return
		}
		if wd == 2 && cellKind(l, c+1) != kPadding {
			w.note("a wide character without its second half")
		} else if wd == 2 && !sameLookLink(cellAttr(l, c), cellAttr(l, c+1)) {
			w.note("a wide character whose second half has other attributes")
		}
		w.setPen(cellAttr(l, c))
		if move || w.x != c || wd == 0 {
			w.x = -1
			w.cha(c)
		}
		w.b.WriteRune(r)
		w.mark()
		w.x = c + max(wd, 1)
		return
	}
	s, wd, ok := cellText(l, c)
	if !ok {
		w.note("a cell whose characters print would not give its width")
	}
	if wd == 2 && c+1 >= w.t.cols {
		w.note("cells the alternate screen keeps past its width")
		w.blankCell(l, c)
		return
	}
	if wd == 2 && cellKind(l, c+1) != kPadding {
		// A re-wrap that reads past a line's end leaves one.
		w.note("a wide character without its second half")
	} else if wd == 2 && !sameLookLink(cellAttr(l, c), cellAttr(l, c+1)) {
		w.note("a wide character whose second half has other attributes")
	}
	w.setPen(cellAttr(l, c))
	if move || w.x != c || wd == 0 {
		// A character of no width is printed after a sequence, so that it
		// takes a cell of its own rather than joining the one before.
		w.x = -1
		w.cha(c)
	}
	w.print(s)
	w.x = c + max(wd, 1)
}

// ---- A row ----

// drawRow draws cells [from, cols) of line l on the current row, whose cells
// there are erased in w.fill, but for the placeholders in [dirtyA, dirtyB).
// wraps says a wrap into the next line follows, which makes a last cell
// empty with a pen by itself.
func (w *writer) drawRow(l *line, from int, wraps bool) {
	cols := w.t.cols
	for c := from; c < cols && !w.full(); {
		switch cellKind(l, c) {
		case kContent:
			w.printCell(l, c, false)
			c += max(l.getWidth(c), 1)
		case kErase:
			e := c + 1
			for e < cols && cellKind(l, e) == kErase && sameColor(l.bg(e), l.bg(c)) {
				e++
			}
			if sameColor(l.bg(c), w.fill) {
				// Only the placeholders in the run need erasing.
				if a, b := max(c, w.dirtyA), min(e, w.dirtyB); a < b {
					w.erase(a, b, l.bg(c))
				}
			} else {
				w.erase(c, e, l.bg(c))
			}
			c = e
		case kPen:
			e := c + 1
			for e < cols && cellKind(l, e) == kPen {
				e++
			}
			switch {
			case e < cols:
				for k := c; k < e; k++ {
					w.emptyWithPen(l, k)
				}
				w.dirtyA, w.dirtyB = e, e+1
			case wraps:
				// The last cell is the wrap's to make.
				for k := c; k < cols-1; k++ {
					w.emptyWithPen(l, k)
				}
			default:
				w.penRunToEnd(l, c)
			}
			c = e
		case kPadding:
			w.orphan(l, c)
			c++
		default:
			w.note("a cell print never leaves")
			c++
		}
	}
	w.dirtyA, w.dirtyB = 0, 0
}

// erase makes cells [a, b) erased cells of bg.
func (w *writer) erase(a, b int, bg uint32) {
	w.setPen(w.plain(bg & (attrCMMask | attrRGBMask)))
	w.cha(a)
	w.csi(itoa(b-a) + "X")
}

// keepURL is the link the pen keeps across an erase (an erase reads no
// link): the one it has, so that a link is not opened again for nothing.
func (w *writer) keepURL() uint32 {
	switch {
	case w.penURL > 0:
		return uint32(w.penURL)
	case w.penURL == urlDead:
		return deadMark
	}
	return 0
}

// emptyWithPen makes cell c (before the last column) an empty cell with its
// pen: a wide character over c and c+1, then a print at c+1 with the cell's
// pen, which empties c with that pen (print's first step). c+1 then holds a
// placeholder.
func (w *writer) emptyWithPen(l *line, c int) {
	w.x = -1
	w.cha(c)
	w.print(placeholderWide)
	w.x = c + 2
	w.setPen(cellAttr(l, c))
	w.cha(c + 1)
	w.print("x")
	w.x = c + 2
}

// penRunToEnd makes the cells from s to the last column empty cells with
// their pens, right to left. The last: a wide character over the last two,
// then under insert mode a print before it with the cell's pen, which pushes
// the wide character's first half into the last column and empties it
// (BufferLine.insertCells' last step). Each one before: a wide character over
// it and the cell before, then a print at the cell before with its pen, which
// empties the wide character's second half (print's last step). The cell
// before s that this disturbs is drawn again after.
func (w *writer) penRunToEnd(l *line, s int) {
	cols := w.t.cols
	if s == 0 || cols < 3 {
		w.note("a row of empty cells with a pen to its end")
		return
	}
	w.x = -1
	w.cha(cols - 2)
	w.print(placeholderWide)
	w.x = cols
	w.setPen(cellAttr(l, cols-1))
	w.cha(cols - 2)
	w.csi("4h")
	w.print("x")
	w.csi("4l")
	w.x = cols - 1
	for c := cols - 2; c >= s; c-- {
		w.x = -1
		w.cha(c - 1)
		w.print(placeholderWide)
		w.x = c + 1
		w.setPen(cellAttr(l, c))
		w.cha(c - 1)
		w.print("x")
		w.x = c
	}
	// s-1 holds a placeholder; a wide character over s-2 and s-1 lost its
	// first half to the placeholder's print.
	from := s - 1
	if cellKind(l, from) == kPadding && from > 0 && l.getWidth(from-1) == 2 {
		from--
	}
	w.redraw(l, from, s)
}

// redraw draws cells [a, b) of line l again over whatever the row holds there.
func (w *writer) redraw(l *line, a, b int) {
	for c := a; c < b; {
		switch cellKind(l, c) {
		case kContent:
			w.printCell(l, c, true)
			c += max(l.getWidth(c), 1)
		case kErase:
			w.erase(c, c+1, l.bg(c))
			c++
		default:
			w.note("cells with a pen beside a row's end")
			c++
		}
	}
}

// orphan makes cell p a wide character's second half alone (no width, no
// character, its own attributes): a wide character over p-2 and p-1 with the
// cell's pen, then an insert of one cell between its halves, which empties
// the first half in the erase colour and pushes the second half to p. The
// two cells before p must be erased cells of one colour.
func (w *writer) orphan(l *line, p int) {
	if p < 2 || cellKind(l, p-1) != kErase || cellKind(l, p-2) != kErase || !sameColor(l.bg(p-1), l.bg(p-2)) {
		w.note("a wide character's second half alone")
		return
	}
	w.setPen(cellAttr(l, p))
	w.x = -1
	w.cha(p - 2)
	w.print(placeholderWide)
	w.x = p
	w.setPen(w.plain(l.bg(p-1) & (attrCMMask | attrRGBMask)))
	w.cha(p - 1)
	w.csi("@")
}

// ---- The pending wrap ----

// lastCell is the column print fills last on a row: the last, or a wide
// character's first half before it.
func lastCell(l *line, cols int) int {
	if l.getWidth(cols-1) == 0 && !l.hasContent(cols-1) && cols >= 2 && l.getWidth(cols-2) == 2 && l.hasContent(cols-2) {
		return cols - 2
	}
	return cols - 1
}

// pendingWrap leaves the cursor past the last column of the current row,
// which holds line l drawn whole, by printing its last character again. It
// says false where the last cell holds no character.
func (w *writer) pendingWrap(l *line) bool {
	cols := w.t.cols
	c := lastCell(l, cols)
	if cellKind(l, c) != kContent || !printable(l, c, cols) {
		return false
	}
	w.printCell(l, c, true)
	w.x = cols
	return true
}

// fixLast draws the last cell of the row above again, where a placeholder
// went to make the wrap, and comes back.
func (w *writer) fixLast(l *line) {
	t := w.t
	if t.rows < 2 {
		w.note("a wrapped line on a terminal of one row")
		return
	}
	back, row := w.x, w.row
	w.csi("A")
	w.row--
	w.x = -1
	w.fixEnd(l)
	w.csi("B")
	w.row = row
	w.x = -1
	w.cha(max(back, 0))
}

// fixEnd draws the current row's last cell again, which holds line l but
// for a placeholder there.
func (w *writer) fixEnd(l *line) {
	cols := w.t.cols
	c := lastCell(l, cols)
	switch cellKind(l, c) {
	case kErase:
		w.erase(c, cols, l.bg(c))
	case kPen:
		s := c
		for s > 0 && cellKind(l, s-1) == kPen {
			s--
		}
		w.penRunToEnd(l, s)
	case kPadding:
		w.orphan(l, c)
	default:
		w.redraw(l, c, cols)
	}
}

// pastLast moves the cursor, past the last column, k further: a mark of no
// width that joins nothing (after NUL, which ends the join) moves it one on;
// a second would wrap. Further out a wider size left it.
func (w *writer) pastLast(k int) {
	if k > 1 {
		w.note("a cursor further past the last column than one, left by a wider size")
	}
	if k > 0 {
		w.b.WriteByte(0)
		w.print("\u0300")
	}
}

// ---- The normal screen ----

// shown is line i of buffer b as xterm's renderer reads it: the list's slot,
// past the list's end too (a slot a growth into a full list left the screen
// reading). A slot with no line, or one whose line the model let go (xterm
// keeps it in the slot), is drawn as a blank row and named.
func (w *writer) shown(b *buffer, i int) *line {
	if l := b.lines.get(i); l != nil && l != staleLine {
		return l
	}
	w.note(noteNoLine)
	return &line{t: w.t, length: w.t.cols, tail: blankTail}
}

// listNotes says how buffer b's list stands against what shows: lines kept
// below the screen or above the alternate one (which a later growth brings
// into view), or a screen whose last rows read past the list's end.
func (w *writer) listNotes(b *buffer, kept string) {
	n, end := b.lines.length, b.ybase+w.t.rows
	switch {
	case n > end:
		w.note(kept)
	case n < end:
		w.note(noteShortList)
	}
}

func (w *writer) normalBuffer() {
	t := w.t
	b := t.normal
	rows := t.rows
	// What shows is drawn: the lines up to the screen's last row. Lines kept
	// below it are left out (a fresh terminal of the same size shows the
	// same rows; only a growth would bring them into view).
	n := b.ybase + rows
	w.drawn = n
	w.listNotes(b, noteBelow)
	w.x, w.row, w.fill = 0, 0, 0
	offset := 0 // the fresh terminal's index of line i is i+offset
	from := 0
	first := w.shown(b, 0)
	if first.wrapped {
		// The first line continues one the buffer let go: a line is drawn
		// before it for it to continue, which CSI 3 J lets go once it is
		// the only line above the screen.
		offset = 1
		w.setPen(attr{})
		for i := 0; i < t.cols; i++ {
			w.b.WriteByte('x')
		}
		w.x = t.cols
		from = w.wrapInto(nil, first)
	}
	savedLate := false
	for i := 0; i < n && !w.full(); i++ {
		l := w.shown(b, i)
		if offset == 1 && i == rows-1 {
			offset = 0
			savedLate = b.savedY < i && !defaultSaved(b)
		}
		var next *line
		if i+1 < n {
			next = w.shown(b, i+1)
		}
		wraps := next != nil && next.wrapped
		w.drawRow(l, from, wraps)
		w.touchMarks(i)
		if offset == 0 && i == rows-1 && first.wrapped {
			// After the row: a link its cells print marks this line before
			// the line drawn first goes, and its marker with it.
			w.csi("3J")
		}
		if savedLate {
			w.savedLate(b, i)
			savedLate = false
		}
		if offset == 0 && i == b.savedY && !defaultSaved(b) {
			w.saveCursor(b, l)
		}
		switch {
		case wraps:
			from = w.wrapInto(l, next)
		case next != nil:
			w.newline(next)
			from = 0
		}
	}
	if b.savedY >= n && !defaultSaved(b) {
		w.note("a saved cursor below the last line")
	}
}

func defaultSaved(b *buffer) bool {
	return b.savedX == 0 && b.savedY == 0 && b.savedAttr.fg == 0 && b.savedAttr.bg == 0 && b.savedCharset == nil
}

// newline goes to the next line, which does not continue this one: CR LF,
// which at the screen's foot scrolls a new line in, erased in the pen's bg:
// the bg the next line's erased end has.
func (w *writer) newline(next *line) {
	t := w.t
	if w.row == t.rows-1 {
		w.created++
		fill := uint32(0)
		if c := t.cols - 1; cellKind(next, c) == kErase {
			fill = next.bg(c) & (attrCMMask | attrRGBMask)
		}
		w.setPen(w.plain(fill))
		w.fill = fill
	} else {
		w.row++
		w.fill = 0
	}
	w.b.WriteString("\r\n")
	w.x = 0
}

// wrapInto goes from line l, drawn whole on the current row (nil: the line
// drawn before the first, already past its last column), into the next
// line, which continues it: print's autowrap marks the next line wrapped as
// the program's did. It returns the column the next line's drawing goes on
// from.
func (w *writer) wrapInto(l, next *line) int {
	t := w.t
	cols := t.cols
	fix := false
	if l != nil {
		c := lastCell(l, cols)
		k := cellKind(l, c)
		last := cellAttr(l, c)
		if k == kErase {
			// An erased cell is an empty cell with a pen of the erase's
			// colour and nothing else.
			last = attr{bg: l.bg(c) & (attrCMMask | attrRGBMask)}
			k = kPen
		}
		if k == kPen && natural(last) {
			if cellKind(next, 0) == kContent && next.getWidth(0) == 2 && printable(next, 0, cols) && sameLookLink(last, cellAttr(next, 0)) {
				// A wide character that does not fit leaves the last cell
				// empty with its pen, as it did.
				w.cha(cols - 1)
				s, _, _ := cellText(next, 0)
				w.setPen(last)
				w.print(s)
				w.afterWrap()
				w.x = 2
				return 2
			}
			// The same with a placeholder in the last cell's pen; the next
			// row's first two cells are drawn after.
			w.cha(cols - 1)
			w.setPen(last)
			w.print(placeholderWide)
			w.afterWrap()
			w.x = 2
			w.dirtyA, w.dirtyB = 0, 2
			return 0
		}
		if !w.pendingWrap(l) {
			w.cha(cols - 1)
			w.print("x")
			w.x = cols
			fix = true
		}
	}
	from := 0
	a := cellAttr(next, 0)
	// A print marks a link on the line the cursor is on before it wraps: a
	// cell with a link is drawn after the wrap, on its own line.
	if cellKind(next, 0) == kContent && printable(next, 0, cols) && natural(a) && a.ext.urlID == 0 {
		s, wd, _ := cellText(next, 0)
		if wd > 0 {
			w.setPen(a)
			w.print(s)
			w.afterWrap()
			w.x = wd
			from = wd
		}
	}
	if from == 0 {
		w.setPen(w.plain(0))
		w.print("x")
		w.afterWrap()
		w.x = 1
		w.dirtyA, w.dirtyB = 0, 1
	}
	if fix {
		w.fixLast(l)
	}
	return from
}

// afterWrap notes the row a wrap went to: at the screen's foot a new line
// scrolled in, erased in the pen's bg.
func (w *writer) afterWrap() {
	switch {
	case w.row == w.t.rows-1:
		w.fill = w.pen.bg & (attrCMMask | attrRGBMask)
		if !w.inAlt {
			w.created++
		}
	case w.inAlt:
		w.row++
		w.fill = w.altFill[w.row]
	default:
		w.row++
		w.fill = 0
	}
	w.x = 0
}

// saveCursor makes the fresh terminal's saved cursor the buffer's, on the
// current row, which holds line l drawn whole: DECSC with the saved pen and
// character set; past the last column after the line's last character is
// printed again (and marks of no width).
func (w *writer) saveCursor(b *buffer, l *line) {
	cols := w.t.cols
	switch {
	case b.savedX >= cols:
		placeholder := !w.pendingWrap(l)
		if placeholder {
			w.cha(cols - 1)
			w.print("x")
			w.x = cols
		}
		if b.savedX > cols {
			w.pastLast(b.savedX - cols)
		}
		w.save(b)
		if placeholder {
			w.x = -1
			w.fixEnd(l)
		}
		return
	default:
		w.cha(b.savedX)
	}
	w.save(b)
}

// save is DECSC with the buffer's saved colours, flags (the extended bit
// among them) and character set, the cursor where it is.
func (w *writer) save(b *buffer) {
	a := attr{fg: b.savedAttr.fg, bg: b.savedAttr.bg}
	have := w.pen
	if !(sameLook(asCell(attr{fg: have.fg, bg: have.bg}), a) && have.bg&bgHasExtended == a.bg&bgHasExtended) {
		switch {
		case a.bg&bgHasExtended == 0 && a.fg&fgUnderline != 0:
			w.note("a saved underline with no extended attributes")
		case a.bg&bgHasExtended == 0:
			w.setPen(attr{fg: a.fg, bg: a.bg})
		default:
			// The extended bit comes with an underline style (SGR 4 keeps
			// the flag the save holds) or with a link let go at once.
			w.sgr(attr{fg: a.fg, bg: a.bg})
			if w.pen.bg&bgHasExtended == 0 {
				if w.inAlt {
					w.b.WriteString("\x1b]8;;s\x1b\\")
					w.penURL = urlScratch
					w.pen.ext.urlID = deadMark
					w.pen.updateExtended()
				} else {
					w.deadURL()
				}
			}
		}
	}
	if cs := b.savedCharset; cs != nil {
		w.b.WriteString("\x1b(" + string(charsetKey(cs)))
		w.b.WriteString("\x1b7\x1b(B")
		return
	}
	w.b.WriteString("\x1b7")
}

// savedLate writes the saved cursor of a line drawn while the line before
// the first was still kept: its index is right only once that is let go.
func (w *writer) savedLate(b *buffer, _ int) {
	back, row := w.x, w.row
	w.cup(0, b.savedY)
	w.saveCursor(b, w.shown(b, b.savedY))
	// Past the last column the cursor came back to the last one: the way
	// into the next line, or the final cursor, puts it where it goes.
	w.cup(max(min(back, w.t.cols-1), 0), row)
}

// charsetKey is a final byte that designates cs.
func charsetKey(cs *charset) byte {
	for _, k := range []byte("0A4C5RQKYE6ZH7=") {
		if charsets[k] == cs {
			return k
		}
	}
	return 'B'
}

// ---- The normal screen's cursor while the alternate one is up, and the
// alternate screen ----

// toNormalCursor writes the normal screen's region and tab stops, then puts
// the cursor where the normal screen keeps it while the alternate screen is
// up (the alternate screen starts there, and the normal one keeps it).
func (w *writer) toNormalCursor() {
	t := w.t
	b := t.normal
	w.regionAndTabs(b)
	w.cursorTo(b, b.x, b.y)
}

// cursorTo puts the cursor at (x, y) of buffer b's screen; past the last
// column by printing the row's last character again (and further by marks of
// no width that join nothing). It says false where it could not.
func (w *writer) cursorTo(b *buffer, x, y int) bool {
	t := w.t
	if x < t.cols {
		w.cup(x, y)
		return true
	}
	l := w.shown(b, b.ybase+y)
	w.cup(0, y)
	if !w.pendingWrap(l) {
		w.note("the cursor past the last column over a cell emptied since")
		w.cup(t.cols-1, y)
		return false
	}
	if x > t.cols {
		// A mark of no width that joins nothing moves the cursor one on.
		w.pastLast(x - t.cols)
		w.x = x
	}
	return true
}

// altBuffer draws the alternate screen as it shows: row r is the list's line
// at its own base and r, as xterm's renderer reads it, however long the list
// is (a terminal once taller leaves the list room, and a full-screen program
// that scrolls fills it with rows above what shows). The screen is entered
// without saving the cursor, its rows drawn by moving to each, a wrapped row
// reached by autowrap. A fresh terminal of the same size keeps no rows out of
// view: what the list keeps there is named (noteAltKept), and only a later
// growth can show it.
func (w *writer) altBuffer() {
	t := w.t
	a := t.alt
	rows := t.rows
	base := a.ybase
	if base > 0 {
		w.note(noteAltKept)
	}
	w.listNotes(a, noteAltKept)
	row := func(r int) *line { return w.shown(a, base+r) }
	// The alternate screen is made in the pen's bg.
	w.setPen(w.plain(0))
	w.csi("?47h")
	w.inAlt = true
	w.altFill = make([]uint32, rows)
	for r := 0; r < rows; r++ {
		l := row(r)
		for c := t.cols; c < l.length; c++ {
			if l.content(c) != blankContent || l.fg(c) != 0 || l.bg(c) != 0 {
				w.note("cells the alternate screen keeps past its width")
				break
			}
		}
	}
	// shift: the first row continues one above what shows. The rows but the
	// last are drawn a row lower, the first wrapped from a line drawn above
	// it; then the screen scrolls up a row and the last row is drawn.
	shift := row(0).wrapped
	if shift && rows < 2 {
		w.note("a wrapped line on a terminal of one row")
		shift = false
	}
	lower := 0
	from, arrived := 0, false
	if shift {
		lower = 1
		w.cup(0, 0)
		w.setPen(attr{})
		for i := 0; i < t.cols; i++ {
			w.b.WriteByte('x')
		}
		w.x = t.cols
		from, arrived = w.wrapInto(nil, row(0)), true
	}
	for r := 0; r < rows && !w.full(); r++ {
		l := row(r)
		if shift && r == rows-1 {
			w.setPen(w.plain(0))
			w.csi("S")
			w.altMarksUp()
			lower = 0
			w.altFill[rows-1] = 0
			if l.wrapped {
				w.cup(0, rows-2)
				w.x = -1
				from, arrived = w.wrapInto(row(r-1), l), true
			}
		}
		if !arrived {
			w.cup(0, r+lower)
			w.fill = w.altFill[r+lower]
			from = 0
		}
		wraps := false
		var next *line
		if r+1 < rows && !(shift && r+1 == rows-1) {
			next = row(r + 1)
			wraps = next.wrapped
		}
		w.drawRow(l, from, wraps)
		if lower == 0 {
			w.touchMarks(base + r)
		}
		from, arrived = 0, false
		if wraps {
			from, arrived = w.wrapInto(l, next), true
		}
	}
	w.regionAndTabs(a)
	// The saved cursor is a line of the list (xterm restores it to that
	// line's row, the top one for a line above what shows): saved on the row
	// a restore puts it on.
	savedRow := max(a.savedY-base, 0)
	if savedRow >= rows {
		w.note("a saved cursor below the last line")
	} else if !defaultSaved(a) || w.altSavedDirty {
		w.cup(0, savedRow)
		w.saveCursor(a, row(savedRow))
	}
}

// altSavedInactive writes the alternate screen's saved cursor when that
// screen is not up: entered, the cursor saved, left (which clears it and
// keeps the saved cursor). Whatever is printed there to reach the cursor's
// place goes with it.
func (w *writer) altSavedInactive() {
	t := w.t
	a := t.alt
	if defaultSaved(a) && !w.altSavedDirty {
		return
	}
	if a.savedY >= t.rows {
		// Saved while the screen's list held rows above what showed: xterm
		// keeps the row as a line of that list, which leaving the screen
		// cleared.
		w.note(noteAltSavedPast)
		return
	}
	w.setPen(w.plain(0))
	w.csi("?47h")
	w.inAlt = true
	w.altFill = make([]uint32, t.rows)
	if a.savedX >= t.cols {
		w.cup(t.cols-1, a.savedY)
		w.print("x")
		if a.savedX > t.cols {
			w.pastLast(a.savedX - t.cols)
		}
		w.x = a.savedX
	} else {
		w.cup(a.savedX, a.savedY)
	}
	w.save(a)
	w.csi("?47l")
	w.inAlt = false
	w.x = -1
}

// regionAndTabs writes a buffer's scroll region and tab stops (on the active
// screen).
func (w *writer) regionAndTabs(b *buffer) {
	t := w.t
	if b.scrollTop != 0 || b.scrollBottom != t.rows-1 {
		w.csi(itoa(b.scrollTop+1) + ";" + itoa(b.scrollBottom+1) + "r")
		w.x, w.row = 0, 0
	}
	dflt := true
	for c := 0; c < t.cols; c++ {
		if b.tab(c) != (c%tabStopWidth == 0) {
			dflt = false
			break
		}
	}
	if !dflt {
		w.csi("3g")
		for c := 0; c < t.cols; c++ {
			if b.tab(c) {
				w.cha(c)
				w.b.WriteString("\x1bH")
			}
		}
	}
	if b.tab(t.cols) {
		// A stop at the pending wrap: set there, after a row's last
		// character printed again.
		l := w.shown(b, b.ybase)
		w.cup(0, 0)
		if w.pendingWrap(l) {
			w.b.WriteString("\x1bH")
		} else {
			w.cha(t.cols - 1)
			w.b.WriteString("x\x1bH")
			w.x = -1
			w.fixEnd(l)
		}
		w.x = -1
	}
	// Stops past the last column, left by a wider size, change what a later
	// widening sets once the stops before them change.
	for c := t.cols + 1; c < len(b.tabs); c++ {
		if b.tabs[c] {
			w.note(noteTabsPast)
			return
		}
	}
}

// plain is a pen of bg alone (nothing an erase or a new line reads but the
// bg) that keeps the link the fresh pen has, so that none is opened again
// for nothing.
func (w *writer) plain(bg uint32) attr {
	a := attr{bg: bg & (attrCMMask | attrRGBMask), ext: extAttrs{urlID: w.keepURL()}}
	a.updateExtended()
	return a
}
