package xterm

import (
	"slices"
	"unicode/utf8"
)

// Ported from xterm.js 6.0.0 src/common/buffer/BufferLine.ts. A line's cells
// are 3 words each; combined characters and extended attributes are kept by
// index beside them, as xterm keeps them (stale entries included: xterm
// leaves them, and its copy of combined characters takes every index at or
// after the source column, which the port keeps).
//
// What differs is how the words are stored, never what they read:
//   - a line stores its cells up to the last one that differs from its tail,
//     and every cell after it, up to the line's length, reads as the tail (a
//     blank cell unless an erase or a fill made it another): an erase to the
//     end of a line or a fill of one is one step, not one a cell;
//   - lines may share their storage (a repeat that fills many rows with the
//     same row): a line copies what it shares before it writes;
//   - a read past the line's length (or before its start) reads 0, as a read
//     past a typed array's end reads undefined, which xterm's bit operations
//     take for 0; a write there is dropped, as a typed array drops it.
//
// What a line keeps beside its screen cells (its marks and extended
// attributes, and its cells while it is above the screen) is charged to the
// terminal's budget before it is kept.

const (
	cellSize     = 3
	blankContent = 1 << contentWidthShift

	// maxCombined bounds the code points one cell keeps (xterm keeps any
	// number): a mark past it is dropped and the state says it is inexact.
	maxCombined = 32

	// The bytes charged for a map entry and for a line above the screen
	// beside its cells.
	entryBytes = 48
	lineBytes  = 128
)

var blankTail = [3]uint32{blankContent, 0, 0}

type line struct {
	t        *Terminal
	data     []uint32 // cells [0, len(data)/cellSize); the rest, up to length, read as tail
	tail     [3]uint32
	combined map[int]string
	ext      map[int]extAttrs
	length   int
	wrapped  bool
	shared   bool // data and the maps may be another line's too
	mayProt  bool // a protected cell may be on the line
	flagged  bool // a cell marked combined or extended may be on the line
	mapBytes int  // charged for the maps' entries
	// selFill: the line was last a selective fill (fill respecting
	// protection) with these words and nothing wrote to it since: the same
	// fill again changes nothing.
	selFill  [3]uint32
	selValid bool
	acct     int // charged for the cells while the line is above the screen
}

func (t *Terminal) newLine(cols int, fill cell, wrapped bool) *line {
	l := &line{t: t, length: cols, wrapped: wrapped, tail: blankTail}
	l.fillWith(fill, false)
	return l
}

// own makes the line's storage its own before a write.
func (l *line) own() {
	if !l.shared {
		return
	}
	l.shared = false
	l.t.spend(costLine + l.length/4 + (len(l.combined)+len(l.ext))*costEntry)
	d := make([]uint32, len(l.data), l.length*cellSize)
	copy(d, l.data)
	l.data = d
	l.combined = maps0(l.combined)
	l.ext = maps0(l.ext)
}

func maps0[V any](m map[int]V) map[int]V {
	if len(m) == 0 {
		return nil
	}
	n := make(map[int]V, len(m))
	for k, v := range m {
		n[k] = v
	}
	return n
}

// words is cell i's three words: the tail between the stored cells and the
// length, 0 outside the line.
func (l *line) words(i int) (uint32, uint32, uint32) {
	if i >= 0 {
		if s := i * cellSize; s+cellSize <= len(l.data) {
			return l.data[s], l.data[s+1], l.data[s+2]
		}
		if i < l.length {
			return l.tail[0], l.tail[1], l.tail[2]
		}
	}
	return 0, 0, 0
}

func (l *line) content(i int) uint32 { c, _, _ := l.words(i); return c }
func (l *line) fg(i int) uint32      { _, f, _ := l.words(i); return f }
func (l *line) bg(i int) uint32      { _, _, b := l.words(i); return b }

func (l *line) getWidth(i int) int { return int(l.content(i) >> contentWidthShift) }

func (l *line) hasWidth(i int) bool { return l.content(i)&contentWidthMask != 0 }

func (l *line) hasContent(i int) bool { return l.content(i)&contentHasContent != 0 }

func (l *line) isProtected(i int) bool { return l.bg(i)&bgProtected != 0 }

// getString is the cell's characters ("" for none).
func (l *line) getString(i int) string {
	c := l.content(i)
	if c&contentIsCombined != 0 {
		return l.combined[i]
	}
	if cp := c & contentCodepointMask; cp != 0 {
		return string(rune(cp))
	}
	return ""
}

func (l *line) loadCell(i int) cell {
	c := cell{}
	c.content, c.fg, c.bg = l.words(i)
	if c.content&contentIsCombined != 0 {
		c.combined = l.combined[i]
	}
	if c.bg&bgHasExtended != 0 {
		c.ext = l.ext[i]
	}
	return c
}

func (l *line) setExt(i int, e extAttrs) {
	if old, ok := l.ext[i]; ok {
		if old != e {
			l.own()
			l.ext[i] = e
		}
		return
	}
	l.own()
	if !l.t.charge(entryBytes) {
		l.t.overBound("extended attributes")
		return
	}
	l.mapBytes += entryBytes
	if l.ext == nil {
		l.ext = map[int]extAttrs{}
	}
	l.ext[i] = e
}

func (l *line) setCombined(i int, s string) {
	l.own()
	old, ok := l.combined[i]
	delta := len(s) - len(old)
	if !ok {
		delta += entryBytes
	}
	if delta > 0 && !l.t.charge(delta) {
		l.t.overBound("combining marks")
		return
	}
	if delta < 0 {
		l.t.refund(-delta)
	}
	l.mapBytes += delta
	if l.combined == nil {
		l.combined = map[int]string{}
	}
	l.combined[i] = s
}

// clearMaps empties the maps (a fill), giving their charge back: the maps
// are let go with it (a map keeps its storage when emptied, which nothing
// would count).
func (l *line) clearMaps() {
	l.t.spend((len(l.combined) + len(l.ext)) * costEntry)
	l.combined, l.ext = nil, nil
	l.t.refund(l.mapBytes)
	l.mapBytes = 0
}

func (l *line) setCell(i int, c cell) {
	if c.content&contentIsCombined != 0 {
		l.setCombined(i, c.combined)
	}
	if c.bg&bgHasExtended != 0 {
		l.setExt(i, c.ext)
	}
	l.put(i, c.content, c.fg, c.bg)
}

// put writes a cell's words; outside the line it writes nothing, as a typed
// array does.
func (l *line) put(i int, content, fg, bg uint32) {
	if i < 0 || i >= l.length {
		return
	}
	s := i * cellSize
	if s >= len(l.data) {
		if content == l.tail[0] && fg == l.tail[1] && bg == l.tail[2] {
			return
		}
		l.grow(i + 1)
	} else if l.shared {
		if l.data[s] == content && l.data[s+1] == fg && l.data[s+2] == bg {
			return
		}
		l.own()
	}
	if bg&bgProtected != 0 {
		l.mayProt = true
	}
	if content&contentIsCombined != 0 || bg&bgHasExtended != 0 {
		l.flagged = true
	}
	l.selValid = false
	l.data[s], l.data[s+1], l.data[s+2] = content, fg, bg
}

// grow stores cells [0, n) (n at most the length), the new ones the tail,
// with room for the whole line: a line that grows is being written to, on
// the screen (it is stored trimmed again when it leaves it).
func (l *line) grow(n int) {
	l.own()
	old, need := len(l.data), n*cellSize
	if need <= old {
		return
	}
	l.t.spend((need - old) / cellSize)
	if cap(l.data) < need {
		d := make([]uint32, old, l.length*cellSize)
		copy(d, l.data)
		l.data = d
	}
	l.data = l.data[:need]
	for s := old; s < need; s += cellSize {
		l.data[s], l.data[s+1], l.data[s+2] = l.tail[0], l.tail[1], l.tail[2]
	}
}

// stored is the number of cells up to the last one that is not the tail.
func (l *line) stored() int {
	n := len(l.data) / cellSize
	l.t.spend(n / 2)
	for n > 0 && l.data[(n-1)*cellSize] == l.tail[0] && l.data[(n-1)*cellSize+1] == l.tail[1] && l.data[(n-1)*cellSize+2] == l.tail[2] {
		n--
	}
	return n
}

// compactSlack is how much more room than its cells a line above the screen
// may keep.
const compactSlack = 16 * cellSize

// compactInto trims the line's storage to its last cell that is not the
// tail, for a line that leaves the screen. spare (a line's storage let go)
// takes the cells when it has the room and not much more. It returns storage
// for a new line to grow into.
func (l *line) compactInto(spare []uint32) []uint32 {
	if l.shared {
		return spare[:0]
	}
	n := l.stored() * cellSize
	l.t.spend(costLine + n/cellSize/4)
	full := l.data
	switch {
	case n == 0:
		l.data = nil
	case cap(full)-n <= compactSlack:
		l.data = full[:n]
		return spare[:0]
	case cap(spare) >= n && cap(spare)-n <= compactSlack:
		l.data = append(spare[:0], full[:n]...)
	default:
		// Rounded up a little, so that a line of about the same length
		// that leaves the screen later can take this room again.
		l.data = append(make([]uint32, 0, (n+8*cellSize-1)/(8*cellSize)*(8*cellSize)), full[:n]...)
	}
	return full[:0]
}

// historyBytes is what a line above the screen is charged for its cells.
func (l *line) historyBytes() int {
	if l.shared {
		return lineBytes + len(l.data)*4
	}
	return lineBytes + cap(l.data)*4
}

// mapsBytes is what a line's maps are charged.
func mapsBytes(combined map[int]string, ext map[int]extAttrs) int {
	n := len(ext) * entryBytes
	for _, s := range combined {
		n += entryBytes + len(s)
	}
	return n
}

// addCodepointToCell joins a code point to cell i's characters (a mark past
// maxCombined is dropped; its width is applied all the same).
func (l *line) addCodepointToCell(i int, cp uint32, width int) {
	if i < 0 || i >= l.length {
		// xterm reads undefined there and its write is dropped.
		return
	}
	content, fg, bg := l.words(i)
	if content&contentIsCombined != 0 {
		s, ok := l.combined[i]
		if !ok {
			// A cell marked combined with no entry reads undefined in
			// xterm, and undefined + "x" is "undefinedx".
			s = "undefined"
		}
		if utf8.RuneCountInString(s) >= maxCombined {
			l.t.overBound("combining marks")
		} else {
			l.setCombined(i, s+string(rune(cp)))
		}
	} else if content&contentCodepointMask != 0 {
		l.setCombined(i, string(rune(content&contentCodepointMask))+string(rune(cp)))
		content &^= contentCodepointMask
		content |= contentIsCombined
	} else {
		content = cp | 1<<contentWidthShift
	}
	if width != 0 {
		content &^= contentWidthMask
		content |= uint32(width) << contentWidthShift
	}
	l.put(i, content, fg, bg)
}

func (l *line) setCellFromCodepoint(i int, cp uint32, width int, a attr) {
	if a.bg&bgHasExtended != 0 {
		l.setExt(i, a.ext)
	}
	l.put(i, cp|uint32(width)<<contentWidthShift, a.fg, a.bg)
}

// cellAttrOf is a cell's attributes as xterm's setCellFromCodepoint takes
// them from a fill cell.
func cellAttrOf(c cell) attr { return attr{fg: c.fg, bg: c.bg, ext: c.ext} }

func (l *line) insertCells(pos, n int, fill cell) {
	l.t.spend(costLine + l.length/4)
	pos %= l.length
	if pos != 0 && l.getWidth(pos-1) == 2 {
		l.setCellFromCodepoint(pos-1, 0, 1, cellAttrOf(fill))
	}
	if n < l.length-pos {
		if l.plainRange(pos, l.length-n) && plainFill(fill) {
			// Words alone move: one copy, as setCell(loadCell) one by one.
			l.grow(l.length)
			copy(l.data[(pos+n)*cellSize:], l.data[pos*cellSize:(l.length-n)*cellSize])
			for i := pos; i < pos+n; i++ {
				l.put(i, fill.content, fill.fg, fill.bg)
			}
		} else {
			for i := l.length - pos - n - 1; i >= 0; i-- {
				l.setCell(pos+n+i, l.loadCell(pos+i))
			}
			for i := 0; i < n; i++ {
				l.setCell(pos+i, fill)
			}
		}
	} else {
		l.fillFrom(pos, fill)
	}
	if l.getWidth(l.length-1) == 2 {
		l.setCellFromCodepoint(l.length-1, 0, 1, cellAttrOf(fill))
	}
}

func (l *line) deleteCells(pos, n int, fill cell) {
	l.t.spend(costLine + l.length/4)
	pos %= l.length
	if n < l.length-pos {
		if l.plainRange(pos+n, l.length) {
			l.grow(l.length)
			copy(l.data[pos*cellSize:], l.data[(pos+n)*cellSize:l.length*cellSize])
			l.selValid = false
		} else {
			for i := 0; i < l.length-pos-n; i++ {
				l.setCell(pos+i, l.loadCell(pos+n+i))
			}
		}
		l.fillFrom(l.length-n, fill)
	} else {
		l.fillFrom(pos, fill)
	}
	if pos != 0 && l.getWidth(pos-1) == 2 {
		l.setCellFromCodepoint(pos-1, 0, 1, cellAttrOf(fill))
	}
	if l.getWidth(pos) == 0 && !l.hasContent(pos) {
		l.setCellFromCodepoint(pos, 0, 1, cellAttrOf(fill))
	}
}

// plainRange says no cell in [from, to) carries a combined character or
// extended attributes and the line keeps no entries: moving its words alone
// moves all of it.
func (l *line) plainRange(from, to int) bool {
	if len(l.combined) > 0 || len(l.ext) > 0 {
		return false
	}
	if !l.flagged {
		return true
	}
	l.t.spend(to - from)
	for i := max(from, 0); i < to; i++ {
		c, _, bg := l.words(i)
		if c&contentIsCombined != 0 || bg&bgHasExtended != 0 {
			return false
		}
	}
	return true
}

// plainFill says a fill cell carries nothing beside its words, so that a
// run of it to the line's end can be the tail.
func plainFill(c cell) bool { return c.content&contentIsCombined == 0 && c.bg&bgHasExtended == 0 }

// fillFrom sets cells [from, length) to fill, as setCell one by one does.
func (l *line) fillFrom(from int, fill cell) {
	from = max(from, 0)
	if from >= l.length {
		return
	}
	l.t.spend(costLine + max(len(l.data)/cellSize-from, 0))
	if !plainFill(fill) {
		for i := from; i < l.length; i++ {
			l.setCell(i, fill)
		}
		return
	}
	l.selValid = false
	n := len(l.data) / cellSize
	words := [3]uint32{fill.content, fill.fg, fill.bg}
	if from >= n && l.tail == words {
		return
	}
	if from > n {
		l.grow(from)
	} else if from < n {
		l.own()
		l.data = l.data[:from*cellSize]
	}
	l.tail = words
	if fill.bg&bgProtected != 0 {
		l.mayProt = true
	}
	if words[0]&contentIsCombined != 0 || words[2]&bgHasExtended != 0 {
		l.flagged = true
	}
}

func (l *line) replaceCells(start, end int, fill cell, respectProtect bool) {
	l.t.spend(costLine + 2*max(min(end, l.length)-start, 0))
	fa := cellAttrOf(fill)
	if respectProtect {
		if start != 0 && l.getWidth(start-1) == 2 && !l.isProtected(start-1) {
			l.setCellFromCodepoint(start-1, 0, 1, fa)
		}
		if end < l.length && l.getWidth(end-1) == 2 && !l.isProtected(end) {
			l.setCellFromCodepoint(end, 0, 1, fa)
		}
		if !l.mayProt && end >= l.length && start >= 0 {
			l.fillFrom(start, fill)
			return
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
	if end >= l.length && start >= 0 {
		l.fillFrom(start, fill)
		return
	}
	for ; start < end && start < l.length; start++ {
		l.setCell(start, fill)
	}
}

// resize is BufferLine.resize: growing fills the new cells with fill (xterm
// passes the null cell of the default attributes); shrinking drops the cells
// past the new length and their entries.
func (l *line) resize(cols int, fill cell) {
	if cols == l.length {
		return
	}
	l.selValid = false
	if cols > l.length {
		old := l.length
		if l.tail != [3]uint32{fill.content, fill.fg, fill.bg} || !plainFill(fill) {
			l.grow(old)
		}
		l.length = cols
		l.fillFrom(old, fill)
		return
	}
	if len(l.data) > cols*cellSize {
		l.data = l.data[:cols*cellSize]
	}
	if len(l.combined) > 0 || len(l.ext) > 0 {
		l.own()
		l.t.spend((len(l.combined) + len(l.ext)) * costEntry)
		freed := 0
		for k, s := range l.combined {
			if k >= cols {
				delete(l.combined, k)
				freed += entryBytes + len(s)
			}
		}
		for k := range l.ext {
			if k >= cols {
				delete(l.ext, k)
				freed += entryBytes
			}
		}
		if freed > 0 {
			// The maps keep the storage of what they let go: what stays is
			// copied into maps of its size, and the rest given back.
			l.t.spend((len(l.combined) + len(l.ext)) * costEntry)
			l.combined, l.ext = maps0(l.combined), maps0(l.ext)
		}
		l.mapBytes -= freed
		l.t.refund(freed)
	}
	l.length = cols
}

func (l *line) fill(c cell, respectProtect bool) {
	if respectProtect && l.mayProt {
		words := [3]uint32{c.content, c.fg, c.bg}
		if l.selValid && l.selFill == words && plainFill(c) {
			return
		}
		l.t.spend(costLine + 2*l.length)
		for i := 0; i < l.length; i++ {
			if !l.isProtected(i) {
				l.setCell(i, c)
			}
		}
		l.selFill, l.selValid = words, true
		return
	}
	if !respectProtect {
		l.clearMaps()
	}
	l.fillWith(c, respectProtect)
}

// fillWith makes every cell c (the maps as they are).
func (l *line) fillWith(c cell, _ bool) {
	l.own()
	l.data = l.data[:0]
	l.tail = blankTail
	l.mayProt, l.flagged = false, false
	l.fillFrom(0, c)
}

// shareFrom makes the line read as o, sharing its storage (a row a repeat
// fills whole: what print would write over every cell). The line's own map
// entries stay where o has none, as print leaves them.
func (l *line) shareFrom(o *line) {
	l.t.spend(costLine + (len(o.combined)+len(o.ext)+len(l.combined)+len(l.ext))*costEntry)
	l.selValid = false
	if l.length != o.length {
		// A line longer than the screen (the alternate screen's, after a
		// narrowing) keeps its cells past it: the row is written into it.
		l.grow(l.length)
		copy(l.data, o.data[:min(len(o.data), o.length*cellSize)])
		for i := len(o.data) / cellSize; i < o.length; i++ {
			l.data[i*cellSize], l.data[i*cellSize+1], l.data[i*cellSize+2] = o.tail[0], o.tail[1], o.tail[2]
		}
		for k, v := range o.combined {
			l.setCombined(k, v)
		}
		for k, v := range o.ext {
			l.setExt(k, v)
		}
		l.mayProt = l.mayProt || o.mayProt
		l.flagged = l.flagged || o.flagged
		return
	}
	if len(l.combined) > 0 || len(l.ext) > 0 {
		l.own()
		for k, v := range o.combined {
			l.setCombined(k, v)
		}
		for k, v := range o.ext {
			l.setExt(k, v)
		}
		l.data = append(l.data[:0], o.data...)
	} else {
		l.data, l.combined, l.ext, l.shared = o.data, o.combined, o.ext, true
		o.shared = true
		// Shared maps are charged to each line that reads them: the one
		// that made them may go first.
		b := mapsBytes(o.combined, o.ext)
		l.t.charge(b)
		l.mapBytes = b
	}
	l.tail, l.length, l.mayProt, l.flagged = o.tail, o.length, o.mayProt, o.flagged
}

// becomeRow makes a line the list let go a new row of a repeat: a blank line
// a scroll makes, written whole with the template (sharing it); mapBytes is
// what the template's maps are charged.
func (l *line) becomeRow(tpl *line, mapBytes int) {
	l.t.refund(l.acct + l.mapBytes)
	l.data, l.combined, l.ext, l.shared = tpl.data, tpl.combined, tpl.ext, true
	l.tail, l.length, l.mayProt, l.flagged = tpl.tail, tpl.length, tpl.mayProt, tpl.flagged
	l.wrapped, l.selValid, l.acct = true, false, 0
	l.t.charge(mapBytes)
	l.mapBytes = mapBytes
}

func (l *line) getTrimmedLength() int {
	if len(l.data)/cellSize < l.length && l.tail[0]&contentHasContent != 0 {
		return l.length - 1 + int(l.tail[0]>>contentWidthShift)
	}
	l.t.spend(min(len(l.data)/cellSize, l.length) / 2)
	for i := min(len(l.data)/cellSize, l.length) - 1; i >= 0; i-- {
		if c := l.data[i*cellSize]; c&contentHasContent != 0 {
			return i + int(c>>contentWidthShift)
		}
	}
	return 0
}

func (l *line) copyCellsFrom(src *line, srcCol, destCol, length int, reverse bool) {
	l.t.spend(costLine + 2*max(length, 0) + len(src.combined)*costEntry)
	copyOne := func(c int) {
		// A cell past the source's end reads as JS's undefined, which a
		// typed array stores as 0 (a re-wrap can ask for one: a wide
		// character's first half in the last column counts two).
		w0, w1, w2 := src.words(srcCol + c)
		l.put(destCol+c, w0, w1, w2)
		if w2&bgHasExtended != 0 {
			l.setExt(destCol+c, src.ext[srcCol+c])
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
	if len(src.combined) == 0 {
		return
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
		l.setCombined(k-srcCol+destCol, src.combined[k])
	}
}
