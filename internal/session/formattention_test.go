package session

import (
	"strings"
	"sync/atomic"
	"testing"
)

// The attention of a startup question with forms follows its form, in
// every session: once a frame shows everything drawn and none of its forms,
// the question is withdrawn as an answer withdraws it, its heading left on
// the screen or not, and it is not asked again while no form of it is
// drawn; while a form of it is drawn it stays. This is what is shown: it
// exempts nothing.

// startupAsked says s shows a startup question.
func startupAsked(s *Local) bool {
	a := s.Info().Attention
	return a.State == AttentionNeedsInput && a.Source == SourceTrust
}

func TestTheAttentionOfAQuestionWithFormsFollowsItsForm(t *testing.T) {
	heading := strings.SplitN(toolsOneFrame, "\r\n", 3)
	prompt := rule80 + "\r\n❯ \r\n" + rule80 + "\r\n  ? for shortcuts"
	for name, after := range map[string]string{
		"the prompt under the question's heading": heading[0] + "\r\n" + heading[1] + "\r\n\r\n" + prompt,
		"the prompt alone":                        claudePromptRow(""),
	} {
		for _, opens := range []bool{false, true} {
			t.Run(name+map[bool]string{false: "", true: ", a session that opens in Chat"}[opens], func(t *testing.T) {
				s, p, sub := formsAsked(t, opens, toolsOneFrame)
				writeKeys(t, s, sub, "\x1b")
				draw(t, s, p, after)
				moveWaitFor(t, "the question withdrawn", func() bool { return !startupAsked(s) })
				// Drawn again, its heading in the output once more: not asked
				// again, not even for a moment.
				var asked atomic.Int32
				hook := func() { asked.Add(1) }
				s.afterAsked.Store(&hook)
				draw(t, s, p, after)
				quietWatchers(t, s)
				if startupAsked(s) || asked.Load() != 0 {
					t.Fatalf("asked again (%d times): %+v", asked.Load(), s.Info().Attention)
				}
			})
		}
	}
}

func TestTheAttentionStaysWhileTheFormIsDrawn(t *testing.T) {
	for _, opens := range []bool{false, true} {
		s, p, sub := formsAsked(t, opens, toolsSeveralFrame)
		att := s.Info().Attention
		writeKeys(t, s, sub, "\x1b[B")
		draw(t, s, p, toolsSeveralFrame)
		quietWatchers(t, s)
		if now := s.Info().Attention; now.ID != att.ID || !startupAsked(s) {
			t.Fatalf("opens %v: the attention %+v, was %+v", opens, now, att)
		}
	}
}
