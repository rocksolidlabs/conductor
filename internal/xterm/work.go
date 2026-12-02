package xterm

import "strconv"

// Not a port: a hard bound of work for every call (RULING-T12, M3). The model
// counts its work where it is done: the cells a line writes, moves or scans
// (line.go), the lines its lists move (circular.go, the re-wrap), the links'
// markers it moves or lets go (links.go), the tab stops it walks, and a unit
// for each character parsed. One call to Write, Resize, Capture or HistoryRows
// that passes WorkBound units stops where it is: the model gives up for good
// (Usable is false, WhyUnusable says why), lets go of what it holds, and takes
// no more bytes. The session then sends today's raw replay to whoever asks
// and goes on as before.
//
// The bound is set from the worst chunks and resizes the gates measure
// (bounds_test.go: every one of them stays under it, with room), so that no
// output a program sends in the ordinary way meets it, and a call that meets
// it returns within the gates' time: the cost of a unit is a few nanoseconds
// whatever its kind (work_test.go measures each).

// What a step costs in units, about a nanosecond each on the machine the
// gates were measured on (work_test.go reports each kind's).
const (
	costCell   = 1  // a cell written, moved or scanned one by one (a copy of a run: a quarter)
	costLine   = 40 // a step on a whole line: a fill, a share, a line made, copied or read
	costSlot   = 6  // a line moved in its list, or visited
	costEntry  = 24 // a map entry: a combined character, extended attributes
	costMarker = 10 // a link's marker moved, scanned or let go
	costRow    = 16 // a row a repeat makes of its template
	costRune   = 4  // a character parsed or printed
	costTab    = 3  // a column a tab walks
)

// WorkBound is the most units of work one call may cost.
const WorkBound = 400_000_000

// overWork unwinds a call past its bound.
type overWork struct{}

// spend counts n units of the current call's work. Outside a call that set a
// limit (a snapshot being written, a test reading a line) it counts nothing.
func (t *Terminal) spend(n int) {
	if t == nil || t.workLimit == 0 {
		return
	}
	t.work += n
	if t.work > t.workLimit {
		panic(overWork{})
	}
}

// begin starts counting a call's work; it says false when the model gave up.
func (t *Terminal) begin() bool {
	if t.gaveUp {
		return false
	}
	t.work, t.workLimit = 0, t.bound()
	return true
}

func (t *Terminal) bound() int {
	if t.workBound > 0 {
		return t.workBound
	}
	return WorkBound
}

// end stops counting. A call past its bound (r is overWork) gives the model
// up; any other panic goes on.
func (t *Terminal) end(r any, what string) {
	t.workLimit = 0
	if r == nil {
		return
	}
	if _, ok := r.(overWork); !ok {
		panic(r)
	}
	t.giveUp(what + " past its bound of work (" + strconv.Itoa(t.bound()) + " units)")
}

// giveUp makes the model unusable for good and lets go of what it holds
// beyond what an unusable model needs: the history, both screens' cells, the
// links, the title and the colours. What is left is an empty terminal of the
// size it had, which answers every call and takes no more bytes.
func (t *Terminal) giveUp(why string) {
	if t.why == "" {
		t.why = why
	}
	t.gaveUp = true
	t.historyChanged()
	t.release()
}

func (t *Terminal) release() {
	if t.released {
		return
	}
	t.released = true
	t.normal.orphanMarkers()
	t.alt.orphanMarkers()
	t.scrollback = 0
	t.resetBuffers()
	t.lt = linkTable{}
	t.lt.init(t)
	t.title, t.iconName = "", ""
	t.pal = palette{}
	t.parser.reset()
	t.parser.oscData = nil
	t.runes, t.repBuf = nil, nil
	t.markSeen, t.markLines, t.markMerge = nil, nil, nil
	t.marks = nil
	t.recount()
}

// WhyUnusable says why the model gave up ("" while it is usable).
func (t *Terminal) WhyUnusable() string {
	if !t.gaveUp {
		return ""
	}
	if t.why == "" {
		return "the budget could not hold something on the screen"
	}
	return t.why
}
