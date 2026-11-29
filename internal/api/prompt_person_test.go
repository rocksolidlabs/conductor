package api

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// Who a chat's line is signed by is the server's word, never the name: the
// run's message bar's line from an admin whose display name is "crew" says
// its name is a person's (TranscriptEntry.ByPerson); the crew's prompt,
// which goes by "crew" too, does not.
func TestTheMessageBarsLineSaysItsNameIsAPersons(t *testing.T) {
	e := newTestEnv(t, nil)
	e.stopEverything(t)
	chats := chatMembers(t, 0)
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
	// The broadcast is sent once lead's agent takes the line: taken as the agent does, as soon as it is written.
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		if lead.fp.Await(ctx, func(calls []string) bool { return sessiontest.Count(calls, "send") >= 2 }) {
			lead.fp.Accepted(lead.fp.Sent()[1].Ref)
		}
	}()
	deadline := time.Now().Add(30 * time.Second)
	for {
		resp, out := e.do("POST", "/api/runs/"+runID+"/broadcast", adminToken, map[string]any{"text": "the notes are due", "byName": "crew"})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("the broadcast: %d %v", resp.StatusCode, out)
		}
		if sent, _ := out["sent"].([]any); len(sent) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the broadcast was never sent: %v", out)
		}
		time.Sleep(5 * time.Millisecond)
	}
	es, _ := lead.local.Transcript(0, session.MaxTranscriptPage)
	var prompts []session.TranscriptEntry
	for _, en := range es {
		if en.Kind == session.EntryPrompt {
			prompts = append(prompts, en)
		}
	}
	if len(prompts) != 2 {
		t.Fatalf("the prompts %+v", prompts)
	}
	if p := prompts[0]; p.Text != "Plan it." || p.By != "conductor" || p.ByName != "crew" || p.ByPerson {
		t.Fatalf("the crew's prompt %+v", p)
	}
	if p := prompts[1]; p.Text != "the notes are due" || p.By != "conductor" || p.ByName != "crew" || !p.ByPerson {
		t.Fatalf("the message bar's line %+v", p)
	}
}
