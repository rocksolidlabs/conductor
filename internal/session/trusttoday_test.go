package session_test

import (
	"os"
	"slices"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/catalog"
	"github.com/rocksolidlabs/conductor/internal/session"
)

// Claude Code's question whether to trust what it was started in, as 2.1.358
// drew it in a PTY (testdata, every byte it wrote): in a folder, in a worktree
// or a subfolder of a repository, and in a repository that holds the home
// folder. Each is asked, with its own words and the two rows' keys, where it
// said only that the agent runs (#1376, #1495).
func TestClaudeCodesTrustQuestionsOfTodayAreAsked(t *testing.T) {
	claude, _ := catalog.Default().Get("claude")
	yes := func(label string) []session.Option {
		return []session.Option{{Label: label, Input: "\x1b[B\r"}, {Label: "No, exit", Input: "\r"}}
	}
	for where, opts := range map[string]session.Options{"server": serverOptions(t, claude), "hosted": hostedOptions(t, claude)} {
		for name, want := range map[string]session.Attention{
			"claude-trust":           {Message: "Trust this folder?", Options: yes("Yes, I trust this folder")},
			"claude-repository":      {Message: "Trust this repository?", Options: yes("Yes, I trust it")},
			"claude-repository-home": {Message: "Trust this repository and your home folder?", Options: yes("Yes, I trust it")},
		} {
			t.Run(where+", "+name, func(t *testing.T) {
				raw, err := os.ReadFile("testdata/" + name + ".raw")
				if err != nil {
					t.Fatal(err)
				}
				ts := session.NewTestSession(t, opts, 100, 30)
				att := toolServersAsked(t, ts, string(raw))
				if att.Message != want.Message || att.Kind != session.KindPrompt || !slices.Equal(att.Options, want.Options) {
					t.Fatalf("asked %q with %+v, want %q with %+v", att.Message, att.Options, want.Message, want.Options)
				}
			})
		}
	}
}
