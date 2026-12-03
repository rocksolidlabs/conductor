package session

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/proto"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// serverAsk is a request a tool server passes on, as Codex's driver hands
// it: its one canonical object and its fields.
func serverAsk(ref, server, message, tool, args string) PermissionRequest {
	obj := map[string]json.RawMessage{}
	for k, v := range map[string]string{"server": server, "message": message, "tool": tool} {
		b, _ := json.Marshal(v)
		obj[k] = b
	}
	if args != "" {
		obj["arguments"] = json.RawMessage(args)
	}
	b, _ := json.Marshal(obj)
	canon, _ := strictCanonical(b)
	return PermissionRequest{Ref: ref, Kind: PermissionServer, Tool: tool, Input: canon, Server: server, Message: message}
}

// A request a tool server passes on is not a call: it names none and is
// bound to none (no call announced, none needed), the deny list judges
// nothing of it (its arguments name a file the list holds), the skill rule
// takes nothing of it (its claimed tool is the skill tool), and nothing of
// Conductor's own words rests on its claims: its plain words are the
// server's sort, never the claimed tool's ("Bash" is no command). Its entry
// carries its sort, its server and message, the claimed tool whole and its
// one object as input; the operator's Allow is handed as an allow, recorded
// accepted once written, and the activity says so only then; the
// operator's Deny is a refusal that is the person's.
func TestServerRequestIsNotACall(t *testing.T) {
	data := realDir(t, t.TempDir())
	cfg := filepath.Join(data, "secrets.json")
	if err := os.WriteFile(cfg, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, _, f := protocolSession(t, Options{FileDeny: DenyList([]string{data}, nil)})
	f.TurnStarted("")
	// The same words as a call's are floored: the list holds the place.
	f.ToolStarted(ToolStep{Ref: "c0", Name: "commandExecution", Input: []byte(`{"command":"cat ` + cfg + `","cwd":""}`)})
	e, v := inStreamAsked(t, s, f, "req-0", "c0", "commandExecution", `{"command":"cat `+cfg+`","cwd":""}`)
	deniedWith(t, s, e, v, FloorWords)
	for i, tool := range []string{"Bash", "Skill"} {
		ref := "srv-" + tool
		f.Permission(serverAsk(ref, "example-tools", "Run it?", tool, `{"command":"cat `+cfg+`","path":"`+cfg+`","n":1}`))
		e := lastEntry(t, s)
		if e.Kind != EntryPermission || e.State != PermissionOpen || e.PermissionKind != PermissionKindServer || e.Call != "" || e.Plain != plainServer ||
			e.Server != "example-tools" || e.Message != "Run it?" || e.Tool != tool || e.OffersSession {
			t.Fatalf("%s: the entry %+v", tool, e)
		}
		if att := s.Info().Attention; att.Kind != KindPermission || att.Message != ServerAsksWords {
			t.Fatalf("%s: the attention %+v", tool, att)
		}
		choice := proto.PermissionAllowOnce
		if i == 1 {
			choice = proto.PermissionDeny
		}
		if err := s.AnswerPermission(context.Background(), operator(t, s), answerOf(e, choice)); err != nil {
			t.Fatal(err)
		}
		v := replyTo(t, f, ref)
		closed := lastEntry(t, s)
		acts := s.Activity()
		last := acts[len(acts)-1]
		if i == 0 {
			if !v.Allow || v.ByPerson || v.ForSession || closed.State != PermissionAllowed || last.Message != "Allowed a request from tool server example-tools." {
				t.Fatalf("allowed: %+v %+v %+v", v, closed, last)
			}
		} else if v.Allow || !v.ByPerson || v.Cancel || closed.State != PermissionDenied || last.Message != "Denied a request from tool server example-tools." {
			t.Fatalf("denied: %+v %+v %+v", v, closed, last)
		}
		for _, a := range acts {
			if strings.Contains(a.Message, "Allowed once") || strings.Contains(a.Message, "Run a command") || strings.Contains(a.Message, "Run a skill") {
				t.Fatalf("an activity rests on a claim: %+v", a)
			}
		}
	}
}

// Each close of a server's request says what was seen and hands a refusal
// that is no person's: its turn's end, an interrupt, the program taking it
// back, nobody answering in time.
func TestServerRequestClosesSayWhatWasSeen(t *testing.T) {
	for _, c := range []struct {
		name  string
		close func(s *Local, f *sessiontest.FakeProtocol)
		words string
	}{
		{"the turn's end", func(_ *Local, f *sessiontest.FakeProtocol) { f.TurnEnded("done", Usage{}) }, ServerTurnEndedWords},
		{"an interrupt", func(_ *Local, f *sessiontest.FakeProtocol) { f.TurnEnded("interrupted", Usage{}) }, TurnStoppedWords},
		{"withdrawn", func(_ *Local, f *sessiontest.FakeProtocol) { f.PermissionWithdrawn("srv") }, ServerWithdrawnWords},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, _, f := protocolSession(t, Options{})
			f.TurnStarted("")
			f.Permission(serverAsk("srv", "example-tools", "Go?", "send", ""))
			c.close(s, f)
			var e TranscriptEntry
			for _, x := range allEntries(t, s) {
				if x.Kind == EntryPermission {
					e = x
				}
			}
			if e.State != PermissionWithdrawn || e.Why != c.words {
				t.Fatalf("closed %+v", e)
			}
			for _, r := range f.Replies() {
				if r.Ref == "srv" && (r.Verdict.Allow || r.Verdict.ByPerson) {
					t.Fatalf("replied %+v", r)
				}
			}
		})
	}
}

// The new sort is made in one place: every other door handed its shape is
// refused, the program told no by a refusal that is no person's: a server's
// request naming a call, a folder, or an answer for the session; a call's
// request carrying a server or a message; a sort the session does not
// know; a request past a bound, not one object of its fields, or naming
// another server than its object; one while the session takes none. A
// held request with no call and a tool's name is a call's, bound as any.
func TestTheServerSortIsMadeInOnePlace(t *testing.T) {
	s, _, f := protocolSession(t, Options{})
	f.TurnStarted("")
	ok := serverAsk("x", "example-tools", "Go?", "send", `{"a":1}`)
	mut := func(ref string, edit func(*PermissionRequest)) PermissionRequest {
		r := ok
		r.Ref = ref
		edit(&r)
		return r
	}
	for _, r := range []PermissionRequest{
		mut("with-call", func(r *PermissionRequest) { r.Call = "c1" }),
		mut("with-cwd", func(r *PermissionRequest) { r.Cwd = "/work" }),
		mut("offers-session", func(r *PermissionRequest) { r.OffersSession = true }),
		mut("deny-stops-turn", func(r *PermissionRequest) { r.DenyStopsTurn = true }),
		mut("unknown-sort", func(r *PermissionRequest) { r.Kind = "tool" }),
		mut("call-with-server", func(r *PermissionRequest) { r.Kind = PermissionCall; r.Call = "c1" }),
		mut("call-with-message", func(r *PermissionRequest) { r.Kind = PermissionCall; r.Server = ""; r.Call = "c1" }),
		mut("another-server", func(r *PermissionRequest) { r.Server = "other" }),
		mut("another-message", func(r *PermissionRequest) { r.Message = "Stop?" }),
		mut("another-tool", func(r *PermissionRequest) { r.Tool = "Bash" }),
		mut("not-an-object", func(r *PermissionRequest) { r.Input = []byte(`["send"]`) }),
		mut("an-extra-key", func(r *PermissionRequest) {
			r.Input = []byte(`{"extra":1,"message":"Go?","server":"example-tools","tool":"send"}`)
		}),
		mut("arguments-an-array", func(r *PermissionRequest) {
			r.Input = []byte(`{"arguments":[1],"message":"Go?","server":"example-tools","tool":"send"}`)
		}),
		serverAsk("server-too-long", strings.Repeat("s", MaxRequestServer+1), "Go?", "send", ""),
		serverAsk("message-too-long", "example-tools", strings.Repeat("m", MaxRequestMessage+1), "send", ""),
		serverAsk("tool-too-long", "example-tools", "Go?", strings.Repeat("t", MaxRequestTool+1), ""),
		serverAsk("server-control", "exa\x07mple", "Go?", "send", ""),
		serverAsk("input-too-large", "example-tools", "Go?", "send", `{"a":"`+strings.Repeat("x", MaxTranscriptPart)+`"}`),
	} {
		f.Permission(r)
		v := replyTo(t, f, r.Ref)
		if v.Allow || v.ByPerson || v.Message == "" {
			t.Fatalf("%s: replied %+v", r.Ref, v)
		}
		if s.Info().Attention.Kind == KindPermission {
			t.Fatalf("%s: shown", r.Ref)
		}
	}
	// A call announced with the very tool and input: a request naming it
	// with a server's fields, or of a sort the session does not know, is
	// still refused, never bound to it.
	f.ToolStarted(ToolStep{Ref: "c9", Name: "send", Input: ok.Input})
	for _, r := range []PermissionRequest{
		mut("bound-with-server", func(r *PermissionRequest) { r.Kind = PermissionCall; r.Call = "c9" }),
		mut("bound-unknown-sort", func(r *PermissionRequest) { r.Kind = "tool"; r.Call = "c9"; r.Server, r.Message = "", "" }),
	} {
		f.Permission(r)
		if v := replyTo(t, f, r.Ref); v.Allow || v.ByPerson || s.Info().Attention.Kind == KindPermission {
			t.Fatalf("%s: replied %+v, attention %+v", r.Ref, v, s.Info().Attention)
		}
	}
	// A call's door: an empty call with a tool's name is a call's request,
	// judged as one (no call announced: denied).
	e, v := inStreamAsked(t, s, f, "call-door", "", "send", `{"a":1}`)
	deniedWith(t, s, e, v, NotACallWords)
	if e.PermissionKind != "" {
		t.Fatalf("a call's request took the server's sort: %+v", e)
	}
	// While the session takes none.
	s.mu.Lock()
	s.way.Load().restarting = true
	s.mu.Unlock()
	f.Permission(mut("restarting", func(*PermissionRequest) {}))
	if v := replyTo(t, f, "restarting"); v.Allow || v.Message != ServerNotNowWords {
		t.Fatalf("restarting: %+v", v)
	}
}

// Tool servers' requests have a quota of their own, below the list's
// bound: past it one more is refused with a refusal that is no person's,
// and a call's request after the flood is still shown.
func TestServerRequestsHaveAQuota(t *testing.T) {
	s, _, f := protocolSession(t, Options{})
	f.TurnStarted("")
	for i := range MaxServerRequests + 3 {
		f.Permission(serverAsk("srv-"+string(rune('a'+i)), "example-tools", "Go?", "send", ""))
	}
	open, _ := s.OpenPermissions()
	if open != MaxServerRequests {
		t.Fatalf("%d open, want %d", open, MaxServerRequests)
	}
	for i := MaxServerRequests; i < MaxServerRequests+3; i++ {
		if v := replyTo(t, f, "srv-"+string(rune('a'+i))); v.Allow || v.ByPerson || v.Message != TooManyRequestsWords {
			t.Fatalf("past the quota: %+v", v)
		}
	}
	f.ToolStarted(ToolStep{Ref: "c1", Name: "commandExecution", Input: []byte(`{"command":"make"}`)})
	e, v := inStreamAsked(t, s, f, "req-1", "c1", "commandExecution", `{"command":"make"}`)
	if v != nil || e.State != PermissionOpen {
		t.Fatalf("a command after the flood: %+v %+v", e, v)
	}
}

// An answer for the rest of the child's session is taken only for a
// request that offers it, checked as it is matched and again as it is
// handed (ErrBadAnswer, nothing claimed, the request left open); it is
// handed as an allow for the session, recorded allowedSession and said in
// the activity only once written; a choice the driver did not write is
// recorded withdrawn, and nothing says it was allowed for the session.
func TestAllowSessionOnlyWhereOffered(t *testing.T) {
	s, _, f := protocolSession(t, Options{})
	f.TurnStarted("")
	f.ToolStarted(ToolStep{Ref: "c1", Name: "commandExecution", Input: []byte(`{"command":"make"}`)})
	cmd, _ := inStreamAsked(t, s, f, "req-1", "c1", "commandExecution", `{"command":"make"}`)
	claimed := false
	seam := func() { claimed = true }
	s.permissionClaimed.Store(&seam)
	if err := s.AnswerPermission(context.Background(), operator(t, s), answerOf(cmd, proto.PermissionAllowSession)); !errors.Is(err, ErrBadAnswer) {
		t.Fatalf("a command's answer for the session: %v", err)
	}
	if e := lastEntry(t, s); e.State != PermissionOpen || claimed {
		t.Fatalf("the command's request %+v, claimed %v", e, claimed)
	}
	s.permissionClaimed.Store(nil)
	f.Permission(serverAsk("srv", "example-tools", "Go?", "send", ""))
	srv := lastEntry(t, s)
	if err := s.AnswerPermission(context.Background(), operator(t, s), answerOf(srv, proto.PermissionAllowSession)); !errors.Is(err, ErrBadAnswer) {
		t.Fatalf("a server's request's answer for the session: %v", err)
	}
	change := `{"changes":[{"diff":"-a\n+b\n","kind":{"type":"update"},"path":"/work/x"}]}`
	f.ToolStarted(ToolStep{Ref: "c2", Name: "fileChange", Input: []byte(change)})
	f.Permission(PermissionRequest{Ref: "req-2", Call: "c2", Tool: "fileChange", Input: []byte(change), OffersSession: true})
	e := lastEntry(t, s)
	if !e.OffersSession || strings.Join(e.Choices, ",") != "allow_once,allow_session,deny" {
		t.Fatalf("the change's entry %+v", e)
	}
	if err := s.AnswerPermission(context.Background(), operator(t, s), answerOf(e, proto.PermissionAllowSession)); err != nil {
		t.Fatal(err)
	}
	if v := replyTo(t, f, "req-2"); !v.Allow || !v.ForSession || v.ByPerson {
		t.Fatalf("handed %+v", v)
	}
	closed := lastEntry(t, s)
	acts := s.Activity()
	if closed.State != PermissionAllowedSession || acts[len(acts)-1].Message != "Allowed for this chat: Change a file?" {
		t.Fatalf("recorded %+v %+v", closed, acts[len(acts)-1])
	}

	// Not written: withdrawn, and no activity says it was allowed.
	s2, _, f2 := protocolSession(t, Options{})
	f2.ReplyErr = errors.New("not written")
	f2.TurnStarted("")
	f2.ToolStarted(ToolStep{Ref: "c2", Name: "fileChange", Input: []byte(change)})
	f2.Permission(PermissionRequest{Ref: "req-2", Call: "c2", Tool: "fileChange", Input: []byte(change), OffersSession: true})
	e = lastEntry(t, s2)
	if err := s2.AnswerPermission(context.Background(), operator(t, s2), answerOf(e, proto.PermissionAllowSession)); !errors.Is(err, ErrQuestionAnswered) {
		t.Fatalf("an answer not written: %v", err)
	}
	if closed := lastEntry(t, s2); closed.State != PermissionWithdrawn {
		t.Fatalf("recorded %+v", closed)
	}
	for _, a := range s2.Activity() {
		if strings.Contains(a.Message, "for this session") {
			t.Fatalf("said before it was written: %+v", a)
		}
	}
}

// A permission entry's new fields are bounded and say themselves on the
// wire: permissionKind, server, message, offersSession, denyStopsTurn and
// denyNoMessage, absent where they do not hold (absent: today's deny, which
// goes on and carries its message); allow_session a choice of its own, never allow_once.
func TestPermissionEntryKindsAreBounded(t *testing.T) {
	b, err := json.Marshal(TranscriptEntry{Kind: EntryPermission, PermissionKind: PermissionKindServer, Server: "s", Message: "m", OffersSession: true, DenyStopsTurn: true, DenyNoMessage: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{`"permissionKind":"server"`, `"server":"s"`, `"message":"m"`, `"offersSession":true`, `"denyStopsTurn":true`, `"denyNoMessage":true`} {
		if !strings.Contains(string(b), k) {
			t.Fatalf("%s holds no %s", b, k)
		}
	}
	b, _ = json.Marshal(TranscriptEntry{Kind: EntryPermission, Call: "c1"})
	for _, k := range []string{"permissionKind", "server", "message", "offersSession", "denyStopsTurn", "denyNoMessage"} {
		if strings.Contains(string(b), `"`+k+`"`) {
			t.Fatalf("a call's entry says %s: %s", k, b)
		}
	}
	if MaxRequestServer != 128 || MaxRequestMessage != 2000 || MaxRequestTool != 256 || MaxServerRequests >= MaxPendingPermissions || MaxServerRequests < 1 {
		t.Fatal("the bounds moved")
	}
	a := proto.PermissionAnswer{T: proto.CtlPermissionAnswer, ReqID: "a1", Question: "q", Sha256: strings.Repeat("0", 64), Choice: proto.PermissionAllowSession}
	if !a.Valid() {
		t.Fatal("allow_session is not a choice")
	}
	a.Message = "why"
	if a.Valid() {
		t.Fatal("allow_session takes a message")
	}
}
