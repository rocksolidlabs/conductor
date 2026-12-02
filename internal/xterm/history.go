package xterm

import (
	"slices"
	"strings"
)

// Not a port: what the session's copied-output check reads of the model
// (DESIGN-T4 section 7, items 1 to 3) and whether the model still holds what
// xterm.js holds (item 7). Rows of the normal screen's history are numbered
// for good: the first row ever let go at the top is 0. Their text is what
// xterm.js's selection makes of them (SelectionService.selectionText: each
// row's translateToString(true), a non-breaking space as a space, a row that
// continues the one before joined to it).

// HistoryState is the history as a check follows it: top, the rows ever let
// go at the top; count, the rows held above the screen (rows top to
// top+count-1); changed, which moves whenever held rows change other than by
// rows entering at the bottom or leaving at the top (a re-wrap, a resize
// that moves rows between the history and the screen, ED 3, RIS, a write
// xterm throws on, a wrap flag an erase clears in the history).
func (t *Terminal) HistoryState() (top, count, changed uint64) {
	return t.histTop, uint64(t.held()), t.histChanged
}

// held is the rows above the screen that are no screen row: xterm's list can
// hold fewer lines than its history and screen after a resize with no
// scrollback, and then the screen's last rows are its oldest lines (a
// circular list read modulo its length).
func (t *Terminal) held() int {
	b := t.normal
	return max(0, min(b.ybase, b.lines.length-t.rows))
}

// HistoryRows calls fn for each held row in [from, to), with its text and
// whether the next row (the screen's first after the last) continues it.
func (t *Terminal) HistoryRows(from, to uint64, fn func(text string, continued bool)) {
	if !t.begin() {
		return
	}
	defer func() { t.end(recover(), "a read of the history") }()
	b := t.normal
	top, count := t.histTop, uint64(t.held())
	from, to = max(from, top), min(to, top+count)
	var sb strings.Builder
	for k := from; k < to; k++ {
		i := int(k - top)
		next := b.lines.get(i + 1)
		fn(rowText(b.lines.get(i), &sb), next != nil && next.wrapped)
	}
}

// Capture is the text a check reads: normal, the history's tail, walked back
// from its end until folded of its text holds minFolded bytes and the tail
// minEnds ends of line (or the history's start), the rows past what the bytes
// need walked for their ends alone (of a longer line, only the end needed),
// then the normal screen, continuous with it; alt, the alternate screen while
// it is up. Both as lines, a row that continues the one before joined to it.
//
// A model that gave up, or that gives up in the read (its bound of work),
// answers nothing.
func (t *Terminal) Capture(minEnds, minFolded int, folded func(string) int) (normal, alt []string) {
	if !t.begin() {
		return nil, nil
	}
	defer func() {
		if r := recover(); r != nil {
			normal, alt = nil, nil
			t.end(r, "a read of the history")
			return
		}
		t.end(nil, "")
	}()
	b := t.normal
	var sb strings.Builder
	// The tail, walked back: rows of the line being collected, newest first.
	var cur []string
	var tail []string // lines, newest first
	ends, bytes := 0, 0
	for i := t.held() - 1; i >= 0; i-- {
		t.spend(costSlot)
		l := b.lines.get(i)
		text := ""
		if bytes < minFolded {
			text = rowText(l, &sb)
			bytes += folded(text)
		}
		cur = append(cur, text)
		if !l.wrapped {
			tail = append(tail, joinReversed(cur))
			cur = cur[:0]
			ends++
		}
		if bytes >= minFolded && ends >= minEnds {
			break
		}
	}
	if len(cur) > 0 {
		tail = append(tail, joinReversed(cur))
	}
	for i := len(tail) - 1; i >= 0; i-- {
		normal = append(normal, tail[i])
	}
	normal = appendRows(normal, b, b.ybase, b.ybase+t.rows, &sb)
	if t.active == t.alt {
		alt = appendRows(nil, t.alt, 0, t.alt.lines.length, &sb)
	}
	return normal, alt
}

// HeadLines is, for each back in backs, the line a window shows first when
// its top is the row back rows before the history's end (a window that
// keeps back rows of history, once it holds that many; a back at or past
// the rows held is the history's first held row, the model's own top), where
// that row continues a row before it (a row the window let go): its text
// from that row to the line's end, the screen's rows included where it
// reaches them. It answers "" where the row begins its line, when no
// history is held, and when folded of the line from that row reaches
// minFolded bytes (each walk stops there: the tail's own measure). folded
// measures one row's text alone. The rows are walked once for every back
// together, each read at most once. A model that gave up, or that gives up
// in the read, answers "" for each.
func (t *Terminal) HeadLines(backs []int, minFolded int, folded func(string) int) (heads []string) {
	heads = make([]string, len(backs))
	if !t.begin() {
		return heads
	}
	defer func() {
		if r := recover(); r != nil {
			heads = make([]string, len(backs))
			t.end(r, "a read of the history")
			return
		}
		t.end(nil, "")
	}()
	b := t.normal
	held := t.held()
	if held == 0 {
		return heads
	}
	// The rows a head begins at, each with the backs it answers.
	at := map[int][]int{}
	var rows []int
	for i, back := range backs {
		r := held - min(max(back, 0), held)
		if l := b.lines.get(r); l == nil || !l.wrapped {
			continue
		}
		if at[r] == nil {
			rows = append(rows, r)
		}
		at[r] = append(at[r], i)
	}
	slices.Sort(rows)
	// The walk: the text from the earliest head still open, once, and each
	// open head's place in it and its measure so far.
	type open struct {
		backs []int
		from  int
		bytes int
	}
	var opens []open
	var line, sb strings.Builder
	closeAll := func() {
		text := line.String()
		for _, o := range opens {
			for _, i := range o.backs {
				heads[i] = text[o.from:]
			}
		}
		opens = opens[:0]
		line.Reset()
	}
	k := 0
	for r := 0; r < b.lines.length && (k < len(rows) || len(opens) > 0); r++ {
		if len(opens) == 0 {
			r = rows[k]
		}
		t.spend(costSlot)
		l := b.lines.get(r)
		if l == nil {
			break
		}
		if !l.wrapped {
			// The line of every open head ended at the row before.
			closeAll()
		}
		if k < len(rows) && rows[k] == r {
			opens = append(opens, open{backs: at[r], from: line.Len()})
			k++
		}
		if len(opens) == 0 {
			continue
		}
		text := rowText(l, &sb)
		if n := folded(text); n > 0 {
			kept := opens[:0]
			for _, o := range opens {
				// Past the measure the line is in the rows fed: nothing more.
				if o.bytes += n; o.bytes < minFolded {
					kept = append(kept, o)
				}
			}
			opens = kept
		}
		if len(opens) == 0 {
			line.Reset()
			continue
		}
		line.WriteString(text)
	}
	closeAll()
	return heads
}

// appendRows adds rows [from, to) of b to lines, a row that continues the
// one before joined to the last line.
func appendRows(lines []string, b *buffer, from, to int, sb *strings.Builder) []string {
	var cur strings.Builder
	open := false
	if n := len(lines); n > 0 {
		if l := b.lines.get(from); l != nil && l.wrapped {
			cur.WriteString(lines[n-1])
			lines, open = lines[:n-1], true
		}
	}
	for i := from; i < to; i++ {
		l := b.lines.get(i)
		if l == nil {
			break
		}
		if open && !l.wrapped {
			lines = append(lines, cur.String())
			cur.Reset()
		}
		appendRowText(&cur, l)
		open = true
	}
	if open {
		lines = append(lines, cur.String())
	}
	_ = sb
	return lines
}

func joinReversed(rows []string) string {
	var b strings.Builder
	for i := len(rows) - 1; i >= 0; i-- {
		b.WriteString(rows[i])
	}
	return b.String()
}

// rowText is BufferLine.translateToString(true) with a non-breaking space
// as a space: the cells up to the last with a character, an empty cell a
// space, a wide character's second half skipped.
func rowText(l *line, sb *strings.Builder) string {
	sb.Reset()
	appendRowText(sb, l)
	return sb.String()
}

func appendRowText(sb *strings.Builder, l *line) {
	end := min(l.length, l.getTrimmedLength())
	l.t.spend(costLine + end)
	stored := min(len(l.data)/cellSize, end)
	c := 0
	for c < stored {
		ct := l.data[c*cellSize]
		switch {
		case ct&contentIsCombined != 0:
			s, ok := l.combined[c]
			l.t.spend(len(s) * costRune)
			if !ok {
				// undefined, as JavaScript adds it to a string.
				s = "undefined"
			}
			if strings.IndexByte(s, 0xc2) < 0 {
				sb.WriteString(s)
			} else {
				sb.WriteString(strings.ReplaceAll(s, "\u00a0", " "))
			}
		case ct&contentCodepointMask != 0:
			writeCell(sb, rune(ct&contentCodepointMask))
		default:
			sb.WriteByte(' ')
		}
		c += max(int(ct>>contentWidthShift), 1)
	}
	for ; c < end; c += max(int(l.tail[0]>>contentWidthShift), 1) {
		// The cells past those stored read as the line's tail.
		if cp := l.tail[0] & contentCodepointMask; cp != 0 {
			writeCell(sb, rune(cp))
		} else {
			sb.WriteByte(' ')
		}
	}
}

// writeCell writes one character, a non-breaking space as a space.
func writeCell(sb *strings.Builder, r rune) {
	switch {
	case r < 0x80:
		sb.WriteByte(byte(r))
	case r == 0xa0:
		sb.WriteByte(' ')
	default:
		sb.WriteRune(r)
	}
}

// Usable says the model still holds what xterm.js holds but for the stated
// limits: false once the budget could not hold something beside the history
// with no history left to let go (a mark, an extended attribute, a link or a
// title on the screen dropped), until the terminal is made anew.
func (t *Terminal) Usable() bool { return !t.gaveUp }

// Usable is the terminal's, at the snapshot's moment.
func (s *Snapshot) Usable() bool { return s.t.Usable() }

// historyChanged notes a change of held history other than rows entering
// at the bottom or leaving at the top.
func (t *Terminal) historyChanged() { t.histChanged++ }
