package proto

import (
	"encoding/json"
	"strings"
	"testing"
)

// A recipe question's active forms are checked as the catalog checks them:
// a recipe that names a key a form cannot, a key twice, a third form, a
// foot missing or past its bound, or forms on a question asked at any time
// or with answers, is refused; a host that does not know the field reads
// the rest as before.
func TestARecipeQuestionsActiveForms(t *testing.T) {
	good := RecipeQuestion{Prompt: "MCP", InTerminal: true, ActiveForms: []RecipeForm{{Foot: "Esc to reject", Keys: []string{RecipeKeyEscape}}, {Foot: "Space to select", Keys: []string{RecipeKeySpace, RecipeKeyEscape}}}}
	if err := (HostRecipe{Questions: []RecipeQuestion{good}}).Check(); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(good)
	if err != nil || !strings.Contains(string(b), `"activeForms":[{"foot":"Esc to reject","keys":["escape"]},{"foot":"Space to select","keys":["space","escape"]}]`) {
		t.Fatalf("%s: %v", b, err)
	}
	var older struct {
		Prompt     string `json:"prompt"`
		InTerminal bool   `json:"inTerminal"`
	}
	if err := json.Unmarshal(b, &older); err != nil || older.Prompt != "MCP" || !older.InTerminal {
		t.Fatalf("an older host's read: %+v %v", older, err)
	}
	for name, q := range map[string]RecipeQuestion{
		"a key it does not know":   {Prompt: "p", ActiveForms: []RecipeForm{{Foot: "f", Keys: []string{"tab"}}}},
		"a key twice":              {Prompt: "p", ActiveForms: []RecipeForm{{Foot: "f", Keys: []string{RecipeKeyEscape, RecipeKeyEscape}}}},
		"no foot":                  {Prompt: "p", ActiveForms: []RecipeForm{{Keys: []string{RecipeKeySpace}}}},
		"a foot past its bound":    {Prompt: "p", ActiveForms: []RecipeForm{{Foot: strings.Repeat("f", MaxRecipePattern+1)}}},
		"a confirm past its bound": {Prompt: "p", ActiveForms: []RecipeForm{{Foot: "f", Confirm: strings.Repeat("c", MaxRecipePattern+1)}}},
		"three forms":              {Prompt: "p", ActiveForms: []RecipeForm{{Foot: "a"}, {Foot: "b"}, {Foot: "c"}}},
		"asked at any time":        {Prompt: "p", Anytime: true, ActiveForms: []RecipeForm{{Foot: "f"}}},
		"with answers":             {Prompt: "p", Answers: []RecipeAnswer{{Label: "Yes", Input: "\r"}}, ActiveForms: []RecipeForm{{Foot: "f"}}},
	} {
		if err := (HostRecipe{Questions: []RecipeQuestion{q}}).Check(); err == nil {
			t.Fatalf("%s: taken", name)
		}
	}
}
