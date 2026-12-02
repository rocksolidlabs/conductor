package api

import (
	"context"
	"net/http"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/agents"
	"github.com/rocksolidlabs/conductor/internal/session"
)

// codexOldTitle is the window title a Codex launch asks for where its
// version is not known to be one its chat was qualified on.
const codexOldTitle = `tui.terminal_title=["activity","run-state"]`

// A Codex launch asks the program to name the shown thread in its title
// only where its version is known at the launch to be one the chat was
// qualified on, and the decision is the terminal's for its life: a
// terminal launched while the version was not known keeps its title
// without the id, and a move to Chat once a later probe knows the version
// is refused in the gate's words, nothing stopped.
func TestACodexLaunchAsksForTheThreadsTitleOnlyWhereItsVersionIsKnown(t *testing.T) {
	t.Run("known", func(t *testing.T) {
		c, _ := newCodexChatEnv(t, nil, nil)
		l := c.launchCodex(t)
		if cmd := l.Info().Command; !slices.Contains(cmd, codexThreadTitle) || slices.Contains(cmd, codexOldTitle) {
			t.Fatalf("argv %q", cmd)
		}
		if own := c.chatLaunchOf(t, l).termOwn; !slices.Contains(own, codexThreadTitle) {
			t.Fatalf("the terminal a move back starts is not asked for it: %q", own)
		}
	})
	t.Run("not known at the launch", func(t *testing.T) {
		c, _ := newCodexChatEnv(t, nil, nil)
		var known atomic.Bool
		c.srv.probes.mu.Lock()
		run := c.srv.probes.run
		c.srv.probes.run = func(ctx context.Context, r *agents.ProbeProcess, command []string, p agents.Probe, env map[string]string) agents.ProbeResult {
			if !known.Load() {
				return agents.ProbeResult{Ran: true, Output: "a version this probe does not read"}
			}
			return run(ctx, r, command, p, env)
		}
		c.srv.probes.mu.Unlock()
		id := c.createSession("codex")
		l := c.local(id)
		l.ReportAgentSession(codexThread, session.PolicyLatest, true)
		if cmd := l.Info().Command; slices.Contains(cmd, codexThreadTitle) || !slices.Contains(cmd, codexOldTitle) {
			t.Fatalf("argv %q", cmd)
		}
		// The version known now: the probe's answer forgotten and asked again.
		known.Store(true)
		c.srv.probes.mu.Lock()
		clear(c.srv.probes.entries)
		c.srv.probes.mu.Unlock()
		c.turnEnded(t, id)
		code, out := c.move(t, id, session.WayProtocol)
		if code != http.StatusConflict {
			t.Fatalf("to Chat: %d %v", code, out)
		}
		if e, _ := out["error"].(map[string]any); e["message"] != session.CannotTellWords {
			t.Fatalf("refused with %v, want %q", out, session.CannotTellWords)
		}
		if l.Way() != session.WayTerminal || len(c.pipeSpecs()) != 0 {
			t.Fatalf("way %q, %d chats started", l.Way(), len(c.pipeSpecs()))
		}
		if v := c.srv.versionNow(context.Background(), c.chatLaunchOf(t, l).agent); v == "" {
			t.Fatal("the version is still not known: the refusal is not the gate's")
		}
	})
}
