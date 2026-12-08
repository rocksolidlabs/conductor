package proto

import (
	"encoding/json"
	"strings"
	"testing"
)

// A submit may ask for its entry (wantEntry); the owner's submit_entry
// names the request (by the rule request ids have: 1 to MaxAnswerReqID
// bytes of printable ASCII, no space) and an entry (seq above zero); the
// welcome's submitEntry is absent unless said.
func TestSubmitEntryShapeAndBounds(t *testing.T) {
	var m Submit
	if err := json.Unmarshal([]byte(`{"t":"submit","text":"x","reqId":"s1","wantEntry":true}`), &m); err != nil || !m.Valid() || !m.WantEntry {
		t.Fatalf("a submit asking for its entry %v %+v", err, m)
	}
	if b, _ := json.Marshal(Submit{T: CtlSubmit, Text: "x", ReqID: "s1", WantEntry: true}); string(b) != `{"t":"submit","text":"x","reqId":"s1","wantEntry":true}` {
		t.Fatalf("with wantEntry: %s", b)
	}
	if b, _ := json.Marshal(Submit{T: CtlSubmit, Text: "x", ReqID: "s1"}); string(b) != `{"t":"submit","text":"x","reqId":"s1"}` {
		t.Fatalf("without: %s", b)
	}
	if b, _ := json.Marshal(SubmitEntry{T: CtlSubmitEntry, ReqID: "s1", Seq: 7}); string(b) != `{"t":"submit_entry","reqId":"s1","seq":7}` {
		t.Fatalf("the word: %s", b)
	}
	good := []SubmitEntry{{T: CtlSubmitEntry, ReqID: "s", Seq: 1}, {T: CtlSubmitEntry, ReqID: strings.Repeat("r", MaxAnswerReqID), Seq: 1 << 40}}
	for _, w := range good {
		if !w.Valid() {
			t.Fatalf("refused %+v", w)
		}
	}
	bad := []SubmitEntry{
		{T: CtlSubmitEntry, ReqID: "", Seq: 1},
		{T: CtlSubmitEntry, ReqID: strings.Repeat("r", MaxAnswerReqID+1), Seq: 1},
		{T: CtlSubmitEntry, ReqID: "a b", Seq: 1},
		{T: CtlSubmitEntry, ReqID: "aé", Seq: 1},
		{T: CtlSubmitEntry, ReqID: "s1", Seq: 0},
		{T: CtlSubmitOK, ReqID: "s1", Seq: 1},
	}
	for _, w := range bad {
		if w.Valid() {
			t.Fatalf("taken %+v", w)
		}
	}
	if w, _ := json.Marshal(Welcome{T: CtlWelcome, SubmitAck: true, SubmitEntry: true}); !strings.Contains(string(w), `"submitAck":true,"submitEntry":true`) {
		t.Fatalf("a welcome with submitEntry: %s", w)
	}
	if w, _ := json.Marshal(Welcome{T: CtlWelcome, SubmitAck: true}); strings.Contains(string(w), "submitEntry") {
		t.Fatalf("a welcome without: %s", w)
	}
}
