package crew

import (
	"testing"

	"github.com/rocksolidlabs/conductor/internal/session"
)

// Space where the question offers it: at Claude Code's question about a
// folder's tool servers (one server, several), Space, Space and Enter are
// the exemption's, no write, and the prompt then drawn, the opening moves
// to a fresh chat.
func TestSpaceAnswersTheToolServersQuestion(t *testing.T) {
	for name, screen := range map[string]string{"one server": toolsScreen, "several servers": toolsSeveral} {
		t.Run(name, func(t *testing.T) {
			l, p, sub := openSessionWith(t, claudeWatch(t))
			o := openIn(t, l, nil, nil)
			drawnAs(t, l, p, screen[len("\x1b[2J\x1b[H"):], isQuestion)
			o.look(t)
			for i, key := range []string{" ", " ", "\r"} {
				typedWait(t, l, sub, key, func() bool { return l.Exempted() == uint64(i+1) || l.Written() })
			}
			if l.Written() || l.Exempted() != 3 {
				t.Fatalf("written %v, exempted %d", l.Written(), l.Exempted())
			}
			drawnAs(t, l, p, claudePrompt, isPrompt)
			for o.look(t) {
			}
			o.over(t)
			if l.Way() != session.WayProtocol || o.notes.Load() != 0 {
				t.Fatalf("way %s, notes %d", l.Way(), o.notes.Load())
			}
		})
	}
}

// Space is a write everywhere else: on the trust question, on another
// startup question that does not offer it, at the prompt, and after a
// report's prefix left unresolved, even at the question that offers it.
func TestSpaceIsAWriteElsewhere(t *testing.T) {
	cases := map[string]struct {
		screen string
		want   func(session.Reading) bool
		before string
	}{
		"the trust question":         {screen: claudeTrustScreen[len("\x1b[2J\x1b[H"):], want: isQuestion},
		"another startup question":   {screen: " Choose the text style that looks best with your terminal\r\n\r\n ❯ 1. Dark mode\r\n   2. Light mode", want: isQuestion},
		"the prompt":                 {screen: claudePrompt, want: isPrompt},
		"after an unresolved prefix": {screen: toolsSeveral[len("\x1b[2J\x1b[H"):], want: isQuestion, before: "\x1b"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			l, p, sub := openSessionWith(t, claudeWatch(t))
			drawnAs(t, l, p, c.screen, c.want)
			if c.before != "" {
				typedWait(t, l, sub, c.before, func() bool { return unresolvedNow(l) })
			}
			typedWait(t, l, sub, " ", l.Written)
			if l.Exempted() != 0 {
				t.Fatalf("exempted %d", l.Exempted())
			}
		})
	}
}
