package api

import (
	"sync/atomic"
)

// termText is the index as a session's feeder of its terminal's history
// takes it (session.TermIndex, termfeed.go): the live source term:<id>.
// Its calls are made in the session's hold of its model's lock, and take
// the index's lock after it.
type termText struct {
	x *outputIndex
	// beforeFeed and beforeWhole, a test's seams, run as a feed or a whole
	// copy reaches the index, in the session's hold of its model's lock:
	// a gate there holds the session's model.
	beforeFeed, beforeWhole atomic.Pointer[func(name string)]
}

// Feed takes the rows the history let in (outputIndex.feed).
func (t *termText) Feed(name string, p []byte, keep int) {
	if h := t.beforeFeed.Load(); h != nil {
		(*h)(name)
	}
	t.x.feed(name, p, keep)
}

// Room is what a feed of name could take now (outputIndex.room).
func (t *termText) Room(name string) int { return t.x.room(name) }

// FeedWhole takes a copy of the history all or nothing
// (outputIndex.feedWhole).
func (t *termText) FeedWhole(name string, p []byte, keep int) bool {
	if h := t.beforeWhole.Load(); h != nil {
		(*h)(name)
	}
	return t.x.feedWhole(name, p, keep)
}
