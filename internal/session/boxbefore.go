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
	return regionAt(text, first), true
}

// boxRegionFor is boxRegion for a frame that may show line, a line's text:
// where the frame as it is gives no box (a long line wraps past the rows a
// shape takes), the box is found on the frame with the line's last place
// put back as one word (promptHolds), as promptHolding finds the prompt
// holding a text, and the region is read from the frame as it is, from that
// row down. One reader for both: the Enter's permission through the prompt
// holding the text never comes without it.
func boxRegionFor(text, line string, shape *regexp.Regexp) (content string, ok bool) {
	if content, ok := boxRegion(text, shape); ok || shape == nil {
		return content, ok
	}
	words := strings.Fields(line)
	if len(words) == 0 {
		return "", false
	}
	quoted := make([]string, len(words))
	for i, w := range words {
		quoted[i] = regexp.QuoteMeta(w)
	}
	re, err := regexp.Compile(strings.Join(quoted, `\s+`))
	if err != nil {
		return "", false
	}
	all := re.FindAllStringIndex(text, -1)
	if len(all) == 0 {
		return "", false
	}
	at := all[len(all)-1]
	first, ok := boxFirstRowAt(text[:at[0]]+promptHolds+text[at[1]:], shape)
	if !ok || first > strings.Count(text[:at[0]], "\n") {
		return "", false
	}
	return regionAt(text, first), true
}

// regionAt is the content of the input region whose first row is row first
// of text (boxRegion).
//
// The region is the agent's input by its own box: a box closed by a rule
// under it (Claude Code's) is every row from its first down to that rule,
// blank rows among them; a box with none (Codex's composer) is every row
// from its first down to the footer, the shape's last row (the frame ends
// with it), the blank rows that part the input from the footer, and what
// stands between them and the footer (a status row), left out, and blank
// rows inside the input kept. Nothing under the rule or in the footer is in
// it.
func regionAt(text string, first int) string {
	lines := strings.Split(text, "\n")
	row := strings.TrimLeft(lines[first], " ")
	_, n := utf8.DecodeRuneInString(row)
	end := len(lines)
	ruled := false
	for i := first + 1; i < len(lines); i++ {
		if t := strings.TrimSpace(lines[i]); t != "" && strings.Trim(t, "─━ ") == "" {
			end, ruled = i, true
			break
		}
	}
	if !ruled {
		// The footer: the frame's last row that is not blank.
		footer := len(lines) - 1
		for footer > first && strings.TrimSpace(lines[footer]) == "" {
			footer--
		}
		end = footer
		if footer == first {
			end = first + 1
		}
		// The last blank row above the footer parts the input from it.
		for i := end - 1; i > first; i-- {
			if strings.TrimSpace(lines[i]) == "" {
				end = i
				break
			}
		}
	}
	rows := append([]string{row[n:]}, lines[first+1:end]...)
	return strings.TrimSpace(strings.Join(rows, "\n"))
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
	found, before := lineInBox(frame, uncut, text, was, shape)
	return found && before
}

// lineInBox reads frame, whole (uncut), for text in the box's input region
// (boxRegionFor), the region reading otherwise than was: found and before
// as boxEndsWith says. A frame whose region still reads was shows nothing
// of this write.
func lineInBox(frame string, uncut bool, text string, was boxEcho, shape *regexp.Regexp) (found, before bool) {
	if !uncut {
		return false, false
	}
	content, ok := boxRegionFor(plainSpaces(frame), text, shape)
	now := boxEcho{content, ok}
	if !ok || now == was {
		return false, false
	}
	return boxEndsWith(content, text)
}

// boxEchoNow is the region as the screen reads now, and whether the frame
// is whole (a frame that is not whole shows no region).
func (s *Local) boxEchoNow() (boxEcho, bool) {
	frame, _, uncut, _, _ := s.shot.Frame()
	if !uncut {
		return boxEcho{}, false
	}
	return boxEchoOn(frame, s.opts.PromptShape), true
}

// enterAfterEcho is the Enter's reading for a line typed only into an empty
// box, its text typed: refused (errTextBefore) where the box shows the text
// after something that stood there (textBeforeOn), else as every line's
// Enter is (atPromptForEnterOn), both on one reading of the frame. ok says
// the Enter may be written.
//
// The prompt holding the text (promptHolding: the text put back as one
// word) never allows the Enter by itself: only where the box's region is
// read and shows the text with nothing but spaces before it.
func (s *Local) enterAfterEcho(typed string, was boxEcho) (textBefore, ok bool) {
	frame, _, uncut, _, _ := s.shot.Frame()
	found, before := lineInBox(frame, uncut, typed, was, s.opts.PromptShape)
	if found && before {
		return true, false
	}
	if !uncut {
		return false, false
	}
	if s.promptRead(frame) {
		return false, true
	}
	return false, found && len(strings.Fields(typed)) > 0 && promptHolding(frame, typed, s.promptRead)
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
	for {
		// A frame that is not whole is no echo: the wait goes on.
		if now, whole := s.boxEchoNow(); whole && now != was {
			return
		}
		s.echoLooks.Add(1)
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
