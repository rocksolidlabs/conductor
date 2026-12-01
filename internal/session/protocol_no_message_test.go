package session

import (
	"bytes"
	"context"
	"errors"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/proto"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// A viewer is told its lines cannot reach the chat (the welcome's
// noMessage) exactly where Submit refuses its typed line as not the
// operator's own: on a chat whose driver takes the operator's own lines
// alone, every connection but the operator's own chat connection is told
// and refused (a control link's viewer, a controller that is not the owner,
// the owner through a host or a switchyard, the owner's quiet connection,
// the operator on a crew member's chat), the operator's own chat
// connection neither; on a chat whose driver says nothing of it nobody is
// told and nobody refused.
func TestAViewerIsToldItCannotMessageExactlyWhereSubmitRefuses(t *testing.T) {
	cases := []struct {
		name string
		crew bool
		o    AttachOptions
		told bool
	}{
		{name: "the operator's own chat connection", o: operatorChat},
		{name: "a control link's viewer", o: AttachOptions{Role: RoleControl, LinkID: "link-1", Name: "Guest", ViewerSocket: true}, told: true},
		{name: "a controller that is not the owner", o: AttachOptions{Role: RoleControl, Name: "Bo", ViewerSocket: true}, told: true},
		{name: "the owner through a host", o: AttachOptions{Role: RoleControl, Name: "Ada", Owner: true}, told: true},
		{name: "the owner's quiet connection", o: AttachOptions{Role: RoleControl, Name: "Ada", Owner: true, ViewerSocket: true, ChatOnly: true}, told: true},
		{name: "the operator on a crew member's chat", crew: true, o: operatorChat, told: true},
	}
	for _, only := range []bool{true, false} {
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				s, _ := newLocalWith(t, Options{ScrollbackBytes: 4096})
				if c.crew {
					s.mu.Lock()
					s.info.Crew = &CrewRef{RunID: "run-1", Member: "writer"}
					s.mu.Unlock()
				}
				f := sessiontest.NewFakeProtocol()
				f.ProtocolName, f.IsOperatorOnly = "codex-app-server", only
				if err := s.enterProtocol(context.Background(), f.Start()); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = s.Stop(context.Background()) })
				sub, sink := attachAs(t, s, c.o)
				told := bytes.Contains(welcomeOf(t, sink), []byte(`"noMessage":true`))
				_, err := s.Submit(context.Background(), Submission{Text: "hello", By: sub})
				refused := errors.Is(err, ErrOperatorOnly)
				if told != refused {
					t.Fatalf("told %v, refused %v (%v): one rule for both", told, refused, err)
				}
				if told != (only && c.told) {
					t.Fatalf("told %v on a chat of the operator's lines alone (%v)", told, only)
				}
			})
		}
	}
	// A session in its terminal tells nobody.
	plain, _ := newLocalWith(t, Options{ScrollbackBytes: 4096})
	_, sink := attachAs(t, plain, AttachOptions{Role: RoleControl, LinkID: "link-1", Name: "Guest", ViewerSocket: true})
	if w := welcomeOf(t, sink); bytes.Contains(w, []byte("noMessage")) {
		t.Fatalf("a terminal session's welcome: %s", w)
	}
}

// After a move to a chat of the operator's lines alone, the way message
// tells every open connection but the operator's own chat connection that
// its lines cannot reach it; a crew formed around the session then tells
// the operator's connection too, and its line is refused from then on. A
// move to a chat whose driver says nothing of it tells nobody.
func TestTheWayMessageSaysWhoCannotMessage(t *testing.T) {
	for _, only := range []bool{true, false} {
		t.Run(map[bool]string{true: "operator's lines alone", false: "anyone's lines"}[only], func(t *testing.T) {
			s, _ := movable(t, 0)
			op, own := attachAs(t, s, operatorChat)
			linkSub, link := attachAs(t, s, AttachOptions{Role: RoleControl, LinkID: "link-1", Name: "Guest", ViewerSocket: true})
			peerSub, peer := attachAs(t, s, AttachOptions{Role: RoleControl, Name: "Ada", Owner: true})
			ts := &terminals{}
			ts.cleanup(t)
			f := sessiontest.NewFakeProtocol()
			f.IsOperatorOnly = only
			toChat(t, s, f, ts)
			for _, sub := range []*Subscription{op, linkSub, peerSub} {
				drainedOf(t, sub)
			}
			last := func(sink *chanSink) map[string]any {
				t.Helper()
				ways := wayMessages(sink)
				if len(ways) == 0 || ways[len(ways)-1]["way"] != proto.WayProtocol {
					t.Fatalf("no way message to the chat: %v", ways)
				}
				return ways[len(ways)-1]
			}
			if m := last(own); m["noMessage"] != nil {
				t.Fatalf("the operator's way message: %v", m)
			}
			for _, sink := range []*chanSink{link, peer} {
				if m := last(sink); (m["noMessage"] == true) != only {
					t.Fatalf("another connection's way message: %v", m)
				}
			}
			if !s.SetCrew(CrewRef{RunID: "run-1", Member: "lead"}) {
				t.Fatal("SetCrew set nothing")
			}
			drainedOf(t, op)
			if m := last(own); (m["noMessage"] == true) != only {
				t.Fatalf("the operator's way message once a crew formed: %v", m)
			}
			_, err := s.Submit(context.Background(), Submission{Text: "hello", By: op})
			if errors.Is(err, ErrOperatorOnly) != only {
				t.Fatalf("the operator's line once a crew formed: %v", err)
			}
		})
	}
}

// The page draws, in a box's place, the refusal's own sentence without
// "Not sent: " (its copy, web/app/utils/protocol.ts OPERATOR_ONLY_LINE):
// the copy is OperatorOnlyLine, its first letter a capital.
func TestTheAppHoldsWhoMayMessageInTheRefusalsWords(t *testing.T) {
	src, err := os.ReadFile("../../web/app/utils/protocol.ts")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^export const OPERATOR_ONLY_LINE = "([^"\n]*)"$`).FindSubmatch(src)
	if want := strings.ToUpper(OperatorOnlyLine[:1]) + OperatorOnlyLine[1:]; m == nil || string(m[1]) != want {
		t.Fatalf("protocol.ts's OPERATOR_ONLY_LINE is not %q: %q", want, m)
	}
	if OperatorOnlyWords != "Not sent: "+OperatorOnlyLine {
		t.Fatalf("the refusal's words %q", OperatorOnlyWords)
	}
}
