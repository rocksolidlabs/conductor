package brakeman

import (
	"fmt"
	"strings"
	"testing"
)

// The plan of a ticket's Start (#1333): a plan request, and the one
// draft_plan/1 of the ready-made crew its brief holds.

func planItem(t *testing.T) Item {
	t.Helper()
	return Item{Kind: ItemDraftPlan, DraftPlan: &DraftPlan{
		Ticket:     ref(t, "ticket:CND-12"),
		Acceptance: "- A cached page is served in the reader's own locale.",
		LeftOut:    "The file format of the cache.",
		Approach:   "Key by locale in cache/key.go; a test beside it.",
		Questions:  []string{"Is a page with no locale cached at all?"},
		Setup:      []DraftCommand{{ID: "deps", Argv: []string{"npm", "ci"}}},
		Checks:     []DraftCommand{{ID: "test", Argv: []string{"go", "test", "./cache/..."}}},
	}}
}

// The stand-in is a plan request's alone, a catalog agent's id, and an op
// id asked again after Brakeman was turned on or off is the same request.
func TestAPlanRequestMayNameItsStandIn(t *testing.T) {
	ticket := ref(t, "ticket:CND-1")
	for _, c := range []struct {
		r     Request
		field string
	}{
		{Request{OpID: "op-1", Kind: KindPlan, Subjects: []Ref{ticket}, Planner: "codex"}, ""},
		{Request{OpID: "op-1", Kind: KindExplain, Subjects: []Ref{ticket}, Planner: "codex"}, "planner"},
		{Request{OpID: "op-1", Kind: KindPlan, Subjects: []Ref{ticket}, Planner: "no agent"}, "planner"},
		{Request{OpID: "op-1", Kind: KindPlan, Subjects: []Ref{ticket}, Builder: "codex", Checker: "claude"}, ""},
		{Request{OpID: "op-1", Kind: KindExplain, Subjects: []Ref{ticket}, Builder: "codex"}, "builder"},
		{Request{OpID: "op-1", Kind: KindPlan, Subjects: []Ref{ticket}, Checker: "no agent"}, "checker"},
	} {
		err := c.r.checkAsked()
		if c.field == "" && err != nil {
			t.Errorf("%+v: %v", c.r, err)
		} else if c.field != "" {
			wantInvalid(t, err, c.field)
		}
	}
	f := newFixture(t)
	first, _, err := f.s.Create(Request{OpID: "op-1", Kind: KindPlan, Subjects: []Ref{ticket}, Planner: "codex"})
	if err != nil || first.Planner != "codex" {
		t.Fatalf("%+v %v", first, err)
	}
	again, created, err := f.s.Create(Request{OpID: "op-1", Kind: KindPlan, Subjects: []Ref{ticket}})
	if err != nil || created || again.ID != first.ID || again.Planner != "codex" {
		t.Fatalf("asked again: %+v %v %v", again, created, err)
	}
}

func TestAPlanBriefHoldsOnePlanOfItsTicket(t *testing.T) {
	ticket := ref(t, "ticket:CND-12")
	made := func(change func(b *Brief)) Brief {
		b := goodBrief(t)
		b.Items = append(b.Items, planItem(t))
		if change != nil {
			change(&b)
		}
		return b
	}
	b := made(nil)
	if err := check(b); err != nil {
		t.Fatal(err)
	}
	if err := CheckPlanBrief(b, ticket); err != nil {
		t.Fatal(err)
	}
	// The pieces of a very big ticket stand beside its plan: two or more.
	part := func(project, acceptance string) Item {
		return Item{Kind: ItemDraftTicket, DraftTicket: &DraftTicket{Project: project, Title: "One piece", Acceptance: acceptance}}
	}
	parts := func(items ...Item) func(b *Brief) {
		return func(b *Brief) { b.Items = append(b.Items, items...) }
	}
	if err := CheckPlanBrief(made(parts(part("CND", "- It holds."), part("CND", "- So does it."))), ticket); err != nil {
		t.Errorf("a split: %v", err)
	}
	for name, c := range map[string]struct {
		change func(b *Brief)
		field  string
	}{
		"one piece":             {parts(part("CND", "- It holds.")), "items"},
		"another project's":     {parts(part("CND", "- It holds."), part("OTH", "- So does it.")), "items[3].project"},
		"a piece with no lines": {parts(part("CND", ""), part("CND", "- It holds.")), "items[2].acceptance"},
		"no plan":               {func(b *Brief) { b.Items = b.Items[:1] }, "items"},
		"two":                   {func(b *Brief) { b.Items = append(b.Items, planItem(t)) }, "items[2]"},
		"another ticket's":      {func(b *Brief) { b.Items[1].DraftPlan.Ticket = ref(t, "ticket:CND-13") }, "items[1].ticket"},
		"of a saved crew":       {func(b *Brief) { b.Items[1].DraftPlan.Crew = "locale-fix" }, "items[1]"},
		"a base":                {func(b *Brief) { b.Items[1].DraftPlan.Base = "main" }, "items[1]"},
		"no approach":           {func(b *Brief) { b.Items[1].DraftPlan.Approach = "" }, "items[1].approach"},
		"a decision":            {func(b *Brief) { b.Items = append(b.Items, decision(t)) }, "items[2].kind"},
	} {
		if err := CheckPlanBrief(made(c.change), ticket); err == nil {
			t.Errorf("%s: taken", name)
		} else {
			wantInvalid(t, err, c.field)
		}
	}
	// Any other request's draft plan is a saved crew's.
	wantInvalid(t, CheckAnswers(b, KindProposeCrew), "items[1].crew")
	wantInvalid(t, CheckAnswers(made(func(b *Brief) { b.Items[1].DraftPlan.Crew = "locale-fix" }), KindAsk), "items[1]")
	wantInvalid(t, CheckAnswers(made(func(b *Brief) {
		b.Items[1].DraftPlan = &DraftPlan{Ticket: b.Items[1].DraftPlan.Ticket, Crew: "locale-fix", CI: []string{"the load test"}}
	}), KindAsk), "items[1]")
	if err := CheckAnswers(b, KindPlan); err != nil {
		t.Error(err)
	}
	if !strings.Contains(strings.Join(Words(), "\n"), "A plan request's brief holds exactly one draft_plan/1") {
		t.Error("the words do not say the plan's rule")
	}
}

// The builds and the checks are the work's checks, as many as it may have.
func TestAPlansBuildsAreAmongItsChecks(t *testing.T) {
	commands := func(id string, n int) (out []DraftCommand) {
		for i := range n {
			out = append(out, DraftCommand{ID: fmt.Sprint(id, i), Argv: []string{"true"}})
		}
		return out
	}
	with := func(builds, checks int) Brief {
		b, p := goodBrief(t), planItem(t)
		p.DraftPlan.Builds, p.DraftPlan.Checks = commands("build-", builds), commands("check-", checks)
		b.Items = append(b.Items, p)
		return b
	}
	if err := check(with(3, MaxDraftCommands-3)); err != nil {
		t.Error(err)
	}
	wantInvalid(t, check(with(3, MaxDraftCommands-2)), "items[1].checks")
	broken := with(1, 1)
	broken.Items[1].DraftPlan.Builds[0].Argv = []string{"make\nall"}
	wantInvalid(t, check(broken), "items[1].builds[0].argv[0]")
}

// A command is an argv of printable words, never a line with a newline in
// it, and bounded in all.
func TestAPlansCommandsAreArgvs(t *testing.T) {
	long := make([]string, 9)
	for i := range long {
		long[i] = strings.Repeat("a", MaxDraftArg)
	}
	for name, c := range map[string]struct {
		argv  []string
		field string
	}{
		"a newline": {[]string{"sh", "x\ny"}, "items[1].checks[0].argv[1]"},
		"an escape": {[]string{"\x1b[2J"}, "items[1].checks[0].argv[0]"},
		"none":      {nil, "items[1].checks[0].argv"},
		"too long":  {long, "items[1].checks[0].argv"},
		// No shell reads a command, so what one joins is refused before a person sees it.
		"two":                     {[]string{"npm", "ci", "&&", "npm", "test"}, "items[1].checks[0].argv"},
		"two in a folder":         {[]string{"cd", "web", "&&", "npm", "ci", "&&", "npm", "test"}, "items[1].checks[0].argv"},
		"its output led away":     {[]string{"npm", "test", ">", "out.log"}, "items[1].checks[0].argv"},
		"a folder and no command": {[]string{"cd", "web", "&&"}, "items[1].checks[0].argv"},
		"one after another":       {[]string{"composer", "install", ";", "vendor/bin/phpunit"}, "items[1].checks[0].argv"},
		"two written together":    {[]string{"python3", "-c", "import json", "&&pytest"}, "items[1].checks[0].argv"},
	} {
		b := goodBrief(t)
		p := planItem(t)
		p.DraftPlan.Checks[0].Argv = c.argv
		b.Items = append(b.Items, p)
		if err := check(b); err == nil {
			t.Errorf("%s: taken", name)
		} else {
			wantInvalid(t, err, c.field)
		}
	}
	for _, argv := range [][]string{{"find", ".", "-name", "*.php", "-exec", "php", "-l", "{}", ";"}, {"sh", "-c", "mvn verify | tee out.log"}} {
		b, p := goodBrief(t), planItem(t)
		p.DraftPlan.Checks[0].Argv = argv
		b.Items = append(b.Items, p)
		if err := check(b); err != nil {
			t.Errorf("%q: %v", argv, err)
		}
	}
}

// A command in a folder of the project is one, and what is left to the CI is a line each.
func TestAPlanSaysWhatIsLeftToTheCI(t *testing.T) {
	with := func(ci ...string) Brief {
		b, p := goodBrief(t), planItem(t)
		p.DraftPlan.Checks[0].Argv = []string{"cd", "web", "&&", "npm", "test"}
		p.DraftPlan.CI = ci
		b.Items = append(b.Items, p)
		return b
	}
	b := with("the browser tests,\non three systems")
	if err := check(b); err != nil {
		t.Fatal(err)
	}
	if got := b.Items[1].DraftPlan.CI[0]; got != "the browser tests, on three systems" {
		t.Errorf("a line of it: %q", got)
	}
	wantInvalid(t, check(with(" ")), "items[1].ci[0]")
	wantInvalid(t, check(with(strings.Repeat("a", MaxDraftCILine+1))), "items[1].ci[0]")
	wantInvalid(t, check(with(strings.Split(strings.Repeat("a", MaxDraftCI+1), "")...)), "items[1].ci")
}
