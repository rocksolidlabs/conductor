package api

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/ext"
	"github.com/rocksolidlabs/conductor/internal/proto"
	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// A skill call in a crew member's chat, through the server
// (docs/plans/chat-or-terminal.md, design 7): in a turn the run's own line
// started (a provider's launch of a saved crew, the run's message bar), the
// call is put to the operator by the skill's name and answered by the
// operator alone; a turn with a line of a link's beside it refuses it.

// memberChats makes every member's session of the test's runs a chat over a
// FakeProtocol (newLocalSeam), its run's crew reference on it, a line its
// agent does not confirm unconfirmed after acceptWait (the session's own
// when zero), and answers each member's chat by its name once the engine
// has made it.
type memberChats struct {
	mu    sync.Mutex
	chats map[string]memberChat
}

type memberChat struct {
	fp    *sessiontest.FakeProtocol
	local *session.Local
}

func chatMembers(t *testing.T, acceptWait time.Duration) *memberChats {
	t.Helper()
	m := &memberChats{chats: map[string]memberChat{}}
	f := func(s *Server, req createSessionRequest, ref *session.CrewRef) (*session.Local, *apiError) {
		p := sessiontest.NewFakeProc()
		r := *ref
		info := session.Info{ID: session.NewID(), Name: req.Name, Kind: session.KindServer, AgentID: req.AgentID, Cwd: req.Cwd, Status: session.StatusRunning, Cols: 80, Rows: 24, Crew: &r, CreatedAt: time.Now().UTC()}
		l := session.NewLocal(info, p, session.Options{OnChange: s.localChange, OnActivity: s.localActivity, Log: s.log, ScrollbackBytes: 4096, Transport: proto.TransportWS, AcceptWait: acceptWait})
		fp := sessiontest.NewFakeProtocol()
		if err := sessiontest.EnterProtocol(l, fp.Start()); err != nil {
			t.Error(err)
			return nil, newAPIError(http.StatusInternalServerError, "test", err.Error())
		}
		if err := s.registry.Add(l); err != nil {
			return nil, newAPIError(http.StatusConflict, "too_many_sessions", err.Error())
		}
		t.Cleanup(func() {
			_ = l.Stop(context.Background())
			p.End(0)
		})
		m.mu.Lock()
		m.chats[r.Member] = memberChat{fp: fp, local: l}
		m.mu.Unlock()
		return l, nil
	}
	newLocalSeam.Store(&f)
	t.Cleanup(func() { newLocalSeam.Store(nil) })
	return m
}

// of waits for member's chat; the bound only bounds a hang.
func (m *memberChats) of(t *testing.T, member string) memberChat {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		m.mu.Lock()
		c, ok := m.chats[member]
		m.mu.Unlock()
		if ok {
			return c
		}
		if time.Now().After(deadline) {
			t.Fatalf("no chat for %s", member)
		}
		time.Sleep(time.Millisecond)
	}
}

// sentN waits until the agent was sent n messages and returns them; the
// bound only bounds a hang.
func sentN(t *testing.T, fp *sessiontest.FakeProtocol, n int) []session.Message {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if !fp.Await(ctx, func(calls []string) bool { return sessiontest.Count(calls, "send") >= n }) {
		t.Fatalf("the agent was sent %+v, want %d", fp.Sent(), n)
	}
	return fp.Sent()
}

// skillInStream has the agent call its skill tool in the turn under way,
// the request in its own stream.
func skillInStream(t *testing.T, fp *sessiontest.FakeProtocol, tag string) {
	t.Helper()
	input := []byte(`{"skill":"hello"}`)
	if !fp.ToolStarted(session.ToolStep{Ref: "c-" + tag, Name: "Skill", Input: input}) ||
		!fp.Permission(session.PermissionRequest{Ref: "req-" + tag, Call: "c-" + tag, Tool: "Skill", Input: input}) {
		t.Fatal("the chat's output ended")
	}
}

// verdictOn waits for the session's verdict on the in-stream request ref; the
// bound only bounds a hang.
func verdictOn(t *testing.T, fp *sessiontest.FakeProtocol, ref string) session.Verdict {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		for _, r := range fp.Replies() {
			if r.Ref == ref {
				return r.Verdict
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("no verdict on %s", ref)
		}
		time.Sleep(time.Millisecond)
	}
}

// promptedCrew saves a crew of one member, lead, started at once with a
// prompt, working in e's root.
func promptedCrew(t *testing.T, e *testEnv) string {
	t.Helper()
	return e.sendCrew("POST", "/api/crews", map[string]any{
		"name": "Notes", "goal": "write the notes", "cwd": e.root, "where": "server", "isolation": "none",
		"members": []any{map[string]any{"name": "lead", "agentId": "cat", "prompt": "Plan it.", "start": map[string]any{"when": "immediately"}}},
	}, http.StatusCreated)["id"].(string)
}

// noAnswerFrom says a connection with token cannot answer the request r:
// its permission_answer is not_answerer, and the call stays unanswered.
func noAnswerFrom(t *testing.T, e *testEnv, fp *sessiontest.FakeProtocol, sid, token, reqID string, r session.TranscriptEntry) {
	t.Helper()
	w := dialViewer(t, e, sid, token)
	helloChat(w, ^uint64(0))
	w.until("the welcome", controlOf(proto.CtlWelcome), nil)
	w.until("ready", controlOf(proto.CtlReady), nil)
	w.send(permissionAnswer(r, reqID, proto.PermissionAllowOnce, ""))
	if c := w.until("the answer's word", func(c chatFrame) bool { return c.names(reqID) }, nil); c.m["code"] != proto.ErrCodeNotAnswerer {
		t.Fatalf("a permission_answer by %s: %v", reqID, c.m)
	}
	for _, rep := range fp.Replies() {
		if rep.Ref == "req-1" {
			t.Fatalf("answered by %s: %+v", reqID, rep.Verdict)
		}
	}
}

// A provider's launch of a saved crew: its member's prompt starts a turn in
// which a skill call is asked of the operator, by the skill's name; a
// control link of the member's session, a link to its run and a decision
// link of its run each try
// Allow once and are refused, the call unanswered; the operator's Allow
// once is delivered as an allow.
func TestAProvidersLaunchOfASavedCrewAsksAMembersSkill(t *testing.T) {
	e := newTestEnv(t, nil)
	e.stopEverything(t)
	chats := chatMembers(t, 0)
	id := promptedCrew(t, e)
	ref, err := testHost(e.srv, t.Context(), "sched").Launch(t.Context(), ext.LaunchRequest{Crew: id, By: ada})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.srv.runs.Stop(context.Background(), ref.ID) })
	lead := chats.of(t, "lead")
	prompt := sentN(t, lead.fp, 1)[0]
	if prompt.Text != "Plan it." {
		t.Fatalf("the prompt %q", prompt.Text)
	}
	lead.fp.Accepted(prompt.Ref)
	lead.fp.TurnStarted("")
	skillInStream(t, lead.fp, "1")
	r := openEntry(t, lead.local, "c-1")
	if r.Plain != "skill" || r.Summary != `{"skill":"hello"}` {
		t.Fatalf("the question %+v", r)
	}
	if att := lead.local.Info().Attention; att.Kind != session.KindPermission || att.Message != "Run a skill?" {
		t.Fatalf("the attention %+v", att)
	}
	sid := lead.local.Info().ID
	_, linkTok, err := e.srv.links.Create(sid, session.RoleControl, "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	noAnswerFrom(t, e, lead.fp, sid, linkTok, "g1", r)
	_, runTok, err := e.srv.links.CreateRunLink(ref.ID, session.RoleControl, "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	noAnswerFrom(t, e, lead.fp, sid, runTok, "g2", r)
	_, decideTok, err := e.srv.links.CreateRunDecision(ref.ID, session.RoleControl, "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	noAnswerFrom(t, e, lead.fp, sid, decideTok, "g3", r)
	op := dialViewer(t, e, sid, adminToken)
	helloChat(op, ^uint64(0))
	op.until("the welcome", controlOf(proto.CtlWelcome), nil)
	op.until("ready", controlOf(proto.CtlReady), nil)
	op.send(permissionAnswer(r, "a1", proto.PermissionAllowOnce, ""))
	if c := op.until("the operator's word", func(c chatFrame) bool { return c.names("a1") }, nil); c.m["t"] != proto.CtlAnswerOK {
		t.Fatalf("the operator's answer: %v", c.m)
	}
	if v := verdictOn(t, lead.fp, "req-1"); !v.Allow {
		t.Fatalf("the operator's allow delivered as %+v", v)
	}
}

// The run's message bar (POST /api/runs/{run}/broadcast) admits the admin
// principal alone: a link refused; the operator's line starts a turn in
// which a skill call is asked; with a link's line in the same turn, it is
// refused without a question or an entry.
func TestTheRunsMessageBarLineAsksAMembersSkill(t *testing.T) {
	for _, withLink := range []bool{false, true} {
		name := "the message bar's line"
		if withLink {
			name += " and a link's"
		}
		t.Run(name, func(t *testing.T) {
			e := newTestEnv(t, nil)
			e.stopEverything(t)
			// With a link's line, the message bar's line goes unconfirmed at
			// once, so that the link's is written before the turn begins.
			var acceptWait time.Duration
			if withLink {
				acceptWait = time.Millisecond
			}
			chats := chatMembers(t, acceptWait)
			id := promptedCrew(t, e)
			resp, out := e.do("POST", "/api/crews/"+id+"/launch", adminToken, map[string]any{})
			if resp.StatusCode != http.StatusCreated {
				t.Fatalf("launch: %d %v", resp.StatusCode, out)
			}
			runID := out["run"].(map[string]any)["id"].(string)
			t.Cleanup(func() { _ = e.srv.runs.Stop(context.Background(), runID) })
			lead := chats.of(t, "lead")
			prompt := sentN(t, lead.fp, 1)[0]
			lead.fp.Accepted(prompt.Ref)
			lead.fp.TurnStarted("")
			lead.fp.TurnEnded("done", session.Usage{})
			sid := lead.local.Info().ID
			_, linkTok, err := e.srv.links.Create(sid, session.RoleControl, "", time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			body := map[string]any{"text": "use the hello skill", "byName": "Ada"}
			if resp, _ := e.do("POST", "/api/runs/"+runID+"/broadcast", linkTok, body); resp.StatusCode != http.StatusUnauthorized {
				t.Fatalf("a link's broadcast: %d", resp.StatusCode)
			}
			// The bar's line counts as sent once lead's agent takes it, taken as soon as it is written; with a link's line, the
			// agent takes it only after the link's, and the broadcast answers it unconfirmed.
			want := "sent"
			if withLink {
				want = "unconfirmed"
			} else {
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
					defer cancel()
					if lead.fp.Await(ctx, func(calls []string) bool { return sessiontest.Count(calls, "send") >= 2 }) {
						lead.fp.Accepted(lead.fp.Sent()[1].Ref)
					}
				}()
			}
			deadline := time.Now().Add(30 * time.Second)
			for {
				resp, out := e.do("POST", "/api/runs/"+runID+"/broadcast", adminToken, body)
				if resp.StatusCode != http.StatusOK {
					t.Fatalf("the broadcast: %d %v", resp.StatusCode, out)
				}
				if got, _ := out[want].([]any); len(got) == 1 {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("the broadcast was never sent: %v", out)
				}
				time.Sleep(5 * time.Millisecond)
			}
			line := sentN(t, lead.fp, 2)[1]
			if line.Text != "use the hello skill" {
				t.Fatalf("the line %q", line.Text)
			}
			if withLink {
				link, err := lead.local.AttachWith(session.AttachOptions{Role: session.RoleControl, LinkID: "link-1", Name: "Guest", Owner: true, ViewerSocket: true}, quietSink{})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { lead.local.Detach(link) })
				if _, err := lead.local.Submit(context.Background(), session.Submission{Text: "/hello", By: link}); err != nil && err != session.ErrSubmitPending {
					t.Fatal(err)
				}
				linked := sentN(t, lead.fp, 3)[2]
				lead.fp.Accepted(linked.Ref)
				lead.fp.Accepted(line.Ref)
			}
			lead.fp.TurnStarted("")
			skillInStream(t, lead.fp, "1")
			if withLink {
				if v := verdictOn(t, lead.fp, "req-1"); v.Allow || v.Message != session.SkillOwnLineWords {
					t.Fatalf("the skill call %+v", v)
				}
				if open, _ := lead.local.OpenPermissions(); open != 0 {
					t.Fatalf("%d open", open)
				}
				return
			}
			if r := openEntry(t, lead.local, "c-1"); r.Plain != "skill" {
				t.Fatalf("the question %+v", r)
			}
		})
	}
}
