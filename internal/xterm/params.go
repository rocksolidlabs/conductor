package xterm

// Ported from xterm.js 6.0.0 src/common/parser/Params.ts: at most 32
// parameters and 32 sub-parameters, each held at most 0x7FFFFFFF; digits
// past the 32nd parameter are dropped, as xterm drops them.

const (
	paramMaxValue     = 0x7FFFFFFF
	paramMaxLength    = 32
	paramMaxSubLength = 32
)

type params struct {
	params          [paramMaxLength]int32
	length          int
	sub             [paramMaxSubLength]int32
	subLength       int
	subIdx          [paramMaxLength]uint16
	rejectDigits    bool
	rejectSubDigits bool
	digitIsSub      bool
}

func (p *params) reset() {
	p.length, p.subLength = 0, 0
	p.rejectDigits, p.rejectSubDigits, p.digitIsSub = false, false, false
}

func (p *params) addParam(v int32) {
	p.digitIsSub = false
	if p.length >= paramMaxLength {
		p.rejectDigits = true
		return
	}
	p.subIdx[p.length] = uint16(p.subLength<<8 | p.subLength)
	p.params[p.length] = v
	p.length++
}

func (p *params) addSubParam(v int32) {
	p.digitIsSub = true
	if p.length == 0 {
		return
	}
	if p.rejectDigits || p.subLength >= paramMaxSubLength {
		p.rejectSubDigits = true
		return
	}
	p.sub[p.subLength] = v
	p.subLength++
	p.subIdx[p.length-1]++
}

func (p *params) hasSubParams(i int) bool {
	return int(p.subIdx[i]&0xFF)-int(p.subIdx[i]>>8) > 0
}

func (p *params) subParams(i int) []int32 {
	s, e := int(p.subIdx[i]>>8), int(p.subIdx[i]&0xFF)
	if e-s > 0 {
		return p.sub[s:e]
	}
	return nil
}

func (p *params) addDigit(v int32) {
	n := p.length
	if p.digitIsSub {
		n = p.subLength
	}
	if p.rejectDigits || n == 0 || p.digitIsSub && p.rejectSubDigits {
		return
	}
	store := p.params[:]
	if p.digitIsSub {
		store = p.sub[:]
	}
	cur := store[n-1]
	if cur != -1 {
		store[n-1] = int32(min(int64(cur)*10+int64(v), paramMaxValue))
	} else {
		store[n-1] = v
	}
}

// at is params.params[i] as a handler reads it: 0 past the end (a typed
// array's stale value there is the last sequence's; xterm's handlers read
// only within length or index 0, which addParam(0) always fills).
func (p *params) at(i int) int32 {
	if i < 0 || i >= paramMaxLength {
		return 0
	}
	return p.params[i]
}
