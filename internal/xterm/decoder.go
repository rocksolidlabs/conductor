package xterm

// Ported from xterm.js 6.0.0 src/common/input/TextDecoder.ts (Utf8ToUtf32):
// the app hands xterm the session's bytes as they come, and xterm keeps up to
// three bytes of a character cut between two writes. Its rules for a broken
// sequence are kept: a byte that does not continue it is read again as the
// start of the next, an overlong form, a surrogate and U+FEFF are dropped.

type utf8Decoder struct {
	interim [3]byte
}

func (d *utf8Decoder) decode(in []byte, out []rune) []rune {
	n := len(in)
	if n == 0 {
		return out
	}
	start := 0
	if d.interim[0] != 0 {
		discard := false
		cp := rune(d.interim[0])
		switch {
		case cp&0xE0 == 0xC0:
			cp &= 0x1F
		case cp&0xF0 == 0xE0:
			cp &= 0x0F
		default:
			cp &= 0x07
		}
		pos := 0
		for pos < 3 {
			pos++
			if pos >= 3 {
				// interim has 3 bytes; JS reads interim[3] as undefined (0).
				break
			}
			tmp := rune(d.interim[pos] & 0x3F)
			if tmp == 0 {
				break
			}
			cp = cp<<6 | tmp
		}
		typ := 4
		if d.interim[0]&0xE0 == 0xC0 {
			typ = 2
		} else if d.interim[0]&0xF0 == 0xE0 {
			typ = 3
		}
		missing := typ - pos
		for start < missing {
			if start >= n {
				return out
			}
			tmp := in[start]
			start++
			if tmp&0xC0 != 0x80 {
				start--
				discard = true
				break
			}
			if pos < 3 {
				d.interim[pos] = tmp
			}
			pos++
			cp = cp<<6 | rune(tmp&0x3F)
		}
		if !discard {
			switch typ {
			case 2:
				if cp < 0x80 {
					start--
				} else {
					out = append(out, cp)
				}
			case 3:
				if !(cp < 0x0800 || cp >= 0xD800 && cp <= 0xDFFF || cp == 0xFEFF) {
					out = append(out, cp)
				}
			default:
				if !(cp < 0x010000 || cp > 0x10FFFF) {
					out = append(out, cp)
				}
			}
		}
		d.interim = [3]byte{}
	}
	i := start
	for i < n {
		b1 := in[i]
		i++
		if b1 < 0x80 {
			out = append(out, rune(b1))
			for i < n && in[i] < 0x80 {
				out = append(out, rune(in[i]))
				i++
			}
			continue
		}
		switch {
		case b1 < 0x80:
			out = append(out, rune(b1))
		case b1&0xE0 == 0xC0:
			if i >= n {
				d.interim[0] = b1
				return out
			}
			b2 := in[i]
			i++
			if b2&0xC0 != 0x80 {
				i--
				continue
			}
			cp := rune(b1&0x1F)<<6 | rune(b2&0x3F)
			if cp < 0x80 {
				i--
				continue
			}
			out = append(out, cp)
		case b1&0xF0 == 0xE0:
			if i >= n {
				d.interim[0] = b1
				return out
			}
			b2 := in[i]
			i++
			if b2&0xC0 != 0x80 {
				i--
				continue
			}
			if i >= n {
				d.interim[0], d.interim[1] = b1, b2
				return out
			}
			b3 := in[i]
			i++
			if b3&0xC0 != 0x80 {
				i--
				continue
			}
			cp := rune(b1&0x0F)<<12 | rune(b2&0x3F)<<6 | rune(b3&0x3F)
			if cp < 0x0800 || cp >= 0xD800 && cp <= 0xDFFF || cp == 0xFEFF {
				continue
			}
			out = append(out, cp)
		case b1&0xF8 == 0xF0:
			if i >= n {
				d.interim[0] = b1
				return out
			}
			b2 := in[i]
			i++
			if b2&0xC0 != 0x80 {
				i--
				continue
			}
			if i >= n {
				d.interim[0], d.interim[1] = b1, b2
				return out
			}
			b3 := in[i]
			i++
			if b3&0xC0 != 0x80 {
				i--
				continue
			}
			if i >= n {
				d.interim[0], d.interim[1], d.interim[2] = b1, b2, b3
				return out
			}
			b4 := in[i]
			i++
			if b4&0xC0 != 0x80 {
				i--
				continue
			}
			cp := rune(b1&0x07)<<18 | rune(b2&0x3F)<<12 | rune(b3&0x3F)<<6 | rune(b4&0x3F)
			if cp < 0x010000 || cp > 0x10FFFF {
				continue
			}
			out = append(out, cp)
		}
	}
	return out
}

// pending is the bytes of a character cut at the end of the last write.
func (d *utf8Decoder) pending() []byte {
	var p []byte
	for _, b := range d.interim {
		if b == 0 {
			break
		}
		p = append(p, b)
	}
	return p
}
