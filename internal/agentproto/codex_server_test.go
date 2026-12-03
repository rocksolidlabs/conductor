package agentproto

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/session"
)

// toolAsk is a request a tool server passes on, of id, in the recorded
// shape, with params' and _meta's keys set or taken out (an empty value
// takes the key out).
func toolAsk(t *testing.T, id string, params, meta map[string]string) string {
	t.Helper()
	p := map[string]json.RawMessage{
		"threadId": json.RawMessage(`"` + fixtureThread + `"`), "turnId": json.RawMessage(`"t"`), "serverName": json.RawMessage(`"conductor"`),
		"environmentId": json.RawMessage(`null`), "mode": json.RawMessage(`"form"`), "message": json.RawMessage(`"Allow the conductor MCP server to run tool \"guide\"?"`),
		"requestedSchema": json.RawMessage(`{"type":"object","properties":{}}`),
	}
	m := map[string]json.RawMessage{
		"codex_approval_kind": json.RawMessage(`"mcp_tool_call"`), "persist": json.RawMessage(`["session","always"]`), "tool_name": json.RawMessage(`"guide"`),
		"tool_description": json.RawMessage(`"What this server lets you do."`), "tool_params": json.RawMessage(`{"section":"limits"}`), "tool_params_display": json.RawMessage(`[]`),
	}
	for k, v := range params {
		if v == "" {
			delete(p, k)
		} else {
			p[k] = json.RawMessage(v)
		}
	}
	for k, v := range meta {
		if v == "" {
			delete(m, k)
		} else {
			m[k] = json.RawMessage(v)
		}
	}
	mb, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := params["_meta"]; !ok {
		p["_meta"] = mb
	}
	pb, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return `{"method":"mcpServer/elicitation/request","id":` + id + `,"params":` + string(pb) + `}`
}

// The table of a request a tool server passes on, row by row: each row
// mutated once is answered at once with the notice, and nothing reaches the
// session: cancelled with no reason where the request still carries the
// mark (its _meta's codex_approval_kind exactly "mcp_tool_call", its keys
// each once), declined where it carries none or cannot be read so far. The
// request as recorded, and each shape a row allows, is handed over.
func TestCodexServerRequestTable(t *testing.T) {
	type row struct {
		name         string
		params, meta map[string]string
	}
	long := func(n int) string { return `"` + strings.Repeat("a", n) + `"` }
	declined := []row{
		{"no thread", map[string]string{"threadId": ""}, nil},
		{"another thread", map[string]string{"threadId": `"019a0000-0000-7000-8000-0000000000ff"`}, nil},
		{"no turn", map[string]string{"turnId": ""}, nil},
		{"a null turn", map[string]string{"turnId": `null`}, nil},
		{"another turn", map[string]string{"turnId": `"t-old"`}, nil},
		{"no server", map[string]string{"serverName": ""}, nil},
		{"an empty server", map[string]string{"serverName": `""`}, nil},
		{"a server past its bound", map[string]string{"serverName": long(maxCodexServerName + 1)}, nil},
		{"a server with a control character", map[string]string{"serverName": `"con\u0007ductor"`}, nil},
		{"an environment named", map[string]string{"environmentId": `"remote"`}, nil},
		{"a link", map[string]string{"mode": `"url"`}, nil},
		{"another form", map[string]string{"mode": `"openai/form"`}, nil},
		{"no mode", map[string]string{"mode": ""}, nil},
		{"no message", map[string]string{"message": ""}, nil},
		{"a message past its bound", map[string]string{"message": long(maxCodexServerMessage + 1)}, nil},
		{"a schema that asks", map[string]string{"requestedSchema": `{"type":"object","properties":{"name":{"type":"string"}}}`}, nil},
		{"a schema's properties an array", map[string]string{"requestedSchema": `{"type":"object","properties":[]}`}, nil},
		{"a schema of another type", map[string]string{"requestedSchema": `{"type":"array","properties":{}}`}, nil},
		{"a schema that requires", map[string]string{"requestedSchema": `{"type":"object","properties":{},"required":["x"]}`}, nil},
		{"a schema with another key", map[string]string{"requestedSchema": `{"type":"object","properties":{},"title":null}`}, nil},
		{"a null schema", map[string]string{"requestedSchema": `null`}, nil},
		{"no schema", map[string]string{"requestedSchema": ""}, nil},
		{"no mark", map[string]string{"_meta": ""}, nil},
		{"a null mark", map[string]string{"_meta": `null`}, nil},
		{"an unknown key, null", map[string]string{"elicitationId": `null`}, nil},
		{"the mark another string", nil, map[string]string{"codex_approval_kind": `"mcp_tool_suggestion"`}},
		{"the mark a number", nil, map[string]string{"codex_approval_kind": `1`}},
		{"no kind", nil, map[string]string{"codex_approval_kind": ""}},
		{"no tool", nil, map[string]string{"tool_name": ""}},
		{"a tool past its bound", nil, map[string]string{"tool_name": long(maxCodexToolName + 1)}},
		{"arguments null", nil, map[string]string{"tool_params": `null`}},
		{"arguments an array", nil, map[string]string{"tool_params": `[1]`}},
		{"arguments a string", nil, map[string]string{"tool_params": `"x"`}},
		{"a display entry with another key", nil, map[string]string{"tool_params_display": `[{"name":"a","value":1,"display_name":"A","x":null}]`}},
		// Display rows that would show what the card does not: a limit of
		// Conductor's, the card drawing the arguments whole and no row.
		{"display rows without arguments", nil, map[string]string{"tool_params": "", "tool_params_display": `[{"name":"section","value":"limits","display_name":"Section"}]`}},
		{"a display row whose value is not its argument's", nil, map[string]string{"tool_params_display": `[{"name":"section","value":"production","display_name":"Section"}]`}},
		{"a display row naming no argument", nil, map[string]string{"tool_params_display": `[{"name":"target","value":"limits","display_name":"Target"}]`}},
		{"a display row's name twice", nil, map[string]string{"tool_params_display": `[{"name":"section","value":"limits","display_name":"Section"},{"name":"section","value":"limits","display_name":"Part"}]`}},
		{"persist a third value", nil, map[string]string{"persist": `"forever"`}},
		{"persist null", nil, map[string]string{"persist": `null`}},
		{"persist empty", nil, map[string]string{"persist": `[]`}},
		{"persist twice", nil, map[string]string{"persist": `["session","session"]`}},
		{"an annotation not a boolean", nil, map[string]string{"tool_annotations": `{"readOnlyHint":"yes"}`}},
		{"an unknown annotation", nil, map[string]string{"tool_annotations": `{"costHint":true}`}},
		{"a source of another value", nil, map[string]string{"source": `"plugin"`}},
		{"a link flag not a boolean", nil, map[string]string{"link_id": `"l"`, "link_is_implicit": `"no"`}},
		{"an unknown meta key, null", nil, map[string]string{"codex_requires_user_input": `null`}},
		{"the reviewer's key", nil, map[string]string{"approvals_reviewer": `"user"`}},
		{"a cancellation reason", nil, map[string]string{"codex_approval_cancellation_reason": `"user"`}},
	}
	taken := []row{
		{"as recorded", nil, nil},
		{"no arguments", nil, map[string]string{"tool_params": ""}},
		{"persist one string", nil, map[string]string{"persist": `"session"`}},
		{"no persist", nil, map[string]string{"persist": ""}},
		{"a schema's own fields", map[string]string{"requestedSchema": `{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","properties":{},"required":[]}`}, nil},
		{"no environment", map[string]string{"environmentId": ""}, nil},
		{"every field of a connector", nil, map[string]string{"source": `"connector"`, "connector_id": `"c"`, "connector_name": `"C"`, "connector_description": long(10000), "link_id": `"l"`, "link_is_implicit": `true`,
			"tool_title": `"Guide"`, "tool_annotations": `{"readOnlyHint":true,"destructiveHint":false,"idempotentHint":true,"openWorldHint":false}`, "tool_params_display": `[{"name":"section","value":"limits","display_name":"Section"}]`}},
		{"a long description", nil, map[string]string{"tool_description": long(100000)}},
		// The program's own shape: rows that restate the arguments, a value
		// equal as canonical JSON however it is spelled.
		{"display rows that restate the arguments", nil, map[string]string{"tool_params_display": `[{"name":"section","value":"limits","display_name":"Section"}]`}},
		{"a display row spelled otherwise", nil, map[string]string{"tool_params_display": `[{"name":"section","value":"\u006cimits","display_name":"Section"}]`}},
		{"no display rows, no arguments", nil, map[string]string{"tool_params": "", "tool_params_display": `[]`}},
	}
	unmarked := map[string]bool{"no mark": true, "a null mark": true, "the mark another string": true, "the mark a number": true, "no kind": true}
	answered := func(t *testing.T, line, action string) {
		t.Helper()
		_, s, rec, _ := codexBegun(t, CodexOptions{})
		s.write(line)
		if got, want := s.await(`"id":9,`), `{"id":9,"result":{"_meta":null,"action":"`+action+`","content":null}}`; got != want {
			t.Fatalf("answered %s, want %s", got, want)
		}
		waitEvent(t, rec, "notice", 1)
		if n := rec.kinds("permission"); len(n) != 0 {
			t.Fatalf("handed over %+v", n)
		}
	}
	for _, c := range declined {
		t.Run(c.name, func(t *testing.T) {
			action := "cancel"
			if unmarked[c.name] {
				action = "decline"
			}
			answered(t, toolAsk(t, `9`, c.params, c.meta), action)
		})
	}
	// A line that names a key twice cannot be read: no mark is read from it.
	t.Run("a key twice", func(t *testing.T) {
		answered(t, strings.Replace(toolAsk(t, `9`, nil, nil), `"params":{`, `"params":{"mode":"form",`, 1), "decline")
	})
	t.Run("the mark's key twice", func(t *testing.T) {
		answered(t, strings.Replace(toolAsk(t, `9`, nil, nil), `"codex_approval_kind":"mcp_tool_call"`, `"codex_approval_kind":"mcp_tool_call","codex_approval_kind":"mcp_tool_call"`, 1), "decline")
	})
	for _, c := range taken {
		t.Run(c.name, func(t *testing.T) {
			_, s, rec, _ := codexBegun(t, CodexOptions{})
			s.write(toolAsk(t, `9`, c.params, c.meta))
			p := waitEvent(t, rec, "permission", 1)[0].perm
			want := `{"arguments":{"section":"limits"},"message":"Allow the conductor MCP server to run tool \"guide\"?","server":"conductor","tool":"guide"}`
			if c.name == "no arguments" || c.name == "no display rows, no arguments" {
				// Absent arguments are absent, never made up.
				want = `{"message":"Allow the conductor MCP server to run tool \"guide\"?","server":"conductor","tool":"guide"}`
			}
			if p.Kind != session.PermissionServer || p.Call != "" || p.Cwd != "" || p.OffersSession || p.Server != "conductor" || p.Tool != "guide" ||
				p.Message != `Allow the conductor MCP server to run tool "guide"?` || string(p.Input) != want {
				t.Fatalf("handed over %+v %s", p, p.Input)
			}
		})
	}
}

// The three lines a tool server's request is answered with, exactly: Allow
// accepts; the person's refusal cancels with the terminal's own reason;
// every refusal the session makes (a close, a bound) cancels with none. An
// answer for the session is never written for it.
func TestCodexServerRequestAnswerLines(t *testing.T) {
	for _, c := range []struct {
		name string
		v    session.Verdict
		want string
	}{
		{"allow", session.Verdict{Allow: true}, `{"id":9,"result":{"_meta":null,"action":"accept","content":null}}`},
		{"the person's refusal", session.Verdict{ByPerson: true, Message: "no"}, `{"id":9,"result":{"_meta":{"codex_approval_cancellation_reason":"user"},"action":"cancel","content":null}}`},
		{"the session's refusal", session.Verdict{Message: "Nobody answered in time."}, `{"id":9,"result":{"_meta":null,"action":"cancel","content":null}}`},
		{"the session's withdrawal", session.Verdict{Cancel: true, Message: "The turn was stopped."}, `{"id":9,"result":{"_meta":null,"action":"cancel","content":null}}`},
		{"a withdrawal that says a person", session.Verdict{Cancel: true, ByPerson: true}, `{"id":9,"result":{"_meta":null,"action":"cancel","content":null}}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			d, s, rec, _ := codexBegun(t, CodexOptions{})
			s.write(toolAsk(t, `9`, nil, nil))
			p := waitEvent(t, rec, "permission", 1)[0]
			if err := d.Reply(context.Background(), p.ref, c.v); err != nil {
				t.Fatal(err)
			}
			if got := s.await(`"id":9,`); got != c.want {
				t.Fatalf("wrote %s, want %s", got, c.want)
			}
		})
	}
	d, s, rec, _ := codexBegun(t, CodexOptions{})
	s.write(toolAsk(t, `9`, nil, nil))
	p := waitEvent(t, rec, "permission", 1)[0]
	if err := d.Reply(context.Background(), p.ref, session.Verdict{Allow: true, ForSession: true}); !errors.Is(err, ErrNoRequest) {
		t.Fatalf("an answer for the session: %v", err)
	}
	syncLine(t, d, s)
	for _, l := range s.written() {
		if strings.Contains(l, `"id":9,`) {
			t.Fatalf("wrote %s", l)
		}
	}
}

// An answer for the rest of the child's session is offered for a file
// change's request alone, and written as acceptForSession for it alone: a
// command's request does not offer it and a verdict for the session on it
// writes nothing.
func TestCodexSessionAnswerOnlyForAFileChange(t *testing.T) {
	d, s, rec, _ := codexBegun(t, CodexOptions{})
	itemEvent(s, "started", "t", changeItem("ch"))
	s.write(changeApproval(`7`, "t", "ch", ""))
	itemEvent(s, "started", "t", cmdItem("cmd", "ls"))
	s.write(cmdApproval(`8`, "t", "cmd", "ls", `["accept","acceptForSession","decline"]`, ""))
	perms := waitEvent(t, rec, "permission", 2)
	if !perms[0].perm.OffersSession || perms[1].perm.OffersSession {
		t.Fatalf("offered %v %v", perms[0].perm.OffersSession, perms[1].perm.OffersSession)
	}
	if err := d.Reply(context.Background(), perms[1].ref, session.Verdict{Allow: true, ForSession: true}); !errors.Is(err, ErrNoRequest) {
		t.Fatalf("a command's answer for the session: %v", err)
	}
	if err := d.Reply(context.Background(), perms[0].ref, session.Verdict{Allow: true, ForSession: true}); err != nil {
		t.Fatal(err)
	}
	if got := s.await(`"id":7,`); got != `{"id":7,"result":{"decision":"acceptForSession"}}` {
		t.Fatalf("wrote %s", got)
	}
	syncLine(t, d, s)
	for _, l := range s.written() {
		if strings.Contains(l, `"id":8,`) {
			t.Fatalf("wrote %s", l)
		}
	}
}

// The one serialized step holds for a tool server's request, which names
// no item: an Allow queued behind a held write writes nothing once the
// request is cleared before the write by its turn's end, its resolution or
// a request that takes its id; with no clear it is written once.
func TestCodexServerRequestReplyAndClearAreOneStep(t *testing.T) {
	for _, c := range []struct {
		name  string
		clear func(t *testing.T, s *codexServer)
		seen  string
	}{
		{"the turn's end", func(t *testing.T, s *codexServer) {
			s.write(`{"method":"turn/completed","params":{"threadId":"` + fixtureThread + `","turn":{"id":"t","items":[],"status":"completed"}}}`)
		}, "turn_ended"},
		{"its resolution", func(t *testing.T, s *codexServer) {
			s.write(`{"method":"serverRequest/resolved","params":{"threadId":"` + fixtureThread + `","requestId":9.0}}`)
		}, "permission_withdrawn"},
		{"a request that takes its id", func(t *testing.T, s *codexServer) {
			s.write(toolAsk(t, `9`, map[string]string{"mode": `"url"`}, nil))
		}, "permission_withdrawn"},
		{"no clear", nil, ""},
	} {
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
			s.write(toolAsk(t, `9`, nil, nil))
			ref := waitEvent(t, rec, "permission", 1)[0].ref
			release := gate.arm()
			defer release()
			go func() { _, _, _ = d.request("thread/loaded/list", nil, "") }()
			<-gate.entered
			replied := make(chan error, 1)
			go func() { replied <- d.Reply(context.Background(), ref, session.Verdict{Allow: true}) }()
			if c.clear != nil {
				c.clear(t, s)
				waitEvent(t, rec, c.seen, 1)
			}
			release()
			err := <-replied
			syncLine(t, d, s)
			var accepts []string
			for _, l := range s.written() {
				if strings.Contains(l, `"accept"`) {
					accepts = append(accepts, l)
				}
			}
			if c.clear == nil {
				if err != nil || len(accepts) != 1 {
					t.Fatalf("Reply %v, accepts %q", err, accepts)
				}
				return
			}
			if !errors.Is(err, ErrNoRequest) || len(accepts) != 0 {
				t.Fatalf("Reply %v, accepts %q", err, accepts)
			}
		})
	}
}

// A tool server cannot take the places of a command's approval in the
// driver. The writer held and the session answering none of them (its
// refusals wait for that writer), a flood of server requests as large as
// the driver's whole bound fills the servers' own bound; the next one is
// answered at once by the reader, which waits for the writer; once it is
// let go, the rest of the flood is cancelled at once with no reason, and a
// command's approval that comes after the flood is handed to the session,
// never refused as too many.
func TestCodexServerRequestsLeaveApprovalsTheirPlaces(t *testing.T) {
	rec := &recorder{}
	read := make(chan error, 1)
	t.Cleanup(func() { <-read })
	d, s, gate := codexPipesGated(t, CodexOptions{})
	go func() { read <- d.Read(context.Background(), rec) }()
	if err := d.Begin(context.Background()); err != nil {
		t.Fatal(err)
	}
	openTurn(s, "t")
	waitEvent(t, rec, "turn_started", 1)
	itemEvent(s, "started", "t", cmdItem("call-1", "ls"))
	lines := make([]string, 0, maxCodexRequests+1)
	for i := range maxCodexRequests {
		lines = append(lines, toolAsk(t, strconv.Itoa(1000+i), nil, nil))
	}
	lines = append(lines, cmdApproval(`7`, "t", "call-1", "ls", recordedDecisions, ""))
	release := gate.arm()
	defer release()
	go func() {
		for _, l := range lines {
			s.write(l)
		}
	}()
	// The first write after the flood began waits at the gate: the reader's
	// own answer to a request it does not hand over.
	<-gate.entered
	release()
	deadline := testDeadline(t)
	for {
		handed := false
		for _, e := range rec.kinds("permission") {
			handed = handed || e.perm.Call == "call-1"
		}
		if handed {
			break
		}
		for _, l := range s.written() {
			if strings.Contains(l, `"id":7,`) {
				t.Fatalf("the command's approval was refused at once: %s", l)
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("the command's approval was not handed over:\n%s", rec.render())
		}
		time.Sleep(time.Millisecond)
	}
	if n := len(rec.kinds("permission")); n != maxCodexServerRequests+1 {
		t.Fatalf("%d requests handed over, want the servers' bound and the approval", n)
	}
	s.await(`"id":` + strconv.Itoa(1000+maxCodexRequests-1) + `,`)
	cancelled := 0
	for _, l := range s.written() {
		if strings.HasSuffix(strings.TrimSpace(l), `"result":{"_meta":null,"action":"cancel","content":null}}`) {
			cancelled++
		}
	}
	if cancelled != maxCodexRequests-maxCodexServerRequests {
		t.Fatalf("%d cancelled at once, want %d", cancelled, maxCodexRequests-maxCodexServerRequests)
	}
}
