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
// of its own (a tab as `\t`, a zero-width space as `\u200B`) and, in a
// value, a run of spaces at a line's end as one "·" a space; a line it
// draws in one line has each line feed as "⏎ ". Copied off the card, such
// text matches nothing the input's own bytes hold, so every string the card
// draws is kept twice: as it is, and as drawn, each on lines of its own.
// drawnText is the page's marking (web/app/utils/hiddenMarks.ts markWhole
// and markHidden, as PermissionQuestion.vue, PermissionValue.vue and
// MarkedText.vue draw them); one fixture of inputs and their drawn text
// (web/app/utils/hiddenMarks.drawn.json) is read by the page's test and by
// this package's, so that the two cannot drift.

// PartShown is the key part under which an entry keeps what its card
// draws as text, as it is and as drawn: in parts, "<seq>/shown/1",
// "<seq>/shown/2" and on (shownParts).
const PartShown = "shown"

// maxShownParts is the most parts an entry's kept text can need. What is
// kept is read from an input of at most MaxTranscriptPart bytes (a longer
// one is refused, and its card draws none of it: shownKept walks it not),
// a tool server's words within the same bound, and a tool and a folder
// within theirs. Each byte of the input is kept at most three times over
// (the string that holds it, the canonical line of the box past the card's
// depth that holds it, and the input's own canonical line), each time as it
// is (one byte) and as drawn (six at most: a DEL, one byte, is drawn as
// "\u007F"), with a line's end before and after each form: past 21 times
// the input for an input of one-byte strings, at most 22 parts of
// MaxTranscriptPart, and 24 with the server's words, the folder, the tool
// and the cuts' overlaps (TestTheMostAnEntryKeepsFitsItsParts tries the
// worst inputs).
const maxShownParts = 24

// shownOverlap is how far back the next part begins where one line is
// longer than a part and must be cut inside: past the copied-output index's
// longest matched run (64 bytes), so that every run of the line up to this
// length is whole in one part.
const shownOverlap = 1 << 10

// hiddenRune says r is a character the card does not show as typed: one
// that is not in the table of the characters shown as typed (shownAsTyped,
// written from the Go toolchain's Unicode tables, which the page reads too:
// web/app/utils/shownAsTyped.json). A character the table does not know, a
// newer one too, is a mark on both sides. A line feed is one; the card
// draws it as a line break.
func hiddenRune(r rune) bool {
	i, found := slices.BinarySearch(shownAsTyped, r)
	// Inside a range: at its first (found, even) or past a first (odd).
	return !(found && i%2 == 0 || i%2 == 1)
}

// hiddenMark is the mark a hidden character is drawn as (hiddenMarks.ts
// hiddenMark): a carriage return `\r`, a tab `\t`, any other its `\u`
// escape in capitals, four digits at least, braced past U+FFFF.
func hiddenMark(r rune) string {
	switch r {
	case '\r':
		return `\r`
	case '\t':
		return `\t`
	}
	hex := strings.ToUpper(strconv.FormatInt(int64(r), 16))
	if r > 0xffff {
		return `\u{` + hex + `}`
	}
	return `\u` + strings.Repeat("0", 4-len(hex)) + hex
}

// drawnText is s as the card draws it and a person copies it: every hidden
// character its mark; whole (markWhole: a value's) with a run of spaces at
// a line's end drawn "·" a space (a line's end mark cannot be selected, so
// it adds nothing), else as markHidden draws it (a name, a tool, a line);
// its line feeds kept (breaks) or each drawn "⏎ " (one line).
func drawnText(s string, whole, breaks bool) string { return markedRunes([]rune(s), whole, breaks) }

// markedRunes is drawnText of code points.
func markedRunes(rs []rune, whole, breaks bool) string {
	var b strings.Builder
	for i, line := range slices.Collect(splitRunes(rs, '\n')) {
		if i > 0 {
			if breaks {
				b.WriteByte('\n')
			} else {
				b.WriteString("⏎ ")
			}
		}
		trail := 0
		if whole {
			for trail < len(line) && line[len(line)-1-trail] == ' ' {
				trail++
			}
			line = line[:len(line)-trail]
		}
		for _, r := range line {
			if hiddenRune(r) {
				b.WriteString(hiddenMark(r))
			} else {
				b.WriteRune(r)
			}
		}
		b.WriteString(strings.Repeat("·", trail))
	}
	return b.String()
}

// splitRunes yields rs's pieces between each sep, as strings.Split does.
func splitRunes(rs []rune, sep rune) iter.Seq[[]rune] {
	return func(yield func([]rune) bool) {
		start := 0
		for i, r := range rs {
			if r == sep {
				if !yield(rs[start:i]) {
					return
				}
				start = i + 1
			}
		}
		yield(rs[start:])
	}
}

// keptAsShown appends s to b as the copied-output check keeps a string a
// card draws as text: as it is, then each way the card draws it that
// differs, each on lines of its own, the line before ended and its last
// line ended.
func keptAsShown(b []byte, s string) []byte {
	if s == "" {
		return b
	}
	return keptRunes(b, []rune(s))
}

// keptRunes is keptAsShown of code points (a lone surrogate among them, as
// the page holds one). Where the text as it is holds an escape (ESC), the
// copied-output index's reading of escape sequences is ended after it
// (escEnd), so that no sequence it begins swallows the lines after it.
func keptRunes(b []byte, rs []rune) []byte {
	if len(rs) == 0 {
		return b
	}
	raw := string(rs)
	forms := []string{raw}
	for _, f := range []string{markedRunes(rs, true, true), markedRunes(rs, false, true), markedRunes(rs, false, false)} {
		if !slices.Contains(forms, f) {
			forms = append(forms, f)
		}
	}
	for _, f := range forms {
		b = shownLine(b, f)
	}
	return b
}

// shownLine appends f on lines of its own, the line before ended and its
// last line ended, the index's reading of an escape it holds ended after it.
func shownLine(b []byte, f string) []byte {
	b = append(append(b, '\n'), f...)
	if strings.IndexByte(f, 0x1b) >= 0 {
		b = append(b, escEnd...)
	}
	return append(b, '\n')
}

// escEnd ends whatever escape sequence the copied-output index is reading
// (internal/api plainState: after an ESC, in a CSI, in an OSC or a string,
// or after an ESC in one) and adds nothing to its text: a BEL ends an OSC,
// and ESC and a backslash end the rest.
const escEnd = "\x07\x1b\\"

// requestKept is what the entry at seq of a permission request keeps for
// the copied-output check, as every request's path keeps it: its input (the
// transcript's part when taken, else captured under no key), its summary
// under the entry's words, and what its card draws under PartShown
// (shownKept): of the input too for a call's request, taken or refused, and
// for a tool server's taken (a server's refused keeps its words alone).
func requestKept(seq uint64, e TranscriptEntry, input []byte, taken bool) []capturedPiece {
	key := ""
	if taken {
		key = pieceKey(seq, PartInput)
	}
	out := []capturedPiece{{key: key, b: input}, {key: pieceKey(seq, "text"), b: []byte(e.Summary), again: true}}
	walk := input
	if !taken && e.PermissionKind == PermissionKindServer {
		walk = nil
	}
	return append(out, shownKept(seq, e, walk)...)
}

// keptOf is what requestKept keeps of r, taken or refused (with too many
// requests: a reason that shows it), its entry built as its path builds it
// (way.Kept, for the tests).
func keptOf(r PermissionRequest, taken bool) way.KeptEntry {
	canon, clean := strictCanonical(r.Input)
	digest := inputDigest(r.Tool, r.Input)
	if clean {
		digest = digestOf(r.Tool, canon)
	}
	input := r.Input
	var e TranscriptEntry
	switch {
	case r.Kind == PermissionServer && taken:
		e, input = serverTaken(serverEntry(r, digest), r), canon
	case r.Kind == PermissionServer:
		e = serverRefused(serverEntry(r, digest), r, TooManyRequestsWords)
	default:
		e = requestEntry(r.Call, r.Tool, r.Input, digest, r.Cwd)
	}
	k := way.KeptEntry{Tool: e.Tool, Plain: e.Plain, Summary: e.Summary, Cwd: e.Cwd, Server: e.Server}
	for _, p := range requestKept(1, e, input, taken) {
		k.Keys, k.Pieces = append(k.Keys, p.key), append(k.Pieces, p.b)
	}
	return k
}

// shownKept is what the entry at seq of a permission request keeps under
// PartShown: its tool, its folder, a tool server's name in the card's head
// (the page's words around it, on its line), the line the card reads out of
// its summary before its input is read, and, for a request refused unread,
// the server's name and message; then, when the input is within the bound a
// card reads (MaxTranscriptPart), what the card draws of it (keptValue), or,
// for one that is not strict JSON, its text as the card draws it whole. Each
// as it is and as drawn (keptAsShown). Nothing of it is left out for size:
// it is cut into parts (shownParts).
func shownKept(seq uint64, e TranscriptEntry, input []byte) []capturedPiece {
	var b []byte
	for _, s := range []string{e.Tool, e.Cwd} {
		b = keptAsShown(b, s)
	}
	if e.Server != "" {
		b = keptAsShown(b, serverHeadBefore+e.Server+serverHeadAfter)
	}
	if l, ok := summaryLine(e.Plain, e.Summary); ok {
		b = keptRunes(b, l)
	}
	if input == nil {
		// A request refused unread: its server's words as the entry keeps
		// them (a request taken keeps them in its input).
		for _, s := range []string{e.Server, e.Message} {
			b = keptAsShown(b, s)
		}
	}
	if len(input) <= MaxTranscriptPart {
		dec := json.NewDecoder(bytes.NewReader(input))
		dec.UseNumber()
		var v any
		if _, clean := strictCanonical(input); clean && dec.Decode(&v) == nil {
			b = keptValue(b, v, 0, true)
		} else if len(input) > 0 && utf8.Valid(input) {
			// Not an input the session could have taken: the card draws its
			// text whole, as one row and as its line.
			b = keptAsShown(b, string(input))
		}
	}
	return shownParts(seq, b)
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
// character's start at a part's end, the next part beginning shownOverlap
// bytes before the cut, so that every line shorter than that is whole in
// one part and every run of a longer line that long is too. Nothing is left
// out. Drawn from what reached OnCaptured already (the input, the entry's
// words): kept under their keys alone.
func shownParts(seq uint64, b []byte) []capturedPiece {
	var out []capturedPiece
	for n := 1; len(b) > 0; n++ {
		end, next := len(b), len(b)
		if end > MaxTranscriptPart {
			end = MaxTranscriptPart
			for !utf8.RuneStart(b[end]) {
				end--
			}
			next = end - shownOverlap
			for !utf8.RuneStart(b[next]) {
				next++
			}
		}
		out = append(out, capturedPiece{key: pieceKey(seq, PartShown+"/"+strconv.Itoa(n)), b: b[:end], again: true})
		b = b[next:]
	}
	return out
}

// The card's bounds (web/app/utils/permissionInput.ts): a box deeper than
// shownDepth (a row's value is at 1) or of more than shownMembers members
// is drawn as its canonical line, its members not one by one.
const (
	shownDepth   = 3
	shownMembers = 100
)

// keptValue appends v, at depth (the input itself at 0, a row's value at
// 1), as the card may draw it: every string of it, a member's name too, as
// keptAsShown keeps it, at any depth; every other leaf the card draws on a
// line of its own (a number, true, false, null, an empty object and an
// empty array) by the literal it draws; the words of an array of strings
// joined (a command's line); and the canonical line of the input itself
// and of each box the card draws as a line (boxed: its parent drawn member
// by member), never of a box inside one so drawn (each byte of the input is
// in at most two such lines). The places the card draws over an array's
// items ("1 of 2") are the page's own words, not what was captured: none is
// kept.
func keptValue(b []byte, v any, depth int, boxed bool) []byte {
	switch x := v.(type) {
	case string:
		b = keptAsShown(b, x)
		if depth == 0 {
			// A string as the whole input is drawn as its JSON.
			b = keptAsShown(b, canonicalLine(x))
		}
	case json.Number, bool, nil:
		// Drawn on a line of its own as its literal, a number as written.
		b = keptAsShown(b, canonicalLine(x))
	case []any:
		if len(x) == 0 {
			return append(b, "\n[]\n"...)
		}
		line := boxed && (depth == 0 || depth > shownDepth || len(x) > shownMembers)
		all := len(x) > 0
		words := make([]string, 0, len(x))
		for _, it := range x {
			// An array at the input's top is drawn as its line alone.
			b = keptValue(b, it, depth+1, boxed && !line && depth > 0)
			s, ok := it.(string)
			all = all && ok
			words = append(words, s)
		}
		if all {
			// The card's line of a command given as words.
			j := strings.Join(words, " ")
			b = shownLine(shownLine(b, j), drawnText(j, false, false))
		}
		if line {
			b = keptAsShown(b, canonicalLine(x))
		}
	case map[string]any:
		if len(x) == 0 {
			return append(b, "\n{}\n"...)
		}
		line := boxed && (depth == 0 || depth > shownDepth || len(x) > shownMembers)
		// In the canonical order, so that a part is cut in the same place
		// every time.
		for _, k := range slices.Sorted(maps.Keys(x)) {
			b = keptAsShown(b, k)
			b = keptValue(b, x[k], depth+1, boxed && (depth == 0 || !line))
		}
		if line {
			b = keptAsShown(b, canonicalLine(x))
		}
	}
	return b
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
