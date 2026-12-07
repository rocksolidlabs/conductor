package catalog

import (
	"strings"
	"testing"
)

// A startup question's active forms (Question.ActiveForms): only on a
// startup question with no answers, at most two, each with a foot that is
// a pattern and keys only "space" and "escape", each once; anything else is
// refused when the catalog is read, never dropped.
func TestAQuestionsActiveFormsAreCheckedWhenRead(t *testing.T) {
	claude, _ := Default().Get("claude")
	if err := validate(claude); err != nil {
		t.Fatalf("the built-in Claude Code: %v", err)
	}
	foot := `(?m)^Esc to reject$`
	ok := Question{Prompt: "MCP", InTerminal: true, ActiveForms: []ActiveForm{{Foot: foot, Keys: []string{KeySpace, KeyEscape}}}}
	for name, q := range map[string]Question{
		"a key it does not know":          {Prompt: "MCP", ActiveForms: []ActiveForm{{Foot: foot, Keys: []string{"tab"}}}},
		"a key twice":                     {Prompt: "MCP", ActiveForms: []ActiveForm{{Foot: foot, Keys: []string{KeySpace, KeySpace}}}},
		"a key's case":                    {Prompt: "MCP", ActiveForms: []ActiveForm{{Foot: foot, Keys: []string{"Escape"}}}},
		"no foot":                         {Prompt: "MCP", ActiveForms: []ActiveForm{{Keys: []string{KeySpace}}}},
		"a foot that does not compile":    {Prompt: "MCP", ActiveForms: []ActiveForm{{Foot: "(", Keys: []string{KeySpace}}}},
		"a foot past its bound":           {Prompt: "MCP", ActiveForms: []ActiveForm{{Foot: strings.Repeat("a", 201)}}},
		"three forms":                     {Prompt: "MCP", ActiveForms: []ActiveForm{{Foot: foot}, {Foot: foot}, {Foot: foot}}},
		"a confirm that does not compile": {Prompt: "MCP", ActiveForms: []ActiveForm{{Foot: foot, Confirm: "("}}},
		"on a question asked at any time": {Prompt: "MCP", Anytime: true, ActiveForms: []ActiveForm{{Foot: foot}}},
		"on a question with answers":      {Prompt: "MCP", Answers: []Answer{{Label: "Yes", Input: "\r"}}, ActiveForms: []ActiveForm{{Foot: foot}}},
	} {
		a := claude
		a.Questions = []Question{ok, q}
		if err := validate(a); err == nil || !strings.Contains(err.Error(), "questions[1].activeForms") {
			t.Fatalf("%s: %v", name, err)
		}
	}
	a := claude
	a.Questions = []Question{ok}
	if err := validate(a); err != nil {
		t.Fatal(err)
	}
}

// Claude Code's question about a folder's tool servers has its two forms:
// each foot finds its own form's foot row, whatever one character stands
// between its words, and never the other's; Escape on both, Space on the
// form for several alone.
func TestTheToolServersQuestionsTwoForms(t *testing.T) {
	claude, _ := Default().Get("claude")
	var forms []ActiveForm
	for _, q := range claude.Questions {
		if q.InTerminal {
			forms = q.ActiveForms
		}
	}
	if len(forms) != 2 {
		t.Fatalf("the forms: %+v", forms)
	}
	one, several := forms[0], forms[1]
	if strings.Join(one.Keys, ",") != KeyEscape || strings.Join(several.Keys, ",") != KeySpace+","+KeyEscape {
		t.Fatalf("the keys: %v and %v", one.Keys, several.Keys)
	}
	oneRe, err := CompilePattern(one.Foot)
	if err != nil {
		t.Fatal(err)
	}
	severalRe, err := CompilePattern(several.Foot)
	if err != nil {
		t.Fatal(err)
	}
	for _, sep := range []string{"·", "•", "|"} {
		oneFoot := "    Continue without using this MCP server\n\n  Enter to confirm " + sep + " Esc to reject"
		severalFoot := "       Enable selected\n Space to select " + sep + " Esc to reject all"
		if !oneRe.MatchString(oneFoot) || oneRe.MatchString(severalFoot) {
			t.Fatalf("the one server's foot with %q", sep)
		}
		if !severalRe.MatchString(severalFoot) || severalRe.MatchString(oneFoot) {
			t.Fatalf("the several servers' foot with %q", sep)
		}
	}
	for _, row := range []string{"  Enter to confirm · Esc to reject all", "  Enter to confirm  Esc to reject", "Press Enter to confirm · Esc to reject"} {
		if oneRe.MatchString(row) || severalRe.MatchString(row) {
			t.Fatalf("%q read as a form's foot", row)
		}
	}
}

// The form for several names the row whose Enter confirms it, "Enable
// selected" highlighted; the form for one server names none.
func TestTheFormForSeveralNamesItsConfirmingRow(t *testing.T) {
	claude, _ := Default().Get("claude")
	for _, q := range claude.Questions {
		if !q.InTerminal {
			continue
		}
		if q.ActiveForms[0].Confirm != "" {
			t.Fatalf("the form for one server names %q", q.ActiveForms[0].Confirm)
		}
		re, err := CompilePattern(q.ActiveForms[1].Confirm)
		if err != nil {
			t.Fatal(err)
		}
		if !re.MatchString("    [✔] search\n  ❯    Enable selected\n Space to select · Esc to reject all") {
			t.Fatal("the highlighted row is not read")
		}
		for _, rows := range []string{"  ❯ [✔] search\n       Enable selected", "  ❯ [ ] Enable selected"} {
			if re.MatchString(rows) {
				t.Fatalf("%q read as the highlighted row", rows)
			}
		}
		return
	}
	t.Fatal("no question about a folder's tool servers")
}
