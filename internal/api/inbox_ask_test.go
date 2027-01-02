package api

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/crew"
	"github.com/rocksolidlabs/conductor/internal/crew/ledger"
)

// checkTwice launches a builder and a checker and has the check of the fix ask
// for changes too; the run is stopped at the test's end.
func checkTwice(t *testing.T, e *testEnv) string {
	t.Helper()
	c := managedCrew(e.root)
	c.Tasks[1] = crew.Task{ID: "check", Member: "writer", Kind: crew.TaskReview, Instructions: "Check it.", Needs: []string{"build"}}
	run, release, err := e.srv.runs.LaunchNamed(t.Context(), c, "CND-7 The button")
	release()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.do("POST", "/api/runs/"+run.ID+"/stop", adminToken, nil) })
	for n := 1; n <= 2; n++ {
		buildOnce(t, e, run.ID, n)
		e.result(t, runningAttempt(t, e, run.ID, "check", n), map[string]any{"verdict": "needs_changes", "findings": []map[string]any{{"severity": "major", "path": "built.txt", "line": 1, "message": "the button is gone"}}})
	}
	taskVia(t, e, run.ID, "check", "asking", func(task map[string]any) bool { return task["state"] == ledger.TaskFailed })
	return run.ID
}

// buildOnce commits a change in build's n-th attempt and submits it.
func buildOnce(t *testing.T, e *testEnv, run string, n int) {
	t.Helper()
	a := runningAttempt(t, e, run, "build", n)
	dir := a["worktree"].(string)
	if err := os.WriteFile(filepath.Join(dir, "built.txt"), fmt.Appendf(nil, "%d\n", n), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "add", "built.txt")
	gitIn(t, dir, "commit", "-q", "-m", "build")
	e.result(t, a, map[string]any{"summary": "built"})
}

func (e *testEnv) result(t *testing.T, attempt, body map[string]any) {
	t.Helper()
	sid := attempt["sessionId"].(string)
	if resp, out := e.do("POST", "/api/sessions/"+sid+"/task/result", e.agentToken(sid), body); resp.StatusCode != http.StatusCreated {
		t.Fatalf("result: %d %v", resp.StatusCode, out)
	}
}

// A check that asks for changes again after the fix is one item with one
// question and three answers, each a press; what it offers is what the routes
// take, and each answer takes it off the list.
func TestInboxAsksAfterTheSecondCheck(t *testing.T) {
	e := readyEnv(t, nil)
	e.gitRepo(t)
	run := checkTwice(t, e)
	ref := "task:" + run + "/check"
	page, _ := e.inboxList(t, "")
	if !listed(page, ref) || page.Total != 1 || page.Items[0].Question != "Once more, take it as it is, or stop?" {
		t.Fatalf("the list: %+v", page)
	}
	it := e.itemOf(t, ref)
	if it.Title != "The check still asks for changes in CND-7 The button" || it.Brief != "What is wrong after the fix:\nbuilt.txt:1: the button is gone" || it.Question != page.Items[0].Question {
		t.Fatalf("the item: %+v", it)
	}
	want := []string{"Once more", "Take it as it is", "Stop"}
	for i, a := range it.Actions {
		if i >= len(want) || a.Label != want[i] || a.Key != i+1 || a.Confirm {
			t.Fatalf("the answers: %+v", it.Actions)
		}
	}
	if len(it.Actions) != len(want) || actionOf(t, it, stopRun).Route != "POST /api/runs/"+run+"/stop" {
		t.Fatalf("the answers: %+v", it.Actions)
	}
	// Over a decision link no run is stopped, so its question does not offer it.
	if link := laneTakes(&it); !slices.Equal(actionNames(*link), []string{crew.TaskRetry, crew.TaskAccept}) || link.Question != "Once more, or take it as it is?" {
		t.Fatalf("over a link: %+v", link)
	}

	// Once more: off the list at once, the fix what resumed.
	if status, code := e.command(t, run, "check", crew.TaskRetry, "once-more", it.Revision); status != http.StatusOK {
		t.Fatalf("once more: %d %s", status, code)
	}
	runningAttempt(t, e, run, "build", 3)
	if page, _ := e.inboxList(t, ""); page.Total != 0 {
		t.Fatalf("listed while it is fixed: %+v", page)
	}
	if got := e.trackOf(t, ref, "once-more", "")[stepResumed]; got.State != stepDone || got.Words != "build's attempt 3 started" {
		t.Fatalf("what resumed: %+v", got)
	}
}

func TestInboxAnswersOfASecondCheck(t *testing.T) {
	e := readyEnv(t, nil)
	e.gitRepo(t)
	t.Run("taken as it is", func(t *testing.T) {
		run := checkTwice(t, e)
		it := e.itemOf(t, "task:"+run+"/check")
		if status, code := e.command(t, run, "check", crew.TaskAccept, "take", it.Revision); status != http.StatusOK {
			t.Fatalf("taking it: %d %s", status, code)
		}
		if page, _ := e.inboxList(t, ""); page.Total != 0 {
			t.Fatalf("still listed: %+v", page)
		}
		if r, _ := e.srv.runs.Get(run); r.Outcome != ledger.OutcomeSucceeded {
			t.Fatalf("the run taken as it is: %q", r.Outcome)
		}
	})
	t.Run("stopped", func(t *testing.T) {
		run := checkTwice(t, e)
		if resp, out := e.do("POST", "/api/runs/"+run+"/stop", adminToken, nil); resp.StatusCode != http.StatusOK {
			t.Fatalf("stopping it: %d %v", resp.StatusCode, out)
		}
		if page, _ := e.inboxList(t, ""); page.Total != 0 {
			t.Fatalf("still listed: %+v", page)
		}
		if it := e.itemOf(t, "task:"+run+"/check"); it.Question != "" || len(it.Actions) != 0 || strings.Contains(it.Now, "no longer held") {
			t.Fatalf("the item of a stopped run: %+v", it)
		}
	})
}
