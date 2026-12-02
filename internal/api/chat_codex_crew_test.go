package api

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/session"
)

// A crew asked around a Codex chat, by its agent's token or the workbench's,
// is refused 409 chat_no_crew in the refusal's words before anything is
// made: no crew saved, no run, no member's session started, the session
// left untagged; its chat still takes its owner's next line, and it moves
// back to its terminal.
func TestACodexChatAskingForACrewIsRefusedAndKeepsItsChat(t *testing.T) {
	c, _ := newCodexChatEnv(t, nil, nil)
	l := c.launchCodex(t)
	id := l.Info().ID
	c.turnEnded(t, id)
	if code, out := c.move(t, id, session.WayProtocol); code != http.StatusOK {
		t.Fatalf("to Chat: %d %v", code, out)
	}
	moved(t, l, session.WayProtocol)
	terminals := len(c.rt.Asked("StartTerminal"))
	body := crewBody("me", memberDef("me", "codex", "manual"), memberDef("other", "codex", "immediately"))
	for _, tok := range []string{c.agentToken(id), adminToken} {
		resp, out := c.do("POST", "/api/sessions/"+id+"/crew", tok, body)
		if code, words := refusalOf(out); resp.StatusCode != http.StatusConflict || code != "chat_no_crew" || words != session.ChatNoCrewWords {
			t.Fatalf("a crew around a Codex chat: %d %v", resp.StatusCode, out)
		}
	}
	if list, total, err := c.srv.crews.List(0, 10); err != nil || total != 0 || len(list) != 0 {
		t.Fatalf("crews saved: %d %v %v", total, list, err)
	}
	if runs := c.srv.runs.List(); len(runs) != 0 {
		t.Fatalf("runs launched: %v", runs)
	}
	if n := len(c.rt.Asked("StartTerminal")); n != terminals {
		t.Fatalf("%d terminals started, %d before the request", n, terminals)
	}
	if n := len(c.srv.registry.List()); n != 1 {
		t.Fatalf("%d sessions listed", n)
	}
	if ref := l.Info().Crew; ref != nil {
		t.Fatalf("the session is tagged %+v", ref)
	}
	if _, err := l.Submit(context.Background(), session.Submission{Text: "hello", By: operatorChat(t, l)}); err != nil && !errors.Is(err, session.ErrSubmitPending) {
		t.Fatal(err)
	}
	entriesWhen(t, l, "the stub's answer", func(es []session.TranscriptEntry) bool {
		return hasEntry(es, func(e session.TranscriptEntry) bool {
			return e.Kind == session.EntryText && e.Text == "stub chat: hello" && e.Final
		})
	})
	entriesWhen(t, l, "the turn's end", func(es []session.TranscriptEntry) bool {
		return hasEntry(es, func(e session.TranscriptEntry) bool { return e.Kind == session.EntryTurn && e.Phase == "end" })
	})
	if code, out := c.move(t, id, session.WayTerminal); code != http.StatusOK {
		t.Fatalf("back to the terminal: %d %v", code, out)
	}
	moved(t, l, session.WayTerminal)
}

// formsItsCrew asks a crew of two of agent around id with id's agent token,
// wants it formed and the session tagged as its member me, and stops the
// run at the test's cleanup, before the server's sessions are stopped.
func formsItsCrew(t *testing.T, c *chatEnvT, id, agent string) {
	t.Helper()
	resp, out := c.do("POST", "/api/sessions/"+id+"/crew", c.agentToken(id), crewBody("me", memberDef("me", agent, "manual"), memberDef("other", agent, "manual")))
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("a crew: %d %v", resp.StatusCode, out)
	}
	run, _ := out["run"].(map[string]any)
	runID, _ := run["id"].(string)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		_ = c.srv.runs.Stop(ctx, runID)
	})
	if ref := c.local(id).Info().Crew; ref == nil || ref.RunID != runID || ref.Member != "me" {
		t.Fatalf("the session's crew %+v, run %s", ref, runID)
	}
}

// A Codex session in its terminal forms a crew around itself as before.
func TestACodexTerminalFormsACrew(t *testing.T) {
	c, _ := newCodexChatEnv(t, nil, nil)
	l := c.launchCodex(t)
	c.turnEnded(t, l.Info().ID)
	formsItsCrew(t, c, l.Info().ID, "codex")
}

// A Claude Code chat forms a crew around itself as before: its driver takes
// lines from more than the operator's own connection.
func TestAClaudeChatFormsACrew(t *testing.T) {
	c := newMoveEnv(t, nil, nil)
	l := c.launch(t)
	id := l.Info().ID
	c.turnEnded(t, id)
	if code, out := c.move(t, id, session.WayProtocol); code != http.StatusOK {
		t.Fatalf("to Chat: %d %v", code, out)
	}
	moved(t, l, session.WayProtocol)
	formsItsCrew(t, c, id, "claude")
}
