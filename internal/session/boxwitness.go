package session

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The box shows tracked input (#1191): a witness that only refuses.
//
// The agent's prompt shapes take no box whose first row is a dialog's
// choice, so a box holding text that looks like one (a digit, "1.", "1. fix
// the bug") is not the agent's prompt by them, and every line Conductor
// types stays refused there. What the witness adds is one fact: the box's
// first row shows exactly the text the session's model of the box holds as
// typed (inputBox: keys the session wrote that it did not know to be going
// to a dialog). That is evidence of tracked input, not proof of who typed
// it, nor that the screen is the agent's prompt.
//
// It is read by refusals alone: an empty-box line is held (Submit,
// ErrBoxHoldsText), a crew member is kept in its terminal (KeepsTerminal),
// a member's move is refused (moveMember). It never makes the agent's
// prompt read as shown (atPrompt, AtPrompt and every reading a line, an
// Enter, an answer or a move goes on by stay as they are), and the box's
// model is not changed by it.

// boxShowsTracked is the witness on one reading of the screen: frame, its
// text (Screen.Lines), uncut whether it is whole, st a snapshot of the box's
// model, shape the agent's prompt shape and read the session's reading of
// its prompt (promptRead). It is a pure function of them: it takes no lock
// and changes nothing. It holds when the model holds plain text, not
// edited (an Enter after it or not: the row is the evidence that the Enter
// did not take it); a row of the frame is a mark (one character that is no
// letter, digit or space), its spaces and exactly that text, every Unicode
// space a plain one and the spaces at either end left out, as the screen
// shows them; and the frame with that text put back as one word
// (promptHolds) is the agent's prompt by read, that row its box's first
// row. Text that does not fit on the box's first row is never a witness.
func boxShowsTracked(frame string, uncut bool, st boxState, shape *regexp.Regexp, read func(string) bool) bool {
	if shape == nil || !uncut || st.edited {
		return false
	}
	want := strings.Trim(plainSpaces(st.typed), " ")
	if want == "" {
		return false
	}
	lines := strings.Split(plainSpaces(frame), "\n")
	for i, line := range lines {
		rest := strings.TrimLeft(line, " ")
		r, n := utf8.DecodeRuneInString(rest)
		if n == 0 || r == utf8.RuneError || unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsSpace(r) {
			continue
		}
		body := rest[n:]
		text := strings.TrimLeft(body, " ")
		if strings.TrimRight(text, " ") != want {
			continue
		}
		put := append([]string(nil), lines...)
		put[i] = line[:len(line)-len(rest)] + rest[:n] + body[:len(body)-len(text)] + promptHolds
		back := strings.Join(put, "\n")
		if !read(back) {
			continue
		}
		if at, ok := boxFirstRowAt(back, shape); ok && at == i {
			return true
		}
	}
	return false
}

// boxFirstRowAt is the line index of the agent's prompt box's first row on
// text, a frame with every Unicode space a plain one, as boxFirstRow finds
// that row; ok is false where it finds none.
func boxFirstRowAt(text string, shape *regexp.Regexp) (int, bool) {
	at := shape.FindStringIndex(text)
	if at == nil {
		return 0, false
	}
	from := strings.LastIndexByte(text[:at[0]], '\n') + 1
	first := strings.Count(text[:from], "\n")
	for k, line := range strings.Split(text[from:at[1]], "\n") {
		trimmed := strings.TrimLeft(line, " ")
		if trimmed == "" || strings.Trim(trimmed, "─━ ") == "" {
			continue
		}
		r, _ := utf8.DecodeRuneInString(trimmed)
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return 0, false
		}
		return first + k, true
	}
	return 0, false
}

// promptReading is one reading of the terminal's screen: at whether it is
// the agent's prompt by its shape with no dialog's numbered choice on it
// (atPrompt, today's reading), and occupied whether the box shows tracked
// input on the same frame (boxShowsTracked), the box's model a snapshot
// taken just before. Both are false for an agent with no prompt shape and
// for a session that runs as a chat.
func (s *Local) promptReading() (at, occupied bool) {
	if s.way.Load() != nil || s.opts.PromptShape == nil || s.shot == nil {
		return false, false
	}
	st := s.box.state()
	text, _, uncut, _, _ := s.shot.Frame()
	return uncut && s.promptRead(text), boxShowsTracked(text, uncut, st, s.opts.PromptShape, s.promptRead)
}

// KeepsTerminal says a crew member's session that runs in its terminal is
// to stay there: a person's text was typed into it (the mark that refuses
// its move, MoveFresh), or its box shows tracked input (boxShowsTracked).
// It only refuses: the engine asks it before it waits for the member's
// prompt, and a yes keeps the member in its terminal at once.
func (s *Local) KeepsTerminal() bool {
	if s.way.Load() != nil {
		return false
	}
	if s.typedText.Load() {
		return true
	}
	_, occupied := s.promptReading()
	return occupied
}
