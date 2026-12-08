package session

import (
	"encoding/json"
	"testing"

	"github.com/rocksolidlabs/conductor/internal/proto"
)

// A viewer's submit finished by a move: the one written to the agent
// (Written) is told unconfirmed, in the words of an unconfirmed message;
// the one never written moving, as before. An answer's word is not the
// submit's and is left as it was.
func TestASubmitAMoveFoundWrittenIsToldUnconfirmed(t *testing.T) {
	read := func(b []byte) map[string]any {
		t.Helper()
		f, err := proto.Decode(b)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := json.Unmarshal(f.Payload, &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	if m := read(SubmitWord("w1", SubmitResult{Written: true}, ErrMoving)); m["code"] != proto.ErrCodeUnconfirmed || m["message"] != UnconfirmedWords || m["requestId"] != "w1" {
		t.Fatalf("a written one's word %v", m)
	}
	if m := read(SubmitWord("q1", SubmitResult{}, ErrMoving)); m["code"] != proto.ErrCodeMoving || m["requestId"] != "q1" {
		t.Fatalf("a queued one's word %v", m)
	}
	if m := read(AnswerResult("a1", ErrMoving)); m["code"] != proto.ErrCodeMoving {
		t.Fatalf("an answer's word %v", m)
	}
}
