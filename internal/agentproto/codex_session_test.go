package agentproto

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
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
	s, srv, drv, _ := codexSessionGated(t)
	return s, srv, drv
}

// codexSessionGated is codexSessionDriver with the driver's writes through
// a gate.
func codexSessionGated(t *testing.T) (*session.Local, *codexServer, *Codex, *writeGate) {
	t.Helper()
	s, srv, drv, gate, _ := codexSessionOn(t, false)
	return s, srv, drv, gate
}

// codexMovedSessionGated is codexSessionGated for a session that came into
// its chat by a move from its terminal, so that it can go back to it: the
// terminals the session starts are told (each start's conversation).
func codexMovedSessionGated(t *testing.T) (*session.Local, *codexServer, *Codex, *writeGate, func() []string) {
	t.Helper()
	return codexSessionOn(t, true)
}

// codexSessionOn is the session of codexSessionGated, in its chat by a
// move from its terminal when moved, else put there directly.
func codexSessionOn(t *testing.T, moved bool) (*session.Local, *codexServer, *Codex, *writeGate, func() []string) {
	t.Helper()
	s := session.NewLocal(session.Info{ID: "sess", Kind: session.KindServer, Cwd: t.TempDir(), Cols: 80, Rows: 24,
		AgentSession: &session.AgentSession{ID: fixtureThread, Resumable: true}}, sessiontest.NewFakeProc(), session.Options{ScrollbackBytes: 4096})
	t.Cleanup(func() { _ = s.Stop(context.Background()) })
	var srv *codexServer
	var drv *Codex
	var gate *writeGate
	start := func(_ context.Context, conv string) (session.Child, session.Protocol, error) {
		c, fake, g := codexPipesGated(t, CodexOptions{Resume: CodexResume{Thread: conv}})
		srv, drv, gate = fake, c, g
		return &pipeChild{done: make(chan struct{})}, c, nil
	}
	var tmu sync.Mutex
	var terms []string
	started := func() []string {
		tmu.Lock()
		defer tmu.Unlock()
		return append([]string(nil), terms...)
	}
	if moved {
		terminal := func(_ context.Context, conv string, _, _ uint16) (session.Process, error) {
			tmu.Lock()
			terms = append(terms, conv)
			tmu.Unlock()
			return sessiontest.NewFakeProc(), nil
		}
		// The terminal's first turn has ended: a move to Chat is taken.
		s.SetAttention(session.AttentionDone, "a turn of its own", session.SourceAPI)
		if _, err := s.SwapWay(session.WayProtocol, session.MoveStarts{Protocol: start, Terminal: terminal}); err != nil {
			t.Fatal(err)
		}
		waitUntil(t, "the move to Chat", func() bool { return !s.Moving() && s.Way() == session.WayProtocol })
	} else if err := sessiontest.EnterProtocol(s, start); err != nil {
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
	return s, srv, drv, gate, started
}

// waitUntil waits for ok to hold, within the test's deadline.
func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := testDeadline(t)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("waited for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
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
		if err := s.AnswerPermission(context.Background(), owner, proto.PermissionAnswer{T: proto.CtlPermissionAnswer, ReqID: "a" + ref, Question: r.Question, Call: r.Call, Sha256: r.InputSha256, CardSha256: r.CardSha256, Choice: choice}); err != nil {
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
			err = s.AnswerPermission(context.Background(), owner, proto.PermissionAnswer{T: proto.CtlPermissionAnswer, ReqID: "a1", Question: r.Question, Call: r.Call, Sha256: r.InputSha256, CardSha256: r.CardSha256, Choice: choice})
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
	if !strings.Contains(CodexBackWords, "continue in its terminal") || !strings.Contains(CodexBackEndedWords, "the session ended") || !strings.Contains(CodexBackEndedWords, "continue in its terminal") {
		t.Fatalf("the words %q %q", CodexBackWords, CodexBackEndedWords)
	}
}

// The replies that wait for the writer are bounded by themselves: with the
// writer held and the session's places for tool servers' requests full,
// the same id sent thousands of times is refused by the session each time,
// and each refusal's reply gives its wait up as the next request replaces
// its own; the replies holding a place stay within the bound all along,
// a command's approval sent last is handed to the session, and once the
// writer goes on each request is answered at most once.
func TestCodexRepliesWaitingForTheWriterAreBounded(t *testing.T) {
	s, srv, drv, gate := codexSessionGated(t)
	turn := "turn-test-1"
	ask := func(id string) string { return toolAsk(t, id, map[string]string{"turnId": `"` + turn + `"`}, nil) }
	for i := range session.MaxServerRequests {
		srv.write(ask(strconv.Itoa(100 + i)))
	}
	entriesNow(t, s, "the session's places for tool servers' requests full", func(es []session.TranscriptEntry) bool {
		n := 0
		for _, e := range es {
			if e.Kind == session.EntryPermission && e.State == session.PermissionOpen {
				n++
			}
		}
		return n == session.MaxServerRequests
	})
	release := gate.arm()
	defer release()
	// Refused by the session: its refusal's write waits at the gate,
	// holding the writer.
	srv.write(ask("200"))
	select {
	case <-gate.entered:
	case <-time.After(time.Until(testDeadline(t))):
		t.Fatal("the refusal's write never reached the gate")
	}
	itemEvent(srv, "started", turn, cmdItem("call-1", "ls"))
	const n = 2000
	flood := make(chan struct{})
	go func() {
		defer close(flood)
		for range n {
			srv.write(ask("300"))
		}
		srv.write(cmdApproval(`7`, turn, "call-1", "ls", declineDecisions, ""))
	}()
	most := 0
	deadline := testDeadline(t)
	for {
		w := drv.replyWaiting()
		most = max(most, w)
		if w > maxCodexReplyWaits {
			t.Fatalf("%d replies wait for the writer, past the bound of %d", w, maxCodexReplyWaits)
		}
		// The transcript is read once the driver holds the approval: a read
		// of thousands of entries each turn of the loop would hold the
		// session's lock against the flood it watches.
		if drv.holdsItem("call-1") {
			if hasOpenCall(allEntries(s), "call-1") {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("the command's approval was not handed to the session (at most %d replies waited)", most)
		}
		time.Sleep(time.Millisecond)
	}
	<-flood
	release()
	srv.await(`"id":300,`)
	// A request the driver refuses itself, answered once every write
	// before it is done.
	srv.write(`{"id":999,"method":"account/chatgptAuthTokens/refresh","params":{}}`)
	srv.await(`"id":999}`)
	count := map[string]int{}
	for _, l := range srv.written() {
		for _, id := range []string{"100", "101", "102", "103", "200", "300", "7"} {
			if strings.HasPrefix(l, `{"id":`+id+`,`) {
				count[id]++
			}
		}
	}
	if count["200"] != 1 || count["300"] != 1 || count["7"] != 0 || count["100"]+count["101"]+count["102"]+count["103"] != 0 {
		t.Fatalf("the answers written: %v", count)
	}
}

// hasOpenCall says es holds an open request bound to the call.
func hasOpenCall(es []session.TranscriptEntry, call string) bool {
	for _, e := range es {
		if e.Kind == session.EntryPermission && e.Call == call && e.State == session.PermissionOpen {
			return true
		}
	}
	return false
}

// holdsItem says the driver holds a request bound to the item.
func (c *Codex) holdsItem(item string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, r := range c.requests {
		if r.item == item {
			return true
		}
	}
	return false
}

// allEntries is every entry the transcript keeps, page after page, from
// the oldest it still keeps (found by halving: a read from before it is
// refused gone).
func allEntries(s *session.Local) []session.TranscriptEntry {
	var lo, hi uint64 = 0, 1 << 32
	for lo < hi {
		mid := lo + (hi-lo)/2
		if _, err := s.Transcript(mid, 1); err != nil {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	var all []session.TranscriptEntry
	after := lo
	for {
		es, _ := s.Transcript(after, session.MaxTranscriptPage)
		if len(es) == 0 {
			return all
		}
		all = append(all, es...)
		after = es[len(es)-1].Seq
	}
}

// A deny's two facts reach the entry from the driver: a command whose
// request lists no decline is denied with cancel, which stops the turn
// (denyStopsTurn); one that lists decline, and a file change, go on;
// every Codex request's deny carries no message (denyNoMessage), so the
// card asks for none. A tool server's request says no message too, and
// never that its deny stops the turn.
func TestCodexADenysFactsReachTheEntry(t *testing.T) {
	s, srv := codexSession(t)
	turn := "turn-test-1"
	itemEvent(srv, "started", turn, cmdItem("call-1", "make test"))
	srv.write(cmdApproval(`7`, turn, "call-1", "make test", recordedDecisions, ""))
	itemEvent(srv, "started", turn, cmdItem("call-2", "ls"))
	srv.write(cmdApproval(`8`, turn, "call-2", "ls", declineDecisions, ""))
	itemEvent(srv, "started", turn, changeItem("call-3"))
	srv.write(changeApproval(`9`, turn, "call-3", ""))
	srv.write(toolAsk(t, "10", map[string]string{"turnId": `"` + turn + `"`}, nil))
	es := entriesNow(t, s, "the four requests", func(es []session.TranscriptEntry) bool {
		_, d := requestOf(es, "codex-req-4")
		return d
	})
	for ref, stops := range map[string]bool{"codex-req-1": true, "codex-req-2": false, "codex-req-3": false, "codex-req-4": false} {
		r, _ := requestOf(es, ref)
		if r.DenyStopsTurn != stops || !r.DenyNoMessage {
			t.Fatalf("%s: denyStopsTurn %v denyNoMessage %v, want %v and true", ref, r.DenyStopsTurn, r.DenyNoMessage, stops)
		}
	}
}

// openRequest waits for the session to hold the request ref open, and
// answers its entry.
func openRequest(t *testing.T, s *session.Local, ref string) session.TranscriptEntry {
	t.Helper()
	es := entriesNow(t, s, ref+" open", func(es []session.TranscriptEntry) bool {
		e, ok := requestOf(es, ref)
		return ok && e.State == session.PermissionOpen
	})
	e, _ := requestOf(es, ref)
	return e
}

// answerOf is the operator's answer to the request e with choice.
func answerOf(e session.TranscriptEntry, choice string) proto.PermissionAnswer {
	return proto.PermissionAnswer{T: proto.CtlPermissionAnswer, ReqID: "a-" + e.Ref, Question: e.Question, Call: e.Call, Sha256: e.InputSha256, CardSha256: e.CardSha256, Choice: choice}
}

// A reply that finds the replies waiting for the writer at their bound ends
// the chat: with the writer held by an operator's answer, 254 refusals of
// the session's waiting behind it, and one of them given up as its request
// is replaced while its place is still counted (held at the seam), the
// replacement's refusal takes the last place; the operator's answer to the
// one request still open then finds none. The session goes back to its
// terminal with the driver's sentence, the answer's card says it, the
// answer that held the writer says it too once the end closed the input,
// nothing is written for either, and no reply and no goroutine is left on
// the writer.
func TestCodexAReplyThatFindsNoPlaceEndsTheChat(t *testing.T) {
	s, srv, drv, gate, terms := codexMovedSessionGated(t)
	turn := "turn-test-1"
	itemEvent(srv, "started", turn, cmdItem("call-1", "ls"))
	srv.write(cmdApproval(`1`, turn, "call-1", "ls", declineDecisions, ""))
	live := openRequest(t, s, "codex-req-1")
	itemEvent(srv, "started", turn, cmdItem("call-2", "pwd"))
	srv.write(cmdApproval(`2`, turn, "call-2", "pwd", declineDecisions, ""))
	first := openRequest(t, s, "codex-req-2")
	owner, err := s.AttachWith(session.AttachOptions{Role: session.RoleControl, Name: "Ada", Owner: true}, quiet{})
	if err != nil {
		t.Fatal(err)
	}
	page := &entrySink{}
	if _, err := s.AttachWith(session.AttachOptions{Role: session.RoleView, Name: "Ada"}, page); err != nil {
		t.Fatal(err)
	}

	// The operator's answer to the second request holds the writer.
	release := gate.arm()
	defer release()
	firstDone := make(chan error, 1)
	go func() {
		firstDone <- s.AnswerPermission(context.Background(), owner, answerOf(first, proto.PermissionAllowOnce))
	}()
	select {
	case <-gate.entered:
	case <-time.After(time.Until(testDeadline(t))):
		t.Fatal("the answer's write never reached the gate")
	}
	// The same call asked again and again: each refused by the session, its
	// refusal waiting for the writer.
	for i := range maxCodexReplyWaits - 2 {
		srv.write(cmdApproval(strconv.Itoa(100+i), turn, "call-1", "ls", declineDecisions, ""))
	}
	waitUntil(t, "255 replies waiting", func() bool { return drv.replyWaiting() == maxCodexReplyWaits-1 })

	// One of them replaced: its reply gives its wait up, its place held at
	// the seam; the replacement's refusal takes the last place.
	gaveUp := make(chan struct{}, 1)
	hold := make(chan struct{})
	var holdOnce sync.Once
	letGo := func() { holdOnce.Do(func() { close(hold) }) }
	defer letGo()
	drv.mu.Lock()
	drv.replyGaveUp = func() {
		gaveUp <- struct{}{}
		<-hold
	}
	drv.mu.Unlock()
	srv.write(cmdApproval(`150`, turn, "call-1", "ls", declineDecisions, ""))
	select {
	case <-gaveUp:
	case <-time.After(time.Until(testDeadline(t))):
		t.Fatal("the replaced request's reply never gave its wait up")
	}
	waitUntil(t, "every place taken", func() bool { return drv.replyWaiting() == maxCodexReplyWaits })

	// The operator's answer to the open request finds no place.
	if err := s.AnswerPermission(context.Background(), owner, answerOf(live, proto.PermissionAllowOnce)); !errors.Is(err, session.ErrQuestionAnswered) {
		t.Fatalf("the answer that found no place: %v", err)
	}
	letGo()
	waitUntil(t, "the session back in its terminal", func() bool { return !s.Moving() && s.Way() == session.WayTerminal })
	if s.Info().Status.Ended() {
		t.Fatal("the session ended; it can go back to its terminal")
	}
	if got := terms(); len(got) != 1 || got[0] != fixtureThread {
		t.Fatalf("the terminals started: %v", got)
	}
	select {
	case err := <-firstDone:
		if !errors.Is(err, session.ErrQuestionAnswered) {
			t.Fatalf("the answer that held the writer: %v", err)
		}
	case <-time.After(time.Until(testDeadline(t))):
		t.Fatal("the answer that held the writer never returned")
	}
	// What a page attached all along was sent: each card's last state, and
	// the notice of the way back.
	for _, ref := range []string{"codex-req-1", "codex-req-2"} {
		waitUntil(t, ref+"'s card withdrawn with the driver's sentence", func() bool {
			e := page.last(ref)
			return e.State == session.PermissionWithdrawn && e.Why == CodexBackWords
		})
	}
	waitUntil(t, "the notice of the way back", func() bool { return page.told(CodexBackWords) })
	waitUntil(t, "no reply and no goroutine left on the writer", func() bool { return drv.replyWaiting() == 0 && drv.onWriter() == 0 })
	for _, l := range srv.written() {
		if strings.Contains(l, `"decision"`) {
			t.Fatalf("a decision was written: %s", l)
		}
	}
}

// A chat that goes back to its terminal closes every request still open
// with the driver's sentence, and writes nothing for it: a line past the
// bound with a command's request open.
func TestCodexBackClosesEveryOpenRequestWithItsWords(t *testing.T) {
	s, srv, _, _, terms := codexMovedSessionGated(t)
	page := &entrySink{}
	if _, err := s.AttachWith(session.AttachOptions{Role: session.RoleView, Name: "Ada"}, page); err != nil {
		t.Fatal(err)
	}
	turn := "turn-test-1"
	itemEvent(srv, "started", turn, cmdItem("call-1", "ls"))
	srv.write(cmdApproval(`7`, turn, "call-1", "ls", declineDecisions, ""))
	openRequest(t, s, "codex-req-1")
	srv.write(`{"method":"item/completed","params":{"pad":"` + strings.Repeat("a", session.MaxProtocolLine) + `"}}`)
	waitUntil(t, "the session back in its terminal", func() bool { return !s.Moving() && s.Way() == session.WayTerminal })
	if got := terms(); len(got) != 1 || got[0] != fixtureThread {
		t.Fatalf("the terminals started: %v", got)
	}
	waitUntil(t, "the request's card withdrawn with the driver's sentence", func() bool {
		e := page.last("codex-req-1")
		return e.State == session.PermissionWithdrawn && e.Why == CodexBackWords
	})
	for _, l := range srv.written() {
		if strings.Contains(l, `"decision"`) {
			t.Fatalf("a decision was written: %s", l)
		}
	}
}

// An operator's answer waiting for the writer that is never written says
// so on its card, and leaves nothing on the writer: when its request is
// replaced or resolved meanwhile, "The request was lost."; when the session
// stops and closes the child's input, the same. Nothing is written for it.
func TestCodexAnAnswerNotWrittenSaysWhatBecameOfIt(t *testing.T) {
	for _, way := range []string{"replaced", "resolved", "stopped"} {
		t.Run(way, func(t *testing.T) {
			s, srv, drv, gate := codexSessionGated(t)
			turn := "turn-test-1"
			itemEvent(srv, "started", turn, cmdItem("call-1", "ls"))
			srv.write(cmdApproval(`7`, turn, "call-1", "ls", declineDecisions, ""))
			e := openRequest(t, s, "codex-req-1")
			release := gate.arm()
			defer release()
			// The same call asked again: the session's refusal holds the
			// writer.
			srv.write(cmdApproval(`8`, turn, "call-1", "ls", declineDecisions, ""))
			select {
			case <-gate.entered:
			case <-time.After(time.Until(testDeadline(t))):
				t.Fatal("the refusal's write never reached the gate")
			}
			owner, err := s.AttachWith(session.AttachOptions{Role: session.RoleControl, Name: "Ada", Owner: true}, quiet{})
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() {
				done <- s.AnswerPermission(context.Background(), owner, answerOf(e, proto.PermissionAllowOnce))
			}()
			waitUntil(t, "the answer waiting for the writer", func() bool { return drv.replyWaiting() == 2 })
			switch way {
			case "replaced":
				itemEvent(srv, "started", turn, cmdItem("call-2", "pwd"))
				srv.write(cmdApproval(`7`, turn, "call-2", "pwd", declineDecisions, ""))
			case "resolved":
				srv.write(`{"method":"serverRequest/resolved","params":{"threadId":"` + fixtureThread + `","requestId":7}}`)
			case "stopped":
				go func() { _ = s.Stop(context.Background()) }()
			}
			select {
			case err := <-done:
				if !errors.Is(err, session.ErrQuestionAnswered) {
					t.Fatalf("the answer: %v", err)
				}
			case <-time.After(time.Until(testDeadline(t))):
				t.Fatal("the answer never returned")
			}
			es := entriesNow(t, s, "the answer's card", func(es []session.TranscriptEntry) bool {
				e, _ := requestOf(es, "codex-req-1")
				return e.State == session.PermissionWithdrawn
			})
			if e, _ := requestOf(es, "codex-req-1"); e.Why != session.RequestLostWords {
				t.Fatalf("the answer's card: %+v", e)
			}
			if way == "replaced" {
				if n := openRequest(t, s, "codex-req-3"); n.Call != "call-2" {
					t.Fatalf("the replacement's card: %+v", n)
				}
				release()
			}
			if way == "stopped" {
				waitUntil(t, "no goroutine left on the writer", func() bool { return drv.replyWaiting() == 0 && drv.onWriter() == 0 })
			} else {
				waitUntil(t, "only the refusal left on the writer", func() bool { return drv.replyWaiting() <= 1 })
				release()
				srv.await(`"id":8,`)
				waitUntil(t, "no goroutine left on the writer", func() bool { return drv.replyWaiting() == 0 && drv.onWriter() == 0 })
			}
			for _, l := range srv.written() {
				if strings.HasPrefix(l, `{"id":7,`) {
					t.Fatalf("a line for the answer: %s", l)
				}
			}
		})
	}
}

// entrySink is a page's socket: it keeps the last state of each permission
// request's entry it was sent, and the notices' words.
type entrySink struct {
	mu      sync.Mutex
	cards   map[string]session.TranscriptEntry
	notices []string
}

func (k *entrySink) WriteFrame(b []byte) error {
	if len(b) == 0 || b[0] != proto.TypeTranscript {
		return nil
	}
	var f struct {
		T     string                  `json:"t"`
		Entry session.TranscriptEntry `json:"entry"`
	}
	if json.Unmarshal(b[1:], &f) != nil || f.T != "entry" {
		return nil
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	switch f.Entry.Kind {
	case session.EntryPermission:
		if k.cards == nil {
			k.cards = map[string]session.TranscriptEntry{}
		}
		k.cards[f.Entry.Ref] = f.Entry
	case session.EntryNotice:
		k.notices = append(k.notices, f.Entry.Words)
	}
	return nil
}

func (k *entrySink) Close(error) {}

// last is the last state of the request ref's entry the page was sent.
func (k *entrySink) last(ref string) session.TranscriptEntry {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.cards[ref]
}

// told says the page was sent a notice of words.
func (k *entrySink) told(words string) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return slices.Contains(k.notices, words)
}
