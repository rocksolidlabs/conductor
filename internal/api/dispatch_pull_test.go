//go:build unix

package api

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/crew"
	"github.com/rocksolidlabs/conductor/internal/crew/ledger"
	"github.com/rocksolidlabs/conductor/internal/dispatch"
)

// A ticket's pull request (#1333), with a bare repository as GitHub (the
// remote's address is github.com's, and the ssh git starts is a script that
// serves the bare one) and a stub gh on the PATH: no network.

type pullTest struct {
	*planTest
	bare, gh string // the remote, and the stub gh's folder
	change   string // the approved commit
	ticket   string // the ticket a run is linked to, CND-1 when empty
}

const pullPath = "/api/dispatch/tickets/CND-1/pull-request"

func script(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+text), 0o755); err != nil {
		t.Fatal(err)
	}
}

func (p *pullTest) git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=T", "-c", "user.email=t@example.com"}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// newPullTest is CND-1 with a crew that finished: its approved change one
// commit past main, which the remote has.
func newPullTest(t *testing.T) *pullTest {
	t.Helper()
	p := &pullTest{planTest: newPlanTest(t, nil)}
	bin := t.TempDir()
	p.bare, p.gh = filepath.Join(t.TempDir(), "app.git"), t.TempDir()
	p.git(t, p.repo, "branch", "-M", "main")
	p.git(t, p.repo, "init", "-q", "--bare", "-b", "main", p.bare)
	p.git(t, p.repo, "push", "-q", p.bare, "main")
	p.git(t, p.repo, "remote", "add", "origin", "git@github.com:acme/app.git")
	p.git(t, p.repo, "update-ref", "refs/remotes/origin/main", "main")
	p.git(t, p.repo, "checkout", "-q", "-b", "crew/work")
	p.git(t, p.repo, "commit", "-q", "--allow-empty", "-m", "The change")
	p.change = p.git(t, p.repo, "rev-parse", "HEAD")
	p.git(t, p.repo, "checkout", "-q", "main")
	script(t, filepath.Join(bin, "e2e-ssh"), `for last; do :; done
case "$last" in
git-upload-pack*) exec git upload-pack '`+p.bare+`' ;;
git-receive-pack*) echo push >> '`+p.gh+`/pushes'; exec git receive-pack '`+p.bare+`' ;;
esac
exit 1
`)
	script(t, filepath.Join(bin, "gh"), `cd '`+p.gh+`' || exit 1
printf '%s\n' "$*" >> args
if [ -f signedout ]; then echo 'To get started with GitHub CLI, please run:  gh auth login' >&2; exit 4; fi
case "$1" in
pr) cat "pulls-$6" 2>/dev/null || echo '[]' ;;
api)
  cat > stdin
  if [ -f refuse ]; then cat refuse >&2; exit 1; fi
  echo made >> made
  head=$(sed 's/.*"head":"\([^"]*\)".*/\1/' stdin)
  oid=$(git --git-dir='`+p.bare+`' rev-parse "refs/heads/$head")
  n=$(wc -l < made | tr -d ' ')
  echo '[{"url":"https://github.com/acme/app/pull/'$n'","state":"OPEN","headRefOid":"'$oid'","isCrossRepository":false,"commits":[{"oid":"'$oid'"}]}]' > "pulls-$head"
  if [ -f lost ]; then rm lost; mv "pulls-$head" held; echo 'gh: Bad Gateway (HTTP 502)' >&2; exit 1; fi
  echo '{"html_url":"https://github.com/acme/app/pull/'$n'"}' ;;
esac
`)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GIT_SSH_COMMAND", filepath.Join(bin, "e2e-ssh"))
	t.Setenv("GIT_SSH_VARIANT", "ssh")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	p.finished(t, "ready-0000abcd", p.change, crew.VerdictApproved, ledger.OutcomeSucceeded)
	return p
}

// finished puts in the ledger a crew's run that ended with the commit and
// the verdict, linked to CND-1.
func (p *pullTest) finished(t *testing.T, run, commit, verdict, outcome string) {
	t.Helper()
	p.ended(t, run, outcome, workTask("build", commit), reviewTask("check", "build", commit, verdict))
}

// endedTask is a task of a crew that ended: its result's attempt, and the
// checks' exit on that commit.
type endedTask struct {
	task    crew.Task
	result  crew.Result
	start   string
	attempt int
	state   string // the attempt's
	exit    int
	from    string // the result a continuation took over, "<run>/<task>/<n>"
}

func workTask(id, commit string, needs ...string) endedTask {
	return endedTask{task: crew.Task{ID: id, Member: "builder", Kind: crew.TaskWork, Needs: needs}, result: crew.Result{Commit: commit}, attempt: 1, state: ledger.AttemptSucceeded}
}

func reviewTask(id, of, commit, verdict string) endedTask {
	return endedTask{task: crew.Task{ID: id, Member: "checker", Kind: crew.TaskReview, Needs: []string{of}}, start: commit, attempt: 1, state: ledger.AttemptSucceeded,
		result: crew.Result{Verdict: verdict, DoneLines: []crew.LineAnswer{
			{N: 1, Met: true, How: "ran it\n twice", Text: "It does not loop."}, {N: 2, Met: true, How: "read it, " + id, Text: "It is short."}}}}
}

// ended puts in the ledger a crew's run that ended with these tasks, in
// the order the crew names them, linked to the ticket.
func (p *pullTest) ended(t *testing.T, run, outcome string, tasks ...endedTask) {
	t.Helper()
	c := crew.Crew{ID: strings.Split(run, "-")[0], Name: readyName, Cwd: p.repo, Where: crew.WhereServer,
		Members: []crew.Member{{Name: "builder", AgentID: "cat"}, {Name: "checker", AgentID: "cat"}}}
	for _, e := range tasks {
		c.Tasks = append(c.Tasks, e.task)
	}
	raw, _ := json.Marshal(c)
	at := time.Now().UTC()
	if _, err := p.srv.ledger.Transition(t.Context(), run, func(tx *ledger.Tx) error {
		if err := tx.CreateRun(ledger.RunRow{ID: run, CrewID: c.ID, Crew: string(raw), Base: p.head, State: ledger.RunFinished, Outcome: outcome, CreatedAt: tx.Now()}); err != nil {
			return err
		}
		for _, e := range tasks {
			result, _ := json.Marshal(e.result)
			if err := tx.PutTask(ledger.TaskRow{ID: e.task.ID, Member: e.task.Member, Kind: e.task.Kind, State: ledger.TaskSucceeded, Attempts: e.attempt,
				ResultAttempt: e.attempt, ResultCommit: e.result.Commit, Verdict: e.result.Verdict, ImportedFrom: e.from}); err != nil {
				return err
			}
			if e.from != "" {
				continue
			}
			if err := tx.PutAttempt(ledger.AttemptRow{TaskID: e.task.ID, N: e.attempt, Member: e.task.Member, StartCommit: cmp.Or(e.start, p.head), ResultCommit: e.result.Commit,
				Result: string(result), State: e.state, Where: ledger.WhereNative}); err != nil {
				return err
			}
			if e.task.Kind == crew.TaskReview {
				continue
			}
			if err := tx.PutCheck(ledger.CheckRow{TaskID: e.task.ID, N: e.attempt, ID: "test", K: 1, Subject: e.result.Commit, State: ledger.CheckFinished, Exit: e.exit, Stable: true,
				Where: ledger.WhereNative, StartedAt: at, FinishedAt: at}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	saveRecord(t, p.srv, crew.Run{ID: run, CrewID: c.ID, Name: c.Name, Cwd: p.repo, StartedAt: at, State: crew.RunStopped})
	linkRun(t, p.testEnv, cmp.Or(p.ticket, "CND-1"), run, http.StatusCreated, "")
}

func (p *pullTest) offer(t *testing.T) map[string]any {
	t.Helper()
	o, _ := p.expect(t, "GET", pullPath, nil, http.StatusOK, "")["pullRequest"].(map[string]any)
	return o
}

// press opens the pull request as the page offered it, with fields over it.
func (p *pullTest) press(t *testing.T, fields map[string]any, status int) map[string]any {
	t.Helper()
	body := map[string]any{"candidate": "ready-0000abcd/build/1@" + p.change, "repository": "acme/app", "title": "A title", "text": "A text"}
	maps.Copy(body, fields)
	code := ""
	if status == http.StatusConflict {
		code = pullRefused
	}
	return p.expect(t, "POST", pullPath, body, status, code)
}

func (p *pullTest) refused(t *testing.T, words string) string {
	t.Helper()
	said := p.press(t, nil, http.StatusConflict)["error"].(map[string]any)["message"].(string)
	if !strings.Contains(said, words) {
		t.Fatalf("refused with %q, want %q", said, words)
	}
	return said
}

// heads is the remote's branches and tags, each with its commit.
func (p *pullTest) heads(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	for l := range strings.Lines(p.git(t, p.bare, "for-each-ref", "--format=%(refname) %(objectname)")) {
		ref, commit, _ := strings.Cut(strings.TrimSpace(l), " ")
		out[ref] = commit
	}
	return out
}

func (p *pullTest) file(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(p.gh, name))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(b)
}

func (p *pullTest) put(t *testing.T, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(p.gh, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

const pullBranchName = "refs/heads/cnd-1-fix-the-login-loop"

func TestPullRequestIsOfferedFromTheDoneLinesAndTheChecks(t *testing.T) {
	p := newPullTest(t)
	o := p.offer(t)
	if o["title"] != "Fix the login loop" || o["repository"] != "acme/app" || o["candidate"] != "ready-0000abcd/build/1@"+p.change || o["refused"] != nil || o["url"] != nil || o["unpublished"] != nil {
		t.Fatalf("the offer: %v", o)
	}
	for _, want := range []string{"- [x] It does not loop.\n  Met: ran it twice\n", "- [x] It is short.\n  Met: read it, check\n", "- test: passed\n", "the ticket CND-1", p.change[:7]} {
		if !strings.Contains(o["text"].(string), want) {
			t.Fatalf("the text has no %q:\n%s", want, o["text"])
		}
	}
	if p.file(t, "args")+p.file(t, "pushes") != "" {
		t.Fatal("the offer asked GitHub")
	}
}

// A change taken as it is, its check still asking for changes, is offered as
// what it is: never as approved by the agent that checked it.
func TestPullRequestOfAChangeTakenAsItIsSaysSo(t *testing.T) {
	p := newPullTest(t)
	p.finished(t, "taken-0000abcd", p.change, crew.VerdictNeedsChanges, ledger.OutcomeSucceeded)
	o := p.offer(t)
	text, _ := o["text"].(string)
	if o["refused"] != nil || strings.Contains(text, "approved it") || !strings.HasSuffix(text, "and asked for more changes, and a person took it as it is.\n") {
		t.Fatalf("the offer: %v\n%s", o, text)
	}
}

// Another check's approval of the same commit does not hide it, whichever the
// crew names first.
func TestPullRequestSaysTheCheckAPersonOverruledBesideOneThatApproved(t *testing.T) {
	for _, last := range []bool{false, true} {
		p := newPullTest(t)
		overruled, other := reviewTask("check", "build", p.change, crew.VerdictNeedsChanges), reviewTask("second", "build", p.change, crew.VerdictApproved)
		overruled.result.DoneLines[1].Met = false
		tasks := []endedTask{workTask("build", p.change), overruled, other}
		if last {
			tasks[1], tasks[2] = other, overruled
		}
		p.ended(t, "taken-0000abcd", ledger.OutcomeSucceeded, tasks...)
		text, _ := p.offer(t)["text"].(string)
		if !strings.Contains(text, "- [ ] It is short.\n  Not met: read it, check\n") || !strings.Contains(text, "- [x] It does not loop.") || !strings.HasSuffix(text, "and a person took it as it is.\n") {
			t.Fatalf("named last %v:\n%s", last, text)
		}
	}
}

// The crew began from commits only this folder has: the offer counts them,
// and not the change's own.
func TestPullRequestOfferCountsWhatElseItPublishes(t *testing.T) {
	p := newPullTest(t)
	for _, m := range []string{"Mine", "Mine too"} {
		p.git(t, p.repo, "commit", "-q", "--allow-empty", "-m", m)
	}
	p.head = p.git(t, p.repo, "rev-parse", "HEAD")
	p.git(t, p.repo, "commit", "-q", "--allow-empty", "-m", "Another change")
	p.finished(t, "later-0000abcd", p.git(t, p.repo, "rev-parse", "HEAD"), crew.VerdictApproved, ledger.OutcomeSucceeded)
	if o := p.offer(t); o["unpublished"] != 2.0 || o["refused"] != nil {
		t.Fatalf("the offer: %v", o)
	}
	p.git(t, p.repo, "update-ref", "refs/remotes/origin/topic", p.head)
	if o := p.offer(t); o["unpublished"] != nil {
		t.Fatalf("the offer, once the remote has them: %v", o)
	}
	if p.file(t, "args")+p.file(t, "pushes") != "" {
		t.Fatal("the offer asked GitHub")
	}
}

// The longest review a checker may send keeps every verdict and check.
func TestPullRequestTextKeepsEveryVerdictAndCheck(t *testing.T) {
	zero, one := 0, 1
	for _, tc := range []struct{ text, how string }{
		{"Run scenario %d.", strings.Repeat("測試", 210)},
		{"%d " + strings.Repeat("\U0001F682", 290), strings.Repeat("\U0001F682", 500)},
		{"Run scenario %d.", "ran it"},
	} {
		ch := &pullChange{candidate: dispatch.Candidate{Commit: strings.Repeat("a", 40)}, verified: &dispatch.Verified{}}
		ch.verified.Receipts = append(ch.verified.Receipts, dispatch.VerifiedReceipt{ID: "build", Exit: &zero, Stable: true}, dispatch.VerifiedReceipt{ID: "unit", Exit: &one, Stable: true, Before: true})
		ch.verified.Passed = true
		ch.ci = []string{"the browser tests"}
		for i := range crew.MaxDoneLines {
			ch.lines = append(ch.lines, crew.LineAnswer{N: i + 1, Met: true, Text: fmt.Sprintf(tc.text, i+1), How: tc.how})
		}
		text := pullText("CND-1", "Fixes #12", ch)
		if len(text) > maxPullText || !strings.HasPrefix(text, "Fixes #12\n\n## Done\n") || strings.Count(text, "\n  Met: ") != crew.MaxDoneLines || strings.Count(text, "- [x] ") != crew.MaxDoneLines ||
			!strings.Contains(text, "- build: passed\n- unit: fails without this change too\n- the browser tests: left to the project's CI, not run here\n\nMade by") || !strings.HasSuffix(text, "approved it.\n") || strings.Contains(text, "…\n") != (len(tc.how) > 10) {
			t.Fatalf("%d bytes, %d verdicts:\n%s", len(text), strings.Count(text, "  Met: "), text[max(0, len(text)-300):])
		}
	}
}

// imported is a ticket Import made of the item, with a crew of its own that
// ended with the change: its key.
func (p *pullTest) imported(t *testing.T, change func(*dispatch.ExternalSnapshot)) string {
	t.Helper()
	rc := doneOf(t)(p.srv.dispatch.ImportTicket(t.Context(), adminOp("Ann"), dispatch.ImportArgs{Project: "CND", URL: "https://github.com/acme/app/issues/12"}, pullItem("I_12", change)))
	p.ticket = rc.Key
	p.finished(t, "issue-0000abcd", p.change, crew.VerdictApproved, ledger.OutcomeSucceeded)
	return rc.Key
}

// pullItem is a read of the issue #12 of acme/app, changed.
func pullItem(node string, change func(*dispatch.ExternalSnapshot)) dispatch.ExternalRead {
	at := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	sn := dispatch.ExternalSnapshot{V: dispatch.SnapshotVersion, System: "github", Host: "github.com", Space: "acme/app", Kind: dispatch.ExternalIssue, ID: "12",
		NodeID: node, URL: "https://github.com/acme/app/issues/12", Title: "It loops", State: "open", CreatedAt: at, UpdatedAt: at}
	if change != nil {
		change(&sn)
	}
	return dispatch.ExternalRead{Snapshot: sn, Body: "Fixes #99"}
}

func (p *pullTest) offeredText(t *testing.T, key string) string {
	t.Helper()
	o, _ := p.expect(t, "GET", "/api/dispatch/tickets/"+key+"/pull-request", nil, http.StatusOK, "")["pullRequest"].(map[string]any)
	text, _ := o["text"].(string)
	if text == "" {
		t.Fatalf("no text offered for %s: %v", key, o)
	}
	return text
}

// The text offered for a ticket Import made of a github.com issue begins
// with the line that closes it at the merge (#1345).
func TestPullRequestClosesTheIssueTheTicketCameFrom(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*dispatch.ExternalSnapshot)
		remote string // the project's, when it is not acme/app's
		want   string // the first line, "" for no such line
	}{
		{name: "the same repository", want: "Fixes #12"},
		{name: "in another letter case", change: func(sn *dispatch.ExternalSnapshot) { sn.Space = "Acme/App" }, want: "Fixes #12"},
		{name: "another repository", change: func(sn *dispatch.ExternalSnapshot) { sn.Space = "acme/docs" }, want: "Fixes acme/docs#12"},
		{name: "a remote that is refused", remote: "git@example.com:acme/app.git", want: "Fixes acme/app#12"},
		{name: "a pull request", change: func(sn *dispatch.ExternalSnapshot) { sn.Kind = dispatch.ExternalChange }},
		{name: "another host", change: func(sn *dispatch.ExternalSnapshot) { sn.Host = "github.example.com" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newPullTest(t)
			if tc.remote != "" {
				p.git(t, p.repo, "remote", "set-url", "origin", tc.remote)
			}
			text := p.offeredText(t, p.imported(t, tc.change))
			if tc.want != "" && !strings.HasPrefix(text, tc.want+"\n\n## Done\n") || tc.want == "" && !strings.HasPrefix(text, "## Done\n") {
				t.Fatalf("want the first line %q:\n%s", tc.want, text)
			}
			if p.file(t, "args")+p.file(t, "pushes") != "" {
				t.Fatal("the offer asked GitHub")
			}
		})
	}
}

// An issue a person linked by hand may only be related: no line, on a
// ticket written here and on an imported one linked to another issue since.
func TestPullRequestClosesNoIssueLinkedByHand(t *testing.T) {
	p := newPullTest(t)
	ds, done := p.srv.dispatch, doneOf(t)
	if text := p.offeredText(t, "CND-1"); !strings.HasPrefix(text, "## Done\n") {
		t.Fatalf("a ticket with no issue:\n%s", text)
	}
	other := func(sn *dispatch.ExternalSnapshot) { sn.ID, sn.URL = "13", "https://github.com/acme/app/issues/13" }
	link := func(key, node string) {
		done(ds.LinkExternal(t.Context(), adminOp("Ann"), dispatch.LinkArgs{Key: key, URL: "https://github.com/acme/app/issues/13"}, pullItem(node, other)))
	}
	link("CND-1", "I_13")
	key := p.imported(t, nil)
	done(ds.UnlinkExternal(t.Context(), adminOp("Ann"), key))
	link(key, "I_14")
	for _, k := range []string{"CND-1", key} {
		if text := p.offeredText(t, k); !strings.HasPrefix(text, "## Done\n") {
			t.Fatalf("%s, linked by hand:\n%s", k, text)
		}
	}
}

// The line is the person's to remove: the press sends the text as they left
// it and never puts it back.
func TestPullRequestSendsNoLineThePersonRemoved(t *testing.T) {
	p := newPullTest(t)
	key := p.imported(t, nil)
	text, had := strings.CutPrefix(p.offeredText(t, key), "Fixes #12\n\n")
	if !had {
		t.Fatalf("offered with no line:\n%s", text)
	}
	p.expect(t, "POST", "/api/dispatch/tickets/"+key+"/pull-request",
		map[string]any{"candidate": "issue-0000abcd/build/1@" + p.change, "repository": "acme/app", "title": "A title", "text": text}, http.StatusOK, "")
	var sent map[string]string
	if err := json.Unmarshal([]byte(p.file(t, "stdin")), &sent); err != nil {
		t.Fatal(err)
	}
	if sent["body"] != text || strings.Contains(sent["body"], "Fixes") {
		t.Fatalf("sent:\n%s", sent["body"])
	}
}

func TestPullRequestIsOfferedForAnApprovedChangeAlone(t *testing.T) {
	p := newPullTest(t)
	p.finished(t, "later-0000abcd", p.change, crew.VerdictApproved, ledger.OutcomeFailed)
	if o := p.offer(t); o != nil {
		t.Fatalf("offered after a crew that failed: %v", o)
	}
	p.refused(t, "no approved change")
	if len(p.heads(t)) != 1 {
		t.Fatalf("pushed: %v", p.heads(t))
	}
}

// The project's remote is another repository than the one the page showed:
// nothing goes there.
func TestPullRequestGoesWhereTheOfferSaid(t *testing.T) {
	p := newPullTest(t)
	if o := p.offer(t); o["repository"] != "acme/app" {
		t.Fatalf("the offer: %v", o)
	}
	p.git(t, p.repo, "remote", "set-url", "origin", "git@github.com:other/app.git")
	p.refused(t, "go to other/app now, not acme/app")
	if p.file(t, "args")+p.file(t, "pushes") != "" {
		t.Fatal("the press asked GitHub")
	}
	p.git(t, p.repo, "remote", "set-url", "origin", "https://github.com/Acme/App.git")
	p.git(t, p.repo, "remote", "set-url", "origin", "git@github.com:Acme/App.git")
	p.press(t, nil, http.StatusOK)
	p.press(t, map[string]any{"repository": ""}, http.StatusBadRequest)
}

// A crew's approved change is the one that holds every other approved
// commit, wherever its review stands among the tasks; two that hold not
// each other are no one change.
func TestPullRequestIsTheLastApprovedChange(t *testing.T) {
	p := newPullTest(t)
	p.git(t, p.repo, "checkout", "-q", "--detach", p.change)
	p.git(t, p.repo, "commit", "-q", "--allow-empty", "-m", "More")
	more := p.git(t, p.repo, "rev-parse", "HEAD")
	p.ended(t, "steps-0000abcd", ledger.OutcomeSucceeded, workTask("more", more, "check"), reviewTask("last", "more", more, crew.VerdictApproved),
		workTask("build", p.change), reviewTask("check", "build", p.change, crew.VerdictApproved))
	if o := p.offer(t); o["candidate"] != "steps-0000abcd/more/1@"+more || !strings.Contains(o["text"].(string), "Met: read it, last\n") {
		t.Fatalf("the offer: %v", o)
	}
	p.git(t, p.repo, "checkout", "-q", "--detach", p.head)
	p.git(t, p.repo, "commit", "-q", "--allow-empty", "-m", "Beside")
	beside := p.git(t, p.repo, "rev-parse", "HEAD")
	p.ended(t, "parts-0000abcd", ledger.OutcomeSucceeded, workTask("build", p.change), reviewTask("check", "build", p.change, crew.VerdictApproved),
		workTask("beside", beside), reviewTask("other", "beside", beside, crew.VerdictApproved))
	if o := p.offer(t); o["candidate"] != nil || !strings.Contains(fmt.Sprint(o["refused"]), "more than one approved change") {
		t.Fatalf("the offer of two changes: %v", o)
	}
}

// The parts are approved each and then the whole they were merged into: the
// whole is the change, whatever order the crew names them in.
func TestPullRequestIsTheApprovedWhole(t *testing.T) {
	p := newPullTest(t)
	p.git(t, p.repo, "checkout", "-q", "--detach", p.head)
	p.git(t, p.repo, "commit", "-q", "--allow-empty", "-m", "Beside")
	beside := p.git(t, p.repo, "rev-parse", "HEAD")
	p.git(t, p.repo, "merge", "-q", "--no-ff", "-m", "Both", p.change)
	whole := p.git(t, p.repo, "rev-parse", "HEAD")
	parts := [][]endedTask{
		{workTask("one", p.change), reviewTask("check-one", "one", p.change, crew.VerdictApproved)},
		{workTask("two", beside), reviewTask("check-two", "two", beside, crew.VerdictApproved)},
		{workTask("whole", whole, "one", "two"), reviewTask("check-whole", "whole", whole, crew.VerdictApproved)},
	}
	for i, order := range [][3]int{{0, 1, 2}, {1, 0, 2}, {0, 2, 1}, {1, 2, 0}, {2, 0, 1}, {2, 1, 0}} {
		run := fmt.Sprintf("merge%d-0000abcd", i)
		p.ended(t, run, ledger.OutcomeSucceeded, slices.Concat(parts[order[0]], parts[order[1]], parts[order[2]])...)
		if o := p.offer(t); o["candidate"] != run+"/whole/1@"+whole || o["refused"] != nil {
			t.Fatalf("in the order %v: %v", order, o)
		}
	}
}

// A crew that continues an earlier one took over what that one built: the
// change is the earlier attempt's, with its checks.
func TestPullRequestOfAContinuedCrew(t *testing.T) {
	p := newPullTest(t)
	p.ended(t, "first-0000abcd", ledger.OutcomeFailed, workTask("build", p.change))
	taken := workTask("build", p.change)
	taken.from = "first-0000abcd/build/1"
	p.ended(t, "next-0000abcd", ledger.OutcomeSucceeded, taken, reviewTask("check", "build", p.change, crew.VerdictApproved))
	want := "first-0000abcd/build/1@" + p.change
	if o := p.offer(t); o["candidate"] != want || o["refused"] != nil || !strings.Contains(o["text"].(string), "- test: passed\n") {
		t.Fatalf("the offer: %v", o)
	}
	if got := entityOf(t, p.press(t, map[string]any{"candidate": want}, http.StatusOK), "pullRequest"); got["state"] != "opened" || got["notice"] != nil {
		t.Fatalf("the press: %v", got)
	}
}

// A person took the result all the same after its check failed, and the
// checker approved it: it is offered as that task's, though another handed
// in the same commit and passed, and says that the check failed.
func TestPullRequestOfAnAcceptedResult(t *testing.T) {
	p := newPullTest(t)
	const taken = "\nA person accepted this result although its checks did not all pass.\n"
	if text := p.offer(t)["text"].(string); strings.Contains(text, taken) {
		t.Fatalf("the text of a result that passed:\n%s", text)
	}
	audit := workTask("audit", p.change, "build")
	audit.attempt, audit.state = 3, ledger.AttemptFailed
	for i, how := range []string{"passed", "failed (exit 1)"} { // the first ended well and yet failed the attempt
		audit.exit = i
		run := fmt.Sprintf("taken%d-0000abcd", i)
		p.ended(t, run, ledger.OutcomeSucceeded, workTask("build", p.change), audit, reviewTask("check", "audit", p.change, crew.VerdictApproved))
		if o := p.offer(t); o["candidate"] != run+"/audit/3@"+p.change || o["refused"] != nil || !strings.Contains(o["text"].(string), "- test: "+how+"\n"+taken) {
			t.Fatalf("the offer: %v", o)
		}
	}
	if got := entityOf(t, p.press(t, map[string]any{"candidate": "taken1-0000abcd/audit/3@" + p.change}, http.StatusOK), "pullRequest"); got["state"] != "opened" || got["notice"] != nil {
		t.Fatalf("the press: %v", got)
	}
}

// In a comparison the change is the selected result, wherever its review
// stands among the tasks.
func TestPullRequestIsTheSelectedResult(t *testing.T) {
	de := newCmpDraftEnv(t, compareOpts{unlinked: true})
	for _, task := range []string{"approach-a", "approach-b"} {
		wt := runningAttempt(t, de.testEnv, de.run, task, 1)["worktree"].(string)
		(&pullTest{}).git(t, wt, "commit", "-q", "--allow-empty", "-m", task)
	}
	did := de.selecting(t)
	offer := func() map[string]any {
		o, _ := de.expect(t, "GET", pullPath, nil, http.StatusOK, "")["pullRequest"].(map[string]any)
		return o
	}
	if status, raw, _ := de.respond(t, adminToken, did, 0, "a reads simpler"); status >= 300 {
		t.Fatalf("the operator's answer: %d %s", status, raw)
	}
	de.waitState(t, crew.CompareSelected)
	want := de.candidate(t, "approach-a")
	waitUntil(t, "the selected result offered", func() bool { o := offer(); return o != nil && o["candidate"] == want })
}

func TestPullRequestOnePressPushesOpensAndLinks(t *testing.T) {
	p := newPullTest(t)
	// What a person's settings could add to a push.
	p.git(t, p.repo, "tag", "-a", "v9", "-m", "v9", p.change)
	p.git(t, p.repo, "config", "push.followTags", "true")
	p.git(t, p.repo, "config", "remote.origin.mirror", "true")
	title, text := `Fix "it"; $(touch x) --head=main`, "Changed.\n\n`rm` \"quoted\" --base x"
	out := p.press(t, map[string]any{"title": title, "text": text}, http.StatusOK)
	got := entityOf(t, out, "pullRequest")
	if got["state"] != "opened" || got["url"] != "https://github.com/acme/app/pull/1" || got["notice"] != nil {
		t.Fatalf("the press: %v", got)
	}
	if h := p.heads(t); len(h) != 2 || h[pullBranchName] != p.change || h["refs/heads/main"] != p.head {
		t.Fatalf("the remote: %v", h)
	}
	var sent map[string]string
	if err := json.Unmarshal([]byte(p.file(t, "stdin")), &sent); err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"title": title, "body": text, "head": strings.TrimPrefix(pullBranchName, "refs/heads/"), "base": "main"}; !maps.Equal(sent, want) {
		t.Fatalf("sent %v", sent)
	}
	if args := p.file(t, "args"); strings.Contains(args, "touch") || strings.Contains(args, "rm") {
		t.Fatalf("what a person wrote is an argument: %s", args)
	}
	tk := entityOf(t, out, "ticket")
	if tk["status"] != dispatch.TicketInReview {
		t.Fatalf("the ticket is %v", tk["status"])
	}
	links := 0
	for _, l := range listOf(t, tk, "links") {
		if l["kind"] == dispatch.LinkDelivery && l["url"] == got["url"] && l["candidate"] == "ready-0000abcd/build/1@"+p.change {
			links++
		}
	}
	if links != 1 || p.offer(t)["url"] != got["url"] {
		t.Fatalf("the links: %v, the offer %v", tk["links"], p.offer(t))
	}
}

func TestPullRequestPressedTwiceIsOne(t *testing.T) {
	p := newPullTest(t)
	var wg sync.WaitGroup
	urls := make([]any, 3)
	for i := range urls {
		wg.Go(func() {
			_, _, out := p.call(t, "POST", pullPath, map[string]any{"candidate": "ready-0000abcd/build/1@" + p.change, "repository": "acme/app", "title": "A title", "text": ""})
			if pr, ok := out["pullRequest"].(map[string]any); ok {
				urls[i] = pr["url"]
			}
		})
	}
	wg.Wait()
	for _, u := range urls {
		if u != "https://github.com/acme/app/pull/1" {
			t.Fatalf("the presses: %v", urls)
		}
	}
	if p.file(t, "made") != "made\n" || p.file(t, "pushes") != "push\n" {
		t.Fatalf("made %q, pushed %q", p.file(t, "made"), p.file(t, "pushes"))
	}
}

// The first press's answer is lost at each place it can be; the ticket has
// another title since, and the branch another commit on it.
func TestPullRequestIsFoundAfterALostAnswer(t *testing.T) {
	p := newPullTest(t)
	p.put(t, "lost", "")
	p.refused(t, "Press again")
	held := p.file(t, "held")
	if held == "" || p.file(t, "made") != "made\n" {
		t.Fatal("the stub made none")
	}
	branch := strings.TrimPrefix(pullBranchName, "refs/heads/")
	p.git(t, p.repo, "checkout", "-q", "--detach", p.change)
	p.git(t, p.repo, "commit", "-q", "--allow-empty", "-m", "A person's own")
	p.git(t, p.repo, "push", "-q", p.bare, "HEAD:refs/heads/"+branch)
	p.put(t, "pulls-"+p.change, strings.Replace(held, `"headRefOid":"`+p.change, `"headRefOid":"`+p.git(t, p.repo, "rev-parse", "HEAD"), 1))
	p.expect(t, "POST", "/api/dispatch/tickets/CND-1/edit", map[string]any{"opId": opID(), "set": map[string]any{"title": "Another"}}, http.StatusOK, "")
	out := p.press(t, nil, http.StatusOK)
	got := entityOf(t, out, "pullRequest")
	if got["found"] != true || got["url"] != "https://github.com/acme/app/pull/1" || entityOf(t, out, "ticket")["status"] != dispatch.TicketInReview {
		t.Fatalf("the second press: %v", got)
	}
	if p.file(t, "made") != "made\n" || len(p.heads(t)) != 2 {
		t.Fatalf("made %q, the remote %v", p.file(t, "made"), p.heads(t))
	}
}

func TestPullRequestClosedIsNotMadeAgain(t *testing.T) {
	p := newPullTest(t)
	p.git(t, p.repo, "push", "-q", p.bare, p.change+":"+pullBranchName)
	p.put(t, "pulls-"+strings.TrimPrefix(pullBranchName, "refs/heads/"), `[{"url":"https://github.com/acme/app/pull/7","state":"CLOSED","headRefOid":"`+p.change+`"}]`)
	p.refused(t, "was closed on GitHub: https://github.com/acme/app/pull/7")
	if p.file(t, "made") != "" {
		t.Fatal("made another")
	}
}

// GitHub finds the change's pull request by its commit when no branch leads
// to it: the closed one's is deleted, the open one's has moved on, or is
// any other.
func TestPullRequestIsFoundByItsCommit(t *testing.T) {
	p := newPullTest(t)
	p.put(t, "signedout", "")
	p.press(t, nil, http.StatusOK)
	if err := os.Remove(filepath.Join(p.gh, "signedout")); err != nil {
		t.Fatal(err)
	}
	p.git(t, p.bare, "update-ref", "-d", pullBranchName)
	pull := `[{"url":"https://github.com/acme/app/pull/7","state":"CLOSED","headRefOid":"` + p.change + `"}]`
	p.put(t, "pulls-"+p.change, pull)
	p.refused(t, "was closed on GitHub: https://github.com/acme/app/pull/7")
	if len(p.heads(t)) != 1 {
		t.Fatalf("pushed: %v", p.heads(t))
	}
	p.put(t, "pulls-"+p.change, strings.Replace(pull, "CLOSED", "OPEN", 1))
	if got := entityOf(t, p.press(t, nil, http.StatusOK), "pullRequest"); got["found"] != true || got["url"] != "https://github.com/acme/app/pull/7" {
		t.Fatalf("the press: %v", got)
	}
	if p.file(t, "made") != "" || len(p.heads(t)) != 1 {
		t.Fatalf("made %q, the remote %v", p.file(t, "made"), p.heads(t))
	}
}

// The search has not seen the pull request yet: the branch that holds the
// commit leads to it, however many others the ticket has.
func TestPullRequestIsFoundOnTheBranchThatHoldsTheCommit(t *testing.T) {
	p := newPullTest(t)
	branch := strings.TrimPrefix(pullBranchName, "refs/heads/")
	p.git(t, p.repo, "push", "-q", p.bare, p.change+":"+pullBranchName)
	for i := range 12 {
		p.git(t, p.repo, "push", "-q", p.bare, fmt.Sprintf("%s:refs/heads/cnd-1-a%d", p.head, i))
	}
	p.put(t, "pulls-"+branch, `[{"url":"https://github.com/acme/app/pull/7","state":"OPEN","headRefOid":"`+p.change+`"}]`)
	p.expect(t, "POST", "/api/dispatch/tickets/CND-1/edit", map[string]any{"opId": opID(), "set": map[string]any{"title": "Another"}}, http.StatusOK, "")
	if got := entityOf(t, p.press(t, nil, http.StatusOK), "pullRequest"); got["found"] != true || got["url"] != "https://github.com/acme/app/pull/7" {
		t.Fatalf("the press: %v", got)
	}
	if p.file(t, "made")+p.file(t, "pushes") != "" {
		t.Fatal("made another")
	}
}

func TestPullRequestWithoutGHIsGitHubsForm(t *testing.T) {
	for _, tc := range []struct{ name, why string }{{"signed out", "not signed in"}, {"missing", "not installed"}} {
		t.Run(tc.name, func(t *testing.T) {
			p := newPullTest(t)
			if tc.name == "missing" {
				// A PATH with git's own programs and no gh.
				only := t.TempDir()
				for _, prog := range []string{"git", "sh"} {
					at, err := exec.LookPath(prog)
					if err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(at, filepath.Join(only, prog)); err != nil {
						t.Fatal(err)
					}
				}
				t.Setenv("PATH", only)
			} else {
				p.put(t, "signedout", "")
			}
			for range 2 {
				out := p.press(t, map[string]any{"title": "A & B", "text": "Lines\n- [x] é"}, http.StatusOK)
				got := entityOf(t, out, "pullRequest")
				u, err := url.Parse(got["url"].(string))
				if err != nil || got["state"] != "form" || !strings.Contains(got["why"].(string), tc.why) || got["cut"] != nil {
					t.Fatalf("the press: %v %v", got, err)
				}
				if u.Host != "github.com" || u.Path != "/acme/app/compare/main..."+strings.TrimPrefix(pullBranchName, "refs/heads/") ||
					u.Query().Get("title") != "A & B" || u.Query().Get("body") != "Lines\n- [x] é" || u.Query().Get("expand") != "1" {
					t.Fatalf("the form: %s", u)
				}
				if entityOf(t, out, "ticket")["status"] == dispatch.TicketInReview {
					t.Fatal("in review with no pull request")
				}
			}
			t.Setenv("PATH", os.Getenv("PATH")+string(os.PathListSeparator)+"/usr/bin")
			if h := p.heads(t); len(h) != 2 || h[pullBranchName] != p.change {
				t.Fatalf("the remote: %v", h)
			}
		})
	}
}

func TestPullRequestFormIsBounded(t *testing.T) {
	form, cut := pullForm("acme/app", "release/1", "b", "T", strings.Repeat("é\n", 5000))
	u, err := url.Parse(form)
	if err != nil || !cut || len(form) > maxPullForm || u.Path != "/acme/app/compare/release/1...b" || !strings.HasPrefix(u.Query().Get("body"), "é\né") {
		t.Fatalf("%d bytes, cut %v, %v", len(form), cut, err)
	}
}

// A branch of the name that holds something else is never moved: the change
// takes a name of its own, and the base branch is refused.
func TestPullRequestNeverMovesABranch(t *testing.T) {
	p := newPullTest(t)
	p.git(t, p.repo, "push", "-q", p.bare, p.head+":"+pullBranchName)
	p.press(t, nil, http.StatusOK)
	if h := p.heads(t); h[pullBranchName] != p.head || h[pullBranchName+"-2"] != p.change || h["refs/heads/main"] != p.head {
		t.Fatalf("the remote: %v", h)
	}
}

func TestPullRequestNeverPushesToTheBaseBranch(t *testing.T) {
	p := newPullTest(t)
	p.git(t, p.repo, "push", "-q", p.bare, p.change+":"+pullBranchName)
	p.git(t, p.bare, "symbolic-ref", "HEAD", pullBranchName)
	p.refused(t, "nothing is pushed there")
	if p.file(t, "pushes") != "" {
		t.Fatal("pushed")
	}
}

func TestPullRequestRefusalsSayWhyAndHideTheSignIn(t *testing.T) {
	p := newPullTest(t)
	for _, tc := range []struct {
		addr string
		want string
	}{
		{"https://me:hunter2secret@gitlab.com/acme/app.git", "not on github.com"},
		{"https://github.com.evil.example/acme/app.git", "not on github.com"},
		{"https://github.com@evil.example/acme/app.git", "not on github.com"},
		{p.bare, "not on github.com"},
	} {
		p.git(t, p.repo, "remote", "set-url", "origin", tc.addr)
		if said := p.refused(t, tc.want); strings.Contains(said, "hunter2") || strings.Contains(said, tc.addr) {
			t.Fatalf("it shows the address: %s", said)
		}
		if o := p.offer(t); !strings.Contains(o["refused"].(string), tc.want) || o["text"] == "" {
			t.Fatalf("the offer: %v", o)
		}
	}
	p.git(t, p.repo, "remote", "set-url", "origin", "git@github.com:acme/app.git")
	p.git(t, p.repo, "remote", "set-url", "--push", "origin", "git@github.com:me/app.git")
	p.refused(t, "pushes to another")
	p.git(t, p.repo, "remote", "remove", "origin")
	p.refused(t, "no remote")
	if len(p.heads(t)) != 1 {
		t.Fatalf("pushed: %v", p.heads(t))
	}
}

func TestPullRequestRefusedByGitHubSaysItsWords(t *testing.T) {
	p := newPullTest(t)
	p.put(t, "refuse", "gh: Validation Failed (HTTP 422)\nNo commits between main and it\nsee https://me:hunter2secret@github.com/x ghp_0123456789abcdefghij\n")
	said := p.refused(t, "No commits between main and it")
	if strings.Contains(said, "hunter2secret") || strings.Contains(said, "ghp_0") {
		t.Fatalf("it shows a sign-in: %s", said)
	}
	// The remote's own refusal of the push.
	script(t, filepath.Join(p.bare, "hooks", "pre-receive"), "echo 'Repository rule violations found' >&2\nexit 1\n")
	p.git(t, p.bare, "update-ref", "-d", pullBranchName)
	p.refused(t, "Repository rule violations found")
}

func TestPullRequestShowsNoPasswordOfTheRemote(t *testing.T) {
	r := pullRemote{secrets: addressSecrets("https://me:p%40ss%2Fword@github.com/acme/app.git")}
	said := r.say("fatal: unable to access 'https://me:p%40ss%2Fword@github.com/acme/app.git/': p@ss/word refused\n", nil)
	if strings.Contains(said, "ss%2F") || strings.Contains(said, "p@ss") || !strings.Contains(said, "unable to access") {
		t.Fatalf("said %q", said)
	}
	r = pullRemote{secrets: addressSecrets("https://sometokenvalue@github.com/acme/app")}
	if said := r.say("sometokenvalue was refused", nil); strings.Contains(said, "sometoken") {
		t.Fatalf("said %q", said)
	}
}

func TestPullRequestIsTheOperatorsAlone(t *testing.T) {
	p := newPullTest(t)
	_, sid, agent := p.memberSession(t, "pressing")
	resp, link := p.do("POST", "/api/sessions/"+sid+"/links", adminToken, map[string]any{"role": "control"})
	guest, _ := link["token"].(string)
	if resp.StatusCode != http.StatusCreated || guest == "" {
		t.Fatalf("a link: %d %v", resp.StatusCode, link)
	}
	for who, token := range map[string]string{"an agent": agent, "a guest": guest, "nobody": ""} {
		for _, method := range []string{"GET", "POST"} {
			if got, data, _ := p.callAs(t, token, method, pullPath, map[string]any{}); got != http.StatusUnauthorized && got != http.StatusForbidden {
				t.Fatalf("%s: %s answers %d %s", who, method, got, data)
			}
		}
	}
	if len(p.heads(t)) != 1 {
		t.Fatalf("pushed: %v", p.heads(t))
	}
}

func TestPullRequestBounds(t *testing.T) {
	p := newPullTest(t)
	for _, f := range []map[string]any{{"title": " "}, {"title": "two\nlines"}, {"title": strings.Repeat("x", 257)}, {"text": strings.Repeat("x", maxPullText+1)}, {"force": true}} {
		p.press(t, f, http.StatusBadRequest)
	}
	p.press(t, map[string]any{"text": strings.Repeat("x", maxTicketBody)}, http.StatusRequestEntityTooLarge)
	p.press(t, map[string]any{"candidate": "ready-0000abcd/build/1@" + p.head}, http.StatusConflict)
	p.expect(t, "GET", pullPath+"?x=1", nil, http.StatusBadRequest, "invalid_request")
	p.expect(t, "GET", strings.Replace(pullPath, "CND-1", "CND-9", 1), nil, http.StatusNotFound, "not_found")
	p.expect(t, "POST", "/api/dispatch/tickets/CND-1/edit", map[string]any{"opId": opID(), "set": map[string]any{"status": "cancelled"}}, http.StatusOK, "")
	p.refused(t, "closed")
	if len(p.heads(t)) != 1 {
		t.Fatalf("pushed: %v", p.heads(t))
	}
}
