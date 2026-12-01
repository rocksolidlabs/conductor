package xterm

// Ported from xterm.js 6.0.0 src/common/CircularList.ts: the buffer's lines,
// a ring of at most maxLength. Its events (insert, delete, trim) move markers,
// which the model has none of.

type circular struct {
	arr       []*line
	start     int
	length    int
	maxLength int
}

func newCircular(maxLength int) *circular {
	return &circular{arr: make([]*line, maxLength), maxLength: maxLength}
}

func (c *circular) setMaxLength(n int) {
	if c.maxLength == n {
		return
	}
	arr := make([]*line, n)
	for i := 0; i < min(n, c.length); i++ {
		arr[i] = c.arr[c.idx(i)]
	}
	c.arr, c.maxLength, c.start = arr, n, 0
}

func (c *circular) setLength(n int) {
	if n > c.length {
		for i := c.length; i < n; i++ {
			c.arr[i%c.maxLength] = nil
		}
	}
	c.length = n
}

func (c *circular) idx(i int) int { return (c.start + i) % c.maxLength }

func (c *circular) get(i int) *line {
	if i < 0 || c.maxLength == 0 {
		return nil
	}
	return c.arr[c.idx(i)]
}

func (c *circular) set(i int, l *line) { c.arr[c.idx(i)] = l }

func (c *circular) push(l *line) {
	c.arr[c.idx(c.length)] = l
	if c.length == c.maxLength {
		c.start = (c.start + 1) % c.maxLength
	} else {
		c.length++
	}
}

func (c *circular) recycle() *line {
	c.start = (c.start + 1) % c.maxLength
	return c.arr[c.idx(c.length-1)]
}

func (c *circular) isFull() bool { return c.length == c.maxLength }

func (c *circular) pop() *line {
	l := c.arr[c.idx(c.length-1)]
	c.length--
	return l
}

func (c *circular) splice(start, deleteCount int, items ...*line) {
	if deleteCount != 0 {
		for i := start; i < c.length-deleteCount; i++ {
			c.arr[c.idx(i)] = c.arr[c.idx(i+deleteCount)]
		}
		c.length -= deleteCount
	}
	for i := c.length - 1; i >= start; i-- {
		c.arr[c.idx(i+len(items))] = c.arr[c.idx(i)]
	}
	for i, it := range items {
		c.arr[c.idx(start+i)] = it
	}
	if c.length+len(items) > c.maxLength {
		trim := c.length + len(items) - c.maxLength
		c.start += trim
		c.length = c.maxLength
	} else {
		c.length += len(items)
	}
}

func (c *circular) trimStart(n int) {
	if n > c.length {
		n = c.length
	}
	c.start += n
	c.length -= n
}

func (c *circular) shiftElements(start, count, offset int) {
	if count <= 0 || start < 0 || start >= c.length || start+offset < 0 {
		// xterm throws on the last three; nothing it calls reaches them.
		return
	}
	if offset > 0 {
		for i := count - 1; i >= 0; i-- {
			c.set(start+i+offset, c.get(start+i))
		}
		if grow := start + count + offset - c.length; grow > 0 {
			c.length += grow
			for c.length > c.maxLength {
				c.length--
				c.start++
			}
		}
	} else {
		for i := 0; i < count; i++ {
			c.set(start+i+offset, c.get(start+i))
		}
	}
}
