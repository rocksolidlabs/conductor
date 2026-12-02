package xterm

import (
	"fmt"
	"strings"
)

// The writer's first and last bytes (serialize.go says what it is for).

// preamble writes what an xterm.js the page has reset keeps from before and
// a fresh one does not have: the cursor shown, newline mode off, the colours
// a program set put back, the title and icon name (written whatever they
// are). On a fresh terminal each is what it already has.
func (w *writer) preamble() {
	t := w.t
	if !t.cursorHidden {
		w.csi("?25h")
	}
	if !t.convertEol {
		w.csi("20l")
	}
	w.b.WriteString("\x1b]104\x1b\\\x1b]110\x1b\\\x1b]111\x1b\\\x1b]112\x1b\\")
	w.titles()
}

func (w *writer) titles() {
	t := w.t
	if t.title == t.iconName {
		w.b.WriteString("\x1b]0;" + t.title + "\x1b\\")
		return
	}
	w.b.WriteString("\x1b]2;" + t.title + "\x1b\\\x1b]1;" + t.iconName + "\x1b\\")
}

// palette writes the colours a program set.
func (w *writer) palette() {
	t := w.t
	var idx strings.Builder
	for i := 0; i < 256; i++ {
		if c := t.pal[i]; c.set {
			fmt.Fprintf(&idx, ";%d;rgb:%02x/%02x/%02x", i, c.r, c.g, c.b)
		}
	}
	if idx.Len() > 0 {
		w.b.WriteString("\x1b]4" + idx.String() + "\x1b\\")
	}
	for i := colorFg; i <= colorCursor; i++ {
		if c := t.pal[i]; c.set {
			fmt.Fprintf(&w.b, "\x1b]%d;rgb:%02x/%02x/%02x\x1b\\", 10+i-colorFg, c.r, c.g, c.b)
		}
	}
}

// modes writes the modes that neither move the cursor nor change the pen.
func (w *writer) modes() {
	t := w.t
	var m []string
	add := func(on bool, s string) {
		if on {
			m = append(m, s)
		}
	}
	add(t.dec.applicationCursorKeys, "?1h")
	add(t.dec.applicationKeypad, "?66h")
	add(t.dec.bracketedPaste, "?2004h")
	add(t.convertEol, "20h")
	add(t.dec.reverseWraparound, "?45h")
	add(t.dec.sendFocus, "?1004h")
	add(!t.dec.wraparound, "?7l")
	add(t.cursorHidden, "?25l")
	add(t.cursorBlinkOpt == 2, "?12h")
	add(t.cursorBlinkOpt == 1, "?12l")
	switch t.mouseProtocol {
	case mouseX10:
		m = append(m, "?9h")
	case mouseVT200:
		m = append(m, "?1000h")
	case mouseDrag:
		m = append(m, "?1002h")
	case mouseAny:
		m = append(m, "?1003h")
	}
	switch t.mouseEncoding {
	case encSGR:
		m = append(m, "?1006h")
	case encSGRPixels:
		m = append(m, "?1016h")
	}
	switch {
	case t.dec.cursorStyle != shapeNone:
		v := 2 * t.dec.cursorStyle
		if t.dec.cursorBlink == 2 {
			v--
		}
		m = append(m, itoa(v)+" q")
	case t.dec.cursorBlink != 0:
		// A shape past 6 sets the blink alone.
		m = append(m, map[tri]string{1: "8 q", 2: "7 q"}[t.dec.cursorBlink])
	}
	add(t.dec.synchronizedOutput, "?2026h")
	for _, s := range m {
		w.csi(s)
	}
	w.palette()
}

// finish writes, after the screens, everything else: origin mode, the
// modes, the character sets, the pen, insert mode, the cursor (past the last
// column, or with the character a mark that comes next joins), and the
// sequence or character the stream was cut in.
func (w *writer) finish() {
	t := w.t
	b := t.active
	w.late = true
	if t.wedged {
		w.note("a write that threw in xterm, after which it parses nothing")
	}
	for _, o := range t.over {
		w.note("over the model's bound: " + o)
	}
	w.checkMarks()
	if t.alt.lines.maxLength != t.rows {
		// xterm sizes the alternate screen's list only while it holds
		// lines: made smaller while not up, it keeps room for more rows,
		// and scrolls into them when next up. A fresh one has the room of
		// its rows.
		w.note(noteAltRoom)
	}
	if t.dec.origin {
		w.csi("?6h")
		w.origin = true
		w.x, w.row = 0, b.scrollTop
		if b.y < b.scrollTop || b.y > b.scrollBottom {
			w.note("the cursor outside the region under origin mode")
		}
	}
	w.modes()
	join := t.parser.precedingJoinState
	pending := b.x >= t.cols
	consistent := t.charset == t.gcharsets[t.glevel]
	pen := t.curAttr
	restore := !natural(pen) || !consistent
	if pending && join == 0 {
		// The cursor waits past the last column after something that was
		// not a print: the last character printed again (the character
		// sets not yet designated), then the rest, which ends the join.
		if restore {
			w.note("a pen or character set only a restored cursor makes, with the cursor past the last column")
		}
		w.cursorTo(b, b.x, b.y)
		w.b.WriteByte(0)
		w.charsets()
		w.setPen(pen)
		w.insertMode()
		w.pending()
		return
	}
	if restore {
		w.restoreFinal(pen, consistent)
	} else {
		w.charsets()
		w.setPen(pen)
	}
	if join == 0 {
		w.insertMode()
		w.position(b, b.x, b.y)
		w.pending()
		return
	}
	// The last thing was a print: a mark that comes next joins its
	// character. That character printed again last, with the pen (nothing
	// changed it since), gives the fresh terminal the same.
	w.joinCell(b, join)
	w.pending()
}

// position puts the cursor at (x, y) under origin mode as the terminal has it.
func (w *writer) position(_ *buffer, x, y int) {
	w.cup(x, y)
}

func (w *writer) insertMode() {
	if w.t.insertMode {
		w.csi("4h")
	}
}

// charsets designates G0 to G3 and shifts to the level the terminal has.
func (w *writer) charsets() {
	t := w.t
	for g, cs := range t.gcharsets {
		if cs != nil {
			w.b.WriteString("\x1b" + string("()*+"[g]) + string(charsetKey(cs)))
		}
	}
	switch t.glevel {
	case 1:
		w.b.WriteByte(0x0e)
	case 2:
		w.b.WriteString("\x1bn")
	case 3:
		w.b.WriteString("\x1bo")
	}
}

// restoreFinal makes the final pen or character set that only a restored
// cursor makes, from the active screen's own saved cursor: the extended
// attributes and the link set first, the cursor restored (colours and flags,
// the extended bit among them, and the character set), then the colours and
// flags SGR sets without touching the extended bit made the pen's. The saved
// pen must have the pen's extended bit and underline flag (only SGRs that
// recompute the extended bit set the flag).
func (w *writer) restoreFinal(pen attr, consistent bool) {
	t := w.t
	b := t.active
	saved := attr{fg: b.savedAttr.fg, bg: b.savedAttr.bg}
	natPen := natural(pen)
	if !natPen && (saved.bg&bgHasExtended != pen.bg&bgHasExtended || saved.fg&fgUnderline != pen.fg&fgUnderline) {
		w.note("a pen only a restored cursor makes, other than the saved one")
		w.charsets()
		return
	}
	if !consistent && b.savedCharset != t.charset {
		w.note("a character set only a restored cursor makes, other than the saved one")
	}
	w.charsets()
	if !natPen {
		ext := "0"
		if st := (pen.ext.ext & extUnderlineStyle) >> 26; st != 0 {
			ext += ";4:" + itoa(int(st))
		}
		if uc := pen.ext.underlineColor(); uc&attrCMMask != 0 {
			if uc&attrCMMask == attrCMP16 {
				w.note("an underline colour of the 16 colours")
			}
			ext += colorSGR(uc, 0, 0, 58)
		}
		w.csi(ext + "m")
		w.setURL(pen.ext.urlID)
	}
	w.b.WriteString("\x1b8")
	w.x = -1
	if consistent && b.savedCharset != t.charset {
		// The restore set the saved set: shift again.
		w.b.WriteString([]string{"\x0f", "\x0e", "\x1bn", "\x1bo"}[t.glevel])
	}
	if natPen {
		w.pen = attr{fg: ^uint32(0)}
		w.setPen(pen)
		return
	}
	// Colours and flags by the SGRs that leave the extended bit alone.
	s := "22;23;25;27;28;29;55;39;49" + colorSGR(pen.fg, 30, 90, 38) + colorSGR(pen.bg, 40, 100, 48)
	for _, f := range [...]struct {
		on   bool
		code string
	}{
		{pen.fg&fgBold != 0, ";1"}, {pen.bg&bgDim != 0, ";2"}, {pen.bg&bgItalic != 0, ";3"},
		{pen.fg&fgBlink != 0, ";5"}, {pen.fg&fgInverse != 0, ";7"}, {pen.fg&fgInvisible != 0, ";8"},
		{pen.fg&fgStrikethrough != 0, ";9"}, {pen.bg&bgOverline != 0, ";53"},
	} {
		if f.on {
			s += f.code
		}
	}
	w.csi(s + "m")
	if pen.bg&bgProtected != saved.bg&bgProtected {
		w.csi(map[bool]string{true: "1", false: "0"}[pen.bg&bgProtected != 0] + "\"q")
	}
	w.pen = pen
	w.pen.ext.urlID = 0
	if w.penURL > 0 {
		w.pen.ext.urlID = uint32(w.penURL)
	} else if w.penURL == urlDead {
		w.pen.ext.urlID = deadMark
	}
}

// joinCell prints again the character the cursor follows, which a mark that
// comes next joins, through the character sets as they are, and sets insert
// mode where the terminal has it.
func (w *writer) joinCell(b *buffer, join uint32) {
	t := w.t
	wd := int(propWidth(join))
	c := b.x - wd
	l := w.shown(b, b.ybase+b.y)
	if c < 0 || c >= t.cols || cellKind(l, c) != kContent || l.getWidth(c) != wd {
		w.note("a character to join that the cursor has left")
		w.insertMode()
		w.position(b, min(b.x, t.cols-1), b.y)
		return
	}
	if !sameLookLink(cellAttr(l, c), asCell(t.curAttr)) {
		// Printed again it would take the pen (a growth into a full list
		// moves the lines under the cursor, xterm's own): the cell is kept
		// as it shows, and the join let go.
		w.note("a character to join with another pen than the pen")
		w.insertMode()
		w.position(b, b.x, b.y)
		return
	}
	s, _, ok := cellText(l, c)
	if !ok {
		w.note("a cell whose characters print would not give its width")
	}
	src, ok := throughCharset(s, t.charset)
	if !ok {
		w.note("a character to join under a character set that maps another onto it")
	}
	var j uint32
	for _, r := range s {
		j = charProperties(r, j)
	}
	if j != join {
		w.note("a character to join whose print gives another join")
	}
	w.position(b, c, b.y)
	if t.insertMode {
		// Under insert mode the print inserts: the cell is deleted first (DCH
		// of its width fills the line's end), so that the print puts it back
		// and pushes that fill out of the line. Where a wide character's half
		// meets the cells either step clears, it would not.
		if insertRestores(l, c, wd, t.cols) {
			w.csiN(wd, 'P')
		} else {
			w.note("a character to join printed again under insert mode")
		}
		w.insertMode()
	}
	w.print(src)
}

// insertRestores says deleting the wd cells at c and printing them again
// under insert mode leaves line l as it is: no wide character's half where
// DCH, ICH or the insert's print clears one (the cell before c, the cell
// after the deleted ones, the line's last cell and the screen's).
func insertRestores(l *line, c, wd, cols int) bool {
	if c > 0 && l.getWidth(c-1) == 2 {
		return false
	}
	if e := c + wd; e < l.length && l.getWidth(e) == 0 && !l.hasContent(e) {
		return false
	}
	return l.getWidth(l.length-1) != 2 && l.getWidth(cols-1) != 2
}

// throughCharset is what to print for s to reach the cell under cs: a
// character the set maps is reached through the key that maps to it.
func throughCharset(s string, cs *charset) (string, bool) {
	if cs == nil {
		return s, true
	}
	var out strings.Builder
	for _, r := range s {
		if r >= 127 {
			out.WriteRune(r)
			continue
		}
		if _, mapped := (*cs)[r]; !mapped {
			out.WriteRune(r)
			continue
		}
		found := false
		for k, v := range *cs {
			if v == r && k < 127 {
				out.WriteRune(k)
				found = true
				break
			}
		}
		if !found {
			return s, false
		}
	}
	return out.String(), true
}

// pending writes what the stream was cut in: the sequence the parser is in
// (made again from its state, the parameters and intermediates a C1 string
// start keeps from before among it) and the bytes of a character not yet
// whole.
func (w *writer) pending() {
	p := &w.t.parser
	trivial := p.params.length == 1 && p.params.params[0] == 0 && !p.params.hasSubParams(0) && !p.params.rejectDigits && !p.params.rejectSubDigits
	prefix, inter := splitCollect(p.collect)
	// head reaches the parser's parameters and collected bytes in the
	// CSI or ESC state they were collected in.
	head := func() {
		switch {
		case trivial && prefix == 0:
			w.b.WriteString("\x1b")
			w.collected(inter)
		default:
			w.b.WriteString("\x1b[")
			if prefix != 0 {
				w.b.WriteByte(prefix)
			}
			w.b.WriteString(paramsText(&p.params))
			w.collected(inter)
		}
	}
	// c1 starts a string from where head left the parser, keeping what it
	// collected (a C1 string start clears nothing).
	c1 := func(code rune, esc string) {
		if trivial && p.collect == 0 {
			w.b.WriteString(esc)
			return
		}
		head()
		w.b.WriteString(string(code))
	}
	dcs := func() {
		w.b.WriteString("\x1bP")
		if prefix != 0 {
			w.b.WriteByte(prefix)
		}
		w.b.WriteString(paramsText(&p.params))
		w.collected(inter)
		if prefix == 0 && inter == 0 && trivial && p.state == stDCSParam {
			w.b.WriteByte('0')
		}
	}
	switch p.state {
	case stGround:
	case stEscape:
		w.b.WriteString("\x1b")
	case stEscapeIntermediate:
		w.b.WriteString("\x1b")
		w.collected(p.collect)
	case stCSIEntry:
		w.b.WriteString("\x1b[")
	case stCSIParam, stCSIIntermediate:
		w.b.WriteString("\x1b[")
		if prefix != 0 {
			w.b.WriteByte(prefix)
		}
		w.b.WriteString(paramsText(&p.params))
		w.collected(inter)
		if prefix == 0 && inter == 0 && trivial {
			// A first parameter of 0 typed: the parser is past the entry.
			w.b.WriteByte('0')
		}
	case stCSIIgnore:
		w.b.WriteString("\x1b[")
		if prefix != 0 {
			w.b.WriteByte(prefix)
		}
		w.b.WriteString(paramsText(&p.params))
		w.collected(inter)
		w.ignore(trivial && prefix == 0, inter)
	case stSOSPMAPCString:
		c1(0x98, "\x1bX")
	case stOSCString:
		c1(0x9d, "\x1b]")
		if p.oscID >= 0 {
			w.b.WriteString(itoa(p.oscID))
		}
		switch {
		case p.oscOver:
			// The model let the string's payload go: written again, the rest
			// alone would be read as the whole (a question mark a query). A
			// letter in its number aborts the string: xterm takes the rest of
			// it to its end and dispatches nothing.
			w.b.WriteByte('x')
			w.note(noteStringCut)
		case p.oscState == oscPayload:
			w.b.WriteString(";" + string(p.oscData))
		case p.oscState == oscAbort:
			w.print("x")
		}
	case stDCSEntry:
		w.b.WriteString("\x1bP")
	case stDCSParam, stDCSIntermediate:
		dcs()
	case stDCSIgnore:
		dcs()
		w.ignore(trivial && prefix == 0, inter)
	case stDCSPassthrough:
		// The final the string was hooked with answers only (DECRQSS): any
		// final with no handler holds the same state.
		dcs()
		w.b.WriteByte('p')
	}
	w.b.Write(w.t.decoder.pending())
}

// ignore writes the byte that puts a CSI or DCS the parameters and
// intermediates were written for into its ignore state: a parameter byte
// after an intermediate, else a prefix byte after the parameters. With
// nothing written yet a prefix byte would be the sequence's prefix, so a
// first parameter of 0 goes before it.
func (w *writer) ignore(nothingYet bool, inter uint32) {
	switch {
	case inter != 0:
		w.b.WriteByte('0')
	case nothingYet:
		w.b.WriteString("0<")
	default:
		w.b.WriteByte('<')
	}
}

func (w *writer) collected(c uint32) {
	var bs []byte
	for ; c != 0; c >>= 8 {
		bs = append([]byte{byte(c)}, bs...)
	}
	w.b.Write(bs)
}

// splitCollect separates a CSI's prefix (one of < = > ?, collected first)
// from its intermediates.
func splitCollect(c uint32) (byte, uint32) {
	var bs []byte
	for v := c; v != 0; v >>= 8 {
		bs = append([]byte{byte(v)}, bs...)
	}
	if len(bs) > 0 && bs[0] >= 0x3c && bs[0] <= 0x3f {
		var rest uint32
		for _, b := range bs[1:] {
			rest = rest<<8 | uint32(b)
		}
		return bs[0], rest
	}
	return 0, c
}

// paramsText writes parameters that a parser reading them reaches the same
// params with: each value (held at its bound), its sub-parameters (":" for
// one with no digits yet), and one more separator where digits were refused,
// where it leaves a digit that follows going where it went in the stream.
// Sub-parameters refused before the last parameter began (it has none, and
// digits go to it) are refused again by a ":" before that parameter, past
// the sub-parameters stored: one at the end would make the digits that
// follow sub-parameters, and refuse them.
func paramsText(p *params) string {
	var s strings.Builder
	refusedBefore := p.rejectSubDigits && !p.digitIsSub && !p.rejectDigits && p.length >= 2
	for i := 0; i < p.length; i++ {
		if i > 0 {
			s.WriteByte(';')
		}
		if v := p.params[i]; v != 0 {
			s.WriteString(itoa(int(v)))
		}
		for _, sv := range p.subParams(i) {
			s.WriteByte(':')
			if sv >= 0 {
				s.WriteString(itoa(int(sv)))
			}
		}
		if refusedBefore && i == p.length-2 {
			s.WriteByte(':')
		}
	}
	if p.rejectDigits {
		s.WriteByte(';')
	}
	if p.rejectSubDigits && !refusedBefore {
		s.WriteByte(':')
	}
	return s.String()
}
