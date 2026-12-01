package xterm

// Ported from xterm.js 6.0.0 src/common/InputHandler.ts (charAttributes,
// _extractColor, _updateAttrColor, _processUnderline, _processSGR0): SGR
// with xterm's colour forms (38/48/58 with ";" or ":"), underline styles and
// xterm's quirks (SGR 59 sets the underline colour to RGB #FFFFFF, kept;
// SGR 100's second branch is dead, as in xterm).

func updateAttrColor(color uint32, mode, c1, c2, c3 int32) uint32 {
	switch mode {
	case 2:
		color |= attrCMRGB
		color &^= attrRGBMask
		color |= uint32(c1&255)<<16 | uint32(c2&255)<<8 | uint32(c3&255)
	case 5:
		color &^= attrCMMask | attrPColorMask
		color |= attrCMP256 | uint32(c1&0xff)
	}
	return color
}

func (t *Terminal) extractColor(p *params, pos int, a *attr) int {
	accu := [6]int32{0, 0, -1, 0, 0, 0}
	cSpace := 0
	advance := 0
	for {
		accu[advance+cSpace] = p.at(pos + advance)
		if p.hasSubParams(pos + advance) {
			sub := p.subParams(pos + advance)
			i := 0
			for {
				if accu[1] == 5 {
					cSpace = 1
				}
				// JS grows the array past its six slots; nothing reads there.
				if k := advance + i + 1 + cSpace; k < len(accu) {
					accu[k] = sub[i]
				}
				i++
				if !(i < len(sub) && i+advance+1+cSpace < len(accu)) {
					break
				}
			}
			break
		}
		if accu[1] == 5 && advance+cSpace >= 2 || accu[1] == 2 && advance+cSpace >= 5 {
			break
		}
		if accu[1] != 0 {
			cSpace = 1
		}
		advance++
		if !(advance+pos < p.length && advance+cSpace < len(accu)) {
			break
		}
	}
	for i := 2; i < len(accu); i++ {
		if accu[i] == -1 {
			accu[i] = 0
		}
	}
	switch accu[0] {
	case 38:
		a.fg = updateAttrColor(a.fg, accu[1], accu[3], accu[4], accu[5])
	case 48:
		a.bg = updateAttrColor(a.bg, accu[1], accu[3], accu[4], accu[5])
	case 58:
		a.ext.setUnderlineColor(updateAttrColor(a.ext.underlineColor(), accu[1], accu[3], accu[4], accu[5]))
	}
	return advance
}

func processUnderline(style int32, a *attr) {
	if style == -1 || style > 5 {
		style = 1
	}
	a.ext.setUnderlineStyle(uint32(style))
	a.fg |= fgUnderline
	if style == 0 {
		a.fg &^= fgUnderline
	}
	a.updateExtended()
}

func processSGR0(a *attr) {
	a.fg, a.bg = 0, 0
	a.ext.setUnderlineStyle(underlineNone)
	a.ext.ext &^= attrCMMask | attrRGBMask
	a.updateExtended()
}

func (t *Terminal) charAttributes(p *params) {
	a := &t.curAttr
	if p.length == 1 && p.params[0] == 0 {
		processSGR0(a)
		return
	}
	for i := 0; i < p.length; i++ {
		v := p.params[i]
		switch {
		case v >= 30 && v <= 37:
			a.fg &^= attrCMMask | attrPColorMask
			a.fg |= attrCMP16 | uint32(v-30)
		case v >= 40 && v <= 47:
			a.bg &^= attrCMMask | attrPColorMask
			a.bg |= attrCMP16 | uint32(v-40)
		case v >= 90 && v <= 97:
			a.fg &^= attrCMMask | attrPColorMask
			a.fg |= attrCMP16 | uint32(v-90) | 8
		case v >= 100 && v <= 107:
			a.bg &^= attrCMMask | attrPColorMask
			a.bg |= attrCMP16 | uint32(v-100) | 8
		case v == 0:
			processSGR0(a)
		case v == 1:
			a.fg |= fgBold
		case v == 3:
			a.bg |= bgItalic
		case v == 4:
			a.fg |= fgUnderline
			style := int32(underlineSingle)
			if p.hasSubParams(i) {
				style = p.subParams(i)[0]
			}
			processUnderline(style, a)
		case v == 5:
			a.fg |= fgBlink
		case v == 7:
			a.fg |= fgInverse
		case v == 8:
			a.fg |= fgInvisible
		case v == 9:
			a.fg |= fgStrikethrough
		case v == 2:
			a.bg |= bgDim
		case v == 21:
			processUnderline(underlineDouble, a)
		case v == 22:
			a.fg &^= fgBold
			a.bg &^= bgDim
		case v == 23:
			a.bg &^= bgItalic
		case v == 24:
			a.fg &^= fgUnderline
			processUnderline(underlineNone, a)
		case v == 25:
			a.fg &^= fgBlink
		case v == 27:
			a.fg &^= fgInverse
		case v == 28:
			a.fg &^= fgInvisible
		case v == 29:
			a.fg &^= fgStrikethrough
		case v == 39:
			a.fg &^= attrCMMask | attrRGBMask
		case v == 49:
			a.bg &^= attrCMMask | attrRGBMask
		case v == 38 || v == 48 || v == 58:
			i += t.extractColor(p, i, a)
		case v == 53:
			a.bg |= bgOverline
		case v == 55:
			a.bg &^= bgOverline
		case v == 59:
			a.ext.setUnderlineColor(0xFFFFFFFF)
			a.updateExtended()
		}
	}
}
