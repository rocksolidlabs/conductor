package xterm

// Ported from xterm.js 6.0.0 src/common/buffer/Constants.ts,
// src/common/buffer/AttributeData.ts and src/common/buffer/CellData.ts: a
// cell is three 32-bit words (content, fg, bg) packed as xterm packs them,
// with side tables for combined characters and extended attributes.

// Content word.
const (
	contentCodepointMask = 0x1FFFFF
	contentIsCombined    = 0x200000
	contentHasContent    = 0x3FFFFF
	contentWidthMask     = 0xC00000
	contentWidthShift    = 22
)

// Colour bits of fg and bg (and of an underline colour).
const (
	attrPColorMask = 0xFF
	attrCMMask     = 0x3000000
	attrCMDefault  = 0
	attrCMP16      = 0x1000000
	attrCMP256     = 0x2000000
	attrCMRGB      = 0x3000000
	attrRGBMask    = 0xFFFFFF
)

// Flags of fg.
const (
	fgInverse       = 0x4000000
	fgBold          = 0x8000000
	fgUnderline     = 0x10000000
	fgBlink         = 0x20000000
	fgInvisible     = 0x40000000
	fgStrikethrough = 0x80000000
)

// Flags of bg.
const (
	bgItalic      = 0x4000000
	bgDim         = 0x8000000
	bgHasExtended = 0x10000000
	bgProtected   = 0x20000000
	bgOverline    = 0x40000000
)

// Extended attributes' word.
const (
	extUnderlineStyle = 0x1C000000
)

// Underline styles.
const (
	underlineNone   = 0
	underlineSingle = 1
	underlineDouble = 2
	underlineDashed = 5
)

// extAttrs is xterm's ExtendedAttrs. xterm shares these objects between the
// pen and the cells, and clones one before every change, so a value here is
// the same thing.
type extAttrs struct {
	ext   uint32
	urlID uint32
}

func (e extAttrs) underlineStyle() uint32 {
	if e.urlID != 0 {
		return underlineDashed
	}
	return (e.ext & extUnderlineStyle) >> 26
}

func (e *extAttrs) setUnderlineStyle(v uint32) {
	e.ext &^= extUnderlineStyle
	e.ext |= (v << 26) & extUnderlineStyle
}

func (e extAttrs) underlineColor() uint32 { return e.ext & (attrCMMask | attrRGBMask) }

func (e *extAttrs) setUnderlineColor(v uint32) {
	e.ext &^= attrCMMask | attrRGBMask
	e.ext |= v & (attrCMMask | attrRGBMask)
}

func (e extAttrs) isEmpty() bool { return e.underlineStyle() == underlineNone && e.urlID == 0 }

// attr is xterm's AttributeData: the pen, a saved pen, an erase's attributes.
type attr struct {
	fg, bg uint32
	ext    extAttrs
}

func (a *attr) updateExtended() {
	if a.ext.isEmpty() {
		a.bg &^= bgHasExtended
	} else {
		a.bg |= bgHasExtended
	}
}

// cell is xterm's CellData.
type cell struct {
	content  uint32
	fg, bg   uint32
	ext      extAttrs
	combined string
}

// nullCell is a fresh line's cell: no character, width 1.
func nullCellWith(a attr) cell {
	return cell{content: 1 << contentWidthShift, fg: a.fg, bg: a.bg, ext: a.ext}
}
