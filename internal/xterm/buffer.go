package xterm

// Ported from xterm.js 6.0.0 src/common/buffer/Buffer.ts (a screen and, for
// the normal one, what scrolled off it), src/common/buffer/BufferSet.ts (the
// two screens) and the scroll of src/common/services/BufferService.ts. The
// options the app leaves at xterm's defaults are fixed here: no Windows mode
// (so re-wrap is on for the normal screen), tab stops every 8 columns, the
// cursor's line re-wrapped like any other (reflowCursorLine false).

const tabStopWidth = 8

type buffer struct {
	t             *Terminal
	lines         *circular
	ydisp, ybase  int
	y, x          int
	scrollTop     int
	scrollBottom  int
	tabs          map[int]bool
	savedX        int
	savedY        int
	savedAttr     attr
	savedCharset  *charset
	hasScrollback bool
	cols, rows    int
}

func newBuffer(t *Terminal, hasScrollback bool) *buffer {
	b := &buffer{t: t, hasScrollback: hasScrollback, cols: t.cols, rows: t.rows}
	b.lines = newCircular(b.correctLength(b.rows))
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
	return newLine(b.t.cols, nullCellWith(a), wrapped)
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
	b.lines = newCircular(b.correctLength(b.rows))
	b.scrollTop, b.scrollBottom = 0, b.rows-1
	b.setupTabStops(-1)
}

func (b *buffer) resize(newCols, newRows int) {
	null := nullCellWith(attr{})
	newMax := b.correctLength(newRows)
	if newMax > b.lines.maxLength {
		b.lines.setMaxLength(newMax)
	}
	if b.lines.length > 0 {
		if b.cols < newCols {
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
						b.lines.push(newLine(newCols, null, false))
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
		layout, removed := reflowLargerCreateNewLayout(b.lines, toRemove)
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
				b.lines.push(newLine(newCols, null, false))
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
	null := nullCellWith(attr{})
	var toInsert []insertion
	countToInsert := 0
	for y := b.lines.length - 1; y >= 0; y-- {
		next := b.lines.get(y)
		if next == nil || !next.wrapped && next.getTrimmedLength() <= newCols {
			continue
		}
		wrapped := []*line{next}
		for next.wrapped && y > 0 {
			y--
			next = b.lines.get(y)
			wrapped = append([]*line{next}, wrapped...)
		}
		if abs := b.ybase + b.y; abs >= y && abs < y+len(wrapped) {
			continue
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
				inserted += len(nl)
				nextIdx++
			} else {
				b.lines.set(i, orig[origIdx])
				origIdx--
			}
		}
	}
}

func lengthAt(l []int, i int) int {
	if i < 0 || i >= len(l) {
		return -1
	}
	return l[i]
}

func (b *buffer) setupTabStops(i int) {
	if i >= 0 {
		if !b.tabs[i] {
			i = b.prevStop(i)
		}
	} else {
		b.tabs = map[int]bool{}
		i = 0
	}
	for ; i < b.cols; i += tabStopWidth {
		b.tabs[i] = true
	}
}

func (b *buffer) prevStop(x int) int {
	for {
		x--
		if b.tabs[x] || x <= 0 {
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
		if b.tabs[x] || x >= b.cols {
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

func reflowLargerCreateNewLayout(lines *circular, toRemove []int) ([]int, int) {
	var layout []int
	next := 0
	nextStart := toRemove[next]
	removed := 0
	for i := 0; i < lines.length; i++ {
		if nextStart == i {
			next++
			n := toRemove[next]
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
	nl := make([]*line, len(layout))
	for i, k := range layout {
		nl[i] = lines.get(k)
	}
	for i, l := range nl {
		lines.set(i, l)
	}
	lines.length = len(layout)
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
