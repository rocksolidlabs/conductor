package xterm

import "strings"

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
		t.active.tabs[t.active.x] = true
	}
}

func (t *Terminal) eraseAttrData() attr {
	t.eraseAttr.bg &^= attrCMMask | 0xFFFFFF
	t.eraseAttr.bg |= t.curAttr.bg &^ 0xFC000000
	return t.eraseAttr
}

func (t *Terminal) print(data []rune, start, end int) {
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
	for pos := start; pos < end; pos++ {
		code := data[pos]
		if code < 127 && cs != nil {
			if ch, ok := (*cs)[code]; ok {
				code = ch
			}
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
					t.scroll(t.eraseAttrData(), true)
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
		t.scroll(t.eraseAttrData(), false)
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
		t.scroll(t.eraseAttrData(), false)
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
		b.lines.shiftElements(b.ybase+b.y, h, 1)
		b.lines.set(b.ybase+b.y, b.blankLine(t.eraseAttrData(), false))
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
	if l := t.active.lines.get(t.active.ybase + y); l != nil {
		l.fill(nullCellWith(t.eraseAttrData()), protect)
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
			// (not of the screen): kept as it is.
			if l := b.lines.get(j + 1); l != nil {
				l.wrapped = false
			}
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
// more do nothing more.
func repeatCount(n, h int) int { return min(n, max(h, 0)) }

func (t *Terminal) insertLines(p *params) {
	b := t.active
	t.restrictCursor(t.cols - 1)
	if b.y > b.scrollBottom || b.y < b.scrollTop {
		return
	}
	row := b.ybase + b.y
	bottomAbs := t.rows - 1 + b.ybase - (t.rows - 1 - b.scrollBottom) + 1
	for n := repeatCount(p01(p), b.scrollBottom-b.y+1); n > 0; n-- {
		b.lines.splice(bottomAbs-1, 1)
		b.lines.splice(row, 0, b.blankLine(t.eraseAttrData(), false))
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
	for n := repeatCount(p01(p), b.scrollBottom-b.y+1); n > 0; n-- {
		b.lines.splice(row, 1)
		b.lines.splice(j, 0, b.blankLine(t.eraseAttrData(), false))
	}
	b.x = 0
}

func (t *Terminal) scrollUp(p *params) {
	b := t.active
	for n := repeatCount(p01(p), b.scrollBottom-b.scrollTop+1); n > 0; n-- {
		b.lines.splice(b.ybase+b.scrollTop, 1)
		b.lines.splice(b.ybase+b.scrollBottom, 0, b.blankLine(t.eraseAttrData(), false))
	}
}

func (t *Terminal) scrollDown(p *params) {
	b := t.active
	for n := repeatCount(p01(p), b.scrollBottom-b.scrollTop+1); n > 0; n-- {
		b.lines.splice(b.ybase+b.scrollBottom, 1)
		b.lines.splice(b.ybase+b.scrollTop, 0, b.blankLine(attr{}, false))
	}
}

func (t *Terminal) eachRegionLine(fn func(l *line)) {
	b := t.active
	if b.y > b.scrollBottom || b.y < b.scrollTop {
		return
	}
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
	n := p01(p)
	w := int(propWidth(join))
	row := b.lines.get(b.ybase + b.y)
	text := []rune(row.getString(b.x - w))
	// xterm prints the text n times in one call (a count of 2^31-1 throws in
	// the browser). Once the screen and every line kept above it hold only
	// copies, each row of copies leaves the state as the row before did, so
	// the count is cut there to the same count modulo a row (repCount).
	n = t.repCount(n, w)
	data := make([]rune, 0, len(text)*n)
	for i := 0; i < n; i++ {
		data = append(data, text...)
	}
	t.print(data, 0, len(data))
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
		if l := b.lines.get(b.ybase + b.y + off); l != nil {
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
		t.active.tabs[t.active.x] = true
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
			delete(b.tabs, b.x)
		case 3:
			b.tabs = map[int]bool{}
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
func (t *Terminal) oscHandled(id int) bool { return id == 0 || id == 1 || id == 2 || id == 8 }

func (t *Terminal) osc(id int, data string) {
	switch id {
	case 0:
		t.title, t.iconName = data, data
	case 1:
		t.iconName = data
	case 2:
		t.title = data
	case 8:
		t.setHyperlink(data)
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
