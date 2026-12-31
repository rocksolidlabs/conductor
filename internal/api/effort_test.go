package api

import (
	"net/http"
	"slices"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/catalog"
)

// An effort is the agent's own argument, after the launch's own ones; it is
// refused, in words, for an agent without one, for a level that is not the
// agent's, and beside one typed: never dropped.
func TestALaunchsEffort(t *testing.T) {
	e := newBindEnv(t, nil)
	off := false
	list := append(e.srv.Catalog().List(), catalog.Agent{ID: "claude-bare", Name: "Bare", Adapter: "claude", Command: []string{"/bin/cat"}, Probe: &off})
	cat, err := catalog.Load(catalog.File{DisableDefaults: true, Agents: list})
	if err != nil {
		t.Fatal(err)
	}
	e.setCatalog(cat)
	for agent, want := range map[string][]string{"claude-p": {"--fast", "--effort=high"}, "codex-p": {"--fast", "-c", "model_reasoning_effort=high"}} {
		sid := e.launch(t, agent, map[string]any{"effort": "high", "args": []string{"--fast"}})
		e.probe(t, sid)
		l, _ := e.srv.lookupLocal(sid)
		if got := l.Launched().Args; !slices.Equal(got, want) {
			t.Errorf("%s's own arguments: %q, want %q", agent, got, want)
		}
		if cmd := l.Info().Command; !slices.Contains(cmd, want[len(want)-1]) {
			t.Errorf("%s started as %q", agent, cmd)
		}
		// A resume carries it.
		next := e.resume(t, sid)
		e.probe(t, next)
		if r, _ := e.srv.lookupLocal(next); !slices.Contains(r.Info().Command, want[len(want)-1]) {
			t.Errorf("%s resumed as %q", agent, r.Info().Command)
		}
		if got := e.catalogAgent(agent)["efforts"]; len(got.([]any)) == 0 {
			t.Errorf("%s lists no efforts", agent)
		}
	}
	many := slices.Repeat([]string{"--fast"}, maxLaunchArgs)
	for name, body := range map[string]map[string]any{
		"an agent with none":            {"agentId": "sh", "effort": "high"},
		"one that takes no arguments":   {"agentId": "claude-bare", "effort": "high"},
		"a level that is not its own":   {"agentId": "claude-p", "effort": "enormous"},
		"one typed, Claude Code's":      {"agentId": "claude-p", "effort": "high", "args": []string{"--effort", "low"}},
		"one typed, Codex's":            {"agentId": "codex-p", "effort": "high", "args": []string{"-c", "model_reasoning_effort=low"}},
		"past the arguments' own bound": {"agentId": "claude-p", "effort": "high", "args": many},
	} {
		if resp, out := e.do("POST", "/api/sessions", adminToken, body); resp.StatusCode != http.StatusBadRequest || errorCode(out) != "invalid_request" {
			t.Errorf("%s: %d %v", name, resp.StatusCode, out)
		}
	}
	for _, id := range []string{"sh", "claude-bare"} {
		if a := e.catalogAgent(id); a != nil && a["efforts"] != nil {
			t.Errorf("%s lists efforts: %v", id, a["efforts"])
		}
	}
}
