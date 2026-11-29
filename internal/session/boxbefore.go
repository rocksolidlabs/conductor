package session

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// A line typed only into an empty prompt box (Submission.EmptyBox) is never
// entered together with something that stood before it in the box (#1142).
// The session knows exactly what it typed. Where the agent's box, its input
// region alone, shows the line's own text drawn after this very write (its
// last place there) and something visible stands before that text, the
// line's Enter is left out: the line sits after what stood there, not sent, and the session's
// turn is held until a person's Enter in the terminal (SubmitResult
// TextBefore; holdEdit). This is read off the screen, sure where the box's
// model (inputBox), a record of the keys the session saw, is wrong: an
// earlier prompt recalled with Up, a key that went somewhere the session
// did not know.
//
// This rule only ever withholds an Enter: no line is typed that was not
// typed before, and no Enter is written that was not written before.
// Everything it does not refuse is judged as every line's Enter is
// (atPromptForEnter), on the same reading of the frame.
//
// Known limits: a line the agent shows otherwise than typed (a long paste
// it folds), and one it does not draw within the wait for its echo
// (Options.EchoWait), are entered by the rule every line has; text
// standing only after the line's text (the caret moved before it) is not
// noticed; spaces before it cannot be told from the mark's padding.

// errTextBefore refuses the Enter of a line typed only into an empty box
// whose text the box shows with something before it: it is left out, the
// turn held for a person (SubmitResult.TextBefore).
var errTextBefore = errors.New("session: text stood in the agent's prompt box before the line")

// boxRegion is the content of the agent's input region on text, a whole
// frame with every Unicode space a plain one: the box's first row (as
// boxFirstRowAt finds it) and the rows under it down to the first that is
// blank or a rule of box drawing (Claude Code's box ends at its bottom rule,
// Codex's composer at the blank row before its footer), the first row's mark
// and the spaces after it taken off, the rows joined by line breaks, its
// ends trimmed. Nothing outside it (a footer, a menu under the box, the
// conversation above) is in it. ok is false where no box is found.
func boxRegion(text string, shape *regexp.Regexp) (content string, ok bool) {
	if shape == nil {
		return "", false
	}
	first, ok := boxFirstRowAt(text, shape)
	if !ok {
		return "", false
	}
	lines := strings.Split(text, "\n")
	row := strings.TrimLeft(lines[first], " ")
	_, n := utf8.DecodeRuneInString(row)
	rows := []string{row[n:]}
	for _, line := range lines[first+1:] {
		t := strings.TrimSpace(line)
		if t == "" || strings.Trim(t, "─━ ") == "" {
			break
		}
		rows = append(rows, line)
	}
	return strings.TrimSpace(strings.Join(rows, "\n")), true
}

// boxEndsWith reads content, an input region's (boxRegion), for text, a
// line's text: found when content holds the text's words in order, only
// spaces or line breaks between them, and before when, found, anything but
// spaces stands in content before them. The place read is the last one,
// overlaps counted (a repeat that overlaps, "go go" typed after "go", is
// the last words): where content ends with the text it is that ending, and
// where the agent drew the line inside text (the caret moved back before
// it was typed) it is still the line's own place. A pure function of its
// arguments.
func boxEndsWith(content, text string) (found, before bool) {
	words := strings.Fields(text)
	if len(words) == 0 {
		return false, false
	}
	quoted := make([]string, len(words))
	for i, w := range words {
		quoted[i] = regexp.QuoteMeta(w)
	}
	re, err := regexp.Compile(`\A` + strings.Join(quoted, `\s+`))
	if err != nil {
		return false, false
	}
	for i := len(content) - 1; i >= 0; i-- {
		if !utf8.RuneStart(content[i]) || !re.MatchString(content[i:]) {
			continue
		}
		return true, strings.TrimSpace(content[:i]) != ""
	}
	return false, false
}

// boxEcho is what a frame shows of a line just typed into the box: whether
// the region is found and its content.
type boxEcho struct {
	content string
	ok      bool
}

// boxEchoOn reads frame, a whole frame, as boxEcho.
func boxEchoOn(frame string, shape *regexp.Regexp) boxEcho {
	content, ok := boxRegion(plainSpaces(frame), shape)
	return boxEcho{content, ok}
}

// textBeforeOn is the refusal on one reading of the screen: frame, whole
// (uncut), whose region no longer reads as it did as the line's text was
// written (was: no frame that still reads so shows anything of this
// write), ends with text with something visible before it.
func textBeforeOn(frame string, uncut bool, text string, was boxEcho, shape *regexp.Regexp) bool {
	if !uncut {
		return false
	}
	now := boxEchoOn(frame, shape)
	if !now.ok || now == was {
		return false
	}
	found, before := boxEndsWith(now.content, text)
	return found && before
}

// boxEchoNow is the region as the screen reads now.
func (s *Local) boxEchoNow() boxEcho {
	frame, _, uncut, _, _ := s.shot.Frame()
	if !uncut {
		return boxEcho{}
	}
	return boxEchoOn(frame, s.opts.PromptShape)
}

// enterAfterEcho is the Enter's reading for a line typed only into an empty
// box, its text typed: refused (errTextBefore) where the box shows the text
// after something that stood there (textBeforeOn), else as every line's
// Enter is (atPromptForEnterOn), both on one reading of the frame. ok says
// the Enter may be written.
func (s *Local) enterAfterEcho(typed string, was boxEcho) (textBefore, ok bool) {
	frame, _, uncut, _, _ := s.shot.Frame()
	if textBeforeOn(frame, uncut, typed, was, s.opts.PromptShape) {
		return true, false
	}
	return false, s.atPromptForEnterOn(frame, uncut, typed)
}

// awaitBoxEcho waits, up to Options.EchoWait, for the box's input region to
// read otherwise than it did as the line's text was written (was): the
// agent drew the text, or the marker it folds a paste into. It returns at
// once when it does, and after the wait, or as ctx or the session ends,
// when it does not: the Enter is then judged as every line's is.
func (s *Local) awaitBoxEcho(ctx context.Context, was boxEcho) {
	deadline := time.NewTimer(s.opts.EchoWait)
	defer deadline.Stop()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for s.boxEchoNow() == was {
		select {
		case <-deadline.C:
			return
		case <-ctx.Done():
			return
		case <-s.ended:
			return
		case <-tick.C:
		}
	}
}
