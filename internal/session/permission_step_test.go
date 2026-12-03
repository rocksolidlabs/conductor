package session

import (
	"context"
	"strconv"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/proto"
)

// A request whose input holds more than its call as announced (a step
// input: Codex's command with its reason) is bound to the call by the step
// input's digest and shown, and answered, under the whole input's; the step
// input must be held whole in the input shown, so that no member shown
// stands in for one of the call's: one whose input changes a member of the
// step's, leaves one out, or whose step input is not of one clean form is
// denied "Not a call this session is making." and put to no one.
func TestAStepInputBindsTheCallAndTheInputShownIsAnswered(t *testing.T) {
	s, _, f := protocolSession(t, Options{})
	f.TurnStarted("")
	step := `{"command":"ls","cwd":"/work"}`
	for i, c := range []struct {
		input, step string
	}{
		{`{"command":"rm -rf /work","cwd":"/work","reason":"tidy"}`, step},
		{`{"command":"ls","reason":"tidy"}`, step},
		{`{"command":"ls","cwd":"/work","reason":"tidy"}`, `{"command":"ls","cwd":"/work","cwd":"/"}`},
		{`{"command":"ls","cwd":"/work","reason":"tidy"}`, `["ls","/work"]`},
	} {
		ref, call := "bad-"+strconv.Itoa(i), "bc"+strconv.Itoa(i)
		f.ToolStarted(ToolStep{Ref: call, Name: "commandExecution", Input: []byte(step)})
		f.Permission(PermissionRequest{Ref: ref, Call: call, Tool: "commandExecution", Input: []byte(c.input), StepInput: []byte(c.step)})
		if v := replyTo(t, f, ref); v.Allow || v.Message != NotACallWords {
			t.Fatalf("case %d: handed %+v", i, v)
		}
		if e := lastEntry(t, s); e.State != PermissionDenied || e.Why != NotACallWords {
			t.Fatalf("case %d: the entry %+v", i, e)
		}
	}

	f.ToolStarted(ToolStep{Ref: "c1", Name: "commandExecution", Input: []byte(step)})
	shown := `{"command":"ls","cwd":"/work","reason":"tidy"}`
	f.Permission(PermissionRequest{Ref: "req-1", Call: "c1", Tool: "commandExecution", Input: []byte(shown), StepInput: []byte(step)})
	e := lastEntry(t, s)
	if e.State != PermissionOpen || e.InputSha256 != inputDigest("commandExecution", []byte(shown)) {
		t.Fatalf("the entry %+v", e)
	}
	stepAnswer := answerOf(e, proto.PermissionAllowOnce)
	stepAnswer.Sha256 = inputDigest("commandExecution", []byte(step))
	if err := s.AnswerPermission(context.Background(), operator(t, s), stepAnswer); err != ErrStaleRequest {
		t.Fatalf("an answer naming the step's digest: %v", err)
	}
	if err := s.AnswerPermission(context.Background(), operator(t, s), answerOf(e, proto.PermissionAllowOnce)); err != nil {
		t.Fatal(err)
	}
	if v := replyTo(t, f, "req-1"); !v.Allow {
		t.Fatalf("handed %+v", v)
	}
}
