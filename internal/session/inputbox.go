package session

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/rocksolidlabs/conductor/internal/proto"
)

// The agent's prompt box, as far as the session can tell whether it holds
// text (#1142). A line typed only into an empty box (Submission.EmptyBox:
// a crew member's prompt, a Brakeman turn's line) is held back only where
// the box visibly begins with what was typed into it.
//
// What was typed (inputBox) is read off every write as the writer makes
// it, from the session's first write (the startup watch included, so a
// word typed while the agent loads counts), by a simple line editor's
// model: a printable character is appended (a paste's text too), Backspace
// or DEL takes the last one, Ctrl-W the last word, Ctrl-U clears, Ctrl-C
// clears, and so does every built-in agent with text in its box. Every
// other key that moves the caret or edits elsewhere (the cursor keys, Home,
// End, Tab, a new line, an Alt key, a mouse press, a paste of more than one
// line), and text past maxBoxRunes, makes text there "edited": the model no
// longer knows it. Such a key with nothing typed changes nothing. A
// person's keys from any viewer count, and so does a line Conductor typed.
// Keys that go to a dialog the session shows (a reply's, AnswerInput; and
// a person's keys in the terminal that the session reads as a startup
// question's answer or a dialog's key) count for nothing.
//
// An Enter does not empty the box in the session's eyes: an agent that is
// still loading keeps the text and drops the Enter. The screen decides, on
// a whole frame of the agent's prompt drawn after the Enter (settle): a
// box that still begins with the text says the Enter was dropped, and it
// is void (the plain model goes on, Backspace after it followed); a box
// that does not says it was sent, and the text is forgotten. A key after
// an Enter that no such frame has judged yet makes the text edited. An
// Enter into an empty box changes nothing, and the Enter of a line
// Conductor typed only at the agent's prompt, written only where the
// screen is that prompt, empties the model (inputBox.sent).
//
// The line is held only for an agent with a prompt shape, and only while
// something is typed and:
//
//   - no frame has been drawn since the last key went in: the screen is
//     the one before it; or, on a whole frame drawn since that shows the
//     agent's prompt,
//   - the text is not edited, and the box's first row (the prompt mark's
//     row, after the mark and its space) begins with the first characters
//     of it, as many as both have (ErrBoxHoldsText); or
//   - the text is edited (ErrBoxHoldsEditedText), until one of two things:
//     a whole frame of the prompt whose first row is blank after the mark,
//     or an Enter written while the agent's prompt was up (the whole frame
//     on the screen as it went in showed it), which lets it go there and
//     then, under the model's lock, keys after it new text: that Enter sent
//     the text, or went into a cleared box. That release is best effort
//     (an Enter can reach a dialog drawn between the look and the write, or
//     be the agent's new line); where it is wrong, a line typed only into an
//     empty box is still never entered after what stood there
//     (boxbefore.go). An Enter written before the prompt showed (the agent
//     loading) lets nothing go. A placeholder the agent draws in an empty
//     box cannot be told from text there.
//
// Nothing typed is never held, whatever the agent draws: no agent, built-in
// or custom, waits for good on an untouched session. An agent with no
// prompt shape is never held, and its keys are not followed. A terminal
// started again (a crew member's chat that did not start, a session moved
// back to its terminal) begins with the model empty.
//
// Known limits: a typed text that the agent's own placeholder happens to
// begin with holds until it is sent or deleted; edited text ended with
// the agent's own new-line key and then Enter is let go though text
// stays; the simple editor's model is not the agent's, so an agent that
// binds these keys otherwise is read wrong, and a key that recalls or
// completes text is not followed: there a line typed only into an empty box
// is typed after what stood in the box and not sent (boxbefore.go). A key's
// release (the kitty keyboard protocol's event 3) is no key.

// maxBoxRunes bounds the text the box's model keeps: past it, edited.
const maxBoxRunes = 256

// ErrBoxHoldsText refuses a line typed only into an empty prompt box
// (Submission.EmptyBox) while the box shows the text a person typed
// there: nothing was written.
var ErrBoxHoldsText = errors.New("the agent's prompt box holds text: nothing was typed; send it or clear it in its terminal")

// BoxHoldsWords are what a session asks while a crew member's line waits
// on text its record holds as typed into the agent's prompt box
// (ErrBoxHoldsText; AskBox, source SourceBox).
const BoxHoldsWords = "The prompt box holds text: send it or clear it in the terminal"

// BoxMayHoldWords are BoxHoldsWords for text edited with keys the session
// does not follow (ErrBoxHoldsEditedText), whose clearing a placeholder may
// hide: an Enter into the cleared box tells.
const BoxMayHoldWords = "The prompt box may hold text: send it, or clear it and press Enter in the terminal"

// AskBox shows that a crew member's line waits on the agent's prompt box
// (SourceBox: needs_input with BoxHoldsWords, or BoxMayHoldWords for
// edited text): a person sends the text or clears it in the terminal. The
// ask is shown over the session's own attention (attentionLocked) and is
// none of it: what decides what is typed into the terminal, when it is
// entered and what is held (a submission's checks, readiness, the rules a
// report is weighed by, the hold of the turn) reads the session's own
// attention as it would with no ask. It is raised only while the session
// asks nothing of its own and has not ended, on a terminal; asked again
// with the same words it changes nothing, with the other words it is a
// new ask. A wait of the session's own shows over it while it stands. It
// stands until its caller ends it (EndBoxAsk).
func (s *Local) AskBox(edited bool) {
	words := BoxHoldsWords
	if edited {
		words = BoxMayHoldWords
	}
	s.mu.Lock()
	if s.info.Status.Ended() || s.way.Load() != nil || s.info.Attention.State == AttentionNeedsInput || s.boxAsk.Message == words {
		s.mu.Unlock()
		return
	}
	now := s.activity.Stamp(1)
	s.boxAsk = Attention{State: AttentionNeedsInput, Message: words, Source: SourceBox, Since: &now, ID: NewID()}
	s.signalAttention()
	s.hub.Broadcast(proto.MustControl(attentionMessage(s.attentionLocked())))
	s.mu.Unlock()
	s.recordOwn(ActivityEntry{At: now, Type: ActivityAttention, Message: words}, AttentionNeedsInput, "")
	s.notifyChange()
}

// PersonKeyAt is when the last of a person's keys went into the agent's
// terminal (a viewer's or an actor's, never Conductor's own lines; a
// terminal's own report and a pointer's move are none), as the prompt
// box's record reads them, zero before any or where the agent has no
// prompt shape. A crew member's ask for its box waits for a quiet spell
// after it (crew's boxQuiet), so that nobody is paged for their own keys.
func (s *Local) PersonKeyAt() time.Time {
	s.box.mu.Lock()
	defer s.box.mu.Unlock()
	return s.box.keyAt
}

// AgentAttention is the session's own attention, the box's ask aside
// (AskBox): what the agent and the screen last said. A crew member's
// readiness for its line, and a member's move to its chat, are judged by
// it, as they are with no ask.
func (s *Local) AgentAttention() Attention {
	s.mu.Lock()
	defer s.mu.Unlock()
	att := s.info.Attention
	if att.State == AttentionNeedsInput && att.ID != "" && att.ID == s.consumed {
		att.Answered = AnsweredTerminal
	}
	return att
}

// EndBoxAsk ends the box's ask (AskBox), shown or not: the member's line
// was typed, or its wait ended (the run stopped, the session ended).
// Nothing of it is left in the session; anything else stays as it is.
func (s *Local) EndBoxAsk() {
	s.mu.Lock()
	if s.boxAsk.ID == "" {
		s.mu.Unlock()
		return
	}
	shown := s.attentionLocked().ID == s.boxAsk.ID
	s.boxAsk = Attention{}
	if shown {
		s.signalAttention()
		s.hub.Broadcast(proto.MustControl(attentionMessage(s.attentionLocked())))
	}
	s.mu.Unlock()
	if shown {
		s.notifyChange()
	}
}

// ErrBoxHoldsEditedText is ErrBoxHoldsText for text edited with keys the
// session does not follow, held until a blank box or an Enter at the
// agent's prompt: a kind of ErrBoxHoldsText.
var ErrBoxHoldsEditedText error = boxEdited{}

type boxEdited struct{}

func (boxEdited) Error() string {
	return "the agent's prompt box may hold text: nothing was typed; send it, or clear it and press Enter, in its terminal"
}

// Is makes ErrBoxHoldsEditedText a kind of ErrBoxHoldsText.
func (boxEdited) Is(target error) bool { return target == ErrBoxHoldsText }

// inputBox is the session's model of what went into the agent's input
// (Local.box), under mu.
type inputBox struct {
	mu sync.Mutex
	// typed is the text and edited that the model no longer knows it.
	// entered says an Enter went in after it, written before the agent's
	// prompt was judged to have taken or dropped it (settle).
	typed   []rune
	edited  bool
	entered bool
	// mark is the screen's feeds seen as the last key that changed the
	// model went in: only a frame fed after it shows what it did.
	mark uint64
	// paste says a bracketed paste has begun and not ended (ESC[200~ …
	// ESC[201~), kept from one write to the next.
	paste bool
	// keyAt is when the last of a person's keys the model reads (any but a
	// terminal's own report or a pointer's move) went in, zero before any.
	keyAt time.Time
}

// boxState is the model at one moment.
type boxState struct {
	typed           string
	edited, entered bool
	mark            uint64
}

// empty reports whether nothing is typed.
func (b boxState) empty() bool { return b.typed == "" && !b.edited }

// boxView is the screen as the model judges it: whether it is a whole
// frame that shows the agent's prompt, the box's first row after its mark
// (ok false where none is read), and the feeds the screen had seen.
type boxView struct {
	prompt bool
	after  string
	ok     bool
	fed    uint64
}

// state is the model now.
func (b *inputBox) state() boxState {
	b.mu.Lock()
	defer b.mu.Unlock()
	return boxState{typed: string(b.typed), edited: b.edited, entered: b.entered, mark: b.mark}
}

// reset empties the model; the caller holds mu.
func (b *inputBox) reset() {
	b.typed, b.edited, b.entered = nil, false, false
}

// renew empties the model for a terminal started again (renewTerminalLocked):
// its agent is a new process, and no key written to the one before is in
// its box.
func (b *inputBox) renew() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.reset()
	b.paste = false
}

// forget empties the model, unless a key changed it since the reading
// whose mark is mark.
func (b *inputBox) forget(mark uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.mark == mark {
		b.reset()
	}
}

// keepTyping voids an Enter the agent dropped (entered cleared), unless a
// key changed the model since the reading whose mark is mark.
func (b *inputBox) keepTyping(mark uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.mark == mark && !b.edited {
		b.entered = false
	}
}

// sent empties the model as the writer makes the Enter of a line typed at
// the agent's prompt (writeWait.sends), fed the screen's feeds then.
func (b *inputBox) sent(fed uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.typed) > 0 || b.edited {
		b.reset()
		b.mark = fed
	}
}

// wrote reads data, a write made to the program, as the writer makes it.
// dialog says its keys go to a dialog the session shows: they change
// nothing. fed is how many feeds the screen had seen then, and look reads
// the screen as it is (asked only where a key needs it). It reports the
// mark it left and whether the write changed the model.
func (b *inputBox) wrote(data []byte, dialog, person bool, fed uint64, look func() boxView) (uint64, bool) {
	if dialog {
		if person && slices.ContainsFunc(inputKeys(data, new(bool)), func(k boxKey) bool { return k.op != opNone }) {
			// A person's key to a dialog is a key in the terminal all the same.
			b.mu.Lock()
			b.keyAt = time.Now()
			b.mu.Unlock()
		}
		return 0, false
	}
	var seen *boxView
	view := func() boxView {
		if seen == nil {
			v := look()
			seen = &v
		}
		return *seen
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	changed := false
	for _, k := range inputKeys(data, &b.paste) {
		if k.op == opNone {
			continue
		}
		if person {
			b.keyAt = time.Now()
		}
		if !changed {
			// An Enter of this very write is judged by no frame of the
			// screen drawn before it.
			b.settle(view)
		}
		if b.apply(k, view) {
			changed = true
		}
	}
	if changed {
		if seen != nil && seen.fed > fed {
			fed = seen.fed
		}
		b.mark = fed
	}
	return b.mark, changed
}

// remark moves the model's mark to fed once its write has returned, unless
// a key changed the model since it was mark: a frame drawn while the write
// was being made shows nothing of it.
func (b *inputBox) remark(mark, fed uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.mark == mark && fed > mark {
		b.mark = fed
	}
}

// settle judges an Enter that went in on the screen as it is, a whole
// frame of the prompt drawn after it: one after plain text was dropped where
// the box still begins with the text (entered cleared), and sent where it
// does not (the text forgotten). Anything else leaves the model as it is.
// The caller holds mu.
func (b *inputBox) settle(view func() boxView) {
	if !b.entered {
		return
	}
	v := view()
	if !v.prompt || v.fed <= b.mark {
		return
	}
	switch {
	case !b.edited && v.ok && boxBeginsWith(v.after, string(b.typed)):
		b.entered = false
	case !b.edited:
		b.reset()
	}
}

// apply applies k to the model and reports whether it changed anything.
// The caller holds mu.
func (b *inputBox) apply(k boxKey, view func() boxView) bool {
	empty := len(b.typed) == 0 && !b.edited
	switch k.op {
	case opClear:
		if empty {
			return false
		}
		b.reset()
		return true
	case opClearLine:
		// Ctrl-U: the text before the caret, the whole of it while the
		// caret is at its end; of edited text, nothing is known.
		if empty || b.edited {
			return false
		}
		b.reset()
		return true
	case opEnter:
		if empty {
			// An Enter into an empty box changes nothing.
			return false
		}
		if b.edited && view().prompt {
			// At the agent's prompt: it sends the text, or goes into a
			// cleared box. The text is let go now, whether the agent draws
			// anything for it or not; keys after it are new text.
			b.reset()
		} else {
			b.entered = true
		}
		return true
	}
	if empty && k.op != opRune {
		// A key the model does not follow, or one that deletes, with
		// nothing typed: nothing.
		return false
	}
	if b.entered {
		// After an Enter not judged yet: whether it sent what came before
		// is not known.
		b.edited = true
		return true
	}
	switch k.op {
	case opRune:
		if len(b.typed) >= maxBoxRunes {
			b.edited = true
		} else {
			b.typed = append(b.typed, k.r)
		}
	case opBack:
		if len(b.typed) > 0 {
			b.typed = b.typed[:len(b.typed)-1]
		}
	case opWord:
		n := len(b.typed)
		for n > 0 && unicode.IsSpace(b.typed[n-1]) {
			n--
		}
		for n > 0 && !unicode.IsSpace(b.typed[n-1]) {
			n--
		}
		b.typed = b.typed[:n]
	case opOther:
		b.edited = true
	}
	return true
}

// boxOp is what a key does to the box's model.
type boxOp uint8

const (
	opNone      boxOp = iota // nothing (a terminal's report, a pointer's move)
	opRune                   // a character appended
	opBack                   // the last character taken
	opWord                   // the last word taken
	opClearLine              // Ctrl-U
	opClear                  // Ctrl-C
	opEnter                  // a carriage return outside a paste
	opOther                  // a key the model does not follow
)

// boxKey is one key of a write.
type boxKey struct {
	op boxOp
	r  rune
}

// inputKeys reads a write as what each of its keys does to the box, in
// order. Each write is read from its start: only a paste begun (paste) is
// kept across writes. A lone Escape does nothing; a key read with it (an
// Alt key, ESC CR) is one the model does not follow.
func inputKeys(data []byte, paste *bool) []boxKey {
	var keys []boxKey
	for i := 0; i < len(data); {
		c := data[i]
		switch {
		case c == 0x1b:
			n, k := escapeKey(data[i:], paste)
			if k.op != opNone {
				keys = append(keys, k)
			}
			i += n
			continue
		case *paste && c < 0x20:
			// A paste of more than one line, or with a tab: the agent
			// shows it its own way.
			keys = append(keys, boxKey{op: opOther})
		case c == '\r':
			keys = append(keys, boxKey{op: opEnter})
		case c == 0x7f || c == 0x08:
			keys = append(keys, boxKey{op: opBack})
		case c == 0x17:
			keys = append(keys, boxKey{op: opWord})
		case c == 0x15:
			keys = append(keys, boxKey{op: opClearLine})
		case c == 0x03:
			keys = append(keys, boxKey{op: opClear})
		case c < 0x20:
			keys = append(keys, boxKey{op: opOther})
		default:
			r, n := utf8.DecodeRune(data[i:])
			keys = append(keys, boxKey{op: opRune, r: r})
			i += n
			continue
		}
		i++
	}
	return keys
}

// escapeKey reads the escape sequence data begins with: its length (the
// rest of data when it is not done) and what it does to the box.
func escapeKey(data []byte, paste *bool) (int, boxKey) {
	none := boxKey{op: opNone}
	other := boxKey{op: opOther}
	if len(data) < 2 {
		return len(data), none
	}
	switch data[1] {
	case '[':
		if len(data) >= 6 && data[2] == 'M' {
			// A legacy mouse report: ESC [ M and three bytes; a press of
			// one of the three buttons moves the caret.
			if b := int(data[3]) - 32; b >= 0 && b&3 != 3 && b&(32|64) == 0 {
				return 6, other
			}
			return 6, none
		}
		i := 2
		for i < len(data) && data[i] >= 0x20 && data[i] <= 0x3f {
			i++
		}
		if i >= len(data) {
			return len(data), none
		}
		params, final := string(data[2:i]), data[i]
		n := i + 1
		switch {
		case final == '~' && params == "200":
			*paste = true
			return n, none
		case final == '~' && params == "201":
			*paste = false
			return n, none
		case strings.HasPrefix(params, "<"):
			// An SGR mouse report: a press (M) of a button, not a move or
			// the wheel, moves the caret; a release (m) does nothing.
			b, _, _ := strings.Cut(params[1:], ";")
			if v, ok := atoiSmall(b); ok && final == 'M' && v&3 != 3 && v&(32|64) == 0 {
				return n, other
			}
			return n, none
		case final == 'u' && !strings.HasPrefix(params, "?"):
			return n, kittyKey(params)
		case keyReleased(params):
			// A key's release (a cursor key's, a function key's): no key.
			return n, none
		case final == 'R' || final == 'c' || final == 'n' || final == 't' || final == 'I' || final == 'O' ||
			final == 'y' || final == 'u':
			// A terminal's own reports: a cursor position, its attributes,
			// a status, a window report, focus, a mode, its keyboard flags.
			return n, none
		}
		return n, other
	case ']', 'P', 'X', '^', '_':
		// A string, until BEL or ST: a terminal's reply.
		for i := 2; i < len(data); i++ {
			if data[i] == 0x07 {
				return i + 1, none
			}
			if data[i] == 0x1b && i+1 < len(data) && data[i+1] == '\\' {
				return i + 2, none
			}
		}
		return len(data), none
	case 'O':
		// SS3: a cursor or function key in application mode.
		return min(3, len(data)), other
	}
	// An Alt key, or ESC CR: the byte after the ESC is part of it.
	return 2, other
}

// kittyKey is what a kitty keyboard report, CSI params u, does to the box:
// Enter (13), Backspace (127) and a printable character with no modifier
// but shift are those keys; anything else is a key the model does not
// follow.
func kittyKey(params string) boxKey {
	if keyReleased(params) {
		return boxKey{op: opNone}
	}
	code, mods, _ := strings.Cut(params, ";")
	code, _, _ = strings.Cut(code, ":")
	mods, _, _ = strings.Cut(mods, ":")
	n, ok := atoiSmall(code)
	if !ok {
		return boxKey{op: opOther}
	}
	m := 1
	if mods != "" {
		if m, ok = atoiSmall(mods); !ok {
			return boxKey{op: opOther}
		}
	}
	switch {
	case m > 2:
	case n == 13 && m == 1:
		return boxKey{op: opEnter}
	case n == 127 && m == 1:
		return boxKey{op: opBack}
	case n >= 0x20 && n != 0x7f && (n < 57344 || n > 63743) && utf8.ValidRune(rune(n)):
		return boxKey{op: opRune, r: rune(n)}
	}
	return boxKey{op: opOther}
}

// keyReleased reports whether params, a key's report in the kitty keyboard
// protocol (CSI code;mods:event and its final byte), is a key's release
// (event 3): no key. A repeat (event 2) is the key, as a press is.
func keyReleased(params string) bool {
	_, mods, ok := strings.Cut(params, ";")
	if !ok {
		return false
	}
	mods, _, _ = strings.Cut(mods, ";")
	_, event, ok := strings.Cut(mods, ":")
	return ok && event == "3"
}

// atoiSmall is s's value as a decimal number of at most 7 digits.
func atoiSmall(s string) (int, bool) {
	if s == "" || len(s) > 7 {
		return 0, false
	}
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	return n, true
}

// boxFirstRow is the agent's prompt box's first row on frame, a whole
// frame its shape matches: the first line of the shape's match (from the
// start of the row it begins on) that is not blank and not a rule of box
// drawing (Claude Code's box begins with one), with every Unicode space a
// plain one (the no-break space after Claude Code's mark among them). mark
// is the row's prompt mark, its first character, one that is no letter or
// digit, and after what stands after the mark and its spaces. ok is false
// where no such row is found.
func boxFirstRow(frame string, shape *regexp.Regexp) (row, mark, after string, ok bool) {
	text := plainSpaces(frame)
	at := shape.FindStringIndex(text)
	if at == nil {
		return "", "", "", false
	}
	from := strings.LastIndexByte(text[:at[0]], '\n') + 1
	for _, line := range strings.Split(text[from:at[1]], "\n") {
		trimmed := strings.TrimLeft(line, " ")
		if trimmed == "" || strings.Trim(trimmed, "─━ ") == "" {
			continue
		}
		r, n := utf8.DecodeRuneInString(trimmed)
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return "", "", "", false
		}
		return line, trimmed[:n], strings.TrimRight(strings.TrimLeft(trimmed[n:], " "), " "), true
	}
	return "", "", "", false
}

// boxBeginsWith reports whether after, the box's first row after its
// mark, begins with the first characters of typed, as many as both have,
// typed's leading spaces left out: at least one.
func boxBeginsWith(after, typed string) bool {
	t := []rune(strings.TrimLeft(plainSpaces(typed), " "))
	a := []rune(after)
	n := min(len(t), len(a))
	if n == 0 {
		return false
	}
	return string(t[:n]) == string(a[:n])
}

// boxWrote reads data, a write o makes to the program, into the box's
// model as the writer makes it (inputBox), for a session whose agent has a
// prompt shape: the Enter of a line typed at the agent's prompt empties it
// (o.sends), keys to a dialog change nothing (o.toDialog). What it returns,
// run once the write has returned, marks a model the write changed with
// the screen's feeds seen then: only a frame fed after that shows what the
// write did.
func (s *Local) boxWrote(data []byte, o writeWait) func() {
	shape := s.opts.PromptShape
	if shape == nil || s.shot == nil {
		return nil
	}
	fed := s.shot.Fed()
	if o.sends {
		s.box.sent(fed)
		return nil
	}
	look := func() boxView {
		v := s.shot.Seen()
		bv := boxView{fed: v.Fed}
		if v.Uncut && s.promptRead(v.Text) {
			bv.prompt = true
			_, _, bv.after, bv.ok = boxFirstRow(v.Text, shape)
		}
		return bv
	}
	mark, changed := s.box.wrote(data, o.toDialog != nil && o.toDialog(), o.person, fed, look)
	if !changed {
		return nil
	}
	return func() { s.box.remark(mark, s.shot.Fed()) }
}

// boxRefusal is why a line typed only into an empty prompt box is held
// (ErrBoxHoldsText, ErrBoxHoldsEditedText), nil when it may be typed, by
// the rule above, on the screen as it is. A reading that lets the line
// go on a whole frame of the agent's prompt drawn since the last key
// forgets what was typed; one whose box still begins with plain text
// typed before an Enter voids that Enter (dropped).
func (s *Local) boxRefusal() error {
	shape := s.opts.PromptShape
	if shape == nil {
		return nil
	}
	st := s.box.state()
	if st.empty() {
		return nil
	}
	held := ErrBoxHoldsText
	if st.edited {
		held = ErrBoxHoldsEditedText
	}
	v := s.shot.Seen()
	if v.Fed <= st.mark {
		// Nothing drawn since the last key went in: the screen is the one
		// before it.
		return held
	}
	if !v.Uncut || !s.promptRead(v.Text) {
		// Not the agent's prompt: the line is refused as not at its prompt
		// (promptOnly), and nothing is judged of the box.
		return nil
	}
	_, _, after, ok := boxFirstRow(v.Text, shape)
	switch {
	case !st.edited && ok && boxBeginsWith(after, st.typed):
		if st.entered {
			// The box still begins with it: its Enter was dropped.
			s.box.keepTyping(st.mark)
		}
		return held
	case st.edited && !(ok && after == ""):
		return held
	}
	// The prompt shows a box that does not hold it: sent, or deleted.
	s.box.forget(st.mark)
	return nil
}
