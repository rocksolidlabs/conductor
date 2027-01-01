package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// fakeTaskServer answers the task routes of session s1: a task of two
// pages, and a result route that refuses a summary of "refuse" as the
// server refuses a dirty worktree.
func fakeTaskServer(t *testing.T) (*httptest.Server, *[]map[string]any) {
	t.Helper()
	var seen []map[string]any
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/sessions/s1/task", func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, map[string]any{"method": r.Method, "path": r.URL.Path, "page": r.URL.Query().Get("page"), "auth": r.Header.Get("Authorization")})
		switch r.URL.Query().Get("page") {
		case "", "1":
			_ = json.NewEncoder(w).Encode(map[string]any{"task": map[string]any{"task": map[string]any{"id": "build"}}, "markdown": "# Task build\n\nBuild it.\n", "page": 1, "pages": 2, "bytes": 30})
		case "2":
			_ = json.NewEncoder(w).Encode(map[string]any{"task": map[string]any{"task": map[string]any{"id": "build"}}, "markdown": "More.\n", "page": 2, "pages": 2, "bytes": 30})
		default:
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"error":{"code":"invalid_request","message":"the task has 2 pages"}}`))
		}
	})
	mux.HandleFunc("POST /api/sessions/s1/task/result", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		seen = append(seen, map[string]any{"method": r.Method, "path": r.URL.Path, "auth": r.Header.Get("Authorization"), "body": body})
		if body["summary"] == "refuse" {
			w.WriteHeader(409)
			_, _ = w.Write([]byte(`{"error":{"code":"dirty_worktree","message":"the worktree has changes not committed: commit them, then submit (a.txt)"}}`))
			return
		}
		w.WriteHeader(201)
		_ = json.NewEncoder(w).Encode(map[string]any{"task": map[string]any{"id": "build", "state": "verifying"}})
	})
	mux.HandleFunc("POST /api/sessions/s1/messages", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		seen = append(seen, map[string]any{"method": r.Method, "path": r.URL.Path, "auth": r.Header.Get("Authorization"), "body": body})
		w.WriteHeader(201)
		_ = json.NewEncoder(w).Encode(map[string]any{"message": map[string]any{"seq": 7, "from": "lead", "to": body["to"], "text": body["text"]}})
	})
	mux.HandleFunc("GET /api/sessions/s1/inbox", func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, map[string]any{"method": r.Method, "path": r.URL.Path, "after": r.URL.Query().Get("after"), "auth": r.Header.Get("Authorization")})
		_ = json.NewEncoder(w).Encode(map[string]any{"messages": []any{
			map[string]any{"seq": 1, "from": "lead", "to": "docs", "text": "the API is final", "deliveredAt": "2026-10-23T10:00:00Z"},
			map[string]any{"seq": 2, "from": "critic", "to": "docs", "text": "one more thing"},
		}})
	})
	mux.HandleFunc("POST /api/sessions/s1/inbox/ack", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		seen = append(seen, map[string]any{"method": r.Method, "path": r.URL.Path, "body": body})
		_ = json.NewEncoder(w).Encode(map[string]any{"acked": 2})
	})
	mux.HandleFunc("POST /api/sessions/s1/task/blocked", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		seen = append(seen, map[string]any{"method": r.Method, "path": r.URL.Path, "body": body})
		_ = json.NewEncoder(w).Encode(map[string]any{"task": map[string]any{"id": "build", "blocker": body}})
	})
	mux.HandleFunc("POST /api/sessions/s1/task/checkpoint", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		seen = append(seen, map[string]any{"method": r.Method, "path": r.URL.Path, "body": body})
		_ = json.NewEncoder(w).Encode(map[string]any{"attempt": map[string]any{"n": 1, "checkpoint": map[string]any{"commit": "0123456789abcdef0123456789abcdef01234567"}}})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, &seen
}

// task send, inbox, ack, blocked and checkpoint post what their flags say
// and print the server's answer; their usage errors send nothing.
func TestTaskMessagesBlockedAndCheckpoint(t *testing.T) {
	srv, seen := fakeTaskServer(t)
	inSession(t, srv)
	code, out, err := task(t, "", "send", "--to", "docs", "the", "API", "is", "final")
	if code != 0 || err != nil || out != "sent #7 to docs\n" {
		t.Fatalf("send: %d %v %q", code, err, out)
	}
	if body := (*seen)[0]["body"].(map[string]any); body["to"] != "docs" || body["text"] != "the API is final" || (*seen)[0]["auth"] != "Bearer agent-tok" {
		t.Fatalf("send's body: %v", (*seen)[0])
	}
	code, out, err = task(t, "", "inbox", "--after", "1")
	if code != 0 || err != nil || (*seen)[1]["after"] != "1" {
		t.Fatalf("inbox: %d %v %v", code, err, (*seen)[1])
	}
	if want := "#1 from lead (typed into your session): the API is final\n#2 from critic (waiting to be typed into your session): one more thing\n"; out != want {
		t.Fatalf("inbox:\n%q\nwant\n%q", out, want)
	}
	if code, out, _ := task(t, "", "inbox", "--json"); code != 0 || !strings.Contains(out, `"seq": 2`) {
		t.Fatalf("inbox --json: %d %q", code, out)
	}
	if code, out, err := task(t, "", "ack", "2"); code != 0 || err != nil || out != "acknowledged 2\n" || (*seen)[3]["body"].(map[string]any)["upTo"] != float64(2) {
		t.Fatalf("ack: %d %v %q %v", code, err, out, (*seen)[3])
	}
	if code, out, err := task(t, "", "blocked", "--reason", "no token", "--message", "set NPM_TOKEN"); code != 0 || err != nil || !strings.Contains(out, "task build shows as blocked") {
		t.Fatalf("blocked: %d %v %q", code, err, out)
	}
	if body := (*seen)[4]["body"].(map[string]any); body["reason"] != "no token" || body["message"] != "set NPM_TOKEN" {
		t.Fatalf("blocked's body: %v", body)
	}
	if code, out, err := task(t, "", "checkpoint", "--done", "handlers", "--remaining", "docs", "--notes", "see docs/api.md"); code != 0 || err != nil || out != "checkpoint saved at 0123456789abcdef0123456789abcdef01234567\n" {
		t.Fatalf("checkpoint: %d %v %q", code, err, out)
	}
	if body := (*seen)[5]["body"].(map[string]any); body["done"] != "handlers" || body["remaining"] != "docs" || body["notes"] != "see docs/api.md" {
		t.Fatalf("checkpoint's body: %v", body)
	}
	for _, args := range [][]string{
		{"send", "hello"},             // no --to
		{"send", "--to", "docs"},      // no text
		{"ack"},                       // no number
		{"ack", "x"},                  // not a number
		{"blocked"},                   // no reason
		{"checkpoint", "--done", "d"}, // no remaining
		{"inbox", "extra"},
	} {
		if code, _, _ := task(t, "", args...); code != 2 {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
	}
	if n := len(*seen); n != 6 {
		t.Fatalf("%d requests after the usage errors, want 6", n)
	}
}

func task(t *testing.T, stdin string, args ...string) (int, string, error) {
	t.Helper()
	var out strings.Builder
	code, err := runTask(context.Background(), args, strings.NewReader(stdin), &out, io.Discard)
	return code, out.String(), err
}

// task app and the tool task_app start the worktree's app and say where it is,
// that it is still starting, or, as an error, why it did not start; --again
// asks for one that runs to be started anew.
func TestTaskAppSaysWhereItIsOrWhyNot(t *testing.T) {
	var (
		answer string
		asked  []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		asked = append(asked, r.Method+" "+r.URL.Path+" "+r.Header.Get("Authorization")+" "+strings.TrimSpace(string(body)))
		_, _ = io.WriteString(w, `{"app":`+answer+`}`)
	}))
	t.Cleanup(srv.Close)
	inSession(t, srv)
	for _, tc := range []struct{ answer, text, failed string }{
		{`{"state":"running","ports":{"web":4401,"api":4400},"preview":"http://127.0.0.1:4401/"}`, "the app runs: api at 127.0.0.1:4400, web at 127.0.0.1:4401; its preview is http://127.0.0.1:4401/ ($CONDUCTOR_PREVIEW_URL)", ""},
		{`{"state":"running"}`, "the app runs", ""},
		{`{"state":"starting"}`, "the app is still starting: ask again to wait for it", ""},
		{`{"state":"stopped","why":"service web: exited with 3"}`, "", "the app did not start: service web: exited with 3"},
	} {
		answer, asked = tc.answer, nil
		code, out, err := task(t, "", "app", "--again")
		reply := mcpRun(t, os.Getenv, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"task_app","arguments":{}}}`)[0]
		text, isErr := toolText(t, reply)
		if tc.failed != "" {
			if code != 1 || err == nil || err.Error() != tc.failed || out != "" || !isErr || !strings.Contains(text, tc.failed) {
				t.Errorf("%s: %d %v %q, the tool %v %q", tc.answer, code, err, out, isErr, text)
			}
		} else if code != 0 || err != nil || out != tc.text+"\n" || isErr || text != tc.text {
			t.Errorf("%s: %d %v %q, the tool %v %q", tc.answer, code, err, out, isErr, text)
		}
		if want := []string{`POST /api/sessions/s1/task/app Bearer agent-tok {"again":true}`, `POST /api/sessions/s1/task/app Bearer agent-tok {"again":false}`}; !slices.Equal(asked, want) {
			t.Errorf("asked %q, want %q", asked, want)
		}
	}
	if code, _, _ := task(t, "", "app", "web"); code != 2 {
		t.Errorf("an argument: exit %d, want 2", code)
	}
}

// task context prints every page of the task in order, one page when
// asked, or the task's JSON, with the session's token.
func TestTaskContextPrintsTheTask(t *testing.T) {
	srv, seen := fakeTaskServer(t)
	inSession(t, srv)
	code, out, err := task(t, "", "context")
	if code != 0 || err != nil || out != "# Task build\n\nBuild it.\nMore.\n" {
		t.Fatalf("context: %d %v %q", code, err, out)
	}
	if len(*seen) != 2 || (*seen)[0]["auth"] != "Bearer agent-tok" || (*seen)[1]["page"] != "2" {
		t.Fatalf("seen %v", *seen)
	}
	if code, out, _ := task(t, "", "context", "--page", "2"); code != 0 || out != "More.\n" {
		t.Fatalf("page 2: %d %q", code, out)
	}
	if code, out, _ := task(t, "", "context", "--json"); code != 0 || !strings.Contains(out, `"id": "build"`) {
		t.Fatalf("json: %d %q", code, out)
	}
	if code, _, err := task(t, "", "context", "--page", "3"); code != 1 || err == nil || !strings.Contains(err.Error(), "task: the task has 2 pages (invalid_request)") {
		t.Fatalf("page 3: %d %v", code, err)
	}
}

// task result posts the flags as the result, findings parsed from their
// words, or the JSON of --file; the server's refusal is the exit.
func TestTaskResultSubmitsTheFlagsOrTheFile(t *testing.T) {
	srv, seen := fakeTaskServer(t)
	inSession(t, srv)
	commit := strings.Repeat("ab", 20)
	code, out, err := task(t, "", "result", "--summary", "did it", "--issue", "a", "--issue", "b", "--commit", commit)
	if code != 0 || err != nil || out != "submitted: task build is verifying\n" {
		t.Fatalf("result: %d %v %q", code, err, out)
	}
	body := (*seen)[0]["body"].(map[string]any)
	if body["summary"] != "did it" || body["commit"] != commit || len(body["issues"].([]any)) != 2 || body["verdict"] != nil || body["findings"] != nil {
		t.Fatalf("body %v", body)
	}
	code, _, err = task(t, "", "result", "--verdict", "needs_changes", "--finding", "major:x.go:12 fix it", "--finding", "nit say more", "--finding", "minor:README no line")
	if code != 0 || err != nil {
		t.Fatalf("review: %d %v", code, err)
	}
	body = (*seen)[1]["body"].(map[string]any)
	findings := body["findings"].([]any)
	if body["verdict"] != "needs_changes" || body["summary"] != nil || len(findings) != 3 {
		t.Fatalf("body %v", body)
	}
	if f := findings[0].(map[string]any); f["severity"] != "major" || f["path"] != "x.go" || f["line"] != float64(12) || f["message"] != "fix it" {
		t.Fatalf("finding 1: %v", f)
	}
	if f := findings[1].(map[string]any); f["severity"] != "nit" || f["path"] != nil || f["line"] != nil || f["message"] != "say more" {
		t.Fatalf("finding 2: %v", f)
	}
	code, _, err = task(t, "", "result", "--verdict", "needs_changes", "--line", "1:met signed in", "--line", "2:not-met it signed out", "--finding", "major/break:x.go:12 it stops")
	if code != 0 || err != nil {
		t.Fatalf("a review's lines: %d %v", code, err)
	}
	lined := (*seen)[2]["body"].(map[string]any)
	if want := []any{map[string]any{"n": 1.0, "met": true, "how": "signed in"}, map[string]any{"n": 2.0, "met": false, "how": "it signed out"}}; !reflect.DeepEqual(lined["doneLines"], want) {
		t.Fatalf("the lines: %v", lined["doneLines"])
	}
	if f := lined["findings"].([]any)[0].(map[string]any); f["severity"] != "major" || f["blocks"] != "break" || f["path"] != "x.go" {
		t.Fatalf("a finding that blocks: %v", f)
	}
	*seen = (*seen)[:2]
	for _, bad := range [][]string{{"--line", "1 met"}, {"--line", "x:met how"}, {"--line", "1:met"}, {"--line", "1:maybe how"}, {"--finding", "major/style it"}} {
		if code, _, err := task(t, "", append([]string{"result", "--verdict", "approved"}, bad...)...); code != 2 || err == nil {
			t.Fatalf("%v: %d %v", bad, code, err)
		}
	}
	if f := findings[2].(map[string]any); f["severity"] != "minor" || f["path"] != "README" || f["line"] != nil {
		t.Fatalf("finding 3: %v", f)
	}
	code, _, err = task(t, `{"summary":"from the file","issues":["x"]}`, "result", "--file", "-")
	if code != 0 || err != nil {
		t.Fatalf("file: %d %v", code, err)
	}
	if body = (*seen)[2]["body"].(map[string]any); body["summary"] != "from the file" {
		t.Fatalf("body %v", body)
	}
	// Usage errors, before anything is sent.
	for _, args := range [][]string{
		{"result", "--file", "-", "--summary", "both"},
		{"result", "--finding", "nowords"},
		{"result", "--finding", "huge:x.go:1 severity unknown"},
		{"result", "--finding", "major:x.go:zero bad line"},
		{"result", "--file", "-"}, // stdin empty below
		{"result", "extra"},
		{"nope"},
		{},
	} {
		if code, _, _ := task(t, "", args...); code != 2 {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
	}
	if code, _, err := task(t, `{"summary":"x","nope":1}`, "result", "--file", "-"); code != 2 || err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("unknown field: %d %v", code, err)
	}
	if n := len(*seen); n != 3 {
		t.Fatalf("%d requests after the usage errors, want 3", n)
	}
	// The server's refusal is exit 1 with its words.
	if code, _, err := task(t, "", "result", "--summary", "refuse"); code != 1 || err == nil || !strings.Contains(err.Error(), "task: the worktree has changes not committed: commit them, then submit (a.txt) (dirty_worktree)") {
		t.Fatalf("refused: %d %v", code, err)
	}
	if code, _, _ := task(t, "", "-h"); code != 0 {
		t.Fatal("-h")
	}
}

// Outside a Conductor session the task commands say so and exit 1: an
// agent that calls them by mistake must see it, unlike crew's silence.
func TestTaskSaysSoOutsideASession(t *testing.T) {
	for _, k := range []string{"CONDUCTOR_SESSION_ID", "CONDUCTOR_NOTIFY_URL", "CONDUCTOR_NOTIFY_TOKEN"} {
		t.Setenv(k, "")
	}
	for _, args := range [][]string{{"context"}, {"result", "--summary", "x"}} {
		code, out, err := task(t, "", args...)
		if code != 1 || out != "" || err == nil || !strings.Contains(err.Error(), "not in a Conductor session") {
			t.Errorf("%v: %d %q %v", args, code, out, err)
		}
	}
}

// inSessionOf sets the environment of session sid of the server at url,
// with its agent token, as Conductor injects it.
func inSessionOf(t *testing.T, url, sid, token string) {
	t.Helper()
	t.Setenv("CONDUCTOR_SESSION_ID", sid)
	t.Setenv("CONDUCTOR_NOTIFY_URL", url+"/api/sessions/"+sid+"/attention")
	t.Setenv("CONDUCTOR_NOTIFY_TOKEN", token)
}

// conductor task ticket against a real server, with the session's own
// token: no ticket before the run is linked to one; the ticket once it
// is, as Markdown and as JSON; a comment as the run's member, sent once
// more with the same operation id when its reply is lost, and taken once;
// no ticket again once the ticket is deleted.
func TestTaskTicketAgainstTheServer(t *testing.T) {
	a := newDispatchAPI(t)
	run, sid, token := a.launchMember(t)
	inSessionOf(t, a.hs.URL, sid, token)
	if code, out, err := task(t, "", "ticket"); code != 1 || out != "" || err == nil || !strings.HasSuffix(err.Error(), "(no_ticket)") {
		t.Fatalf("before a link: %d %q %v", code, out, err)
	}
	a.admin(t, "POST", "/api/dispatch/projects", map[string]any{"opId": "p1", "key": "CND", "name": "Conductor"}, http.StatusCreated)
	a.mustDispatch(t, "create", "--project", "CND", "--title", "Ship the <thing>")
	a.mustDispatch(t, "link", "CND-1", "--kind", "run", "--ref", run)
	code, out, err := task(t, "", "ticket")
	if code != 0 || err != nil || !strings.HasPrefix(out, "# CND-1: Ship the <thing>\n\n- status: backlog\n") || !strings.Contains(out, "## Links (1)\n\n- run "+run+" (link "+a.ticket(t, "CND-1").Links[0].ID+")\n") {
		t.Fatalf("task ticket: %d %v\n%s", code, err, out)
	}
	var st sessionTicket
	if code, out, err := task(t, "", "ticket", "--json"); code != 0 || err != nil || json.Unmarshal([]byte(out), &st) != nil || st.Ticket.Key != "CND-1" || st.Labels == nil {
		t.Fatalf("task ticket --json: %d %v %q", code, err, out)
	}
	if code, out, err := task(t, "", "ticket", "comment", "seen", "<it>"); code != 0 || err != nil || out != "comment #1 on your ticket\n" {
		t.Fatalf("task ticket comment: %d %v %q", code, err, out)
	}
	before := a.count()
	a.loseNext("POST", "/api/sessions/"+sid+"/ticket/comments", 1)
	if code, out, err := task(t, "", "ticket", "comment", "once"); code != 0 || err != nil || out != "comment #2 on your ticket\n" {
		t.Fatalf("a comment whose reply was lost: %d %v %q", code, err, out)
	}
	if posts := a.requests(before); len(posts) != 2 || posts[0].reply != -1 || posts[0].body["opId"] != posts[1].body["opId"] {
		t.Fatalf("the comment's posts: %+v", posts)
	}
	cs := a.ticket(t, "CND-1").Comments
	if len(cs) != 2 || cs[0].Author != "agent:a" || cs[0].Body != "seen <it>" || cs[1].Author != "agent:a" || cs[1].Body != "once" {
		t.Fatalf("the ticket's comments: %+v", cs)
	}
	for _, args := range [][]string{{"ticket", "nope"}, {"ticket", "comment"}, {"ticket", "comment", " "}} {
		if code, _, err := task(t, "", args...); code != 2 || err == nil {
			t.Errorf("%q: %d %v, want a usage error", args, code, err)
		}
	}
	a.admin(t, "POST", "/api/dispatch/tickets/CND-1/delete", map[string]any{"opId": "d1"}, http.StatusOK)
	if code, _, err := task(t, "", "ticket"); code != 1 || err == nil || !strings.HasSuffix(err.Error(), "(no_ticket)") {
		t.Fatalf("after the delete: %d %v", code, err)
	}
	if code, _, err := task(t, "", "ticket", "comment", "late"); code != 1 || err == nil || !strings.HasSuffix(err.Error(), "(no_ticket)") {
		t.Fatalf("a comment after the delete: %d %v", code, err)
	}
}

// conductor task ticket takes the largest reply the session's read can
// make, the largest ticket with its labels and milestone padded to the
// server's bound, through the session client's limit, and prints it
// whole; a reply past the limit is refused with words.
func TestTaskTicketPrintsTheLargestTicketWhole(t *testing.T) {
	clearConductorEnv(t)
	l := largestFor(t)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/sessions/s1/ticket", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(l.session) })
	mux.HandleFunc("GET /api/sessions/s2/ticket", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(bytes.Repeat([]byte(" "), maxSessionReply+1))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	inSessionOf(t, srv.URL, "s1", "agent-tok")
	code, out, err := task(t, "", "ticket")
	if code != 0 || err != nil {
		t.Fatalf("task ticket: %d %v", code, err)
	}
	checkWhole(t, out, l.view, l.labels, l.milestone)
	inSessionOf(t, srv.URL, "s2", "agent-tok")
	if code, _, err := task(t, "", "ticket"); code != 1 || err == nil || err.Error() != "task: the server's reply is larger than 4 MiB" {
		t.Fatalf("a reply past the limit: %d %v", code, err)
	}
}

// A comment made whose reply carries no comment, the server unable to
// read it back after its commit (comment null beside a done receipt), is
// reported made, without a number it does not have.
func TestTaskTicketCommentWithoutTheCommentRead(t *testing.T) {
	clearConductorEnv(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/sessions/s1/ticket/comments" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"receipt":{"opId":"o1","intent":"comment.add","status":"done","rev":1,"id":"c1"},"comment":null}`)
	}))
	t.Cleanup(srv.Close)
	inSessionOf(t, srv.URL, "s1", "agent-tok")
	if code, out, err := task(t, "", "ticket", "comment", "seen"); code != 0 || err != nil || out != "commented on your ticket\n" {
		t.Fatalf("a comment with no comment read: %d %v %q", code, err, out)
	}
}

// conductor task ticket in an attempt of a run launched from its ticket
// (Program item DS2, PR-13): what it was launched at comes first, the
// revision, the plan revision and where the package is, unchanged since;
// once the ticket's description is edited and a comment added, what
// changed since, and that the run follows the ticket as launched; then
// the ticket as it is now.
func TestTaskTicketSaysWhatItWasLaunchedAt(t *testing.T) {
	a := newPlannedAPI(t)
	launchedRev := a.ticket(t, "CND-1").Rev
	_, sid, token := a.launched(t)
	inSessionOf(t, a.hs.URL, sid, token)
	code, out, err := task(t, "", "ticket")
	head := fmt.Sprintf("As launched: CND-1 at revision %d, plan revision 1, in .conductor/ticket.md (the package: .conductor/package.json, the attachments in .conductor/attachments/).", launchedRev)
	follows := " Your run follows the ticket as launched: a change that matters to your work is a person's to decide, so tell them (ticket_comment, or task_blocked when it stops you), never act on it alone.\n\n# CND-1: Fix the login loop\n"
	if code != 0 || err != nil || !strings.HasPrefix(out, head+" It is unchanged since."+follows) || !strings.Contains(out, "## Description\n\nIt loops.\n") {
		t.Fatalf("task ticket: %d %v\n%s", code, err, out)
	}
	a.admin(t, "POST", "/api/dispatch/tickets/CND-1/edit", map[string]any{"opId": "e1", "set": map[string]any{"description": "It loops twice."}}, http.StatusOK)
	a.mustDispatch(t, "comment", "CND-1", "seen")
	now := a.ticket(t, "CND-1").Rev
	code, out, err = task(t, "", "ticket")
	if want := head + fmt.Sprintf(" Now at revision %d: the description changed; 1 comment since.", now) + follows; code != 0 || err != nil || !strings.HasPrefix(out, want) || !strings.Contains(out, "## Description\n\nIt loops twice.\n") {
		t.Fatalf("task ticket after an edit: %d %v\n%s\nwant the start\n%s", code, err, out, want)
	}
	var st sessionTicket
	if code, out, err := task(t, "", "ticket", "--json"); code != 0 || err != nil || json.Unmarshal([]byte(out), &st) != nil || st.Launch == nil || st.Launch.Rev != launchedRev || st.Launch.Plan.N != 1 ||
		st.Launch.Changed == nil || !slices.Equal(st.Launch.Changed.Fields, []string{"description"}) {
		t.Fatalf("task ticket --json: %d %v %q", code, err, out)
	}
}

// A repair's result names the person's requested changes it addressed:
// --addressed ID[=NOTE], repeatable, or addressed in --file, and the MCP
// tool task_result takes addressed in its schema and sends it as given.
// --addressed with --file, or with no id, is a usage error.
func TestTaskResultAddressed(t *testing.T) {
	srv, seen := fakeTaskServer(t)
	inSession(t, srv)
	code, out, err := task(t, "", "result", "--summary", "renamed; the retry is for the race", "--addressed", "0123456789abcdef=renamed the field = n", "--addressed", " fedcba9876543210 ")
	if code != 0 || err != nil || out != "submitted: task build is verifying\n" {
		t.Fatalf("result: %d %v %q", code, err, out)
	}
	b, _ := json.Marshal((*seen)[0]["body"].(map[string]any)["addressed"])
	if string(b) != `[{"id":"0123456789abcdef","note":"renamed the field = n"},{"id":"fedcba9876543210"}]` {
		t.Fatalf("addressed: %s", b)
	}
	if code, _, err := task(t, `{"summary":"x","addressed":[{"id":"0123456789abcdef","note":"done"}]}`, "result", "--file", "-"); code != 0 || err != nil {
		t.Fatalf("from the file: %d %v", code, err)
	}
	if b, _ := json.Marshal((*seen)[1]["body"].(map[string]any)["addressed"]); string(b) != `[{"id":"0123456789abcdef","note":"done"}]` {
		t.Fatalf("addressed from the file: %s", b)
	}
	for _, args := range [][]string{
		{"result", "--file", "-", "--addressed", "0123456789abcdef"},
		{"result", "--summary", "x", "--addressed", "=a note with no id"},
	} {
		if code, _, err := task(t, `{"summary":"x"}`, args...); code != 2 || err == nil {
			t.Errorf("%q: exit %d %v, want 2", args, code, err)
		}
	}
	if n := len(*seen); n != 2 {
		t.Fatalf("%d requests after the usage errors, want 2", n)
	}
	// The MCP tool: its schema names addressed, and a call sends it.
	env := sessionEnv(srv.URL, "s1", "agent-tok")
	replies := mcpRun(t, env, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"task_result","arguments":{"summary":"did it","addressed":[{"id":"0123456789abcdef","note":"renamed"}]}}}`)
	tools, _ := replies[0]["result"].(map[string]any)["tools"].([]any)
	var schema map[string]any
	for _, tl := range tools {
		if m := tl.(map[string]any); m["name"] == "task_result" {
			schema, _ = m["inputSchema"].(map[string]any)
		}
	}
	props, _ := schema["properties"].(map[string]any)
	addressed, _ := props["addressed"].(map[string]any)
	items, _ := addressed["items"].(map[string]any)
	if addressed["type"] != "array" || addressed["maxItems"] != 50.0 || fmt.Sprint(items["required"]) != "[id]" {
		t.Fatalf("task_result's addressed: %v", addressed)
	}
	if res, _ := replies[1]["result"].(map[string]any); res == nil || res["isError"] == true {
		t.Fatalf("the call: %v", replies[1])
	}
	if b, _ := json.Marshal((*seen)[2]["body"].(map[string]any)["addressed"]); string(b) != `[{"id":"0123456789abcdef","note":"renamed"}]` {
		t.Fatalf("the tool's addressed: %s", b)
	}
}
