package agents

import (
	"testing"

	"github.com/rocksolidlabs/conductor/internal/catalog"
)

// The catalog's active forms reach the session's startup question: Claude
// Code's question about a folder's tool servers has its two forms, each
// foot compiled, Escape on both and Space on the form for several alone.
func TestTheActiveFormsReachTheSession(t *testing.T) {
	claude, _ := catalog.Default().Get("claude")
	r := Recipe(claude)
	if err := r.Check(); err != nil {
		t.Fatal(err)
	}
	w, err := CompileRecipe(r)
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, q := range w.Questions {
		if len(q.ActiveForms) == 0 {
			continue
		}
		found++
		one, several := q.ActiveForms[0], q.ActiveForms[1]
		if len(q.ActiveForms) != 2 || !one.Escape || one.Space || !several.Escape || !several.Space || one.Confirm != nil || several.Confirm == nil || !several.Confirm.MatchString("  ❯    Enable selected") {
			t.Fatalf("the forms %+v", q.ActiveForms)
		}
		if !one.Foot.MatchString("  Enter to confirm · Esc to reject") || !several.Foot.MatchString(" Space to select · Esc to reject all") {
			t.Fatalf("the feet %v and %v", one.Foot, several.Foot)
		}
	}
	if found != 1 {
		t.Fatalf("%d questions with forms", found)
	}
}
