package session

import (
	"bytes"
	"encoding/json"
	"iter"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/rocksolidlabs/conductor/internal/session/internal/way"
)

// What a permission request's card draws as text, kept for the copied-output
// check as a person copies it off the card (docs/plans/chat-or-terminal.md,
// design 11). The card draws every character a person cannot see as a mark
// of its own (a tab as `\t`, a zero-width space as `\u200B`, a no-break
// space as `\u00A0`) and, in a value, a run of spaces at a line's end as
// one "·" a space; a line it draws in one line has each line feed as "⏎ ".
// So every string the card draws is kept twice: as it is, and as drawn,
// each on lines of its own.
// shownWriter.marked is the page's marking (web/app/utils/hiddenMarks.ts markWhole
// and markHidden, as PermissionQuestion.vue, PermissionValue.vue and
// MarkedText.vue draw them); one fixture of inputs and their drawn text
// (web/app/utils/hiddenMarks.drawn.json) is read by the page's test and by
// this package's, so that the two cannot drift.

// PartShown is the key part under which an entry keeps what its card
// draws as text, as it is and as drawn: in parts, "<seq>/shown/1",
// "<seq>/shown/2" and on (shownParts).
const PartShown = "shown"

// The bounds of what is kept as drawn (an entry's text under PartShown).
const (
	// MaxShownText bounds what ONE entry keeps as drawn, counted as the
	// copied-output index is handed it: its parts, each overlap counted
	// again (shownParts). The text is built through a writer that stops at
	// it (shownWriter), so nothing past it is ever allocated or handed on,
	// and a request whose text would pass it is not shown: refused as one
	// whose input passes the bound a card reads is (TooLargeWords, for a
	// tool server's ServerNotShownWords). Eight parts. An ordinary input at
	// its own bound (MaxTranscriptPart) keeps well under it
	// (TestTheWorstOrdinaryInputIsShown says how much).
	MaxShownText = 8 * MaxTranscriptPart
	// MaxShownKept is a SESSION's budget of what its requests' cards keep
	// as drawn, held at the door: a request is taken or refused with its
	// text kept only where its text fits what is left of it, every entry's
	// text as drawn counted (shownFitsLocked, before every path that keeps
	// a request's text); one that does not fit keeps nothing, a notice of
	// fixed words in its place (ShownFullWords). Nothing is dropped for the
	// budget: what an entry keeps leaves with it, when the transcript's own
	// bounds let it go. A tool step's summary as its row draws it
	// (stepShown) is counted and never refused: at most MaxTranscriptEntries
	// of them, each of at most MaxAttentionMessage bytes drawn at most six
	// bytes to one, with two line feeds, under 3 MiB. So the most a session
	// keeps as drawn is 35 MiB: 32 MiB of requests' text (the eight open
	// among it) and the steps' summaries. It counts that text alone, as
	// the copied-output index is handed it, not the session's or the
	// index's whole memory (the inputs, the entries' words, the index's own
	// fingerprints).
	MaxShownKept = 32 << 20
)

// shownOverlap is how far back, at the least, the next part begins where
// one line is longer than a part and must be cut inside (shownBack).
const shownOverlap = 1 << 10

// shownFolded is how many bytes, as the copied-output index folds them,
// the overlap before a cut holds at the least (shownBack): the index's
// longest matched run (64 bytes) less the one it may end with past the cut,
// and one more for a space the index drops at a source's start.
const shownFolded = 64

// hiddenRune says r is a character the card does not show as typed: one
// that is not in the table of the characters shown as typed (shownAsTyped,
// written from the Go toolchain's Unicode tables, the no-break space taken
// out, which the page reads too:
// web/app/utils/shownAsTyped.json). A character the table does not know, a
// newer one too, is a mark on both sides. A line feed is one; the card
// draws it as a line break.
func hiddenRune(r rune) bool {
	i, found := slices.BinarySearch(shownAsTyped, r)
	// Inside a range: at its first (found, even) or past a first (odd).
	return !(found && i%2 == 0 || i%2 == 1)
}

// shownWriter is the text an entry keeps as drawn, built under
// MaxShownText: a write that would pass it writes nothing, and nothing
// after it is written (over). Its buffer never grows past the bound.
type shownWriter struct {
	b    []byte
	over bool
}

// room says n more bytes fit, the buffer grown to hold them; past the
// bound it says no from then on.
func (w *shownWriter) room(n int) bool {
	if w.over || len(w.b)+n > MaxShownText {
		w.over = true
		return false
	}
	if len(w.b)+n > cap(w.b) {
		nb := make([]byte, len(w.b), min(MaxShownText, max(2*cap(w.b), len(w.b)+n, 1<<10)))
		copy(nb, w.b)
		w.b = nb
	}
	return true
}

func (w *shownWriter) str(s string) {
	if w.room(len(s)) {
		w.b = append(w.b, s...)
	}
}

func (w *shownWriter) byte1(c byte) {
	if w.room(1) {
		w.b = append(w.b, c)
	}
}

// rune1 writes r as a Go string holds it (a surrogate as U+FFFD).
func (w *shownWriter) rune1(r rune) {
	n := utf8.RuneLen(r)
	if n < 0 {
		r, n = utf8.RuneError, 3
	}
	if w.room(n) {
		w.b = utf8.AppendRune(w.b, r)
	}
}

// mark writes the mark the hidden character r is drawn as (hiddenMarks.ts
// hiddenMark): a carriage return `\r`, a tab `\t`, any other its `\u`
// escape in capitals, four digits at least, braced past U+FFFF.
func (w *shownWriter) mark(r rune) {
	switch r {
	case '\r':
		w.str(`\r`)
		return
	case '\t':
		w.str(`\t`)
		return
	}
	var d [8]byte
	hex := strconv.AppendInt(d[:0], int64(r), 16)
	for i, c := range hex {
		if c >= 'a' {
			hex[i] = c - 'a' + 'A'
		}
	}
	if r > 0xffff {
		w.str(`\u{`)
		w.str(string(hex))
		w.byte1('}')
		return
	}
	w.str(`\u`)
	for range 4 - len(hex) {
		w.byte1('0')
	}
	w.str(string(hex))
}

// marked writes rs as the card draws it and a person copies it: every
// hidden character its mark; whole (markWhole: a value's) with a run of
// spaces at a line's end drawn "·" a space (a line's end mark cannot be
// selected, so it adds nothing), else as markHidden draws it (a name, a
// tool, a line); its line feeds kept (breaks) or each drawn "⏎ " (one
// line).
func (w *shownWriter) marked(rs iter.Seq[rune], whole, breaks bool) {
	spaces := 0
	// spaced writes the spaces read before a character (as they are) or
	// before a line's end (each "·" when whole).
	spaced := func(atEnd bool) {
		for ; spaces > 0; spaces-- {
			if whole && atEnd {
				w.str("·")
			} else {
				w.byte1(' ')
			}
		}
	}
	for r := range rs {
		switch {
		case r == '\n':
			spaced(true)
			if breaks {
				w.byte1('\n')
			} else {
				w.str("⏎ ")
			}
		case r == ' ':
			spaces++
		default:
			spaced(false)
			if hiddenRune(r) {
				w.mark(r)
			} else {
				w.rune1(r)
			}
		}
		if w.over {
			return
		}
	}
	spaced(true)
}

// drawnText is s as the card draws it (shownWriter.marked), for the tests.
func drawnText(s string, whole, breaks bool) string { return markedRunes([]rune(s), whole, breaks) }

// markedRunes is drawnText of code points.
func markedRunes(rs []rune, whole, breaks bool) string {
	var w shownWriter
	w.marked(slices.Values(rs), whole, breaks)
	return string(w.b)
}

// runesOf yields the code points of s, as ranging over it does.
func runesOf(s string) iter.Seq[rune] {
	return func(yield func(rune) bool) {
		for _, r := range s {
			if !yield(r) {
				return
			}
		}
	}
}

// keptAsShown writes s as the copied-output check keeps a string a card
// draws as text: as it is, then each way the card draws it that differs,
// each on lines of its own, the line before ended and its last line ended.
func (w *shownWriter) keptAsShown(s string) {
	if s != "" {
		w.kept(runesOf(s))
	}
}

// kept is keptAsShown of code points (a lone surrogate among them, as the
// page holds one). Which forms differ is read off rs first, so that no
// form is built to be compared: drawn whole, rs differs where it holds a
// hidden character or a line ending in a space; as a name, where it holds
// a hidden character, and from whole where a line ends in a space; in one
// line, where it holds a line feed. Where the text as it is holds an
// escape (ESC), the copied-output index's reading of escape sequences is
// ended after it (escEnd), so that no sequence it begins swallows the
// lines after it.
func (w *shownWriter) kept(rs iter.Seq[rune]) {
	var hidden, trailing, feeds, esc, any bool
	last := rune(-1)
	for r := range rs {
		any = true
		switch {
		case r == '\n':
			feeds, trailing = true, trailing || last == ' '
		case r == 0x1b:
			esc, hidden = true, true
		case r != ' ' && hiddenRune(r):
			hidden = true
		}
		last = r
	}
	if !any {
		return
	}
	trailing = trailing || last == ' '
	w.byte1('\n')
	for r := range rs {
		w.rune1(r)
	}
	if esc {
		w.str(escEnd)
	}
	w.byte1('\n')
	form := func(whole, breaks bool) {
		w.byte1('\n')
		w.marked(rs, whole, breaks)
		w.byte1('\n')
	}
	if hidden || trailing {
		form(true, true)
	}
	if hidden && trailing {
		form(false, true)
	}
	if feeds {
		form(false, false)
	}
}

// escEnd ends whatever escape sequence the copied-output index is reading
// (internal/api plainState: after an ESC, in a CSI, in an OSC or a string,
// or after an ESC in one) and adds nothing to its text: a BEL ends an OSC,
// and ESC and a backslash end the rest.
const escEnd = "\x07\x1b\\"

// requestKept is what the entry at seq of a permission request keeps for
// the copied-output check, as every request's path keeps it: its input (the
// transcript's part when taken, else captured under no key), its summary
// under the entry's words, the parts of what its card draws (shown,
// shownOf's) under PartShown, and its head's, card's and strings' texts
// (texts: PartHead, PartCard, PartStrings).
func requestKept(seq uint64, e TranscriptEntry, input []byte, taken bool, shown [][]byte, texts cardTexts) []capturedPiece {
	key := ""
	if taken {
		key = pieceKey(seq, PartInput)
	}
	out := []capturedPiece{{key: key, b: input}, {key: pieceKey(seq, "text"), b: []byte(e.Summary), again: true}}
	out = append(out, shownPieces(seq, shown)...)
	return append(out, texts.pieces(seq)...)
}

// keptOf is what requestKept keeps of r, taken or refused (with too many
// requests: a reason that shows it), its entry built as its path builds it,
// one whose text as drawn passes MaxShownText, or whose card is not made,
// refused as its path refuses it, one whose head is not made keeping
// nothing (way.Kept, for the tests).
func keptOf(r PermissionRequest, taken bool) way.KeptEntry {
	canon, clean := strictCanonical(r.Input)
	digest := inputDigest(r.Tool, r.Input)
	if clean {
		digest = digestOf(r.Tool, canon)
	}
	input := r.Input
	var e TranscriptEntry
	var shown [][]byte
	var texts cardTexts
	server := r.Kind == PermissionServer
	why := ""
	switch {
	case server && taken:
		e, input = serverTaken(serverEntry(r, digest), r), canon
		var fits bool
		if shown, fits = shownOf(e, input); !fits {
			why = ServerNotShownWords
		}
	case server:
		why = TooManyRequestsWords
	default:
		e = requestEntry(r.Call, r.Tool, r.Input, digest, r.Cwd)
		var fits bool
		if shown, fits = shownOf(e, r.Input); !fits {
			why = TooLargeWords
		}
	}
	if server && why != "" {
		e, input = serverRefused(serverEntry(r, digest), r, why), r.Input
	}
	req := cardRequest{tool: r.Tool, cwd: r.Cwd, input: input}
	h, in, err := headSafely(req, e, nil)
	if err != nil {
		return way.KeptEntry{Plain: e.Plain}
	}
	texts.head = h
	if why == "" && taken {
		if texts.card, err = cardSafely(req, e, h, in, nil); err != nil {
			why = cardRefusal(err, server)
			if server {
				e = serverRefused(serverEntry(r, digest), r, why)
				if texts.head, _, err = headSafely(cardRequest{tool: r.Tool, cwd: r.Cwd, input: r.Input}, e, nil); err != nil {
					return way.KeptEntry{Plain: e.Plain}
				}
				input = r.Input
			}
		}
	}
	if why != "" {
		e.State, e.Why, taken = PermissionDenied, why, false
		shown, _ = shownOf(e, nil)
	}
	k := way.KeptEntry{Tool: e.Tool, Plain: e.Plain, Summary: e.Summary, Cwd: e.Cwd, Server: e.Server}
	for _, p := range requestKept(1, e, input, taken, shown, texts) {
		k.Keys, k.Pieces = append(k.Keys, p.key), append(k.Pieces, p.b)
	}
	return k
}

// shownOf is what the entry e of a permission request keeps under
// PartShown, cut into its parts (shownParts): its tool, its folder, a tool
// server's name in the card's head (the page's words around it, on its
// line), the line the card reads out of its summary before its input is
// read, and, for a request whose input is not walked (input nil: one
// refused unread), the server's name and message; then, when the input is
// within the bound a card reads (MaxTranscriptPart), what the card draws of
// it (keptValue), or, for one that is not strict JSON, its text as the card
// draws it whole. Each as it is and as drawn (keptAsShown). It is built
// under MaxShownText: fits false where it would pass it, and nothing past
// the bound is built; the request is then not shown.
func shownOf(e TranscriptEntry, input []byte) (parts [][]byte, fits bool) {
	var w shownWriter
	for _, s := range []string{e.Tool, e.Cwd} {
		w.keptAsShown(s)
	}
	if e.Server != "" {
		w.keptAsShown(serverHeadBefore + e.Server + serverHeadAfter)
	}
	if l, ok := summaryLine(e.Plain, e.Summary); ok {
		w.kept(slices.Values(l))
	}
	if input == nil {
		// A request refused unread: its server's words as the entry keeps
		// them (a request taken keeps them in its input).
		for _, s := range []string{e.Server, e.Message} {
			w.keptAsShown(s)
		}
	}
	if len(input) <= MaxTranscriptPart {
		dec := json.NewDecoder(bytes.NewReader(input))
		dec.UseNumber()
		var v any
		if _, clean := strictCanonical(input); clean && dec.Decode(&v) == nil {
			w.keptValue(v, 0, true)
		} else if len(input) > 0 && utf8.Valid(input) {
			// Not an input the session could have taken: the card draws its
			// text whole, as one row and as its line.
			w.keptAsShown(string(input))
		}
	}
	if w.over {
		return nil, false
	}
	return shownParts(w.b)
}

// shownKept is shownOf's parts under the keys of the entry at seq.
func shownKept(seq uint64, e TranscriptEntry, input []byte) ([]capturedPiece, bool) {
	parts, fits := shownOf(e, input)
	return shownPieces(seq, parts), fits
}

// stepShown is what a tool step's entry keeps as its row draws its summary
// (ToolStepRow.vue: markHidden, in one line), where that differs from the
// summary as it is (kept under the entry's words): its parts under
// PartShown, none where it does not differ. A summary is at most
// MaxEntrySummary bytes, so its text is within MaxShownText. A step of
// Conductor's own tools is drawn as words of the page's (conductorStep):
// those are not kept so.
func stepShown(summary string) [][]byte {
	differs := false
	for _, r := range summary {
		if r == '\n' || r != ' ' && hiddenRune(r) {
			differs = true
			break
		}
	}
	if !differs {
		return nil
	}
	var w shownWriter
	w.byte1('\n')
	w.marked(runesOf(summary), false, false)
	w.byte1('\n')
	parts, _ := shownParts(w.b)
	return parts
}

// shownPieces is the parts of an entry's text as drawn under its keys:
// "<seq>/shown/1" and on. Drawn from what reached OnCaptured already (the
// input, the entry's words): kept under their keys alone.
func shownPieces(seq uint64, parts [][]byte) []capturedPiece {
	out := make([]capturedPiece, 0, len(parts))
	for i, b := range parts {
		out = append(out, capturedPiece{key: pieceKey(seq, PartShown+"/"+strconv.Itoa(i+1)), b: b, again: true})
	}
	return out
}

// shownSize is what parts count toward MaxShownKept: their bytes, as the
// copied-output index is handed them.
func shownSize(parts [][]byte) int {
	n := 0
	for _, b := range parts {
		n += len(b)
	}
	return n
}

// The page's own words around a tool server's name in its card's head
// (web/app/utils/permissionCard.ts SERVER_HEAD): a copy of the head takes
// them and the name in one line.
const (
	serverHeadBefore = "Tool server "
	serverHeadAfter  = " asks"
)

// lineKeys are the members the card reads its one line from, by the
// entry's plain words (web/app/utils/permissionInput.ts LINE_KEYS).
var lineKeys = map[string][]string{
	"command": {"command", "cmd"},
	"file":    {"file_path", "notebook_path", "path"},
	"read":    {"file_path", "notebook_path", "path", "pattern"},
	"skill":   {"skill"},
}

// summaryLine is the line the card reads out of an entry's summary before
// its input is read (web/app/utils/permissionInput.ts summaryLine): the
// first of its line's members found as a string, decoded as the page's
// JSON.parse decodes it (a lone surrogate kept), a summary's cut mark
// after a cut, tried shorter by up to six bytes where it was cut inside an
// escape; ok false for none.
func summaryLine(plain, summary string) ([]rune, bool) {
	s, _ := strings.CutSuffix(summary, SummaryCutMark)
	for _, k := range lineKeys[plain] {
		m := summaryLineRe(k).FindStringSubmatch(s)
		if m == nil {
			continue
		}
		for drop := 0; drop <= 6 && drop <= len(m[1]); drop++ {
			if text, ok := decodeJSString(m[1][:len(m[1])-drop]); ok {
				if m[2] == `"` && drop == 0 {
					return text, true
				}
				return append(text, []rune(SummaryCutMark)...), true
			}
		}
	}
	return nil, false
}

var summaryLineRes sync.Map

// summaryLineRe is the page's pattern of a member k's string in a summary:
// its text, then its closing quote or the summary's end (after a cut, an
// escape's backslash before it).
func summaryLineRe(k string) *regexp.Regexp {
	if re, ok := summaryLineRes.Load(k); ok {
		return re.(*regexp.Regexp)
	}
	re := regexp.MustCompile(`"` + regexp.QuoteMeta(k) + `":"((?:[^"\\]|\\.)*)("|\\?$)`)
	summaryLineRes.Store(k, re)
	return re
}

// decodeJSString decodes the inside of a JSON string literal as JSON.parse
// does, into code points: an escaped lone surrogate stays one (the card
// draws it as its mark); false where JSON.parse refuses it.
func decodeJSString(lit string) ([]rune, bool) {
	var out []rune
	for i := 0; i < len(lit); {
		c := lit[i]
		if c < 0x20 || c == '"' {
			return nil, false
		}
		if c != '\\' {
			r, n := utf8.DecodeRuneInString(lit[i:])
			out = append(out, r)
			i += n
			continue
		}
		if i+1 >= len(lit) {
			return nil, false
		}
		e := lit[i+1]
		i += 2
		switch e {
		case '"', '\\', '/':
			out = append(out, rune(e))
		case 'b':
			out = append(out, '\b')
		case 'f':
			out = append(out, '\f')
		case 'n':
			out = append(out, '\n')
		case 'r':
			out = append(out, '\r')
		case 't':
			out = append(out, '\t')
		case 'u':
			if i+4 > len(lit) {
				return nil, false
			}
			u, err := strconv.ParseUint(lit[i:i+4], 16, 16)
			if err != nil {
				return nil, false
			}
			i += 4
			r := rune(u)
			if r >= 0xd800 && r < 0xdc00 && i+6 <= len(lit) && lit[i] == '\\' && lit[i+1] == 'u' {
				if lo, err := strconv.ParseUint(lit[i+2:i+6], 16, 16); err == nil && lo >= 0xdc00 && lo < 0xe000 {
					r = 0x10000 + (r-0xd800)<<10 + rune(lo) - 0xdc00
					i += 6
				}
			}
			out = append(out, r)
		default:
			return nil, false
		}
	}
	return out, true
}

// shownParts cuts b, lines each ended, into the parts an entry keeps under
// PartShown, each at most MaxTranscriptPart (what the transcript keeps of a
// part, and the copied-output index of a source), full: each cut at a
// character's start at a part's end, the next part beginning where
// shownBack says, so that every line shorter than shownOverlap is whole in
// one part and every run the index matches that a cut falls inside begins
// in the next. Nothing is left out; fits false where the parts, each
// overlap counted again, would pass MaxShownText.
func shownParts(b []byte) (parts [][]byte, fits bool) {
	total := 0
	for len(b) > 0 {
		end, next := len(b), len(b)
		if end > MaxTranscriptPart {
			end = MaxTranscriptPart
			for !utf8.RuneStart(b[end]) {
				end--
			}
			next = shownBack(b, end)
		}
		if total += end; total > MaxShownText {
			return nil, false
		}
		parts = append(parts, b[:end])
		b = b[next:]
	}
	return parts, true
}

// shownBack is where the next part begins after a cut at end of the part
// b[:end]: shownOverlap bytes before the cut at the least, and further back
// until the bytes from there to the cut hold shownFolded AS THE
// COPIED-OUTPUT INDEX FOLDS THEM (internal/api foldText: a run of
// whitespace one byte, a control character none, an escape sequence none),
// so that a run of 64 folded bytes the cut falls inside begins in the next
// part, however many bytes of whitespace or control characters it spans.
// The count is never more than the index's: past an ESC, walking back, the
// bytes after it are not counted (its sequence may hold them). It goes back
// to the part's start at most, the next part beginning at its second
// character: where a whole part folds to fewer bytes, parts follow a
// character apart until the cut passes it, and the parts' bound
// (MaxShownText) is then what holds them.
func shownBack(b []byte, end int) int {
	folded, space := 0, false
	i := end
	for i > 1 && (i > end-shownOverlap || folded < shownFolded) {
		i--
		switch c := b[i]; {
		case c == 0x1b:
			folded, space = 0, false
		case c == ' ' || c == '\t' || c == '\r' || c == '\n':
			if !space {
				folded, space = folded+1, true
			}
		case c < 0x20 || c == 0x7f:
			// Dropped: a run of whitespace goes on across it.
		default:
			folded, space = folded+1, false
		}
	}
	for i > 1 && !utf8.RuneStart(b[i]) {
		i--
	}
	for !utf8.RuneStart(b[i]) {
		i++
	}
	return i
}

// The card's bounds (web/app/utils/permissionInput.ts): a box deeper than
// shownDepth (a row's value is at 1) or of more than shownMembers members
// is drawn as its canonical line, its members not one by one.
const (
	shownDepth   = 3
	shownMembers = 100
)

// keptValue writes v, at depth (the input itself at 0, a row's value at
// 1), as the card may draw it: every string of it, a member's name too, as
// keptAsShown keeps it, at any depth; every other leaf the card draws on a
// line of its own (a number, true, false, null, an empty object and an
// empty array) by the literal it draws; the words of an array of strings
// joined (a command's line); and the canonical line of the input itself
// and of each box the card draws as a line (boxed: its parent drawn member
// by member), never of a box inside one so drawn (each byte of the input is
// in at most two such lines). The places the card draws over an array's
// items ("1 of 2") are the page's own words, not what was captured: none is
// kept. Past the bound it walks no further.
func (w *shownWriter) keptValue(v any, depth int, boxed bool) {
	if w.over {
		return
	}
	switch x := v.(type) {
	case string:
		w.keptAsShown(x)
		if depth == 0 {
			// A string as the whole input is drawn as its JSON.
			w.keptAsShown(canonicalLine(x))
		}
	case json.Number, bool, nil:
		// Drawn on a line of its own as its literal, a number as written.
		w.keptAsShown(canonicalLine(x))
	case []any:
		if len(x) == 0 {
			w.str("\n[]\n")
			return
		}
		line := boxed && (depth == 0 || depth > shownDepth || len(x) > shownMembers)
		all := len(x) > 0
		words := make([]string, 0, len(x))
		for _, it := range x {
			// An array at the input's top is drawn as its line alone.
			w.keptValue(it, depth+1, boxed && !line && depth > 0)
			s, ok := it.(string)
			all = all && ok
			words = append(words, s)
		}
		if all {
			// The card's line of a command given as words: as it is, and
			// in one line as drawn.
			joined := func(yield func(rune) bool) {
				for i, s := range words {
					if i > 0 && !yield(' ') {
						return
					}
					for _, r := range s {
						if !yield(r) {
							return
						}
					}
				}
			}
			w.byte1('\n')
			esc := false
			for r := range joined {
				w.rune1(r)
				esc = esc || r == 0x1b
			}
			if esc {
				w.str(escEnd)
			}
			w.str("\n\n")
			w.marked(joined, false, false)
			w.byte1('\n')
		}
		if line {
			w.keptAsShown(canonicalLine(x))
		}
	case map[string]any:
		if len(x) == 0 {
			w.str("\n{}\n")
			return
		}
		line := boxed && (depth == 0 || depth > shownDepth || len(x) > shownMembers)
		// In the canonical order, so that a part is cut in the same place
		// every time.
		for _, k := range slices.Sorted(maps.Keys(x)) {
			w.keptAsShown(k)
			w.keptValue(x[k], depth+1, boxed && (depth == 0 || !line))
		}
		if line {
			w.keptAsShown(canonicalLine(x))
		}
	}
}

// canonicalLine is v as canonical JSON (StrictCanonical's form: keys
// sorted, numbers as written, HTML not escaped).
func canonicalLine(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if enc.Encode(v) != nil {
		return ""
	}
	return strings.TrimSuffix(buf.String(), "\n")
}
