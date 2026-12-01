package xterm

import "slices"

// Ported from xterm.js 6.0.0 src/common/buffer/BufferLine.ts. A line's cells
// are 3 words each; combined characters and extended attributes are kept by
// index beside them, as xterm keeps them (stale entries included: xterm
// leaves them, and its copy of combined characters takes every index at or
// after the source column, which the port keeps).

const cellSize = 3

type line struct {
	data     []uint32
	combined map[int]string
	ext      map[int]extAttrs
	length   int
	wrapped  bool
}

func newLine(cols int, fill cell, wrapped bool) *line {
	l := &line{data: make([]uint32, cols*cellSize), length: cols, wrapped: wrapped}
	for i := 0; i < cols; i++ {
		l.setCell(i, fill)
	}
	return l
}

func (l *line) content(i int) uint32 { return l.data[i*cellSize] }
func (l *line) fg(i int) uint32      { return l.data[i*cellSize+1] }
func (l *line) bg(i int) uint32      { return l.data[i*cellSize+2] }

func (l *line) getWidth(i int) int {
	if i < 0 || i >= len(l.data)/cellSize {
		// JS reads undefined >> 22 as 0.
		return 0
	}
	return int(l.data[i*cellSize] >> contentWidthShift)
}

func (l *line) hasWidth(i int) bool { return l.data[i*cellSize]&contentWidthMask != 0 }

func (l *line) hasContent(i int) bool {
	if i < 0 || i >= len(l.data)/cellSize {
		return false
	}
	return l.data[i*cellSize]&contentHasContent != 0
}

func (l *line) isProtected(i int) bool { return l.data[i*cellSize+2]&bgProtected != 0 }

// getString is the cell's characters ("" for none).
func (l *line) getString(i int) string {
	if i < 0 || i >= len(l.data)/cellSize {
		return ""
	}
	c := l.data[i*cellSize]
	if c&contentIsCombined != 0 {
		return l.combined[i]
	}
	if cp := c & contentCodepointMask; cp != 0 {
		return string(rune(cp))
	}
	return ""
}

func (l *line) loadCell(i int) cell {
	s := i * cellSize
	c := cell{content: l.data[s], fg: l.data[s+1], bg: l.data[s+2]}
	if c.content&contentIsCombined != 0 {
		c.combined = l.combined[i]
	}
	if c.bg&bgHasExtended != 0 {
		c.ext = l.ext[i]
	}
	return c
}

func (l *line) setCell(i int, c cell) {
	if c.content&contentIsCombined != 0 {
		if l.combined == nil {
			l.combined = map[int]string{}
		}
		l.combined[i] = c.combined
	}
	if c.bg&bgHasExtended != 0 {
		if l.ext == nil {
			l.ext = map[int]extAttrs{}
		}
		l.ext[i] = c.ext
	}
	l.put(i, c.content, c.fg, c.bg)
}

// put writes a cell's words; past the line's end it writes nothing, as a
// typed array does.
func (l *line) put(i int, content, fg, bg uint32) {
	if i < 0 || (i+1)*cellSize > len(l.data) {
		return
	}
	s := i * cellSize
	l.data[s], l.data[s+1], l.data[s+2] = content, fg, bg
}

func (l *line) setCellFromCodepoint(i int, cp uint32, width int, a attr) {
	if a.bg&bgHasExtended != 0 {
		if l.ext == nil {
			l.ext = map[int]extAttrs{}
		}
		l.ext[i] = a.ext
	}
	l.put(i, cp|uint32(width)<<contentWidthShift, a.fg, a.bg)
}

func (l *line) addCodepointToCell(i int, cp uint32, width int) {
	s := i * cellSize
	content := l.data[s]
	if content&contentIsCombined != 0 {
		l.combined[i] += string(rune(cp))
	} else if content&contentCodepointMask != 0 {
		if l.combined == nil {
			l.combined = map[int]string{}
		}
		l.combined[i] = string(rune(content&contentCodepointMask)) + string(rune(cp))
		content &^= contentCodepointMask
		content |= contentIsCombined
	} else {
		content = cp | 1<<contentWidthShift
	}
	if width != 0 {
		content &^= contentWidthMask
		content |= uint32(width) << contentWidthShift
	}
	l.data[s] = content
}

func (l *line) insertCells(pos, n int, fill cell) {
	pos %= l.length
	if pos != 0 && l.getWidth(pos-1) == 2 {
		l.setCellFromCodepoint(pos-1, 0, 1, attr{fg: fill.fg, bg: fill.bg, ext: fill.ext})
	}
	if n < l.length-pos {
		for i := l.length - pos - n - 1; i >= 0; i-- {
			l.setCell(pos+n+i, l.loadCell(pos+i))
		}
		for i := 0; i < n; i++ {
			l.setCell(pos+i, fill)
		}
	} else {
		for i := pos; i < l.length; i++ {
			l.setCell(i, fill)
		}
	}
	if l.getWidth(l.length-1) == 2 {
		l.setCellFromCodepoint(l.length-1, 0, 1, attr{fg: fill.fg, bg: fill.bg, ext: fill.ext})
	}
}

func (l *line) deleteCells(pos, n int, fill cell) {
	pos %= l.length
	if n < l.length-pos {
		for i := 0; i < l.length-pos-n; i++ {
			l.setCell(pos+i, l.loadCell(pos+n+i))
		}
		for i := l.length - n; i < l.length; i++ {
			l.setCell(i, fill)
		}
	} else {
		for i := pos; i < l.length; i++ {
			l.setCell(i, fill)
		}
	}
	if pos != 0 && l.getWidth(pos-1) == 2 {
		l.setCellFromCodepoint(pos-1, 0, 1, attr{fg: fill.fg, bg: fill.bg, ext: fill.ext})
	}
	if l.getWidth(pos) == 0 && !l.hasContent(pos) {
		l.setCellFromCodepoint(pos, 0, 1, attr{fg: fill.fg, bg: fill.bg, ext: fill.ext})
	}
}

func (l *line) replaceCells(start, end int, fill cell, respectProtect bool) {
	fa := attr{fg: fill.fg, bg: fill.bg, ext: fill.ext}
	if respectProtect {
		if start != 0 && l.getWidth(start-1) == 2 && !l.isProtected(start-1) {
			l.setCellFromCodepoint(start-1, 0, 1, fa)
		}
		if end < l.length && l.getWidth(end-1) == 2 && !l.isProtected(end) {
			l.setCellFromCodepoint(end, 0, 1, fa)
		}
		for ; start < end && start < l.length; start++ {
			if !l.isProtected(start) {
				l.setCell(start, fill)
			}
		}
		return
	}
	if start != 0 && l.getWidth(start-1) == 2 {
		l.setCellFromCodepoint(start-1, 0, 1, fa)
	}
	if end < l.length && l.getWidth(end-1) == 2 {
		l.setCellFromCodepoint(end, 0, 1, fa)
	}
	for ; start < end && start < l.length; start++ {
		l.setCell(start, fill)
	}
}

func (l *line) resize(cols int, fill cell) {
	if cols == l.length {
		return
	}
	if cols > l.length {
		if cap(l.data) >= cols*cellSize {
			l.data = l.data[:cols*cellSize]
		} else {
			d := make([]uint32, cols*cellSize)
			copy(d, l.data)
			l.data = d
		}
		for i := l.length; i < cols; i++ {
			l.setCell(i, fill)
		}
	} else {
		l.data = l.data[:cols*cellSize]
		for k := range l.combined {
			if k >= cols {
				delete(l.combined, k)
			}
		}
		for k := range l.ext {
			if k >= cols {
				delete(l.ext, k)
			}
		}
	}
	l.length = cols
}

func (l *line) fill(c cell, respectProtect bool) {
	if respectProtect {
		for i := 0; i < l.length; i++ {
			if !l.isProtected(i) {
				l.setCell(i, c)
			}
		}
		return
	}
	l.combined, l.ext = nil, nil
	for i := 0; i < l.length; i++ {
		l.setCell(i, c)
	}
}

func (l *line) copyFrom(o *line) {
	l.data = append(l.data[:0], o.data...)
	l.length = o.length
	l.combined = cloneMap(o.combined)
	l.ext = cloneMap(o.ext)
	l.wrapped = o.wrapped
}

func cloneMap[V any](m map[int]V) map[int]V {
	if len(m) == 0 {
		return nil
	}
	n := make(map[int]V, len(m))
	for k, v := range m {
		n[k] = v
	}
	return n
}

func (l *line) getTrimmedLength() int {
	for i := l.length - 1; i >= 0; i-- {
		if c := l.data[i*cellSize]; c&contentHasContent != 0 {
			return i + int(c>>contentWidthShift)
		}
	}
	return 0
}

func (l *line) copyCellsFrom(src *line, srcCol, destCol, length int, reverse bool) {
	copyOne := func(c int) {
		// A cell past the source's end reads as JS's undefined, which a
		// typed array stores as 0 (a re-wrap can ask for one: a wide
		// character's first half in the last column counts two).
		var w [cellSize]uint32
		if si := (srcCol + c) * cellSize; si >= 0 && si+cellSize <= len(src.data) {
			copy(w[:], src.data[si:si+cellSize])
		}
		l.put(destCol+c, w[0], w[1], w[2])
		if w[2]&bgHasExtended != 0 {
			if l.ext == nil {
				l.ext = map[int]extAttrs{}
			}
			l.ext[destCol+c] = src.ext[srcCol+c]
		}
	}
	if reverse {
		for c := length - 1; c >= 0; c-- {
			copyOne(c)
		}
	} else {
		for c := 0; c < length; c++ {
			copyOne(c)
		}
	}
	// xterm takes the keys first (ascending, as Object.keys gives integer
	// keys) and reads each value as it goes: the same line copied onto
	// itself reads what an earlier step wrote.
	keys := make([]int, 0, len(src.combined))
	for k := range src.combined {
		if k >= srcCol {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	for _, k := range keys {
		if l.combined == nil {
			l.combined = map[int]string{}
		}
		l.combined[k-srcCol+destCol] = src.combined[k]
	}
}
