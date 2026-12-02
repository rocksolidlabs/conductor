package xterm

// Ported from xterm.js 6.0.0 src/common/parser/EscapeSequenceParser.ts (the
// VT500 transition table and the parse loop), src/common/parser/Constants.ts
// and src/common/parser/OscParser.ts. The parser reads code points, as
// xterm's does after decoding: every code point from U+00A0 up reads as
// U+00A0 in the table. No handler is asynchronous here, so the parse stack
// xterm keeps for those is not needed.

const (
	stGround = iota
	stEscape
	stEscapeIntermediate
	stCSIEntry
	stCSIParam
	stCSIIntermediate
	stCSIIgnore
	stSOSPMAPCString
	stOSCString
	stDCSEntry
	stDCSParam
	stDCSIgnore
	stDCSIntermediate
	stDCSPassthrough
)

const (
	acIgnore = iota
	acError
	acPrint
	acExecute
	acOSCStart
	acOSCPut
	acOSCEnd
	acCSIDispatch
	acParam
	acCollect
	acESCDispatch
	acClear
	acDCSHook
	acDCSPut
	acDCSUnhook
)

const nonASCIIPrintable = 0xA0

// transitions is VT500_TRANSITION_TABLE: (state << 8 | code) to action << 4
// | next state.
var transitions = func() *[4095]uint8 {
	var t [4095]uint8
	set := func(code, state, action, next int) { t[state<<8|code] = uint8(action<<4 | next) }
	many := func(codes []int, state, action, next int) {
		for _, c := range codes {
			set(c, state, action, next)
		}
	}
	r := func(from, to int) []int {
		var out []int
		for i := from; i < to; i++ {
			out = append(out, i)
		}
		return out
	}
	printables := r(0x20, 0x7f)
	executables := append(r(0x00, 0x18), 0x19)
	executables = append(executables, r(0x1c, 0x20)...)
	for i := range t {
		t[i] = acError << 4 // to GROUND, state 0
	}
	many(printables, stGround, acPrint, stGround)
	for s := stGround; s <= stDCSPassthrough; s++ {
		many([]int{0x18, 0x1a, 0x99, 0x9a}, s, acExecute, stGround)
		many(r(0x80, 0x90), s, acExecute, stGround)
		many(r(0x90, 0x98), s, acExecute, stGround)
		set(0x9c, s, acIgnore, stGround)
		set(0x1b, s, acClear, stEscape)
		set(0x9d, s, acOSCStart, stOSCString)
		many([]int{0x98, 0x9e, 0x9f}, s, acIgnore, stSOSPMAPCString)
		set(0x9b, s, acClear, stCSIEntry)
		set(0x90, s, acClear, stDCSEntry)
	}
	many(executables, stGround, acExecute, stGround)
	many(executables, stEscape, acExecute, stEscape)
	set(0x7f, stEscape, acIgnore, stEscape)
	many(executables, stOSCString, acIgnore, stOSCString)
	many(executables, stCSIEntry, acExecute, stCSIEntry)
	set(0x7f, stCSIEntry, acIgnore, stCSIEntry)
	many(executables, stCSIParam, acExecute, stCSIParam)
	set(0x7f, stCSIParam, acIgnore, stCSIParam)
	many(executables, stCSIIgnore, acExecute, stCSIIgnore)
	many(executables, stCSIIntermediate, acExecute, stCSIIntermediate)
	set(0x7f, stCSIIntermediate, acIgnore, stCSIIntermediate)
	many(executables, stEscapeIntermediate, acExecute, stEscapeIntermediate)
	set(0x7f, stEscapeIntermediate, acIgnore, stEscapeIntermediate)
	set(0x5d, stEscape, acOSCStart, stOSCString)
	many(printables, stOSCString, acOSCPut, stOSCString)
	set(0x7f, stOSCString, acOSCPut, stOSCString)
	many([]int{0x9c, 0x1b, 0x18, 0x1a, 0x07}, stOSCString, acOSCEnd, stGround)
	many(r(0x1c, 0x20), stOSCString, acIgnore, stOSCString)
	many([]int{0x58, 0x5e, 0x5f}, stEscape, acIgnore, stSOSPMAPCString)
	many(printables, stSOSPMAPCString, acIgnore, stSOSPMAPCString)
	many(executables, stSOSPMAPCString, acIgnore, stSOSPMAPCString)
	set(0x9c, stSOSPMAPCString, acIgnore, stGround)
	set(0x7f, stSOSPMAPCString, acIgnore, stSOSPMAPCString)
	set(0x5b, stEscape, acClear, stCSIEntry)
	many(r(0x40, 0x7f), stCSIEntry, acCSIDispatch, stGround)
	many(r(0x30, 0x3c), stCSIEntry, acParam, stCSIParam)
	many([]int{0x3c, 0x3d, 0x3e, 0x3f}, stCSIEntry, acCollect, stCSIParam)
	many(r(0x30, 0x3c), stCSIParam, acParam, stCSIParam)
	many(r(0x40, 0x7f), stCSIParam, acCSIDispatch, stGround)
	many([]int{0x3c, 0x3d, 0x3e, 0x3f}, stCSIParam, acIgnore, stCSIIgnore)
	many(r(0x20, 0x40), stCSIIgnore, acIgnore, stCSIIgnore)
	set(0x7f, stCSIIgnore, acIgnore, stCSIIgnore)
	many(r(0x40, 0x7f), stCSIIgnore, acIgnore, stGround)
	many(r(0x20, 0x30), stCSIEntry, acCollect, stCSIIntermediate)
	many(r(0x20, 0x30), stCSIIntermediate, acCollect, stCSIIntermediate)
	many(r(0x30, 0x40), stCSIIntermediate, acIgnore, stCSIIgnore)
	many(r(0x40, 0x7f), stCSIIntermediate, acCSIDispatch, stGround)
	many(r(0x20, 0x30), stCSIParam, acCollect, stCSIIntermediate)
	many(r(0x20, 0x30), stEscape, acCollect, stEscapeIntermediate)
	many(r(0x20, 0x30), stEscapeIntermediate, acCollect, stEscapeIntermediate)
	many(r(0x30, 0x7f), stEscapeIntermediate, acESCDispatch, stGround)
	many(r(0x30, 0x50), stEscape, acESCDispatch, stGround)
	many(r(0x51, 0x58), stEscape, acESCDispatch, stGround)
	many([]int{0x59, 0x5a, 0x5c}, stEscape, acESCDispatch, stGround)
	many(r(0x60, 0x7f), stEscape, acESCDispatch, stGround)
	set(0x50, stEscape, acClear, stDCSEntry)
	many(executables, stDCSEntry, acIgnore, stDCSEntry)
	set(0x7f, stDCSEntry, acIgnore, stDCSEntry)
	many(r(0x1c, 0x20), stDCSEntry, acIgnore, stDCSEntry)
	many(r(0x20, 0x30), stDCSEntry, acCollect, stDCSIntermediate)
	many(r(0x30, 0x3c), stDCSEntry, acParam, stDCSParam)
	many([]int{0x3c, 0x3d, 0x3e, 0x3f}, stDCSEntry, acCollect, stDCSParam)
	many(executables, stDCSIgnore, acIgnore, stDCSIgnore)
	many(r(0x20, 0x80), stDCSIgnore, acIgnore, stDCSIgnore)
	many(r(0x1c, 0x20), stDCSIgnore, acIgnore, stDCSIgnore)
	many(executables, stDCSParam, acIgnore, stDCSParam)
	set(0x7f, stDCSParam, acIgnore, stDCSParam)
	many(r(0x1c, 0x20), stDCSParam, acIgnore, stDCSParam)
	many(r(0x30, 0x3c), stDCSParam, acParam, stDCSParam)
	many([]int{0x3c, 0x3d, 0x3e, 0x3f}, stDCSParam, acIgnore, stDCSIgnore)
	many(r(0x20, 0x30), stDCSParam, acCollect, stDCSIntermediate)
	many(executables, stDCSIntermediate, acIgnore, stDCSIntermediate)
	set(0x7f, stDCSIntermediate, acIgnore, stDCSIntermediate)
	many(r(0x1c, 0x20), stDCSIntermediate, acIgnore, stDCSIntermediate)
	many(r(0x20, 0x30), stDCSIntermediate, acCollect, stDCSIntermediate)
	many(r(0x30, 0x40), stDCSIntermediate, acIgnore, stDCSIgnore)
	many(r(0x40, 0x7f), stDCSIntermediate, acDCSHook, stDCSPassthrough)
	many(r(0x40, 0x7f), stDCSParam, acDCSHook, stDCSPassthrough)
	many(r(0x40, 0x7f), stDCSEntry, acDCSHook, stDCSPassthrough)
	many(executables, stDCSPassthrough, acDCSPut, stDCSPassthrough)
	many(printables, stDCSPassthrough, acDCSPut, stDCSPassthrough)
	set(0x7f, stDCSPassthrough, acIgnore, stDCSPassthrough)
	many([]int{0x1b, 0x9c, 0x18, 0x1a}, stDCSPassthrough, acDCSUnhook, stGround)
	set(nonASCIIPrintable, stGround, acPrint, stGround)
	set(nonASCIIPrintable, stOSCString, acOSCPut, stOSCString)
	set(nonASCIIPrintable, stCSIIgnore, acIgnore, stCSIIgnore)
	set(nonASCIIPrintable, stDCSIgnore, acIgnore, stDCSIgnore)
	set(nonASCIIPrintable, stDCSPassthrough, acDCSPut, stDCSPassthrough)
	return &t
}()

// OSC sub-parser states (OscParser.ts).
const (
	oscStart = iota
	oscID
	oscPayload
	oscAbort
)

// maxOSCData bounds what an OSC string the model reads keeps (a title, a
// link's id and address). xterm keeps up to 10,000,000 characters; a string
// past this bound is read as xterm reads one past its own: dropped.
const maxOSCData = 8 << 10

// maxOSCID saturates an OSC's number: xterm has handlers up to 112.
const maxOSCID = 1 << 20

type parser struct {
	state              int
	params             params
	collect            uint32
	precedingJoinState uint32

	oscState int
	oscID    int
	oscData  []rune
	oscOver  bool
}

func (p *parser) reset() {
	p.state = stGround
	p.oscReset()
	p.params.reset()
	p.params.addParam(0)
	p.collect = 0
	p.precedingJoinState = 0
}

func (p *parser) oscReset() {
	p.oscState = oscStart
	p.oscID = -1
	p.oscData = p.oscData[:0]
	p.oscOver = false
}

func (p *parser) clear() {
	p.params.reset()
	p.params.addParam(0)
	p.collect = 0
}

// parse feeds code points through the table, calling t's handlers.
func (t *Terminal) parse(data []rune) {
	p := &t.parser
	n := len(data)
	for i := 0; i < n; i++ {
		code := data[i]
		k := code
		if k >= nonASCIIPrintable {
			k = nonASCIIPrintable
		}
		tr := transitions[p.state<<8|int(k)]
		switch tr >> 4 {
		case acPrint:
			j := i + 1
			for ; j < n; j++ {
				c := data[j]
				if c < 0x20 || c > 0x7e && c < nonASCIIPrintable {
					break
				}
			}
			t.print(data, i, j)
			i = j - 1
		case acExecute:
			t.execute(code)
			p.precedingJoinState = 0
		case acIgnore, acError:
			// xterm's error handler logs and goes on.
		case acCSIDispatch:
			t.csiDispatch(p.collect<<8|uint32(code), &p.params)
			p.precedingJoinState = 0
		case acParam:
			for {
				switch code {
				case 0x3b:
					p.params.addParam(0)
				case 0x3a:
					p.params.addSubParam(-1)
				default:
					p.params.addDigit(int32(code - 48))
				}
				i++
				if i >= n {
					break
				}
				code = data[i]
				if !(code > 0x2f && code < 0x3c) {
					break
				}
			}
			i--
		case acCollect:
			p.collect = p.collect<<8 | uint32(code)
		case acESCDispatch:
			t.escDispatch(p.collect<<8 | uint32(code))
			p.precedingJoinState = 0
		case acClear:
			p.clear()
		case acDCSHook, acDCSPut:
			// xterm's one DCS handler (DECRQSS) only answers; its payload
			// changes nothing the model keeps. DCS_PUT takes the run up to
			// a byte that ends it, as xterm's does, which the table does
			// the same.
		case acDCSUnhook:
			if code == 0x1b {
				tr |= stEscape
			}
			p.clear()
			p.precedingJoinState = 0
		case acOSCStart:
			p.oscReset()
			p.oscState = oscID
		case acOSCPut:
			j := i + 1
			for ; j < n; j++ {
				c := data[j]
				if c < 0x20 || c > 0x7f && c < nonASCIIPrintable {
					break
				}
			}
			t.oscPut(data[i:j])
			i = j - 1
		case acOSCEnd:
			t.oscEnd(code != 0x18 && code != 0x1a)
			if code == 0x1b {
				tr |= stEscape
			}
			p.clear()
			p.precedingJoinState = 0
		}
		p.state = int(tr & 15)
	}
}

func (t *Terminal) oscPut(data []rune) {
	p := &t.parser
	if p.oscState == oscAbort {
		return
	}
	if p.oscState == oscID {
		for len(data) > 0 {
			c := data[0]
			data = data[1:]
			if c == 0x3b {
				p.oscState = oscPayload
				break
			}
			if c < 0x30 || c > 0x39 {
				p.oscState = oscAbort
				return
			}
			if p.oscID == -1 {
				p.oscID = 0
			}
			p.oscID = min(p.oscID*10+int(c-48), maxOSCID)
		}
	}
	if p.oscState == oscPayload && len(data) > 0 && t.oscHandled(p.oscID) && !p.oscOver {
		if len(p.oscData)+len(data) > maxOSCData {
			p.oscData, p.oscOver = p.oscData[:0], true
			return
		}
		p.oscData = append(p.oscData, data...)
	}
}

func (t *Terminal) oscEnd(success bool) {
	p := &t.parser
	if p.oscState == oscStart {
		return
	}
	if p.oscState != oscAbort && success && t.oscHandled(p.oscID) {
		if p.oscOver {
			// xterm runs its handler on the whole string; the model kept none.
			t.overBound("an OSC string")
		} else {
			t.osc(p.oscID, string(p.oscData))
		}
	}
	p.oscReset()
}
