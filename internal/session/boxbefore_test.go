package session

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A line typed only into an empty prompt box is never entered together
// with something that stood before it in the box (boxbefore.go, #1142).

// boxLine is a crew member's prompt as the engine submits it.
var boxLine = emptyBoxLine.Text

// boxSubmitted is a Submit's result.
type boxSubmitted struct {
	res SubmitResult
	err error
}

// submitDrawn submits the empty-box line; once its text is written it
// draws frame (the box as the agent shows it with the line) and returns
// the result.
func submitDrawn(t *testing.T, s *Local, p *fakeProc, frame string) (SubmitResult, error) {
	t.Helper()
	done := make(chan boxSubmitted, 1)
	go func() {
		res, err := s.Submit(t.Context(), emptyBoxLine)
		done <- boxSubmitted{res, err}
	}()
	if got := written(t, p); got != boxLine {
		t.Fatalf("written %q, want the line's text", got)
	}
	drawFrame(t, s, p, frame)
	got := <-done
	return got.res, got.err
}

// enterLeftOut fails unless the line's Enter was left out as the box shows
// text before it: the line typed, no Enter written, the result marked, the
// session's turn held for a person, the box's model holding the line as
// typed; and a second try types nothing.
func enterLeftOut(t *testing.T, s *Local, p *fakeProc, res SubmitResult, err error) {
	t.Helper()
	if !errors.Is(err, ErrLineStranded) || !res.Typed || res.Entered || !res.NotAtPrompt || !res.TextBefore || !s.TurnHeld() {
		t.Fatalf("the line after text in the box: %+v %v (turn held %v)", res, err, s.TurnHeld())
	}
	nothingIn(t, s, p)
	if st := s.box.state(); !strings.HasSuffix(st.typed, boxLine) {
		t.Fatalf("the box's model: %+v", st)
	}
	// The turn held for a person: a second try reaches its wait for the
	// turn, and is never typed meanwhile.
	secondTryWaits(t, s, p)
}

// secondTryWaits submits the line again, waits until it waits for the
// session's turn (turnWaiters), finds nothing written, and withdraws it.
func secondTryWaits(t *testing.T, s *Local, p *fakeProc) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan boxSubmitted, 1)
	go func() {
		res, err := s.Submit(ctx, emptyBoxLine)
		done <- boxSubmitted{res, err}
	}()
	if !waitFor(10*time.Second, func() bool { return s.turnWaiters.Load() == 1 }) {
		cancel()
		t.Fatal("the second try never waited for the turn")
	}
	nothingIn(t, s, p)
	cancel()
	if got := <-done; got.err == nil || got.res.Typed {
		t.Fatalf("a second try: %+v %v", got.res, got.err)
	}
	nothingIn(t, s, p)
}

// boxSession is a session of Claude Code's prompt shape that waits for the
// line's echo as long as a test needs (the echo is drawn by the test).
func boxSession(t *testing.T, agent string, opts Options) (*Local, *fakeProc, *Subscription) {
	t.Helper()
	opts.PromptShape = builtInShape(t, agent)
	opts.EchoWait = 30 * time.Second
	s, p := newLocalWith(t, quiet(opts))
	return s, p, controller(t, s, "ann")
}

// TestAnEmptyBoxLineIsNeverEnteredAfterTextThatStoodInTheBox: the box's
// record of keys says the box is empty, but the box holds text, and the
// line is typed after it: its Enter is left out (each fails where the
// Enter is judged by the agent's prompt alone).
//
//  1. Up at the prompt, nothing typed: an earlier prompt recalled.
//  2. A "y" a person typed while a question offering it showed, written
//     after the question had gone: the box holds it.
//  3. "pear", then a Left arrow written as ESC [ and D apart, then "x":
//     the box "peaxr", the line typed inside the word.
//  4. "1pear" in one write at a startup question that takes "1": the
//     question answered, "pear" in the box.
//  5. A sign alone before the line ("/"), which no letter or digit rule
//     sees.
//  6. Several rows in the box, the first blank after the mark, a word on
//     the second, the line after that word.
func TestAnEmptyBoxLineIsNeverEnteredAfterTextThatStoodInTheBox(t *testing.T) {
	t.Run("an earlier prompt recalled", func(t *testing.T) {
		s, p, sub := boxSession(t, "claude", Options{})
		drawFrame(t, s, p, claudePlaceholderBox)
		typeKeys(t, s, p, sub, "\x1b[A")
		drawFrame(t, s, p, claudeHolding("an earlier prompt", false))
		res, err := submitDrawn(t, s, p, claudeHolding("an earlier prompt"+boxLine, false))
		enterLeftOut(t, s, p, res, err)
	})
	t.Run("a key whose question went before it was written", func(t *testing.T) {
		s, p, sub := boxSession(t, "codex", Options{InputWait: 30 * time.Second})
		drawFrame(t, s, p, codexPlaceholderBox)
		if err := s.TrySetAttentionFull(AttentionNeedsInput, "Run it?", SourceAPI, KindPrompt, []Option{{Label: "Yes", Input: "y"}, {Label: "No", Input: "n"}}); err != nil {
			t.Fatal(err)
		}
		gate := make(chan struct{})
		p.onBytes = func(b []byte) {
			if string(b) == "\x1b[I" {
				<-gate
			}
		}
		keys := make(chan error, 2)
		go func() { keys <- s.Input(sub, []byte("\x1b[I")) }()
		untilWaiting(t, s, 0)
		go func() { keys <- s.Input(sub, []byte("y")) }()
		untilWaiting(t, s, 1)
		s.SetAttention(AttentionDone, "", SourceAPI)
		close(gate)
		for range 2 {
			if err := <-keys; err != nil {
				t.Fatal(err)
			}
		}
		if a, b := written(t, p), written(t, p); a != "\x1b[I" || b != "y" {
			t.Fatalf("written %q, %q", a, b)
		}
		drawFrame(t, s, p, codexBox("y", 4, true))
		res, err := submitDrawn(t, s, p, codexBox("y"+boxLine, 4+len(boxLine), true))
		enterLeftOut(t, s, p, res, err)
	})
	t.Run("a Left arrow cut across two writes", func(t *testing.T) {
		s, p, sub := boxSession(t, "claude", Options{})
		drawFrame(t, s, p, claudePlaceholderBox)
		for _, k := range []string{"pear", "\x1b[", "D", "x"} {
			typeKeys(t, s, p, sub, k)
		}
		drawFrame(t, s, p, claudeHolding("peaxr", false))
		res, err := submitDrawn(t, s, p, claudeHolding("peax"+boxLine+"r", false))
		enterLeftOut(t, s, p, res, err)
	})
	t.Run("a startup question's answer and text in one write", func(t *testing.T) {
		opts := startupOptions()
		s, p, sub := boxSession(t, "codex", opts)
		drawFrame(t, s, p, "\x1b[?2026h\x1b[2J\x1b[H"+codexTrust+"\x1b[?2026l")
		waitAttention(t, s, func(a Attention) bool { return a.Source == SourceTrust })
		typeKeys(t, s, p, sub, "1pear")
		drawFrame(t, s, p, codexBox("pear", 7, true))
		moveWaitFor(t, "the trust question gone", func() bool { return s.Info().Attention.State != AttentionNeedsInput })
		if st := s.box.state(); !st.empty() {
			t.Fatalf("the answer's write counted in the box: %+v: the test proves nothing", st)
		}
		res, err := submitDrawn(t, s, p, codexBox("pear"+boxLine, 7+len(boxLine), true))
		enterLeftOut(t, s, p, res, err)
	})
	t.Run("a sign alone before the line", func(t *testing.T) {
		s, p, _ := boxSession(t, "claude", Options{})
		drawFrame(t, s, p, claudeHolding("/", false))
		res, err := submitDrawn(t, s, p, claudeHolding("/"+boxLine, false))
		enterLeftOut(t, s, p, res, err)
	})
	t.Run("a word on the box's second row", func(t *testing.T) {
		s, p, _ := boxSession(t, "claude", Options{})
		drawFrame(t, s, p, claudeBox([]string{"", "pear"}, 2, 5, false))
		res, err := submitDrawn(t, s, p, claudeBox([]string{"", "pear" + boxLine}, 2, 5+len(boxLine), false))
		enterLeftOut(t, s, p, res, err)
	})
}

// enteredAlone fails unless the line was typed and entered.
func enteredAlone(t *testing.T, s *Local, p *fakeProc, res SubmitResult, err error, what string) {
	t.Helper()
	if err != nil || !res.Entered || res.TextBefore {
		t.Fatalf("%s: %+v %v", what, res, err)
	}
	if got := written(t, p); got != "\r" {
		t.Fatalf("%s: written %q, want its Enter", what, got)
	}
}

// TestAnEmptyBoxLineAtTheBoxsStartIsEnteredAsBefore pins what the rule
// leaves as it was (these pass where the Enter is judged by the agent's
// prompt alone; they prove no fix): the line at the start of an untouched
// box, Claude Code's as the real program draws it (a no-break space after
// the mark) and Codex's composer; a line longer than the row, wrapped at a
// word (a break inside a word is not matched, and is judged as before); a
// line the agent shows otherwise than typed (folded), entered once the
// wait for its echo is over; and a line whose words stand in the
// conversation above the box while the box does not show it yet, judged as
// before.
func TestAnEmptyBoxLineAtTheBoxsStartIsEnteredAsBefore(t *testing.T) {
	long := strings.Repeat("read the brief and ", 6) + "begin"
	for _, tc := range []struct {
		name, agent, text, frame string
		echo                     time.Duration
	}{
		{"Claude Code's box", "claude", boxLine, claudeHolding(boxLine, false), 0},
		{"Codex's composer", "codex", boxLine, codexBox(boxLine, 3+len(boxLine), true), 0},
		{"a line wrapped at a word", "claude", long, claudeBox([]string{long[:76], long[76:]}, 2, len(long)-76+1, false), 0},
		{"a line folded", "claude", long, claudeHolding("[Pasted text #1 +1 lines]", false), 100 * time.Millisecond},
		{"its words above the box alone", "claude", boxLine, "\x1b[?2026h\x1b[2J\x1b[H> " + boxLine + "\r\n" + rule80 + "\r\n❯ \r\n" + rule80 + "\r\n  ? for shortcuts\x1b[?2026l", 100 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := quiet(Options{PromptShape: builtInShape(t, tc.agent), EchoWait: 30 * time.Second})
			if tc.echo > 0 {
				opts.EchoWait = tc.echo
			}
			s, p := newLocalWith(t, opts)
			if tc.agent == "claude" {
				drawFrame(t, s, p, claudePlaceholderBox)
			} else {
				drawFrame(t, s, p, codexPlaceholderBox)
			}
			line := Submission{Text: tc.text, ByName: "crew", EmptyBox: true}
			done := make(chan boxSubmitted, 1)
			go func() {
				res, err := s.Submit(t.Context(), line)
				done <- boxSubmitted{res, err}
			}()
			if got := written(t, p); got != tc.text {
				t.Fatalf("written %q", got)
			}
			drawFrame(t, s, p, tc.frame)
			got := <-done
			enteredAlone(t, s, p, got.res, got.err, tc.name)
		})
	}
}

// TestTheBoxsInputRegionIsReadForTheLine: the pure reading, on frames as
// the screen reads them, both agents' layouts. The input region is the box's
// first row and the rows under it down to a blank row or a rule: never a
// footer, a menu under the box or the conversation above. The line is read
// at its last place there: at the region's start it is found with nothing
// before it; after a word or a sign, with something before it; drawn inside
// a word, too; under a blank first row, alone; a repeat that overlaps ("go
// go" after "go") is the last words. A footer that repeats a word of the
// line is no evidence: Claude Code's untouched box holding "shortcuts" over
// its "? for shortcuts" footer is found with nothing before it, and Codex's
// composer holding "pearshortcuts" is found after "pear". A line wrapped at
// a word is found; a blank row inside the box is in the region, the rows
// under its rule and Codex's footer and status row are not; a frame whose
// region still reads as it did as the text was written shows nothing of
// this write (a placeholder that holds the line's words before the echo).
func TestTheBoxsInputRegionIsReadForTheLine(t *testing.T) {
	claude, codex := builtInShape(t, "claude"), builtInShape(t, "codex")
	box := func(rows ...string) string {
		return strings.Join(append(append([]string{rule80, "❯\u00a0" + rows[0]}, rows[1:]...), rule80, "  ? for shortcuts"), "\n")
	}
	composer := func(row string) string { return "  >_ OpenAI Codex (v0.163.0)\n\n› " + row + "\n\n  ? for shortcuts" }
	empty := boxEcho{}
	for _, tc := range []struct {
		name          string
		shape         *regexp.Regexp
		line, frame   string
		was           boxEcho
		found, before bool
	}{
		{"at the box's start", claude, boxLine, box(boxLine), empty, true, false},
		{"after a word", claude, boxLine, box("pear" + boxLine), empty, true, true},
		{"after a sign", claude, boxLine, box("/" + boxLine), empty, true, true},
		{"inside a word", claude, boxLine, box("peax" + boxLine + "r"), empty, true, true},
		{"after spaces alone", claude, boxLine, box("  " + boxLine), empty, true, false},
		{"under a blank first row", claude, boxLine, box("", "  "+boxLine), empty, true, false},
		{"under a word on the first row", claude, boxLine, box("pear", "  "+boxLine), empty, true, true},
		{"a repeat that overlaps", claude, "go go", box("go go go"), empty, true, true},
		{"a word the footer repeats, the box untouched", claude, "shortcuts", box("shortcuts"), empty, true, false},
		{"a word the footer repeats, Codex's composer occupied", codex, "shortcuts", composer("pearshortcuts"), empty, true, true},
		{"wrapped at a word", claude, "read the brief and begin the work", box("read the brief and", "begin the work"), empty, true, false},
		{"wrapped at a word, after a word", claude, "read the brief and begin the work", box("pear read the brief and", "begin the work"), empty, true, true},
		{"a blank row inside the box is in the region", claude, boxLine, box("pear", "", boxLine), empty, true, true},
		{"rows under the box's rule are not in it", claude, boxLine, box("") + "\n  pear " + boxLine, empty, false, false},
		{"Codex's footer and status row are not in it", codex, "shortcuts", "› pear\n\n  shortcuts status\n  ? for shortcuts", empty, false, false},
		{"a blank row inside Codex's composer is in it", codex, boxLine, "› pear\n\n  " + boxLine + "\n\n  ? for shortcuts", empty, true, true},
		{"above the box alone", claude, boxLine, "> " + boxLine + "\n" + box(""), empty, false, false},
		{"in a menu under the box alone", claude, boxLine, box("/") + "\n  /" + boxLine + "   run it", empty, false, false},
		{"Codex's composer, at its start", codex, boxLine, composer(boxLine), empty, true, false},
		{"Codex's composer, after a word", codex, boxLine, composer("pear " + boxLine), empty, true, true},
		{"a placeholder holding the line's words, no echo yet", claude, "fix lint errors", box(`Try "fix lint errors"`), boxEcho{content: `Try "fix lint errors"`, ok: true}, false, false},
		{"no shape", nil, boxLine, box("pear" + boxLine), empty, false, false},
	} {
		now := boxEchoOn(tc.frame, tc.shape)
		found, before := false, false
		if now.ok && now != tc.was {
			found, before = boxEndsWith(now.content, tc.line)
		}
		if found != tc.found || before != tc.before {
			t.Errorf("%s: found %v before %v (region %+v), want %v %v", tc.name, found, before, now, tc.found, tc.before)
		}
		if got := textBeforeOn(tc.frame, true, tc.line, tc.was, tc.shape); got != (tc.found && tc.before) {
			t.Errorf("%s: the refusal %v", tc.name, got)
		}
		if textBeforeOn(tc.frame, false, tc.line, tc.was, tc.shape) {
			t.Errorf("%s: refused on a frame not whole", tc.name)
		}
	}
}

// TestAnEchoNotDrawnWithinTheWaitIsJudgedAsBefore: the stated limit. The
// box holds a "/" the session never saw typed, the line is typed, and the
// agent draws nothing of it within the wait for its echo: the Enter is
// judged as every line's is, and written; no refusal rests on a missing
// echo. The same echo drawn late, inside the wait, is judged on it: left
// out.
func TestAnEchoNotDrawnWithinTheWaitIsJudgedAsBefore(t *testing.T) {
	s, p := newLocalWith(t, quiet(Options{PromptShape: builtInShape(t, "claude"), EchoWait: 100 * time.Millisecond}))
	drawFrame(t, s, p, claudeHolding("/", false))
	res, err := s.Submit(t.Context(), emptyBoxLine)
	if got := written(t, p); got != boxLine {
		t.Fatalf("written %q", got)
	}
	enteredAlone(t, s, p, res, err, "no echo within the wait")

	// The echo drawn after the text's pause, inside the wait: judged on it.
	s, p, _ = boxSession(t, "claude", Options{})
	drawFrame(t, s, p, claudeHolding("/", false))
	res, err = submitDrawn(t, s, p, claudeHolding("/"+boxLine, false))
	enterLeftOut(t, s, p, res, err)
}

// TestAConfirmingEnterIsLeftOutAfterTextInTheBox: a line typed at the
// empty box's start, entered; its agent does not report taking it, and by
// the time its Enter is pressed again the box shows the line after text:
// the second Enter is left out, and what the first made true stands; the
// result says the text stood before it, as a first Enter's refusal does.
func TestAConfirmingEnterIsLeftOutAfterTextInTheBox(t *testing.T) {
	s, p := newLocalWith(t, quiet(Options{PromptShape: builtInShape(t, "claude"), EchoWait: 30 * time.Second, ConfirmSubmit: true, ConfirmWait: 50 * time.Millisecond}))
	drawFrame(t, s, p, claudePlaceholderBox)
	var once atomic.Bool
	p.onBytes = func(b []byte) {
		if string(b) == "\r" && once.CompareAndSwap(false, true) {
			// The Enter went in, and the agent shows the line after text.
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
	nothingIn(t, s, p)
}

// TestAPersonEditsTheLineTypedAfterTextUntilTheirEnter: the whole path, in
// order. A "/" the session never saw typed stands in the box; the line is
// typed after it and its Enter left out (Confirm asked: no Enter at all);
// another line queued for the session waits for the turn; a person's Left
// arrow in the terminal: nothing is written by anyone but the arrow itself,
// the turn still held, the queued line still waiting; the person's Enter:
// the hold ends, and the queued line is typed and entered after it.
func TestAPersonEditsTheLineTypedAfterTextUntilTheirEnter(t *testing.T) {
	s, p, sub := boxSession(t, "claude", Options{ConfirmSubmit: true, ConfirmWait: 50 * time.Millisecond})
	drawFrame(t, s, p, claudeHolding("/", false))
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
	drawFrame(t, s, p, claudeHolding("/"+boxLine, false))
	got := <-done
	if !errors.Is(got.err, ErrLineStranded) || !got.res.TextBefore || got.res.Entered || got.res.Reentered {
		t.Fatalf("the line: %+v %v", got.res, got.err)
	}
	if !waitFor(10*time.Second, s.EditHeld) {
		t.Fatal("the turn is not held for the person's edit")
	}
	handoff := Submission{Text: "a handoff from the reviewer", ByName: "crew"}
	queued := make(chan boxSubmitted, 1)
	go func() {
		res, err := s.Submit(t.Context(), handoff)
		queued <- boxSubmitted{res, err}
	}()
	if !waitFor(10*time.Second, func() bool { return s.turnWaiters.Load() == 1 }) {
		t.Fatal("the queued line never waited for the turn")
	}
	nothingIn(t, s, p)
	typeKeys(t, s, p, sub, "\x1b[D")
	nothingIn(t, s, p)
	if !s.EditHeld() || s.turnWaiters.Load() != 1 {
		t.Fatalf("after the person's Left arrow: held %v, waiting %d", s.EditHeld(), s.turnWaiters.Load())
	}
	typeKeys(t, s, p, sub, "\r")
	drawFrame(t, s, p, claudeBlankBox)
	if got := written(t, p) + written(t, p); got != handoff.Text+"\r" {
		t.Fatalf("after the person's Enter: written %q", got)
	}
	if q := <-queued; q.err != nil || !q.res.Entered {
		t.Fatalf("the queued line: %+v %v", q.res, q.err)
	}
	if s.EditHeld() {
		t.Fatal("still held after the person's Enter")
	}
}
