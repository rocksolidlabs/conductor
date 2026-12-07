package catalog

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// A question's keys (Question.Keys): Claude Code's question about a
// folder's tool servers names Space, and no other question of any built-in
// entry names a key; an entry naming any key but space, or space twice, is
// refused when the catalog is read, never ignored; the field is left out
// when empty.
func TestAQuestionNamesOnlySpace(t *testing.T) {
	claude, _ := Default().Get("claude")
	named := 0
	for _, q := range claude.Questions {
		if len(q.Keys) == 0 {
			continue
		}
		named++
		if !q.InTerminal || !slices.Equal(q.Keys, []string{QuestionKeySpace}) {
			t.Fatalf("%q names %v", q.Prompt, q.Keys)
		}
		re, _ := CompilePattern(q.Prompt)
		if !re.MatchString("New MCP servers found in .mcp.json") {
			t.Fatalf("the question naming Space is %q", q.Prompt)
		}
	}
	if named != 1 {
		t.Fatalf("%d of Claude Code's questions name keys", named)
	}
	for _, a := range Default().List() {
		if a.ID == "claude" {
			continue
		}
		for _, q := range a.Questions {
			if len(q.Keys) != 0 {
				t.Fatalf("%s's question %q names %v", a.ID, q.Prompt, q.Keys)
			}
		}
	}
	ok := Agent{ID: "x", Name: "X", Command: []string{"x"}}
	for name, keys := range map[string][]string{"tab": {"tab"}, "escape": {"escape"}, "a letter": {"y"}, "Space spelled otherwise": {"Space"}, "space twice": {"space", "space"}, "empty": {""}} {
		a := ok
		a.Questions = []Question{{Prompt: "Ready\\?", InTerminal: true, Keys: keys}}
		if err := validate(a); err == nil || !strings.Contains(err.Error(), "keys") {
			t.Errorf("%s: %v", name, err)
		}
	}
	good := ok
	good.Questions = []Question{{Prompt: "Ready\\?", InTerminal: true, Keys: []string{"space"}}}
	if err := validate(good); err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(good.Questions[0]); string(b) != `{"prompt":"Ready\\?","inTerminal":true,"keys":["space"]}` {
		t.Fatalf("the question's JSON %s", b)
	}
	if b, _ := json.Marshal(Question{Prompt: "p"}); strings.Contains(string(b), "keys") {
		t.Fatalf("a question naming no key: %s", b)
	}
	var read Question
	if err := json.Unmarshal([]byte(`{"prompt":"p","keys":["space"]}`), &read); err != nil || !slices.Equal(read.Keys, []string{"space"}) {
		t.Fatalf("read %+v: %v", read, err)
	}
}
