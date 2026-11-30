package session

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"
)

// A line typed only into an empty prompt box (Submission.EmptyBox, #1142)
// waits while the agent's box visibly begins with what was typed into it.

// The prompt boxes, drawn by hand after the boxes the agents draw: the
// box's own rows and the cursor's sequences alone, each frame a
// synchronized update that hides the cursor as it begins.
//
// Claude Code's: a rule, the ❯ mark in column 1 and a no-break space in
// column 2, the box's text from column 3, a rule, the footer. A fresh box
// shows its placeholder's words as plain text of the row until its first
// prompt is sent; a blank box shows only after a turn and during one. As
// it runs by default it never shows the terminal's cursor; with its own
// cursor shown, the cursor stands at the caret (claudeBox's shown).
//
// Codex's after the repository's own raw screen (codexUpdateOverSplash in
// question_test.go): the mark on row 21, the input from column 3, the
// footer on row 24, the cursor placed at the caret and shown.
func claudeBox(rows []string, caretRow, caretCol int, shown bool) string {
	box := ""
	for i, r := range rows {
		if i == 0 {
			box += "❯\u00a0" + r
		} else {
			box += "\r\n" + r
		}
	}
	return "\x1b[?2026h\x1b[?25l\x1b[2J\x1b[H" + rule80 + "\r\n" + box + "\r\n" + rule80 + "\r\n  ? for shortcuts" + caretAt(caretRow+1, caretCol, shown) + "\x1b[?2026l"
}

// claudeHolding is Claude Code's box holding text on its first row, the
// cursor after it, shown or not.
func claudeHolding(text string, shown bool) string {
	return claudeBox([]string{text}, 1, 3+len([]rune(text)), shown)
}

func codexBox(text string, col int, shown bool) string {
	return "\x1b[?2026h\x1b[?25l\x1b[1;1H\x1b[J\x1b[21;1H\x1b[1m›\x1b[21;3H\x1b[22m" + text +
		"\x1b[24;3H\x1b[22m\x1b[1m?\x1b[24;5H\x1b[22mfor\x1b[24;9Hshortcuts\x1b[39m\x1b[49m\x1b[0m" + caretAt(21, col, shown) + "\x1b[?2026l"
}

// caretAt places the cursor at row, col (1-based) and shows it, or leaves
// it hidden.
func caretAt(row, col int, shown bool) string {
	s := fmt.Sprintf("\x1b[%d;%dH", row, col)
	if shown {
		s += "\x1b[?25h"
	}
	return s
}

const (
	claudePlaceholder = `Try "fix lint errors"`
	codexPlaceholder  = "\x1b[2m\x1b[2mAsk Codex to do anything"
)

// The boxes: Claude Code's fresh box with its placeholder, as it draws it
// by default (its cursor hidden) and with its cursor shown at the box's
// start; its blank box after a turn; a word in it; Codex's composer with
// its placeholder and with a word.
var (
	claudePlaceholderBox      = claudeBox([]string{claudePlaceholder}, 1, 3, false)
	claudePlaceholderBoxShown = claudeBox([]string{claudePlaceholder}, 1, 3, true)
	claudeBlankBox            = claudeBox([]string{""}, 1, 3, false)
	claudeWordBox             = claudeHolding("pear", false)
	codexPlaceholderBox       = codexBox(codexPlaceholder, 3, true)
	codexWordBox              = codexBox("pear", 7, true)
)

// boxModel is the model after writes, each its own write, on a screen
// that never shows the agent's prompt.
func boxModel(writes ...string) boxState {
	var b inputBox
	for i, w := range writes {
		b.wrote([]byte(w), false, false, uint64(i+1), func() boxView { return boxView{fed: uint64(i + 1)} })
	}
	return b.state()
}

// TestTheBoxsModelFollowsASimpleLineEditor: characters are appended (a
// paste's text, UTF-8, a kitty keyboard report of one), Backspace and DEL
// take the last, Ctrl-W the last word, Ctrl-U and Ctrl-C clear; a
// terminal's reports, the pointer's moves and releases, a lone Escape and
// an Enter into an empty box do nothing, and so does every key the model
// does not follow with nothing typed (Shift+Tab, an arrow, Tab, Home, an
// Alt key, a mouse press). On text, those keys, a new line, a paste of
// more than one line, a key after an Enter no frame has judged and text
// past its bound make it edited. Ctrl-U on edited text clears nothing.
func TestTheBoxsModelFollowsASimpleLineEditor(t *testing.T) {
	long := strings.Repeat("a", maxBoxRunes+1)
	for _, tc := range []struct {
		name   string
		writes []string
		typed  string
		edited bool
	}{
		{"characters", []string{"pe", "ar"}, "pear", false},
		{"UTF-8 and a kitty key", []string{"é", "\x1b[97u\x1b[65;2u"}, "éaA", false},
		{"Backspace and DEL", []string{"pexx\x7f\b", "ar"}, "pear", false},
		{"Ctrl-W", []string{"one two  \x17"}, "one ", false},
		{"Ctrl-U", []string{"pear\x15"}, "", false},
		{"Ctrl-C", []string{"pear\x1b[D\x03"}, "", false},
		{"a paste", []string{"\x1b[200~pe", "ar\x1b[201~"}, "pear", false},
		{"reports and the pointer", []string{"\x1b[12;3R\x1b[?62;22c\x1b[I\x1b]11;rgb:0000/0000/0000\x1b\\\x1b[<35;10;5M\x1b[<0;10;5m\x1b[<64;1;1M\x1b"}, "", false},
		{"an Enter into an empty box", []string{"\r", "\r"}, "", false},
		{"keys not followed, nothing typed", []string{"\x1b[Z", "\x1b[B", "\t", "\x1bOH", "\x1bb", "\x1b[<0;10;5M", "\x1b[M !!", "\x7f", "\x17"}, "", false},
		{"an Enter after text", []string{"pear\r"}, "pear", false},
		{"Ctrl-U after an Enter", []string{"pear\r", "\x15"}, "", false},
		{"a key after an Enter", []string{"pear\r", "x"}, "pear", true},
		{"Backspace after an Enter no frame judged", []string{"pear\r", "\x7f"}, "pear", true},
		{"a cursor key on text", []string{"pear\x1b[D"}, "pear", true},
		{"Ctrl-U on edited text", []string{"pear\x1b[D", "\x15"}, "pear", true},
		{"Tab on text", []string{"a\t"}, "a", true},
		{"a new line", []string{"a\x1b\r"}, "a", true},
		{"Ctrl-J", []string{"a\n"}, "a", true},
		{"a paste of two lines", []string{"\x1b[200~a\rb\x1b[201~"}, "ab", true},
		{"past its bound", []string{long}, long[:maxBoxRunes], true},
	} {
		got := boxModel(tc.writes...)
		if got.typed != tc.typed || got.edited != tc.edited {
			t.Errorf("%s: %q edited %v, want %q edited %v", tc.name, got.typed, got.edited, tc.typed, tc.edited)
		}
	}
	var b inputBox
	none := func() boxView { return boxView{} }
	b.wrote([]byte("pear"), true, false, 1, none)
	if st := b.state(); !st.empty() {
		t.Fatalf("keys to a dialog: %+v", st)
	}
	b.wrote([]byte("pear"), false, false, 2, none)
	b.wrote([]byte("\x1b[I\r"), false, false, 3, none)
	if st := b.state(); st.mark != 3 || !st.entered {
		t.Fatalf("an Enter after text is a key the screen judges: %+v", st)
	}
	b.wrote([]byte("\x1b[O"), false, false, 4, none)
	if st := b.state(); st.mark != 3 {
		t.Fatalf("a report moved the mark: %d", st.mark)
	}
}

// TestTheBoxsFirstRowIsReadOnTheAgentsScreens: the row of the prompt's
// mark, after the mark and its space (Claude Code's no-break space among
// them), on each agent's box; a second row is never the first.
func TestTheBoxsFirstRowIsReadOnTheAgentsScreens(t *testing.T) {
	claude, codex := builtInShape(t, "claude"), builtInShape(t, "codex")
	for _, tc := range []struct {
		name  string
		shape *regexp.Regexp
		frame string
		after string
	}{
		{"Claude Code's placeholder", claude, claudePlaceholderBox, claudePlaceholder},
		{"Claude Code's blank box", claude, claudeBlankBox, ""},
		{"Claude Code's word", claude, claudeWordBox, "pear"},
		{"Claude Code's second row begun with a bullet", claude, claudeBox([]string{"Steps:", "  - "}, 2, 5, true), "Steps:"},
		{"Codex's placeholder", codex, codexPlaceholderBox, "Ask Codex to do anything"},
		{"Codex's word", codex, codexWordBox, "pear"},
	} {
		sc := NewScreen(80, 24)
		sc.Write([]byte(tc.frame))
		if _, _, after, ok := boxFirstRow(sc.Lines(), tc.shape); !ok || after != tc.after {
			t.Errorf("%s: %q (ok %v), want %q", tc.name, after, ok, tc.after)
		}
	}
}

// drawFrame writes frame, a synchronized update, as the agent's output and
// waits until the screen the box is read from has fed it whole.
func drawFrame(t *testing.T, s *Local, p *fakeProc, frame string) {
	t.Helper()
	before := s.shot.Fed()
	p.outW.Write([]byte(frame))
	if !waitFor(10*time.Second, func() bool {
		v := s.shot.Seen()
		return v.Fed > before && v.Uncut
	}) {
		t.Fatalf("the frame was never drawn: %q", s.ScreenLines(24))
	}
}

// typeKeys writes a person's keys through sub and reads them off p.
func typeKeys(t *testing.T, s *Local, p *fakeProc, sub *Subscription, keys string) {
	t.Helper()
	if err := s.Input(sub, []byte(keys)); err != nil {
		t.Fatal(err)
	}
	if got := written(t, p); got != keys {
		t.Fatalf("the keys written: %q", got)
	}
}

// emptyBoxLine is a crew member's prompt as the engine submits it.
var emptyBoxLine = Submission{Text: "Task t1: read the brief", ByName: "crew", EmptyBox: true}

// typedAlone submits the line and wants it typed and entered alone.
func typedAlone(t *testing.T, s *Local, p *fakeProc, what string) {
	t.Helper()
	res, err := s.Submit(t.Context(), emptyBoxLine)
	if err != nil || !res.Entered {
		t.Fatalf("%s: %+v %v", what, res, err)
	}
	if got := written(t, p) + written(t, p); got != emptyBoxLine.Text+"\r" {
		t.Fatalf("%s: written %q", what, got)
	}
}

// held submits the line and wants it refused with want, nothing written.
func held(t *testing.T, s *Local, p *fakeProc, want error, what string) {
	t.Helper()
	res, err := s.Submit(t.Context(), emptyBoxLine)
	if err != want || res.Typed {
		t.Fatalf("%s: %+v %v, want %v", what, res, err, want)
	}
	nothingIn(t, s, p)
}

// TestAnUntouchedSessionIsNeverHeldByItsBoxWhateverItsAgentDraws: nothing
// typed went in (a terminal's reports, the pointer's moves and the keys a
// model with nothing typed does not follow type nothing), so the line is
// typed and entered at once whatever the agent draws in its box and does
// with its cursor: a word of its own, its placeholder, its cursor never
// shown, for an agent with each built-in shape and one with none. No
// agent, built-in or custom, waits for good by the box's rule.
func TestAnUntouchedSessionIsNeverHeldByItsBoxWhateverItsAgentDraws(t *testing.T) {
	for _, tc := range []struct {
		name  string
		shape *regexp.Regexp
		frame string
	}{
		{"Claude Code, a word it drew, its cursor hidden", builtInShape(t, "claude"), claudeWordBox},
		{"Claude Code, its placeholder, its cursor hidden", builtInShape(t, "claude"), claudePlaceholderBox},
		{"Codex, a word it drew", builtInShape(t, "codex"), codexWordBox},
		{"Codex, its cursor never shown", builtInShape(t, "codex"), codexBox(codexPlaceholder, 3, false)},
		{"no shape, a shell's prompt", nil, "\x1b[?2026h\x1b[?25luser@host:~$ pear\x1b[?2026l"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, p := newLocalWith(t, quiet(Options{PromptShape: tc.shape}))
			typeKeys(t, s, p, controller(t, s, "ann"), "\x1b[I\x1b[<35;10;5M\x1b")
			drawFrame(t, s, p, tc.frame)
			typedAlone(t, s, p, "the line")
		})
	}
}

// TestKeysNotFollowedInAnEmptyBoxHoldNothing: Shift+Tab, an arrow and Tab
// pressed in a fresh box that holds nothing: the line is typed into the
// box, its placeholder showing and its cursor hidden.
func TestKeysNotFollowedInAnEmptyBoxHoldNothing(t *testing.T) {
	s, p := newLocalWith(t, quiet(Options{PromptShape: builtInShape(t, "claude")}))
	sub := controller(t, s, "ann")
	drawFrame(t, s, p, claudePlaceholderBox)
	for _, k := range []string{"\x1b[Z", "\x1b[B", "\t"} {
		typeKeys(t, s, p, sub, k)
	}
	drawFrame(t, s, p, claudePlaceholderBox)
	typedAlone(t, s, p, "the empty box")
}

// TestADownAtTheTrustQuestionTypedInTheTerminalHoldsNothing: Claude Code's
// trust question answered in the terminal as its catalog entry answers it,
// Down then Enter, each its own write (the Down is no answer of its own):
// the fresh box after it, its placeholder showing and its cursor hidden,
// takes the line.
func TestADownAtTheTrustQuestionTypedInTheTerminalHoldsNothing(t *testing.T) {
	s, p := newLocalWith(t, quiet(Options{PromptShape: builtInShape(t, "claude"),
		TrustPattern: regexp.MustCompile(`Is\s*this\s*a\s*project\s*you\s*created\s*or\s*one\s*you\s*trust\?`),
		TrustAnswers: []Option{{Label: "Yes, I trust this folder", Input: "\x1b[B\r"}, {Label: "No, exit", Input: "\r"}}}))
	sub := controller(t, s, "ann")
	p.outW.Write([]byte("\x1b[2J\x1b[H Is this a project you created or one you trust?\r\n ❯ 1. No, exit\r\n   2. Yes, I trust this folder\r\n Enter to confirm"))
	waitAttention(t, s, func(a Attention) bool { return a.Source == SourceTrust })
	typeKeys(t, s, p, sub, "\x1b[B")
	typeKeys(t, s, p, sub, "\r")
	drawFrame(t, s, p, claudePlaceholderBox)
	if st := s.box.state(); !st.empty() {
		t.Fatalf("the trust question's keys count as text in the box: %+v", st)
	}
	if err := s.boxRefusal(); err != nil {
		t.Fatalf("the fresh box: %v", err)
	}
}

// TestALineWaitsWhileThePromptBoxBeginsWithAPersonsWord: a word a person
// typed before the agent's box was drawn (while it loads), shown at the
// start of the box, holds the line, nothing of it written, for as many
// looks as it shows; cleared (Ctrl-U, the placeholder after the mark
// again) the line is typed and entered alone. So it is for a word typed
// and deleted with Backspace, and for a key the box never showed (it went
// elsewhere, or the agent dropped it).
func TestALineWaitsWhileThePromptBoxBeginsWithAPersonsWord(t *testing.T) {
	for _, tc := range []struct {
		name               string
		agent              string
		word, empty, after string
	}{
		{"Claude Code", "claude", claudeWordBox, claudePlaceholderBox, claudeBlankBox},
		{"Codex", "codex", codexWordBox, codexPlaceholderBox, codexPlaceholderBox},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, p := newLocalWith(t, quiet(Options{PromptShape: builtInShape(t, tc.agent)}))
			sub := controller(t, s, "ann")
			typeKeys(t, s, p, sub, "pear")
			for range 3 {
				drawFrame(t, s, p, tc.word)
				held(t, s, p, ErrBoxHoldsText, "the box holding a word")
			}
			typeKeys(t, s, p, sub, "\x15")
			drawFrame(t, s, p, tc.empty)
			typedAlone(t, s, p, "the box cleared")
			drawFrame(t, s, p, tc.after)

			typeKeys(t, s, p, sub, "pe")
			typeKeys(t, s, p, sub, "\x7f\x7f")
			drawFrame(t, s, p, tc.after)
			typedAlone(t, s, p, "a word deleted")
			drawFrame(t, s, p, tc.after)

			typeKeys(t, s, p, sub, "?")
			drawFrame(t, s, p, tc.after)
			typedAlone(t, s, p, "a key the box does not show")
		})
	}
}

// TestAnEnterTheAgentDroppedLeavesTheWordHolding: a word and an Enter
// written as one input before the agent has drawn anything: the agent
// keeps the word in its box and drops the Enter. The screen decides: the
// line waits while the box begins with the word, and the Enter it shows
// dropped is void, so four Backspaces that empty the box (the placeholder
// after the mark again) let the line go with no Enter. A word the box no
// longer shows after its Enter (sent) is forgotten. An Enter into an
// empty box changes nothing.
func TestAnEnterTheAgentDroppedLeavesTheWordHolding(t *testing.T) {
	s, p := newLocalWith(t, quiet(Options{PromptShape: builtInShape(t, "claude")}))
	sub := controller(t, s, "ann")
	typeKeys(t, s, p, sub, "pear\r")
	drawFrame(t, s, p, claudeWordBox)
	held(t, s, p, ErrBoxHoldsText, "the word kept, its Enter dropped")
	typeKeys(t, s, p, sub, "\x7f\x7f\x7f\x7f")
	drawFrame(t, s, p, claudePlaceholderBox)
	typedAlone(t, s, p, "the word deleted")

	s, p = newLocalWith(t, quiet(Options{PromptShape: builtInShape(t, "claude")}))
	sub = controller(t, s, "ann")
	typeKeys(t, s, p, sub, "pear\r")
	drawFrame(t, s, p, claudeBlankBox)
	typedAlone(t, s, p, "the word sent")
	if st := s.box.state(); !st.empty() {
		t.Fatalf("the word sent is still kept: %+v", st)
	}
	typeKeys(t, s, p, sub, "\r")
	drawFrame(t, s, p, claudePlaceholderBox)
	typedAlone(t, s, p, "an Enter into an empty box")
}

// TestEditedTextWaitsForABlankBoxOrAnEnterAtThePrompt: the live look's own
// steps. A word typed before the agent drew anything, then Left and "x"
// (the box "peaxr"), then Ctrl-U, which deletes only what stands before
// the caret (the box "r", the cursor shown at the box's start): the line
// still waits, nothing of it written. An Enter at the agent's prompt lets
// it go at the next frame of the prompt, the line typed alone.
func TestEditedTextWaitsForABlankBoxOrAnEnterAtThePrompt(t *testing.T) {
	s, p := newLocalWith(t, quiet(Options{PromptShape: builtInShape(t, "claude")}))
	sub := controller(t, s, "ann")
	typeKeys(t, s, p, sub, "pear")
	drawFrame(t, s, p, claudeHolding("pear", true))
	typeKeys(t, s, p, sub, "\x1b[D")
	typeKeys(t, s, p, sub, "x")
	drawFrame(t, s, p, claudeBox([]string{"peaxr"}, 1, 7, true))
	held(t, s, p, ErrBoxHoldsEditedText, "the box edited")
	typeKeys(t, s, p, sub, "\x15")
	drawFrame(t, s, p, claudeBox([]string{"r"}, 1, 3, true))
	held(t, s, p, ErrBoxHoldsEditedText, "Ctrl-U, an r after the caret")
	typeKeys(t, s, p, sub, "\r")
	drawFrame(t, s, p, claudeBlankBox)
	typedAlone(t, s, p, "an Enter at the prompt")

	// Cleared behind a fresh box's placeholder: an Enter at the prompt into
	// the cleared box lets it go, the placeholder still showing.
	s, p = newLocalWith(t, quiet(Options{PromptShape: builtInShape(t, "claude")}))
	sub = controller(t, s, "ann")
	typeKeys(t, s, p, sub, "pear\x1b[D")
	drawFrame(t, s, p, claudeWordBox)
	held(t, s, p, ErrBoxHoldsEditedText, "edited text in the box")
	typeKeys(t, s, p, sub, "\x1b[C\x7f\x7f\x7f\x7f")
	drawFrame(t, s, p, claudePlaceholderBoxShown)
	held(t, s, p, ErrBoxHoldsEditedText, "the placeholder, edited text cleared")
	typeKeys(t, s, p, sub, "\r")
	drawFrame(t, s, p, claudePlaceholderBox)
	typedAlone(t, s, p, "an Enter into the cleared box")

	// A blank box lets it go with no Enter.
	s, p = newLocalWith(t, quiet(Options{PromptShape: builtInShape(t, "claude")}))
	typeKeys(t, s, p, controller(t, s, "ann"), "pear\x1b[D")
	drawFrame(t, s, p, claudeBlankBox)
	typedAlone(t, s, p, "a blank box")
	if !errors.Is(ErrBoxHoldsEditedText, ErrBoxHoldsText) {
		t.Fatal("edited text's refusal is no kind of ErrBoxHoldsText")
	}
}

// TestEditedTextAndAnEnterBeforeThePromptStillHold: edited text and an
// Enter written while the agent loads (no frame of its prompt yet): the
// Enter lets nothing go, and the line waits at the box holding the text
// and at its placeholder, the cursor shown at the box's start.
func TestEditedTextAndAnEnterBeforeThePromptStillHold(t *testing.T) {
	s, p := newLocalWith(t, quiet(Options{PromptShape: builtInShape(t, "claude")}))
	sub := controller(t, s, "ann")
	typeKeys(t, s, p, sub, "pear\x1b[D")
	typeKeys(t, s, p, sub, "\r")
	drawFrame(t, s, p, claudeHolding("pear", true))
	held(t, s, p, ErrBoxHoldsEditedText, "the box holding the text")
	drawFrame(t, s, p, claudePlaceholderBoxShown)
	held(t, s, p, ErrBoxHoldsEditedText, "the placeholder")
}

// TestABulletOnTheBoxsSecondRowIsNotItsStart: text typed, a new line made
// with the agent's own key, and a bullet begun on the box's second row,
// the cursor shown after it: the second row is not the box's first, and
// the line waits.
func TestABulletOnTheBoxsSecondRowIsNotItsStart(t *testing.T) {
	s, p := newLocalWith(t, quiet(Options{PromptShape: builtInShape(t, "claude")}))
	typeKeys(t, s, p, controller(t, s, "ann"), "Steps:\x1b\r- ")
	drawFrame(t, s, p, claudeBox([]string{"Steps:", "  - "}, 2, 5, true))
	held(t, s, p, ErrBoxHoldsEditedText, "a bullet on the second row")
}

// TestAnAgentWithNoShapeIsNeverHeldByItsBox: an agent with no prompt
// shape gets its line as before, whatever was typed and whatever it draws.
func TestAnAgentWithNoShapeIsNeverHeldByItsBox(t *testing.T) {
	s, p := newLocalWith(t, quiet(Options{}))
	typeKeys(t, s, p, controller(t, s, "ann"), "pear\x1b[D")
	drawFrame(t, s, p, "\x1b[?2026h\x1b[2J\x1b[H( O)> pear\x1b[?2026l")
	typedAlone(t, s, p, "the line")
}

// TestAWordNotDrawnYetHoldsTheLine: the box drawn empty and a person's key
// written after it: until the agent has drawn anything since the key went
// in, the screen is the one before it, and the line waits; drawn, it is
// judged by the screen.
func TestAWordNotDrawnYetHoldsTheLine(t *testing.T) {
	s, p := newLocalWith(t, quiet(Options{PromptShape: builtInShape(t, "claude")}))
	drawFrame(t, s, p, claudePlaceholderBox)
	typeKeys(t, s, p, controller(t, s, "ann"), "p")
	held(t, s, p, ErrBoxHoldsText, "before the key is drawn")
	drawFrame(t, s, p, claudeHolding("p", false))
	held(t, s, p, ErrBoxHoldsText, "the key drawn")
}

// TestAWordTypedAsTheLineWaitsForTheWriterHoldsIt: the writer is held on
// a person's earlier write (an arrow key, the box's model edited no more
// than a Ctrl-U undoes) and the person's word is queued behind it before
// the line: the line's look, before its text, finds nothing typed, and the
// writer, taking the text after the word, refuses it (the text's guard),
// nothing of it written. Without the guard the line would be typed after
// the word.
func TestAWordTypedAsTheLineWaitsForTheWriterHoldsIt(t *testing.T) {
	s, p := newLocalWith(t, quiet(Options{PromptShape: builtInShape(t, "claude"), InputWait: 30 * time.Second}))
	drawFrame(t, s, p, claudePlaceholderBox)
	sub := controller(t, s, "ann")
	gate := make(chan struct{})
	p.onBytes = func(b []byte) {
		if string(b) == "\x1b[I" {
			<-gate
		}
	}
	keys := make(chan error, 2)
	go func() { keys <- s.Input(sub, []byte("\x1b[I")) }()
	untilWaiting(t, s, 0)
	go func() { keys <- s.Input(sub, []byte("pear")) }()
	untilWaiting(t, s, 1)
	line := make(chan error, 1)
	go func() {
		_, err := s.Submit(t.Context(), emptyBoxLine)
		line <- err
	}()
	untilWaiting(t, s, 2)
	close(gate)
	if err := <-line; !errors.Is(err, ErrBoxHoldsText) {
		t.Fatalf("the line: %v", err)
	}
	for range 2 {
		if err := <-keys; err != nil {
			t.Fatal(err)
		}
	}
	if a, b := written(t, p), written(t, p); a != "\x1b[I" || b != "pear" {
		t.Fatalf("written %q, %q", a, b)
	}
	nothingIn(t, s, p)
}

// TestAChoicesKeysAreNotTextInTheBox: a reply's keys to a question the
// session shows (a choice's "y") go to its dialog, not the box.
func TestAChoicesKeysAreNotTextInTheBox(t *testing.T) {
	s, p := newLocalWith(t, quiet(Options{PromptShape: builtInShape(t, "codex")}))
	sub := controller(t, s, "ann")
	q := reported(t, s, "Run it?")
	if err := s.AnswerInput(t.Context(), sub, q.ID, []byte("y")); err != nil {
		t.Fatal(err)
	}
	if got := written(t, p); got != "y" {
		t.Fatalf("the choice's keys: %q", got)
	}
	if st := s.box.state(); !st.empty() {
		t.Fatalf("a choice's keys count as text in the box: %+v", st)
	}
}

// TestAStartupAnswerTypedInTheTerminalIsNotTextInTheBox: a person's digit
// typed in the terminal at a startup question the session shows (Codex's
// "Skip until next version") answers it, and is no text in the box; a
// letter typed there is.
func TestAStartupAnswerTypedInTheTerminalIsNotTextInTheBox(t *testing.T) {
	upd := []Option{{Label: "Skip this update", Input: "\x1b"}, {Label: "Skip until next version", Input: "3"}}
	s, p := newLocalWith(t, quiet(Options{PromptShape: builtInShape(t, "codex"), Questions: []StartupQuestion{{
		Pattern: regexp.MustCompile(`(?i)update\s*now\s*\(\s*runs`),
		Words:   regexp.MustCompile(`(?i)(update\s*available)\W*?(\d+(?:\.\d+)+\s*(?:→|->)\s*\d+(?:\.\d+)+)`),
		Answers: upd,
	}}}))
	sub := controller(t, s, "ann")
	p.outW.Write([]byte(codexUpdateScreen))
	waitAttention(t, s, func(a Attention) bool { return a.Source == SourceTrust })
	typeKeys(t, s, p, sub, "3")
	if st := s.box.state(); !st.empty() {
		t.Fatalf("a startup answer counts as text in the box: %+v", st)
	}
	typeKeys(t, s, p, sub, "x")
	if st := s.box.state(); st.typed != "x" {
		t.Fatalf("a letter at the dialog: %+v", st)
	}
}

// TestATerminalStartedAgainBeginsWithAnEmptyBox: a crew member that runs
// as a chat, a "T" typed in its terminal while its trust question shows
// (no text that keeps it from its chat), its trust answered, its chat not
// started: the terminal started afresh draws its fresh box, whose
// placeholder begins with the "T" typed into the terminal before, and the
// line is typed and entered alone into it. The keys written to the
// terminal before are in no box of the new one.
func TestATerminalStartedAgainBeginsWithAnEmptyBox(t *testing.T) {
	s, p := memberSession(t, false)
	ts := &terminals{}
	ts.cleanup(t)
	draw(t, s, p, memberTrustFrame)
	moveWaitFor(t, "the trust question shown", func() bool {
		att := s.Info().Attention
		return att.State == AttentionNeedsInput && att.Source == SourceTrust && att.ID != ""
	})
	sub := controller(t, s, "ann")
	typeKeys(t, s, p, sub, "T")
	if st := s.box.state(); st.typed != "T" {
		t.Fatalf("the letter at the trust question: %+v", st)
	}
	if err := s.AnswerInput(t.Context(), sub, s.Info().Attention.ID, []byte(memberTrustAnswers[0].Input)); err != nil {
		t.Fatal(err)
	}
	untilIdle(t, s)
	draw(t, s, p, claudePromptRow(""))
	moveWaitFor(t, "the trust question gone", func() bool { return s.Info().Attention.State != AttentionNeedsInput })
	noChat := ProtocolStart(func(context.Context, string) (Child, Protocol, error) {
		return nil, nil, errors.New("the chat's child did not start")
	})
	if err := s.MoveFresh(MoveStarts{Protocol: noChat, Terminal: ts.start, Gone: GroupGone}); !errors.Is(err, ErrMoveFellBack) {
		t.Fatalf("MoveFresh = %v, want the fallback", err)
	}
	ts.mu.Lock()
	fresh := ts.procs[0]
	ts.mu.Unlock()
	if st := s.box.state(); !st.empty() {
		t.Fatalf("the terminal started afresh: %+v", st)
	}
	drawFrame(t, s, fresh, claudePlaceholderBox)
	typedAlone(t, s, fresh, "the fresh terminal's box")
}
