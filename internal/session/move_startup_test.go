package session

import (
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// A terminal that starts again on its conversation after a chat (a move
// back) is watched for its program's startup questions as a launch's is:
// a question drawn is asked with its own choices, a line meets it refused,
// and the question's choice answers it. Nothing else of a launch's watch is
// armed: the numbered rows of the conversation's history the terminal
// redraws are read as after the launch's watch
// (TestATerminalMovedBackReadsItsScreenFromItsFirstFrame).

// movedBackQuestion is, for each agent with a prompt shape, a startup
// question its catalog entry watches for, the screen that draws it, and
// the input of the choice a test answers with.
type movedBackQuestion struct {
	q      StartupQuestion
	screen string
	choice string
}

func movedBackQuestions() map[string]movedBackQuestion {
	return map[string]movedBackQuestion{
		// Claude Code's trust question, as its catalog entry has it.
		"claude": {
			q: StartupQuestion{
				Pattern: regexp.MustCompile(`Is\s*this\s*a\s*project\s*you\s*created\s*or\s*one\s*you\s*trust\?`),
				Answers: []Option{{Label: "Yes, I trust this folder", Input: "\x1b[B\r"}, {Label: "No, exit", Input: "\r"}},
			},
			screen: memberTrustFrame,
			choice: "\x1b[B\r",
		},
		// Codex's update question, its first choice an installer's run.
		"codex": {q: codexUpdateQuestion(), screen: codexUpdateScreen, choice: "3"},
	}
}

// movedBack is shapedMovable's session, with opts, moved to its chat and
// back, with the startup question mb watched for, and the terminal started
// again.
func movedBack(t *testing.T, a shapedAgent, mb movedBackQuestion, opts Options) (*Local, *fakeProc, *Subscription) {
	t.Helper()
	opts.Questions = append(opts.Questions, mb.q)
	s, _, sub := shapedMovable(t, a, opts)
	ts := &terminals{}
	ts.cleanup(t)
	toChat(t, s, sessiontest.NewFakeProtocol(), ts)
	if _, err := s.SwapWay(WayTerminal, MoveStarts{Terminal: ts.start}); err != nil {
		t.Fatal(err)
	}
	settled(t, s)
	if s.Way() != WayTerminal || len(ts.started()) != 1 {
		t.Fatalf("way %q, %d terminals", s.Way(), len(ts.started()))
	}
	if s.trust.Watching() || !s.again.Watching() {
		t.Fatalf("after the move back: the launch's watch %v, the questions' %v", s.trust.Watching(), s.again.Watching())
	}
	ts.mu.Lock()
	p := ts.procs[0]
	ts.mu.Unlock()
	return s, p, sub
}

// TestATerminalMovedBackAsksItsStartupQuestion: the terminal started again
// draws a startup question. A line sent while it shows, not asked yet (the
// watch's look held at its gate) and asked, is refused in the question's
// words, nothing of it written; it is asked with the screen's own choices;
// the question's choice is what the program is written; once
// the program draws its prompt the next line is typed and entered, and its
// Enter ends the watch.
func TestATerminalMovedBackAsksItsStartupQuestion(t *testing.T) {
	for _, a := range shapedAgents() {
		t.Run(a.id, func(t *testing.T) {
			mb := movedBackQuestions()[a.id]
			s, p, sub := movedBack(t, a, mb, Options{})
			// The watch's look held: the question is on the screen and
			// not asked yet, and a line is refused by the screen alone.
			release := gate(t, s.again)
			if _, err := p.outW.Write([]byte("\x1b[2J\x1b[H" + mb.screen)); err != nil {
				t.Fatal(err)
			}
			moveWaitFor(t, "the question on the screen", func() bool { return s.startupIn(s.asked.Seen().Text) })
			if at := s.Info().Attention; at.Source == SourceTrust {
				t.Fatalf("asked before its look: %+v", at)
			}
			res, err := s.Submit(t.Context(), Submission{Text: "fix the bug", By: sub})
			if !errors.Is(err, ErrTrustQuestion) || res.Typed {
				t.Fatalf("a line at the question not asked yet: %+v %v", res, err)
			}
			nothingIn(t, s, p)
			release()
			att := waitAttention(t, s, func(at Attention) bool {
				return at.Source == SourceTrust && at.State == AttentionNeedsInput
			})
			if len(att.Options) != len(mb.q.Answers) || att.ID == "" {
				t.Fatalf("the question %+v", att)
			}
			for i, o := range att.Options {
				if o.Label != mb.q.Answers[i].Label || o.Input != mb.q.Answers[i].Input {
					t.Fatalf("choice %d: %+v", i, o)
				}
			}
			res, err = s.Submit(t.Context(), Submission{Text: "fix the bug", By: sub})
			if !errors.Is(err, ErrTrustQuestion) || res.Typed {
				t.Fatalf("a line at the question asked: %+v %v", res, err)
			}
			nothingIn(t, s, p)
			if err := s.AnswerInput(t.Context(), sub, att.ID, []byte(mb.choice)); err != nil {
				t.Fatal(err)
			}
			if got := written(t, p); got != mb.choice {
				t.Fatalf("written %q, want the choice %q", got, mb.choice)
			}
			draw(t, s, p, history(a.id, ownLine, false))
			if res, err := s.Submit(t.Context(), Submission{Text: "now run the tests", By: sub}); err != nil || !res.Entered {
				t.Fatalf("a line at the prompt after the question: %+v %v", res, err)
			}
			typed(t, p, "now run the tests")
			if s.again.Watching() {
				t.Fatal("the watch outlasted the first line after the move back")
			}
		})
	}
}

// TestATerminalMovedBackWithNoQuestionTakesALine: the watch armed again,
// the terminal started again draws the conversation's history, numbered
// rows in it (the numbered line the session entered before the move) and no
// startup question: a line is typed and entered as after the launch's
// watch, and the Enter is not held for what may be a dialog's choice.
func TestATerminalMovedBackWithNoQuestionTakesALine(t *testing.T) {
	for _, a := range shapedAgents() {
		t.Run(a.id, func(t *testing.T) {
			s, p, sub := movedBack(t, a, movedBackQuestions()[a.id], Options{})
			draw(t, s, p, history(a.id, ownLine, false))
			if s.startupMayShow() {
				t.Fatal("the history's numbered rows read as a startup question's choices")
			}
			if res, err := s.Submit(t.Context(), Submission{Text: "now run the tests", By: sub}); err != nil || !res.Entered {
				t.Fatalf("a line under the redrawn history: %+v %v", res, err)
			}
			typed(t, p, "now run the tests")
			nothingIn(t, s, p)
		})
	}
}

// quoting is the agent's screen with the person's line in its history, the
// agent's answer under it quoting a startup question's words (quote), and
// its prompt at rest under them.
func quoting(id, quote string) string {
	if id == "claude" {
		return strings.Join([]string{"❯ " + ownLine, "", "● It asked: " + quote, "", rule80, "❯ ", rule80, "  ? for shortcuts"}, "\r\n")
	}
	return codexRows("› "+ownLine, "", "• It asked: "+quote, "", "› Ask Codex to do anything", "", "  ? for shortcuts")
}

// movedBackDialog is the agent's startup question of movedBackQuestions as
// rows a program prints under what it drew before.
func movedBackDialog(id string) string {
	if id == "claude" {
		return memberTrustFrame
	}
	return codexUpdate
}

// againLooked waits until the watch of the startup questions after a move
// back (again) has looked at all it was fed, and that look's fire has
// ended. The bound only bounds a hang.
func againLooked(t *testing.T, s *Local) {
	t.Helper()
	moveWaitFor(t, "the watch's look", func() bool { return s.again.LookedAt() == s.again.Fed() })
	s.again.fireMu.Lock()
	//lint:ignore SA2001 the empty critical section is the wait for a look in flight
	s.again.fireMu.Unlock()
}

// TestATerminalMovedBackWhoseHistoryQuotesAStartupQuestionTakesALine: the
// terminal started again redraws the conversation, an answer in it quoting
// a startup question's words above the agent's prompt. While that frame is
// half drawn (its synchronized update not ended) a line is refused in the
// question's words, nothing written. Drawn whole, the words are history
// above a prompt: no question is raised, a line is typed and entered, and
// its Enter ends the watch.
func TestATerminalMovedBackWhoseHistoryQuotesAStartupQuestionTakesALine(t *testing.T) {
	quotes := map[string]map[string]string{
		"claude": {"the trust question": "Trust this folder?", "its startup question": "Is this a project you created or one you trust?"},
		"codex":  {"the trust question": "Trust this folder?", "its startup question": "Update now (runs `npm install -g @openai/codex`)"},
	}
	for _, a := range shapedAgents() {
		for name, quote := range quotes[a.id] {
			t.Run(a.id+" quoting "+name, func(t *testing.T) {
				s, p, sub := movedBack(t, a, movedBackQuestions()[a.id], Options{})
				if !s.startupIn(quote) {
					t.Fatalf("%q is no startup question's words", quote)
				}
				// The watch's look held: the one that takes the half frame
				// decides only once the frame has ended.
				release := gate(t, s.again)
				if _, err := p.outW.Write([]byte("\x1b[?2026h\x1b[2J\x1b[H" + quoting(a.id, quote))); err != nil {
					t.Fatal(err)
				}
				moveWaitFor(t, "the half frame on the screen", func() bool {
					v := s.asked.Seen()
					return !v.Uncut && strings.Contains(v.Text, "It asked")
				})
				res, err := s.Submit(t.Context(), Submission{Text: "now run the tests", By: sub})
				if !errors.Is(err, ErrTrustQuestion) || res.Typed {
					t.Fatalf("a line at half a frame: %+v %v", res, err)
				}
				nothingIn(t, s, p)
				if _, err := p.outW.Write([]byte("\x1b[?2026l")); err != nil {
					t.Fatal(err)
				}
				moveWaitFor(t, "the frame's end", func() bool { return s.asked.Seen().Uncut })
				release()
				againLooked(t, s)
				if at := s.Info().Attention; at.Source == SourceTrust {
					t.Errorf("the history's words asked as a question: %+v", at)
				}
				if s.startupMayShow() {
					t.Error("the history's words read as a startup question up")
				}
				if res, err := s.Submit(t.Context(), Submission{Text: "now run the tests", By: sub}); err != nil || !res.Entered {
					t.Fatalf("a line under the history: %+v %v", res, err)
				}
				typed(t, p, "now run the tests")
				nothingIn(t, s, p)
				if s.again.Watching() {
					t.Fatal("the watch outlasted the first line after the move back")
				}
			})
		}
	}
}

// TestATerminalMovedBackAsksAStartupQuestionDrawnUnderItsHistory: the
// terminal started again prints its startup question under the
// conversation it redrew, the agent's prompt above the question and none
// under it. A line is refused in the question's words before the question
// is asked (the watch's look held at its gate) and after; it is asked with
// its own choices, and its choice is what the program is written. A
// question's words among the rows the prompt's shape reads, under its
// marked row, have no prompt under them either: the question is asked and
// a line is refused.
func TestATerminalMovedBackAsksAStartupQuestionDrawnUnderItsHistory(t *testing.T) {
	inShape := map[string]string{
		"claude": strings.Join([]string{"❯ " + ownLine, "", "● Done: both.", "", rule80, "❯ ", rule80, "  ? for shortcuts", "  Trust this folder?"}, "\r\n"),
		"codex":  codexRows("› "+ownLine, "", "• Done: both.", "", "› Ask Codex to do anything", "  Trust this folder?", "", "  ? for shortcuts"),
	}
	for _, a := range shapedAgents() {
		t.Run(a.id+" in the prompt's rows", func(t *testing.T) {
			s, p, sub := movedBack(t, a, movedBackQuestions()[a.id], Options{})
			if !s.opts.PromptShape.MatchString(plainSpaces(strings.ReplaceAll(inShape[a.id], "\r\n", "\n"))) {
				t.Fatal("the words are not among the rows the prompt's shape reads")
			}
			draw(t, s, p, inShape[a.id])
			againLooked(t, s)
			if !s.startupMayShow() {
				t.Error("the words in the prompt's rows read as not up")
			}
			if at := s.Info().Attention; at.Source != SourceTrust || at.State != AttentionNeedsInput {
				t.Errorf("the words in the prompt's rows not asked: %+v", at)
			}
			res, err := s.Submit(t.Context(), Submission{Text: "fix the bug", By: sub})
			if !errors.Is(err, ErrTrustQuestion) || res.Typed {
				t.Fatalf("a line at the question's words in the prompt's rows: %+v %v", res, err)
			}
			nothingIn(t, s, p)
		})
		t.Run(a.id, func(t *testing.T) {
			mb := movedBackQuestions()[a.id]
			s, p, sub := movedBack(t, a, mb, Options{})
			release := gate(t, s.again)
			draw(t, s, p, history(a.id, ownLine, false)+"\r\n\r\n"+movedBackDialog(a.id))
			res, err := s.Submit(t.Context(), Submission{Text: "fix the bug", By: sub})
			if !errors.Is(err, ErrTrustQuestion) || res.Typed {
				t.Fatalf("a line at the question not asked yet: %+v %v", res, err)
			}
			nothingIn(t, s, p)
			if !s.startupMayShow() {
				t.Fatal("the question under the history read as not up")
			}
			release()
			againLooked(t, s)
			att := s.Info().Attention
			if att.Source != SourceTrust || att.State != AttentionNeedsInput || len(att.Options) != len(mb.q.Answers) {
				t.Fatalf("the question %+v", att)
			}
			res, err = s.Submit(t.Context(), Submission{Text: "fix the bug", By: sub})
			if !errors.Is(err, ErrTrustQuestion) || res.Typed {
				t.Fatalf("a line at the question asked: %+v %v", res, err)
			}
			nothingIn(t, s, p)
			if err := s.AnswerInput(t.Context(), sub, att.ID, []byte(mb.choice)); err != nil {
				t.Fatal(err)
			}
			if got := written(t, p); got != mb.choice {
				t.Fatalf("written %q, want the choice %q", got, mb.choice)
			}
		})
	}
}

// TestAStartupQuestionUnderAHistoryThatQuotesItIsAskedOnce: the terminal
// started again redraws the conversation, an answer in it quoting its
// startup question's words above the agent's prompt: nothing is asked.
// Then it prints that question under it. The question is asked, once,
// with its own choices; the screen drawn again asks nothing more; a line is
// refused; its choice is what the program is written.
func TestAStartupQuestionUnderAHistoryThatQuotesItIsAskedOnce(t *testing.T) {
	quotes := map[string]string{
		"claude": "Is this a project you created or one you trust?",
		"codex":  "Update available · 0.163.0 → 0.167.0, Update now (runs npm)",
	}
	for _, a := range shapedAgents() {
		t.Run(a.id, func(t *testing.T) {
			mb := movedBackQuestions()[a.id]
			log := &ownLog{}
			s, p, sub := movedBack(t, a, mb, Options{OnActivity: log.hook})
			from := log.len()
			history := quoting(a.id, quotes[a.id])
			if s.lastStartup(history) != s.lastStartup(movedBackDialog(a.id)) {
				t.Fatalf("the history quotes %q, the question shows %q", s.lastStartup(history), s.lastStartup(movedBackDialog(a.id)))
			}
			draw(t, s, p, history)
			againLooked(t, s)
			if at := s.Info().Attention; at.Source == SourceTrust {
				t.Fatalf("the history's words asked as a question: %+v", at)
			}
			// Printed under the history, nothing erased.
			if _, err := p.outW.Write([]byte("\r\n\r\n" + movedBackDialog(a.id))); err != nil {
				t.Fatal(err)
			}
			rows := strings.Split(movedBackDialog(a.id), "\r\n")
			last := strings.TrimSpace(rows[len(rows)-1])
			moveWaitFor(t, "the question on the screen", func() bool { return strings.Contains(s.asked.Seen().Text, last) })
			againLooked(t, s)
			att := s.Info().Attention
			if att.Source != SourceTrust || att.State != AttentionNeedsInput || len(att.Options) != len(mb.q.Answers) {
				t.Fatalf("asked %+v, want the question under the history", att)
			}
			for i, o := range att.Options {
				if o.Label != mb.q.Answers[i].Label || o.Input != mb.q.Answers[i].Input {
					t.Fatalf("choice %d: %+v", i, o)
				}
			}
			logged(t, log, string(AttentionNeedsInput)+" "+att.Message)
			// Drawn again: another look, at the same screen.
			draw(t, s, p, history+"\r\n\r\n"+movedBackDialog(a.id))
			againLooked(t, s)
			if now := s.Info().Attention; now.ID != att.ID {
				t.Fatalf("asked again: %+v after %+v", now, att)
			}
			asked := 0
			for _, e := range log.since(from) {
				if strings.HasPrefix(e, string(AttentionNeedsInput)+" ") {
					asked++
				}
			}
			if asked != 1 {
				t.Fatalf("asked %d times: %q", asked, log.since(from))
			}
			res, err := s.Submit(t.Context(), Submission{Text: "fix the bug", By: sub})
			if !errors.Is(err, ErrTrustQuestion) || res.Typed {
				t.Fatalf("a line at the question asked: %+v %v", res, err)
			}
			nothingIn(t, s, p)
			if err := s.AnswerInput(t.Context(), sub, att.ID, []byte(mb.choice)); err != nil {
				t.Fatal(err)
			}
			if got := written(t, p); got != mb.choice {
				t.Fatalf("written %q, want the choice %q", got, mb.choice)
			}
		})
	}
}
