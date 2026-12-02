package xterm

import "slices"

// The links' marked lines (links.go): xterm lets a link go when the last
// line it marked goes, and a cell that keeps the link's number reads no link
// after. A late window must mark the same lines, or its links outlive xterm's
// or die before them. The writer counts the lines its opens and prints mark
// and holds them to the lines the model marked; where they differ it says so
// (the state is exact as it stands; later bytes that scroll or erase those
// lines can show it).

const noteLinkMarks = "a link marked on other lines than xterm marked it"

// markIndex is the lines the model's markers are on, by link, copied when a
// snapshot is taken (a marker belongs to the live terminal).
type markIndex struct {
	normal, alt map[uint32][]int
	orphan      map[uint32]int // markers a reset left: the link never goes
}

func (t *Terminal) indexMarks() *markIndex {
	ix := &markIndex{normal: map[uint32][]int{}, alt: map[uint32][]int{}, orphan: map[uint32]int{}}
	for _, b := range []*buffer{t.normal, t.alt} {
		into := ix.normal
		if b == t.alt {
			into = ix.alt
		}
		for _, m := range b.markers {
			into[m.entry.num] = append(into[m.entry.num], m.line())
		}
	}
	for num, e := range t.lt.byNum {
		for _, m := range e.markers {
			if m.buf == nil {
				ix.orphan[num]++
			}
		}
	}
	return ix
}

// print writes characters the fresh terminal prints: a print with a link
// marks the line the cursor is on.
func (w *writer) print(s string) {
	w.b.WriteString(s)
	w.mark()
}

// mark notes that the fresh pen's link marks the current line.
func (w *writer) mark() {
	if w.penURL <= 0 {
		return
	}
	num := uint32(w.penURL)
	into, id := w.marks, w.created-w.t.rows+w.row
	if w.inAlt {
		into, id = w.altMarks, w.row
	}
	if into[num] == nil {
		into[num] = map[int]bool{}
	}
	into[num][id] = true
}

// altMarksUp moves the alternate screen's marks up a row (a scroll up of
// the whole screen tells the markers: the top row's go).
func (w *writer) altMarksUp() {
	for _, rows := range w.altMarks {
		moved := map[int]bool{}
		for r := range rows {
			if r > 0 {
				moved[r-1] = true
			}
		}
		clear(rows)
		for r := range moved {
			rows[r] = true
		}
	}
}

// checkMarks holds the fresh terminal's marked lines to the model's for
// every link that matters: those with an id (a later open with the id finds
// the entry while it lives) and those the writer opened.
func (w *writer) checkMarks() {
	t := w.t
	ix := t.marks
	if ix == nil {
		ix = t.indexMarks()
	}
	n := w.drawn
	for num, e := range t.lt.byNum {
		if e.key == "" && w.opened[num] == 0 && w.marks[num] == nil && w.altMarks[num] == nil {
			continue
		}
		if ix.orphan[num] > 0 {
			w.note(noteLinkMarks)
			return
		}
		var model, fresh []int
		for _, y := range ix.normal[num] {
			if y -= t.markShift; y >= 0 {
				model = append(model, y)
			}
		}
		for id := range w.marks[num] {
			if y := id - (w.created - n); y >= 0 {
				fresh = append(fresh, y)
			}
		}
		if !sameLines(model, fresh) {
			w.note(noteLinkMarks)
			return
		}
		if t.active == t.alt {
			// The model's marks by row of what shows: a mark on a row kept
			// out of view is one the fresh terminal cannot make.
			model = model[:0]
			for _, y := range ix.alt[num] {
				model = append(model, y-t.alt.ybase)
			}
			fresh = fresh[:0]
			for r := range w.altMarks[num] {
				fresh = append(fresh, r)
			}
			if !sameLines(model, fresh) {
				w.note(noteLinkMarks)
				return
			}
		}
	}
}

// markerCount is how many markers link e has: in a snapshot, as its index
// holds them, taken with it (its entries keep none): every marker is on a
// screen's list or one a reset left.
func (t *Terminal) markerCount(e *linkEntry) int {
	if ix := t.marks; ix != nil {
		return len(ix.normal[e.num]) + len(ix.alt[e.num]) + ix.orphan[e.num]
	}
	return len(e.markers)
}

func sameLines(a, b []int) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(slices.Compact(a), slices.Compact(b))
}

// markedRow is a row of the active screen the model marked for link num,
// or -1.
func (w *writer) markedRow(num uint32) int {
	t := w.t
	ix := t.marks
	if ix == nil {
		ix = t.indexMarks()
	}
	b := t.active
	lines := ix.normal[num]
	shift := t.markShift
	if b == t.alt {
		lines, shift = ix.alt[num], 0
	}
	for _, y := range lines {
		if r := y - shift - b.ybase; r >= 0 && r < t.rows {
			return r
		}
	}
	return -1
}

// touchMarks marks the current row (line i of the screen being drawn) for
// every link with an id the model marked there and the fresh terminal has
// not: an open of the same id marks the line the cursor is on. A link with
// no id cannot be marked without a print; checkMarks says so.
func (w *writer) touchMarks(i int) {
	t := w.t
	ix := t.marks
	if ix == nil {
		ix = t.indexMarks()
	}
	if w.keyedAt == nil {
		w.keyedAt = map[bool]map[int][]uint32{}
	}
	at := w.keyedAt[w.inAlt]
	if at == nil {
		at = map[int][]uint32{}
		lines, shift := ix.normal, t.markShift
		if w.inAlt {
			lines, shift = ix.alt, 0
		}
		for num, ys := range lines {
			if e := t.lt.byNum[num]; e == nil || e.key == "" {
				continue
			}
			for _, y := range ys {
				at[y-shift] = append(at[y-shift], num)
			}
		}
		for _, nums := range at {
			slices.Sort(nums)
		}
		w.keyedAt[w.inAlt] = at
	}
	for _, num := range at[i] {
		into, id := w.marks, w.created-t.rows+w.row
		if w.inAlt {
			into, id = w.altMarks, w.row
		}
		if into[num][id] {
			continue
		}
		l, _ := t.linkOf(num)
		w.b.WriteString("\x1b]8;id=" + l.id + ";" + l.uri + "\x1b\\")
		w.penURL = int64(num)
		w.pen.ext.urlID = num
		w.pen.updateExtended()
		w.mark()
	}
}
