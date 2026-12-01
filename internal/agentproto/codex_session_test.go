package agentproto

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/proto"
	"github.com/rocksolidlabs/conductor/internal/pty"
	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// pipeChild is a chat's child for a driver on io.Pipes: done once stopped.
type pipeChild struct {
	once sync.Once
	done chan struct{}
}

func (c *pipeChild) Done() <-chan struct{} { return c.done }
func (c *pipeChild) Exit() pty.ExitStatus  { return pty.ExitStatus{Code: -1} }
func (c *pipeChild) Stop(context.Context, time.Duration) error {
	c.once.Do(func() { close(c.done) })
	return nil
}

type quiet struct{}

func (quiet) WriteFrame([]byte) error { return nil }
func (quiet) Close(error)             {}

// codexSession is a session in the protocol way whose driver is the Codex
// driver on a fake app server, on the fixtures' thread, a turn under way.
func codexSession(t *testing.T) (*session.Local, *codexServer) {
	s, srv, _ := codexSessionDriver(t)
	return s, srv
}

// codexSessionDriver is codexSession with its driver.
func codexSessionDriver(t *testing.T) (*session.Local, *codexServer, *Codex) {
	t.Helper()
	s := session.NewLocal(session.Info{ID: "sess", Kind: session.KindServer, Cwd: t.TempDir(), Cols: 80, Rows: 24,
		AgentSession: &session.AgentSession{ID: fixtureThread, Resumable: true}}, sessiontest.NewFakeProc(), session.Options{ScrollbackBytes: 4096})
	t.Cleanup(func() { _ = s.Stop(context.Background()) })
	var srv *codexServer
	var drv *Codex
	start := func(_ context.Context, conv string) (session.Child, session.Protocol, error) {
		c, fake := codexPipes(t, CodexOptions{Resume: CodexResume{Thread: conv}})
		srv, drv = fake, c
		return &pipeChild{done: make(chan struct{})}, c, nil
	}
	if err := sessiontest.EnterProtocol(s, start); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Submit(context.Background(), session.Submission{Text: "go", By: operatorChat(t, s)}); err != nil && !errors.Is(err, session.ErrSubmitPending) {
		t.Fatal(err)
	}
	// The turn under way once the session applied its start: what the test
	// writes after goes behind the fake's own answers on the one pipe.
	entriesNow(t, s, "the turn's start", func(es []session.TranscriptEntry) bool {
		for _, e := range es {
			if e.Kind == session.EntryTurn && e.Phase == "start" {
				return true
			}
		}
		return false
	})
	return s, srv, drv
}

// operatorChat attaches the operator's own chat connection to s: the
// owner's, with control, by the server's own viewer socket. A Codex chat
// takes its typed lines alone.
func operatorChat(t *testing.T, s *session.Local) *session.Subscription {
	t.Helper()
	sub, err := s.AttachWith(session.AttachOptions{Role: session.RoleControl, Name: "Ada", Owner: true, ViewerSocket: true}, quiet{})
	if err != nil {
		t.Fatal(err)
	}
	return sub
}

// entriesNow is the session's transcript, waited for until ok holds.
func entriesNow(t *testing.T, s *session.Local, what string, ok func([]session.TranscriptEntry) bool) []session.TranscriptEntry {
	t.Helper()
	deadline := testDeadline(t)
	for {
		es, _ := s.Transcript(0, session.MaxTranscriptPage)
		if ok(es) {
			return es
		}
		if time.Now().After(deadline) {
			t.Fatalf("waited for %s: %+v", what, es)
		}
		time.Sleep(time.Millisecond)
	}
}

func requestOf(es []session.TranscriptEntry, ref string) (session.TranscriptEntry, bool) {
	for _, e := range es {
		if e.Kind == session.EntryPermission && e.Ref == ref {
			return e, true
		}
	}
	return session.TranscriptEntry{}, false
}

func stepOf(es []session.TranscriptEntry, ref string) session.TranscriptEntry {
	for _, e := range es {
		if e.Kind == session.EntryTool && e.Ref == ref {
			return e
		}
	}
	return session.TranscriptEntry{}
}

// Through the driver and its fake app server, a command's approval and a
// file change's approval are each the session's question bound to their
// item: the request's call is the item's id, its tool the name the item was
// announced under, its digest the announced step's; the operator's answer
// reaches the server for that request's own id. A request that names a
// folder other than its item's, a root to write under, or an item never
// announced is refused by the driver at once and never reaches the session.
func TestCodexApprovalsAreTheSessionsQuestionBoundToTheirItem(t *testing.T) {
	s, srv := codexSession(t)
	turn := "turn-test-1"
	itemEvent(srv, "started", turn, cmdItem("call-1", "make test"))
	srv.write(cmdApproval(`7`, turn, "call-1", "make test", declineDecisions, ""))
	itemEvent(srv, "started", turn, changeItem("call-2"))
	srv.write(changeApproval(`8`, turn, "call-2", ""))
	es := entriesNow(t, s, "both requests", func(es []session.TranscriptEntry) bool {
		_, a := requestOf(es, "codex-req-1")
		_, b := requestOf(es, "codex-req-2")
		return a && b
	})
	for ref, want := range map[string]struct{ call, tool string }{"codex-req-1": {"call-1", "commandExecution"}, "codex-req-2": {"call-2", "fileChange"}} {
		r, _ := requestOf(es, ref)
		step := stepOf(es, want.call)
		if r.State != session.PermissionOpen || r.Call != want.call || r.Tool != want.tool || r.Question == "" || r.InputSha256 != step.InputSha256 || step.Tool != want.tool {
			t.Fatalf("%s: the request %+v, its step %+v", ref, r, step)
		}
	}
	if r, _ := requestOf(es, "codex-req-1"); r.Cwd != "/work" || r.Plain != "command" {
		t.Fatalf("the command's request %+v", r)
	}

	// The operator's answers reach the server for each request's own id.
	owner, err := s.AttachWith(session.AttachOptions{Role: session.RoleControl, Name: "Ada", Owner: true}, quiet{})
	if err != nil {
		t.Fatal(err)
	}
	for i, ref := range []string{"codex-req-1", "codex-req-2"} {
		r, _ := requestOf(es, ref)
		choice := proto.PermissionAllowOnce
		if i == 1 {
			choice = proto.PermissionDeny
		}
		if err := s.AnswerPermission(context.Background(), owner, proto.PermissionAnswer{T: proto.CtlPermissionAnswer, ReqID: "a" + ref, Question: r.Question, Call: r.Call, Sha256: r.InputSha256, Choice: choice}); err != nil {
			t.Fatal(err)
		}
	}
	if got := srv.await(`"id":7,`); got != `{"id":7,"result":{"decision":"accept"}}` {
		t.Fatalf("the command's answer %s", got)
	}
	if got := srv.await(`"id":8,`); got != `{"id":8,"result":{"decision":"decline"}}` {
		t.Fatalf("the file change's answer %s", got)
	}

	// What its item did not show is refused at once.
	itemEvent(srv, "started", turn, cmdItem("call-3", "ls"))
	srv.write(strings.Replace(cmdApproval(`9`, turn, "call-3", "ls", declineDecisions, ""), `"cwd":"/work"`, `"cwd":"/"`, 1))
	itemEvent(srv, "started", turn, changeItem("call-4"))
	srv.write(changeApproval(`10`, turn, "call-4", `,"grantRoot":"/"`))
	srv.write(cmdApproval(`11`, turn, "call-never", "ls", declineDecisions, ""))
	for _, id := range []string{"9", "10", "11"} {
		if got := srv.await(`"id":` + id + `,`); got != `{"id":`+id+`,"result":{"decision":"decline"}}` {
			t.Fatalf("request %s's answer %s", id, got)
		}
	}
	es, _ = s.Transcript(0, session.MaxTranscriptPage)
	for _, ref := range []string{"codex-req-3", "codex-req-4", "codex-req-5"} {
		if r, ok := requestOf(es, ref); ok {
			t.Fatalf("a refused request reached the session: %+v", r)
		}
	}
	if n := strings.Count(strings.Join(srv.written(), "\n"), `"accept"`); n != 1 {
		t.Fatalf("%d accepts: only the operator's Allow is one", n)
	}
}

// An answer that reached nobody is not recorded as given: when the driver no
// longer holds the request as the operator's verdict is handed to it (the
// server resolved it meanwhile), the request is recorded withdrawn and the
// answer is told question_answered, for an allow and for a deny; no
// decision is written for it.
func TestCodexAnAnswerThatReachedNobodyIsRecordedWithdrawn(t *testing.T) {
	for _, choice := range []string{proto.PermissionAllowOnce, proto.PermissionDeny} {
		t.Run(choice, func(t *testing.T) {
			s, srv, drv := codexSessionDriver(t)
			itemEvent(srv, "started", "turn-test-1", cmdItem("call-1", "ls"))
			srv.write(cmdApproval(`7`, "turn-test-1", "call-1", "ls", declineDecisions, ""))
			es := entriesNow(t, s, "the request", func(es []session.TranscriptEntry) bool { _, ok := requestOf(es, "codex-req-1"); return ok })
			r, _ := requestOf(es, "codex-req-1")
			// The server's resolve, read by the driver in the gap between the
			// session's hand-over and the driver's reply.
			drv.mu.Lock()
			delete(drv.requests, "codex-req-1")
			delete(drv.byKey, "n:7")
			drv.mu.Unlock()
			owner, err := s.AttachWith(session.AttachOptions{Role: session.RoleControl, Name: "Ada", Owner: true}, quiet{})
			if err != nil {
				t.Fatal(err)
			}
			err = s.AnswerPermission(context.Background(), owner, proto.PermissionAnswer{T: proto.CtlPermissionAnswer, ReqID: "a1", Question: r.Question, Call: r.Call, Sha256: r.InputSha256, Choice: choice})
			if !errors.Is(err, session.ErrQuestionAnswered) {
				t.Fatalf("the answer: %v", err)
			}
			es = entriesNow(t, s, "the request withdrawn", func(es []session.TranscriptEntry) bool {
				e, _ := requestOf(es, "codex-req-1")
				return e.State == session.PermissionWithdrawn
			})
			if e, _ := requestOf(es, "codex-req-1"); e.Why != session.RequestLostWords {
				t.Fatalf("the request %+v", e)
			}
			for _, l := range srv.written() {
				if strings.Contains(l, `"decision"`) {
					t.Fatalf("a decision was written: %s", l)
				}
			}
		})
	}
}

// An interrupt with a request open: the program ends the turn before it
// resolves the request, and the command's item never completes. The
// session withdraws the request "The turn was stopped.", the step ends
// interrupted, and nothing is written for the request after the turn's end
// (the driver cleared it there), nor told for its late resolution.
func TestCodexInterruptWithARequestOpen(t *testing.T) {
	s, srv := codexSession(t)
	turn := "turn-test-1"
	itemEvent(srv, "started", turn, cmdItem("call-1", "sleep 30"))
	srv.write(cmdApproval(`5`, turn, "call-1", "sleep 30", recordedDecisions, ""))
	entriesNow(t, s, "the request", func(es []session.TranscriptEntry) bool { _, ok := requestOf(es, "codex-req-1"); return ok })
	if err := s.Interrupt(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	es := entriesNow(t, s, "the request withdrawn", func(es []session.TranscriptEntry) bool {
		e, _ := requestOf(es, "codex-req-1")
		return e.State == session.PermissionWithdrawn
	})
	if e, _ := requestOf(es, "codex-req-1"); e.Why != session.TurnStoppedWords {
		t.Fatalf("the request %+v", e)
	}
	if st := stepOf(es, "call-1"); st.Status != session.ToolInterrupted {
		t.Fatalf("the step %+v", st)
	}
	srv.write(`{"method":"serverRequest/resolved","params":{"threadId":"` + fixtureThread + `","requestId":5}}`)
	// A line the server answers after the resolution: every line before it
	// has been read, and every reply the session made has been written.
	if _, err := s.Submit(context.Background(), session.Submission{Text: "again", By: operatorChat(t, s)}); err != nil && !errors.Is(err, session.ErrSubmitPending) {
		t.Fatal(err)
	}
	srv.await(`"text":"again"`)
	for _, l := range srv.written() {
		if strings.Contains(l, `"id":5,"result"`) {
			t.Fatalf("a line for the cleared request: %s", l)
		}
	}
}

// A chat that must go back to its terminal (a line past the bound) and
// cannot (it came into its chat by no move: no terminal to start) ends,
// and its last sentence says what happened: the session ended, with how
// to continue, never that it went back. A move that can go back says it
// went back and to continue there.
func TestCodexBackThatCannotMoveSaysTheSessionEnded(t *testing.T) {
	s, srv := codexSession(t)
	srv.write(`{"method":"item/completed","params":{"pad":"` + strings.Repeat("a", session.MaxProtocolLine) + `"}}`)
	es := entriesNow(t, s, "the end's notice", func(es []session.TranscriptEntry) bool {
		for _, e := range es {
			if e.Kind == session.EntryNotice && e.Code == NoticeDeclined {
				return true
			}
		}
		return false
	})
	var last session.TranscriptEntry
	for _, e := range es {
		if e.Kind == session.EntryNotice {
			last = e
		}
	}
	if last.Words != CodexBackEndedWords || strings.Contains(last.Words, "went back") {
		t.Fatalf("the last notice %q", last.Words)
	}
	select {
	case <-s.Ended():
	case <-time.After(time.Until(testDeadline(t))):
		t.Fatal("the session did not end")
	}
	if !strings.Contains(CodexBackWords, "went back to its terminal") || !strings.Contains(CodexBackWords, "Continue there") || !strings.Contains(CodexBackEndedWords, "continue in its terminal") {
		t.Fatalf("the words %q %q", CodexBackWords, CodexBackEndedWords)
	}
}
