package xterm

import (
	"slices"
	"strings"
)

// Ported from xterm.js 6.0.0 src/common/InputHandler.ts: what each control,
// escape and control sequence does to the buffers and modes. What only
// answers the program (DA, DSR, DECRQM, DECRQSS, window reports) or only
// rings a bell is left out: the viewers' terminals answer. Counts a hostile
// program can make huge are cut where a larger count gives the same state
// (repeatCount).

func (t *Terminal) execute(code rune) {
	switch code {
	case 0x07: // BEL
	case 0x0a, 0x0b, 0x0c:
		t.lineFeed()
	case 0x0d:
		t.active.x = 0
	case 0x08:
		t.backspace()
	case 0x09:
		t.tab()
	case 0x0e:
		t.setgLevel(1)
	case 0x0f:
		t.setgLevel(0)
	case 0x84: // IND
		t.index()
	case 0x85: // NEL
		t.active.x = 0
		t.index()
	case 0x88: // HTS
		t.active.setTab(t.active.x, true)
	}
}

func (t *Terminal) eraseAttrData() attr {
	t.eraseAttr.bg &^= attrCMMask | 0xFFFFFF
	t.eraseAttr.bg |= t.curAttr.bg &^ 0xFC000000
	return t.eraseAttr
}

func (t *Terminal) print(data []rune, start, end int) {
	t.spend((end - start) * costRune)
	b := t.active
	cs := t.charset
	cols := t.cols
	wrap := t.dec.wraparound
	cur := t.curAttr
	row := b.lines.get(b.ybase + b.y)
	if b.x != 0 && end-start > 0 && row.getWidth(b.x-1) == 2 {
		row.setCellFromCodepoint(b.x-1, 0, 1, cur)
	}
	join := t.parser.precedingJoinState
	hasExt := cur.bg&bgHasExtended != 0
	for pos := start; pos < end; pos++ {
		code := data[pos]
		if code >= 0x20 && code < 0x7f && cs == nil && b.x < cols && (!t.insertMode || row.plainRange(0, row.length) && !hasExt) {
			// A run of ASCII that fits the row: each a cell of width 1 that
			// joins nothing, written as setCellFromCodepoint writes it.
			if t.curAttr.ext.urlID != 0 {
				t.addLineToLink(t.curAttr.ext.urlID, b.ybase+b.y)
			}
			run := pos
			for run < end && run-pos < cols-b.x && data[run] >= 0x20 && data[run] < 0x7f {
				run++
			}
			if t.insertMode {
				// Each print under insert mode inserts a cell first: on a
				// line of words alone, one insert of the run's length moves
				// the same cells the same way.
				row.insertCells(b.x, run-pos, nullCellWith(cur))
			}
			if need := (b.x + run - pos) * cellSize; len(row.data) < need || row.shared {
				// Cells up to the cursor read as they did; those the run
				// writes need no tail first.
				row.grow(b.x)
				if cap(row.data) < need {
					row.grow(row.length)
				}
				if len(row.data) < need {
					row.data = row.data[:need]
				}
			}
			if cur.bg&bgProtected != 0 {
				row.mayProt = true
			}
			row.selValid = false
			d := row.data
			for ; pos < end && b.x < cols; pos++ {
				code = data[pos]
				if code < 0x20 || code >= 0x7f {
					break
				}
				if hasExt {
					row.setExt(b.x, cur.ext)
				}
				s := b.x * cellSize
				d[s], d[s+1], d[s+2] = uint32(code)|1<<contentWidthShift, cur.fg, cur.bg
				b.x++
			}
			join = 1 << 1
			pos--
			continue
		}
		if code < 127 && cs != nil {
			if ch, ok := (*cs)[code]; ok {
				code = ch
			}
		}
		if t.curAttr.ext.urlID != 0 {
			t.addLineToLink(t.curAttr.ext.urlID, b.ybase+b.y)
		}
		info := charProperties(code, join)
		w := int(propWidth(info))
		joins := propJoins(info)
		old := 0
		if joins {
			old = int(propWidth(join))
		}
		join = info
		if b.x+w-old > cols {
			if wrap {
				oldRow := row
				oldCol := b.x - old
				b.x = old
				b.y++
				if b.y == b.scrollBottom+1 {
					b.y--
					b.scroll(t.eraseAttrData(), true)
				} else {
					if b.y >= t.rows {
						b.y = t.rows - 1
					}
					b.lines.get(b.ybase + b.y).wrapped = true
				}
				row = b.lines.get(b.ybase + b.y)
				if old > 0 {
					row.copyCellsFrom(oldRow, oldCol, 0, old, false)
				}
				for ; oldCol < cols; oldCol++ {
					oldRow.setCellFromCodepoint(oldCol, 0, 1, cur)
				}
			} else {
				b.x = cols - 1
				if w == 2 {
					continue
				}
			}
		}
		if joins && b.x != 0 {
			offset := 2
			if row.getWidth(b.x-1) != 0 {
				offset = 1
			}
			row.addCodepointToCell(b.x-offset, uint32(code), w)
			for d := w - old; d > 0; d-- {
				row.setCellFromCodepoint(b.x, 0, 0, cur)
				b.x++
			}
			continue
		}
		if t.insertMode {
			row.insertCells(b.x, w-old, nullCellWith(cur))
			if row.getWidth(cols-1) == 2 {
				row.setCellFromCodepoint(cols-1, 0, 1, cur)
			}
		}
		row.setCellFromCodepoint(b.x, uint32(code), w, cur)
		b.x++
		if w > 0 {
			for w--; w > 0; w-- {
				row.setCellFromCodepoint(b.x, 0, 0, cur)
				b.x++
			}
		}
	}
	t.parser.precedingJoinState = join
	if b.x < cols && end-start > 0 && row.getWidth(b.x) == 0 && !row.hasContent(b.x) {
		row.setCellFromCodepoint(b.x, 0, 1, cur)
	}
}

func (t *Terminal) lineFeed() {
	b := t.active
	if t.convertEol {
		b.x = 0
	}
	b.y++
	if b.y == b.scrollBottom+1 {
		b.y--
		b.scroll(t.eraseAttrData(), false)
	} else if b.y >= t.rows {
		b.y = t.rows - 1
	} else {
		b.lines.get(b.ybase + b.y).wrapped = false
	}
	if b.x >= t.cols {
		b.x--
	}
}

func (t *Terminal) backspace() {
	b := t.active
	if !t.dec.reverseWraparound {
		t.restrictCursor(t.cols - 1)
		if b.x > 0 {
			b.x--
		}
		return
	}
	t.restrictCursor(t.cols)
	if b.x > 0 {
		b.x--
	} else if b.x == 0 && b.y > b.scrollTop && b.y <= b.scrollBottom {
		if l := b.lines.get(b.ybase + b.y); l != nil && l.wrapped {
			l.wrapped = false
			b.y--
			b.x = t.cols - 1
			pl := b.lines.get(b.ybase + b.y)
			if pl.hasWidth(b.x) && !pl.hasContent(b.x) {
				b.x--
			}
		}
	}
	t.restrictCursor(t.cols - 1)
}

func (t *Terminal) tab() {
	b := t.active
	if b.x >= t.cols {
		return
	}
	b.x = b.nextStop(b.x)
}

func (t *Terminal) restrictCursor(maxCol int) {
	b := t.active
	b.x = min(maxCol, max(0, b.x))
	if t.dec.origin {
		b.y = min(b.scrollBottom, max(b.scrollTop, b.y))
	} else {
		b.y = min(t.rows-1, max(0, b.y))
	}
}

func (t *Terminal) setCursor(x, y int) {
	b := t.active
	if t.dec.origin {
		b.x, b.y = x, b.scrollTop+y
	} else {
		b.x, b.y = x, y
	}
	t.restrictCursor(t.cols - 1)
}

func (t *Terminal) moveCursor(dx, dy int) {
	t.restrictCursor(t.cols - 1)
	t.setCursor(t.active.x+dx, t.active.y+dy)
}

// p0 is params.params[0] || 1, a count of 1 or more, as an int.
func p01(p *params) int {
	if v := p.at(0); v != 0 {
		return int(v)
	}
	return 1
}

func (t *Terminal) index() {
	b := t.active
	t.restrictCursor(t.cols - 1)
	b.y++
	if b.y == b.scrollBottom+1 {
		b.y--
		b.scroll(t.eraseAttrData(), false)
	} else if b.y >= t.rows {
		b.y = t.rows - 1
	}
	t.restrictCursor(t.cols - 1)
}

func (t *Terminal) reverseIndex() {
	b := t.active
	t.restrictCursor(t.cols - 1)
	if b.y == b.scrollTop {
		h := b.scrollBottom - b.scrollTop
		dropped := b.lines.get(b.ybase + b.y + h)
		if h <= 0 {
			dropped = b.lines.get(b.ybase + b.y)
		}
		b.lines.shiftElements(b.ybase+b.y, h, 1)
		b.lines.set(b.ybase+b.y, b.remake(dropped, t.eraseAttrData(), false))
	} else {
		b.y--
		t.restrictCursor(t.cols - 1)
	}
}

func (t *Terminal) eraseInBufferLine(y, start, end int, clearWrap, protect bool) {
	l := t.active.lines.get(t.active.ybase + y)
	l.replaceCells(start, end, nullCellWith(t.eraseAttrData()), protect)
	if clearWrap {
		l.wrapped = false
	}
}

func (t *Terminal) resetBufferLine(y int, protect bool) {
	b := t.active
	if l := b.lines.get(b.ybase + y); l != nil {
		l.fill(nullCellWith(t.eraseAttrData()), protect)
		b.clearMarkers(b.ybase + y)
		l.wrapped = false
	}
}

func (t *Terminal) eraseInDisplay(p *params, protect bool) {
	b := t.active
	t.restrictCursor(t.cols)
	switch p.at(0) {
	case 0:
		j := b.y
		t.eraseInBufferLine(j, b.x, t.cols, b.x == 0, protect)
		for j++; j < t.rows; j++ {
			t.resetBufferLine(j, protect)
		}
	case 1:
		j := b.y
		t.eraseInBufferLine(j, 0, b.x+1, true, protect)
		if b.x+1 >= t.cols {
			// xterm clears the wrap of the line j+1 of the whole buffer
			// (not of the screen), and throws where there is none.
			l := b.lines.get(j + 1)
			if l == nil {
				t.fault()
			}
			if l.wrapped && b == t.normal && j+1 < b.ybase {
				t.historyChanged()
			}
			l.wrapped = false
		}
		for j--; j >= 0; j-- {
			t.resetBufferLine(j, protect)
		}
	case 2:
		for j := t.rows - 1; j >= 0; j-- {
			t.resetBufferLine(j, protect)
		}
	case 3:
		if n := b.lines.length - t.rows; n > 0 {
			if b == t.normal {
				t.historyChanged()
			}
			b.lines.trimStart(n)
			b.ybase = max(b.ybase-n, 0)
			b.ydisp = max(b.ydisp-n, 0)
		}
	}
}

func (t *Terminal) eraseInLine(p *params, protect bool) {
	b := t.active
	t.restrictCursor(t.cols)
	switch p.at(0) {
	case 0:
		t.eraseInBufferLine(b.y, b.x, t.cols, b.x == 0, protect)
	case 1:
		t.eraseInBufferLine(b.y, 0, b.x+1, false, protect)
	case 2:
		t.eraseInBufferLine(b.y, 0, t.cols, true, protect)
	}
}

// repeatCount cuts a count of lines inserted, deleted or scrolled in a
// region of h rows: past h, every line of the region is a new one, and
// more do nothing more. Where the list does not end at the screen's foot (a
// resize can leave one), xterm's splices reach past its end and are run as
// they are; elsewhere the lines move by block (rotateUp, rotateDown).
func repeatCount(n, h int) int { return min(n, max(h, 0)) }

func (t *Terminal) insertLines(p *params) {
	b := t.active
	t.restrictCursor(t.cols - 1)
	if b.y > b.scrollBottom || b.y < b.scrollTop {
		return
	}
	row := b.ybase + b.y
	bottomAbs := t.rows - 1 + b.ybase - (t.rows - 1 - b.scrollBottom) + 1
	n := repeatCount(p01(p), b.scrollBottom-b.y+1)
	if b.ybase+t.rows != b.lines.length {
		for ; n > 0; n-- {
			b.lines.splice(bottomAbs-1, 1)
			b.lines.splice(row, 0, b.blankLine(t.eraseAttrData(), false))
		}
	} else {
		b.rotateDown(row, bottomAbs, n, t.eraseAttrData())
	}
	b.x = 0
}

func (t *Terminal) deleteLines(p *params) {
	b := t.active
	t.restrictCursor(t.cols - 1)
	if b.y > b.scrollBottom || b.y < b.scrollTop {
		return
	}
	row := b.ybase + b.y
	j := t.rows - 1 + b.ybase - (t.rows - 1 - b.scrollBottom)
	n := repeatCount(p01(p), b.scrollBottom-b.y+1)
	if b.ybase+t.rows != b.lines.length {
		for ; n > 0; n-- {
			b.lines.splice(row, 1)
			b.lines.splice(j, 0, b.blankLine(t.eraseAttrData(), false))
		}
	} else {
		b.rotateUp(row, j, n, t.eraseAttrData())
	}
	b.x = 0
}

func (t *Terminal) scrollUp(p *params) {
	b := t.active
	n := repeatCount(p01(p), b.scrollBottom-b.scrollTop+1)
	if b.ybase+t.rows != b.lines.length {
		for ; n > 0; n-- {
			b.lines.splice(b.ybase+b.scrollTop, 1)
			b.lines.splice(b.ybase+b.scrollBottom, 0, b.blankLine(t.eraseAttrData(), false))
		}
		return
	}
	b.rotateUp(b.ybase+b.scrollTop, b.ybase+b.scrollBottom, n, t.eraseAttrData())
}

func (t *Terminal) scrollDown(p *params) {
	b := t.active
	n := repeatCount(p01(p), b.scrollBottom-b.scrollTop+1)
	if b.ybase+t.rows != b.lines.length {
		for ; n > 0; n-- {
			b.lines.splice(b.ybase+b.scrollBottom, 1)
			b.lines.splice(b.ybase+b.scrollTop, 0, b.blankLine(attr{}, false))
		}
		return
	}
	b.rotateDown(b.ybase+b.scrollTop, b.ybase+b.scrollBottom+1, n, attr{})
}

func (t *Terminal) eachRegionLine(fn func(l *line)) {
	b := t.active
	if b.y > b.scrollBottom || b.y < b.scrollTop {
		return
	}
	t.spend((b.scrollBottom - b.scrollTop + 1) * costSlot)
	for y := b.scrollTop; y <= b.scrollBottom; y++ {
		l := b.lines.get(b.ybase + y)
		fn(l)
		l.wrapped = false
	}
}

func (t *Terminal) repeatPrecedingCharacter(p *params) {
	join := t.parser.precedingJoinState
	if join == 0 {
		return
	}
	b := t.active
	w := int(propWidth(join))
	text := []rune(b.lines.get(b.ybase + b.y).getString(b.x - w))
	if len(text) == 0 {
		return
	}
	// The copies advance by what the text prints as. A narrowing can leave
	// the cell before the cursor other than the character the join holds
	// (that one wrapped onto the next row), so the counts below go by the
	// text's own width, never by the join's.
	w = 0
	for _, r := range text {
		w += max(wcwidth(r), 0)
	}
	n := p01(p)
	if n*len(text) >= 1<<28 {
		// xterm makes the whole repeat in one array first: a gigabyte or
		// more, which the page cannot hold, or holds after minutes.
		t.overBound("repeat")
	}
	perRow := max(1, t.cols/max(w, 1))
	if !t.dec.wraparound {
		// Without autowrap every copy past the row lands on the last
		// column: past a row and the marks a cell can hold, the same. The
		// copies go in one print, as xterm's: a print begins by clearing a
		// wide character before the cursor, which a copy left there would
		// meet in a second call and not in one.
		n = min(n, perRow+maxCombined+8)
		buf := make([]rune, 0, n*len(text))
		for i := 0; i < n; i++ {
			buf = append(buf, text...)
		}
		t.print(buf, 0, len(buf))
		return
	}
	buf := t.repBuf[:0]
	for len(buf) < (perRow+2)*len(text) {
		buf = append(buf, text...)
	}
	t.repBuf = buf
	printN := func(k int) {
		for k > 0 {
			m := min(k, perRow+2)
			t.print(buf, 0, m*len(text))
			k -= m
		}
	}
	// Up to the end of the row the cursor is on, copy by copy. A copy that
	// leaves the cursor where it was (characters of no width, joined to the
	// cell before it) is followed by copies that do the same: a cell holds
	// at most maxCombined code points, and past them a copy changes nothing.
	for n > 0 && t.active.x+w <= t.cols {
		x, y := t.active.x, t.active.ybase+t.active.y
		t.print(buf, 0, len(text))
		n--
		if t.active.x == x && t.active.ybase+t.active.y == y {
			n = min(n, maxCombined+8)
		}
	}
	if n < 2*perRow || !t.dec.wraparound || t.active.x+w <= t.cols {
		printN(t.repCount(n, w))
		return
	}
	// One whole row, printed: every cell of it is written, so each later
	// row is the same row (the template), shared rather than written.
	printN(perRow)
	n -= perRow
	b = t.active
	row := b.lines.get(b.ybase + b.y)
	if b.x != perRow*w || !row.wrapped {
		printN(t.repCount(n, w))
		return
	}
	tpl := t.templateOf(row, b.x)
	t.repeatRows(tpl, n/perRow, perRow, perRow*len(text))
	printN(n % perRow)
}

// templateOf is a row a repeat printed whole as every later row will be: its
// words, the cells after end padded as the next row's wrap pads them, and
// the entries its cells read (what print wrote), none of the line's stale
// ones. It is no line of the buffer and charges nothing.
func (t *Terminal) templateOf(row *line, end int) *line {
	// The screen's columns alone: a line a scroll makes is that long, and
	// print writes no cell past them on a longer one.
	tpl := &line{t: t, length: t.cols, wrapped: true, tail: blankTail, mayProt: row.mayProt, flagged: row.flagged}
	tpl.data = make([]uint32, 0, t.cols*cellSize)
	cur := t.curAttr
	for i := 0; i < t.cols; i++ {
		c, fg, bg := row.words(i)
		if i >= end && i < t.cols {
			c, fg, bg = blankContent, cur.fg, cur.bg
		}
		tpl.data = append(tpl.data, c, fg, bg)
		if c&contentIsCombined != 0 {
			if tpl.combined == nil {
				tpl.combined = map[int]string{}
			}
			tpl.combined[i] = row.combined[i]
		}
		if bg&bgHasExtended != 0 {
			if tpl.ext == nil {
				tpl.ext = map[int]extAttrs{}
			}
			if i >= end {
				tpl.ext[i] = cur.ext
			} else {
				tpl.ext[i] = row.ext[i]
			}
		}
	}
	return tpl
}

// repeatRows is k more rows of a repeat, each the template: the wrap print
// makes into the next row, then the row written whole (what print makes of
// it, the cells shared rather than written). The rows are made in bulk for
// each way a wrap goes: down onto lines that are there, into the history (the
// region the whole screen), inside a region, or onto the last row below one;
// past enough rows to make every line the terminal keeps one of them, more
// change nothing but the markers' trims, which are counted. A link's markers
// are put where print puts them: each row's first copy marks the line before
// the wrap, its others the row's own line.
func (t *Terminal) repeatRows(tpl *line, k, perRow, rowRunes int) {
	if k <= 0 {
		return
	}
	// No line is let go for the budget while rows are moved by index: the
	// write's settle does it after.
	held := t.holdEvict
	t.holdEvict = true
	defer func() { t.holdEvict = held; t.dirty = true }()
	b := t.active
	link := t.curAttr.ext.urlID
	cur := t.curAttr
	if b.ybase+t.rows != b.lines.length {
		// A list that does not end at the screen's foot (a resize can leave
		// one): print reads and writes past its end there; print it.
		b.x = tpl.dataEnd(t.cols)
		t.repeatRowsSlow(k, rowRunes)
		return
	}
	mark := func(abs int) {
		if link != 0 && abs >= 0 && abs < b.lines.length {
			t.addLineToLink(link, abs)
		}
	}
	// The first wrap: its copy marks the line the cursor is on, and pads
	// that row's cells after its copies.
	mark(b.ybase + b.y)
	oldRow := b.lines.get(b.ybase + b.y)
	for c := b.x; c < t.cols; c++ {
		oldRow.setCellFromCodepoint(c, 0, 1, cur)
	}
	end := tpl.dataEnd(t.cols)
	limit := b.scrollBottom
	if b.y > b.scrollBottom {
		limit = t.rows - 1
	}
	for moving := min(k, limit-b.y); moving > 0; moving-- {
		l := b.lines.get(b.ybase + b.y + 1)
		if t.insertMode && (len(l.combined) > 0 || len(l.ext) > 0) {
			b.x = end
			t.repeatRowsSlow(k, rowRunes)
			return
		}
		mark(b.ybase + b.y)
		b.y++
		l.wrapped = true
		l.shareFrom(tpl)
		if perRow >= 2 {
			mark(b.ybase + b.y)
		}
		k--
	}
	b.x = end
	if k == 0 {
		return
	}
	switch {
	case b.y != b.scrollBottom:
		// Below the region, on the last row: each row writes it again.
		l := b.lines.get(b.ybase + b.y)
		if t.insertMode && (len(l.combined) > 0 || len(l.ext) > 0) {
			t.repeatRowsSlow(k, rowRunes)
			return
		}
		mark(b.ybase + b.y)
		l.wrapped = true
		l.shareFrom(tpl)
	case b.scrollTop == 0 && b.scrollBottom == t.rows-1 && b.ybase+t.rows == b.lines.length:
		t.repeatIntoHistory(tpl, k, perRow, mark)
	case b.scrollTop != 0:
		// Inside a region: its lines move up (no marker is told) and the
		// rows come in at its bottom.
		mark(b.ybase + b.y)
		top, bottom := b.ybase+b.scrollTop, b.ybase+b.scrollBottom
		s := min(k, bottom-top+1)
		t.spend((bottom - top + 1 + s) * costSlot)
		dropped := make([]*line, s)
		for i := range dropped {
			dropped[i] = b.lines.get(top + i)
		}
		c := b.lines
		for i := top; i <= bottom-s; i++ {
			c.arr[c.idx(i)] = c.arr[c.idx(i+s)]
		}
		for i, l := range dropped {
			l = b.remake(l, t.eraseAttrData(), true)
			l.shareFrom(tpl)
			c.arr[c.idx(bottom-s+1+i)] = l
		}
	default:
		t.repeatRowsSlow(k, rowRunes)
	}
	b.x = end
}

// repeatIntoHistory is k rows of a repeat at the bottom of the whole screen:
// each scrolls a new line in (pushed while the list has room, then the
// oldest let go), which is a row of the template.
func (t *Terminal) repeatIntoHistory(tpl *line, k, perRow int, mark func(int)) {
	b := t.active
	c := b.lines
	L := c.maxLength
	if e := t.lt.byNum[t.curAttr.ext.urlID]; e != nil && (L > 1 || perRow > 1) {
		e.hold++
		defer func() {
			e.hold--
			if len(e.markers) == 0 && e.hold == 0 {
				t.lt.drop(e)
			}
		}()
	}
	mark(b.ybase + b.y)
	s := min(k, L+1)
	pushes := min(s, L-c.length)
	trims := s - pushes
	t.spend((pushes + min(trims, L)) * costRow)
	tplBytes := mapsBytes(tpl.combined, tpl.ext)
	tpl.shared = true
	slab := make([]line, pushes)
	for i := range slab {
		l := &slab[i]
		l.t = t
		l.becomeRow(tpl, tplBytes)
		c.push(l)
	}
	b.ybase += pushes
	if trims > 0 {
		n := min(trims, L)
		dropped := make([]*line, n)
		for i := range dropped {
			dropped[i] = c.get(i)
		}
		c.start = (c.start + trims) % L
		for i, l := range dropped {
			if l == nil || l == staleLine {
				l = &line{t: t}
			}
			l.becomeRow(tpl, tplBytes)
			c.arr[c.idx(L-n+i)] = l
		}
		b.trimmed(trims)
	}
	b.ydisp = b.ybase
	t.dirty = true
	// The rows' lines that are still there: the last min(s, L).
	first := c.length - min(s, c.length)
	if perRow == 1 {
		first--
	}
	last := c.length
	if perRow == 1 {
		last--
	}
	t.markRange(first, last, mark)
}

// markRange marks lines [first, last) for the pen's link, each line that no
// marker of the link is on (addLineToLink's test, on every marker of it), at
// once: one pass over the link's markers and one merge into the buffer's.
func (t *Terminal) markRange(first, last int, mark func(int)) {
	num := t.curAttr.ext.urlID
	e := t.lt.byNum[num]
	if e == nil {
		return
	}
	b := t.active
	first = max(first, 0)
	t.spend((1 + max(last-first, 0)) * costMarker)
	if last-first < 2 {
		for i := first; i < last; i++ {
			mark(i)
		}
		return
	}
	marked := t.markSeen[:0]
	for i := first; i < last; i++ {
		marked = append(marked, false)
	}
	for _, m := range e.markers {
		if y := m.line(); y >= first && y < last {
			marked[y-first] = true
		}
	}
	t.markSeen = marked
	t.spend(len(e.markers) * costMarker)
	lines := t.markLines[:0]
	for i := first; i < last; i++ {
		if !marked[i-first] {
			lines = append(lines, i)
		}
	}
	t.markLines = lines
	k := len(lines)
	if k == 0 {
		return
	}
	if t.lt.markers+k > maxMarkers || !t.chargeNoEvict(k*markerBytes) {
		t.overBound("links")
		return
	}
	slab := make([]marker, k)
	add := make([]*marker, k)
	for i, y := range lines {
		slab[i] = marker{pos: y + b.shift, buf: b, entry: e}
		add[i] = &slab[i]
	}
	// The merge, the clear of its scratch, and the entry's markers sorted.
	t.spend((2*len(b.markers) + k + 2*(len(e.markers)+k)) * costMarker)
	merged := t.markMerge[:0]
	i, j := 0, 0
	for i < len(b.markers) || j < k {
		if j == k || i < len(b.markers) && b.markers[i].pos <= add[j].pos {
			merged = append(merged, b.markers[i])
			i++
		} else {
			merged = append(merged, add[j])
			j++
		}
	}
	t.markMerge, b.markers = b.markers, merged
	clear(t.markMerge[:cap(t.markMerge)])
	e.markers = append(e.markers, add...)
	slices.SortStableFunc(e.markers, func(x, y *marker) int {
		if x.buf != y.buf {
			return 0
		}
		return x.pos - y.pos
	})
	e.sorted = true
	for n, m := range e.markers {
		if m.buf != b || n > 0 && e.markers[n-1].pos > m.pos {
			e.sorted = false
			break
		}
	}
	t.lt.markers += k
	t.lt.epoch++
}

// repeatRowsSlow prints k rows of a repeat one by one (the cursor waits past
// its row's copies), at most enough to make every line kept one of them.
func (t *Terminal) repeatRowsSlow(k, rowRunes int) {
	k = min(k, t.rows+t.active.lines.maxLength+1)
	for ; k > 0; k-- {
		t.print(t.repBuf, 0, rowRunes)
	}
}

// dataEnd is where a repeat's row leaves the cursor: after its copies.
func (l *line) dataEnd(cols int) int {
	for i := min(cols, l.length) - 1; i >= 0; i-- {
		if c := l.content(i); c&contentHasContent != 0 {
			return i + int(c>>contentWidthShift)
		}
	}
	return 0
}

// repCount cuts REP's count n of a cell w columns wide to one that leaves the
// same state: past enough rows to fill every line the terminal keeps, a
// further row of copies changes nothing but where the cursor is in the row.
func (t *Terminal) repCount(n, w int) int {
	perRow := max(1, t.cols/max(w, 1))
	bound := (t.rows + t.scrollback + 2) * perRow
	if n <= bound {
		return n
	}
	return bound + (n-bound)%perRow
}

func (t *Terminal) setMode(p *params, on bool) {
	for i := 0; i < p.length; i++ {
		switch p.params[i] {
		case 4:
			t.insertMode = on
		case 20:
			t.convertEol = on
		}
	}
}

func (t *Terminal) setModePrivate(p *params, on bool) {
	for i := 0; i < p.length; i++ {
		switch v := p.params[i]; v {
		case 1:
			t.dec.applicationCursorKeys = on
		case 2:
			if on {
				for g := 0; g < 4; g++ {
					t.setgCharset(g, nil)
				}
			}
		case 6:
			t.dec.origin = on
			t.setCursor(0, 0)
		case 7:
			t.dec.wraparound = on
		case 12:
			t.cursorBlinkOpt = triOf(on)
		case 45:
			t.dec.reverseWraparound = on
		case 66:
			t.dec.applicationKeypad = on
		case 9:
			t.mouseProtocol = pick(on, mouseX10, mouseNone)
		case 1000:
			t.mouseProtocol = pick(on, mouseVT200, mouseNone)
		case 1002:
			t.mouseProtocol = pick(on, mouseDrag, mouseNone)
		case 1003:
			t.mouseProtocol = pick(on, mouseAny, mouseNone)
		case 1004:
			t.dec.sendFocus = on
		case 1006:
			t.mouseEncoding = pick(on, encSGR, encDefault)
		case 1016:
			t.mouseEncoding = pick(on, encSGRPixels, encDefault)
		case 25:
			t.cursorHidden = !on
		case 1048:
			if on {
				t.saveCursor()
			} else {
				t.restoreCursor()
			}
		case 1049, 47, 1047:
			if on {
				if v == 1049 {
					t.saveCursor()
				}
				t.activateAlt(t.eraseAttrData())
			} else {
				t.activateNormal()
				if v == 1049 {
					t.restoreCursor()
				}
			}
		case 2004:
			t.dec.bracketedPaste = on
		case 2026:
			t.dec.synchronizedOutput = on
		}
	}
}

func pick(on bool, a, b int) int {
	if on {
		return a
	}
	return b
}

func (t *Terminal) saveCursor() {
	b := t.active
	b.savedX = b.x
	b.savedY = b.ybase + b.y
	b.savedAttr.fg, b.savedAttr.bg = t.curAttr.fg, t.curAttr.bg
	b.savedCharset = t.charset
}

func (t *Terminal) restoreCursor() {
	b := t.active
	b.x = b.savedX
	b.y = max(b.savedY-b.ybase, 0)
	t.curAttr.fg, t.curAttr.bg = b.savedAttr.fg, b.savedAttr.bg
	// xterm sets the charset from a field that does not exist (undefined),
	// then from the saved one when there is one.
	t.charset = nil
	if b.savedCharset != nil {
		t.charset = b.savedCharset
	}
	t.restrictCursor(t.cols - 1)
}

func (t *Terminal) softReset() {
	b := t.active
	t.cursorHidden = false
	b.scrollTop, b.scrollBottom = 0, t.rows-1
	t.curAttr = attr{}
	t.insertMode = false
	t.dec = defaultDecModes()
	t.charset, t.gcharsets, t.glevel = nil, [4]*charset{}, 0
	b.savedX = 0
	b.savedY = b.ybase
	b.savedAttr.fg, b.savedAttr.bg = t.curAttr.fg, t.curAttr.bg
	b.savedCharset = t.charset
	t.dec.origin = false
}

func (t *Terminal) setCursorStyle(p *params) {
	v := int32(1)
	if p.length != 0 {
		v = p.params[0]
	}
	if v == 0 {
		t.dec.cursorStyle, t.dec.cursorBlink = shapeNone, 0
		return
	}
	switch v {
	case 1, 2:
		t.dec.cursorStyle = shapeBlock
	case 3, 4:
		t.dec.cursorStyle = shapeUnderline
	case 5, 6:
		t.dec.cursorStyle = shapeBar
	}
	t.dec.cursorBlink = triOf(v%2 == 1)
}

func (t *Terminal) setScrollRegion(p *params) {
	top := p01(p)
	bottom := t.rows
	if p.length >= 2 {
		if v := int(p.params[1]); v <= t.rows && v != 0 {
			bottom = v
		}
	}
	if bottom > top {
		t.active.scrollTop = top - 1
		t.active.scrollBottom = bottom - 1
		t.setCursor(0, 0)
	}
}

func (t *Terminal) screenAlignmentPattern() {
	c := cell{content: 1<<contentWidthShift | 'E', fg: t.curAttr.fg, bg: t.curAttr.bg}
	t.setCursor(0, 0)
	b := t.active
	for off := 0; off < t.rows; off++ {
		if i := b.ybase + b.y + off; i >= b.lines.length && b == t.normal {
			// Past the list's end the circular list reads its oldest
			// lines again: xterm fills history there.
			t.historyChanged()
		}
		// A slot whose line the list let go holds no line of the buffer:
		// xterm fills the old one there, which no read shows again (a line
		// put in that slot is a new one).
		if l := b.lines.get(b.ybase + b.y + off); l != nil && l != staleLine {
			l.fill(c, false)
			l.wrapped = false
		}
	}
	t.setCursor(0, 0)
}

// glevels is InputHandler.ts's GLEVEL.
var glevels = map[byte]int{'(': 0, ')': 1, '*': 2, '+': 3, '-': 1, '.': 2}

func (t *Terminal) selectDefaultCharset() {
	t.setgLevel(0)
	t.setgCharset(0, nil)
}

func (t *Terminal) escDispatch(ident uint32) {
	switch ident {
	case '7':
		t.saveCursor()
	case '8':
		t.restoreCursor()
	case 'D':
		t.index()
	case 'E':
		t.active.x = 0
		t.index()
	case 'H':
		t.active.setTab(t.active.x, true)
	case 'M':
		t.reverseIndex()
	case '=':
		t.dec.applicationKeypad = true
	case '>':
		t.dec.applicationKeypad = false
	case 'c':
		t.fullReset()
	case 'n':
		t.setgLevel(2)
	case 'o', '|':
		t.setgLevel(3)
	case '}':
		t.setgLevel(2)
	case '~':
		t.setgLevel(1)
	case '%'<<8 | '@', '%'<<8 | 'G':
		t.selectDefaultCharset()
	case '#'<<8 | '8':
		t.screenAlignmentPattern()
	default:
		inter, final := byte(ident>>8), byte(ident)
		if ident>>16 == 0 && strings.IndexByte("()*+-./", inter) >= 0 && inter != 0 {
			if _, known := charsets[final]; known || isCharsetFlag(final) {
				if inter == '/' {
					return
				}
				t.setgCharset(glevels[inter], charsets[final])
			}
		}
	}
}

// isCharsetFlag says xterm registered a handler for ESC ( and the like with
// this final: one for every key of CHARSETS.
func isCharsetFlag(f byte) bool { _, ok := charsets[f]; return ok }

func (t *Terminal) csiDispatch(ident uint32, p *params) {
	b := t.active
	switch ident {
	case '@':
		t.restrictCursor(t.cols - 1)
		if l := b.lines.get(b.ybase + b.y); l != nil {
			l.insertCells(b.x, p01(p), nullCellWith(t.eraseAttrData()))
		}
	case ' '<<8 | '@':
		n := p01(p)
		t.eachRegionLine(func(l *line) { l.deleteCells(0, n, nullCellWith(t.eraseAttrData())) })
	case 'A', 'F':
		d := p01(p)
		if diff := b.y - b.scrollTop; diff >= 0 {
			t.moveCursor(0, -min(diff, d))
		} else {
			t.moveCursor(0, -d)
		}
		if ident == 'F' {
			b.x = 0
		}
	case ' '<<8 | 'A':
		n := p01(p)
		t.eachRegionLine(func(l *line) { l.insertCells(0, n, nullCellWith(t.eraseAttrData())) })
	case 'B', 'E':
		d := p01(p)
		if diff := b.scrollBottom - b.y; diff >= 0 {
			t.moveCursor(0, min(diff, d))
		} else {
			t.moveCursor(0, d)
		}
		if ident == 'E' {
			b.x = 0
		}
	case 'C', 'a':
		t.moveCursor(p01(p), 0)
	case 'D':
		t.moveCursor(-p01(p), 0)
	case 'G', '`':
		t.setCursor(p01(p)-1, b.y)
	case 'H', 'f':
		x := 0
		if p.length >= 2 {
			x = max(int(p.params[1]), 1) - 1
			if p.params[1] == 0 {
				x = 0
			}
		}
		t.setCursor(x, p01(p)-1)
	case 'I':
		if b.x < t.cols {
			for n := min(p01(p), t.cols); n > 0; n-- {
				b.x = b.nextStop(b.x)
			}
		}
	case 'J':
		t.eraseInDisplay(p, false)
	case '?'<<8 | 'J':
		t.eraseInDisplay(p, true)
	case 'K':
		t.eraseInLine(p, false)
	case '?'<<8 | 'K':
		t.eraseInLine(p, true)
	case 'L':
		t.insertLines(p)
	case 'M':
		t.deleteLines(p)
	case 'P':
		t.restrictCursor(t.cols - 1)
		if l := b.lines.get(b.ybase + b.y); l != nil {
			l.deleteCells(b.x, p01(p), nullCellWith(t.eraseAttrData()))
		}
	case 'S':
		t.scrollUp(p)
	case 'T':
		t.scrollDown(p)
	case 'X':
		t.restrictCursor(t.cols - 1)
		if l := b.lines.get(b.ybase + b.y); l != nil {
			l.replaceCells(b.x, b.x+p01(p), nullCellWith(t.eraseAttrData()), false)
		}
	case 'Z':
		if b.x < t.cols {
			for n := min(p01(p), t.cols); n > 0; n-- {
				b.x = b.prevStop(b.x)
			}
		}
	case 'b':
		t.repeatPrecedingCharacter(p)
	case 'd':
		t.setCursor(b.x, p01(p)-1)
	case 'e':
		t.moveCursor(0, p01(p))
	case 'g':
		switch p.at(0) {
		case 0:
			b.setTab(b.x, false)
		case 3:
			b.tabs = b.tabs[:0]
		}
	case 'h':
		t.setMode(p, true)
	case 'l':
		t.setMode(p, false)
	case '?'<<8 | 'h':
		t.setModePrivate(p, true)
	case '?'<<8 | 'l':
		t.setModePrivate(p, false)
	case 'm':
		t.charAttributes(p)
	case '!'<<8 | 'p':
		t.softReset()
	case ' '<<8 | 'q':
		t.setCursorStyle(p)
	case 'r':
		t.setScrollRegion(p)
	case 's':
		t.saveCursor()
	case 'u':
		t.restoreCursor()
	case '\''<<8 | '}':
		n := p01(p)
		t.eachRegionLine(func(l *line) { l.insertCells(b.x, n, nullCellWith(t.eraseAttrData())) })
	case '\''<<8 | '~':
		n := p01(p)
		t.eachRegionLine(func(l *line) { l.deleteCells(b.x, n, nullCellWith(t.eraseAttrData())) })
	case '"'<<8 | 'q':
		switch p.at(0) {
		case 1:
			t.curAttr.bg |= bgProtected
		case 2, 0:
			t.curAttr.bg &^= bgProtected
		}
	}
}

// oscHandled says xterm has a handler for the OSC whose text the model keeps.
func (t *Terminal) oscHandled(id int) bool {
	switch id {
	case 0, 1, 2, 4, 8, 10, 11, 12, 104, 110, 111, 112:
		return true
	}
	return false
}

func (t *Terminal) osc(id int, data string) {
	switch id {
	case 0:
		t.setTitle(data)
		t.setIconName(data)
	case 1:
		t.setIconName(data)
	case 2:
		t.setTitle(data)
	case 8:
		t.setHyperlink(data)
	default:
		t.oscColor(id, data)
	}
}

func (t *Terminal) setHyperlink(data string) {
	i := strings.IndexByte(data, ';')
	if i < 0 {
		return
	}
	id := strings.TrimSpace(data[:i])
	uri := data[i+1:]
	if uri != "" {
		if t.curAttr.ext.urlID != 0 {
			t.finishHyperlink()
		}
		var l link
		has := false
		for _, part := range strings.Split(id, ":") {
			if strings.HasPrefix(part, "id=") {
				l.id = part[3:]
				has = l.id != ""
				break
			}
		}
		l.uri = uri
		t.curAttr.ext.urlID = t.registerLink(l, has)
		t.curAttr.updateExtended()
		return
	}
	if strings.TrimSpace(id) != "" {
		return
	}
	t.finishHyperlink()
}

func (t *Terminal) finishHyperlink() {
	t.curAttr.ext.urlID = 0
	t.curAttr.updateExtended()
}
