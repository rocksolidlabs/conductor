package api

import (
	"encoding/json"

	"github.com/rocksolidlabs/conductor/internal/crew"
)

// maxRoomEvent bounds a room event's data: its numbers, the words of what is
// low, and crew's most crews and pieces of heavy work.
const maxRoomEvent = 16 << 10

// room tells the pages what this machine has left and what the crews take of it
// (crew.Engine.WatchRoom), and keeps it for the next page that opens. It is as
// droppable as an activity entry: another follows.
func (h *eventHub) room(r crew.Room) {
	b, err := json.Marshal(r)
	if err != nil || len(b) > maxRoomEvent {
		return
	}
	msg := []byte("event: room\ndata: " + string(b) + "\n\n")
	h.mu.Lock()
	defer h.mu.Unlock()
	h.lastRoom = msg
	for ch := range h.clients {
		if len(ch) < activityQueueLimit {
			ch <- msg
		}
	}
}

// roomNow is the last room event, nil before the first.
func (h *eventHub) roomNow() []byte {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.lastRoom
}
