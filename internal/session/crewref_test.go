package session

import (
	"encoding/json"
	"strings"
	"testing"
)

// A member's crew reference names its run's way on the wire only for a
// run whose members run as chats ("way":"chat"); a Terminal run's names
// none, so its listing is the one it was before members could run as
// chats.
func TestACrewReferenceNamesItsRunsWayOnlyForChat(t *testing.T) {
	ref := CrewRef{RunID: "api-sweep-0000beef", CrewID: "api-sweep", Member: "lead", Task: "build", Attempt: 1}
	b, err := json.Marshal(Info{ID: "s1", Crew: &ref})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"crew":{"runId":"api-sweep-0000beef","crewId":"api-sweep","member":"lead","task":"build","attempt":1}`) {
		t.Fatalf("a Terminal run's reference: %s", b)
	}
	ref.Way = "chat"
	b, err = json.Marshal(Info{ID: "s1", Crew: &ref})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"crew":{"runId":"api-sweep-0000beef","crewId":"api-sweep","member":"lead","task":"build","attempt":1,"way":"chat"}`) {
		t.Fatalf("a Chat run's reference: %s", b)
	}
}
