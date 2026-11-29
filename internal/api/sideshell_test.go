package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/rocksolidlabs/conductor/internal/config"
	"github.com/rocksolidlabs/conductor/internal/proto"
	"github.com/rocksolidlabs/conductor/internal/session"
)

// shellStub is the side shell the tests start: an interactive bash that
// reads no file of the person's and writes no history, behind a script whose name no other part of
// a test prints, so that a listing that holds the name holds the shell.
func shellStub(t *testing.T, e *testEnv) string {
	t.Helper()
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not here")
	}
	p := filepath.Join(t.TempDir(), "sideshell-stub")
	// No history either: a bash that saved its own would write it under
	// the HOME of whoever runs the tests.
	script := "#!/bin/sh\nexec " + bash + " --norc --noprofile +o history -i\n"
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	e.srv.shells.argv = func() []string { return []string{p} }
	return p
}

// startShell asks for id's side shell as the operator and returns the answer.
func (e *testEnv) startShell(t *testing.T, id string) map[string]any {
	t.Helper()
	resp, out := e.do("POST", "/api/sessions/"+id+"/shell", adminToken, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("start the shell: %d %v", resp.StatusCode, out)
	}
	return out
}

// dialShell opens id's side shell's socket with token.
func dialShell(t *testing.T, e *testEnv, id, token string) *wsClient {
	t.Helper()
	url := strings.Replace(e.http.URL, "http://", "ws://", 1) + "/ws/sessions/" + id + "/shell?token=" + token
	ctx, cancel := context.WithTimeout(context.Background(), testWait)
	defer cancel()
	c, _, err := websocket.Dial(ctx, url, nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	c.SetReadLimit(proto.MaxFrame)
	t.Cleanup(func() { c.CloseNow() })
	return &wsClient{t: t, c: c}
}

// shellPrinted reads w's output until what the shell printed matches re,
// within testWait, and returns the match's groups.
func (w *wsClient) shellPrinted(re *regexp.Regexp) []string {
	w.t.Helper()
	var acc []byte
	deadline := time.Now().Add(testWait)
	for {
		if m := re.FindSubmatch(printed(acc)); m != nil {
			out := make([]string, len(m))
			for i := range m {
				out[i] = string(m[i])
			}
			return out
		}
		ctx, cancel := context.WithDeadline(context.Background(), deadline)
		_, data, err := w.c.Read(ctx)
		cancel()
		if err != nil {
			w.t.Fatalf("waiting for %s: %v (have %q)", re, err, acc)
		}
		if f, err := proto.Decode(data); err == nil && (f.Type == proto.TypeOutput || f.Type == proto.TypeScrollback) {
			acc = append(acc, f.Payload...)
		}
	}
}

// closeCode reads w until the server closes it, within testWait, and
// returns the code.
func (w *wsClient) closeCode() websocket.StatusCode {
	w.t.Helper()
	deadline := time.Now().Add(testWait)
	for {
		ctx, cancel := context.WithDeadline(context.Background(), deadline)
		_, _, err := w.c.Read(ctx)
		cancel()
		if err != nil {
			return websocket.CloseStatus(err)
		}
	}
}

// gone reports whether pid is no process any more, or one that has exited
// and waits to be reaped.
func gone(pid int) bool {
	if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
		return true
	}
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	i := bytes.LastIndexByte(b, ')')
	return i >= 0 && i+2 < len(b) && (b[i+2] == 'Z' || b[i+2] == 'X')
}

// A side shell starts in its owner's folder, as its owner's own folder
// (opened through the one the owner holds: a folder put at its path since
// is not it), with the environment the server gives a terminal (a variable
// its envPassthrough names is in it) and nothing of Conductor's, named there
// or not; asked again it is the same one, and it goes on with no viewer and
// replays what it printed meanwhile.
func TestASideShellStartsInItsOwnersFolderAndIsOneForItsOwner(t *testing.T) {
	t.Setenv("SHOP_API_REGION", "passed-through")
	t.Setenv("CONDUCTOR_SHOP_SECRET", "never-passed")
	e := newTestEnv(t, func(c *config.Config) {
		c.EnvPassthrough = []string{"SHOP_API_REGION", "CONDUCTOR_SHOP_SECRET"}
	})
	shellStub(t, e)
	dir := filepath.Join(e.root, "shop-api")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "MARK-OWNERS"), nil, 0o644)
	resp, out := e.do("POST", "/api/sessions", adminToken, map[string]any{"agentId": "cat", "cwd": dir})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("launch: %d %v", resp.StatusCode, out)
	}
	id := out["id"].(string)
	t.Cleanup(func() {
		if d, ok := e.srv.registry.Get(id); ok {
			_ = d.Stop(context.Background())
		}
	})
	// The folder's path names another folder now: the shell starts in
	// the owner's, which moved.
	if err := os.Rename(dir, dir+"-moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "MARK-STRANGER"), nil, 0o644)
	if runtime.GOOS != "linux" {
		// Elsewhere a process starts by the folder's path, checked to
		// still name the folder (ext.TerminalSpec): a path that names
		// another folder starts nothing. With the folder back at its
		// path, the shell starts in it.
		if resp, out := e.do("POST", "/api/sessions/"+id+"/shell", adminToken, nil); resp.StatusCode != http.StatusBadGateway || errorCode(out) != "start_failed" {
			t.Fatalf("a shell asked for while the folder's path names another: %d %v", resp.StatusCode, out)
		}
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(dir+"-moved", dir); err != nil {
			t.Fatal(err)
		}
	}
	if a := e.startShell(t, id); a["started"] != true || a["cols"] != float64(80) || a["rows"] != float64(24) {
		t.Fatalf("the first ask: %v", a)
	}
	w := dialShell(t, e, id, adminToken)
	w.hello(100, 30)
	welcome := w.expectControl(proto.CtlWelcome)
	if welcome["sessionId"] != id || welcome["role"] != "control" || welcome["fileView"] != false || welcome["fileEdit"] != nil || welcome["cwd"] != nil || welcome["decisions"] != nil {
		t.Fatalf("the welcome: %v", welcome)
	}
	w.send(proto.Encode(proto.TypeInput, []byte("ls; echo \"T=${CONDUCTOR_NOTIFY_TOKEN:-none} S=${CONDUCTOR_SESSION_ID:-none} A=${CONDUCTOR_AGENT:-none} C=${CONDUCTOR_SHOP_SECRET:-none} P=${SHOP_API_REGION:-none}\"\n")))
	got := w.shellPrinted(regexp.MustCompile(`(MARK-[A-Z]+)\n(?s:.*)T=(\S+) S=(\S+) A=(\S+) C=(\S+) P=(\S+)\n`))
	if got[1] != "MARK-OWNERS" {
		t.Fatalf("the shell started in %s's folder", got[1])
	}
	if got[2] != "none" || got[3] != "none" || got[4] != "none" || got[5] != "none" {
		t.Fatalf("Conductor's variables reached the shell: %q", got[2:6])
	}
	if got[6] != "passed-through" {
		t.Fatalf("a variable the server's envPassthrough names: the shell has %q", got[6])
	}
	// Asked again: the one that runs.
	if a := e.startShell(t, id); a["started"] != false || a["cols"] != float64(100) || a["rows"] != float64(30) {
		t.Fatalf("the second ask: %v", a)
	}
	// No viewer: it goes on, and replays to the next.
	w.send(proto.Encode(proto.TypeInput, []byte("(sleep 0.3; printf 'WHILE-%s\\n' AWAY) &\n")))
	w.c.Close(websocket.StatusNormalClosure, "bye")
	until(t, "the shell printed while nobody watched", func() bool {
		e.srv.shells.mu.Lock()
		sh := e.srv.shells.by[id]
		e.srv.shells.mu.Unlock()
		return sh != nil && strings.Contains(sh.local.LastLine(), "WHILE-AWAY")
	})
	again := dialShell(t, e, id, adminToken)
	again.hello(100, 30)
	again.shellPrinted(regexp.MustCompile(`WHILE-AWAY`))
}

// A side shell is the operator's alone: a share link of every grant, a
// run's decision link, a host's token, the owner's own agent token and no
// token are each answered on both routes exactly as for a session that
// does not exist, whether a shell runs or not; and nothing a link or the
// operator reads of the sessions says one runs.
func TestASideShellIsTheOperatorsAlone(t *testing.T) {
	e := readyEnv(t, nil)
	e.gitRepo(t)
	// Every refusal here is one of many: the rate limit is not what is
	// tested (it answers 429 to them all alike, before anything else).
	e.srv.limiter = newRateLimiter(1e6, 1e6)
	stub := shellStub(t, e)
	id := e.createSession("cat")
	other := e.createSession("cat")
	tokens := map[string]string{"none": "", "a wrong one": "not-a-token", "host": "test-host-token", "agent": e.agentToken(id)}
	for _, l := range []struct {
		name string
		body map[string]any
	}{{"view", map[string]any{"role": "view"}}, {"control", map[string]any{"role": "control"}}, {"decide", map[string]any{"role": "control", "decide": true}}} {
		resp, out := e.do("POST", "/api/sessions/"+id+"/links", adminToken, l.body)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("link %s: %d %v", l.name, resp.StatusCode, out)
		}
		tokens["a "+l.name+" link"] = out["token"].(string)
	}
	run, release, err := e.srv.runs.LaunchNamed(t.Context(), managedCrew(e.root), "")
	release()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.do("POST", "/api/runs/"+run.ID+"/stop", adminToken, nil) })
	member := runningAttempt(t, e, run.ID, "build", 1)["sessionId"].(string)
	_, runTok := e.decisionLink(t, "/api/runs/"+run.ID+"/links", "phone", 0)
	tokens["a run's link"] = runTok

	// What the sessions say, before any shell runs.
	before := map[string]string{}
	read := func(tok string) string {
		var b strings.Builder
		for _, path := range []string{"/api/sessions", "/api/sessions/" + id, "/api/sessions/" + member} {
			resp, _ := e.do("GET", path, tok, nil)
			b.WriteString(path + " " + strconv.Itoa(resp.StatusCode) + "\n")
		}
		return b.String()
	}
	for name, tok := range tokens {
		before[name] = read(tok)
	}
	events := e.sse(t)
	listed := len(e.srv.registry.List())
	e.startShell(t, id)
	e.startShell(t, member)

	refusal := func(tok, path string) (int, string) {
		req, _ := http.NewRequest("POST", e.http.URL+path, nil)
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		resp, err := e.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	for name, tok := range tokens {
		for _, owner := range []string{id, member} {
			code, body := refusal(tok, "/api/sessions/"+owner+"/shell")
			noneCode, noneBody := refusal(tok, "/api/sessions/no-such-session/shell")
			idleCode, idleBody := refusal(tok, "/api/sessions/"+other+"/shell")
			if code != http.StatusUnauthorized || code != noneCode || body != noneBody || code != idleCode || body != idleBody {
				t.Errorf("%s: a running shell %d %s; no session %d %s; no shell %d %s", name, code, body, noneCode, noneBody, idleCode, idleBody)
			}
			for _, target := range []string{owner, "no-such-session", other} {
				w := dialShell(t, e, target, tok)
				w.hello(80, 24)
				if c := w.closeCode(); c != proto.CloseUnauthorized {
					t.Errorf("%s at %s's shell socket: closed %d, want %d", name, target, c, proto.CloseUnauthorized)
				}
			}
		}
		if after := read(tok); after != before[name] {
			t.Errorf("%s reads the sessions otherwise once a shell runs:\n%s\nwas\n%s", name, after, before[name])
		}
	}
	// No listing, no count, no event names it.
	for _, path := range []string{"/api/sessions", "/api/sessions/" + id, "/api/sessions/" + member} {
		req, _ := http.NewRequest("GET", e.http.URL+path, nil)
		req.Header.Set("Authorization", "Bearer "+adminToken)
		resp, err := e.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if bytes.Contains(b, []byte(stub)) || bytes.Contains(b, []byte("sideshell-stub")) {
			t.Errorf("%s names the shell: %s", path, b)
		}
	}
	if n := len(e.srv.registry.List()); n != listed {
		t.Errorf("the registry holds %d sessions with the shells running, %d before", n, listed)
	}
	drain := time.After(500 * time.Millisecond)
	for {
		select {
		case ev := <-events:
			if strings.Contains(ev, "sideshell-stub") {
				t.Fatalf("an event names the shell: %s", ev)
			}
			continue
		case <-drain:
		}
		break
	}
}

// endJobAtCleanup ends pid, a job a test's shell printed, when the test is
// over, unless it has gone: registered as soon as the pid is read, before
// anything can fail.
func endJobAtCleanup(t *testing.T, pid int) {
	t.Helper()
	if pid <= 0 {
		t.Fatalf("no pid read: %d", pid)
	}
	t.Cleanup(func() {
		if !gone(pid) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
}

// printedPID reads the number the shell printed after name= .
func (w *wsClient) printedPID(t *testing.T, name string) int {
	t.Helper()
	pid, _ := strconv.Atoi(w.shellPrinted(regexp.MustCompile(name + `=(\d+)\n`))[1])
	endJobAtCleanup(t, pid)
	return pid
}

// shellWithJobs starts id's shell and in it an ordinary background job and
// one started with nohup, and returns the shell's pid and the jobs'.
func shellWithJobs(t *testing.T, e *testEnv, id string) (w *wsClient, leader, job, kept int) {
	t.Helper()
	e.startShell(t, id)
	w = dialShell(t, e, id, adminToken)
	w.hello(80, 24)
	w.send(proto.Encode(proto.TypeInput, []byte("echo \"SH=$$\"\n")))
	leader = w.printedPID(t, "SH")
	w.send(proto.Encode(proto.TypeInput, []byte("sleep 1000 & echo \"JOB=$!\"\n")))
	job = w.printedPID(t, "JOB")
	// The nohup job says its pid once nohup has set the hang-up aside (it
	// writes after nohup has run it): the shell's $! comes before that,
	// and a hang-up in between would end it as any job.
	pidFile := filepath.Join(t.TempDir(), "kept.pid")
	w.send(proto.Encode(proto.TypeInput, []byte("nohup /bin/sh -c 'echo $$ > "+pidFile+".new && mv "+pidFile+".new "+pidFile+" && exec sleep 1001' >/dev/null 2>&1 &\n")))
	until(t, "the nohup job said its pid", func() bool {
		b, err := os.ReadFile(pidFile)
		if err != nil {
			return false
		}
		kept, _ = strconv.Atoi(strings.TrimSpace(string(b)))
		return kept > 0
	})
	endJobAtCleanup(t, kept)
	return w, leader, job, kept
}

// A side shell ends with its owner as a closed terminal ends: the shell is
// hung up and passes the hang-up to its jobs, so an ordinary background
// job ends with it, and one started with nohup goes on after the shell has
// gone (the test then ends it). The owner ended, the shell is refused on
// both routes, as for an ended session.
func TestASideShellEndsWithItsOwnerAsAClosedTerminalDoes(t *testing.T) {
	e := newTestEnv(t, nil)
	shellStub(t, e)
	var sent []bool
	var mu sync.Mutex
	e.srv.shells.hungUp = func(ok bool) { mu.Lock(); sent = append(sent, ok); mu.Unlock() }
	id := e.createSession("cat")
	w, leader, job, kept := shellWithJobs(t, e, id)
	d, _ := e.srv.registry.Get(id)
	if err := d.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if c := w.closeCode(); c != proto.CloseSessionEnded {
		t.Fatalf("the shell's socket closed %d, want %d", c, proto.CloseSessionEnded)
	}
	until(t, "the shell and its ordinary job ended", func() bool { return gone(leader) && gone(job) })
	if gone(kept) {
		t.Fatal("the job started with nohup ended with the shell")
	}
	mu.Lock()
	if len(sent) != 1 || !sent[0] {
		t.Errorf("the hang-ups sent: %v, want one", sent)
	}
	mu.Unlock()
	resp, out := e.do("POST", "/api/sessions/"+id+"/shell", adminToken, nil)
	if resp.StatusCode != http.StatusConflict || errorCode(out) != "session_ended" {
		t.Fatalf("a shell beside an ended session: %d %v", resp.StatusCode, out)
	}
	late := dialShell(t, e, id, adminToken)
	if c := late.closeCode(); c != proto.CloseSessionEnded {
		t.Fatalf("the socket of an ended session's shell closed %d, want %d", c, proto.CloseSessionEnded)
	}
}

// exit ends the shell, the socket is told (the status, then 4410), no
// hang-up is sent to the shell that has gone, and it starts again when
// asked.
func TestASideShellsExitIsToldAndItStartsAgain(t *testing.T) {
	e := newTestEnv(t, nil)
	shellStub(t, e)
	var sent []bool
	var mu sync.Mutex
	e.srv.shells.hungUp = func(ok bool) { mu.Lock(); sent = append(sent, ok); mu.Unlock() }
	id := e.createSession("cat")
	e.startShell(t, id)
	w := dialShell(t, e, id, adminToken)
	w.hello(80, 24)
	w.send(proto.Encode(proto.TypeInput, []byte("exit\n")))
	st := w.expectControl(proto.CtlStatus)
	if st["status"] != string(session.StatusExited) {
		t.Fatalf("the status: %v", st)
	}
	if c := w.closeCode(); c != proto.CloseSessionEnded {
		t.Fatalf("closed %d, want %d", c, proto.CloseSessionEnded)
	}
	// Until it is asked again there is none.
	until(t, "the shell let go", func() bool {
		e.srv.shells.mu.Lock()
		defer e.srv.shells.mu.Unlock()
		return e.srv.shells.by[id] == nil
	})
	mu.Lock()
	if slices.Contains(sent, true) {
		t.Errorf("a hang-up was sent to a shell that had gone: %v", sent)
	}
	mu.Unlock()
	if c := dialShell(t, e, id, adminToken).closeCode(); c != proto.CloseSessionEnded {
		t.Fatalf("no shell running: closed %d, want %d", c, proto.CloseSessionEnded)
	}
	if a := e.startShell(t, id); a["started"] != true {
		t.Fatalf("the ask after exit: %v", a)
	}
	again := dialShell(t, e, id, adminToken)
	again.hello(80, 24)
	again.send(proto.Encode(proto.TypeInput, []byte("printf 'AGAIN-%s\\n' YES\n")))
	again.shellPrinted(regexp.MustCompile(`AGAIN-YES`))
}

// The server's stop ends every side shell as a closed terminal ends: an
// ordinary job ends with it, a nohup one goes on.
func TestTheServersStopEndsTheSideShells(t *testing.T) {
	e := newTestEnv(t, nil)
	shellStub(t, e)
	id := e.createSession("cat")
	w, leader, job, kept := shellWithJobs(t, e, id)
	ctx, cancel := context.WithTimeout(context.Background(), testWait)
	defer cancel()
	e.srv.Shutdown(ctx)
	until(t, "the shell and its ordinary job ended", func() bool { return gone(leader) && gone(job) })
	if gone(kept) {
		t.Fatal("the job started with nohup ended with the shell")
	}
	if c := w.closeCode(); c != websocket.StatusGoingAway && c != proto.CloseSessionEnded {
		t.Fatalf("closed %d at the server's stop", c)
	}
}

// heldStarts holds every side shell's start at its seam until released,
// and tells each one held.
type heldStarts struct {
	at      chan string
	release chan struct{}
}

func holdStarts(e *testEnv) *heldStarts {
	h := &heldStarts{at: make(chan string, 8), release: make(chan struct{})}
	e.srv.shells.beforeStart = func(id string) {
		h.at <- id
		<-h.release
	}
	return h
}

func (h *heldStarts) reached(t *testing.T) {
	t.Helper()
	select {
	case <-h.at:
	case <-time.After(testWait):
		t.Fatal("no start reached its seam")
	}
}

// ask posts id's shell on a goroutine of its own; the answer comes on the
// channel.
func (e *testEnv) askShell(id string) <-chan [2]any {
	out := make(chan [2]any, 1)
	go func() {
		req, _ := http.NewRequest("POST", e.http.URL+"/api/sessions/"+id+"/shell", nil)
		req.Header.Set("Authorization", "Bearer "+adminToken)
		resp, err := e.client.Do(req)
		if err != nil {
			out <- [2]any{0, err.Error()}
			return
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		out <- [2]any{resp.StatusCode, string(b)}
	}()
	return out
}

func shellAnswerOf(t *testing.T, ch <-chan [2]any) (int, string) {
	t.Helper()
	select {
	case a := <-ch:
		code, _ := a[0].(int)
		body, _ := a[1].(string)
		return code, body
	case <-time.After(testWait + shellStartWait):
		t.Fatal("no answer")
	}
	return 0, ""
}

// Two asks at once for one owner make one shell: the second waits for the
// first's start and answers the same shell.
func TestTwoAsksAtOnceMakeOneSideShell(t *testing.T) {
	e := newTestEnv(t, nil)
	shellStub(t, e)
	id := e.createSession("cat")
	h := holdStarts(e)
	first := e.askShell(id)
	h.reached(t)
	second := e.askShell(id)
	// The second is waiting for the first's start, which no other ask
	// holds up: another owner's start goes on meanwhile.
	other := e.createSession("cat")
	third := e.askShell(other)
	h.reached(t)
	close(h.release)
	c1, b1 := shellAnswerOf(t, first)
	c2, b2 := shellAnswerOf(t, second)
	c3, _ := shellAnswerOf(t, third)
	if c1 != http.StatusOK || c2 != http.StatusOK || c3 != http.StatusOK {
		t.Fatalf("the answers: %d %s; %d %s; %d", c1, b1, c2, b2, c3)
	}
	if strings.Contains(b1, `"started":true`) == strings.Contains(b2, `"started":true`) {
		t.Fatalf("one of the two asks starts it: %s / %s", b1, b2)
	}
	select {
	case id := <-h.at:
		t.Fatalf("a second start for %s", id)
	default:
	}
}

// The server's stop while a start is held returns within its bound, takes
// no lock the start holds, and the start, once let go, ends what it made
// and is refused: no shell is left.
func TestTheServersStopWhileASideShellStartsLeavesNone(t *testing.T) {
	e := newTestEnv(t, nil)
	shellStub(t, e)
	id := e.createSession("cat")
	h := holdStarts(e)
	ask := e.askShell(id)
	h.reached(t)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	stopped := make(chan struct{})
	go func() { e.srv.closeSideShells(ctx); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(testWait):
		t.Fatal("the stop waited for the held start past its bound")
	}
	close(h.release)
	if code, body := shellAnswerOf(t, ask); code != http.StatusBadGateway || !strings.Contains(body, "start_failed") {
		t.Fatalf("a start that completed after the stop began: %d %s", code, body)
	}
	e.srv.shells.mu.Lock()
	n, m := len(e.srv.shells.by), len(e.srv.shells.starting)
	e.srv.shells.mu.Unlock()
	if n != 0 || m != 0 {
		t.Fatalf("left: %d shells, %d starts", n, m)
	}
}

// An owner that ends while its shell's start is held gets none: the start
// ends what it made and is refused as for an ended session.
func TestAnOwnerThatEndsWhileItsShellStartsGetsNone(t *testing.T) {
	e := newTestEnv(t, nil)
	shellStub(t, e)
	id := e.createSession("cat")
	h := holdStarts(e)
	ask := e.askShell(id)
	h.reached(t)
	d, _ := e.srv.registry.Get(id)
	if err := d.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	close(h.release)
	if code, body := shellAnswerOf(t, ask); code != http.StatusConflict || !strings.Contains(body, "session_ended") {
		t.Fatalf("a shell whose owner ended as it started: %d %s", code, body)
	}
	e.srv.shells.mu.Lock()
	n := len(e.srv.shells.by)
	e.srv.shells.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d shells left", n)
	}
}

// What the routes do not take: a body past its bound, an unknown field, a
// size out of range; on the socket, any frame but keys, a resize and a
// ping, and a resize out of range. Sessions that have no shell here: none
// of that id, an ended one, a hosted one, one on another Runtime.
func TestASideShellTakesWhatItNamesAlone(t *testing.T) {
	e := newTestEnv(t, nil)
	shellStub(t, e)
	id := e.createSession("cat")
	for _, c := range []struct {
		body any
		code int
		err  string
	}{
		{map[string]any{"cols": 80, "rows": 24, "shell": "/bin/zsh"}, http.StatusBadRequest, "invalid_request"},
		{map[string]any{"cols": 0, "rows": 24}, http.StatusBadRequest, "invalid_request"},
		{map[string]any{"cols": 501, "rows": 24}, http.StatusBadRequest, "invalid_request"},
		{map[string]any{"cols": 80, "rows": 24, "pad": strings.Repeat("x", maxShellBody)}, http.StatusRequestEntityTooLarge, "bound"},
	} {
		resp, out := e.do("POST", "/api/sessions/"+id+"/shell", adminToken, c.body)
		if resp.StatusCode != c.code || errorCode(out) != c.err {
			t.Errorf("%v: %d %v, want %d %s", c.body, resp.StatusCode, out, c.code, c.err)
		}
	}
	// The app's copies of the route's bound and refusal are these.
	src, err := os.ReadFile("../../web/app/utils/protocol.ts")
	if err != nil {
		t.Fatal(err)
	}
	if m := regexp.MustCompile(`(?m)^export const MAX_SIDE_SHELL_BODY = (\d+)$`).FindSubmatch(src); m == nil || string(m[1]) != strconv.Itoa(maxShellBody) {
		t.Fatalf("protocol.ts's MAX_SIDE_SHELL_BODY is not %d: %q", maxShellBody, m)
	}
	if !bytes.Contains(src, []byte("export const ERR_SHELL_NOT_HERE = '"+errShellNotHere.Code+"'")) {
		t.Fatalf("protocol.ts's ERR_SHELL_NOT_HERE is not %q", errShellNotHere.Code)
	}
	if a := e.startShell(t, id); a["started"] != true {
		t.Fatalf("the shell: %v", a)
	}
	for name, frame := range map[string][]byte{
		"nvim_open":  proto.MustControl(map[string]any{"t": proto.CtlNvimOpen, "reqId": "r1", "path": "x"}),
		"file_get":   proto.MustControl(map[string]any{"t": proto.CtlFileGet, "reqId": "r1", "path": "x"}),
		"chat":       proto.MustControl(map[string]any{"t": "chat", "text": "hi"}),
		"submit":     proto.MustControl(map[string]any{"t": "submit", "text": "ls"}),
		"file write": proto.Encode(proto.TypeFileWrite, []byte("x")),
		"decide":     proto.Encode(proto.TypeDecide, []byte("{}")),
	} {
		w := dialShell(t, e, id, adminToken)
		w.hello(80, 24)
		w.expectControl(proto.CtlWelcome)
		w.send(frame)
		if m := w.expectControl(proto.CtlError); m["code"] != proto.ErrCodeBadFrame {
			t.Errorf("%s: %v", name, m)
		}
		if c := w.closeCode(); c != proto.CloseProtocolError {
			t.Errorf("%s: closed %d, want %d", name, c, proto.CloseProtocolError)
		}
	}
	w := dialShell(t, e, id, adminToken)
	w.hello(80, 24)
	w.expectControl(proto.CtlWelcome)
	w.send(proto.MustControl(proto.Resize{T: proto.CtlResize, Cols: 0, Rows: 24}))
	if m := w.expectControl(proto.CtlError); m["code"] != proto.ErrCodeBadFrame {
		t.Fatalf("a resize out of range: %v", m)
	}
	w.send(proto.MustControl(proto.Ping{T: proto.CtlPing, TS: 7}))
	if m := w.expectControl(proto.CtlPong); m["ts"] != float64(7) {
		t.Fatalf("the pong: %v", m)
	}

	// No such session.
	if resp, out := e.do("POST", "/api/sessions/no-such/shell", adminToken, nil); resp.StatusCode != http.StatusNotFound || errorCode(out) != "not_found" {
		t.Fatalf("no such session: %d %v", resp.StatusCode, out)
	}
	if c := dialShell(t, e, "no-such", adminToken).closeCode(); c != proto.CloseNotFound {
		t.Fatalf("no such session's socket: %d", c)
	}
	// Ended.
	ended := e.createSession("exit")
	until(t, "the session ended", func() bool {
		d, ok := e.srv.registry.Get(ended)
		return ok && d.Info().Status.Ended()
	})
	if resp, out := e.do("POST", "/api/sessions/"+ended+"/shell", adminToken, nil); resp.StatusCode != http.StatusConflict || errorCode(out) != "session_ended" {
		t.Fatalf("an ended session: %d %v", resp.StatusCode, out)
	}
	// Hosted, from another machine.
	host := dialFakeHost(t, e, "hosted-agent-token")
	if resp, out := e.do("POST", "/api/sessions/"+host.sessionID+"/shell", adminToken, nil); resp.StatusCode != http.StatusConflict || errorCode(out) != "shell_not_here" {
		t.Fatalf("a hosted session: %d %v", resp.StatusCode, out)
	}
	if c := dialShell(t, e, host.sessionID, adminToken).closeCode(); c != proto.CloseSessionEnded {
		t.Fatalf("a hosted session's shell socket: %d", c)
	}
	// On another Runtime (createLocalSession marks it so).
	away := e.createSession("cat")
	e.srv.shells.elsewhere.Store(away, struct{}{})
	if resp, out := e.do("POST", "/api/sessions/"+away+"/shell", adminToken, nil); resp.StatusCode != http.StatusConflict || errorCode(out) != "shell_not_here" {
		t.Fatalf("a session elsewhere: %d %v", resp.StatusCode, out)
	}
}

// Nothing a side shell prints is recorded: not in the owner's activity or
// screen, not in an event or a webhook's delivery, and nowhere in the
// server's data (its history among it) once it has stopped.
func TestNothingASideShellPrintsIsRecorded(t *testing.T) {
	hooks := make(chan []byte, 64)
	rcv := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		select {
		case hooks <- b:
		default:
		}
	})}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go rcv.Serve(ln)
	t.Cleanup(func() { rcv.Close() })
	e := newTestEnv(t, func(c *config.Config) {
		c.Webhooks = []config.Webhook{{URL: "http://" + ln.Addr().String() + "/hook", Events: []string{"needs_input", "done", "error"}, AllowPrivate: true}}
	})
	if !e.srv.recording() {
		t.Fatal("the server records no history here: the test would prove nothing")
	}
	shellStub(t, e)
	// The owner is a shell too, whose own notification is a control: it
	// is kept where the server keeps what a session says (its activity,
	// an event, a webhook, its record), so the looks below look where a
	// leak would land.
	id := e.createSession("sh")
	events := e.sse(t)
	ow := dialViewer(t, e, id, adminToken)
	ow.hello(80, 24)
	ow.send(proto.Encode(proto.TypeInput, []byte("printf '\\033]9;OWNER-%s\\007' MARK\n")))
	until(t, "the owner's notification is its attention", func() bool {
		d, _ := e.srv.registry.Get(id)
		return strings.Contains(d.Info().Attention.Message, "OWNER-MARK")
	})
	e.startShell(t, id)
	w := dialShell(t, e, id, adminToken)
	w.hello(80, 24)
	// The marker is never typed whole: printf makes it.
	w.send(proto.Encode(proto.TypeInput, []byte("printf 'SIDE-%s-%s\\n\\a\\033]9;SIDE-%s-OSC\\007' MARK 1 MARK\n")))
	w.shellPrinted(regexp.MustCompile(`SIDE-MARK-1`))
	marker := []byte("SIDE-MARK")
	d, _ := e.srv.registry.Get(id)
	owner := d.(*session.Local)
	for _, a := range owner.Activity() {
		if strings.Contains(a.Message, "SIDE-MARK") {
			t.Fatalf("the owner's activity holds it: %+v", a)
		}
	}
	if strings.Contains(owner.LastLine(), "SIDE-MARK") {
		t.Fatalf("the owner's screen holds it: %q", owner.LastLine())
	}
	if strings.Contains(owner.Info().Attention.Message, "SIDE") {
		t.Fatalf("the shell's notification reached its owner: %+v", owner.Info().Attention)
	}
	// Ended, owner and shell, and the server stopped: what it keeps is on disk.
	if err := d.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	w.closeCode()
	ctx, cancel := context.WithTimeout(context.Background(), testWait)
	defer cancel()
	e.srv.Shutdown(ctx)
	// The owner's control reached each place; the shell's marker none.
	sawEvent, sawHook := false, false
	drain := time.After(500 * time.Millisecond)
	for done := false; !done; {
		select {
		case ev := <-events:
			sawEvent = sawEvent || strings.Contains(ev, "OWNER-MARK")
			if strings.Contains(ev, "SIDE-MARK") {
				t.Fatalf("an event holds it: %s", ev)
			}
		case b := <-hooks:
			sawHook = sawHook || bytes.Contains(b, []byte("OWNER-MARK"))
			if bytes.Contains(b, marker) {
				t.Fatalf("a webhook was sent it: %s", b)
			}
		case <-drain:
			done = true
		}
	}
	if !sawEvent || !sawHook {
		t.Fatalf("the owner's own notification: in an event %v, in a webhook %v; the looks look nowhere", sawEvent, sawHook)
	}
	kept := false
	err = filepath.WalkDir(e.srv.cfg.DataDir, func(p string, de fs.DirEntry, err error) error {
		if err != nil || de.IsDir() {
			return nil
		}
		b, rerr := os.ReadFile(p)
		kept = kept || rerr == nil && bytes.Contains(b, []byte("OWNER-MARK"))
		if rerr == nil && bytes.Contains(b, marker) {
			t.Errorf("%s holds it", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !kept {
		t.Fatal("the owner's notification is in none of the server's files: the look looks nowhere")
	}
}

// stubbornShell makes the side shell a program that ignores the hang-up
// and SIGTERM: only a SIGKILL ends it.
func stubbornShell(t *testing.T, e *testEnv) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "stubborn-shell")
	if err := os.WriteFile(p, []byte("#!/bin/sh\ntrap '' HUP TERM\nwhile :; do sleep 1; done\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	e.srv.shells.argv = func() []string { return []string{p} }
}

// shellPID is id's running shell's first process, ended by its pid when
// the test is over unless it has gone.
func (e *testEnv) shellPID(t *testing.T, id string) int {
	t.Helper()
	e.srv.shells.mu.Lock()
	sh := e.srv.shells.by[id]
	e.srv.shells.mu.Unlock()
	if sh == nil {
		t.Fatal("no shell running")
	}
	endJobAtCleanup(t, sh.pid)
	return sh.pid
}

// The server's stop whose deadline comes before the hang-up's wait ends a
// shell that ignores the hang-up and SIGTERM: by the time the stop has
// returned, the shell has been sent its SIGKILL and reaped, and none is
// left.
func TestTheServersStopEndsAStubbornSideShellAtItsDeadline(t *testing.T) {
	e := newTestEnv(t, nil)
	stubbornShell(t, e)
	id := e.createSession("cat")
	e.startShell(t, id)
	pid := e.shellPID(t, id)
	ctx, cancel := context.WithTimeout(context.Background(), shellHangupWait/10)
	defer cancel()
	stopped := make(chan struct{})
	go func() { e.srv.closeSideShells(ctx); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(shellHangupWait/10 + shellKillWait + testWait): // the stop's bound, and room for a loaded machine
		t.Fatal("the stop did not return")
	}
	if !gone(pid) {
		t.Fatal("the shell still runs once the server's stop has returned")
	}
	e.srv.shells.mu.Lock()
	n := len(e.srv.shells.by)
	e.srv.shells.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d shells left", n)
	}
}

// refusedStart holds a start refused late (its owner ended as it started)
// where it begins to end what it made: it returns that shell, and lets
// the end go on when release is closed.
func refusedStart(t *testing.T, e *testEnv) (sh *sideShell, ask <-chan [2]any, release chan struct{}) {
	t.Helper()
	id := e.createSession("cat")
	h := holdStarts(e)
	at := make(chan *sideShell, 1)
	release = make(chan struct{})
	e.srv.shells.refused = func(sh *sideShell) {
		at <- sh
		<-release
	}
	ask = e.askShell(id)
	h.reached(t)
	d, _ := e.srv.registry.Get(id)
	if err := d.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	close(h.release)
	select {
	case sh = <-at:
	case <-time.After(testWait):
		t.Fatal("the start was not refused")
	}
	endJobAtCleanup(t, sh.pid)
	return sh, ask, release
}

// The server's stop that comes while a start refused late is ending what
// it made finds that start and waits for it: it returns with nothing left.
func TestTheServersStopWaitsForARefusedStartsEnd(t *testing.T) {
	e := newTestEnv(t, nil)
	shellStub(t, e)
	sh, ask, release := refusedStart(t, e)
	found := make(chan int, 1)
	e.srv.shells.closing = func(starts, shells int) { found <- starts }
	ctx, cancel := context.WithTimeout(context.Background(), testWait)
	defer cancel()
	stopped := make(chan struct{})
	go func() { e.srv.closeSideShells(ctx); close(stopped) }()
	if n := <-found; n != 1 {
		t.Fatalf("the stop found %d starts, want the one ending what it made", n)
	}
	close(release)
	select {
	case <-stopped:
	case <-time.After(testWait + shellKillWait):
		t.Fatal("the stop did not return")
	}
	if !gone(sh.pid) {
		t.Fatal("the refused start's shell still runs once the stop has returned")
	}
	if code, body := shellAnswerOf(t, ask); code != http.StatusConflict || !strings.Contains(body, "session_ended") {
		t.Fatalf("the refused start: %d %s", code, body)
	}
	e.srv.shells.mu.Lock()
	n, m := len(e.srv.shells.by), len(e.srv.shells.starting)
	e.srv.shells.mu.Unlock()
	if n != 0 || m != 0 {
		t.Fatalf("left: %d shells, %d starts", n, m)
	}
}

// With its deadline shorter than that end's hold, the stop has the
// refused start's shell, one that ignores the hang-up and SIGTERM, sent
// its SIGKILL as soon as the end goes on, and returns with it gone.
func TestTheServersDeadlineEndsARefusedStartsStubbornShell(t *testing.T) {
	e := newTestEnv(t, nil)
	stubbornShell(t, e)
	sh, ask, release := refusedStart(t, e)
	found := make(chan int, 1)
	e.srv.shells.closing = func(starts, shells int) { found <- starts }
	ctx, cancel := context.WithTimeout(context.Background(), shellHangupWait/10)
	defer cancel()
	stopped := make(chan struct{})
	go func() { e.srv.closeSideShells(ctx); close(stopped) }()
	if n := <-found; n != 1 {
		t.Fatalf("the stop found %d starts, want the one ending what it made", n)
	}
	<-ctx.Done()
	close(release)
	select {
	case <-stopped:
	case <-time.After(shellHangupWait/10 + shellKillWait + testWait):
		t.Fatal("the stop did not return")
	}
	if !gone(sh.pid) {
		t.Fatal("the refused start's shell still runs once the stop has returned")
	}
	if code, _ := shellAnswerOf(t, ask); code != http.StatusConflict {
		t.Fatalf("the refused start: %d", code)
	}
}

// A shell's end hands its viewer what the end owed it before it lets it go:
// the status, then the session_ended error, then the close 4410. The
// viewer's writer is held, from before the exit, until its subscription
// has been closed, so the status is still queued behind a held write when
// the end lets the viewer go: a shell retired at once would drop it every
// run (#281).
func TestASideShellsEndHandsItsViewerTheStatusBeforeTheClose(t *testing.T) {
	e := newTestEnv(t, nil)
	shellStub(t, e)
	id := e.createSession("cat")
	var armed atomic.Bool
	gate, ended := make(chan struct{}), make(chan struct{})
	var endOnce sync.Once
	e.srv.shells.viewerWrite = func() {
		if !armed.Load() {
			return
		}
		select {
		case <-gate:
		case <-time.After(testWait): // a hang fails below, not here
		}
	}
	e.srv.shells.viewerClosing = func() { endOnce.Do(func() { close(ended) }) }
	e.startShell(t, id)
	w := dialShell(t, e, id, adminToken)
	w.hello(80, 24)
	w.send(proto.Encode(proto.TypeInput, []byte("printf 'READY-%s\\n' NOW\n")))
	w.shellPrinted(regexp.MustCompile(`READY-NOW`))
	// From here every write waits: the exit's echo is held being written,
	// and the end's status is queued behind it.
	armed.Store(true)
	w.send(proto.Encode(proto.TypeInput, []byte("exit\n")))
	select {
	case <-ended:
	case <-time.After(testWait):
		t.Fatal("the shell's end never closed its viewer")
	}
	close(gate)
	var got []string
	deadline := time.Now().Add(testWait)
	for {
		ctx, cancel := context.WithDeadline(context.Background(), deadline)
		_, data, err := w.c.Read(ctx)
		cancel()
		if err != nil {
			if c := websocket.CloseStatus(err); c != proto.CloseSessionEnded {
				t.Fatalf("closed %d (%v) after %v, want %d", c, err, got, proto.CloseSessionEnded)
			}
			break
		}
		f, err := proto.Decode(data)
		if err != nil || f.Type != proto.TypeControl {
			continue
		}
		var m map[string]any
		_ = json.Unmarshal(f.Payload, &m)
		switch m["t"] {
		case proto.CtlStatus:
			got = append(got, "status "+m["status"].(string))
		case proto.CtlError:
			got = append(got, "error "+m["code"].(string))
		}
	}
	if !slices.Equal(got, []string{"status " + string(session.StatusExited), "error " + proto.ErrCodeSessionEnded}) {
		t.Fatalf("what the viewer was handed before the close: %v, want the status, then session_ended", got)
	}
}

// A shell ended by its owner's end hands its viewer what that end owed it
// before it lets it go: the status (stopped: the shell was hung up and
// stopped), then the session_ended error, then the close 4410, each once.
// The viewer's writer is held on what the shell printed, from before the
// owner is stopped until its subscription has been closed, so the status
// is still queued behind a held write when the end lets the viewer go: a
// shell retired at once would drop it every run.
func TestASideShellEndedByItsOwnerHandsItsViewerTheStatusBeforeTheClose(t *testing.T) {
	e := newTestEnv(t, nil)
	shellStub(t, e)
	id := e.createSession("cat")
	var armed atomic.Bool
	gate, ended, holding := make(chan struct{}), make(chan struct{}), make(chan struct{}, 1)
	var endOnce sync.Once
	e.srv.shells.viewerWrite = func() {
		if !armed.Load() {
			return
		}
		select {
		case holding <- struct{}{}:
		default:
		}
		select {
		case <-gate:
		case <-time.After(testWait): // a hang fails below, not here
		}
	}
	e.srv.shells.viewerClosing = func() { endOnce.Do(func() { close(ended) }) }
	e.startShell(t, id)
	e.shellPID(t, id)
	w := dialShell(t, e, id, adminToken)
	w.hello(80, 24)
	w.send(proto.Encode(proto.TypeInput, []byte("printf 'READY-%s\\n' NOW\n")))
	w.shellPrinted(regexp.MustCompile(`READY-NOW`))
	// From here every write waits: what the shell prints next is held
	// being written, and the owner is stopped only then, so the end's
	// status is queued behind it.
	armed.Store(true)
	w.send(proto.Encode(proto.TypeInput, []byte("printf 'HELD-%s\\n' NOW\n")))
	select {
	case <-holding:
	case <-time.After(testWait):
		t.Fatal("nothing the shell printed reached its viewer's writer")
	}
	d, _ := e.srv.registry.Get(id)
	if err := d.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ended:
	case <-time.After(testWait):
		t.Fatal("the owner's end never closed the shell's viewer")
	}
	close(gate)
	var got []string
	deadline := time.Now().Add(testWait)
	for {
		ctx, cancel := context.WithDeadline(context.Background(), deadline)
		_, data, err := w.c.Read(ctx)
		cancel()
		if err != nil {
			if c := websocket.CloseStatus(err); c != proto.CloseSessionEnded {
				t.Fatalf("closed %d (%v) after %v, want %d", c, err, got, proto.CloseSessionEnded)
			}
			break
		}
		f, err := proto.Decode(data)
		if err != nil || f.Type != proto.TypeControl {
			continue
		}
		var m map[string]any
		_ = json.Unmarshal(f.Payload, &m)
		switch m["t"] {
		case proto.CtlStatus:
			got = append(got, "status "+m["status"].(string))
		case proto.CtlError:
			got = append(got, "error "+m["code"].(string))
		}
	}
	if !slices.Equal(got, []string{"status " + string(session.StatusStopped), "error " + proto.ErrCodeSessionEnded}) {
		t.Fatalf("what the viewer was handed before the close: %v, want the status stopped, then session_ended", got)
	}
}
