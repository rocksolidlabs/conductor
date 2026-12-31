package agents

import (
	"slices"
	"testing"
)

// Each adapter that takes a model says which arguments choose one: every
// form its tool takes, and nothing else.
// Each adapter that takes an effort gives the agent's own argument for each
// of its levels, and says which arguments choose one.
func TestEffort(t *testing.T) {
	if got := idsWith(func(a Adapter) bool { return a.Effort != nil }); !slices.Equal(got, []string{"claude", "codex"}) {
		t.Fatalf("adapters that take an effort: %v", got)
	}
	for id, tc := range map[string]struct {
		high []string
		yes  [][]string
		no   [][]string
	}{
		"claude": {[]string{"--effort=high"}, [][]string{{"--effort", "low"}, {"--verbose", "--effort=low"}}, [][]string{{"--efforts"}, {"--model=opus"}, {}}},
		"codex": {[]string{"-c", "model_reasoning_effort=high"},
			[][]string{{"-c", "model_reasoning_effort=low"}, {"--config", ` model_reasoning_effort = "low"`}, {"--config=model_reasoning_effort=low"}, {"-cmodel_reasoning_effort=low"}, {"-c=model_reasoning_effort=low"}},
			[][]string{{"-c", "model=o3"}, {"-c", "model_reasoning_summary=none"}, {"--config", "model_reasoning_effort"}, {}}},
	} {
		a, _ := Get(id)
		if got := a.Effort.Args("high"); !slices.Equal(got, tc.high) || !a.Effort.Chosen(got) {
			t.Errorf("%s high: %q", id, got)
		}
		for want, lines := range map[bool][][]string{true: tc.yes, false: tc.no} {
			for _, line := range lines {
				if got := a.Effort.Chosen(line); got != want {
					t.Errorf("%s %q: %v, want %v", id, line, got, want)
				}
			}
		}
	}
}

func TestChoosesModel(t *testing.T) {
	for _, a := range All() {
		if (a.ModelArgs == nil) != (a.ChoosesModel == nil) {
			t.Errorf("%s: ModelArgs and ChoosesModel are set apart", a.ID)
		}
	}
	for id, cases := range map[string]map[bool][][]string{
		"claude": {
			true:  {{"--model", "opus"}, {"--verbose", "--model=opus"}},
			false: {{"-m", "opus"}, {"--models"}, {}},
		},
		"codex": {
			true: {{"--model", "o3"}, {"--model=o3"}, {"-m", "o3"}, {"-mo3"}, {"-c", "model=o3"}, {"-c", ` model = "o3"`},
				{"--config", "model=o3"}, {"--config=model=o3"}, {"-cmodel=o3"}, {"-c=model=o3"}},
			false: {{"-c", "model_reasoning_effort=high"}, {"-c", "mcp_servers.conductor.command=x"}, {"--sandbox", "read-only"}, {"--config", "model"}, {"--models"}, {}},
		},
	} {
		a, _ := Get(id)
		for want, lines := range cases {
			for _, line := range lines {
				if got := a.ChoosesModel(line); got != want {
					t.Errorf("%s %q: %v, want %v", id, line, got, want)
				}
			}
		}
	}
}
