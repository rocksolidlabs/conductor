package xterm

import (
	"slices"
	"sort"
)

// Ported from xterm.js 6.0.0 src/common/services/OscLinkService.ts and the
// markers it hangs on lines (src/common/buffer/Buffer.ts addMarker,
// clearMarkers, clearAllMarkers; src/common/buffer/Marker.ts). A hyperlink's
// entry (its id and address) lives while a marker of it does: a marker is
// put on the line a print with the link was made on, moves as xterm's line
// list tells it (lines let go at the top, lines inserted or deleted), and goes
// when its line goes or an erase of the display resets its line. When the
// last goes, the entry goes, and a cell still holding its number reads no
// link (xterm's getLinkData gives undefined). The links' table is pruned that
// way and no other.
//
// xterm's quirks are kept: a scroll inside a region moves lines without
// telling markers; a re-wrap to more columns deletes lines and tells them,
// one to fewer inserts and tells them; a reset (RIS) makes new buffers and
// leaves the old markers where they were, never let go, so their entries
// live on. The model keeps such a marker with the line it had.

// The bounds of the table. Past one, a link is not kept and the state says
// it is inexact.
const (
	maxLinks     = 1 << 16
	maxLinkBytes = 4 << 20
	maxMarkers   = 1 << 18
)

type link struct {
	id  string // "" when the link named none
	uri string
}

type linkEntry struct {
	num     uint32
	data    link
	key     string // id;;uri for a link with an id
	markers []*marker
	// sorted: every marker is in one buffer, in the order of their lines
	// (events keep the order), so the last has the lowest line on the screen.
	sorted bool
	dead   int // markers let go, still in markers until the entry is swept
	// hold keeps the entry while a bulk step replaces its markers: in xterm
	// each row marks its line before the next scroll trims, so the entry
	// never empties on the way.
	hold int
}

type marker struct {
	pos    int // the line plus its buffer's shift
	buf    *buffer
	frozen int // the line of a marker whose buffer a reset let go
	entry  *linkEntry
	dead   bool
}

// markerBytes is what a marker is charged.
const markerBytes = 64

func (m *marker) line() int {
	if m.buf == nil {
		return m.frozen
	}
	return m.pos - m.buf.shift
}

type linkTable struct {
	t       *Terminal
	byNum   map[uint32]*linkEntry
	byKey   map[string]*linkEntry
	next    uint32
	bytes   int
	markers int
	// The last line a print with a link was marked on (addLineToLink), and
	// the markers' epoch then: the same link on the same line again is
	// already marked.
	lastNum   uint32
	lastLine  int
	lastEpoch uint64
	epoch     uint64
}

func (lt *linkTable) init(t *Terminal) {
	lt.t = t
	lt.byNum = map[uint32]*linkEntry{}
	lt.byKey = map[string]*linkEntry{}
	lt.next = 1
}

// linkOf is getLinkData: the link a cell's number names, or none.
func (t *Terminal) linkOf(num uint32) (link, bool) {
	e := t.lt.byNum[num]
	if e == nil {
		return link{}, false
	}
	return e.data, true
}

// registerLink is OscLinkService.registerLink on the active buffer's line.
func (t *Terminal) registerLink(l link, hasID bool) uint32 {
	key := ""
	if hasID {
		key = l.id + ";;" + l.uri
		if e := t.lt.byKey[key]; e != nil {
			t.addLineToLink(e.num, t.active.ybase+t.active.y)
			return e.num
		}
	}
	size := len(l.id) + len(l.uri) + 64
	if len(t.lt.byNum) >= maxLinks || t.lt.bytes+size > maxLinkBytes || t.lt.markers >= maxMarkers || !t.charge(size) {
		t.overBound("links")
		return 0
	}
	// The charge may have let lines go: the line is read after it.
	b := t.active
	y := b.ybase + b.y
	e := &linkEntry{num: t.lt.next, data: l, key: key}
	t.lt.next++
	t.lt.bytes += size
	t.lt.byNum[e.num] = e
	if hasID {
		t.lt.byKey[key] = e
	}
	b.addMarker(y, e)
	return e.num
}

// addLineToLink marks line y as holding link num, once.
func (t *Terminal) addLineToLink(num uint32, y int) {
	lt := &t.lt
	if num == lt.lastNum && y == lt.lastLine && lt.epoch == lt.lastEpoch {
		return
	}
	e := lt.byNum[num]
	if e == nil {
		return
	}
	marked := false
	if n := len(e.markers); e.sorted && n > 0 && e.markers[n-1].buf == t.active {
		last := e.markers[n-1].line()
		marked = last == y
		if last > y {
			t.spend(n * costMarker)
			marked = slices.ContainsFunc(e.markers, func(m *marker) bool { return m.line() == y })
		}
	} else {
		t.spend(len(e.markers) * costMarker)
		marked = slices.ContainsFunc(e.markers, func(m *marker) bool { return m.line() == y })
	}
	if marked {
		lt.lastNum, lt.lastLine, lt.lastEpoch = num, y, lt.epoch
		return
	}
	if lt.markers >= maxMarkers {
		t.overBound("links")
		return
	}
	t.active.addMarker(y, e)
	lt.lastNum, lt.lastLine, lt.lastEpoch = num, y, lt.epoch
}

func (b *buffer) addMarker(y int, e *linkEntry) {
	lt := &b.t.lt
	// Lines let go for the charge move the line's index up.
	before := b.t.histTop
	if !b.t.charge(markerBytes) {
		b.t.overBound("links")
		return
	}
	if b == b.t.normal {
		y -= int(b.t.histTop - before)
		if y < 0 {
			b.t.refund(markerBytes)
			return
		}
	}
	m := &marker{pos: y + b.shift, buf: b, entry: e}
	i := sort.Search(len(b.markers), func(i int) bool { return b.markers[i].pos > m.pos })
	b.t.spend(costLine + (len(b.markers)-i)*costMarker)
	b.markers = slices.Insert(b.markers, i, m)
	if n := len(e.markers); n == 0 {
		e.sorted = true
	} else if last := e.markers[n-1]; last.buf != b || last.pos > m.pos {
		e.sorted = false
	}
	e.markers = append(e.markers, m)
	lt.markers++
	lt.epoch++
}

// firstAtOrAfter is the index of the first marker on line y or below.
func (b *buffer) firstAtOrAfter(y int) int {
	p := y + b.shift
	return sort.Search(len(b.markers), func(i int) bool { return b.markers[i].pos >= p })
}

// disposeRange lets go of the markers b.markers[i:j], each entry swept of
// them once.
func (b *buffer) disposeRange(i, j int) {
	if i >= j {
		return
	}
	lt := &b.t.lt
	b.t.spend(len(b.markers) * costMarker)
	var touched []*linkEntry
	for _, m := range b.markers[i:j] {
		m.buf = nil
		m.frozen = -1
		m.dead = true
		if m.entry.dead == 0 {
			touched = append(touched, m.entry)
		}
		m.entry.dead++
	}
	b.markers = slices.Delete(b.markers, i, j)
	lt.markers -= j - i
	lt.epoch++
	b.t.refund((j - i) * markerBytes)
	for _, e := range touched {
		b.t.spend(len(e.markers) * costMarker)
		e.markers = slices.DeleteFunc(e.markers, func(m *marker) bool { return m.dead })
		e.dead = 0
		if len(e.markers) == 0 && e.hold == 0 {
			lt.drop(e)
		}
	}
}

// drop removes an entry whose last marker went.
func (lt *linkTable) drop(e *linkEntry) {
	if e.key != "" {
		delete(lt.byKey, e.key)
	}
	delete(lt.byNum, e.num)
	n := len(e.data.id) + len(e.data.uri) + 64
	lt.bytes -= n
	lt.t.refund(n)
}

// trimmed is the line list's onTrim: every line moves up n; a marker above
// the first line goes.
func (b *buffer) trimmed(n int) {
	b.shift += n
	if b == b.t.normal {
		b.t.histTop += uint64(n)
	}
	if len(b.markers) == 0 {
		return
	}
	b.t.lt.epoch++
	b.disposeRange(0, b.firstAtOrAfter(0))
}

// inserted is onInsert: markers at or below index move down by amount.
func (b *buffer) inserted(index, amount int) {
	if len(b.markers) == 0 {
		return
	}
	b.t.lt.epoch++
	b.t.spend(len(b.markers) * costMarker)
	for _, m := range b.markers[b.firstAtOrAfter(index):] {
		m.pos += amount
	}
}

// deleted is onDelete: markers on the lines deleted go, those below move up.
func (b *buffer) deleted(index, amount int) {
	if len(b.markers) == 0 {
		return
	}
	b.t.lt.epoch++
	i, j := b.firstAtOrAfter(index), b.firstAtOrAfter(index+amount)
	b.t.spend(len(b.markers) * costMarker)
	b.disposeRange(i, j)
	for _, m := range b.markers[i:] {
		m.pos -= amount
	}
}

// clearMarkers is Buffer.clearMarkers: the markers on line y go.
func (b *buffer) clearMarkers(y int) {
	if len(b.markers) == 0 {
		return
	}
	b.disposeRange(b.firstAtOrAfter(y), b.firstAtOrAfter(y+1))
}

// clearAllMarkers is Buffer.clearAllMarkers.
func (b *buffer) clearAllMarkers() { b.disposeRange(0, len(b.markers)) }

// orphanMarkers is what a reset does to a buffer's markers: nothing. The
// buffer is dropped; its markers keep the lines they had and are never let
// go, so their entries live on.
func (b *buffer) orphanMarkers() {
	b.t.spend(len(b.markers) * costMarker)
	for _, m := range b.markers {
		m.frozen = m.line()
		m.buf = nil
		m.entry.sorted = false
	}
	b.markers = nil
}
