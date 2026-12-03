package agentproto

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/proto"
	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/version"
)

// initialize declares the capability experimentalApi and nothing else, and
// takes the answer the program gave: the line Begin writes is the exchange's
// own request byte for byte (testdata/codex/initialize-exchange.jsonl, its
// version the build's), and its answer the recorded run's.
func TestCodexInitializeDeclaresExperimentalApiAlone(t *testing.T) {
	b, err := os.ReadFile(codexFixture("initialize-exchange.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("the exchange holds %d lines", len(lines))
	}
	var answer struct {
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &answer); err != nil {
		t.Fatal(err)
	}
	vb, err := json.Marshal(version.Version)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(lines[0], `"VERSION"`, string(vb), 1)
	rec := &recorder{}
	c, s, _ := newCodexServer(t, rec, CodexOptions{})
	s.init = string(answer.Result)
	if err := c.Begin(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := s.await(`"method":"initialize"`); got != want {
		t.Fatalf("initialize\n%s\nwant\n%s", got, want)
	}
	if why := loadSurface(t).stableLine(want); why != "" {
		t.Fatalf("the exchange's request: %s", why)
	}
}

// reasonAsk is a command's request of id for item ls, in the shape the
// program sends one that carries a reason: the decisions accept, an
// amendment and cancel, and extra keys (the reason among them).
func reasonAsk(id, item, extra string) string {
	return cmdApproval(id, "t", item, "ls", recordedDecisions, extra)
}

// A command's request carries a reason: absent or null it adds nothing; a
// string whose decoded text is at most MaxCodexReason bytes, whatever its
// JSON spelling, is put to the person as a member of the input, untrimmed
// (the empty string and one of spaces too), with the step's own input
// beside it; longer, or of another type, the request is not read and is
// refused at once by the refusal it lists. A text of two-byte letters and
// its escaped spelling are judged alike, at the bound and one past it.
func TestCodexACommandsReasonIsReadWithinItsBound(t *testing.T) {
	_, s, rec, _ := codexBegun(t, CodexOptions{})
	letters := strings.Repeat("\u00e9", MaxCodexReason/2)
	escaped := strings.Repeat(`\u00e9`, MaxCodexReason/2)
	type tc struct {
		extra  string
		read   bool
		reason *string
	}
	str := func(s string) *string { return &s }
	cases := []tc{
		{"", true, nil},
		{`,"reason":null`, true, nil},
		{`,"reason":"` + strings.Repeat("a", MaxCodexReason) + `"`, true, str(strings.Repeat("a", MaxCodexReason))},
		{`,"reason":"` + strings.Repeat("a", MaxCodexReason+1) + `"`, false, nil},
		{`,"reason":"` + letters + `"`, true, str(letters)},
		{`,"reason":"` + escaped + `"`, true, str(letters)},
		{`,"reason":"` + letters + `a"`, false, nil},
		{`,"reason":"` + escaped + `a"`, false, nil},
		{`,"reason":"` + strings.Repeat(`a\n`, MaxCodexReason/2) + `"`, true, str(strings.Repeat("a\n", MaxCodexReason/2))},
		{`,"reason":"` + strings.Repeat(`a\n`, MaxCodexReason/2) + `a"`, false, nil},
		{`,"reason":""`, true, str("")},
		{`,"reason":"  \t "`, true, str("  \t ")},
		{`,"reason":7`, false, nil},
		{`,"reason":true`, false, nil},
		{`,"reason":{}`, false, nil},
		{`,"reason":["x"]`, false, nil},
	}
	want := 0
	for i, c := range cases {
		item := "r" + itoa(i)
		itemEvent(s, "started", "t", cmdItem(item, "ls"))
		s.write(reasonAsk(itoa(500+i), item, c.extra))
		if !c.read {
			if got := s.await(`"id":` + itoa(500+i) + `,`); got != `{"id":`+itoa(500+i)+`,"result":{"decision":"cancel"}}` {
				t.Fatalf("case %d: answered %s", i, got)
			}
			continue
		}
		want++
		p := waitEvent(t, rec, "permission", want)[want-1].perm
		step := commandInput("ls", "/work")
		if p.Call != item || p.Tool != "commandExecution" {
			t.Fatalf("case %d: the request %+v", i, p)
		}
		if c.reason == nil {
			if !bytes.Equal(p.Input, step) || p.StepInput != nil {
				t.Fatalf("case %d: input %s, step input %s", i, p.Input, p.StepInput)
			}
			continue
		}
		var in map[string]string
		if err := json.Unmarshal(p.Input, &in); err != nil {
			t.Fatal(err)
		}
		if len(in) != 3 || in["command"] != "ls" || in["cwd"] != "/work" || in["reason"] != *c.reason || !bytes.Equal(p.StepInput, step) {
			t.Fatalf("case %d: input %s, step input %s", i, p.Input, p.StepInput)
		}
	}
	if got := len(rec.kinds("permission")); got != want {
		t.Fatalf("%d requests handed over, want %d", got, want)
	}
}

// A request that carries added permissions is never read, whatever else it
// carries: additionalPermissions absent or null is read; an object, an
// empty one too, is refused at once, with a reason and the decisions accept
// and cancel as the program sends them.
func TestCodexAddedPermissionsAreNeverRead(t *testing.T) {
	_, s, rec, _ := codexBegun(t, CodexOptions{})
	const reason = `,"reason":"The sandbox keeps the project read-only."`
	for i, c := range []struct {
		extra string
		read  bool
	}{
		{reason, true},
		{reason + `,"additionalPermissions":null`, true},
		{reason + `,"additionalPermissions":{}`, false},
		{reason + `,"additionalPermissions":{"network":{"enabled":true},"fileSystem":null}`, false},
	} {
		item := "p" + itoa(i)
		itemEvent(s, "started", "t", cmdItem(item, "ls"))
		line := strings.Replace(reasonAsk(itoa(600+i), item, c.extra), recordedDecisions, `["accept","cancel"]`, 1)
		s.write(line)
		if c.read {
			if p := waitEvent(t, rec, "permission", i+1)[i].perm; p.Call != item {
				t.Fatalf("case %d: handed over %+v", i, p)
			}
			continue
		}
		if got := s.await(`"id":` + itoa(600+i) + `,`); got != `{"id":`+itoa(600+i)+`,"result":{"decision":"cancel"}}` {
			t.Fatalf("case %d: answered %s", i, got)
		}
	}
	if n := len(rec.kinds("permission")); n != 2 {
		t.Fatalf("%d requests handed over", n)
	}
}

// The session's path for a command's request that carries a reason: the
// question opens bound to the announced step by the step's digest (the
// command and the folder), and shows the input with its reason under the
// whole input's digest; the operator's answer that names the whole input's
// digest is delivered, and one that names the step's is stale. A request
// whose command or folder differs from its step's is not put to anyone; the
// step's completion and a request that replaces the question's own each
// close it, and an answer to it then is delivered to nothing.
func TestCodexAReasonsQuestionIsBoundToItsStepAndAnsweredByWhatItShows(t *testing.T) {
	s, srv := codexSession(t)
	turn := "turn-test-1"
	owner := operatorChat(t, s)
	answer := func(r session.TranscriptEntry, digest, choice string) error {
		return s.AnswerPermission(context.Background(), owner, proto.PermissionAnswer{T: proto.CtlPermissionAnswer, ReqID: "a" + r.Ref, Question: r.Question, Call: r.Call, Sha256: digest, CardSha256: r.CardSha256, Choice: choice})
	}
	const reason = `,"reason":"Ada asked for a file the sandbox keeps read-only."`
	ask := func(id, item, command string) {
		srv.write(cmdApproval(id, turn, item, command, recordedDecisions, reason))
	}
	open := func(ref string) session.TranscriptEntry {
		t.Helper()
		es := entriesNow(t, s, ref, func(es []session.TranscriptEntry) bool {
			e, ok := requestOf(es, ref)
			return ok && e.State == session.PermissionOpen
		})
		r, _ := requestOf(es, ref)
		return r
	}

	// Opened: bound to its step, the step's digest the announced one's, the
	// question's the whole input's, the reason in it.
	itemEvent(srv, "started", turn, cmdItem("call-1", "make test"))
	ask(`7`, "call-1", "make test")
	r := open("codex-req-1")
	es, _ := s.Transcript(0, session.MaxTranscriptPage)
	step := stepOf(es, "call-1")
	if r.Call != "call-1" || r.InputSha256 == "" || r.InputSha256 == step.InputSha256 || r.Summary == "" {
		t.Fatalf("the request %+v, its step %+v", r, step)
	}
	// The step's digest where the whole input's belongs: stale, the
	// request still open; the whole input's: delivered.
	if err := answer(r, step.InputSha256, proto.PermissionAllowOnce); !errors.Is(err, session.ErrStaleRequest) {
		t.Fatalf("an answer naming the step's digest: %v", err)
	}
	if err := answer(r, r.InputSha256, proto.PermissionAllowOnce); err != nil {
		t.Fatal(err)
	}
	if got := srv.await(`"id":7,`); got != `{"id":7,"result":{"decision":"accept"}}` {
		t.Fatalf("the answer %s", got)
	}

	// A request whose command or folder is not its step's is not put to
	// anyone: the reason stands in for neither.
	itemEvent(srv, "started", turn, cmdItem("call-2", "ls"))
	ask(`8`, "call-2", "rm -rf /work")
	itemEvent(srv, "started", turn, cmdItem("call-3", "ls"))
	srv.write(strings.Replace(cmdApproval(`9`, turn, "call-3", "ls", recordedDecisions, reason), `"cwd":"/work"`, `"cwd":"/"`, 1))
	for _, id := range []string{"8", "9"} {
		if got := srv.await(`"id":` + id + `,`); got != `{"id":`+id+`,"result":{"decision":"cancel"}}` {
			t.Fatalf("request %s's answer %s", id, got)
		}
	}

	// The step's completion closes the question; an answer then is
	// delivered to nothing.
	itemEvent(srv, "started", turn, cmdItem("call-4", "ls"))
	ask(`10`, "call-4", "ls")
	r4 := open("codex-req-2")
	itemEvent(srv, "completed", turn, strings.Replace(strings.Replace(cmdItem("call-4", "ls"), `"status":"inProgress"`, `"status":"completed"`, 1), `"exitCode":null`, `"exitCode":0`, 1))
	entriesNow(t, s, "the question closed", func(es []session.TranscriptEntry) bool {
		e, _ := requestOf(es, "codex-req-2")
		return e.State != session.PermissionOpen
	})
	if err := answer(r4, r4.InputSha256, proto.PermissionAllowOnce); err == nil {
		t.Fatal("an answer to a completed step's question was taken")
	}

	// A request that replaces the question's own (its id again) closes it;
	// an answer to the closed one is delivered to nothing.
	itemEvent(srv, "started", turn, cmdItem("call-5", "ls"))
	ask(`11`, "call-5", "ls")
	r5 := open("codex-req-3")
	itemEvent(srv, "started", turn, cmdItem("call-6", "ls"))
	ask(`11`, "call-6", "ls")
	open("codex-req-4")
	entriesNow(t, s, "the replaced question closed", func(es []session.TranscriptEntry) bool {
		e, _ := requestOf(es, "codex-req-3")
		return e.State != session.PermissionOpen
	})
	if err := answer(r5, r5.InputSha256, proto.PermissionAllowOnce); err == nil {
		t.Fatal("an answer to a replaced question was taken")
	}
	if n := strings.Count(strings.Join(srv.written(), "\n"), `"accept"`); n != 1 {
		t.Fatalf("%d accepts: only the operator's one Allow is one", n)
	}
}
