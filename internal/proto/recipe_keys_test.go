package proto

import (
	"encoding/json"
	"strings"
	"testing"
)

// A recipe's question's keys: named on the wire only when set; Check
// passes space, once, and refuses any other key and space twice.
func TestARecipeQuestionNamesOnlySpace(t *testing.T) {
	q := RecipeQuestion{Prompt: `New\s*MCP\s*servers?\s*found\s*in`, InTerminal: true, Keys: []string{RecipeKeySpace}}
	if b, _ := json.Marshal(q); !strings.Contains(string(b), `"inTerminal":true,"keys":["space"]`) {
		t.Fatalf("the question %s", b)
	}
	if b, _ := json.Marshal(RecipeQuestion{Prompt: "p"}); strings.Contains(string(b), "keys") {
		t.Fatalf("a question naming no key: %s", b)
	}
	if err := (HostRecipe{Questions: []RecipeQuestion{q}}).Check(); err != nil {
		t.Fatal(err)
	}
	for name, keys := range map[string][]string{"tab": {"tab"}, "escape": {"escape"}, "space twice": {"space", "space"}, "empty": {""}} {
		bad := q
		bad.Keys = keys
		if err := (HostRecipe{Questions: []RecipeQuestion{bad}}).Check(); err == nil || !strings.Contains(err.Error(), "keys") {
			t.Errorf("%s: %v", name, err)
		}
	}
}
