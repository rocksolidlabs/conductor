package api

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/dispatch"
)

// keepBodyOf is a keep's body, under an id of its own.
func keepBodyOf(folder, words string, more map[string]any) map[string]any {
	b := map[string]any{"opId": opID(), "folder": folder, "words": words}
	for k, v := range more {
		b[k] = v
	}
	return b
}

// kept keeps the words and gives the ticket's and the project's keys, and
// whether the project was made.
func (e *testEnv) kept(t *testing.T, body map[string]any) (ticket, project string, made bool) {
	t.Helper()
	out := e.expect(t, "POST", "/api/dispatch/keep", body, http.StatusCreated, "")
	p := entityOf(t, out, "project")
	return entityOf(t, out, "ticket")["key"].(string), p["key"].(string), p["made"].(bool)
}

// keepsAt reads where work kept in folder goes.
func (e *testEnv) keepsAt(t *testing.T, folder string) map[string]any {
	t.Helper()
	return e.expect(t, "GET", "/api/dispatch/keep?folder="+url.QueryEscape(folder), nil, http.StatusOK, "")
}

// projectKeys is every project's key, joined.
func (e *testEnv) projectKeys(t *testing.T) string {
	t.Helper()
	page, err := e.srv.dispatch.Projects(t.Context(), true, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	keys := []string{}
	for _, p := range page.Projects {
		keys = append(keys, p.Key)
	}
	return strings.Join(keys, " ")
}

// dirs makes folders under the test's root.
func (e *testEnv) dirs(t *testing.T, names ...string) []string {
	t.Helper()
	out := []string{}
	for _, n := range names {
		dir := filepath.Join(e.root, n)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		out = append(out, dir)
	}
	return out
}

// A folder's project takes the ticket, from inside the folder too in one
// repository; a folder with none gets one named for it. Nothing is started.
func TestKeepWritesATicketOfTheFoldersProject(t *testing.T) {
	p := newPlanTest(t, nil)
	sub := p.dirs(t, "repo/web")[0]
	other := filepath.Join(p.root, "shop-api")
	planRepo(t, other)
	if key, project, made := p.kept(t, keepBodyOf(sub, "Cart total\nIt is wrong with a coupon.\nSee the test.", nil)); key != "CND-2" || project != "CND" || made {
		t.Fatalf("inside the project's folder: %s %s %v", key, project, made)
	}
	tv := entityOf(t, p.expect(t, "GET", "/api/dispatch/tickets/CND-2", nil, http.StatusOK, ""), "ticket")
	if tv["title"] != "Cart total" || tv["description"] != "It is wrong with a coupon.\nSee the test." || tv["status"] != dispatch.TicketBacklog {
		t.Fatalf("the ticket: %v", tv)
	}
	if at := p.keepsAt(t, sub); entityOf(t, at, "project")["key"] != "CND" || at["letters"] != nil || at["free"] != nil {
		t.Fatalf("the read of a folder with a project: %v", at)
	}
	if at := p.keepsAt(t, other); at["project"] != nil || at["letters"] != "SA" {
		t.Fatalf("the read of a folder with none: %v", at)
	}
	if key, _, made := p.kept(t, keepBodyOf(other, "one", nil)); key != "SA-1" || !made {
		t.Fatalf("a folder with none: %s %v", key, made)
	}
	if key, _, made := p.kept(t, keepBodyOf(other, "two", nil)); key != "SA-2" || made {
		t.Fatalf("the next there: %s %v", key, made)
	}
	if at := p.keepsAt(t, other); entityOf(t, at, "project")["name"] != "shop-api" {
		t.Fatalf("the project made: %v", at)
	}
	if n := len(p.srv.registry.List()); n != 0 {
		t.Fatalf("%d sessions after a keep", n)
	}
	if runs := p.expect(t, "GET", "/api/runs", nil, http.StatusOK, "")["runs"].([]any); len(runs) != 0 {
		t.Fatalf("runs after a keep: %v", runs)
	}
}

// One press is one ticket, however often it is sent; its id with other
// words is a conflict.
func TestKeepSentTwiceMakesOneTicket(t *testing.T) {
	t.Parallel()
	e := dispatchEnv(t)
	dir := e.dirs(t, "shop-web")[0]
	body := keepBodyOf(dir, "Cart total", nil)
	keys := make([]string, 4)
	var wg sync.WaitGroup
	for i := range keys {
		wg.Go(func() {
			_, _, out := e.call(t, "POST", "/api/dispatch/keep", body)
			keys[i] = fmt.Sprint(out["ticket"])
		})
	}
	wg.Wait()
	for _, k := range keys {
		if k != keys[0] || !strings.Contains(k, "SW-1") {
			t.Fatalf("at once: %q", keys)
		}
	}
	if key, _, _ := e.kept(t, body); key != "SW-1" || e.projectKeys(t) != "SW" {
		t.Fatalf("again: %s of %s", key, e.projectKeys(t))
	}
	body["words"] = "something else"
	e.expect(t, "POST", "/api/dispatch/keep", body, http.StatusConflict, "op_conflict")
	if at, err := e.srv.dispatch.Project(t.Context(), "SW"); err != nil || at.Project.Cwd != dir {
		t.Fatalf("the project: %+v %v", at.Project, err)
	}
}

// The letters given are the key's; taken or no key, nothing is made. A
// project that names no folder is offered, and takes the folder when named.
func TestKeepTakesTheLettersOrAFreeProject(t *testing.T) {
	t.Parallel()
	e := dispatchEnv(t)
	d := e.dirs(t, "shop", "shop/inner", "books", "notes")
	e.newDispatchProject(t, "FREE", map[string]any{"name": "Ideas"})
	e.newDispatchProject(t, "BOO", nil)
	e.expect(t, "POST", "/api/dispatch/projects/BOO/archive", map[string]any{"opId": opID()}, http.StatusOK, "")
	if key, _, made := e.kept(t, keepBodyOf(d[0], "one", map[string]any{"letters": "SHOP"})); key != "SHOP-1" || !made {
		t.Fatalf("the letters given: %s %v", key, made)
	}
	// In no repository, a folder inside a project's is not the project's.
	if at := e.keepsAt(t, d[1]); at["project"] != nil || at["letters"] != "INN" {
		t.Fatalf("a folder inside, in no repository: %v", at)
	}
	at := e.keepsAt(t, d[2])
	free := at["free"].([]any)
	if at["letters"] != "BOO2" || len(free) != 1 || free[0].(map[string]any)["key"] != "FREE" || free[0].(map[string]any)["name"] != "Ideas" {
		t.Fatalf("the read of books: %v", at)
	}
	before := e.projectKeys(t)
	e.expect(t, "POST", "/api/dispatch/keep", keepBodyOf(d[2], "one", map[string]any{"letters": "SHOP"}), http.StatusConflict, "key_taken")
	e.expect(t, "POST", "/api/dispatch/keep", keepBodyOf(d[2], "one", map[string]any{"letters": "shop"}), http.StatusBadRequest, "invalid_request")
	e.expect(t, "POST", "/api/dispatch/keep", keepBodyOf(d[2], "one", map[string]any{"project": "NONE"}), http.StatusNotFound, "not_found")
	e.expect(t, "POST", "/api/dispatch/keep", keepBodyOf(d[2], "one", map[string]any{"project": "SHOP"}), http.StatusConflict, "invalid")
	if now := e.projectKeys(t); now != before {
		t.Fatalf("a refusal made a project: %s, was %s", now, before)
	}
	body := keepBodyOf(d[2], "one", map[string]any{"project": "FREE"})
	for range 2 {
		if key, _, made := e.kept(t, body); key != "FREE-1" || made {
			t.Fatalf("the free project: %s %v", key, made)
		}
	}
	if at := e.keepsAt(t, d[2]); entityOf(t, at, "project")["key"] != "FREE" {
		t.Fatalf("it has the folder now: %v", at)
	}
}

func TestSplitWords(t *testing.T) {
	long := strings.Repeat("words ", 50)
	for _, tc := range []struct{ words, title, description string }{
		{"one line", "one line", ""},
		{"\n  one \r\n\r\n two\n three ", "one", "two\n three"},
		{" \n\t ", "", ""},
		{"a\x00\x1bb\tc\nd\te", "ab c", "d\te"},
		{long + "end\nmore", strings.TrimSpace(strings.Repeat("words ", 33)), long + "end\nmore"},
		{strings.Repeat("é", 200) + " x", strings.Repeat("é", 200), strings.Repeat("é", 200) + " x"},
		{strings.Repeat("x", 300), strings.Repeat("x", 200), strings.Repeat("x", 300)},
	} {
		if title, description := splitWords(tc.words); title != tc.title || description != tc.description {
			t.Errorf("%.20q: %q and %q", tc.words, title, description)
		}
	}
}

// What is refused makes nothing: no words, words past a ticket's, a body
// past its bound, a field the route does not have, a folder agents may not
// use. The offer of free projects is bounded.
func TestKeepRefusalsAndBounds(t *testing.T) {
	t.Parallel()
	e := dispatchEnv(t)
	dir := e.dirs(t, "shop")[0]
	for name, tc := range map[string]struct {
		body   map[string]any
		status int
		code   string
	}{
		"only spaces":       {keepBodyOf(dir, " \n ", nil), http.StatusBadRequest, "invalid_request"},
		"words too long":    {keepBodyOf(dir, "x\n"+strings.Repeat("y", dispatch.MaxTicketDescription+1), nil), http.StatusRequestEntityTooLarge, "bound"},
		"a body too long":   {keepBodyOf(dir, strings.Repeat("y", maxKeepBody), nil), http.StatusRequestEntityTooLarge, "bound"},
		"an unknown field":  {keepBodyOf(dir, "x", map[string]any{"agent": "claude"}), http.StatusBadRequest, "invalid_request"},
		"no folder there":   {keepBodyOf(filepath.Join(dir, "gone"), "x", nil), http.StatusBadRequest, "invalid_cwd"},
		"a folder not ours": {keepBodyOf("/", "x", nil), http.StatusBadRequest, "invalid_cwd"},
	} {
		if status, data, out := e.call(t, "POST", "/api/dispatch/keep", tc.body); status != tc.status || errorCode(out) != tc.code {
			t.Errorf("%s: %d %.200s", name, status, data)
		}
	}
	e.expect(t, "GET", "/api/dispatch/keep?folder=%2F", nil, http.StatusBadRequest, "invalid_cwd")
	if keys := e.projectKeys(t); keys != "" {
		t.Fatalf("a refusal made %s", keys)
	}
	// At the description's bound, every character doubled by escaping.
	e.kept(t, keepBodyOf(dir, "x\n"+strings.Repeat("\n\"", dispatch.MaxTicketDescription/2-1)+"zz", nil))
	done := doneOf(t)
	for i := range maxKeepFree + 1 {
		done(e.srv.dispatch.CreateProject(t.Context(), adminOp(""), dispatch.NewProject{Key: fmt.Sprintf("F%d", i+100), Name: strings.Repeat("<", dispatch.MaxProjectName)}))
	}
	status, data, out := e.call(t, "GET", "/api/dispatch/keep?folder="+url.QueryEscape(e.root), nil)
	if n := len(out["free"].([]any)); status != http.StatusOK || n != maxKeepFree || len(data) > 64<<10-6*4096 {
		t.Fatalf("%d: %d projects offered in %d bytes", status, n, len(data))
	}
}

// Without Dispatch's store both routes say so.
func TestKeepWithoutDispatch(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t, nil)
	// Given back before the server ends, which closes it.
	ds := e.srv.dispatch
	e.srv.dispatch = nil
	t.Cleanup(func() { e.srv.dispatch = ds })
	e.expect(t, "POST", "/api/dispatch/keep", keepBodyOf(e.root, "x", nil), http.StatusServiceUnavailable, "dispatch_unavailable")
	e.expect(t, "GET", "/api/dispatch/keep", nil, http.StatusServiceUnavailable, "dispatch_unavailable")
}
