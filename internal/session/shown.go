package session

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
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

// hiddenRune says r is a character the card does not show as typed
// (hiddenMarks.ts HIDDEN_SOURCE): one that is not a letter, a mark, a
// number, punctuation, a symbol or a space separator, or one that is a
// default-ignorable code point or a variation selector. A line feed is one;
// the card draws it as a line break.
func hiddenRune(r rune) bool {
	if unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r) || unicode.Is(unicode.Variation_Selector, r) {
		return true
	}
	return !unicode.IsLetter(r) && !unicode.IsMark(r) && !unicode.IsNumber(r) && !unicode.IsPunct(r) && !unicode.IsSymbol(r) && !unicode.Is(unicode.Zs, r)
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
	if r > 0xffff {
		return fmt.Sprintf(`\u{%X}`, r)
	}
	return fmt.Sprintf(`\u%04X`, r)
}

// drawnText is s as the card draws it and a person copies it: every hidden
// character its mark; whole (markWhole: a value's) with a run of spaces at
// a line's end drawn "·" a space (a line's end mark cannot be selected, so
// it adds nothing), else as markHidden draws it (a name, a tool, a line);
// its line feeds kept (breaks) or each drawn "⏎ " (one line).
func drawnText(s string, whole, breaks bool) string {
	var b strings.Builder
	for i, line := range strings.Split(s, "\n") {
		if i > 0 {
			if breaks {
				b.WriteByte('\n')
			} else {
				b.WriteString("⏎ ")
			}
		}
		trail := 0
		if whole {
			trail = len(line) - len(strings.TrimRight(line, " "))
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

// keptAsShown appends s to b as the copied-output check keeps a string a
// card draws as text: as it is, then each way the card draws it that
// differs, each on lines of its own, the line before ended and its last
// line ended.
func keptAsShown(b []byte, s string) []byte {
	if s == "" {
		return b
	}
	forms := []string{s}
	for _, f := range []string{drawnText(s, true, true), drawnText(s, false, true), drawnText(s, false, false)} {
		if !slices.Contains(forms, f) {
			forms = append(forms, f)
		}
	}
	for _, f := range forms {
		b = append(append(append(b, '\n'), f...), '\n')
	}
	return b
}

// shownKept is what the entry at seq of a permission request keeps under
// PartShown: its tool, its folder and, for a request a tool server passed
// on, the server's name and message, then, when the input is within the
// bound a card reads (MaxTranscriptPart), every string of it at any depth (a
// member's name too) and, for an array of strings, its items joined by a
// space (a command's line), then the canonical line of every object and
// array inside it (what the card draws a value past its bounds as), each as
// it is and as drawn (keptAsShown). The session does not guess which of
// them the card's bounds fall back on: it keeps them all. An input that is
// not JSON keeps the entry's words alone. Nothing of it is left out for
// size: it is cut into parts (shownParts).
func shownKept(seq uint64, e TranscriptEntry, input []byte) []capturedPiece {
	var b []byte
	for _, s := range []string{e.Tool, e.Cwd} {
		b = keptAsShown(b, s)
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
		if dec.Decode(&v) == nil {
			b = keptValue(b, v, 0, true)
		}
	}
	return shownParts(seq, b)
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
			b = append(append(append(b, '\n'), j...), '\n')
			b = append(append(append(b, '\n'), drawnText(j, false, false)...), '\n')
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
