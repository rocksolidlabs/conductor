package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rocksolidlabs/conductor/internal/crew"
	"github.com/rocksolidlabs/conductor/internal/sysres"
)

// What the machine has left reaches the pages as the server looks at it, and
// each page that opens right after its snapshot.
func TestThePagesAreToldWhatTheMachineHasLeft(t *testing.T) {
	e := newTestEnv(t, nil)
	first := e.sse(t)
	ctx, stop := context.WithCancel(t.Context())
	over := make(chan struct{})
	go func() { e.srv.RunMaintenance(ctx); close(over) }()
	isRoom := func(ev string) bool { return strings.HasPrefix(ev, "room ") }
	e.waitEvent(t, first, isRoom)
	stop()
	<-over

	second := e.sse(t)
	if ev := <-second; !strings.HasPrefix(ev, "snapshot ") {
		t.Fatalf("the stream begins with %q", ev)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(strings.TrimPrefix(<-second, "room ")), &got); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"diskFreeBytes", "diskTotalBytes", "memoryAvailableBytes", "memoryTotalBytes", "crews", "memoryBytes", "diskBytes", "leftBytes", "packagesBytes"} {
		if _, ok := got[name]; !ok {
			t.Errorf("the event has no %s: %v", name, got)
		}
	}
}

// A start by hand in a crew that waits is refused with what it waits for.
func TestAStartInACrewThatWaitsIsRefused(t *testing.T) {
	e := newTestEnv(t, nil)
	w := httptest.NewRecorder()
	e.srv.runError(w, "start", "a-1", fmt.Errorf("%w: 9 GB of disk free, less than 10 GB", crew.ErrNoRoom))
	want := `{"error":{"code":"no_room","message":"the crew waits for room on this machine: 9 GB of disk free, less than 10 GB"}}`
	if got := strings.TrimSpace(w.Body.String()); w.Code != http.StatusConflict || got != want {
		t.Errorf("%d %s", w.Code, got)
	}
}

// The event is as droppable as an activity entry, and bounded.
func TestEventHubRoom(t *testing.T) {
	h := newEventHub()
	ch := h.subscribe()
	if h.roomNow() != nil {
		t.Fatal("an event before the first look")
	}
	disk := uint64(9 << 30)
	room := crew.Room{Numbers: sysres.Numbers{DiskFreeBytes: &disk}, Low: "9 GB of disk free, less than 10 GB", Crews: []crew.CrewRoom{{Run: "a-1", MemoryBytes: 2}}, MemoryBytes: 2,
		Line: []crew.Turn{{Run: "a-1", Task: "build", Attempt: 2, What: "npm test", Since: time.Unix(0, 0).UTC()}}, Waiting: 1}
	h.room(room)
	want := `event: room` + "\n" + `data: {"diskFreeBytes":9663676416,"diskTotalBytes":null,"memoryAvailableBytes":null,"memoryTotalBytes":null,"low":"9 GB of disk free, less than 10 GB",` +
		`"crews":[{"run":"a-1","memoryBytes":2,"diskBytes":0}],"memoryBytes":2,"diskBytes":0,"leftBytes":0,"packagesBytes":0,"line":[{"run":"a-1","task":"build","attempt":2,"what":"npm test","since":"1970-01-01T00:00:00Z"}],"waiting":1}` + "\n\n"
	if got := string(<-ch); got != want || string(h.roomNow()) != want {
		t.Fatalf("got %q, kept %q, want %q", got, h.roomNow(), want)
	}
	for range 2 * eventQueue {
		h.room(room)
	}
	if _, in := h.clients[ch]; !in || len(ch) != activityQueueLimit {
		t.Errorf("a client that stopped reading: in %v, queue %d", in, len(ch))
	}

	// The largest there can be.
	all := ^uint64(0)
	largest := crew.Room{Numbers: sysres.Numbers{DiskFreeBytes: &all, DiskTotalBytes: &all, MemoryAvailableBytes: &all, MemoryTotalBytes: &all}, Low: strings.Repeat("x", 100), MemoryBytes: all, DiskBytes: all, LeftBytes: all, PackagesBytes: all}
	for range 20 {
		largest.Crews = append(largest.Crews, crew.CrewRoom{Run: strings.Repeat("r", 49), MemoryBytes: all, DiskBytes: all})
	}
	for range 12 {
		largest.Line = append(largest.Line, crew.Turn{Run: strings.Repeat("r", 49), Task: strings.Repeat("t", 64), Attempt: 99, What: strings.Repeat("<", 80), Since: time.Now(), Waits: true})
	}
	h.room(largest)
	if !strings.Contains(string(h.roomNow()), strings.Repeat("r", 49)) {
		t.Errorf("an event over %d bytes", maxRoomEvent)
	}
}
