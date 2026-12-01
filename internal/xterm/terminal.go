package xterm

// Ported from xterm.js 6.0.0 src/common/CoreTerminal.ts (write, resize,
// reset), src/common/services/BufferService.ts (the sizes, scroll),
// src/common/services/CoreService.ts (the modes),
// src/common/services/CharsetService.ts and src/common/services/OscLinkService.ts
// (the links' table, without the markers xterm keeps per line).

const (
	minCols = 2 // BufferService.ts MINIMUM_COLS
	minRows = 1 // BufferService.ts MINIMUM_ROWS

	// maxParseBuffer is InputHandler.ts's MAX_PARSEBUFFER_LENGTH: a longer
	// write is decoded and parsed in pieces of this many bytes, and a run
	// of text cut there is printed in two calls.
	maxParseBuffer = 131072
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

type link struct {
	id  string // "" when the link named none
	uri string
}

// Options are a Terminal's size and how many lines it keeps above the screen.
type Options struct {
	Cols, Rows int
	// Scrollback is xterm's scrollback option: the lines kept above the
	// screen. The app's full view keeps 5,000 (TerminalView.vue).
	Scrollback int
}

// Terminal is a terminal's state as xterm.js 6.0.0 keeps it.
type Terminal struct {
	cols, rows int
	scrollback int

	normal, alt, active *buffer

	parser  parser
	decoder utf8Decoder
	runes   []rune

	curAttr   attr
	eraseAttr attr

	insertMode     bool
	dec            decModes
	cursorHidden   bool
	mouseProtocol  int
	mouseEncoding  int
	convertEol     bool // xterm's option, which LNM (CSI 20 h/l) sets
	cursorBlinkOpt tri  // xterm's cursorBlink option as ?12 h/l set it

	glevel     int
	gcharsets  [4]*charset
	charset    *charset
	title      string
	iconName   string
	links      map[uint32]link
	linkByKey  map[string]uint32
	nextLinkID uint32
}

// New returns a Terminal as a fresh xterm.js of the given size holds it.
func New(o Options) *Terminal {
	t := &Terminal{cols: max(o.Cols, minCols), rows: max(o.Rows, minRows), scrollback: max(o.Scrollback, 0)}
	t.parser.reset()
	t.nextLinkID = 1
	t.links = map[uint32]link{}
	t.linkByKey = map[string]uint32{}
	t.dec = defaultDecModes()
	t.resetBuffers()
	return t
}

func (t *Terminal) resetBuffers() {
	t.normal = newBuffer(t, true)
	t.normal.fillViewportRows(attr{})
	t.alt = newBuffer(t, false)
	t.active = t.normal
	t.normal.setupTabStops(-1)
	t.alt.setupTabStops(-1)
}

// Size is the terminal's columns and rows.
func (t *Terminal) Size() (cols, rows int) { return t.cols, t.rows }

// Write feeds the terminal what the program wrote.
func (t *Terminal) Write(p []byte) {
	for len(p) > 0 {
		n := min(len(p), maxParseBuffer)
		t.runes = t.decoder.decode(p[:n], t.runes[:0])
		t.parse(t.runes)
		p = p[n:]
	}
}

// Resize sizes the terminal as xterm's resize does (at least 2 columns and
// 1 row; the same size changes nothing).
func (t *Terminal) Resize(cols, rows int) {
	cols, rows = max(cols, minCols), max(rows, minRows)
	if cols == t.cols && rows == t.rows {
		return
	}
	t.cols, t.rows = cols, rows
	t.normal.resize(cols, rows)
	t.alt.resize(cols, rows)
	t.normal.setupTabStops(cols)
	t.alt.setupTabStops(cols)
}

// fullReset is RIS (ESC c): the parser, then everything Terminal.reset
// resets. xterm keeps its options (the size, convertEol, cursorBlink), the
// title and the links' table.
func (t *Terminal) fullReset() {
	t.parser.reset()
	t.curAttr, t.eraseAttr = attr{}, attr{}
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
	t.alt.clear()
	t.active = t.normal
}

// scroll is BufferService.scroll: a new line at the bottom of the scroll
// region; with the region's top at the screen's top, the top line goes into
// what scrolled away (the normal screen's history; the alternate screen keeps
// none).
func (t *Terminal) scroll(erase attr, wrapped bool) {
	b := t.active
	nl := b.blankLine(erase, wrapped)
	top := b.ybase + b.scrollTop
	bottom := b.ybase + b.scrollBottom
	if b.scrollTop == 0 {
		full := b.lines.isFull()
		if bottom == b.lines.length-1 {
			if full {
				b.lines.recycle().copyFrom(nl)
			} else {
				b.lines.push(nl)
			}
		} else {
			b.lines.splice(bottom+1, 0, nl)
		}
		if !full {
			b.ybase++
			b.ydisp++
		}
	} else {
		height := bottom - top + 1
		b.lines.shiftElements(top+1, height-1, -1)
		b.lines.set(bottom, nl)
	}
	b.ydisp = b.ybase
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

// registerLink is OscLinkService.registerLink: a link with an id is the same
// link as an earlier one with the same id and address.
func (t *Terminal) registerLink(l link, hasID bool) uint32 {
	if hasID {
		key := l.id + ";;" + l.uri
		if id, ok := t.linkByKey[key]; ok {
			return id
		}
		id := t.nextLinkID
		t.nextLinkID++
		t.links[id] = l
		t.linkByKey[key] = id
		return id
	}
	id := t.nextLinkID
	t.nextLinkID++
	t.links[id] = l
	return id
}
