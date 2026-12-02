package xterm

// The budget (not a port: xterm keeps what it is given). One count in bytes
// of everything the model keeps beside its two screens: the cells of the
// lines above the screen, every line's combining marks and extended
// attributes, the links' table with its addresses, the title and the icon
// name. Each is charged before it is kept. What the budget cannot hold:
//
//   - lines above the screen: the oldest leave first (the screen never does)
//     to make room for anything else;
//   - a combining mark, with no line above the screen left to let go: the
//     mark is dropped;
//   - an extended attribute (an underline style or colour, a link on a cell):
//     the cell keeps its colours and flags without it;
//   - a link: the cells printed with it carry none;
//   - a title or an icon name: the old one stays.
//
// Each is named in what Serialize says is inexact. The two screens' cells are
// held apart from the budget: at the largest size a session can have (500 x
// 500, the hello's bound) that is 2 x 500 x 500 cells of 12 bytes and a line
// header a row, about 6 MiB.

// ScreensAllowance is the most the two screens' cells hold at 500 x 500.
const ScreensAllowance = 2 * 500 * (500*cellSize*4 + lineBytes)

// charge takes n bytes from the budget, letting the oldest lines above the
// screen go first when it must; false when even that leaves no room.
func (t *Terminal) charge(n int) bool {
	if n <= 0 {
		return true
	}
	if t.used+n > t.maxBytes {
		if t.dirty {
			t.recount()
		}
		if !t.holdEvict {
			t.normal.evictFor(t.used + n - t.maxBytes)
		}
		if t.used+n > t.maxBytes && !t.holdEvict {
			t.overBound("memory")
			t.gaveUp = true
			return false
		}
	}
	t.used += n
	return true
}

func (t *Terminal) refund(n int) { t.used -= n }

// chargeNoEvict takes n bytes only if they fit as things are.
func (t *Terminal) chargeNoEvict(n int) bool {
	if t.used+n > t.maxBytes && t.dirty {
		t.recount()
	}
	if t.used+n > t.maxBytes && !t.holdEvict {
		t.gaveUp = true
		return false
	}
	t.used += n
	return true
}

// recount counts the budget again from what the model holds (after a step
// that let lines go without giving their charge back).
func (t *Terminal) recount() {
	n := t.lt.bytes + t.lt.markers*markerBytes + len(t.title) + len(t.iconName)
	for _, b := range []*buffer{t.normal, t.alt} {
		t.spend(b.lines.length * costSlot)
		for i := 0; i < b.lines.length; i++ {
			if l := b.lines.get(i); l != nil {
				n += l.mapBytes + l.acct
			}
		}
	}
	t.used = n
	t.dirty = false
}

// evictOldest lets the oldest line above the normal screen go.
func (b *buffer) evictOldest() bool { return b.evict(1) > 0 }

// evictFor lets the oldest lines above the normal screen go, as many as free
// need bytes (or all of them), in one trim.
func (b *buffer) evictFor(need int) {
	k, freed := 0, 0
	for freed < need && k < b.ybase && b.lines.length-k > b.t.rows {
		if l := b.lines.get(k); l != nil {
			freed += l.acct + l.mapBytes
		}
		k++
	}
	b.evict(k)
}

// evict lets the oldest k lines above the normal screen go, at most those
// there are; it says how many went.
func (b *buffer) evict(k int) int {
	k = min(k, b.ybase, b.lines.length-b.t.rows)
	if k <= 0 {
		return 0
	}
	for i := 0; i < k; i++ {
		if l := b.lines.get(i); l != nil {
			b.t.refund(l.acct + l.mapBytes)
		}
	}
	b.lines.trimStart(k)
	b.ybase -= k
	b.ydisp = max(b.ydisp-k, 0)
	b.t.overBound("memory")
	return k
}

// settle charges the lines above the normal screen for their cells (stored
// trimmed) and the lines on it for none, after a step that moved lines across
// the screen's top; then lets the oldest go while the budget is over.
func (b *buffer) settle() {
	t := b.t
	if !t.dirty && t.used <= t.maxBytes {
		return
	}
	for i := 0; i < b.lines.length; i++ {
		l := b.lines.get(i)
		if l == nil {
			continue
		}
		if i < b.ybase {
			if l.acct == 0 {
				l.compactInto(nil)
				l.acct = l.historyBytes()
			}
		} else {
			l.acct = 0
		}
	}
	t.recount()
	if t.used > t.maxBytes {
		b.evictFor(t.used - t.maxBytes)
	}
}
