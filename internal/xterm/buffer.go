package xterm

// Ported from xterm.js 6.0.0 src/common/buffer/Buffer.ts (a screen and, for
// the normal one, what scrolled off it), src/common/buffer/BufferSet.ts (the
// two screens), src/common/buffer/BufferReflow.ts (the re-wrap) and the
// scroll of src/common/services/BufferService.ts. The options the app leaves
// at xterm's defaults are fixed here: no Windows mode (so re-wrap is on for
// the normal screen), tab stops every 8 columns, the cursor's line re-wrapped
// like any other (reflowCursorLine false), no erase that scrolls.
//
// Lines a step drops are used again for the blank lines the same step makes
// (a scroll, an insert or delete of lines): what xterm makes anew, the port
// makes over, to the same words.

const tabStopWidth = 8

type buffer struct {
	t             *Terminal
	lines         *circular
	ydisp, ybase  int
	y, x          int
	scrollTop     int
	scrollBottom  int
	tabs          []bool
	savedX        int
	savedY        int
	savedAttr     attr
	savedCharset  *charset
	hasScrollback bool
	cols, rows    int

	markers []*marker // sorted by pos
	shift   int       // the lines let go at the top, for markers' positions
}

func newBuffer(t *Terminal, hasScrollback bool) *buffer {
	b := &buffer{t: t, hasScrollback: hasScrollback, cols: t.cols, rows: t.rows}
	b.lines = newCircular(b, b.correctLength(b.rows))
	b.scrollBottom = b.rows - 1
	b.setupTabStops(-1)
	return b
}

func (b *buffer) correctLength(rows int) int {
	if !b.hasScrollback {
		return rows
	}
	return rows + b.t.scrollback
}

func (b *buffer) blankLine(a attr, wrapped bool) *line {
	return b.t.newLine(b.t.cols, nullCellWith(a), wrapped)
}

// remake makes a line a dropped one was into a blank line of the terminal's
// width (getBlankLine), keeping its storage where it is its own.
func (b *buffer) remake(l *line, a attr, wrapped bool) *line {
	if l == nil {
		return b.blankLine(a, wrapped)
	}
	b.t.refund(l.acct + l.mapBytes)
	// The maps go with their charge (emptied, they would keep their storage).
	l.combined, l.ext = nil, nil
	if l.shared {
		l.data, l.shared = nil, false
	} else {
		l.data = l.data[:0]
	}
	l.acct, l.mapBytes = 0, 0
	l.length, l.wrapped = b.t.cols, wrapped
	l.tail, l.mayProt, l.flagged = blankTail, false, false
	l.fillFrom(0, nullCellWith(a))
	return l
}

func (b *buffer) fillViewportRows(a attr) {
	if b.lines.length == 0 {
		for i := b.rows; i > 0; i-- {
			b.lines.push(b.blankLine(a, false))
		}
	}
}

func (b *buffer) clear() {
	b.ydisp, b.ybase, b.y, b.x = 0, 0, 0, 0
	b.lines = newCircular(b, b.correctLength(b.rows))
	b.t.dirty = true
	b.scrollTop, b.scrollBottom = 0, b.rows-1
	b.setupTabStops(-1)
}

// scroll is BufferService.scroll: a new line at the bottom of the scroll
// region; with the region's top at the screen's top, the top line goes into
// what scrolled away (the normal screen's history; the alternate screen keeps
// none).
func (b *buffer) scroll(erase attr, wrapped bool) {
	t := b.t
	top := b.ybase + b.scrollTop
	bottom := b.ybase + b.scrollBottom
	if b.scrollTop != 0 {
		height := bottom - top + 1
		dropped := b.lines.get(top)
		if height-1 > 0 {
			if top+1 < 0 || top+1 >= b.lines.length {
				t.fault()
			}
			t.spend(height*costSlot + costLine)
			for i := 0; i < height-1; i++ {
				b.lines.arr[b.lines.idx(top+i)] = b.lines.arr[b.lines.idx(top+1+i)]
			}
		}
		if height-1 <= 0 {
			// Nothing moved: the line at the bottom is replaced.
			dropped = b.lines.get(bottom)
		}
		b.lines.arr[b.lines.idx(bottom)] = b.remake(dropped, erase, wrapped)
		b.ydisp = b.ybase
		return
	}
	full := b.lines.isFull()
	if bottom != b.lines.length-1 {
		b.lines.splice(bottom+1, 0, b.blankLine(erase, wrapped))
		if !full {
			b.ybase++
		}
		b.ydisp = b.ybase
		return
	}
	var nl *line
	var spare []uint32
	if full {
		nl = b.lines.recycle()
		t.refund(nl.acct + nl.mapBytes)
		nl.acct, nl.mapBytes = 0, 0
		if !nl.shared {
			spare = nl.data
		}
	} else {
		nl = &line{t: t}
		b.lines.push(nl)
		b.ybase++
	}
	b.ydisp = b.ybase
	var leaving *line
	if b.ybase > 0 {
		leaving = b.lines.get(b.ybase - 1)
		spare = leaving.compactInto(spare)
	}
	// The recycled line's maps went with their charge, given back above.
	nl.combined, nl.ext = nil, nil
	if nl.shared {
		nl.data, nl.shared = nil, false
	}
	nl.data = spare[:0]
	nl.length, nl.wrapped, nl.tail, nl.mayProt = t.cols, wrapped, blankTail, false
	nl.fillFrom(0, nullCellWith(erase))
	if leaving != nil {
		n := leaving.historyBytes()
		ok := t.charge(n)
		switch {
		case ok && b.ybase > 0 && b.lines.get(b.ybase-1) == leaving:
			leaving.acct = n
		case ok:
			// Making room let the line itself go.
			t.refund(n)
		default:
			// Not even this line fits: it goes too (the oldest now).
			b.evictOldest()
		}
	}
}

// rotateDown is n times: the line at end-1 deleted, a blank line inserted at
// start (insertLines, scrollDown), with xterm's marker events for each.
func (b *buffer) rotateDown(start, end, n int, fill attr) {
	c := b.lines
	if n <= 0 || start >= end {
		return
	}
	n = min(n, end-start)
	b.t.spend((end - start + n) * costSlot)
	dropped := make([]*line, n)
	for i := 0; i < n; i++ {
		dropped[i] = c.get(end - n + i)
	}
	for i := end - 1; i >= start+n; i-- {
		c.arr[c.idx(i)] = c.arr[c.idx(i-n)]
	}
	for i := 0; i < n; i++ {
		c.arr[c.idx(start+i)] = b.remake(dropped[i], fill, false)
	}
	if len(b.markers) > 0 {
		for i := 0; i < n; i++ {
			b.deleted(end-1, 1)
			b.inserted(start, 1)
		}
	}
}

// rotateUp is n times: the line at start deleted, a blank line inserted at
// last (deleteLines, scrollUp).
func (b *buffer) rotateUp(start, last, n int, fill attr) {
	c := b.lines
	if n <= 0 || start > last {
		return
	}
	n = min(n, last-start+1)
	b.t.spend((last - start + 1 + n) * costSlot)
	dropped := make([]*line, n)
	for i := 0; i < n; i++ {
		dropped[i] = c.get(start + i)
	}
	for i := start; i <= last-n; i++ {
		c.arr[c.idx(i)] = c.arr[c.idx(i+n)]
	}
	for i := 0; i < n; i++ {
		c.arr[c.idx(last-n+1+i)] = b.remake(dropped[i], fill, false)
	}
	if len(b.markers) > 0 {
		for i := 0; i < n; i++ {
			b.deleted(start, 1)
			b.inserted(last, 1)
		}
	}
}

func (b *buffer) resize(newCols, newRows int) {
	t := b.t
	null := nullCellWith(attr{})
	newMax := b.correctLength(newRows)
	if newMax > b.lines.maxLength {
		b.lines.setMaxLength(newMax)
	}
	if b.lines.length > 0 {
		if b.cols < newCols {
			t.spend(b.lines.length * costLine)
			for i := 0; i < b.lines.length; i++ {
				b.lines.get(i).resize(newCols, null)
			}
		}
		addToY := 0
		if b.rows < newRows {
			for y := b.rows; y < newRows; y++ {
				if b.lines.length < newRows+b.ybase {
					if b.ybase > 0 && b.lines.length <= b.ybase+b.y+addToY+1 {
						b.ybase--
						addToY++
						if b.ydisp > 0 {
							b.ydisp--
						}
					} else {
						b.lines.push(t.newLine(newCols, null, false))
					}
				}
			}
		} else {
			for y := b.rows; y > newRows; y-- {
				if b.lines.length > newRows+b.ybase {
					if b.lines.length > b.ybase+b.y+1 {
						b.lines.pop()
					} else {
						b.ybase++
						b.ydisp++
					}
				}
			}
		}
		if newMax < b.lines.maxLength {
			if trim := b.lines.length - newMax; trim > 0 {
				b.lines.trimStart(trim)
				b.ybase = max(b.ybase-trim, 0)
				b.ydisp = max(b.ydisp-trim, 0)
				b.savedY = max(b.savedY-trim, 0)
			}
			b.lines.setMaxLength(newMax)
		}
		b.x = min(b.x, newCols-1)
		b.y = min(b.y, newRows-1)
		if addToY != 0 {
			b.y += addToY
		}
		b.savedX = min(b.savedX, newCols-1)
		b.scrollTop = 0
	}
	b.scrollBottom = newRows - 1
	if b.hasScrollback {
		b.reflow(newCols, newRows)
		if b.cols > newCols {
			for i := 0; i < b.lines.length; i++ {
				b.lines.get(i).resize(newCols, null)
			}
		}
	}
	b.cols, b.rows = newCols, newRows
	t.dirty = true
}

func (b *buffer) reflow(newCols, newRows int) {
	if b.cols == newCols {
		return
	}
	if newCols > b.cols {
		b.reflowLarger(newCols, newRows)
	} else {
		b.reflowSmaller(newCols, newRows)
	}
}

func (b *buffer) reflowLarger(newCols, newRows int) {
	toRemove := reflowLargerGetLinesToRemove(b.lines, b.cols, newCols, b.ybase+b.y, nullCellWith(attr{}))
	if len(toRemove) > 0 {
		layout, removed := b.reflowLargerCreateNewLayout(toRemove)
		reflowLargerApplyNewLayout(b.lines, layout)
		b.reflowLargerAdjustViewport(newCols, newRows, removed)
	}
}

func (b *buffer) reflowLargerAdjustViewport(newCols, newRows, removed int) {
	null := nullCellWith(attr{})
	for n := removed; n > 0; n-- {
		if b.ybase == 0 {
			if b.y > 0 {
				b.y--
			}
			if b.lines.length < newRows {
				b.lines.push(b.t.newLine(newCols, null, false))
			}
		} else {
			if b.ydisp == b.ybase {
				b.ydisp--
			}
			b.ybase--
		}
	}
	b.savedY = max(b.savedY-removed, 0)
}

type insertion struct {
	start    int
	newLines []*line
}

func (b *buffer) reflowSmaller(newCols, newRows int) {
	b.t.spend(b.lines.length * costLine)
	null := nullCellWith(attr{})
	var toInsert []insertion
	countToInsert := 0
	for y := b.lines.length - 1; y >= 0; y-- {
		next := b.lines.get(y)
		if next == nil || !next.wrapped && next.getTrimmedLength() <= newCols {
			continue
		}
		// The wrapped line's rows are found first (the walk is counted with
		// the lines above), and collected once, counted before.
		end := y
		for next.wrapped && y > 0 {
			y--
			next = b.lines.get(y)
		}
		if abs := b.ybase + b.y; abs >= y && abs <= end {
			continue
		}
		b.t.spend((end - y + 1) * costSlot)
		wrapped := make([]*line, end-y+1)
		for i := range wrapped {
			wrapped[i] = b.lines.get(y + i)
		}
		lastLen := wrapped[len(wrapped)-1].getTrimmedLength()
		destLens := reflowSmallerGetNewLineLengths(wrapped, b.cols, newCols)
		linesToAdd := len(destLens) - len(wrapped)
		var trimmed int
		if b.ybase == 0 && b.y != b.lines.length-1 {
			trimmed = max(0, b.y-b.lines.maxLength+linesToAdd)
		} else {
			trimmed = max(0, b.lines.length-b.lines.maxLength+linesToAdd)
		}
		var newLines []*line
		for i := 0; i < linesToAdd; i++ {
			newLines = append(newLines, b.blankLine(attr{}, true))
		}
		if len(newLines) > 0 {
			toInsert = append(toInsert, insertion{start: y + len(wrapped) + countToInsert, newLines: newLines})
			countToInsert += len(newLines)
		}
		wrapped = append(wrapped, newLines...)
		// A length past either end is JS's undefined: -1 here, which no
		// comparison below takes for 0.
		destIdx := len(destLens) - 1
		destCol := lengthAt(destLens, destIdx)
		if destCol == 0 {
			destIdx--
			destCol = lengthAt(destLens, destIdx)
		}
		srcIdx := len(wrapped) - linesToAdd - 1
		srcCol := lastLen
		for srcIdx >= 0 {
			n := min(srcCol, destCol)
			if destIdx < 0 || destIdx >= len(wrapped) {
				break
			}
			wrapped[destIdx].copyCellsFrom(wrapped[srcIdx], srcCol-n, destCol-n, n, true)
			destCol -= n
			if destCol == 0 {
				destIdx--
				destCol = lengthAt(destLens, destIdx)
			}
			srcCol -= n
			if srcCol == 0 {
				srcIdx--
				srcCol = getWrappedLineTrimmedLength(wrapped, max(srcIdx, 0), b.cols)
			}
		}
		for i := range wrapped {
			if i < len(destLens) && destLens[i] < newCols {
				wrapped[i].setCell(destLens[i], null)
			}
		}
		for adj := linesToAdd - trimmed; adj > 0; adj-- {
			if b.ybase == 0 {
				if b.y < newRows-1 {
					b.y++
					b.lines.pop()
				} else {
					b.ybase++
					b.ydisp++
				}
			} else if b.ybase < min(b.lines.maxLength, b.lines.length+countToInsert)-newRows {
				if b.ybase == b.ydisp {
					b.ydisp++
				}
				b.ybase++
			}
		}
		b.savedY = min(b.savedY+linesToAdd, b.ybase+newRows-1)
	}
	if len(toInsert) > 0 {
		type ev struct{ index, amount int }
		var events []ev
		orig := make([]*line, b.lines.length)
		for i := range orig {
			orig[i] = b.lines.get(i)
		}
		origLen := b.lines.length
		origIdx := origLen - 1
		nextIdx := 0
		b.lines.setLength(min(b.lines.maxLength, b.lines.length+countToInsert))
		inserted := 0
		for i := min(b.lines.maxLength-1, origLen+countToInsert-1); i >= 0; i-- {
			if nextIdx < len(toInsert) && toInsert[nextIdx].start > origIdx+inserted {
				nl := toInsert[nextIdx].newLines
				for k := len(nl) - 1; k >= 0; k-- {
					b.lines.set(i, nl[k])
					i--
				}
				i++
				events = append(events, ev{origIdx + 1, len(nl)})
				inserted += len(nl)
				nextIdx++
			} else {
				b.lines.set(i, orig[origIdx])
				origIdx--
			}
		}
		emitted := 0
		for i := len(events) - 1; i >= 0; i-- {
			b.inserted(events[i].index+emitted, events[i].amount)
			emitted += events[i].amount
		}
		if trim := max(0, origLen+countToInsert-b.lines.maxLength); trim > 0 {
			b.trimmed(trim)
		}
	}
}

func lengthAt(l []int, i int) int {
	if i < 0 || i >= len(l) {
		return -1
	}
	return l[i]
}

// tab reads a tab stop (xterm's object: a column with none reads undefined).
func (b *buffer) tab(i int) bool { return i >= 0 && i < len(b.tabs) && b.tabs[i] }

func (b *buffer) setTab(i int, on bool) {
	if i < 0 {
		return
	}
	if i >= len(b.tabs) {
		if !on {
			return
		}
		b.tabs = append(b.tabs, make([]bool, i+1-len(b.tabs))...)
	}
	b.tabs[i] = on
}

func (b *buffer) setupTabStops(i int) {
	if i >= 0 {
		if !b.tab(i) {
			i = b.prevStop(i)
		}
	} else {
		b.tabs = b.tabs[:0]
		i = 0
	}
	b.t.spend((1 + b.cols/tabStopWidth) * costTab)
	for ; i < b.cols; i += tabStopWidth {
		b.setTab(i, true)
	}
}

func (b *buffer) prevStop(x int) int {
	for {
		x--
		b.t.spend(costTab)
		if b.tab(x) || x <= 0 {
			break
		}
	}
	if x >= b.cols {
		return b.cols - 1
	}
	return max(x, 0)
}

func (b *buffer) nextStop(x int) int {
	for {
		x++
		b.t.spend(costTab)
		if b.tab(x) || x >= b.cols {
			break
		}
	}
	if x >= b.cols {
		return b.cols - 1
	}
	return max(x, 0)
}

// Ported from xterm.js 6.0.0 src/common/buffer/BufferReflow.ts.

func reflowLargerGetLinesToRemove(lines *circular, oldCols, newCols, absY int, null cell) []int {
	lines.b.t.spend(lines.length * costLine)
	var toRemove []int
	for y := 0; y < lines.length-1; y++ {
		i := y + 1
		next := lines.get(i)
		if !next.wrapped {
			continue
		}
		wrapped := []*line{lines.get(y)}
		for i < lines.length && next.wrapped {
			wrapped = append(wrapped, next)
			i++
			next = lines.get(i)
			if next == nil {
				break
			}
		}
		if absY >= y && absY < i {
			y += len(wrapped) - 1
			continue
		}
		destIdx := 0
		destCol := getWrappedLineTrimmedLength(wrapped, destIdx, oldCols)
		srcIdx := 1
		srcCol := 0
		for srcIdx < len(wrapped) {
			srcTrimmed := getWrappedLineTrimmedLength(wrapped, srcIdx, oldCols)
			n := min(srcTrimmed-srcCol, newCols-destCol)
			wrapped[destIdx].copyCellsFrom(wrapped[srcIdx], srcCol, destCol, n, false)
			destCol += n
			if destCol == newCols {
				destIdx++
				destCol = 0
			}
			srcCol += n
			if srcCol == srcTrimmed {
				srcIdx++
				srcCol = 0
			}
			if destCol == 0 && destIdx != 0 {
				if wrapped[destIdx-1].getWidth(newCols-1) == 2 {
					wrapped[destIdx].copyCellsFrom(wrapped[destIdx-1], newCols-1, destCol, 1, false)
					destCol++
					wrapped[destIdx-1].setCell(newCols-1, null)
				}
			}
		}
		wrapped[destIdx].replaceCells(destCol, newCols, null, false)
		remove := 0
		for k := len(wrapped) - 1; k > 0; k-- {
			if k > destIdx || wrapped[k].getTrimmedLength() == 0 {
				remove++
			} else {
				break
			}
		}
		if remove > 0 {
			toRemove = append(toRemove, y+len(wrapped)-remove, remove)
		}
		y += len(wrapped) - 1
	}
	return toRemove
}

// reflowLargerCreateNewLayout tells the markers of each deletion, as
// xterm's does.
func (b *buffer) reflowLargerCreateNewLayout(toRemove []int) ([]int, int) {
	lines := b.lines
	var layout []int
	next := 0
	nextStart := toRemove[next]
	removed := 0
	for i := 0; i < lines.length; i++ {
		if nextStart == i {
			next++
			n := toRemove[next]
			b.deleted(i-removed, n)
			i += n - 1
			removed += n
			next++
			if next < len(toRemove) {
				nextStart = toRemove[next]
			} else {
				nextStart = -1
			}
		} else {
			layout = append(layout, i)
		}
	}
	return layout, removed
}

func reflowLargerApplyNewLayout(lines *circular, layout []int) {
	lines.b.t.spend(len(layout) * costSlot)
	nl := make([]*line, len(layout))
	for i, k := range layout {
		nl[i] = lines.get(k)
	}
	for i, l := range nl {
		lines.set(i, l)
	}
	lines.setLength(len(layout))
}

func reflowSmallerGetNewLineLengths(wrapped []*line, oldCols, newCols int) []int {
	var out []int
	needed := 0
	for i := range wrapped {
		needed += getWrappedLineTrimmedLength(wrapped, i, oldCols)
	}
	srcCol, srcLine, avail := 0, 0, 0
	for avail < needed {
		if needed-avail < newCols {
			out = append(out, needed-avail)
			break
		}
		srcCol += newCols
		if old := getWrappedLineTrimmedLength(wrapped, srcLine, oldCols); srcCol > old {
			srcCol -= old
			srcLine++
		}
		endsWide := srcLine < len(wrapped) && wrapped[srcLine].getWidth(srcCol-1) == 2
		if endsWide {
			srcCol--
		}
		n := newCols
		if endsWide {
			n = newCols - 1
		}
		out = append(out, n)
		avail += n
	}
	return out
}

func getWrappedLineTrimmedLength(lines []*line, i, cols int) int {
	if i == len(lines)-1 {
		return lines[i].getTrimmedLength()
	}
	endsInNull := !lines[i].hasContent(cols-1) && lines[i].getWidth(cols-1) == 1
	nextWide := lines[i+1].getWidth(0) == 2
	if endsInNull && nextWide {
		return cols - 1
	}
	return cols
}
