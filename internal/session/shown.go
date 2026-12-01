package session

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode"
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

// PartShown is the key part ("<seq>/shown") under which an entry's strings
// are kept as it is and as drawn.
const PartShown = "shown"

// maxShownKept bounds what one entry keeps under PartShown, in bytes: a
// transcript part's bound. Past it the text is cut at the end of the last
// line within it, as a part past its bound is kept cut; the strings before
// the cut are kept whole.
const maxShownKept = MaxTranscriptPart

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
// PartShown: its tool and its folder, then every string of its input at any
// depth (a member's name too) and, for an array of strings, its items
// joined by a space (a command's line), then the canonical line of every
// object and array inside it (what the card draws a value past its bounds
// as), each as it is and as drawn (keptAsShown). The session does not guess
// which of them the card's bounds fall back on: it keeps them all. An input
// that is not JSON keeps its tool and folder alone. Bounded by
// maxShownKept.
func shownKept(seq uint64, tool, cwd string, input []byte) []capturedPiece {
	b := keptAsShown(keptAsShown(nil, tool), cwd)
	dec := json.NewDecoder(bytes.NewReader(input))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) == nil {
		var lines []string
		b = keptStrings(b, v, &lines)
		for _, l := range lines {
			b = keptAsShown(b, l)
		}
	}
	if len(b) > maxShownKept {
		b = b[:bytes.LastIndexByte(b[:maxShownKept], '\n')+1]
	}
	if len(b) == 0 {
		return nil
	}
	// Drawn from what reached OnCaptured already (the input, the entry's
	// words): kept under its key alone.
	return []capturedPiece{{key: pieceKey(seq, PartShown), b: b, again: true}}
}

// keptStrings appends every string of v, names too, as keptAsShown keeps
// them, and adds the canonical line of each object and array to lines,
// the deepest first.
func keptStrings(b []byte, v any, lines *[]string) []byte {
	switch x := v.(type) {
	case string:
		return keptAsShown(b, x)
	case []any:
		all := len(x) > 0
		words := make([]string, 0, len(x))
		for _, it := range x {
			b = keptStrings(b, it, lines)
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
		*lines = append(*lines, canonicalLine(x))
	case map[string]any:
		// In the canonical order, so that a cut falls in the same place
		// every time.
		for _, k := range slices.Sorted(maps.Keys(x)) {
			b = keptAsShown(b, k)
			b = keptStrings(b, x[k], lines)
		}
		*lines = append(*lines, canonicalLine(x))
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
