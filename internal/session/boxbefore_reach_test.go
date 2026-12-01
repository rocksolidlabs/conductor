package session

import (
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// The reader's reach and what follows its refusal (boxbefore.go, #1142).

// submitText submits an empty-box line of text; once its text is written it
// draws frame with draw (a frame of rows apart by CR LF) and returns the
// result.
func submitText(t *testing.T, s *Local, p *fakeProc, text, frame string) (SubmitResult, error) {
	t.Helper()
	done := make(chan boxSubmitted, 1)
	go func() {
		res, err := s.Submit(t.Context(), Submission{Text: text, ByName: "crew", EmptyBox: true})
		done <- boxSubmitted{res, err}
	}()
	if got := written(t, p); got != text {
		t.Fatalf("written %q, want the line's text", got)
	}
	draw(t, s, p, frame)
	got := <-done
	return got.res, got.err
}

// heldAfterText fails unless the line's Enter was left out as the box shows
// text before it, the turn held for the person's edit.
func heldAfterText(t *testing.T, s *Local, p *fakeProc, res SubmitResult, err error, what string) {
	t.Helper()
	if !errors.Is(err, ErrLineStranded) || !res.Typed || !res.NotAtPrompt || !res.TextBefore || !s.TurnHeld() {
		t.Fatalf("%s: %+v %v (turn held %v)", what, res, err, s.TurnHeld())
	}
	if !waitFor(10*time.Second, s.EditHeld) {
		t.Fatalf("%s: the turn is not held for the person's edit", what)
	}
	nothingIn(t, s, p)
}

// TestALongLineAfterASignInTheBoxIsNeverEntered: a line long enough that
// the box, holding it, is no longer the agent's prompt by its shape as the
// frame stands (Codex's composer: six rows; Claude Code's box: more than
// its rows), drawn whole after a "-" the session never saw typed: the box is
// found with the line read as one word, its rows read as they are, and the
// Enter is left out. The same long line in an untouched box is entered.
func TestALongLineAfterASignInTheBoxIsNeverEntered(t *testing.T) {
	longer := longFirstMessage + " " + longFirstMessage
	for _, tc := range []struct {
		agent, text string
		prompt      func(string) string
	}{
		{"codex", longFirstMessage, codexComposer},
		{"claude", longer, claudePromptRow},
	} {
		t.Run(tc.agent, func(t *testing.T) {
			shape := builtInShape(t, tc.agent)
			if shape.MatchString(plainSpaces(screenText(tc.prompt("-" + wrapped(tc.text, 76, "  "))))) {
				t.Fatal("the shape takes the frame as it stands: the test proves nothing")
			}
			s, p := newLocalWith(t, quiet(Options{PromptShape: shape, EchoWait: 30 * time.Second}))
			draw(t, s, p, tc.prompt("-"))
			res, err := submitText(t, s, p, tc.text, tc.prompt("-"+wrapped(tc.text, 76, "  ")))
			heldAfterText(t, s, p, res, err, "the long line after a sign")

			s, p = newLocalWith(t, quiet(Options{PromptShape: shape, EchoWait: 30 * time.Second}))
			draw(t, s, p, tc.prompt(`Try "fix lint errors"`))
			res, err = submitText(t, s, p, tc.text, tc.prompt(wrapped(tc.text, 76, "  ")))
			if err != nil || !res.Entered || res.TextBefore {
				t.Fatalf("the long line alone: %+v %v", res, err)
			}
			if got := written(t, p); got != "\r" {
				t.Fatalf("written %q, want the Enter", got)
			}
		})
	}
}

// editHeld leaves a session whose box held a "/" the session never saw
// typed with the line typed after it, its Enter left out, the turn held for
// the person's edit, and a handoff queued behind it, waiting for the turn.
func editHeld(t *testing.T, opts Options) (s *Local, p *fakeProc, sub *Subscription, queued <-chan boxSubmitted, handoff Submission) {
	t.Helper()
	s, p, sub = boxSession(t, "claude", opts)
	drawFrame(t, s, p, claudeHolding("/", false))
	res, err := submitDrawn(t, s, p, claudeHolding("/"+boxLine, false))
	heldAfterText(t, s, p, res, err, "the line after the sign")
	handoff = Submission{Text: "a handoff from the reviewer", ByName: "crew"}
	q := make(chan boxSubmitted, 1)
	go func() {
		res, err := s.Submit(t.Context(), handoff)
		q <- boxSubmitted{res, err}
	}()
	if !waitFor(10*time.Second, func() bool { return s.turnWaiters.Load() == 1 }) {
		t.Fatal("the handoff never waited for the turn")
	}
	return s, p, sub, q, handoff
}

// stillHeld fails unless the edit hold stands, the handoff still waiting,
// nothing written.
func stillHeld(t *testing.T, s *Local, p *fakeProc, what string) {
	t.Helper()
	nothingIn(t, s, p)
	if !s.EditHeld() || s.turnWaiters.Load() != 1 {
		t.Fatalf("%s: held %v, waiting %d", what, s.EditHeld(), s.turnWaiters.Load())
	}
}

// handedOver fails unless, after the person's Enter, the hold ended and the
// handoff was typed and entered.
func handedOver(t *testing.T, s *Local, p *fakeProc, queued <-chan boxSubmitted, handoff Submission) {
	t.Helper()
	drawFrame(t, s, p, claudeBlankBox)
	if got := written(t, p) + written(t, p); got != handoff.Text+"\r" {
		t.Fatalf("after the person's Enter: written %q", got)
	}
	if q := <-queued; q.err != nil || !q.res.Entered {
		t.Fatalf("the handoff: %+v %v", q.res, q.err)
	}
	if s.EditHeld() {
		t.Fatal("still held after the person's Enter")
	}
}

// TestOnlyASureEnterEndsTheEditHold: the page's Shift+Enter (ESC CR, a new
// line in both agents), the kitty report of Enter with Shift, and Enter's
// release: each is written and ends nothing, the handoff still waiting.
// The kitty report of a plain Enter's press ends the hold, and the handoff
// goes; so does a plain carriage return.
func TestOnlyASureEnterEndsTheEditHold(t *testing.T) {
	for _, enter := range []string{"\x1b[13u", "\r"} {
		t.Run(strings.ReplaceAll(enter, "\x1b", "ESC"), func(t *testing.T) {
			s, p, sub, queued, handoff := editHeld(t, Options{})
			for _, k := range []string{"\x1b\r", "\x1b[13;2u", "\x1b[13;1:3u"} {
				typeKeys(t, s, p, sub, k)
				stillHeld(t, s, p, "after "+strings.ReplaceAll(k, "\x1b", "ESC"))
			}
			typeKeys(t, s, p, sub, enter)
			handedOver(t, s, p, queued, handoff)
		})
	}
}

// TestAnEnterToADialogDoesNotEndTheEditHold: a dialog the catalog knows
// (Claude Code's permission dialog) drawn over the box, the watcher of the
// questions asked during the work held at its seam so that it is not asked
// yet: the person's Enter goes to it and ends nothing, the handoff still
// waiting. The dialog gone, the box shows the line again: the person's
// Enter at the prompt ends the hold and the handoff goes.
func TestAnEnterToADialogDoesNotEndTheEditHold(t *testing.T) {
	s, p, sub, queued, handoff := editHeld(t, Options{Questions: claudeQuestions(t)})
	release := gate(t, s.asked)
	drawFrame(t, s, p, "\x1b[?2026h\x1b[2J\x1b[H"+claudePermission+"\x1b[?2026l")
	if att := s.Info().Attention; att.Source != SourceSubmit {
		t.Fatalf("the dialog reached the attention: %+v: the test proves nothing", att)
	}
	typeKeys(t, s, p, sub, "\r")
	stillHeld(t, s, p, "after an Enter to the dialog")
	release()
	drawFrame(t, s, p, claudeHolding("/"+boxLine, false))
	if !waitFor(10*time.Second, func() bool {
		a := s.Info().Attention
		return a.State == AttentionNeedsInput && a.Source == SourceSubmit
	}) {
		t.Fatalf("the hold does not show again: %+v", s.Info().Attention)
	}
	stillHeld(t, s, p, "the box showing the line again")
	typeKeys(t, s, p, sub, "\r")
	handedOver(t, s, p, queued, handoff)
}

// TestANumberedHeldLineIsNoDialog: the held line edited to begin "1. " (a
// numbered list) while the startup watch lasts, in the box or standing in
// the agent's history above an empty prompt (a row the startup watch reads
// as a possible choice, startupMayShow): the person's plain Enter is no
// answer to a dialog, so it is written once and ends the edit hold, and
// the line that waited for the turn is given it.
//
// What that line meets is the startup watch's rule (startupLine): while
// the watch lasts, a numbered row on the screen may be a choice, and a
// line of Conductor's is refused whole (ErrStartupChoice), nothing of it
// typed. The hold ends as the writer takes the Enter (endEditHold, before
// the write), so the waiting line looks before the agent has the Enter;
// the test holds the fake's write of the Enter until the line has
// answered, so that it looks at the screen as it stands then, every run.
// A real agent meets the rule in either order: having taken the Enter, it
// keeps the line in its history ("> 1. ..."), a numbered row still, and a
// line that looks at that frame is refused the same way. No frame an agent
// draws after taking that line is without it, so no delivery is claimed.
func TestANumberedHeldLineIsNoDialog(t *testing.T) {
	numbered := "1. read the brief and begin"
	prompt := rule80 + "\r\n❯\u00a0\r\n" + rule80 + "\r\n  ? for shortcuts"
	// The agent's frame once it has taken the line: the line in its
	// history, its first words of answer under it (a row no earlier frame
	// shows), the box empty.
	reply := "⏺ Reading the brief."
	taken := "\x1b[?2026h\x1b[2J\x1b[H> " + numbered + "\r\n\r\n" + reply + "\r\n" + prompt + "\x1b[?2026l"
	for _, tc := range []struct {
		name, frame string
		choice      bool
	}{
		{"the box holding the numbered line", claudeHolding(numbered, false), false},
		{"the numbered line in the history above an empty prompt", "\x1b[?2026h\x1b[2J\x1b[H> " + numbered + "\r\n" + prompt + "\x1b[?2026l", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, p, sub, queued, handoff := editHeld(t, Options{TrustPattern: memberTrust, TrustAnswers: memberTrustAnswers})
			if !s.trust.Watching() {
				t.Fatal("the startup watch is over: the test proves nothing")
			}
			drawFrame(t, s, p, tc.frame)
			if tc.choice && !s.startupMayShow() {
				t.Fatal("the numbered row is read as no choice: the test proves nothing")
			}
			// The program takes the person's Enter only once the line that
			// waited has answered (the bound only bounds a hang).
			answered := make(chan boxSubmitted, 1)
			var once atomic.Bool
			p.onBytes = func(b []byte) {
				if string(b) == "\r" && once.CompareAndSwap(false, true) {
					select {
					case got := <-queued:
						answered <- got
					case <-time.After(30 * time.Second):
					}
				}
			}
			typeKeys(t, s, p, sub, "\r")
			var got boxSubmitted
			select {
			case got = <-answered:
			default:
				t.Fatal("the line that waited never had the turn after the person's Enter")
			}
			if !errors.Is(got.err, ErrStartupChoice) || got.res.Typed {
				t.Fatalf("the line that waited, the numbered row on the screen: %+v %v", got.res, got.err)
			}
			if a := s.Info().Attention; s.EditHeld() || s.TurnHeld() || s.TurnWaiters() != 0 || a.State == AttentionNeedsInput && a.Source == SourceSubmit {
				t.Fatalf("the hold after the person's Enter: edit held %v, turn held %v, waiting %d, %+v", s.EditHeld(), s.TurnHeld(), s.TurnWaiters(), a)
			}
			nothingIn(t, s, p)

			// The agent's frame once it has taken the line, read by the
			// screen the line is judged on: a line that looks now is
			// refused the same way, nothing written.
			p.outW.Write([]byte(taken))
			if !waitFor(10*time.Second, func() bool {
				v := s.asked.Seen()
				return v.Uncut && strings.Contains(v.Text, reply)
			}) {
				t.Fatalf("the agent's frame after the Enter was never read: %q", s.asked.Seen().Text)
			}
			if !s.trust.Watching() {
				t.Fatal("the startup watch is over: the test proves nothing")
			}
			res, err := s.Submit(t.Context(), handoff)
			if !errors.Is(err, ErrStartupChoice) || res.Typed {
				t.Fatalf("a line after the agent took the numbered one: %+v %v", res, err)
			}
			nothingIn(t, s, p)
		})
	}
}

// TestTheBoxsInputIsReadToItsRuleOrFooter: a word the session never saw
// typed on the box's first row, two blank rows (new lines typed there), and
// the line's echo on the row under them: Claude Code's box read down to its
// rule, Codex's composer down to its footer, both see the word before the
// line, and the Enter is left out. An untouched line the agent draws with a
// blank row inside it is entered, as before.
func TestTheBoxsInputIsReadToItsRuleOrFooter(t *testing.T) {
	composer := func(rows ...string) string {
		return "\x1b[?2026h\x1b[2J\x1b[H  >_ OpenAI Codex (v0.163.0)\r\n\r\n› " + strings.Join(rows, "\r\n  ") + "\r\n\r\n  ? for shortcuts\x1b[?2026l"
	}
	for _, tc := range []struct {
		agent              string
		before, echo, lone string
		loneLine           string
	}{
		{"claude", claudeBox([]string{"pear", "", ""}, 1, 7, false), claudeBox([]string{"pear", "", "", boxLine}, 4, 3+len(boxLine), false),
			claudeBox([]string{"read the", "", "brief"}, 3, 8, false), "read the brief"},
		{"codex", composer("pear", "", ""), composer("pear", "", "", boxLine), composer("read the", "", "brief"), "read the brief"},
	} {
		t.Run(tc.agent, func(t *testing.T) {
			s, p, _ := boxSession(t, tc.agent, Options{})
			drawFrame(t, s, p, tc.before)
			res, err := submitDrawn(t, s, p, tc.echo)
			heldAfterText(t, s, p, res, err, "the line under two blank rows after a word")

			s, p, _ = boxSession(t, tc.agent, Options{})
			if tc.agent == "claude" {
				drawFrame(t, s, p, claudePlaceholderBox)
			} else {
				drawFrame(t, s, p, codexPlaceholderBox)
			}
			done := make(chan boxSubmitted, 1)
			go func() {
				res, err := s.Submit(t.Context(), Submission{Text: tc.loneLine, ByName: "crew", EmptyBox: true})
				done <- boxSubmitted{res, err}
			}()
			if got := written(t, p); got != tc.loneLine {
				t.Fatalf("written %q", got)
			}
			drawFrame(t, s, p, tc.lone)
			got := <-done
			enteredAlone(t, s, p, got.res, got.err, "the untouched line with a blank row inside it")
		})
	}
}

// TestARefusedConfirmingEnterHoldsAsAFirstOne: the line typed at the box's
// start and entered; its agent does not take it (it keeps the line and
// reports no turn), and the box shows the line after a "/" by the time its
// Enter is to be pressed again: the confirming Enter is left out, the
// result says the text stood before it, and the turn is held for the
// person's edit: a handoff queued behind waits for the turn.
func TestARefusedConfirmingEnterHoldsAsAFirstOne(t *testing.T) {
	s, p, _ := boxSession(t, "claude", Options{ConfirmSubmit: true, ConfirmWait: 50 * time.Millisecond})
	drawFrame(t, s, p, claudePlaceholderBox)
	var once atomic.Bool
	p.onBytes = func(b []byte) {
		if string(b) == "\r" && once.CompareAndSwap(false, true) {
			go drawsOn(s, p, strings.TrimPrefix(claudeHolding("/"+boxLine, false), "\x1b[?2026h\x1b[?25l\x1b[2J\x1b[H"))
		}
	}
	line := emptyBoxLine
	line.Confirm = true
	done := make(chan boxSubmitted, 1)
	go func() {
		res, err := s.Submit(t.Context(), line)
		done <- boxSubmitted{res, err}
	}()
	if got := written(t, p); got != boxLine {
		t.Fatalf("written %q", got)
	}
	drawFrame(t, s, p, claudeHolding(boxLine, false))
	if got := written(t, p); got != "\r" {
		t.Fatalf("the Enter: %q", got)
	}
	got := <-done
	if !errors.Is(got.err, ErrLineStranded) || !got.res.Entered || got.res.Reentered || !got.res.TextBefore {
		t.Fatalf("the line: %+v %v", got.res, got.err)
	}
	if !waitFor(10*time.Second, s.EditHeld) {
		t.Fatal("the turn is not held for the person's edit")
	}
	nothingIn(t, s, p)
	secondTryWaits(t, s, p)
}

// TestTheRegionBeforeTheWriteIsTheOneTheGuardJudged: a frame drawn just
// after the text's guard read the screen (its seam), showing the line after
// a "/" before the line was written: the region kept as it was before the
// write is the one the guard judged, so that frame is the echo, and the
// Enter is left out.
func TestTheRegionBeforeTheWriteIsTheOneTheGuardJudged(t *testing.T) {
	s, p, _ := boxSession(t, "claude", Options{})
	drawFrame(t, s, p, claudeHolding("/", false))
	var once atomic.Bool
	hook := func() {
		if once.CompareAndSwap(false, true) {
			drawsOn(s, p, strings.TrimPrefix(claudeHolding("/"+boxLine, false), "\x1b[?2026h\x1b[?25l\x1b[2J\x1b[H"))
		}
	}
	s.afterGuardRead.Store(&hook)
	res, err := s.Submit(t.Context(), emptyBoxLine)
	if got := written(t, p); got != boxLine {
		t.Fatalf("written %q", got)
	}
	heldAfterText(t, s, p, res, err, "the echo drawn after the guard's reading")
}

// TestAFrameNotWholeIsNoEcho: the line typed, a frame begun and not ended
// (a synchronized update under way) stands while the wait for the echo
// looks at it more than twice: the wait goes on; the update ended, the whole frame
// shows the line after a "/": the Enter is judged on it, left out.
func TestAFrameNotWholeIsNoEcho(t *testing.T) {
	s, p, _ := boxSession(t, "claude", Options{})
	drawFrame(t, s, p, claudeHolding("/", false))
	done := make(chan boxSubmitted, 1)
	go func() {
		res, err := s.Submit(t.Context(), emptyBoxLine)
		done <- boxSubmitted{res, err}
	}()
	if got := written(t, p); got != boxLine {
		t.Fatalf("written %q", got)
	}
	frame := claudeHolding("/"+boxLine, false)
	cut := strings.TrimSuffix(frame, "\x1b[?2026l")
	before := s.shot.Fed()
	p.outW.Write([]byte(cut))
	if !waitFor(10*time.Second, func() bool { v := s.shot.Seen(); return v.Fed > before && !v.Uncut }) {
		t.Fatal("the frame begun was never fed")
	}
	looks := s.echoLooks.Load()
	if !waitFor(10*time.Second, func() bool { return s.echoLooks.Load() >= looks+3 }) {
		select {
		case got := <-done:
			t.Fatalf("the wait ended on a frame not whole: %+v %v", got.res, got.err)
		default:
			t.Fatal("the wait never looked again")
		}
	}
	p.outW.Write([]byte("\x1b[?2026l"))
	got := <-done
	heldAfterText(t, s, p, got.res, got.err, "the whole frame after one not whole")
}

// TestTheEditHoldSaysTheWayOut: the hold after a line typed after text in
// the box says, in the session's attention, that the line is edited in the
// terminal and Enter pressed (EditHeldWords), and its sender is told so
// (LineEditWords); a hold of the older kind (the prompt gone before the
// Enter) keeps its words (HeldWords, LineStrandedWords).
func TestTheEditHoldSaysTheWayOut(t *testing.T) {
	s, p := newLocalWith(t, quiet(Options{PromptShape: builtInShape(t, "claude"), EchoWait: 30 * time.Second}))
	drawFrame(t, s, p, claudeHolding("/", false))
	res, err := submitDrawn(t, s, p, claudeHolding("/"+boxLine, false))
	heldAfterText(t, s, p, res, err, "the line after the sign")
	if !waitFor(10*time.Second, func() bool { return s.Info().Attention.Message == EditHeldWords }) {
		t.Fatalf("the edit hold's words: %+v", s.Info().Attention)
	}
	if m := decodeControl(t, SubmitWord("r1", res, err)); m["code"] != "input_failed" || m["message"] != LineEditWords {
		t.Fatalf("the sender's word: %v", m)
	}

	s, p = newLocalWith(t, quiet(Options{PromptShape: builtInShape(t, "claude")}))
	draw(t, s, p, claudePromptRow(`Try "fix lint errors"`))
	hook := func() { drawsOn(s, p, unknownSignIn) }
	s.beforeEnter.Store(&hook)
	res, err = s.Submit(t.Context(), Submission{Text: "read the code", OnlyAtPrompt: true})
	s.beforeEnter.Store(nil)
	if !errors.Is(err, ErrLineStranded) || res.TextBefore {
		t.Fatalf("the line, its prompt gone: %+v %v", res, err)
	}
	if !waitFor(10*time.Second, func() bool { return s.Info().Attention.Message == HeldWords }) {
		t.Fatalf("the older hold's words: %+v", s.Info().Attention)
	}
	if m := decodeControl(t, SubmitWord("r2", res, err)); m["message"] != LineStrandedWords {
		t.Fatalf("the sender's word: %v", m)
	}
}
