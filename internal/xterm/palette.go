package xterm

import (
	"math"
	"strconv"
	"strings"
)

// Ported from xterm.js 6.0.0 src/common/InputHandler.ts (OSC 4, 10, 11, 12,
// 104, 110, 111, 112: setOrReportIndexedColor, _setOrReportSpecialColor,
// restoreIndexedColor, restoreFgColor, restoreBgColor, restoreCursorColor),
// src/common/input/XParseColor.ts (parseColor) and what the app's terminal
// does with the colour events (src/browser/CoreBrowserTerminal.ts
// _handleColorEvent, src/browser/services/ThemeService.ts restoreColor): a
// colour a program sets replaces the theme's until it is restored, and
// changes how every cell in that colour is drawn. Reports are answered by
// the viewers' terminals; the model answers nothing. A reset (RIS) keeps
// the colours, as xterm's does.

// The special colours' indices (SpecialColorIndex).
const (
	colorFg     = 256
	colorBg     = 257
	colorCursor = 258
	paletteSize = 259
)

// rgb is a colour a program set; set false is the theme's.
type rgb struct {
	set     bool
	r, g, b uint8
}

type palette [paletteSize]rgb

// oscColor runs the colour OSCs.
func (t *Terminal) oscColor(id int, data string) {
	switch id {
	case 4:
		slots := strings.Split(data, ";")
		for len(slots) > 1 {
			idx, spec := slots[0], slots[1]
			slots = slots[2:]
			if i, ok := colorIndex(idx); ok && spec != "?" {
				if c, ok := parseColor(spec); ok {
					t.pal[i] = c
				}
			}
		}
	case 10, 11, 12:
		offset := id - 10
		for _, s := range strings.Split(data, ";") {
			if offset >= 3 {
				break
			}
			if s != "?" {
				if c, ok := parseColor(s); ok {
					t.pal[colorFg+offset] = c
				}
			}
			offset++
		}
	case 104:
		if data == "" {
			for i := 0; i < 256; i++ {
				t.pal[i] = rgb{}
			}
			return
		}
		for _, s := range strings.Split(data, ";") {
			if i, ok := colorIndex(s); ok {
				t.pal[i] = rgb{}
			}
		}
	case 110, 111, 112:
		t.pal[colorFg+id-110] = rgb{}
	}
}

// colorIndex is /^\d+$/ and parseInt, within 0..255.
func colorIndex(s string) (int, bool) {
	if s == "" {
		return 0, false
	}
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
		if n < 1000 {
			n = n*10 + int(s[i]-'0')
		}
	}
	return n, n < 256
}

func isHex(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// jsRound is Math.round: halves go up.
func jsRound(v float64) int {
	f := math.Floor(v)
	if v-f >= 0.5 {
		f++
	}
	return int(f)
}

// parseColor is XParseColor.parseColor: rgb:R/G/B with 1 to 4 hex digits a
// channel (the same count each), or #RGB with 1 to 4 a channel.
func parseColor(data string) (rgb, bool) {
	if data == "" {
		return rgb{}, false
	}
	low := asciiLower(data)
	if strings.HasPrefix(low, "rgb:") {
		parts := strings.Split(low[4:], "/")
		if len(parts) != 3 {
			return rgb{}, false
		}
		n := len(parts[0])
		if n < 1 || n > 4 || len(parts[1]) != n || len(parts[2]) != n {
			return rgb{}, false
		}
		base := []float64{15, 255, 4095, 65535}[n-1]
		var out [3]uint8
		for i, p := range parts {
			if !isHex(p) {
				return rgb{}, false
			}
			v, _ := strconv.ParseUint(p, 16, 32)
			out[i] = uint8(jsRound(float64(v) / base * 255))
		}
		return rgb{set: true, r: out[0], g: out[1], b: out[2]}, true
	}
	if strings.HasPrefix(low, "#") {
		h := low[1:]
		if !isHex(h) || len(h) != 3 && len(h) != 6 && len(h) != 9 && len(h) != 12 {
			return rgb{}, false
		}
		adv := len(h) / 3
		var out [3]uint8
		for i := 0; i < 3; i++ {
			c, _ := strconv.ParseUint(h[adv*i:adv*i+adv], 16, 32)
			switch adv {
			case 1:
				c <<= 4
			case 3:
				c >>= 4
			case 4:
				c >>= 8
			}
			out[i] = uint8(c)
		}
		return rgb{set: true, r: out[0], g: out[1], b: out[2]}, true
	}
	return rgb{}, false
}

// asciiLower lowers A to Z (toLowerCase changes other letters too, none of
// them into what a colour spec reads).
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}
