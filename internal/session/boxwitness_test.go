package session

import (
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// The box shows tracked input (boxShowsTracked, #1191): a witness that only
// refuses. Every reading a line, an Enter, an answer or a move goes on by
// is today's; the witness holds an empty-box line, keeps a crew member in
// its terminal and refuses its move.

// screenText is frame as the screen's text reads it: its rows apart by a
// newline, each row's trailing spaces lost, the escape sequences of a
// test's frame left out.
func screenText(frame string) string {
	rows := strings.Split(strings.ReplaceAll(csi.ReplaceAllString(frame, ""), "\r\n", "\n"), "\n")
	for i, r := range rows {
		rows[i] = strings.TrimRight(r, " ")
	}
	return strings.Join(rows, "\n")
}

// readings are the session's two readings of its agent's prompt: while its
// startup watch lasts, and after it.
func readings(shape *regexp.Regexp) map[string]func(string) bool {
	return map[string]func(string) bool{
		"during the startup watch": func(f string) bool { return promptShown(f, shape) },
		"after it":                 func(f string) bool { return promptShownPast(f, shape, nil) },
	}
}

// TestTheWitnessIsTheBoxsFirstRowShowingExactlyTheTrackedText: the box's
// first row, after the mark and its spaces, equal to the plain text the
// model holds once the screen's normalisation is applied (every Unicode
// space a plain one, the spaces at its ends lost): "1 " is a witness for
// a row "❯ 1", and so are a digit and a dot, and a choice's form, each
// typed. Never a prefix: a model "12" is none for a row "1", a model "1"
// none for "12", a "T" none for the placeholder "Try …". Edited text, no
// text, a frame not whole, a row that is not the box's first (a message
// already sent, in the history above the box) and an agent with no shape
// are none. Codex's composer is read by its own shape.
func TestTheWitnessIsTheBoxsFirstRowShowingExactlyTheTrackedText(t *testing.T) {
	claude, codex := builtInShape(t, "claude"), builtInShape(t, "codex")
	plain := func(typed string) boxState { return boxState{typed: typed} }
	for _, tc := range []struct {
		name  string
		shape *regexp.Regexp
		frame string
		uncut bool
		st    boxState
		want  bool
	}{
		{"a digit and a space against its row", claude, claudePromptRow("1"), true, plain("1 "), true},
		{"a digit", claude, claudePromptRow("1"), true, plain("1"), true},
		{"a digit, its Enter dropped", claude, claudePromptRow("1"), true, boxState{typed: "1", entered: true}, true},
		{"two digits", claude, claudePromptRow("12"), true, plain("12"), true},
		{"a digit and a dot", claude, claudePromptRow("1."), true, plain("1."), true},
		{"a number with a dot", claude, claudePromptRow("1.5 percent"), true, plain("1.5 percent"), true},
		{"a choice's form", claude, claudePromptRow("1. fix the bug"), true, plain("1. fix the bug"), true},
		{"a word", claude, claudePromptRow("pear"), true, plain("pear"), true},
		{"a no-break space typed", claude, claudePromptRow("1"), true, plain("1 "), true},
		{"Codex's composer holding a digit", codex, codexComposer("1"), true, plain("1"), true},
		{"a model of 12 against a row of 1", claude, claudePromptRow("1"), true, plain("12"), false},
		{"a model of 1 against a row of 12", claude, claudePromptRow("12"), true, plain("1"), false},
		{"a T against the placeholder", claude, claudePromptRow(`Try "fix lint errors"`), true, plain("T"), false},
		{"edited text", claude, claudePromptRow("1"), true, boxState{typed: "1", edited: true}, false},
		{"nothing typed", claude, claudePromptRow(""), true, boxState{}, false},
		{"spaces typed", claude, claudePromptRow(""), true, plain("  "), false},
		{"a frame not whole", claude, claudePromptRow("1"), false, plain("1"), false},
		{"a message sent, above an empty box", claude, claudeBanner + "> 2\r\n\r\n" + rule80 + "\r\n❯ \r\n" + rule80 + "\r\n  ? for shortcuts", true, plain("2"), false},
		{"no shape", nil, claudePromptRow("1"), true, plain("1"), false},
		{"Codex's composer under Claude Code's shape", claude, codexComposer("1"), true, plain("1"), false},
	} {
		read := func(string) bool { return false }
		if tc.shape != nil {
			read = func(f string) bool { return promptShown(f, tc.shape) }
		}
		if got := boxShowsTracked(screenText(tc.frame), tc.uncut, tc.st, tc.shape, read); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestNoDialogIsAWitnessWhateverTheBoxHolds: every dialog the repository's
// tests draw (Claude Code's startup, trust, permission, plan and question
// dialogs, its question's typed field, a question about a folder's tool
// servers, dialogs under, inside and above an intact box, dialogs no
// catalog entry knows, Codex's update, trust and approval), and each made
// as close to the prompt as a cut can make it (a marked choice cut to its
// number above an intact box, inside the box, as the box's first row with
// a choice under it, the trust question's marked row cut to its number):
// with the model holding a typed "1", and in turn every row's own text
// after its mark and every whole row (what a person could have typed and
// the agent dropped), none is a witness, by either reading and either
// built-in shape. Nothing of them is a refusal the witness gives.
func TestNoDialogIsAWitnessWhateverTheBoxHolds(t *testing.T) {
	// cut is frame with its row old made new; old must stand in it.
	cut := func(frame, old, new string) string {
		if !strings.Contains(frame, old) {
			t.Fatalf("%q is not in the frame", old)
		}
		return strings.Replace(frame, old, new, 1)
	}
	tools := " New MCP server found in .mcp.json: tools\r\n\r\n ❯ Use this and all future MCP servers in this project\r\n   Use this MCP server\r\n\r\n Enter to confirm · Esc to reject"
	frames := map[string]string{
		"claudeTheme":                 claudeTheme,
		"claudeLogin":                 claudeLogin,
		"claudePermission":            claudePermission,
		"claudeUnderBox":              claudeUnderBox,
		"claudeBoxedChoice":           claudeBoxedChoice,
		"claudeChoiceAboveBox":        claudeChoiceAboveBox,
		"choiceAboveTheBox":           choiceAboveTheBox,
		"memberTrustFrame":            memberTrustFrame,
		"pickFrame":                   pickFrame,
		"unknownDialog":               unknownDialog,
		"unknownSignIn":               unknownSignIn,
		"claudeBash":                  claudeBash,
		"claudeWrite":                 claudeWrite,
		"claudePlan":                  claudePlan(planAuto, 1),
		"claudePlanTyped":             claudePlanTyped,
		"claudeAsk":                   claudeAsk,
		"claudeAskReview":             claudeAskReview,
		"claudeAskField":              claudeAskField,
		"claudeAskFieldTyped":         claudeAskFieldTyped,
		"codexUpdate":                 codexUpdate,
		"codexTrust":                  codexTrust,
		"codexApproval":               codexApproval,
		"codexChoicesOnly":            screenText(codexChoicesOnly),
		"codexChoicesAbovePrompt":     screenText(codexChoicesAbovePrompt),
		"claudeAskField with a digit": cut(claudeAskField, "❯ 3. Type something.", "❯ 3. 1 (y)"),
		"the tool servers' question":  tools,
		"a choice cut to its number above an intact box": cut(claudeChoiceAboveBox, " ❯ 1. Yes", " ❯ 1"),
		"a choice cut to its number inside the box":      cut(claudeBoxedChoice, " ❯ 1. Use Acme", " ❯ 1"),
		"a cut choice as the box's first row, a choice under it": strings.Join([]string{
			rule80, "❯ 1", "  2. No", rule80, "  ? for shortcuts"}, "\r\n"),
		"the trust question's marked row cut to its number": cut(memberTrustFrame, " ❯ 1. No, exit", " ❯ 1"),
		"Codex's update with its marked row cut":            cut(codexUpdate, "› 1. Update now (runs `npm install -g @openai/codex`)", "› 1"),
	}
	markRow := regexp.MustCompile(`^\s*[^\p{L}\p{N}\s]\s*(.*?)\s*$`)
	for name, frame := range frames {
		text := screenText(frame)
		models := map[string]bool{"1": true}
		for _, row := range strings.Split(plainSpaces(text), "\n") {
			if m := markRow.FindStringSubmatch(row); m != nil {
				models[m[1]] = true
			}
			models[strings.TrimSpace(row)] = true
		}
		for _, id := range []string{"claude", "codex"} {
			shape := builtInShape(t, id)
			for reading, read := range readings(shape) {
				for typed := range models {
					if boxShowsTracked(text, true, boxState{typed: typed}, shape, read) {
						t.Errorf("%s under %s's shape, %s, the box holding %q: a witness", name, id, reading, typed)
					}
				}
			}
		}
	}
}

// refusedWhole submits sub and fails unless it is refused, nothing of it
// written.
func refusedWhole(t *testing.T, s *Local, p *fakeProc, sub Submission, what string) error {
	t.Helper()
	res, err := s.Submit(t.Context(), sub)
	if err == nil || res.Typed || res.Entered {
		t.Fatalf("%s: %+v %v", what, res, err)
	}
	nothingWrittenNow(t, s, p)
	return err
}

// TestABoxHoldingADigitIsNoPromptAndTakesNoLine: a person's digit (alone,
// with a space, two) typed into Claude Code's box and Codex's composer and
// drawn there: the screen is not the agent's prompt by today's reading
// (AtPrompt false, its private reading too), the box shows tracked input,
// and every line that is typed today at a prompt that holds text is
// refused there, nothing of it written: a person's line, a crew's line a
// run delivers, the launch's first message, an Enter alone. The witness
// lets none of them be typed.
func TestABoxHoldingADigitIsNoPromptAndTakesNoLine(t *testing.T) {
	for _, tc := range []struct {
		agent, typed string
		frame        string
	}{
		{"claude", "1", claudePromptRow("1")},
		{"claude", "1 ", claudePromptRow("1")},
		{"claude", "12", claudePromptRow("12")},
		{"codex", "1", codexComposer("1")},
	} {
		t.Run(tc.agent+" "+tc.typed, func(t *testing.T) {
			s, p, sub := pastFirstLine(t, shapedAgent{tc.agent, shapedAgents()[map[string]int{"claude": 0, "codex": 1}[tc.agent]].prompt}, Options{})
			typeKeys(t, s, p, sub, tc.typed)
			draw(t, s, p, tc.frame)
			if s.AtPrompt() || s.atPrompt() {
				t.Fatal("the box holding a digit read as the agent's prompt")
			}
			if _, occupied := s.promptReading(); !occupied {
				t.Fatal("the box holding the typed digit is no witness")
			}
			for _, line := range []Submission{
				{Text: "fix the bug", By: sub},
				{Text: "Task t2: next", ByName: "crew", RunDelivered: true},
				{Text: "read the brief", ByName: "launch", PromptHoldsText: true},
				{By: sub},
			} {
				refusedWhole(t, s, p, line, "a line at the digit")
			}
		})
	}
}

// TestAnEmptyBoxLineWaitsAtADigitWithTheBoxsWords: a digit typed into
// Claude Code's box while its startup watch lasts (its trust question
// known, the first line not entered yet): an empty-box line is held as the
// box holding text (ErrBoxHoldsText), not in the startup words, nothing
// written; the digit deleted and the fresh box drawn, it is typed and
// entered alone.
func TestAnEmptyBoxLineWaitsAtADigitWithTheBoxsWords(t *testing.T) {
	s, p := newLocalWith(t, quiet(Options{PromptShape: builtInShape(t, "claude"), TrustPattern: memberTrust, TrustAnswers: memberTrustAnswers}))
	sub := controller(t, s, "ann")
	drawFrame(t, s, p, claudePlaceholderBox)
	typeKeys(t, s, p, sub, "1")
	drawFrame(t, s, p, claudeHolding("1", false))
	if !s.trust.Watching() {
		t.Fatal("the startup watch is over: the test proves nothing")
	}
	held(t, s, p, ErrBoxHoldsText, "the box holding the digit")
	typeKeys(t, s, p, sub, "\x7f")
	drawFrame(t, s, p, claudePlaceholderBox)
	typedAlone(t, s, p, "the digit deleted")
}

// TestAVetoBeforeTheStartupRuleForgetsNothing (the paper read's first
// sequence): a word typed while Codex loads and dropped, its model plain;
// ordinary output quoting the update question's words above an empty
// composer; an empty-box line then is refused by the startup rule, and the
// model keeps the word (the veto before that rule changes nothing). The
// quoted words gone, Up recalls the word: the model, holding it, is
// edited; the composer drawn holding the word, the next empty-box line is
// held, nothing typed after the word.
func TestAVetoBeforeTheStartupRuleForgetsNothing(t *testing.T) {
	s, p, sub, write := orderSession(t, true)
	typeKeys(t, s, p, sub, "pear")
	write(codexQuoted)
	refusedWhole(t, s, p, Submission{Text: emptyBoxLine.Text, ByName: "crew", EmptyBox: true}, "the line at the quoted words")
	if st := s.box.state(); st.typed != "pear" || st.edited {
		t.Fatalf("the word forgotten at the quoted words: %+v", st)
	}
	write(codexPrompt)
	typeKeys(t, s, p, sub, "\x1b[A")
	write(codexFrame([]string{"  >_ OpenAI Codex (v0.163.0)", "", "› pear", "", "  ? for shortcuts"}))
	err := refusedWhole(t, s, p, Submission{Text: emptyBoxLine.Text, ByName: "crew", EmptyBox: true}, "the line at the recalled word")
	if !errors.Is(err, ErrBoxHoldsText) {
		t.Fatalf("the line at the recalled word: %v, want the box's hold", err)
	}
}

// TestAnEnterAtADigitBoxReleasesNothing (the paper read's second
// sequence): "1" and Enter written while Claude Code loads (it keeps the
// digit and drops the Enter), the box drawn with the digit, then one write
// of "a", Left and Enter: the model is edited and does not let it go, since
// the screen as that Enter went in was not the agent's prompt by today's
// reading; the box drawn holding "1a", the empty-box line is held as
// edited text, nothing typed after it.
func TestAnEnterAtADigitBoxReleasesNothing(t *testing.T) {
	s, p := newLocalWith(t, quiet(Options{PromptShape: builtInShape(t, "claude")}))
	sub := controller(t, s, "ann")
	typeKeys(t, s, p, sub, "1\r")
	drawFrame(t, s, p, claudeHolding("1", false))
	typeKeys(t, s, p, sub, "a\x1b[D\r")
	if st := s.box.state(); !st.edited || st.typed == "" {
		t.Fatalf("after the Enter at the digit's box: %+v, want edited text kept", st)
	}
	refusedWhole(t, s, p, emptyBoxLine, "the line at the digit's box")
	drawFrame(t, s, p, claudeHolding("1a", false))
	held(t, s, p, ErrBoxHoldsEditedText, "the box holding the edited text")
}

// TestADialogShowingTheTrackedTextIsHeldNeverAnswered (the paper read's
// fifth finding): the witness can stand at a dialog, and there it only
// holds. "1. Use Acme" typed while Claude Code loads and dropped, then a
// boxed dialog whose only choice is those words; and Codex's "Waiting for
// startup" typed and then shown in its composer before its session is
// configured. Each is a witness; the screen is not the agent's prompt; an
// empty-box line is held as the box holding text, a person's line, a
// crew's line and an Enter alone are refused, nothing written: no choice
// is picked and no question answered; and the member's move is refused.
// A person then sees the member kept in its terminal, the run's log saying
// a person typed in it first and that its prompt box holds text; they
// answer the dialog in the terminal and clear the box, and the prompt is
// typed then.
func TestADialogShowingTheTrackedTextIsHeldNeverAnswered(t *testing.T) {
	acme := "Choose an account\r\n" + rule80 + "\r\n❯ 1. Use Acme\r\n" + rule80 + "\r\nEnter to confirm"
	for _, tc := range []struct {
		name, typed, frame string
		session            func(t *testing.T) (*Local, *fakeProc)
	}{
		{"a dialog's only choice", "1. Use Acme", acme, func(t *testing.T) (*Local, *fakeProc) { return memberSession(t, false) }},
		{"Codex's startup words", "Waiting for startup", codexComposer("Waiting for startup"), func(t *testing.T) (*Local, *fakeProc) {
			return newLocalWith(t, quiet(Options{PromptShape: builtInShape(t, "codex")}))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, p := tc.session(t)
			sub := controller(t, s, "ann")
			typeKeys(t, s, p, sub, tc.typed)
			draw(t, s, p, tc.frame)
			if s.AtPrompt() {
				t.Fatal("the dialog read as the agent's prompt")
			}
			if _, occupied := s.promptReading(); !occupied {
				t.Fatal("no witness: the test proves nothing")
			}
			if err := refusedWhole(t, s, p, Submission{Text: emptyBoxLine.Text, ByName: "crew", EmptyBox: true}, "the empty-box line"); !errors.Is(err, ErrBoxHoldsText) {
				t.Fatalf("the empty-box line: %v", err)
			}
			for _, line := range []Submission{{Text: "1", By: sub}, {Text: "Task t2: next", ByName: "crew"}, {By: sub}} {
				refusedWhole(t, s, p, line, "a line at the dialog")
			}
			if s.opts.MemberWay == WayProtocol {
				f, ts := sessiontest.NewFakeProtocol(), &terminals{}
				ts.cleanup(t)
				moveRefusedTypedFirst(t, s, p, f, ts)
			}
		})
	}
}

// procEnded reports whether p was stopped or has exited.
func procEnded(p *fakeProc) bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

// moveRefusedTypedFirst moves s fresh and fails unless the move is refused
// with the words of text typed first, nothing stopped or started.
func moveRefusedTypedFirst(t *testing.T, s *Local, p *fakeProc, f *sessiontest.FakeProtocol, ts *terminals) {
	t.Helper()
	err := s.MoveFresh(memberStarts(f, ts))
	var r *MoveRefusal
	if !errors.As(err, &r) || r.Words != TypedFirstWords {
		t.Fatalf("MoveFresh = %v, want refused: %s", err, TypedFirstWords)
	}
	if s.Way() != WayTerminal || len(f.Calls()) != 0 || len(ts.started()) != 0 || procEnded(p) {
		t.Fatalf("a refused move started or stopped something: way %s, calls %v, terminals %v, stopped %v", s.Way(), f.Calls(), ts.started(), procEnded(p))
	}
}

// TestATrackedDigitRefusesTheMove (the paper read's third sequence): a
// digit typed while Claude Code loads (a dialog's key, not counted as a
// person's text), then the box drawn with it: the member's move is refused
// with the words of text typed first, from the same reading the move
// judges by, and the terminal is not stopped; the question about a folder's
// tool servers drawn next, the move is refused as not at its prompt;
// nothing is sent to a chat, and the member keeps its terminal throughout.
// A digit and a space typed at the prompt itself are refused the same.
func TestATrackedDigitRefusesTheMove(t *testing.T) {
	t.Run("while the agent loads", func(t *testing.T) {
		s, p := memberSession(t, false)
		f, ts := sessiontest.NewFakeProtocol(), &terminals{}
		ts.cleanup(t)
		draw(t, s, p, claudeBanner+"   Loading…")
		sub := controller(t, s, "ann")
		typeKeys(t, s, p, sub, "1")
		if s.typedText.Load() {
			t.Fatal("the digit counted as a person's text: the test proves nothing")
		}
		draw(t, s, p, claudePromptRow("1"))
		if !s.KeepsTerminal() {
			t.Fatal("the member does not keep its terminal")
		}
		moveRefusedTypedFirst(t, s, p, f, ts)
		draw(t, s, p, " New MCP server found in .mcp.json: tools\r\n\r\n ❯ Use this and all future MCP servers in this project\r\n   Use this MCP server\r\n\r\n Enter to confirm · Esc to reject")
		err := s.MoveFresh(memberStarts(f, ts))
		var r *MoveRefusal
		if !errors.As(err, &r) || r.Words != NotAtPromptYetWords {
			t.Fatalf("MoveFresh at the tool servers' question = %v", err)
		}
		if s.Way() != WayTerminal || len(f.Calls()) != 0 || len(ts.started()) != 0 || procEnded(p) {
			t.Fatalf("the move went on: way %s, calls %v, terminals %v, stopped %v", s.Way(), f.Calls(), ts.started(), procEnded(p))
		}
	})
	t.Run("at the prompt", func(t *testing.T) {
		s, p := memberSession(t, false)
		f, ts := sessiontest.NewFakeProtocol(), &terminals{}
		ts.cleanup(t)
		draw(t, s, p, claudePromptRow(""))
		typeKeys(t, s, p, controller(t, s, "ann"), "1 ")
		draw(t, s, p, claudePromptRow("1"))
		if !s.KeepsTerminal() {
			t.Fatal("the member does not keep its terminal")
		}
		moveRefusedTypedFirst(t, s, p, f, ts)
	})
}

// TestALetterAtTheTrustQuestionLetsTheMemberMove (the paper read's fourth
// sequence): a "T" typed in the terminal while the trust question shows,
// the trust answered by its choice, the fresh box drawn with its
// placeholder, which begins with that T: no witness (never a prefix), the
// member keeps no terminal, and it moves to its chat as before. Its twin
// whose chat does not start is TestATerminalStartedAgainBeginsWithAnEmptyBox.
func TestALetterAtTheTrustQuestionLetsTheMemberMove(t *testing.T) {
	s, p := memberSession(t, false)
	f, ts := sessiontest.NewFakeProtocol(), &terminals{}
	ts.cleanup(t)
	was := s.Info().AgentSession.ID
	draw(t, s, p, memberTrustFrame)
	moveWaitFor(t, "the trust question shown", func() bool {
		att := s.Info().Attention
		return att.State == AttentionNeedsInput && att.Source == SourceTrust && att.ID != ""
	})
	sub := controller(t, s, "ann")
	typeKeys(t, s, p, sub, "T")
	if err := s.AnswerInput(t.Context(), sub, s.Info().Attention.ID, []byte(memberTrustAnswers[0].Input)); err != nil {
		t.Fatal(err)
	}
	untilIdle(t, s)
	drawFrame(t, s, p, claudePlaceholderBox)
	moveWaitFor(t, "the trust question gone", func() bool { return s.Info().Attention.State != AttentionNeedsInput })
	if s.KeepsTerminal() {
		t.Fatal("the member keeps its terminal for a letter at the trust question")
	}
	if err := s.MoveFresh(memberStarts(f, ts)); err != nil {
		t.Fatalf("MoveFresh = %v", err)
	}
	if as := s.Info().AgentSession; s.Way() != WayProtocol || as == nil || as.ID == was {
		t.Fatalf("after the move: way %s, conversation %+v", s.Way(), as)
	}
}

// TestTheBoxAsClaudeCodeDrawsItIsAWitness: the box's first row as Claude
// Code 2.1.332 draws it, cell by cell: the mark, a no-break space, the
// typed text and nothing after it; a typed space is no cell written (the
// cursor moves on, the cell stays unwritten), so a trailing one leaves no
// trace and one between leaves an unwritten cell. For each text a person
// typed, the box drawn so shows tracked input; the empty box's dim
// placeholder is none, for no text and for a "T" typed, and the screen
// with a digit alone, or a digit and a dot, is still not the agent's
// prompt by today's reading.
func TestTheBoxAsClaudeCodeDrawsItIsAWitness(t *testing.T) {
	dimPlaceholder := claudeBox([]string{"\x1b[2m" + claudePlaceholder + "\x1b[22m"}, 1, 3, false)
	for _, tc := range []struct {
		typed, row string
		prompt     bool
	}{
		{"1", "1", false},
		{"1 ", "1", false},
		{"1 2", "1\x1b[C2", true},
		{"1.", "1.", false},
		{"1. ", "1.", false},
		{"1. f", "1.\x1b[Cf", false},
		{"pear", "pear", true},
	} {
		t.Run(tc.typed, func(t *testing.T) {
			s, p := newLocalWith(t, quiet(Options{PromptShape: builtInShape(t, "claude")}))
			sub := controller(t, s, "ann")
			drawFrame(t, s, p, dimPlaceholder)
			if _, occupied := s.promptReading(); occupied {
				t.Fatal("the placeholder, nothing typed: a witness")
			}
			typeKeys(t, s, p, sub, tc.typed)
			drawFrame(t, s, p, claudeBox([]string{tc.row}, 1, 3+len(tc.typed), false))
			at, occupied := s.promptReading()
			if !occupied || at != tc.prompt || s.AtPrompt() != tc.prompt {
				t.Fatalf("the box holding %q (%q on the screen): prompt %v, witness %v", tc.typed, s.ScreenLines(24)[1], at, occupied)
			}
		})
	}
	s, p := newLocalWith(t, quiet(Options{PromptShape: builtInShape(t, "claude")}))
	typeKeys(t, s, p, controller(t, s, "ann"), "T")
	drawFrame(t, s, p, dimPlaceholder)
	if _, occupied := s.promptReading(); occupied {
		t.Fatal("a T against the dim placeholder: a witness")
	}
}
