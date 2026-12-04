package session

import (
	"iter"
	"slices"
	"strconv"
	"unicode/utf8"

	"github.com/rocksolidlabs/conductor/internal/session/internal/way"
)

// What a tool step's row draws as text, kept for the copied-output check as
// a person copies it off the row (docs/plans/chat-or-terminal.md, design
// 11): its summary in one line, every character a person cannot see a mark
// of its own (a tab as `\t`, a zero-width space as `\u200B`, a no-break
// space as `\u00A0`) and each line feed "⏎ " (shownWriter.marked, the
// page's markHidden as MarkedText.vue draws it in ToolStepRow.vue). One
// fixture of inputs and their line as drawn
// (web/app/utils/hiddenMarks.drawn.json) is read by the page's test and by
// this package's. A permission request's card is made whole by the session
// (card.go), and what it keeps is its texts (cardTexts).

// PartShown is the key part under which a tool step keeps its summary as
// its row draws it: "<seq>/shown" (stepShown).
const PartShown = "shown"

// MaxShownKept is a SESSION's budget of what its entries keep for the
// copied-output check beyond their words, held at the door: a request is
// taken or refused with its texts kept only where they fit what is left of
// it (shownFitsLocked, before every path that keeps a request's texts),
// each entry's counted (cardTexts.size: its card part, header and text,
// which its ring entry holds; its head's text; its strings); one that does
// not fit keeps nothing, a notice of fixed words in its place
// (ShownFullWords). Nothing is dropped for the budget: what an entry keeps
// leaves with it, when the transcript's own bounds let it go. A tool step's
// summary as its row draws it (stepShown) is counted and never refused: at
// most MaxTranscriptEntries of them, each within stepShownBound. By the
// measure at the input's bound (MaxTranscriptPart, TestTheDoorHoldsAnOrdinaryLongSession),
// a file's code costs about 1.02 MB at the door, a long command 0.53 MB and
// a diff 1.26 MB: 32, 63 and 26 such requests fit. So a session's cards
// cost at most this budget on its ring, the copied-output index's copies
// of their texts at most as much again, and one maker's run about 10 MB
// while it works (card.go).
const MaxShownKept = 32 << 20

// stepShownBound bounds a step's summary as drawn: a summary is at most
// MaxEntrySummary bytes, each drawn at most six bytes to one (a control
// character's mark), with a line feed at each end.
const stepShownBound = 6*MaxEntrySummary + 2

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

// shownWriter is the text a step keeps as drawn, built under
// stepShownBound: a write that would pass it writes nothing, and nothing
// after it is written (over). Its buffer never grows past the bound.
type shownWriter struct {
	b    []byte
	over bool
}

// room says n more bytes fit, the buffer grown to hold them; past the
// bound it says no from then on.
func (w *shownWriter) room(n int) bool {
	if w.over || len(w.b)+n > stepShownBound {
		w.over = true
		return false
	}
	if len(w.b)+n > cap(w.b) {
		nb := make([]byte, len(w.b), min(stepShownBound, max(2*cap(w.b), len(w.b)+n, 1<<10)))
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

// escEnd ends whatever escape sequence the copied-output index is reading
// (internal/api plainState: after an ESC, in a CSI, in an OSC or a string,
// or after an ESC in one) and adds nothing to its text: a BEL ends an OSC,
// and ESC and a backslash end the rest.
const escEnd = "\x07\x1b\\"

// requestKept is what the entry at seq of a permission request keeps for
// the copied-output check, as every request's path keeps it: its input (the
// transcript's part when taken, else captured under no key), its summary
// under the entry's words, and its head's, card's and strings' texts
// (texts: PartHead, PartCard, PartStrings).
func requestKept(seq uint64, e TranscriptEntry, input []byte, taken bool, texts cardTexts) []capturedPiece {
	key := ""
	if taken {
		key = pieceKey(seq, PartInput)
	}
	out := []capturedPiece{{key: key, b: input}, {key: pieceKey(seq, "text"), b: []byte(e.Summary), again: true}}
	return append(out, texts.pieces(seq)...)
}

// keptOf is what requestKept keeps of r, taken or refused (with too many
// requests: a reason that shows it), its entry built as its path builds it,
// one whose card is not made refused as its path refuses it, one whose head
// is not made keeping nothing (way.Kept, for the tests).
func keptOf(r PermissionRequest, taken bool) way.KeptEntry {
	canon, clean := strictCanonical(r.Input)
	digest := inputDigest(r.Tool, r.Input)
	if clean {
		digest = digestOf(r.Tool, canon)
	}
	input := r.Input
	var e TranscriptEntry
	var texts cardTexts
	server := r.Kind == PermissionServer
	why := ""
	switch {
	case server && taken:
		e, input = serverTaken(serverEntry(r, digest), r), canon
	case server:
		why = TooManyRequestsWords
	default:
		e = requestEntry(r.Call, r.Tool, r.Input, digest, r.Cwd)
		if len(r.Input) > MaxTranscriptPart {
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
	}
	k := way.KeptEntry{Tool: e.Tool, Plain: e.Plain, Summary: e.Summary, Cwd: e.Cwd, Server: e.Server}
	for _, p := range requestKept(1, e, input, taken, texts) {
		k.Keys, k.Pieces = append(k.Keys, p.key), append(k.Pieces, p.b)
	}
	k.Door = texts.size()
	return k
}

// stepShown is what a tool step's entry keeps as its row draws its summary
// (ToolStepRow.vue: markHidden, in one line), where that differs from the
// summary as it is (kept under the entry's words): one piece under
// PartShown, none where it does not differ. A summary is at most
// MaxEntrySummary bytes, so its text is within stepShownBound. A step of
// Conductor's own tools is drawn as words of the page's (conductorStep):
// those are not kept so.
func stepShown(summary string) []byte {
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
	return w.b
}

// lineKeys are the members the card reads its one line from, by the
// entry's plain words (readCardInput).
var lineKeys = map[string][]string{
	"command": {"command", "cmd"},
	"file":    {"file_path", "notebook_path", "path"},
	"read":    {"file_path", "notebook_path", "path", "pattern"},
	"skill":   {"skill"},
}
