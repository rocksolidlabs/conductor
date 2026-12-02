package xterm

import "slices"

// Ported from xterm.js 6.0.0 src/common/CoreTerminal.ts (write, resize,
// reset), src/browser/CoreBrowserTerminal.ts (the resize that does nothing
// for the same size, the reset), src/common/services/BufferService.ts (the
// sizes, scroll), src/common/services/CoreService.ts (the modes) and
// src/common/services/CharsetService.ts.

const (
	minCols = 2 // BufferService.ts MINIMUM_COLS
	minRows = 1 // BufferService.ts MINIMUM_ROWS

	// maxParseBuffer is InputHandler.ts's MAX_PARSEBUFFER_LENGTH: a longer
	// write is decoded and parsed in pieces of this many bytes, and a run
	// of text cut there is printed in two calls.
	maxParseBuffer = 131072

	// DefaultMaxBytes is the budget (budget.go) when Options.MaxBytes is 0.
	DefaultMaxBytes = 16 << 20

	// maxScrollback bounds the scrollback option (the app keeps 5,000).
	maxScrollback = 1 << 20
)

// Mouse protocols and encodings (CoreMouseService.ts), as the modes set them.
const (
	mouseNone = iota
	mouseX10
	mouseVT200
	mouseDrag
	mouseAny
)

const (
	encDefault = iota
	encSGR
	encSGRPixels
)

// Cursor shapes (DECSCUSR); 0 is none set (the app's option).
const (
	shapeNone = iota
	shapeBlock
	shapeUnderline
	shapeBar
)

// tri is a setting a program may leave unset: 0 unset, 1 off, 2 on.
type tri uint8

func triOf(b bool) tri {
	if b {
		return 2
	}
	return 1
}

type decModes struct {
	applicationCursorKeys bool
	applicationKeypad     bool
	bracketedPaste        bool
	origin                bool
	reverseWraparound     bool
	sendFocus             bool
	synchronizedOutput    bool
	wraparound            bool
	cursorStyle           int
	cursorBlink           tri
}

func defaultDecModes() decModes { return decModes{wraparound: true} }

// Options are a Terminal's size, how many lines it keeps above the screen and
// how much memory its cells may hold.
type Options struct {
	Cols, Rows int
	// Scrollback is xterm's scrollback option: the lines kept above the
	// screen. The app's full view keeps 5,000 (TerminalView.vue).
	Scrollback int
	// MaxBytes is the budget in bytes for everything kept beside the two
	// screens (DefaultMaxBytes when 0; budget.go says what each kind does at
	// it). The screens' cells are apart: ScreensAllowance at most.
	MaxBytes int
}

// Terminal is a terminal's state as xterm.js 6.0.0 keeps it.
type Terminal struct {
	cols, rows int
	scrollback int
	maxBytes   int

	normal, alt, active *buffer

	parser  parser
	decoder utf8Decoder
	runes   []rune
	repBuf  []rune

	// Scratch a bulk repeat's marking uses again (markRange).
	markSeen  []bool
	markLines []int
	markMerge []*marker

	curAttr   attr
	eraseAttr attr

	insertMode     bool
	dec            decModes
	cursorHidden   bool
	mouseProtocol  int
	mouseEncoding  int
	convertEol     bool // xterm's option, which LNM (CSI 20 h/l) sets
	cursorBlinkOpt tri  // xterm's cursorBlink option as ?12 h/l set it

	glevel    int
	gcharsets [4]*charset
	charset   *charset
	title     string
	iconName  string
	lt        linkTable
	pal       palette

	// wedged: a handler threw in xterm (the port's fault), and xterm's write
	// buffer never parses another byte: every later write waits behind the
	// one that threw. Resizes still apply.
	wedged bool
	// over names what the model could not keep within its bounds.
	over []string

	// A snapshot's copy of the links' marked lines (marks.go), and the
	// oldest lines a written state leaves out.
	marks     *markIndex
	markShift int

	// The history as a check follows it (history.go), and whether the
	// budget ever dropped something on the screen.
	histTop     uint64
	histChanged uint64
	gaveUp      bool
	why         string // why it gave up ("": the budget)
	released    bool   // what it held is let go (work.go)

	// The current call's work and its limit (work.go); workBound, when set,
	// is a test's own bound in place of WorkBound.
	work, workLimit, workBound int

	used      int  // the budget spent
	dirty     bool // lines were let go without their charge given back: count again
	holdEvict bool // a resize or a bulk step runs: it may go over the budget, and settles after
}

// New returns a Terminal as a fresh xterm.js of the given size holds it.
func New(o Options) *Terminal {
	t := &Terminal{
		cols:       max(o.Cols, minCols),
		rows:       max(o.Rows, minRows),
		scrollback: min(max(o.Scrollback, 0), maxScrollback),
		maxBytes:   o.MaxBytes,
	}
	if t.maxBytes <= 0 {
		t.maxBytes = DefaultMaxBytes
	}
	t.parser.reset()
	t.lt.init(t)
	t.dec = defaultDecModes()
	t.resetBuffers()
	return t
}

func (t *Terminal) resetBuffers() {
	t.normal = newBuffer(t, true)
	t.normal.fillViewportRows(attr{})
	t.alt = newBuffer(t, false)
	t.active = t.normal
	t.dirty = true
	t.normal.setupTabStops(-1)
	t.alt.setupTabStops(-1)
}

// Size is the terminal's columns and rows.
func (t *Terminal) Size() (cols, rows int) { return t.cols, t.rows }

// overBound notes a bound the model met.
func (t *Terminal) overBound(what string) {
	if !slices.Contains(t.over, what) {
		t.over = append(t.over, what)
	}
}

// setTitle and setIconName charge the budget for the text kept.
func (t *Terminal) setTitle(s string) {
	if t.charge(len(s)) {
		t.refund(len(t.title))
		t.title = s
	} else {
		t.overBound("title")
	}
}

func (t *Terminal) setIconName(s string) {
	if t.charge(len(s)) {
		t.refund(len(t.iconName))
		t.iconName = s
	} else {
		t.overBound("title")
	}
}

// fault is where a handler throws in xterm (a TypeError on a line that is
// not there, a list's own check): the write stops there and the terminal
// parses nothing more.
type fault struct{}

func (t *Terminal) fault() { panic(fault{}) }

// Write feeds the terminal what the program wrote. A model that gave up
// takes nothing.
func (t *Terminal) Write(p []byte) {
	if t.wedged || !t.begin() {
		return
	}
	defer func() {
		r := recover()
		if _, ok := r.(fault); ok {
			t.wedged = true
			t.historyChanged()
			r = nil
		}
		if r == nil && !t.gaveUp {
			t.workLimit = 0
			t.normal.settle()
			return
		}
		t.end(r, "a write")
		if t.gaveUp {
			t.giveUp("")
		}
	}()
	for len(p) > 0 {
		n := min(len(p), maxParseBuffer)
		t.runes = t.decoder.decode(p[:n], t.runes[:0])
		t.spend(len(t.runes) * costRune)
		t.parse(t.runes)
		p = p[n:]
	}
}

// Resize sizes the terminal as the app's terminal.resize does: the same size
// as given does nothing; another is held at least 2 columns and 1 row and
// applied even when that is the size it had.
func (t *Terminal) Resize(cols, rows int) {
	if cols == t.cols && rows == t.rows {
		return
	}
	cols, rows = max(cols, minCols), max(rows, minRows)
	if t.gaveUp {
		// An empty terminal of the new size: nothing to keep.
		t.cols, t.rows = cols, rows
		t.resetBuffers()
		return
	}
	t.begin()
	t.historyChanged()
	t.holdEvict = true
	defer func() {
		t.holdEvict = false
		r := recover()
		if r == nil && !t.gaveUp {
			t.workLimit = 0
			t.normal.settle()
			return
		}
		t.end(r, "a resize")
		if t.gaveUp {
			t.giveUp("")
		}
	}()
	t.cols, t.rows = cols, rows
	t.normal.resize(cols, rows)
	t.alt.resize(cols, rows)
	t.normal.setupTabStops(cols)
	t.alt.setupTabStops(cols)
}

// fullReset is RIS (ESC c): the parser, then everything the app's
// terminal.reset resets (CoreTerminal.reset: the pen, the buffers, the
// character sets, the modes, the mouse). xterm keeps its options (the size,
// convertEol, cursorBlink), a hidden cursor, the title, the colours and the
// links' table; the old buffers' markers are never let go.
func (t *Terminal) fullReset() {
	t.historyChanged()
	t.parser.reset()
	t.curAttr, t.eraseAttr = attr{}, attr{}
	t.normal.orphanMarkers()
	t.alt.orphanMarkers()
	t.resetBuffers()
	t.charset, t.gcharsets, t.glevel = nil, [4]*charset{}, 0
	t.insertMode = false
	t.dec = defaultDecModes()
	t.mouseProtocol, t.mouseEncoding = mouseNone, encDefault
}

func (t *Terminal) activateAlt(fill attr) {
	if t.active == t.alt {
		return
	}
	t.alt.fillViewportRows(fill)
	t.alt.x, t.alt.y = t.normal.x, t.normal.y
	t.active = t.alt
}

func (t *Terminal) activateNormal() {
	if t.active == t.normal {
		return
	}
	t.normal.x, t.normal.y = t.alt.x, t.alt.y
	t.alt.clearAllMarkers()
	t.alt.clear()
	t.active = t.normal
}

func (t *Terminal) setgLevel(g int) {
	t.glevel = g
	t.charset = t.gcharsets[g]
}

func (t *Terminal) setgCharset(g int, c *charset) {
	t.gcharsets[g] = c
	if t.glevel == g {
		t.charset = c
	}
}
