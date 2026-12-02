package xterm

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// The dump: a terminal's state as the differential test compares it, made the
// same way from the model here and from xterm.js in the browser
// (web/e2e/terminal-state.spec.ts, dumpXterm). Colours compare by kind and
// value (bits a colour's kind does not read are left out: no viewer sees
// them), a link by its address and id (xterm numbers links in the order it
// meets them, which a fresh terminal does not share).

type dump struct {
	Cols    int            `json:"cols"`
	Rows    int            `json:"rows"`
	Active  string         `json:"active"`
	Normal  bufDump        `json:"normal"`
	Alt     bufDump        `json:"alt"`
	Modes   map[string]any `json:"modes"`
	Pen     string         `json:"pen"`
	Charset string         `json:"charset"`
	Title   string         `json:"title"`
	Icon    string         `json:"icon"`
	Join    uint32         `json:"join"`
	Parser  string         `json:"parser"`
	Palette []string       `json:"palette"`
	Wedged  bool           `json:"wedged"`
}

type bufDump struct {
	Length int      `json:"length"`
	Ybase  int      `json:"ybase"`
	X      int      `json:"x"`
	Y      int      `json:"y"`
	Top    int      `json:"top"`
	Bottom int      `json:"bottom"`
	Saved  string   `json:"saved"`
	Tabs   string   `json:"tabs"`
	Lines  []string `json:"lines"`
}

func colorKey(v uint32) string {
	return fmt.Sprintf("%d:%d", (v&attrCMMask)>>24, colorValue(v))
}

func attrKey(fg, bg uint32, ext extAttrs, t *Terminal) string {
	k := colorKey(fg) + "/" + colorKey(bg) + "/" + strconv.FormatUint(uint64(fg>>26), 16) + "/" + strconv.FormatUint(uint64((bg&^bgHasExtended)>>26), 16)
	if bg&bgHasExtended != 0 {
		k += fmt.Sprintf("/u%d:%s", (ext.ext&extUnderlineStyle)>>26, colorKey(ext.underlineColor()))
		if ext.urlID != 0 {
			l, _ := t.linkOf(ext.urlID)
			k += "/L" + l.id + ";" + l.uri
		}
	}
	return k
}

func cellKey(l *line, c int, t *Terminal) string {
	ch := l.getString(c)
	if l.content(c)&contentIsCombined == 0 && l.content(c)&contentCodepointMask == 0 {
		ch = ""
	}
	var ext extAttrs
	if l.bg(c)&bgHasExtended != 0 {
		ext = l.ext[c]
	}
	return charsKey(ch) + "#" + strconv.Itoa(l.getWidth(c)) + "#" + attrKey(l.fg(c), l.bg(c), ext, t)
}

// lineKey is a line's cells up to the terminal's width as runs of equal
// cells. The alternate screen's lines keep their length when the terminal
// narrows (xterm resizes them only to grow): cells past the width that hold
// nothing are not seen even when it grows back, and are left out; any other
// is marked.
func lineKey(l *line, cols int, t *Terminal) string {
	var s strings.Builder
	if l.wrapped {
		s.WriteString("W")
	}
	width := min(l.length, cols)
	s.WriteString(strconv.Itoa(width))
	for c := width; c < l.length; c++ {
		if l.content(c) != 1<<contentWidthShift || l.fg(c) != 0 || l.bg(c) != 0 {
			s.WriteString("+hidden")
			break
		}
	}
	prev, n := "", 0
	flush := func() {
		if n > 0 {
			fmt.Fprintf(&s, " %d*%s", n, prev)
		}
	}
	for c := 0; c < width; c++ {
		k := cellKey(l, c, t)
		if k == prev {
			n++
			continue
		}
		flush()
		prev, n = k, 1
	}
	flush()
	return s.String()
}

func dumpBuffer(t *Terminal, b *buffer) bufDump {
	d := bufDump{Length: b.lines.length, Ybase: b.ybase, X: b.x, Y: b.y, Top: b.scrollTop, Bottom: b.scrollBottom, Lines: []string{}}
	cs := charsetName(b.savedCharset)
	d.Saved = fmt.Sprintf("%d,%d,%s,%s", min(b.savedX, t.cols-1), b.savedY, attrKey(b.savedAttr.fg, b.savedAttr.bg&^bgHasExtended, extAttrs{}, nil), cs)
	var tabs []string
	for c := 0; c < t.cols; c++ {
		if b.tab(c) {
			tabs = append(tabs, strconv.Itoa(c))
		}
	}
	d.Tabs = strings.Join(tabs, ",")
	for i := 0; i < b.lines.length; i++ {
		d.Lines = append(d.Lines, lineKey(b.lines.get(i), t.cols, t))
	}
	return d
}

// charsetName is a character set by its table (code=code, sorted), as the
// browser reads xterm's.
func charsetName(c *charset) string {
	if c == nil {
		return "-"
	}
	keys := make([]int, 0, len(*c))
	for k := range *c {
		keys = append(keys, int(k))
	}
	slices.Sort(keys)
	var parts []string
	for _, k := range keys {
		parts = append(parts, strconv.FormatInt(int64(k), 16)+"="+strconv.FormatInt(int64((*c)[rune(k)]), 16))
	}
	return strings.Join(parts, ",")
}

// charsKey is a cell's characters as code points in hex.
func charsKey(s string) string {
	var parts []string
	for _, r := range s {
		parts = append(parts, strconv.FormatInt(int64(r), 16))
	}
	return strings.Join(parts, ".")
}

func paramsArray(p *params) string {
	var parts []string
	for i := 0; i < p.length; i++ {
		parts = append(parts, strconv.Itoa(int(p.params[i])))
		if subs := p.subParams(i); len(subs) > 0 {
			var ss []string
			for _, v := range subs {
				ss = append(ss, strconv.Itoa(int(v)))
			}
			parts = append(parts, "["+strings.Join(ss, ",")+"]")
		}
	}
	return strings.Join(parts, ",")
}

func dumpTerminal(t *Terminal) dump {
	d := dump{Cols: t.cols, Rows: t.rows, Active: "normal", Normal: dumpBuffer(t, t.normal), Alt: dumpBuffer(t, t.alt)}
	if t.active == t.alt {
		d.Active = "alternate"
	}
	protocols := []string{"NONE", "X10", "VT200", "DRAG", "ANY"}
	encodings := []string{"DEFAULT", "SGR", "SGR_PIXELS"}
	styles := []string{"", "block", "underline", "bar"}
	blink := []string{"", "false", "true"}
	d.Modes = map[string]any{
		"insert": t.insertMode, "appCursor": t.dec.applicationCursorKeys, "appKeypad": t.dec.applicationKeypad,
		"paste": t.dec.bracketedPaste, "origin": t.dec.origin, "reverseWrap": t.dec.reverseWraparound,
		"focus": t.dec.sendFocus, "sync": t.dec.synchronizedOutput, "wrap": t.dec.wraparound,
		"cursorStyle": styles[t.dec.cursorStyle], "cursorBlink": blink[t.dec.cursorBlink],
		"hidden": t.cursorHidden, "mouse": protocols[t.mouseProtocol], "encoding": encodings[t.mouseEncoding],
		"convertEol": t.convertEol, "blinkOption": t.cursorBlinkOpt == 2,
	}
	d.Pen = attrKey(t.curAttr.fg, t.curAttr.bg, t.curAttr.ext, t) + fmt.Sprintf("/hidden-u%d:%s", (t.curAttr.ext.ext&extUnderlineStyle)>>26, colorKey(t.curAttr.ext.underlineColor()))
	var g []string
	for _, c := range t.gcharsets {
		g = append(g, charsetName(c))
	}
	d.Charset = fmt.Sprintf("%d|%s|%s", t.glevel, strings.Join(g, ","), charsetName(t.charset))
	d.Title, d.Icon = t.title, t.iconName
	d.Join = t.parser.precedingJoinState
	d.Palette = []string{}
	for i, c := range t.pal {
		if c.set {
			d.Palette = append(d.Palette, fmt.Sprintf("%d=%d,%d,%d", i, c.r, c.g, c.b))
		}
	}
	d.Wedged = t.wedged
	// In the ground state the last sequence's parameters are left over and
	// read by nothing: only a sequence under way is compared.
	d.Parser = "0"
	if t.parser.state != stGround {
		d.Parser = fmt.Sprintf("%d|%s|%d", t.parser.state, paramsArray(&t.parser.params), t.parser.collect)
	}
	return d
}

// shownDump is what shows of a terminal: its dump with each screen's list
// replaced by the rows xterm's renderer reads (row r is the slot at the
// list's base and r, past the list's end too; "-" where the slot holds no
// line), the list's length and base left out. The browser's spec makes the
// same from xterm.js (shownXterm). A written state whose notes are only of
// rows a list keeps out of view is judged on this.
func shownDump(t *Terminal) dump {
	d := dumpTerminal(t)
	for _, s := range []struct {
		b *buffer
		d *bufDump
	}{{t.normal, &d.Normal}, {t.alt, &d.Alt}} {
		s.d.Length, s.d.Ybase = 0, 0
		s.d.Lines = shownRows(t, s.b)
		// The saved cursor by the row a restore puts it on; the alternate
		// screen's while it is not up is read by no restore that what
		// shows leads to (entering it saves the normal screen's cursor).
		b := s.b
		s.d.Saved = fmt.Sprintf("%d,%d,%s,%s", min(b.savedX, t.cols-1), max(b.savedY-b.ybase, 0), attrKey(b.savedAttr.fg, b.savedAttr.bg&^bgHasExtended, extAttrs{}, nil), charsetName(b.savedCharset))
		if b == t.alt && t.active != t.alt {
			s.d.Saved = ""
		}
	}
	return d
}

func shownRows(t *Terminal, b *buffer) []string {
	if b.lines.length == 0 {
		// A screen not up holds no list (the alternate one): nothing shows.
		return []string{}
	}
	rows := make([]string, 0, t.rows)
	for r := 0; r < t.rows; r++ {
		if l := b.lines.get(b.ybase + r); l != nil && l != staleLine {
			// Cells past the width do not show.
			rows = append(rows, strings.Replace(lineKey(l, t.cols, t), "+hidden", "", 1))
		} else {
			rows = append(rows, "-")
		}
	}
	return rows
}

// restResizes says the steps after a cut resize the terminal.
func restResizes(steps []step) bool {
	for _, s := range steps {
		if s.Resize != nil {
			return true
		}
	}
	return false
}
