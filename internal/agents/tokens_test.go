package agents

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// What a session used in a time is read from the agent's own record of it:
// Claude Code's answers once each, its helpers' with them, and what Codex's total
// grew by, also when it began anew.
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
	answer := func(minute, id, usage string) string {
		return `{"type":"assistant","timestamp":"2026-12-31T10:` + minute + `:00.5Z","message":{"id":"` + id + `","content":[],"usage":{` + usage + `}}}`
	}
	write("claude/projects/-work/one.jsonl",
		`{"type":"user","message":{"content":"\"usage\" is only a word here"}}`,
		answer("00", "a", `"input_tokens":1,"cache_creation_input_tokens":20,"cache_read_input_tokens":300,"output_tokens":5`),
		answer("00", "a", `"input_tokens":1,"cache_creation_input_tokens":20,"cache_read_input_tokens":300,"output_tokens":5`),
		"not a line of JSON, \"usage\"",
		strings.Repeat("x", maxRecordLine+1),
		answer("05", "b", `"input_tokens":2,"output_tokens":7`))
	write("claude/projects/-work/one/subagents/agent-1.jsonl", answer("00", "c", `"input_tokens":1000,"output_tokens":10`))
	write("claude/projects/-work/another.jsonl", answer("05", "d", `"input_tokens":5000,"output_tokens":5000`))
	total := func(minute, in, out string) string {
		return `{"type":"event_msg","timestamp":"2026-12-31T10:` + minute + `:00.5Z","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":` + in + `,"cached_input_tokens":9,"output_tokens":` + out + `}}}}`
	}
	write("codex/sessions/2026/12/31/rollout-2026-12-31T10-00-00-two.jsonl",
		total("00", "100", "10"), `{"type":"event_msg","payload":{"type":"token_count","info":null}}`, total("05", "250", "30"), total("05", "250", "30"), total("06", "40", "4"), total("07", "60", "6"))
	began, later, over := time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC), time.Date(2026, 12, 31, 10, 3, 0, 0, time.UTC), time.Date(2026, 12, 31, 11, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		agent, id    string
		since, until time.Time
		want         Tokens
		ok           bool
	}{
		{"claude", "one", began, over, Tokens{In: 1323, Out: 22}, true},
		{"claude", "one", later, over, Tokens{In: 2, Out: 7}, true},
		{"claude", "one", began, later, Tokens{In: 1321, Out: 15}, true},
		{"codex", "two", began, over, Tokens{In: 310, Out: 36}, true},
		{"codex", "two", later, over, Tokens{In: 210, Out: 26}, true},
		{"codex", "two", began, later, Tokens{In: 100, Out: 10}, true},
		{"claude", "none", began, over, Tokens{}, false},
		{"codex", "", began, over, Tokens{}, false},
		{"gemini", "one", began, over, Tokens{}, false},
	} {
		if got, ok := ReadTokens(c.agent, env, c.id, c.since, c.until); got != c.want || ok != c.ok {
			t.Errorf("%s %q from %v to %v: %+v %v, not %+v %v", c.agent, c.id, c.since, c.until, got, ok, c.want, c.ok)
		}
	}
}
