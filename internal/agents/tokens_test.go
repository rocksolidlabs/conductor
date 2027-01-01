package agents

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// What a session used is read from the agent's own record of it: Claude Code's
// answers once each, its helpers' with them, and Codex's last total.
func TestReadTokens(t *testing.T) {
	dir := t.TempDir()
	env := func(name string) string {
		return map[string]string{"CLAUDE_CONFIG_DIR": filepath.Join(dir, "claude"), "CODEX_HOME": filepath.Join(dir, "codex")}[name]
	}
	write := func(name string, lines ...string) {
		t.Helper()
		name = filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(strings.Join(lines, "\n")), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	answer := func(id, usage string) string {
		return `{"type":"assistant","message":{"id":"` + id + `","content":[],"usage":{` + usage + `}}}`
	}
	write("claude/projects/-work/one.jsonl",
		`{"type":"user","message":{"content":"\"usage\" is only a word here"}}`,
		answer("a", `"input_tokens":1,"cache_creation_input_tokens":20,"cache_read_input_tokens":300,"output_tokens":5`),
		answer("a", `"input_tokens":1,"cache_creation_input_tokens":20,"cache_read_input_tokens":300,"output_tokens":5`),
		"not a line of JSON, \"usage\"",
		strings.Repeat("x", maxRecordLine+1),
		answer("b", `"input_tokens":2,"output_tokens":7`))
	write("claude/projects/-work/one/subagents/agent-1.jsonl", answer("c", `"input_tokens":1000,"output_tokens":10`))
	write("claude/projects/-work/another.jsonl", answer("d", `"input_tokens":5000,"output_tokens":5000`))
	total := func(in, out string) string {
		return `{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":` + in + `,"cached_input_tokens":9,"output_tokens":` + out + `}}}}`
	}
	write("codex/sessions/2026/12/31/rollout-2026-12-31T10-00-00-two.jsonl",
		total("100", "10"), `{"type":"event_msg","payload":{"type":"token_count","info":null}}`, total("250", "30"))
	for _, c := range []struct {
		agent, id string
		want      Tokens
		ok        bool
	}{
		{"claude", "one", Tokens{In: 1323, Out: 22}, true},
		{"codex", "two", Tokens{In: 250, Out: 30}, true},
		{"claude", "none", Tokens{}, false},
		{"codex", "", Tokens{}, false},
		{"gemini", "one", Tokens{}, false},
	} {
		if got, ok := ReadTokens(c.agent, env, c.id); got != c.want || ok != c.ok {
			t.Errorf("%s %q: %+v %v, not %+v %v", c.agent, c.id, got, ok, c.want, c.ok)
		}
	}
}
