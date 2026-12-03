package session

import (
	"context"
	"errors"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/proto"
	"github.com/rocksolidlabs/conductor/internal/session/sessiontest"
)

// operatorOnlyFake is the fake driver saying it takes the operator's own
// lines alone, as Codex's does.
type operatorOnlyFake struct{ *sessiontest.FakeProtocol }

func (operatorOnlyFake) OperatorOnly() bool { return true }

// A chat whose driver takes the operator's own lines alone (Codex's) takes
// the operator's own chat connection's typed line, and refuses every other
// line before anything is queued, in its words (not_sent): a link viewer's
// with control, a controller who is not the owner, the owner's connection
// over a host or a switchyard (not the server's own socket), the owner's
// quiet connection, the operator's line on a crew member's chat, a line
// relayed for its author, a run's delivery and a line Conductor writes
// itself. The same lines on a chat whose driver says nothing of it are
// taken as before.
func TestAChatOfTheOperatorsLinesAloneRefusesEveryOther(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		crew bool
		sub  func(t *testing.T, s *Local) Submission
		want bool
	}{
		{name: "the operator's own chat connection", want: true, sub: func(t *testing.T, s *Local) Submission {
			by, _ := attachAs(t, s, operatorChat)
			return Submission{Text: "hello", By: by}
		}},
		{name: "a control link's viewer", sub: func(t *testing.T, s *Local) Submission {
			by, _ := attachAs(t, s, AttachOptions{Role: RoleControl, LinkID: "link-1", Name: "Guest", ViewerSocket: true})
			return Submission{Text: "hello", By: by}
		}},
		{name: "a controller that is not the owner", sub: func(t *testing.T, s *Local) Submission {
			by, _ := attachAs(t, s, AttachOptions{Role: RoleControl, Name: "Bo", ViewerSocket: true})
			return Submission{Text: "hello", By: by}
		}},
		{name: "the owner through a host", sub: func(t *testing.T, s *Local) Submission {
			by, _ := attachAs(t, s, AttachOptions{Role: RoleControl, Name: "Ada", Owner: true})
			return Submission{Text: "hello", By: by}
		}},
		{name: "the owner's quiet connection", sub: func(t *testing.T, s *Local) Submission {
			by, _ := attachAs(t, s, AttachOptions{Role: RoleControl, Name: "Ada", Owner: true, ViewerSocket: true, ChatOnly: true})
			return Submission{Text: "hello", By: by}
		}},
		{name: "a crew member's chat", crew: true, sub: func(t *testing.T, s *Local) Submission {
			by, _ := attachAs(t, s, operatorChat)
			return Submission{Text: "hello", By: by}
		}},
		{name: "a line relayed for its author", sub: func(t *testing.T, s *Local) Submission {
			from, _ := attachAs(t, s, operatorChat)
			return Submission{Text: "hello", From: from, ByName: "Ada", ByPerson: true}
		}},
		{name: "the operator's line with From beside By", sub: func(t *testing.T, s *Local) Submission {
			by, _ := attachAs(t, s, operatorChat)
			return Submission{Text: "hello", By: by, From: by}
		}},
		{name: "a run's delivery", crew: true, sub: func(t *testing.T, s *Local) Submission {
			return Submission{Text: "hello", RunDelivered: true}
		}},
		{name: "a line Conductor writes itself", sub: func(t *testing.T, s *Local) Submission {
			return Submission{Text: "hello", ByName: "Conductor"}
		}},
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
				f.ProtocolName = "codex-app-server"
				start := f.Start()
				if only {
					start = func(ctx context.Context, conv string) (Child, Protocol, error) {
						child, _, err := f.Start()(ctx, conv)
						return child, operatorOnlyFake{f}, err
					}
				}
				if err := s.enterProtocol(ctx, start); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = s.Stop(context.Background()) })
				sub := c.sub(t, s)
				_, err := s.Submit(ctx, sub)
				if only && !c.want {
					if !errors.Is(err, ErrOperatorOnly) {
						t.Fatalf("Submit = %v, want ErrOperatorOnly", err)
					}
					if code, words := chatCode(err); code != proto.ErrCodeNotSent || words != OperatorOnlyWords {
						t.Fatalf("told %q %q", code, words)
					}
					for _, e := range allEntries(t, s) {
						if e.Kind == EntryPrompt {
							t.Fatalf("a refused line was queued: %+v", e)
						}
					}
					if n := len(f.Sent()); n != 0 {
						t.Fatalf("a refused line was sent: %+v", f.Sent())
					}
					return
				}
				if !errors.Is(err, ErrSubmitPending) {
					t.Fatalf("Submit = %v", err)
				}
				waitCalls(t, f, "the write", sends(1))
			})
		}
	}
}
