package xterm

// Ported from xterm.js 6.0.0 src/common/CircularList.ts: the buffer's lines,
// a ring of at most maxLength. Its events (onTrim, onInsert, onDelete) move
// the buffer's markers (links.go). A step that lets a line go without its
// charge given back marks the budget for a recount (budget.go).

// staleLine stands in a slot whose line the list let go: xterm's array keeps
// the old line there, and the one read of such a slot (ED 1's wrap of the
// line below, which throws on an empty slot) only needs it to be there.
// The line itself is let go, for memory.
var staleLine = &line{}

type circular struct {
	arr       []*line
	start     int
	length    int
	maxLength int
	b         *buffer
}

func newCircular(b *buffer, maxLength int) *circular {
	return &circular{arr: make([]*line, maxLength), maxLength: maxLength, b: b}
}

func (c *circular) setMaxLength(n int) {
	if c.maxLength == n {
		return
	}
	c.b.t.spend((n + c.length) * costSlot)
	arr := make([]*line, n)
	for i := 0; i < min(n, c.length); i++ {
		arr[i] = c.arr[c.idx(i)]
	}
	c.arr, c.maxLength, c.start = arr, n, 0
	c.b.t.dirty = true
}

func (c *circular) setLength(n int) {
	c.b.t.spend((1 + max(n-c.length, c.length-n)) * costSlot)
	if n > c.length {
		for i := c.length; i < n; i++ {
			c.arr[i%c.maxLength] = nil
		}
	}
	for i := n; i < c.length; i++ {
		c.stale(i)
	}
	c.length = n
	c.b.t.dirty = true
}

// idx is the slot of index i; JS's % keeps a negative sign, and a negative
// index reads undefined.
func (c *circular) idx(i int) int { return (c.start + i) % c.maxLength }

func (c *circular) get(i int) *line {
	if c.maxLength == 0 {
		return nil
	}
	k := c.idx(i)
	if k < 0 {
		return nil
	}
	return c.arr[k]
}

func (c *circular) set(i int, l *line) {
	if k := c.idx(i); k >= 0 {
		c.arr[k] = l
	}
	c.b.t.dirty = true
}

func (c *circular) push(l *line) {
	c.b.t.spend(costSlot)
	c.arr[c.idx(c.length)] = l
	if c.length == c.maxLength {
		c.start = (c.start + 1) % c.maxLength
		c.b.t.dirty = true
		c.b.trimmed(1)
	} else {
		c.length++
	}
}

// recycle is CircularList.recycle: the oldest line, for the caller to make
// the newest (its charge is the caller's to give back).
func (c *circular) recycle() *line {
	c.b.t.spend(costSlot)
	c.start = (c.start + 1) % c.maxLength
	c.b.trimmed(1)
	return c.arr[c.idx(c.length-1)]
}

// stale lets the line in slot i go, keeping the slot taken.
func (c *circular) stale(i int) {
	if k := c.idx(i); k >= 0 && c.arr[k] != nil {
		c.arr[k] = staleLine
	}
}

func (c *circular) isFull() bool { return c.length == c.maxLength }

// pop leaves the line in its slot, as xterm's does: the re-wrap reads lines
// past a length its own pops shortened (a screen's worth at most).
func (c *circular) pop() *line {
	l := c.arr[c.idx(c.length-1)]
	c.length--
	c.b.t.dirty = true
	return l
}

func (c *circular) splice(start, deleteCount int, items ...*line) {
	c.b.t.spend((1 + max(c.length-start, 0) + len(items)) * costSlot)
	c.b.t.dirty = true
	if deleteCount != 0 {
		for i := start; i < c.length-deleteCount; i++ {
			c.arr[c.idx(i)] = c.arr[c.idx(i+deleteCount)]
		}
		c.length -= deleteCount
		c.b.deleted(start, deleteCount)
	}
	for i := c.length - 1; i >= start; i-- {
		c.arr[c.idx(i+len(items))] = c.arr[c.idx(i)]
	}
	for i, it := range items {
		c.arr[c.idx(start+i)] = it
	}
	if len(items) > 0 {
		c.b.inserted(start, len(items))
	}
	if c.length+len(items) > c.maxLength {
		trim := c.length + len(items) - c.maxLength
		c.start += trim
		c.length = c.maxLength
		c.b.trimmed(trim)
	} else {
		c.length += len(items)
	}
}

func (c *circular) trimStart(n int) {
	if n > c.length {
		n = c.length
	}
	c.b.t.spend((1 + max(n, 0)) * costSlot)
	for i := 0; i < n; i++ {
		c.stale(i)
	}
	c.start += n
	c.length -= n
	c.b.t.dirty = true
	c.b.trimmed(n)
}

func (c *circular) shiftElements(start, count, offset int) {
	if count <= 0 {
		return
	}
	if start < 0 || start >= c.length || start+offset < 0 {
		// xterm throws: 'start argument out of range', 'Cannot shift
		// elements in list beyond index 0'.
		c.b.t.fault()
	}
	c.b.t.dirty = true
	c.b.t.spend((count + max(offset, -offset)) * costSlot)
	if offset > 0 {
		for i := count - 1; i >= 0; i-- {
			c.set(start+i+offset, c.get(start+i))
		}
		if grow := start + count + offset - c.length; grow > 0 {
			c.length += grow
			for c.length > c.maxLength {
				c.length--
				c.start++
				c.b.trimmed(1)
			}
		}
	} else {
		for i := 0; i < count; i++ {
			c.set(start+i+offset, c.get(start+i))
		}
	}
}
