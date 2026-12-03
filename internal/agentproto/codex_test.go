package agentproto

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/catalog"
	"github.com/rocksolidlabs/conductor/internal/session"
)

// fixtureThread is the thread the Codex fixtures are of, and codexFolder
// the session's folder their resume's answer names.
const (
	fixtureThread = "019a0000-0000-7000-8000-000000000001"
	codexFolder   = "/work"
)

func codexFixture(name string) string { return filepath.Join("testdata", "codex", name) }

// asWritten resolves a fake folder as it is written.
func asWritten(p string) (string, error) { return p, nil }

// codexReplay feeds a Codex fixture's lines to a driver's Read, as if the
// driver had written initialize (id 1), thread/resume (id 2) and the turn's
// message (id 3, ref m1) on the fixture's thread; a fixture that holds no
// resume's answer begins past it, on its thread. answer, when set, is the
// session's verdict on each approval request, given as it is handed over.
// It returns what the session was told, what the driver wrote, and how Read
// ended.
func codexReplay(t *testing.T, name string, answer func(session.PermissionRequest) session.Verdict) (*recorder, *discard, error) {
	t.Helper()
	b, err := os.ReadFile(codexFixture(name))
	if err != nil {
		t.Fatal(err)
	}
	w := &discard{}
	c := NewCodex(w, bytes.NewReader(b), CodexOptions{Resume: CodexResume{Thread: fixtureThread}, Folder: codexFolder})
	c.resolve = asWritten
	if !bytes.Contains(b, []byte(`{"id":2,"result":`)) {
		c.thread = fixtureThread
	}
	for id, call := range map[string]*codexCall{
		"1": {method: "initialize"}, "2": {method: "thread/resume"}, "3": {method: "turn/start", ref: "m1"},
	} {
		call.answer = make(chan codexAnswer, 1)
		c.calls[id] = call
	}
	c.turning = true
	rec := &recorder{}
	if answer != nil {
		rec.after = func(e event) {
			if e.kind != "permission" {
				return
			}
			if v := answer(e.perm); v.Message != "none" {
				if err := c.Reply(context.Background(), e.ref, v); err != nil {
					t.Errorf("Reply: %v", err)
				}
			}
		}
	}
	err = c.Read(context.Background(), rec)
	return rec, w, err
}

// fixtureVerdict allows a file change and denies anything else.
func fixtureVerdict(r session.PermissionRequest) session.Verdict {
	return session.Verdict{Allow: r.Tool == "fileChange"}
}

// inOrder is the verdicts of a fixture's requests, in the order they are
// handed over: what the person answered in the recorded run.
// "allow" and "deny" answer; "none" leaves the request unanswered.
func inOrder(answers ...string) func(session.PermissionRequest) session.Verdict {
	i := 0
	return func(session.PermissionRequest) session.Verdict {
		a := "deny"
		if i < len(answers) {
			a = answers[i]
		}
		i++
		return session.Verdict{Allow: a == "allow", Message: a}
	}
}

// Each fixture fed to Read gives its expected events and the answers the
// driver wrote: the recorded ones, from a real run of CodexMinVersion, every
// private field rewritten (README.md), answered as the person did there, and
// the hand-built ones for what no recording holds. The driver tells the
// session nothing of work after a turn (no background event).
func TestCodexFixturesReplay(t *testing.T) {
	for name, answer := range map[string]func(session.PermissionRequest) session.Verdict{
		"recorded-resume-and-tool":               fixtureVerdict,
		"recorded-commands":                      inOrder("allow", "deny"),
		"recorded-file-change":                   inOrder("allow"),
		"recorded-interrupt-with-a-request-open": inOrder("allow", "none"),
		"recorded-slash-and-at":                  inOrder("allow"),
		"recorded-writer-held":                   fixtureVerdict,
		"recorded-unknown-profile":               fixtureVerdict,
		"hand-built-mcp-and-others":              fixtureVerdict,
		"hand-built-limit":                       fixtureVerdict,
		"hand-built-command-reason":              inOrder("allow"),
	} {
		t.Run(name, func(t *testing.T) {
			rec, w, err := codexReplay(t, name+".jsonl", answer)
			if !errors.Is(err, io.EOF) {
				t.Fatalf("Read: %v", err)
			}
			if n := rec.kinds("background"); len(n) != 0 {
				t.Fatalf("background told: %+v", n)
			}
			got := rec.render() + "--- written\n" + w.String()
			path := codexFixture(name + ".events")
			if *update {
				if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Fatalf("events\n%s\nwant\n%s", got, want)
			}
		})
	}
}

// codexSurface is the extract of the stable and experimental schemas of
// CodexMinVersion the driver was written to (testdata/codex/README.md).
type codexSurface struct {
	Version string `json:"version"`
	Stable  struct {
		ClientRequests      map[string][]string `json:"clientRequests"`
		ClientNotifications []string            `json:"clientNotifications"`
		ClientInfo          []string            `json:"clientInfo"`
		TextUserInput       []string            `json:"textUserInput"`
		// InitializeCapabilities are the capabilities initialize may name.
		InitializeCapabilities []string `json:"initializeCapabilities"`
	} `json:"stable"`
	Answers map[string]map[string][]string `json:"answers"`
}

func loadSurface(t *testing.T) codexSurface {
	t.Helper()
	b, err := os.ReadFile(codexFixture("surface-" + CodexMinVersion + ".json"))
	if err != nil {
		t.Fatal(err)
	}
	var s codexSurface
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	if s.Version != CodexMinVersion {
		t.Fatalf("the surface is of %s, the driver of %s", s.Version, CodexMinVersion)
	}
	return s
}

// stableLine says what is wrong with one line the driver wrote, against the
// stable schema: a method or a field it does not name, an initialize whose
// capabilities are anything but experimentalApi true alone, an answer it
// does not take, or one a chat never gives (a session's or a lasting one).
func (s codexSurface) stableLine(line string) string {
	var m map[string]json.RawMessage
	if json.Unmarshal([]byte(line), &m) != nil {
		return "not an object"
	}
	var method string
	_ = json.Unmarshal(m["method"], &method)
	params := object(m["params"])
	switch {
	case method != "":
		fields, request := s.Stable.ClientRequests[method]
		if !request {
			if !slices.Contains(s.Stable.ClientNotifications, method) {
				return "the method " + method + " is not of the stable surface"
			}
			if len(params) > 0 {
				return "the notification " + method + " carries params"
			}
			return ""
		}
		for k := range params {
			if !slices.Contains(fields, k) {
				return method + "'s field " + k + " is not of the stable surface"
			}
		}
		switch method {
		case "initialize":
			caps := object(params["capabilities"])
			for k := range caps {
				if !slices.Contains(s.Stable.InitializeCapabilities, k) {
					return "the capability " + k + " is not of the stable surface"
				}
			}
			if len(caps) != 1 || string(caps["experimentalApi"]) != "true" {
				return "initialize declares capabilities other than experimentalApi alone"
			}
			for k := range object(params["clientInfo"]) {
				if !slices.Contains(s.Stable.ClientInfo, k) {
					return "clientInfo's field " + k + " is not of the stable surface"
				}
			}
		case "turn/start":
			var input []map[string]json.RawMessage
			_ = json.Unmarshal(params["input"], &input)
			for _, in := range input {
				var kind string
				_ = json.Unmarshal(in["type"], &kind)
				if kind != "text" {
					return "an input item of type " + kind
				}
				for k := range in {
					if !slices.Contains(s.Stable.TextUserInput, k) {
						return "a text input's field " + k + " is not of the stable surface"
					}
				}
			}
		}
	case m["error"] != nil:
		var e struct {
			Code int `json:"code"`
		}
		if json.Unmarshal(m["error"], &e) != nil || e.Code != -32601 {
			return "an error answer other than method-not-found"
		}
	case m["result"] != nil:
		r := object(m["result"])
		for k, v := range r {
			if isNull(v) {
				continue
			}
			if k == "_meta" {
				// The one meta a chat writes: the person's own cancel's reason.
				if string(v) != `{"codex_approval_cancellation_reason":"user"}` {
					return "an answer's _meta " + string(v)
				}
				continue
			}
			var value string
			_ = json.Unmarshal(v, &value)
			ok := false
			for _, ans := range s.Answers {
				if slices.Contains(ans[k], value) {
					ok = true
				}
			}
			if !ok {
				return "an answer " + k + "=" + value + " the schema does not take"
			}

		}
	default:
		return "neither a request, a notification nor an answer"
	}
	return ""
}

// codexResumeAnswer is the result a resume answers with, in the recorded
// shape: the thread asked for, the session's folder, the person as
// reviewer, an asking policy, a workspace sandbox, no permission profile.
const codexResumeAnswer = `{"thread":{"id":"` + fixtureThread + `","status":{"type":"idle"},"turns":[]},"model":"gpt-test","modelProvider":"openai","serviceTier":"default",` +
	`"cwd":"/work","instructionSources":[],"approvalPolicy":"on-request","approvalsReviewer":"user",` +
	`"sandbox":{"type":"workspaceWrite","writableRoots":[],"networkAccess":false,"excludeTmpdirEnvVar":false,"excludeSlashTmp":false},` +
	`"activePermissionProfile":{"id":":workspace","extends":null},"reasoningEffort":"low"}`

// codexServer is a fake app server on a driver's pipes: it answers the
// driver's requests as the stable schema shapes them, and a test writes
// what the server says besides.
type codexServer struct {
	t   *testing.T
	out *io.PipeWriter
	mu  sync.Mutex
	// lines is every line the driver wrote; got wakes a wait for one.
	lines []string
	got   chan struct{}
	// init is the initialize answer's result; resume the resume's, or
	// "refuse"; resumeLine, when set, the resume's whole answer line for
	// its id; noAnswer leaves initialize unanswered.
	init       string
	resume     string
	resumeLine func(id string) string
	noAnswer   bool
	turns      int
	// cur is the turn the fake runs, which its interrupt ends.
	cur string
	// wmu holds a write against the cleanup, closed says the test ended.
	wmu    sync.Mutex
	closed bool
	// queue holds the fake's answers for its writer; done ends both.
	queue chan string
	done  chan struct{}
}

// newCodexServer is a driver on a fake app server, its Read running into
// rec.
func newCodexServer(t *testing.T, rec *recorder, opts CodexOptions) (*Codex, *codexServer, chan error) {
	t.Helper()
	read := make(chan error, 1)
	// Registered first, run last: once codexPipes' cleanup has ended the
	// pipes, Read has returned.
	t.Cleanup(func() { <-read })
	c, s := codexPipes(t, opts)
	go func() { read <- c.Read(context.Background(), rec) }()
	return c, s, read
}

// codexPipes is a driver on a fake app server, its Read left to the caller
// (a session's). The cleanup ends the driver's input and the server's
// output, so that a Read running ends.
func codexPipes(t *testing.T, opts CodexOptions) (*Codex, *codexServer) {
	c, s, _ := codexPipesGated(t, opts)
	return c, s
}

// writeGate holds the driver's writes while armed: the next write waits
// in it until the gate opens (entered says one does), or until the input
// is closed, which ends a write held in it as a pipe's close ends a write
// blocked in it.
type writeGate struct {
	w         io.WriteCloser
	mu        sync.Mutex
	hold      chan struct{}
	entered   chan struct{}
	closed    chan struct{}
	closeOnce sync.Once
}

func (g *writeGate) Write(p []byte) (int, error) {
	g.mu.Lock()
	hold := g.hold
	g.hold = nil
	g.mu.Unlock()
	if hold != nil {
		g.entered <- struct{}{}
		select {
		case <-hold:
		case <-g.closed:
		}
	}
	return g.w.Write(p)
}

func (g *writeGate) Close() error {
	err := g.w.Close()
	g.closeOnce.Do(func() { close(g.closed) })
	return err
}

// arm holds the next write; the returned func lets it go.
func (g *writeGate) arm() func() {
	hold := make(chan struct{})
	g.mu.Lock()
	g.hold = hold
	g.mu.Unlock()
	var once sync.Once
	return func() { once.Do(func() { close(hold) }) }
}

// codexPipesGated is codexPipes with the driver's writes through a gate.
func codexPipesGated(t *testing.T, opts CodexOptions) (*Codex, *codexServer, *writeGate) {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	s := &codexServer{t: t, out: outW, got: make(chan struct{}, 1024), queue: make(chan string, 1024), done: make(chan struct{}),
		init:   `{"userAgent":"conductor/` + CodexMinVersion + ` (test)","codexHome":"/codex-home","platformFamily":"unix","platformOs":"linux"}`,
		resume: codexResumeAnswer}
	if opts.Resume.Thread == "" {
		opts.Resume.Thread = fixtureThread
	}
	if opts.Folder == "" {
		opts.Folder = codexFolder
	}
	g := &writeGate{w: inW, entered: make(chan struct{}, 1), closed: make(chan struct{})}
	c := NewCodex(g, outR, opts)
	if opts.Folder == codexFolder {
		// The fake's folder is no folder of this machine's.
		c.resolve = asWritten
	}
	go s.serve(inR)
	go s.writer()
	t.Cleanup(func() {
		_ = c.CloseInput()
		close(s.done)
		s.wmu.Lock()
		s.closed = true
		_ = outW.Close()
		s.wmu.Unlock()
	})
	return c, s, g
}

// answer queues v for the fake's writer: the fake keeps reading what the
// driver writes while its answers wait to be read, as a real server does.
func (s *codexServer) answer(v string) {
	select {
	case s.queue <- v:
	case <-s.done:
	}
}

// writer writes the queued answers in order until the test ends.
func (s *codexServer) writer() {
	for {
		select {
		case v := <-s.queue:
			s.write(v)
		case <-s.done:
			return
		}
	}
}

// write writes v as one line, unless the test has ended.
func (s *codexServer) write(v string) {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	if s.closed {
		return
	}
	if _, err := io.WriteString(s.out, v+"\n"); err != nil {
		s.t.Errorf("the fake server's write: %v", err)
	}
}

// setTurn names the turn the fake runs.
func (s *codexServer) setTurn(turn string) {
	s.mu.Lock()
	s.cur = turn
	s.mu.Unlock()
}

func (s *codexServer) serve(in io.Reader) {
	sc := bufio.NewScanner(in)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		line := sc.Text()
		s.mu.Lock()
		s.lines = append(s.lines, line)
		s.mu.Unlock()
		s.got <- struct{}{}
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		_ = json.Unmarshal([]byte(line), &m)
		if m.ID == nil || m.Method == "" {
			continue
		}
		id := string(m.ID)
		switch m.Method {
		case "initialize":
			if !s.noAnswer {
				s.answer(`{"id":` + id + `,"result":` + s.init + `}`)
			}
		case "thread/resume":
			if s.resumeLine != nil {
				s.answer(s.resumeLine(id))
				continue
			}
			if s.resume == "refuse" {
				s.answer(`{"id":` + id + `,"error":{"code":-32600,"message":"no rollout found for thread id"}}`)
				continue
			}
			s.answer(`{"id":` + id + `,"result":` + s.resume + `}`)
		case "turn/start":
			s.mu.Lock()
			s.turns++
			turn := "turn-test-" + string(rune('0'+s.turns))
			s.cur = turn
			s.mu.Unlock()
			s.answer(`{"id":` + id + `,"result":{"turn":{"id":"` + turn + `","items":[],"status":"inProgress"}}}`)
			s.answer(`{"method":"turn/started","params":{"threadId":"` + fixtureThread + `","turn":{"id":"` + turn + `","items":[],"status":"inProgress"}}}`)
		case "turn/interrupt":
			s.mu.Lock()
			turn := s.cur
			s.mu.Unlock()
			s.answer(`{"id":` + id + `,"result":{}}`)
			s.answer(`{"method":"turn/completed","params":{"threadId":"` + fixtureThread + `","turn":{"id":"` + turn + `","items":[],"status":"interrupted"}}}`)
		}
	}
}

// written is every line the driver has written so far.
func (s *codexServer) written() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.lines)
}

// await waits for a line the driver wrote that holds want, and returns it.
func (s *codexServer) await(want string) string {
	s.t.Helper()
	deadline := time.After(time.Until(testDeadline(s.t)))
	for {
		for _, l := range s.written() {
			if strings.Contains(l, want) {
				return l
			}
		}
		select {
		case <-s.got:
		case <-deadline:
			s.t.Fatalf("the driver wrote no %q; it wrote\n%s", want, strings.Join(s.written(), "\n"))
		}
	}
}

// waitEvent waits for the recorder to hold an event of kind, and returns
// them all.
func waitEvent(t *testing.T, rec *recorder, kind string, n int) []event {
	t.Helper()
	deadline := testDeadline(t)
	for {
		if evs := rec.kinds(kind); len(evs) >= n {
			return evs
		}
		if time.Now().After(deadline) {
			t.Fatalf("no %d %s events in\n%s", n, kind, rec.render())
		}
		time.Sleep(time.Millisecond)
	}
}

// openTurn has the fake start turn: what the test writes after is of it.
func openTurn(s *codexServer, turn string) {
	s.setTurn(turn)
	s.write(`{"method":"turn/started","params":{"threadId":"` + fixtureThread + `","turn":{"id":"` + turn + `","items":[],"status":"inProgress"}}}`)
}

// cmdItem is a command's item in progress, in the recorded shape.
func cmdItem(id, command string) string {
	return `{"type":"commandExecution","id":"` + id + `","pluginId":null,"scriptPath":null,"command":"` + command + `","cwd":"/work","processId":null,"source":"agent","status":"inProgress",` +
		`"commandActions":[{"type":"unknown","command":"` + command + `"}],"aggregatedOutput":null,"exitCode":null,"durationMs":null,"startedAtMs":1,"completedAtMs":null}`
}

// changeItem is a file change's item in progress, in the recorded shape.
func changeItem(id string) string {
	return `{"type":"fileChange","id":"` + id + `","changes":[{"path":"/work/notes.txt","kind":{"type":"update","move_path":null},"diff":"@@ -1 +1 @@\n-a\n+b\n"}],"status":"inProgress","startedAtMs":1,"completedAtMs":null}`
}

// itemEvent writes item/started or item/completed of turn.
func itemEvent(s *codexServer, method, turn, item string) {
	s.write(`{"method":"item/` + method + `","params":{"item":` + item + `,"threadId":"` + fixtureThread + `","turnId":"` + turn + `","startedAtMs":1}}`)
}

// The decision lists a command's request carries: the recorded one (accept,
// an amendment, cancel) and one that lists a refusal that goes on.
const (
	recordedDecisions = `["accept",{"acceptWithExecpolicyAmendment":{"execpolicy_amendment":["ls"]}},"cancel"]`
	declineDecisions  = `["accept","decline"]`
)

// cmdApproval is a command's approval request of id (its JSON), in the
// recorded shape, with decisions as its list ("" for none) and extra keys.
func cmdApproval(id, turn, item, command, decisions, extra string) string {
	list := ""
	if decisions != "" {
		list = `,"availableDecisions":` + decisions
	}
	return `{"method":"item/commandExecution/requestApproval","id":` + id + `,"params":{"kind":"command","threadId":"` + fixtureThread + `","turnId":"` + turn + `","itemId":"` + item +
		`","startedAtMs":1,"environmentId":"local","command":"` + command + `","cwd":"/work","commandActions":[{"type":"unknown","command":"` + command + `"}],"proposedExecpolicyAmendment":["ls"]` + list + extra + `}}`
}

// changeApproval is a file change's approval request of id, recorded shape.
func changeApproval(id, turn, item, extra string) string {
	return `{"method":"item/fileChange/requestApproval","id":` + id + `,"params":{"threadId":"` + fixtureThread + `","turnId":"` + turn + `","itemId":"` + item + `","startedAtMs":1,"reason":null,"grantRoot":null` + extra + `}}`
}

// codexBegun is a driver on a fake app server, begun, with turn "t" open.
func codexBegun(t *testing.T, opts CodexOptions) (*Codex, *codexServer, *recorder, chan error) {
	t.Helper()
	rec := &recorder{}
	c, s, read := newCodexServer(t, rec, opts)
	if err := c.Begin(context.Background()); err != nil {
		t.Fatal(err)
	}
	openTurn(s, "t")
	waitEvent(t, rec, "turn_started", 1)
	return c, s, rec, read
}

// The driver writes the stable surface alone: every line it writes across a
// start, two messages, approvals answered both ways, the requests a chat
// declines and a turn it stops names a method and fields of the stable
// schema of CodexMinVersion, declares the capability experimentalApi and no
// other, and never writes an amendment or a lasting meta. The check itself
// breaks on an experimental field, an initialize with no capability, with
// experimentalApi false or with another capability beside it, an amendment
// written and a meta other than the person's cancel.
func TestCodexStableSurfaceOnly(t *testing.T) {
	surf := loadSurface(t)
	for _, bad := range []string{
		`{"id":1,"method":"thread/resume","params":{"threadId":"x","history":[]}}`,
		`{"id":1,"method":"initialize","params":{"clientInfo":{"name":"conductor","version":"1"}}}`,
		`{"id":1,"method":"initialize","params":{"clientInfo":{"name":"conductor","version":"1"},"capabilities":{"experimentalApi":false}}}`,
		`{"id":1,"method":"initialize","params":{"clientInfo":{"name":"conductor","version":"1"},"capabilities":{"experimentalApi":true,"requestAttestation":true}}}`,
		`{"id":1,"method":"initialize","params":{"clientInfo":{"name":"conductor","version":"1"},"capabilities":{"experimentalApi":true,"optOutNotificationMethods":[]}}}`,
		`{"id":1,"method":"thread/memory/read","params":{}}`,
		`{"id":1,"result":{"decision":"acceptWithExecpolicyAmendment"}}`,
		`{"id":1,"result":{"action":"cancel","content":null,"_meta":{"persist":"always"}}}`,
		`{"id":1,"method":"turn/start","params":{"threadId":"x","input":[{"type":"mention","name":"a","path":"b"}]}}`,
	} {
		if surf.stableLine(bad) == "" {
			t.Fatalf("the check takes %s", bad)
		}
	}
	rec := &recorder{}
	c, s, _ := newCodexServer(t, rec, CodexOptions{Yolo: true})
	rec.after = func(e event) {
		if e.kind == "permission" {
			// On a goroutine of its own, as the session replies: a reply
			// written from Read's own goroutine waits for the fake to read
			// it while the fake waits for Read to take what it writes.
			go func() { _ = c.Reply(context.Background(), e.ref, session.Verdict{Allow: e.perm.Call == "call-1"}) }()
		}
	}
	ctx := context.Background()
	if err := c.Begin(ctx); err != nil {
		t.Fatal(err)
	}
	if err := c.Send(ctx, session.Message{Ref: "r1", Text: "first"}); err != nil {
		t.Fatal(err)
	}
	waitEvent(t, rec, "turn_started", 1)
	turn := "turn-test-1"
	itemEvent(s, "started", turn, cmdItem("call-1", "ls"))
	s.write(cmdApproval(`40`, turn, "call-1", "ls", recordedDecisions, ""))
	itemEvent(s, "started", turn, changeItem("call-2"))
	s.write(changeApproval(`"41"`, turn, "call-2", ""))
	s.write(`{"id":42,"method":"mcpServer/elicitation/request","params":{"threadId":"` + fixtureThread + `","turnId":"` + turn + `","serverName":"x","mode":"form","message":"?","requestedSchema":{"type":"object","properties":{}}}}`)
	s.write(`{"id":43,"method":"account/chatgptAuthTokens/refresh","params":{"reason":"unauthorized"}}`)
	s.await(`"id":40,"result"`)
	s.await(`"id":"41","result"`)
	s.await(`"id":42,"result"`)
	s.await(`"id":43}`)
	s.write(`{"id":44,"method":"item/tool/requestUserInput","params":{"threadId":"` + fixtureThread + `","turnId":"` + turn + `","itemId":"q","questions":[]}}`)
	waitEvent(t, rec, "turn_ended", 1)
	if err := c.Send(ctx, session.Message{Ref: "r2", Text: "/help @notes.txt"}); err != nil {
		t.Fatal(err)
	}
	waitEvent(t, rec, "accepted", 2)
	lines := s.written()
	for _, want := range []string{`"method":"initialize"`, `"method":"initialized"`, `"method":"thread/resume"`, `"method":"turn/start"`, `"method":"turn/interrupt"`, `"decision":"accept"`, `"decision":"decline"`, `"action":"decline"`} {
		if !slices.ContainsFunc(lines, func(l string) bool { return strings.Contains(l, want) }) {
			t.Fatalf("no line holds %s:\n%s", want, strings.Join(lines, "\n"))
		}
	}
	for _, l := range lines {
		if why := surf.stableLine(l); why != "" {
			t.Errorf("%s: %s", why, l)
		}
		if strings.Contains(l, `"id":44,`) {
			t.Errorf("the program's own question was answered: %s", l)
		}
	}
}

// The resume states nothing but the thread: whatever the launch was (yolo
// or not), its line is the thread's id and its turns left out, byte for
// byte; no model, policy, sandbox, reviewer, folder or configuration.
func TestCodexResumeStatesNothing(t *testing.T) {
	for _, yolo := range []bool{false, true} {
		rec := &recorder{}
		c, s, _ := newCodexServer(t, rec, CodexOptions{Yolo: yolo})
		if err := c.Begin(context.Background()); err != nil {
			t.Fatal(err)
		}
		if got, want := s.await(`"thread/resume"`), `{"id":2,"method":"thread/resume","params":{"excludeTurns":true,"threadId":"`+fixtureThread+`"}}`; got != want {
			t.Fatalf("yolo %v: the resume\n%s\nwant\n%s", yolo, got, want)
		}
	}
}

// codexAnswerWith is the resume's answer with key set to value (its JSON),
// or taken out where value is "".
func codexAnswerWith(t *testing.T, key, value string) string {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(codexResumeAnswer), &m); err != nil {
		t.Fatal(err)
	}
	if value == "" {
		delete(m, key)
	} else {
		m[key] = json.RawMessage(value)
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The resume's answer is checked before anything of it reaches the
// session: an answer naming another thread or folder, a reviewer that is
// not the person (absent, null or automatic), a policy or sandbox the
// driver does not read, a profile of another shape, a key twice, or a
// conversation that never asks in a session not launched with yolo, each
// fails Begin, tells the session no conversation, closes the child's input,
// and nothing is written after the resume. A profile absent or null, and
// never on a yolo launch, pass.
func TestCodexResumeAnswerIsCheckedBeforeItIsPublished(t *testing.T) {
	refused := []struct {
		name   string
		answer func() string
		yolo   bool
		want   error
	}{
		{"another thread", func() string {
			return codexAnswerWith(t, "thread", `{"id":"019a0000-0000-7000-8000-0000000000ff","status":{"type":"idle"},"turns":[]}`)
		}, false, ErrCodexNotStarted},
		{"another folder", func() string { return codexAnswerWith(t, "cwd", `"/elsewhere"`) }, false, ErrCodexNotStarted},
		{"no folder", func() string { return codexAnswerWith(t, "cwd", "") }, false, ErrCodexNotStarted},
		{"the automatic reviewer", func() string { return codexAnswerWith(t, "approvalsReviewer", `"auto_review"`) }, true, ErrCodexAutoReviewer},
		{"the legacy reviewer", func() string { return codexAnswerWith(t, "approvalsReviewer", `"guardian_subagent"`) }, false, ErrCodexAutoReviewer},
		{"no reviewer", func() string { return codexAnswerWith(t, "approvalsReviewer", "") }, false, ErrCodexAutoReviewer},
		{"a null reviewer", func() string { return codexAnswerWith(t, "approvalsReviewer", "null") }, false, ErrCodexAutoReviewer},
		{"a granular policy", func() string {
			return codexAnswerWith(t, "approvalPolicy", `{"granular":{"mcp_elicitations":true,"rules":true,"sandbox_approval":true}}`)
		}, false, ErrCodexNotStarted},
		{"an unknown policy", func() string { return codexAnswerWith(t, "approvalPolicy", `"sometimes"`) }, false, ErrCodexNotStarted},
		{"no policy", func() string { return codexAnswerWith(t, "approvalPolicy", "") }, false, ErrCodexNotStarted},
		{"an unknown sandbox", func() string { return codexAnswerWith(t, "sandbox", `{"type":"container"}`) }, false, ErrCodexNotStarted},
		{"an unknown sandbox member, null", func() string {
			return codexAnswerWith(t, "sandbox", `{"type":"workspaceWrite","writableRoots":[],"futureRoot":null}`)
		}, false, ErrCodexNotStarted},
		{"a null sandbox", func() string { return codexAnswerWith(t, "sandbox", "null") }, false, ErrCodexNotStarted},
		{"a profile of another shape", func() string { return codexAnswerWith(t, "activePermissionProfile", `{"name":"x"}`) }, false, ErrCodexNotStarted},
		{"a key twice", func() string {
			return strings.Replace(codexResumeAnswer, `"approvalsReviewer":"user"`, `"approvalsReviewer":"user","approvalsReviewer":"auto_review"`, 1)
		}, false, ErrCodexNotStarted},
		{"never asks, not yolo", func() string { return codexAnswerWith(t, "approvalPolicy", `"never"`) }, false, ErrCodexNeverAsks},
	}
	for _, c := range refused {
		t.Run(c.name, func(t *testing.T) {
			rec := &recorder{}
			d, s, _ := newCodexServer(t, rec, CodexOptions{Yolo: c.yolo})
			s.resume = c.answer()
			err := d.Begin(context.Background())
			if !errors.Is(err, c.want) {
				t.Fatalf("Begin: %v, want %v", err, c.want)
			}
			if StartWords(err) == "" {
				t.Fatalf("no sentence for %v", err)
			}
			if n := rec.kinds("conversation"); len(n) != 0 {
				t.Fatalf("the conversation was told: %+v", n)
			}
			d.cmu.Lock()
			closed := d.closed
			d.cmu.Unlock()
			if !closed {
				t.Fatal("the child's input is open")
			}
			for _, l := range s.written() {
				if !strings.Contains(l, `"initialize"`) && !strings.Contains(l, `"initialized"`) && !strings.Contains(l, `"thread/resume"`) {
					t.Fatalf("written after the resume: %s", l)
				}
			}
		})
	}
	passed := []struct {
		name   string
		answer string
		yolo   bool
	}{
		{"as recorded", codexResumeAnswer, false},
		{"no profile", codexAnswerWith(t, "activePermissionProfile", ""), false},
		{"a null profile", codexAnswerWith(t, "activePermissionProfile", "null"), false},
		{"a profile with no parent", codexAnswerWith(t, "activePermissionProfile", `{"id":":read-only"}`), false},
		{"never asks, yolo", codexAnswerWith(t, "approvalPolicy", `"never"`), true},
		{"a sandbox's defaults left out", codexAnswerWith(t, "sandbox", `{"type":"workspaceWrite"}`), false},
	}
	for _, c := range passed {
		t.Run(c.name, func(t *testing.T) {
			rec := &recorder{}
			d, s, _ := newCodexServer(t, rec, CodexOptions{Yolo: c.yolo})
			s.resume = c.answer
			if err := d.Begin(context.Background()); err != nil {
				t.Fatal(err)
			}
			if n := rec.kinds("conversation"); len(n) != 1 || n[0].ref != fixtureThread {
				t.Fatalf("the conversation %+v", n)
			}
		})
	}
}

// Three requests are the session's, and no other: a tool's approval that
// passes the table is handed over as a request a tool server passes on;
// a request the driver does not answer is refused method-not-found and
// reaches nobody.
func TestCodexOnlyThreeRequestsAreAnswered(t *testing.T) {
	_, s, rec, _ := codexBegun(t, CodexOptions{})
	s.write(`{"id":42,"method":"mcpServer/elicitation/request","params":{"threadId":"` + fixtureThread + `","turnId":"t","serverName":"conductor","mode":"form","message":"Allow?","requestedSchema":{"type":"object","properties":{}},"_meta":{"codex_approval_kind":"mcp_tool_call","tool_name":"guide","tool_params":{}}}}`)
	for i, m := range []string{"account/chatgptAuthTokens/refresh", "item/tool/call", "applyPatchApproval", "execCommandApproval", "attestation/generate"} {
		s.write(`{"id":` + itoa(60+i) + `,"method":"` + m + `","params":{"threadId":"` + fixtureThread + `"}}`)
	}
	for i := range 5 {
		if got := s.await(`"id":` + itoa(60+i) + `}`); !strings.Contains(got, `"code":-32601`) {
			t.Fatalf("answered %s", got)
		}
	}
	p := waitEvent(t, rec, "permission", 1)
	if len(p) != 1 || p[0].perm.Kind != session.PermissionServer || p[0].perm.Call != "" || p[0].perm.Server != "conductor" || p[0].perm.Tool != "guide" {
		t.Fatalf("handed over %+v", p)
	}
}

// The program's own question to a person and its request for more
// permissions take no refusal a chat could give: the open turn is stopped,
// the request answered with nothing, and the chat says to continue in the
// terminal; one of no open turn of the chat's sends the session back to its
// terminal.
func TestCodexAQuestionOfTheProgramsStopsTheTurn(t *testing.T) {
	for _, m := range []string{"item/tool/requestUserInput", "item/permissions/requestApproval"} {
		t.Run(m, func(t *testing.T) {
			_, s, rec, read := codexBegun(t, CodexOptions{})
			s.write(`{"id":44,"method":"` + m + `","params":{"threadId":"` + fixtureThread + `","turnId":"t","itemId":"q"}}`)
			if got := s.await(`"turn/interrupt"`); !strings.Contains(got, `"turnId":"t"`) {
				t.Fatalf("the interrupt %s", got)
			}
			waitEvent(t, rec, "turn_ended", 1)
			if n := rec.kinds("notice"); len(n) != 1 || n[0].text != CodexStoppedWords {
				t.Fatalf("notices %+v", n)
			}
			openTurn(s, "t2")
			s.write(`{"id":45,"method":"` + m + `","params":{"threadId":"` + fixtureThread + `","turnId":"t-gone","itemId":"q"}}`)
			err := <-read
			read <- err
			if !errors.Is(err, ErrCodexBack) {
				t.Fatalf("Read: %v", err)
			}
			var back interface{ BackToTerminal() bool }
			if err := ErrCodexBack; !errors.As(err, &back) || !back.BackToTerminal() {
				t.Fatal("ErrCodexBack does not go back to the terminal")
			}
			for _, l := range s.written() {
				if strings.Contains(l, `"id":44,`) || strings.Contains(l, `"id":45,`) {
					t.Fatalf("answered: %s", l)
				}
			}
		})
	}
}

// An approval request is the session's question: handed over with the
// item it names as the call, the tool the item was announced under, the
// input the item was announced with and the folder the request names; the
// reply carries the verdict for that request's own id alone (a number or a
// string, as the server gave it), once.
func TestCodexApprovalThroughThePermissionPath(t *testing.T) {
	c, s, rec, _ := codexBegun(t, CodexOptions{})
	ctx := context.Background()
	itemEvent(s, "started", "t", cmdItem("call-1", "make test"))
	s.write(cmdApproval(`7`, "t", "call-1", "make test", declineDecisions, ""))
	itemEvent(s, "started", "t", changeItem("call-2"))
	s.write(changeApproval(`"seven"`, "t", "call-2", ""))
	perms := waitEvent(t, rec, "permission", 2)
	a, b := perms[0].perm, perms[1].perm
	if a.Call != "call-1" || a.Tool != "commandExecution" || a.Cwd != "/work" || string(a.Input) != `{"command":"make test","cwd":"/work"}` {
		t.Fatalf("the command's request %+v %s", a, a.Input)
	}
	if b.Call != "call-2" || b.Tool != "fileChange" || string(b.Input) != string(rec.kinds("tool_started")[1].tool.Input) || a.Ref == b.Ref {
		t.Fatalf("the change's request %+v %s", b, b.Input)
	}
	if err := c.Reply(ctx, b.Ref, session.Verdict{Message: "no"}); err != nil {
		t.Fatal(err)
	}
	if got := s.await(`"id":"seven"`); got != `{"id":"seven","result":{"decision":"decline"}}` {
		t.Fatalf("the change's answer %s", got)
	}
	if err := c.Reply(ctx, a.Ref, session.Verdict{Allow: true}); err != nil {
		t.Fatal(err)
	}
	if got := s.await(`"id":7,`); got != `{"id":7,"result":{"decision":"accept"}}` {
		t.Fatalf("the command's answer %s", got)
	}
	// Each once: a second reply writes nothing.
	n := len(s.written())
	if err := c.Reply(ctx, a.Ref, session.Verdict{Allow: true}); !errors.Is(err, ErrNoRequest) {
		t.Fatalf("a second reply: %v", err)
	}
	_ = c.Reply(ctx, "codex-req-404", session.Verdict{Allow: true})
	syncLine(t, c, s)
	for _, l := range s.written()[n:] {
		if strings.Contains(l, `"result"`) {
			t.Fatalf("a request answered twice: %s", l)
		}
	}
}

// Identities are proved at every step: a request is handed over only for
// the chat's thread, the open turn, and an item this driver announced in
// that turn, of the request's kind, in progress and unfinished, whose line
// and folder are the request's exactly. Each other request is refused at
// once (by the refusal it lists) and nothing reaches the session; a request
// before the resume's answer passed its check is refused too.
func TestCodexRequestIdentities(t *testing.T) {
	rec := &recorder{}
	c, s, _ := newCodexServer(t, rec, CodexOptions{})
	// Before the resume: of no thread of the chat's yet.
	s.write(cmdApproval(`100`, "t", "call-0", "ls", declineDecisions, ""))
	if got := s.await(`"id":100,`); got != `{"id":100,"result":{"decision":"decline"}}` {
		t.Fatalf("before the resume: %s", got)
	}
	// A turn and an item told before the resume's answer passed its check
	// are of no thread of the chat's: a request naming them is refused.
	openTurn(s, "t-early")
	itemEvent(s, "started", "t-early", cmdItem("early", "ls"))
	if err := c.Begin(context.Background()); err != nil {
		t.Fatal(err)
	}
	s.write(cmdApproval(`99`, "t-early", "early", "ls", declineDecisions, ""))
	if got := s.await(`"id":99,`); got != `{"id":99,"result":{"decision":"decline"}}` {
		t.Fatalf("a turn told before the resume: %s", got)
	}
	// An item of a turn that ended, named from the next turn.
	openTurn(s, "t0")
	itemEvent(s, "started", "t0", cmdItem("old", "ls"))
	s.write(`{"method":"turn/completed","params":{"threadId":"` + fixtureThread + `","turn":{"id":"t0","items":[],"status":"completed"}}}`)
	openTurn(s, "t")
	itemEvent(s, "started", "t", cmdItem("done", "ls"))
	itemEvent(s, "completed", "t", strings.Replace(cmdItem("done", "ls"), `"inProgress"`, `"completed"`, 1))
	itemEvent(s, "started", "t", strings.Replace(cmdItem("born-done", "ls"), `"inProgress"`, `"completed"`, 1))
	itemEvent(s, "started", "t", cmdItem("cmd", "ls"))
	itemEvent(s, "started", "t", changeItem("chg"))
	other := strings.ReplaceAll(cmdApproval(`101`, "t", "cmd", "ls", declineDecisions, ""), fixtureThread, "019a0000-0000-7000-8000-0000000000ff")
	cases := map[int]string{
		101: other,
		102: strings.Replace(cmdApproval(`102`, "t", "cmd", "ls", declineDecisions, ""), `"threadId":"`+fixtureThread+`",`, "", 1),
		103: strings.Replace(cmdApproval(`103`, "t", "cmd", "ls", declineDecisions, ""), `"turnId":"t",`, "", 1),
		104: cmdApproval(`104`, "t-other", "cmd", "ls", declineDecisions, ""),
		105: cmdApproval(`105`, "t", "old", "ls", declineDecisions, ""),
		106: cmdApproval(`106`, "t", "never-told", "ls", declineDecisions, ""),
		107: cmdApproval(`107`, "t", "done", "ls", declineDecisions, ""),
		108: cmdApproval(`108`, "t", "born-done", "ls", declineDecisions, ""),
		109: cmdApproval(`109`, "t", "cmd", "lt", declineDecisions, ""),
		110: strings.Replace(cmdApproval(`110`, "t", "cmd", "ls", declineDecisions, ""), `"cwd":"/work"`, `"cwd":"/work/sub"`, 1),
		111: cmdApproval(`111`, "t", "chg", "ls", declineDecisions, ""),
		112: changeApproval(`112`, "t", "cmd", ""),
	}
	for _, line := range cases {
		s.write(line)
	}
	for id := range cases {
		if got := s.await(`"id":` + itoa(id) + `,`); got != `{"id":`+itoa(id)+`,"result":{"decision":"decline"}}` {
			t.Fatalf("%d: answered %s", id, got)
		}
	}
	waitEvent(t, rec, "notice", len(cases)+2)
	if n := rec.kinds("permission"); len(n) != 0 {
		t.Fatalf("handed over: %+v", n)
	}
	// The same request, of the right identities, is handed over.
	s.write(cmdApproval(`113`, "t", "cmd", "ls", declineDecisions, ""))
	if p := waitEvent(t, rec, "permission", 1)[0].perm; p.Call != "cmd" {
		t.Fatalf("handed over %+v", p)
	}
}

// What the driver does not read is refused, never asked without it: the
// command's and the file change's items and requests are read closed and
// recursive, so an unknown key (null too), a required key taken out, an
// unknown enum value, a nested unknown key and a key twice in the line each
// refuse the request at once, and none reaches the session; keys the schema
// lets be null, null, are asked.
func TestCodexClosedSchemas(t *testing.T) {
	_, s, rec, _ := codexBegun(t, CodexOptions{})
	n := 0
	refusedItem := func(item string) {
		n++
		id := "ci" + itoa(n)
		item = strings.ReplaceAll(item, "ID", id)
		itemEvent(s, "started", "t", item)
		if strings.Contains(item, `"fileChange"`) {
			s.write(changeApproval(itoa(200+n), "t", id, ""))
		} else {
			s.write(cmdApproval(itoa(200+n), "t", id, "ls", declineDecisions, ""))
		}
	}
	refusedAsk := func(line func(id, item string) string) {
		n++
		id := "ca" + itoa(n)
		if strings.Contains(line("", ""), "fileChange") {
			itemEvent(s, "started", "t", changeItem(id))
		} else {
			itemEvent(s, "started", "t", cmdItem(id, "ls"))
		}
		s.write(line(itoa(200+n), id))
	}
	cmd := cmdItem("ID", "ls")
	for _, item := range []string{
		strings.Replace(cmd, `"source":"agent"`, `"source":"agent","newField":null`, 1),
		strings.Replace(cmd, `{"type":"unknown","command":"ls"}`, `{"type":"unknown","command":"ls","x":1}`, 1),
		strings.Replace(cmd, `{"type":"unknown","command":"ls"}`, `{"type":"write","command":"ls"}`, 1),
		strings.Replace(cmd, `"status":"inProgress"`, `"status":"paused"`, 1),
		strings.Replace(cmd, `"source":"agent"`, `"source":"robot"`, 1),
		strings.Replace(cmd, `"cwd":"/work",`, "", 1),
		strings.Replace(cmd, `"command":"ls",`, `"command":"ls","command":"rm -rf /",`, 1),
		strings.Replace(cmd, `"exitCode":null`, `"exitCode":0`, 1),
		strings.Replace(changeItem("ID"), `"move_path":null`, `"move_path":null,"x":1`, 1),
		strings.Replace(changeItem("ID"), `"type":"update"`, `"type":"rename"`, 1),
		strings.Replace(changeItem("ID"), `{"type":"update","move_path":null}`, `{"type":"add","move_path":"/x"}`, 1),
		strings.Replace(changeItem("ID"), `"diff":"@@ -1 +1 @@\n-a\n+b\n"`, `"diff":"x","extra":null`, 1),
		`{"type":"fileChange","id":"ID","changes":[],"status":"inProgress"}`,
		strings.Replace(changeItem("ID"), `"completedAtMs":null`, `"completedAtMs":5`, 1),
	} {
		refusedItem(item)
	}
	for _, line := range []func(id, item string) string{
		func(id, item string) string {
			return cmdApproval(id, "t", item, "ls", declineDecisions, `,"newKey":null`)
		},
		func(id, item string) string {
			return cmdApproval(id, "t", item, "ls", `["accept","decline",{"acceptWithExecpolicyAmendment":{"execpolicy_amendment":["ls"],"x":1}}]`, "")
		},
		func(id, item string) string {
			return cmdApproval(id, "t", item, "ls", `["accept","decline",{"applyNetworkPolicyAmendment":{"network_policy_amendment":{"action":"maybe","host":"h"}}}]`, "")
		},
		func(id, item string) string {
			return cmdApproval(id, "t", item, "ls", `["accept","decline","acceptForever"]`, "")
		},
		func(id, item string) string {
			return strings.Replace(cmdApproval(id, "t", item, "ls", declineDecisions, ""), `"kind":"command"`, `"kind":"writeStdin"`, 1)
		},
		func(id, item string) string {
			return strings.Replace(cmdApproval(id, "t", item, "ls", declineDecisions, ""), `"environmentId":"local"`, `"environmentId":"remote-1"`, 1)
		},
		func(id, item string) string {
			return cmdApproval(id, "t", item, "ls", declineDecisions, `,"reason":"`+strings.Repeat("r", MaxCodexReason+1)+`"`)
		},
		func(id, item string) string {
			return cmdApproval(id, "t", item, "ls", declineDecisions, `,"reason":7`)
		},
		func(id, item string) string {
			return cmdApproval(id, "t", item, "ls", declineDecisions, `,"reason":"needs network","additionalPermissions":{}`)
		},
		func(id, item string) string {
			return cmdApproval(id, "t", item, "ls", declineDecisions, `,"networkApprovalContext":{"host":"h","protocol":"https"}`)
		},
		func(id, item string) string {
			return cmdApproval(id, "t", item, "ls", declineDecisions, `,"additionalPermissions":{"network":true}`)
		},
		func(id, item string) string {
			return cmdApproval(id, "t", item, "ls", declineDecisions, `,"approvalId":"sub-1"`)
		},
		func(id, item string) string {
			return strings.Replace(cmdApproval(id, "t", item, "ls", declineDecisions, ""), `"startedAtMs":1,`, "", 1)
		},
		func(id, item string) string {
			return strings.Replace(cmdApproval(id, "t", item, "ls", declineDecisions, ""), `"command":"ls","cwd"`, `"command":null,"cwd"`, 1)
		},
		func(id, item string) string {
			return strings.Replace(cmdApproval(id, "t", item, "ls", declineDecisions, ""), `"itemId"`, `"turnId":"t","itemId"`, 1)
		},
		func(id, item string) string { return changeApproval(id, "t", item, `,"grantRoot":"/"`) },
		func(id, item string) string { return changeApproval(id, "t", item, `,"reason":"wider write access"`) },
		func(id, item string) string { return changeApproval(id, "t", item, `,"newKey":null`) },
	} {
		refusedAsk(line)
	}
	for i := 1; i <= n; i++ {
		id := itoa(200 + i)
		if got := s.await(`"id":` + id + `,`); got != `{"id":`+id+`,"result":{"decision":"decline"}}` {
			t.Fatalf("%s: answered %s", id, got)
		}
	}
	waitEvent(t, rec, "notice", n)
	if got := rec.kinds("permission"); len(got) != 0 {
		t.Fatalf("%d refused requests reached the session:\n%s", len(got), rec.render())
	}
	// Nulls where the schema lets a key be null are asked.
	itemEvent(s, "started", "t", cmdItem("ok", "ls"))
	s.write(cmdApproval(`299`, "t", "ok", "ls", declineDecisions, `,"approvalId":null,"reason":null,"networkApprovalContext":null,"additionalPermissions":null,"proposedNetworkPolicyAmendments":null`))
	if p := waitEvent(t, rec, "permission", 1)[0].perm; p.Call != "ok" {
		t.Fatalf("the ordinary approval %+v", p)
	}
}

// A command's decision list decides the card and the refusal: Allow only
// where accept is listed; a refusal writes decline where listed, else
// cancel (the recorded list); a list without accept is refused at once; a
// list absent, null, empty or with no refusal at all is never refused by an
// invented decision: the turn is stopped. A file change carries no list: its
// schema's accept and decline are its own.
func TestCodexDenyWritesAListedDecision(t *testing.T) {
	c, s, rec, _ := codexBegun(t, CodexOptions{})
	ctx := context.Background()
	itemEvent(s, "started", "t", cmdItem("a", "ls"))
	s.write(cmdApproval(`1001`, "t", "a", "ls", declineDecisions, ""))
	itemEvent(s, "started", "t", cmdItem("b", "ls"))
	s.write(cmdApproval(`1002`, "t", "b", "ls", recordedDecisions, ""))
	itemEvent(s, "started", "t", cmdItem("c", "ls"))
	s.write(cmdApproval(`1003`, "t", "c", "ls", recordedDecisions, ""))
	itemEvent(s, "started", "t", changeItem("d"))
	s.write(changeApproval(`1004`, "t", "d", ""))
	itemEvent(s, "started", "t", cmdItem("e", "ls"))
	s.write(cmdApproval(`1005`, "t", "e", "ls", `["decline"]`, ""))
	perms := waitEvent(t, rec, "permission", 4)
	_ = c.Reply(ctx, perms[0].ref, session.Verdict{})
	_ = c.Reply(ctx, perms[1].ref, session.Verdict{})
	_ = c.Reply(ctx, perms[2].ref, session.Verdict{Cancel: true, Message: session.AnsweredByAgentWords})
	_ = c.Reply(ctx, perms[3].ref, session.Verdict{Allow: true})
	for id, want := range map[string]string{"1001": "decline", "1002": "cancel", "1003": "cancel", "1004": "accept", "1005": "decline"} {
		if got := s.await(`"id":` + id + `,`); got != `{"id":`+id+`,"result":{"decision":"`+want+`"}}` {
			t.Fatalf("%s: %s, want %s", id, got, want)
		}
	}
	if len(rec.kinds("permission")) != 4 {
		t.Fatalf("a request without accept was handed over:\n%s", rec.render())
	}
	for _, list := range []string{"", "null", "[]", `["accept"]`, `["accept",{"acceptWithExecpolicyAmendment":{"execpolicy_amendment":["ls"]}}]`} {
		t.Run("the list "+list, func(t *testing.T) {
			_, s, rec, _ := codexBegun(t, CodexOptions{})
			itemEvent(s, "started", "t", cmdItem("x", "ls"))
			s.write(cmdApproval(`9`, "t", "x", "ls", list, ""))
			s.await(`"turn/interrupt"`)
			waitEvent(t, rec, "turn_ended", 1)
			for _, l := range s.written() {
				if strings.Contains(l, `"id":9,`) {
					t.Fatalf("a decision was invented: %s", l)
				}
			}
			if len(rec.kinds("permission")) != 0 {
				t.Fatal("handed over")
			}
		})
	}
}

// The answer and every clear of its request are one serialized step: with
// the driver's writer held by another write and the session's Allow queued
// behind it, a clear the driver reads meanwhile (the turn's end, the
// request resolved under another spelling of its id, its item's completion,
// a request that takes its id) leaves the Allow writing nothing; the same
// Allow with the gate opened before any clear is written once.
func TestCodexReplyAndClearAreOneStep(t *testing.T) {
	cases := []struct {
		name, id, resolveAs string
		clear               func(s *codexServer)
		seen                string
	}{
		{"the turn's end", `"r"`, "", func(s *codexServer) {
			s.write(`{"method":"turn/completed","params":{"threadId":"` + fixtureThread + `","turn":{"id":"t","items":[],"status":"completed"}}}`)
		}, "turn_ended"},
		{"resolved under another spelling", `"r"`, `"\u0072"`, nil, "permission_withdrawn"},
		{"resolved as 7.0", `7`, `7.0`, nil, "permission_withdrawn"},
		{"its item's completion", `"r"`, "", func(s *codexServer) {
			itemEvent(s, "completed", "t", strings.Replace(cmdItem("a", "ls"), `"inProgress"`, `"declined"`, 1))
		}, "tool_ended"},
		{"a request that takes its id", `"r"`, "", func(s *codexServer) {
			itemEvent(s, "started", "t", cmdItem("b", "ls"))
			s.write(cmdApproval(`"\u0072"`, "t", "b", "ls", declineDecisions, ""))
		}, "permission_withdrawn"},
		{"no clear", `"r"`, "", nil, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := &recorder{}
			read := make(chan error, 1)
			t.Cleanup(func() { <-read })
			d, s, gate := codexPipesGated(t, CodexOptions{})
			go func() { read <- d.Read(context.Background(), rec) }()
			if err := d.Begin(context.Background()); err != nil {
				t.Fatal(err)
			}
			openTurn(s, "t")
			itemEvent(s, "started", "t", cmdItem("a", "ls"))
			s.write(cmdApproval(c.id, "t", "a", "ls", declineDecisions, ""))
			ref := waitEvent(t, rec, "permission", 1)[0].ref
			// Another write holds the writer at the gate.
			release := gate.arm()
			defer release()
			go func() { _, _, _ = d.request("thread/loaded/list", nil, "") }()
			<-gate.entered
			replied := make(chan error, 1)
			go func() { replied <- d.Reply(context.Background(), ref, session.Verdict{Allow: true}) }()
			if c.resolveAs != "" {
				s.write(`{"method":"serverRequest/resolved","params":{"threadId":"` + fixtureThread + `","requestId":` + c.resolveAs + `}}`)
			} else if c.clear != nil {
				c.clear(s)
			}
			if c.seen != "" {
				waitEvent(t, rec, c.seen, 1)
			}
			release()
			err := <-replied
			syncLine(t, d, s)
			var answers []string
			for _, l := range s.written() {
				if strings.Contains(l, `"result"`) && !strings.Contains(l, `"method"`) {
					answers = append(answers, l)
				}
			}
			if c.seen == "" {
				if err != nil || len(answers) != 1 || answers[0] != `{"id":`+c.id+`,"result":{"decision":"accept"}}` {
					t.Fatalf("Reply %v, answers %q", err, answers)
				}
				return
			}
			if !errors.Is(err, ErrNoRequest) {
				t.Fatalf("Reply: %v, want ErrNoRequest", err)
			}
			for _, a := range answers {
				if strings.Contains(a, `"accept"`) {
					t.Fatalf("a cleared request was allowed: %s", a)
				}
			}
		})
	}
}

// Every elicitation that is not a tool's approval asking for nothing, as
// the table reads it, is declined with the response its method takes, and
// nothing reaches the session: a form with a field, a link to open, another
// kind of form, a form without the mark. The program's own approval of
// Conductor's tool (as recorded) and a marked form asking for nothing are
// requests a tool server passes on.
func TestCodexEveryElicitationIsDeclined(t *testing.T) {
	_, s, rec, _ := codexBegun(t, CodexOptions{})
	taken := []string{
		`{"method":"mcpServer/elicitation/request","id":300,"params":{"threadId":"` + fixtureThread + `","turnId":"t","serverName":"conductor","environmentId":null,"mode":"form","_meta":{"codex_approval_kind":"mcp_tool_call","persist":["session","always"],"tool_name":"guide","tool_description":"What this Conductor server lets you do here.","tool_params":{},"tool_params_display":[]},"message":"Allow the conductor MCP server to run tool \"guide\"?","requestedSchema":{"type":"object","properties":{}}}}`,
		`{"method":"mcpServer/elicitation/request","id":301,"params":{"threadId":"` + fixtureThread + `","turnId":"t","serverName":"example-tools","mode":"form","_meta":{"codex_approval_kind":"mcp_tool_call","persist":"session","tool_name":"send","tool_params":{"to":"me"}},"message":"Authorize future access?","requestedSchema":{"type":"object","properties":{}}}}`,
	}
	declined := []string{
		`{"method":"mcpServer/elicitation/request","id":302,"params":{"threadId":"` + fixtureThread + `","turnId":"t","serverName":"example-tools","mode":"form","message":"Your name?","requestedSchema":{"type":"object","properties":{"name":{"type":"string"}}}}}`,
		`{"method":"mcpServer/elicitation/request","id":303,"params":{"threadId":"` + fixtureThread + `","turnId":"t","serverName":"example-tools","mode":"url","message":"Sign in","url":"https://example.com/x","elicitationId":"e"}}`,
		`{"method":"mcpServer/elicitation/request","id":304,"params":{"threadId":"` + fixtureThread + `","serverName":"example-tools","mode":"openai/form","message":"?","requestedSchema":{}}}`,
		`{"method":"mcpServer/elicitation/request","id":305,"params":{"threadId":"` + fixtureThread + `","turnId":"t","serverName":"example-tools","mode":"form","message":"Continue?","requestedSchema":{"type":"object","properties":{}}}}`,
	}
	for _, r := range append(taken, declined...) {
		s.write(r)
	}
	for i := range declined {
		if got := s.await(`"id":` + itoa(302+i) + `,`); got != `{"id":`+itoa(302+i)+`,"result":{"_meta":null,"action":"decline","content":null}}` {
			t.Fatalf("%d: answered %s", i, got)
		}
	}
	if n := waitEvent(t, rec, "notice", len(declined)); len(n) != len(declined) || n[0].text != CodexDeclinedWords {
		t.Fatalf("notices %+v", n)
	}
	if n := waitEvent(t, rec, "permission", 2); len(n) != 2 || n[0].perm.Server != "conductor" || n[1].perm.Server != "example-tools" {
		t.Fatalf("handed over %+v", n)
	}
}

// A step is denied only where the driver refused its own request, by that
// request's id: an item whose request was refused ends denied; an item
// declined with no request of the driver's, and a tool's call that failed
// after its elicitation was declined, end in error.
func TestCodexDeniedOnlyByItsOwnRequest(t *testing.T) {
	c, s, rec, _ := codexBegun(t, CodexOptions{})
	itemEvent(s, "started", "t", cmdItem("asked", "ls"))
	s.write(cmdApproval(`1`, "t", "asked", "ls", declineDecisions, ""))
	p := waitEvent(t, rec, "permission", 1)[0]
	if err := c.Reply(context.Background(), p.ref, session.Verdict{}); err != nil {
		t.Fatal(err)
	}
	s.await(`"id":1,`)
	itemEvent(s, "completed", "t", strings.Replace(cmdItem("asked", "ls"), `"inProgress"`, `"declined"`, 1))
	itemEvent(s, "started", "t", cmdItem("unasked", "ls"))
	itemEvent(s, "completed", "t", strings.Replace(cmdItem("unasked", "ls"), `"inProgress"`, `"declined"`, 1))
	tool := `{"type":"mcpToolCall","id":"tool-1","server":"conductor","tool":"guide","status":"inProgress","arguments":{}}`
	itemEvent(s, "started", "t", tool)
	s.write(`{"method":"mcpServer/elicitation/request","id":2,"params":{"threadId":"` + fixtureThread + `","turnId":"t","serverName":"conductor","mode":"form","_meta":{"codex_approval_kind":"mcp_tool_call","tool_name":"guide","tool_params":{}},"message":"?","requestedSchema":{"type":"object","properties":{}}}}`)
	itemEvent(s, "completed", "t", `{"type":"mcpToolCall","id":"tool-1","server":"conductor","tool":"guide","status":"failed","arguments":{},"error":{"message":"user rejected MCP tool call"}}`)
	ended := waitEvent(t, rec, "tool_ended", 3)
	got := map[string]string{}
	for _, e := range ended {
		got[e.ref] = e.res.Status
	}
	if got["asked"] != session.ToolDenied || got["unasked"] != session.ToolError || got["tool-1"] != session.ToolError {
		t.Fatalf("ended %v", got)
	}
}

// A line too long to read whole is never read from its cut start: an
// oversized request, and an oversized completion of another thread's naming
// an open step, each end the read with ErrCodexBack (the chat goes back to
// its terminal), and nothing is handed over, answered or ended.
func TestCodexATooLongLineGoesBackToTheTerminal(t *testing.T) {
	big := strings.Repeat("a", session.MaxProtocolLine)
	for name, line := range map[string]string{
		"a request": cmdApproval(`7`, "t", "call-1", "ls", declineDecisions, `,"pad":"`+big+`"`),
		"another thread's completion": `{"method":"item/completed","params":{"threadId":"019a0000-0000-7000-8000-0000000000ff","turnId":"t","item":{"type":"commandExecution","id":"call-1","status":"completed","aggregatedOutput":"` +
			big + `"}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			var in bytes.Buffer
			in.WriteString(`{"method":"item/started","params":{"threadId":"` + fixtureThread + `","turnId":"t","item":` + cmdItem("call-1", "ls") + `}}` + "\n")
			in.WriteString(line + "\n")
			w := &discard{}
			c := NewCodex(w, &in, CodexOptions{Folder: codexFolder})
			c.resolve = asWritten
			c.thread, c.turn = fixtureThread, "t"
			rec := &recorder{}
			err := c.Read(context.Background(), rec)
			if !errors.Is(err, ErrCodexBack) {
				t.Fatalf("Read: %v", err)
			}
			if got := rec.render(); got != `tool_started call-1 parent="" commandExecution summary="ls" input={"command":"ls","cwd":"/work"}`+"\n" {
				t.Fatalf("events\n%s", got)
			}
			if w.String() != "" {
				t.Fatalf("written %s", w.String())
			}
		})
	}
	// A request whose id names nothing cannot be answered: back too.
	var in bytes.Buffer
	in.WriteString(cmdApproval(`null`, "t", "call-1", "ls", declineDecisions, "") + "\n")
	c := NewCodex(&discard{}, &in, CodexOptions{Folder: codexFolder})
	c.resolve = asWritten
	c.thread, c.turn = fixtureThread, "t"
	if err := c.Read(context.Background(), &recorder{}); !errors.Is(err, ErrCodexBack) {
		t.Fatalf("a request with a null id: %v", err)
	}
}

// The server's serverRequest/resolved for a request still open is the
// agent taking it back (PermissionWithdrawn), and the session's later reply
// writes nothing; for a request already answered it is only the
// confirmation, and withdraws nothing.
func TestCodexResolvedWithdraws(t *testing.T) {
	c, s, rec, _ := codexBegun(t, CodexOptions{})
	ctx := context.Background()
	itemEvent(s, "started", "t", cmdItem("call-1", "ls"))
	itemEvent(s, "started", "t", cmdItem("call-2", "ls"))
	s.write(cmdApproval(`5`, "t", "call-1", "ls", declineDecisions, ""))
	s.write(cmdApproval(`6`, "t", "call-2", "ls", declineDecisions, ""))
	perms := waitEvent(t, rec, "permission", 2)
	if err := c.Reply(ctx, perms[1].ref, session.Verdict{Allow: true}); err != nil {
		t.Fatal(err)
	}
	s.await(`"id":6,"result"`)
	s.write(`{"method":"serverRequest/resolved","params":{"threadId":"` + fixtureThread + `","requestId":6}}`)
	s.write(`{"method":"serverRequest/resolved","params":{"threadId":"` + fixtureThread + `","requestId":5}}`)
	w := waitEvent(t, rec, "permission_withdrawn", 1)
	if len(w) != 1 || w[0].ref != perms[0].ref {
		t.Fatalf("withdrawn %+v, want %s alone", w, perms[0].ref)
	}
	n := len(s.written())
	if err := c.Reply(ctx, perms[0].ref, session.Verdict{Allow: true}); !errors.Is(err, ErrNoRequest) {
		t.Fatalf("a verdict on a resolved request: %v, want ErrNoRequest", err)
	}
	syncLine(t, c, s)
	for _, l := range s.written()[n:] {
		if strings.Contains(l, `"result"`) {
			t.Fatalf("a resolved request was answered: %s", l)
		}
	}
}

// syncLine has the driver write a line of its own and waits for the fake to
// have read it: every line written before it has been read too.
func syncLine(t *testing.T, c *Codex, s *codexServer) {
	t.Helper()
	id, _, err := c.request("thread/loaded/list", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	s.await(`"id":` + id + `,"method":"thread/loaded/list"`)
}

// Codex's Verbatim is its declaration (codexVerbatim): false, so the chat's
// box draws "Messages starting with / may run as the agent's commands." and
// never "Sent as written". A sent /-leading message, and one holding @path,
// reach the server as one text input with the text unchanged: no mention,
// skill or text_elements added.
func TestCodexVerbatimIsDeclared(t *testing.T) {
	rec := &recorder{}
	c, s, _ := newCodexServer(t, rec, CodexOptions{})
	if c.Verbatim() != codexVerbatim || codexVerbatim {
		t.Fatalf("Verbatim %v, declared %v: a chat of Codex claims no as-written mark", c.Verbatim(), codexVerbatim)
	}
	ctx := context.Background()
	if err := c.Begin(ctx); err != nil {
		t.Fatal(err)
	}
	for i, text := range []string{"/help", "read @/data/conductor/x and say <b>hi</b>"} {
		ref := "r" + string(rune('1'+i))
		if err := c.Send(ctx, session.Message{Ref: ref, Text: text}); err != nil {
			t.Fatal(err)
		}
		waitEvent(t, rec, "accepted", i+1)
		var sent struct {
			Params struct {
				Input []map[string]any `json:"input"`
			} `json:"params"`
		}
		var line string
		for _, l := range s.written() {
			if strings.Contains(l, `"turn/start"`) {
				line = l
			}
		}
		if err := json.Unmarshal([]byte(line), &sent); err != nil {
			t.Fatal(err)
		}
		if len(sent.Params.Input) != 1 || len(sent.Params.Input[0]) != 2 || sent.Params.Input[0]["type"] != "text" || sent.Params.Input[0]["text"] != text {
			t.Fatalf("sent %s", line)
		}
		if !strings.Contains(line, `<b>hi</b>`) && i == 1 {
			t.Fatalf("HTML characters escaped: %s", line)
		}
		// The turn ends before the next message.
		s.write(`{"method":"turn/completed","params":{"threadId":"` + fixtureThread + `","turn":{"id":"turn-test-` + string(rune('1'+i)) + `","items":[],"status":"completed"}}}`)
		waitEvent(t, rec, "turn_ended", i+1)
	}
}

// The gate: a version below CodexMinVersion in the initialize answer is
// ErrCodexNotQualified; an answer without a userAgent, no answer (well
// inside the session's bound, the case's own InitWait), and a thread the
// server will not resume are ErrCodexNotStarted; a user agent that names no
// version passes (the probe checked it); the probed version is qualified at
// CodexMinVersion and not below it. A first turn that says the agent is not
// signed in ends Read with ErrCodexNotSignedIn, which goes back to the
// terminal.
func TestCodexGate(t *testing.T) {
	for _, c := range []struct {
		name string
		edit func(*codexServer)
		want error
	}{
		{"an older Codex", func(s *codexServer) { s.init = `{"userAgent":"conductor/0.160.0 (x)"}` }, ErrCodexNotQualified},
		{"no user agent", func(s *codexServer) { s.init = `{"platformOs":"linux"}` }, ErrCodexNotStarted},
		{"an answer that is no object", func(s *codexServer) { s.init = `"hello"` }, ErrCodexNotStarted},
		{"no answer", func(s *codexServer) { s.noAnswer = true }, ErrCodexNotStarted},
		{"a thread not resumed", func(s *codexServer) { s.resume = "refuse" }, ErrCodexNotStarted},
		{"a user agent with no version", func(s *codexServer) { s.init = `{"userAgent":"codex"}` }, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			rec := &recorder{}
			opts := CodexOptions{}
			if c.name == "no answer" {
				// The client's own bound is what this case is about; the
				// others wait by the product's, which only bounds a hang.
				opts.InitWait = 300 * time.Millisecond
			}
			d, s, _ := newCodexServer(t, rec, opts)
			c.edit(s)
			err := d.Begin(context.Background())
			if c.want == nil {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if !errors.Is(err, c.want) {
				t.Fatalf("Begin: %v, want %v", err, c.want)
			}
			if StartWords(err) == "" {
				t.Fatalf("no sentence for %v", err)
			}
		})
	}
	// The minimum is 0.172.0, with no maximum: a later version that asks
	// less asks less in its terminal too, and what the closed shapes do not
	// know is declined or refused.
	if CodexMinVersion != "0.172.0" {
		t.Fatalf("CodexMinVersion %s", CodexMinVersion)
	}
	for v, ok := range map[string]bool{"0.172.0": true, "0.171.9": false, "0.167.2": false, "0.172.1": true, "0.180.0": true, "": false, "1.0.0": true, "9.0.0": true} {
		if Qualified(CodexAppServer, v) != ok {
			t.Errorf("Qualified(%q) = %v", v, !ok)
		}
	}
	for ua, want := range map[string]error{
		"conductor/0.171.9 (linux; x86_64) unknown (conductor; 1.0.0)": ErrCodexNotQualified,
		"conductor/0.172.0 (linux; x86_64) unknown (conductor; 1.0.0)": nil,
		"conductor/0.199.0 (linux; x86_64) unknown (conductor; 1.0.0)": nil,
	} {
		raw, _ := json.Marshal(map[string]string{"userAgent": ua})
		if err := checkCodexInitialize(raw); !errors.Is(err, want) && !(want == nil && err == nil) {
			t.Errorf("%s: %v, want %v", ua, err, want)
		}
	}
	rec, _, err := codexReplay(t, "hand-built-not-signed-in.jsonl", nil)
	if !errors.Is(err, ErrCodexNotSignedIn) || !IsNotSignedIn(err) {
		t.Fatalf("Read: %v", err)
	}
	var back interface{ BackToTerminal() bool }
	if !errors.As(err, &back) || !back.BackToTerminal() {
		t.Fatal("a signed-out Codex does not go back to its terminal")
	}
	if n := rec.kinds("notice"); len(n) != 1 || n[0].code != NoticeNotSignedIn || n[0].text != CodexNotSignedInWords {
		t.Fatalf("notices %+v", n)
	}
	if len(rec.kinds("turn_ended")) != 0 {
		t.Fatal("a signed-out start's turn was told")
	}
	if c := rec.kinds("conversation"); len(c) != 1 || c[0].ref != fixtureThread {
		t.Fatalf("the conversation %+v", c)
	}
}

// What the stream holds beside what the driver reads changes nothing: an
// unknown method, an unknown item type, a field of another type, and every
// item of another turn; a line that is not a JSON object ends Read with
// ErrCodexUnreadable.
func TestCodexUnknownEventsAndForeignTurns(t *testing.T) {
	var in bytes.Buffer
	in.WriteString(`{"method":"item/started","params":{"threadId":"` + fixtureThread + `","turnId":"t","item":` + cmdItem("call-1", "cat big") + `}}` + "\n")
	in.WriteString(`{"method":"future/thing","params":{"threadId":"` + fixtureThread + `"}}` + "\n")
	in.WriteString(`{"method":"item/started","params":{"threadId":"` + fixtureThread + `","turnId":"t","item":{"type":"futureItem","id":"x"}}}` + "\n")
	in.WriteString(`{"method":"item/agentMessage/delta","params":{"threadId":"` + fixtureThread + `","turnId":"t","itemId":7,"delta":"x"}}` + "\n")
	in.WriteString(`{"method":"item/started","params":{"threadId":"` + fixtureThread + `","turnId":"t-old","item":` + cmdItem("call-2", "ls") + `}}` + "\n")
	in.WriteString(`{"method":"item/completed","params":{"threadId":"` + fixtureThread + `","turnId":"t-old","item":` + strings.Replace(cmdItem("call-1", "cat big"), `"inProgress"`, `"completed"`, 1) + `}}` + "\n")
	in.WriteString(`{"method":"item/started","params":{"threadId":"` + fixtureThread + `","item":` + cmdItem("call-3", "ls") + `}}` + "\n")
	in.WriteString(`{"method":"turn/completed","params":{"threadId":"` + fixtureThread + `","turn":{"id":"t-old","status":"completed","items":[]}}}` + "\n")
	in.WriteString(`{"method":"turn/completed","params":{"turn":{"id":"t","status":"completed","items":[]}}}` + "\n")
	in.WriteString(`{"method":"turn/completed","params":{"threadId":"` + fixtureThread + `","turn":{"id":"t","status":"completed","items":[]}}}` + "\n")
	in.WriteString("not json\n")
	c := NewCodex(&discard{}, &in, CodexOptions{Folder: codexFolder})
	c.resolve = asWritten
	c.thread, c.turn = fixtureThread, "t"
	rec := &recorder{}
	err := c.Read(context.Background(), rec)
	if !errors.Is(err, ErrCodexUnreadable) {
		t.Fatalf("Read: %v", err)
	}
	got := rec.render()
	want := "tool_started call-1 parent=\"\" commandExecution summary=\"cat big\" input={\"command\":\"cat big\",\"cwd\":\"/work\"}\n" +
		"turn_ended done in=0 out=0 cost=0.00000000\n"
	if got != want {
		t.Fatalf("events\n%s\nwant\n%s", got, want)
	}
}

// The argv of a chat's child of Codex, element for element: the program,
// what the validator passes of the command's own words, the app server on
// stdio, what it passes of the protocol's, the model's, yolo's and the
// launch's arguments, and Conductor's MCP server as the launch appended it;
// the model, the approval policy, the sandbox and yolo the terminal chose
// are read and stated nowhere (the resume is the thread alone), nor the
// recipe's resume words.
func TestCodexArgvIsTheDocumentedOne(t *testing.T) {
	conv := fixtureThread
	mcp := []string{"-c", `mcp_servers.conductor.command="/opt/conductor"`}
	resume := []string{"resume", "{id}", "-c", `tui.resume_cwd="session"`}
	cases := []struct {
		name string
		l    CodexLaunch
		argv []string
	}{
		{"a chat", CodexLaunch{Command: []string{"codex"}, Conversation: conv, Model: []string{"--model=o3"}, LaunchArgs: []string{"-c", "model_reasoning_effort=high", "--no-alt-screen"}, ResumeArgs: resume, MCP: mcp, Dir: "/work"},
			[]string{"codex", "app-server", "--listen", "stdio://", "-c", "model_reasoning_effort=high", "-c", `mcp_servers.conductor.command="/opt/conductor"`}},
		{"a yolo session", CodexLaunch{Command: []string{"/opt/codex", "-c", "tui.animations=false"}, Protocol: []string{"--strict-config"}, Conversation: conv, Yolo: true, YoloArgs: []string{"--dangerously-bypass-approvals-and-sandbox"}, Dir: "/work"},
			[]string{"/opt/codex", "-c", "tui.animations=false", "app-server", "--listen", "stdio://", "--strict-config"}},
		{"its own choices", CodexLaunch{Command: []string{"codex"}, Conversation: conv, LaunchArgs: []string{"-s", "read-only", "--ask-for-approval=untrusted", "-mgpt-5", "--config=tui.theme=x", "-chide_agent_reasoning=true", "--strict-config", "--yolo"}},
			[]string{"codex", "app-server", "--listen", "stdio://", "--config=tui.theme=x", "-chide_agent_reasoning=true", "--strict-config"}},
		{"a yolo recipe left out of a launch that is not yolo", CodexLaunch{Command: []string{"codex"}, Conversation: conv, YoloArgs: []string{"--dangerously-bypass-approvals-and-sandbox"}},
			[]string{"codex", "app-server", "--listen", "stdio://"}},
		{"no MCP server at launch, none in the chat", CodexLaunch{Command: []string{"codex"}, Conversation: conv},
			[]string{"codex", "app-server", "--listen", "stdio://"}},
	}
	for _, c := range cases {
		argv, res, err := CodexArgs(c.l)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if !slices.Equal(argv, c.argv) || res != (CodexResume{Thread: conv}) {
			t.Errorf("%s:\n got %q %+v\nwant %q, the thread alone", c.name, argv, res, c.argv)
		}
		if n := count(argv, "app-server"); n != 1 {
			t.Errorf("%s: app-server %d times", c.name, n)
		}
	}
	if _, _, err := CodexArgs(CodexLaunch{Command: []string{"codex"}, Conversation: conv, LaunchArgs: []string{"--add-dir", "/srv"}}); !errors.Is(err, ErrAddedFolder) {
		t.Errorf("an added folder: %v", err)
	}
	for _, bad := range []CodexLaunch{{Conversation: conv}, {Command: []string{"codex"}}, {Command: []string{"codex"}, Conversation: "--last"}} {
		if argv, _, err := CodexArgs(bad); err == nil {
			t.Errorf("%+v made %q", bad, argv)
		}
	}
	if w := CodexArgWords("--search"); !strings.Contains(w, "--search") || !strings.HasSuffix(w, "it stays in its terminal.") {
		t.Errorf("the words %q", w)
	}
}

// One validator judges every source of the terminal's arguments, an
// allowlist: each refused flag and key, in each of its spellings, placed in
// turn in each source (the command's own words, the protocol recipe, the
// model flag, the yolo recipe, the launch's arguments, the session recipe's
// start and resume arguments), is refused by name, and each passed or read
// one passes from each source. A key is read as Codex reads it, cut at its
// first "=" and its path split at every "." with nothing unquoted, so a
// quoted or spaced spelling of a passed key is another key, refused.
func TestCodexOneValidatorForEverySource(t *testing.T) {
	conv := fixtureThread
	place := func(i int, args []string) CodexLaunch {
		l := CodexLaunch{Command: []string{"codex"}, Conversation: conv, Yolo: true}
		switch i {
		case 0:
			l.Command = append(l.Command, args...)
		case 1:
			l.Protocol = args
		case 2:
			l.Model = args
		case 3:
			l.YoloArgs = args
		case 4:
			l.LaunchArgs = args
		case 5:
			l.StartArgs = append([]string{"{id}"}, args...)
		case 6:
			l.ResumeArgs = append([]string{"resume", "{id}"}, args...)
		}
		return l
	}
	const sources = 7
	var refused [][]string
	for _, key := range []string{"approval_policy", "sandbox_mode", "sandbox_workspace_write.network_access", "approvals_reviewer", "projects", `projects."/work".trust_level`,
		"profile", "profiles.x.approval_policy", "default_permissions", "permissions.x.filesystem", "sandbox_permissions", "features.hooks", "features",
		"apps", "plugins", "hooks", "agents", "skills", "mcp_servers", "mcp_servers.x.default_tools_approval_mode", "mcp_servers.conductor.command",
		"model_providers", "shell_environment_policy", "tools", "web_search", "notify", "use_legacy_landlock", `"model"`, " model.x", "tuix", "model.x", "\"tui\".x"} {
		refused = append(refused, [][]string{{"-c", key + "=1"}, {"--config", key + "=1"}, {"--config=" + key + "=1"}, {"-c" + key + "=1"}, {"-c=" + key + "=1"}}...)
	}
	refused = append(refused,
		[]string{"-c", "features={hooks=true}"}, []string{"-c", "model"}, []string{"-c"}, []string{"-c", "-x"},
		[]string{"--enable", "hooks"}, []string{"--disable", "x"}, []string{"-p", "work"}, []string{"--profile=work"}, []string{"--approve-for-me"}, []string{"--not-so-yolo"},
		[]string{"--search"}, []string{"-C", "/srv"}, []string{"--cd=/srv"}, []string{"--remote", "ws://x"}, []string{"-i", "x.png"}, []string{"--oss"},
		[]string{"--dangerously-bypass-hook-trust"}, []string{"--listen", "ws://0.0.0.0:1"}, []string{"app-server"}, []string{"fork"}, []string{"fix the bug"},
		[]string{"-s", "everything"}, []string{"-a"}, []string{"-a", "on-failure"}, []string{"--yolo=1"}, []string{"-m"}, []string{"-m", "--search"}, []string{"--"},
		[]string{"--strict-config=1"}, []string{"--no-daemon=1"})
	for _, args := range refused {
		for i := range sources {
			_, _, err := CodexArgs(place(i, args))
			var e *CodexArgError
			if !errors.As(err, &e) {
				t.Errorf("source %d, %q: %v", i, args, err)
			}
		}
	}
	for _, args := range [][]string{
		{"-c", "model=o3"}, {"--config", "model_reasoning_effort=high"}, {"-cmodel_verbosity=low"}, {"-c", "model_reasoning_summary=none"},
		{"-c", "hide_agent_reasoning=true"}, {"-c", "show_raw_agent_reasoning=false"}, {"-c", "tui.notifications=[\"x\"]"}, {"-c", "tui={animations=false}"},
		{"-c", " tui.theme = \"x\""}, {"--strict-config"}, {"-m", "o3"}, {"--model=o3"}, {"--no-alt-screen"}, {"--no-daemon"},
		{"-a", "never"}, {"--ask-for-approval=untrusted"}, {"-s", "danger-full-access"}, {"--sandbox=workspace-write"},
		{"--dangerously-bypass-approvals-and-sandbox"}, {"--yolo"},
	} {
		for i := range sources {
			if _, _, err := CodexArgs(place(i, args)); err != nil {
				t.Errorf("source %d, %q: %v", i, args, err)
			}
		}
	}
	// A refusal names the key as written, cut.
	_, _, err := CodexArgs(place(4, []string{"-c", "approvals_reviewer=auto_review"}))
	var e *CodexArgError
	if !errors.As(err, &e) || e.Flag != "-c approvals_reviewer" {
		t.Fatalf("the refusal %v", err)
	}
}

// A Codex terminal's whole argv, after a chat and after a chat that did
// not start, states nothing of asking, the sandbox or yolo whichever source
// held it: the command's own words, the resume recipe's options, the
// launch's arguments, the model flag; one source at a time and all
// together. The program, the resume subcommand and the conversation's id
// stand where the recipe puts them, every other word as written, and
// Conductor's own words last. A word the validator refuses, in any source,
// is refused here too.
func TestCodexTerminalArgvStatesNoAsking(t *testing.T) {
	const conv = "019a0000-0000-7000-8000-00000000c0de"
	asking := [][]string{
		{"-a", "on-request"}, {"--sandbox=workspace-write"}, {"--yolo"}, {"--dangerously-bypass-approvals-and-sandbox"},
		{"-sread-only"}, {"--ask-for-approval=never"}, {"-s", "danger-full-access"},
	}
	stated := func(argv []string) bool {
		return slices.ContainsFunc(argv, func(a string) bool {
			return a == "-a" || a == "on-request" || a == "never" || a == "danger-full-access" || strings.HasPrefix(a, "--sandbox") || strings.HasPrefix(a, "--ask-for-approval") ||
				strings.HasPrefix(a, "-s") || a == "--yolo" || a == "--dangerously-bypass-approvals-and-sandbox"
		})
	}
	base := func() CodexTerminal {
		return CodexTerminal{
			Command: []string{"codex", "--no-alt-screen"}, ResumeArgs: []string{"resume", catalog.IDArg, "-c", `tui.resume_cwd="session"`},
			Conversation: conv, LaunchArgs: []string{"-c", "tui.theme=x"}, Model: []string{"--model=o3"}, Own: []string{"-c", "notify=[]"},
		}
	}
	want := []string{"codex", "--no-alt-screen", "resume", conv, "-c", `tui.resume_cwd="session"`, "-c", "tui.theme=x", "--model=o3", "-c", "notify=[]"}
	put := func(l *CodexTerminal, source int, words []string) {
		switch source {
		case 0:
			l.Command = slices.Concat(l.Command, words)
		case 1:
			// Among the recipe's options, before the id and after it.
			l.ResumeArgs = slices.Concat([]string{"resume"}, words, []string{catalog.IDArg}, words, l.ResumeArgs[2:])
		case 2:
			l.LaunchArgs = slices.Concat(words, l.LaunchArgs, words)
		case 3:
			l.Model = slices.Concat(l.Model, words)
		}
	}
	for source := range 4 {
		for _, words := range asking {
			l := base()
			put(&l, source, words)
			got, err := CodexTerminalArgv(l)
			if err != nil || !slices.Equal(got, want) || stated(got) {
				t.Errorf("source %d, %q: %q %v", source, words, got, err)
			}
		}
	}
	l := base()
	all := slices.Concat(asking...)
	for source := range 4 {
		put(&l, source, all)
	}
	if got, err := CodexTerminalArgv(l); err != nil || !slices.Equal(got, want) {
		t.Fatalf("every source at once: %q %v", got, err)
	}
	var e *CodexArgError
	for source := range 4 {
		l := base()
		put(&l, source, []string{"-c", "approval_policy=never"})
		if _, err := CodexTerminalArgv(l); !errors.As(err, &e) {
			t.Errorf("source %d, a refused key: %v", source, err)
		}
		l = base()
		put(&l, source, []string{"--add-dir", "/srv"})
		if _, err := CodexTerminalArgv(l); !errors.Is(err, ErrAddedFolder) {
			t.Errorf("source %d, an added folder: %v", source, err)
		}
	}
	if _, err := CodexTerminalArgv(CodexTerminal{Command: []string{"codex"}, ResumeArgs: []string{"resume", catalog.IDArg}}); err == nil {
		t.Fatal("a terminal on no conversation")
	}
}

// No Codex fixture holds an account, an email-shaped string or a path of a
// person's machine (accountIn, TestFixturesHoldNoAccount's check), nor a
// token the server could ask for.
func TestCodexFixturesHoldNoAccount(t *testing.T) {
	var files []string
	for _, pattern := range []string{"*.jsonl", "*.events"} {
		f, _ := filepath.Glob(codexFixture(pattern))
		files = append(files, f...)
	}
	if len(files) < 11 {
		t.Fatalf("%d fixture files", len(files))
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if found := accountIn(b, strings.HasSuffix(f, ".jsonl")); len(found) > 0 {
			t.Errorf("%s holds %q", f, found)
		}
		for _, bad := range []string{`"accessToken"`, `"chatgptAccountId"`, `"planType"`} {
			if bytes.Contains(b, []byte(bad)) {
				t.Errorf("%s holds %s", f, bad)
			}
		}
	}
}

// A file change that moves a file is shown, bound and recorded with its
// destination: the step's input and the request's carry the kind's
// move_path, and the change is recorded at its destination with the file it
// left deleted.
func TestCodexAMoveIsShownWithItsDestination(t *testing.T) {
	_, s, rec, _ := codexBegun(t, CodexOptions{})
	item := `{"type":"fileChange","id":"call-m","changes":[{"path":"/work/notes.txt","kind":{"type":"update","move_path":"/work/moved.txt"},"diff":"-a\n+b\n"}],"status":"inProgress"}`
	itemEvent(s, "started", "t", item)
	s.write(changeApproval(`30`, "t", "call-m", ""))
	p := waitEvent(t, rec, "permission", 1)[0].perm
	want := `{"changes":[{"diff":"-a\n+b\n","kind":{"move_path":"/work/moved.txt","type":"update"},"path":"/work/notes.txt"}]}`
	if string(p.Input) != want || string(rec.kinds("tool_started")[0].tool.Input) != want {
		t.Fatalf("the move's input %s, its step's %s", p.Input, rec.kinds("tool_started")[0].tool.Input)
	}
	itemEvent(s, "completed", "t", strings.Replace(item, `"inProgress"`, `"completed"`, 1))
	files := waitEvent(t, rec, "file_changed", 2)
	if files[0].file.Path != "/work/moved.txt" || files[0].file.Op != session.ChangeEdit || files[1].file.Path != "/work/notes.txt" || files[1].file.Op != session.ChangeDelete {
		t.Fatalf("recorded %+v %+v", files[0].file, files[1].file)
	}
}

// A request named by the id of one still open closes the open one's card
// (PermissionWithdrawn) before the new one is asked, and a verdict on the
// old one reaches nobody (ErrNoRequest).
func TestCodexAReusedRequestIDClosesTheOldCard(t *testing.T) {
	c, s, rec, _ := codexBegun(t, CodexOptions{})
	for _, id := range []string{"c1", "c2"} {
		itemEvent(s, "started", "t", cmdItem(id, "ls"))
		s.write(cmdApproval(`50`, "t", id, "ls", declineDecisions, ""))
	}
	perms := waitEvent(t, rec, "permission", 2)
	w := waitEvent(t, rec, "permission_withdrawn", 1)
	if w[0].ref != perms[0].ref {
		t.Fatalf("withdrawn %s, want the first %s", w[0].ref, perms[0].ref)
	}
	if err := c.Reply(context.Background(), perms[0].ref, session.Verdict{Allow: true}); !errors.Is(err, ErrNoRequest) {
		t.Fatalf("the old card's verdict: %v", err)
	}
	if err := c.Reply(context.Background(), perms[1].ref, session.Verdict{Allow: true}); err != nil {
		t.Fatal(err)
	}
	if got := s.await(`"id":50,`); got != `{"id":50,"result":{"decision":"accept"}}` {
		t.Fatalf("answered %s", got)
	}
}

// testDeadline is how long a test's wait for a step may run: until shortly
// before the test binary's own timeout, which bounds a hang; the steps
// themselves are waited on by what ends them. Without a timeout, ten
// minutes.
func testDeadline(t *testing.T) time.Time {
	if d, ok := t.Deadline(); ok {
		return d.Add(-5 * time.Second)
	}
	return time.Now().Add(10 * time.Minute)
}

// A numeric request id is read exactly from its digits, never through a
// float: above 2^53, two spellings of one id name one request and two
// adjacent ids name two; a fraction however close to a whole number, and a
// number outside int64's range, name none. Exponent spellings are kept, as
// another spelling of the same value (1e2 is 100), read exactly too.
func TestCodexRequestIDsAreReadExactly(t *testing.T) {
	key := func(raw string) string {
		k, ok := requestKey(json.RawMessage(raw))
		if !ok {
			return "none"
		}
		return k
	}
	for _, same := range [][2]string{{"9007199254740993", "9007199254740993.0"}, {"7", "7.0"}, {"7", "7e0"}, {"100", "1e2"}, {"100", "0.1e3"}, {"-5", "-5.000"}, {"0", "-0.0e7"},
		{"9223372036854775807", "9223372036854775807.0"}, {"-9223372036854775808", "-9223372036854775808"}} {
		if a, b := key(same[0]), key(same[1]); a != b || a == "none" {
			t.Errorf("%s and %s: %s, %s", same[0], same[1], a, b)
		}
	}
	if a, b := key("9007199254740992"), key("9007199254740993"); a == b {
		t.Errorf("two ids meet: %s", a)
	}
	for _, none := range []string{"7.0000000000000001", "7.5", "0.5", "1e-1", "9223372036854775808", "-9223372036854775809", "1e19", "1e99999", "null", "true", "[7]", `{"a":7}`, "07", "+7", "7."} {
		if k := key(none); k != "none" {
			t.Errorf("%s names %s", none, k)
		}
	}
	if key(`"7"`) == key("7") {
		t.Error("a string id and a number id meet")
	}
	// On the wire: a request opened under one spelling is resolved under
	// the other, and a request whose id is a fraction sends the chat back.
	_, s, rec, read := codexBegun(t, CodexOptions{})
	itemEvent(s, "started", "t", cmdItem("call-1", "ls"))
	s.write(cmdApproval(`9007199254740993`, "t", "call-1", "ls", declineDecisions, ""))
	waitEvent(t, rec, "permission", 1)
	s.write(`{"method":"serverRequest/resolved","params":{"threadId":"` + fixtureThread + `","requestId":9007199254740993.0}}`)
	waitEvent(t, rec, "permission_withdrawn", 1)
	itemEvent(s, "started", "t", cmdItem("call-2", "ls"))
	s.write(cmdApproval(`7.0000000000000001`, "t", "call-2", "ls", declineDecisions, ""))
	// Read ends, or reads on and hands the request over: either is seen.
	deadline := testDeadline(t)
	for {
		select {
		case err := <-read:
			if !errors.Is(err, ErrCodexBack) {
				t.Fatalf("Read: %v", err)
			}
			read <- err
			if n := len(rec.kinds("permission")); n != 1 {
				t.Fatalf("%d requests handed over", n)
			}
			return
		default:
		}
		if len(rec.kinds("permission")) > 1 || time.Now().After(deadline) {
			t.Fatal("a request whose id is a fraction was read on")
		}
		time.Sleep(time.Millisecond)
	}
}

// An answer is read as one line with every key once before anything is
// taken from it: the resume's answer with two results (the first one
// unsafe, its reviewer automatic, the second one valid), with two ids, and
// with a result and two errors each fail Begin; the conversation is never
// told, the child's input is closed and the read ends with the chat back
// in its terminal. The same answer spelled once passes.
func TestCodexAnAnswerNamesEachKeyOnce(t *testing.T) {
	unsafe := strings.Replace(codexResumeAnswer, `"approvalsReviewer":"user"`, `"approvalsReviewer":"auto_review"`, 1)
	for name, line := range map[string]func(id string) string{
		"two results": func(id string) string {
			return `{"id":` + id + `,"result":` + unsafe + `,"result":` + codexResumeAnswer + `}`
		},
		"two ids": func(id string) string { return `{"id":99,"id":` + id + `,"result":` + codexResumeAnswer + `}` },
		"a result and two errors": func(id string) string {
			return `{"id":` + id + `,"error":{"code":1,"message":"a"},"result":` + codexResumeAnswer + `,"error":null}`
		},
		"a key twice inside the result": func(id string) string {
			return `{"id":` + id + `,"result":` + strings.Replace(codexResumeAnswer, `"approvalsReviewer":"user"`, `"approvalsReviewer":"auto_review","approvalsReviewer":"user"`, 1) + `}`
		},
	} {
		t.Run(name, func(t *testing.T) {
			rec := &recorder{}
			c, s, read := newCodexServer(t, rec, CodexOptions{})
			s.resumeLine = line
			if err := c.Begin(context.Background()); !errors.Is(err, ErrCodexNotStarted) {
				t.Fatalf("Begin: %v", err)
			}
			// Begin failed because the read ended: its end is already told.
			select {
			case <-c.readDone:
			default:
				t.Fatal("the read goes on")
			}
			err := <-read
			read <- err
			if !errors.Is(err, ErrCodexBack) {
				t.Fatalf("Read: %v", err)
			}
			if n := len(rec.kinds("conversation")); n != 0 {
				t.Fatalf("the conversation was told %d times", n)
			}
			c.cmu.Lock()
			closed := c.closed
			c.cmu.Unlock()
			if !closed {
				t.Fatal("the child's input is open")
			}
		})
	}
	rec := &recorder{}
	c, s, _ := newCodexServer(t, rec, CodexOptions{})
	s.resumeLine = func(id string) string { return `{"id":` + id + `,"result":` + codexResumeAnswer + `}` }
	if err := c.Begin(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := len(rec.kinds("conversation")); n != 1 {
		t.Fatalf("the conversation was told %d times", n)
	}
}

// A request named by an open request's id clears the open one and closes
// its card before it is judged, whatever becomes of it: request 7 for a
// command is open and its Allow waits behind a held write; a second
// request 7 that cannot be bound (its command is not its item's) arrives
// and is refused at once; the gate opens. No accept names id 7: the one
// line that names it is the replacement's refusal, the first card is
// closed and its verdict reaches nobody.
func TestCodexAReplacementClearsTheOldRequestFirst(t *testing.T) {
	rec := &recorder{}
	read := make(chan error, 1)
	t.Cleanup(func() { <-read })
	d, s, gate := codexPipesGated(t, CodexOptions{})
	go func() { read <- d.Read(context.Background(), rec) }()
	if err := d.Begin(context.Background()); err != nil {
		t.Fatal(err)
	}
	openTurn(s, "t")
	itemEvent(s, "started", "t", cmdItem("a", "ls"))
	s.write(cmdApproval(`7`, "t", "a", "ls", declineDecisions, ""))
	ref := waitEvent(t, rec, "permission", 1)[0].ref
	release := gate.arm()
	defer release()
	go func() { _, _, _ = d.request("thread/loaded/list", nil, "") }()
	<-gate.entered
	replied := make(chan error, 1)
	go func() { replied <- d.Reply(context.Background(), ref, session.Verdict{Allow: true}) }()
	itemEvent(s, "started", "t", cmdItem("b", "ls"))
	s.write(cmdApproval(`7.0`, "t", "b", "rm -rf x", declineDecisions, ""))
	w := waitEvent(t, rec, "permission_withdrawn", 1)
	if w[0].ref != ref {
		t.Fatalf("withdrawn %s, want %s", w[0].ref, ref)
	}
	release()
	if err := <-replied; !errors.Is(err, ErrNoRequest) {
		t.Fatalf("Reply: %v, want ErrNoRequest", err)
	}
	s.await(`"decision":"decline"`)
	syncLine(t, d, s)
	var named []string
	for _, l := range s.written() {
		if strings.HasPrefix(l, `{"id":7,`) || strings.HasPrefix(l, `{"id":7.0,`) {
			named = append(named, l)
		}
	}
	if !slices.Equal(named, []string{`{"id":7.0,"result":{"decision":"decline"}}`}) {
		t.Fatalf("the lines naming id 7: %q", named)
	}
	if n := len(rec.kinds("permission")); n != 1 {
		t.Fatalf("%d requests handed over", n)
	}
}

// The resume's answer names the session's folder when, every symbolic link
// followed on both sides, it is the same folder: the session's resolved
// folder answered through a link to it, and a link given as the session's
// folder answered as the folder it leads to, both pass; another folder,
// one that does not exist, a relative path, and a link to another folder
// are refused.
func TestCodexResumeFolderIsComparedResolved(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "project")
	other := filepath.Join(root, "other")
	for _, d := range []string{real, other} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	wrong := filepath.Join(root, "wrong")
	if err := os.Symlink(other, wrong); err != nil {
		t.Fatal(err)
	}
	real, _ = filepath.EvalSymlinks(real)
	for _, c := range []struct {
		folder, answer string
		ok             bool
	}{
		{real, real, true}, {real, link, true}, {link, real, true}, {real, real + "/", true}, {real, link + "/../link", true},
		{real, other, false}, {real, wrong, false}, {real, filepath.Join(root, "gone"), false}, {real, "project", false}, {real, "", false},
	} {
		rec := &recorder{}
		d, s, _ := newCodexServer(t, rec, CodexOptions{Folder: c.folder})
		answer, _ := json.Marshal(c.answer)
		s.resume = codexAnswerWith(t, "cwd", string(answer))
		err := d.Begin(context.Background())
		if (err == nil) != c.ok {
			t.Errorf("folder %s, answered %q: %v", c.folder, c.answer, err)
		}
		if !c.ok && len(rec.kinds("conversation")) != 0 {
			t.Errorf("folder %s, answered %q: the conversation was told", c.folder, c.answer)
		}
	}
}
