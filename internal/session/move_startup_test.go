package session

import (
	"errors"
	"regexp"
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

// movedBack is shapedMovable's session moved to its chat and back, with
// the startup question mb watched for, and the terminal started again.
func movedBack(t *testing.T, a shapedAgent, mb movedBackQuestion) (*Local, *fakeProc, *Subscription) {
	t.Helper()
	s, _, sub := shapedMovable(t, a, Options{Questions: []StartupQuestion{mb.q}})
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
			s, p, sub := movedBack(t, a, mb)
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
			s, p, sub := movedBack(t, a, movedBackQuestions()[a.id])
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
