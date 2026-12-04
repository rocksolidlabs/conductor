package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/rocksolidlabs/conductor/ext"
	"github.com/rocksolidlabs/conductor/ext/local"
	"github.com/rocksolidlabs/conductor/internal/agents"
)

// Extensions: the providers the composition root read from the registry
// (package ext), each wrapped in the guard. The server holds a provider in
// every slot, the free default (ext/local) where nothing is registered, and
// calls none of them past the guard: a direct call goes through extCall,
// which bounds it by its wait, recovers its panic, checks its answer and
// answers the free default's instead on any failure; a call fed from a
// queue (Notify, NoteTouch) goes through an extQueue, which never makes its
// producer wait. The guard keeps nothing about a failure but the
// once-a-minute log, so a provider whose service comes back is used again
// at its next call, with no restart (article 8 of the Program).

// Option configures a server New makes.
type Option func(*options)

// options is what the options of New set.
type options struct {
	providers ext.Providers
	// native stands in for the native Runtime (local.Native) in the tests;
	// nil outside them.
	native ext.Runtime
	// notices is the third-party notices text the server serves
	// (WithNotices); the embedded one unless a main handed in its own.
	notices string
	// previewBridge is the built preview bridge (WithPreviewBridge).
	previewBridge []byte
	// usageReaders stand for the adapters' usage readers in the tests
	// (capacity.go); nil outside them.
	usageReaders map[string]*agents.UsageReader
	// settleTick stands for the settle loops' tick in the tests, the
	// decisions' and Dispatch's (sync_decision.go, output_guard.go); 0
	// outside them.
	settleTick time.Duration
	// settlePass stands for the settle loop's pass, and settleWaits is
	// told each time the loop goes back to its wait, in the tests
	// (sync_decision.go); nil outside them.
	settlePass  func(context.Context) (int, bool)
	settleWaits func()
	// settleBetween is called by a settle, with the text it judged,
	// between its judgement of a row and its read of the prunes, in the
	// tests (output_guard.go, sync_decision.go); nil outside them.
	settleBetween func(text string)
	// foundCheck is told each folder a listing of the accounts looks at as
	// its look starts, on the look's goroutine, and foundJoin as a listing
	// joins a look under way (accounts.go, lookAt); foundWait stands for
	// the listing's bound (foundCheckWait). In the tests; nil and 0
	// outside them.
	foundCheck func(dir string)
	foundJoin  func(dir string)
	foundWait  time.Duration
}

// WithExtensions gives the server the providers p, as the composition root
// read them and local.Fill filled them: it asks nothing about them. Without
// it, the server holds local.Fill(ext.Providers{}), the free build.
func WithExtensions(p ext.Providers) Option {
	return func(o *options) { o.providers = p }
}

// extInFlight bounds the direct calls of one provider and kind that run at
// once: past it, the free default is answered at once. A slot is taken
// before the call goes into the provider and given back only once the
// call has returned, never at a deadline the provider may ignore: a
// deadline lets the caller stop waiting and move on, while the call keeps
// its slot. So a provider that never returns loses slots one by one, up to
// this bound, and then is called no more until one of its calls returns:
// the cost accepted, for the bound is what keeps a hung provider from
// growing goroutines without limit. The decision router's calls (Route and
// Resolved, the sessions' and the durable decisions' alike) all take their
// slots here (extTake, extAwait).
const extInFlight = 16

// extLogEvery is how often a provider's failures of one kind are logged.
const extLogEvery = time.Minute

// extErrText bounds what a failure's log quotes of a provider's error.
const extErrText = 200

// extSlots is what the server holds of the providers, each behind the guard.
type extSlots struct {
	identity ext.IdentityProvider
	router   ext.DecisionRouter
	context  []*guardContext
	sinks    []ext.NotificationSink
	sync     ext.ContinuityStore
	media    ext.MediaRoomProvider
	// relayUsage is the host connections' usage reports to the identity
	// provider (relayusage.go): nil unless the server is a switchyard and
	// its registered identity provider is an ext.UsageObserver.
	relayUsage *relayUsageDesk
	// all is every registered provider (ext.Providers.All), unwrapped: what
	// the providers' Start (StartExtensions, through extStarters) and GET
	// /api/capabilities (capabilities.go) read. No call is made through it.
	all []ext.Entry
}

// extGuard is what the guard keeps per provider and kind: the slots of its
// calls in flight, and when its failures were last logged and how many
// there were since. Nothing else about a failure is kept.
type extGuard struct {
	slots chan struct{}

	mu    sync.Mutex
	last  time.Time // when a failure was last logged; zero for never
	since int       // failures not yet logged
}

// installExtensions wraps every provider of p in the guard and holds it,
// defaults included, so no call site tells a default from a provider. It
// calls no provider: each name is the one the registry checked when the
// provider registered (extNames). No queue drains yet: a queue-fed
// provider's queues begin when New can no longer fail (beginFreeQueues)
// when it is no ext.Starter, and once its Start has succeeded
// (beginQueues) when it is one.
func (s *Server) installExtensions(p ext.Providers) {
	s.extCtx, s.extStop = context.WithCancel(context.Background())
	s.extQueues = map[string][]func(){}
	s.extStarts = extStarters(p)
	name := extNames(p)
	idName, routerName := name(ext.KindIdentity, 0, p.Identity), name(ext.KindDecisions, 0, p.Router)
	syncName, mediaName := name(ext.KindSync, 0, p.Continuity), name(ext.KindMedia, 0, p.Media)
	s.exts = extSlots{
		identity: guardIdentity{s: s, name: idName, p: p.Identity, ready: s.readyOf(idName, p.Identity)},
		router:   guardRouter{s: s, name: routerName, p: p.Router, ready: s.readyOf(routerName, p.Router)},
		sync:     guardSync{s: s, name: syncName, p: p.Continuity, ready: s.readyOf(syncName, p.Continuity)},
		media:    guardMedia{s: s, name: mediaName, p: p.Media, ready: s.readyOf(mediaName, p.Media)},
		all:      append([]ext.Entry(nil), p.All...),
	}
	// Asserted on the provider as it was registered, never on a free
	// default (which is none), and only on a switchyard: anywhere else no
	// report is made, no queue made and no goroutine started.
	if obs, ok := p.Identity.(ext.UsageObserver); ok && s.cfg.Switchyard.Enabled && s.identityName() != "" {
		s.exts.relayUsage = s.newRelayUsageDesk(idName, obs)
	}
	for i, c := range p.Context {
		n := name(ext.KindContext, i, c)
		g := &guardContext{s: s, name: n, p: c, ready: s.readyOf(n, c)}
		g.touches = newExtQueue(s, ext.KindContext, g.name, ext.TouchQueue, func(ctx context.Context, t touch) error { return deliverTouch(ctx, c, t) })
		s.holdQueue(c, g.name, g.touches.begin)
		// Asserted on the provider as it was registered: a commit note is
		// queued for one that takes them, and for no other.
		if cn, ok := c.(ext.CommitNoter); ok {
			g.commits = newExtQueue(s, ext.KindContext, g.name, ext.CommitQueue, func(ctx context.Context, n ext.CommitNote) error {
				cn.NoteCommit(ctx, n)
				return nil
			})
			s.holdQueue(c, g.name, g.commits.begin)
		}
		s.exts.context = append(s.exts.context, g)
	}
	for i, n := range p.Notifications {
		g := &guardSink{s: s, name: name(ext.KindNotifications, i, n), p: n}
		g.queue = newExtQueue(s, ext.KindNotifications, g.name, ext.SinkQueue, g.deliver)
		g.queue.direct = true // deliver reads Events, then calls extDeliver itself
		s.holdQueue(n, g.name, g.queue.begin)
		s.exts.sinks = append(s.exts.sinks, g)
	}
}

// holdQueue keeps a queue of the provider v named name for
// beginFreeQueues when v is no ext.Starter, and for beginQueues otherwise.
func (s *Server) holdQueue(v any, name string, begin func()) {
	s.extMu.Lock()
	defer s.extMu.Unlock()
	if _, ok := v.(ext.Starter); !ok {
		s.extFree = append(s.extFree, begin)
		return
	}
	s.extQueues[name] = append(s.extQueues[name], begin)
}

// beginFreeQueues begins the drains of the queues of every provider that
// is no ext.Starter. New calls it last, once nothing can fail, so a New
// that fails leaves no drain running and nothing to stop.
func (s *Server) beginFreeQueues() {
	s.extMu.Lock()
	begins := s.extFree
	s.extFree = nil
	s.extMu.Unlock()
	for _, b := range begins {
		b()
	}
}

// beginQueues begins the drains of the queues the provider name holds,
// once its Start has succeeded (superviseStart). It is safe to call more
// than once.
func (s *Server) beginQueues(name string) {
	s.extMu.Lock()
	begins := s.extQueues[name]
	delete(s.extQueues, name)
	s.extMu.Unlock()
	for _, b := range begins {
		b()
	}
}

// stopExtensions ends the queues' drains and every delivery in flight:
// Shutdown and WaitBackground call it before they wait for the server's
// goroutines (track). What is still queued is not delivered.
func (s *Server) stopExtensions() {
	if s.extStop != nil {
		s.extStop()
	}
}

// extNames answers the name of the i-th provider of kind in p, v: the one
// p.All gives it, which the registry checked when v registered, so no
// registered provider is asked again (a Name that blocks would hold New).
// A provider All does not name is a free default (local.Fill puts only
// those in a slot, and every list entry is registered), whose name is a
// constant, read through providerName.
func extNames(p ext.Providers) func(kind string, i int, v ext.Provider) string {
	byKind := map[string][]string{}
	for _, e := range p.All {
		byKind[e.Kind] = append(byKind[e.Kind], e.Name)
	}
	return func(kind string, i int, v ext.Provider) string {
		if names := byKind[kind]; i < len(names) {
			return names[i]
		}
		return providerName(v)
	}
}

// providerName is p's name, read without trusting p: a name that panics or
// that ext.ValidName refuses is "invalid". Only a slot All does not name
// is read this way (extNames).
func providerName(p ext.Provider) (name string) {
	defer func() {
		if recover() != nil {
			name = "invalid"
		}
	}()
	if n := p.Name(); ext.ValidName(n) {
		return n
	}
	return "invalid"
}

// extText is v, a provider's error or panic value, as the guard's log
// quotes it, at most extErrText bytes. Its Error or String method is the
// provider's code, so it is read only inside the guard (on the goroutine
// of the call or delivery it came from), and a panic in it is recovered:
// the text then says only that.
func extText(v any) (text string) {
	defer func() {
		if recover() != nil {
			text = "(its text panicked)"
		}
	}()
	switch v := v.(type) {
	case string:
		text = v
	case error:
		text = v.Error()
	case fmt.Stringer:
		text = v.String()
	default:
		text = fmt.Sprintf("%v", v)
	}
	if len(text) > extErrText {
		text = text[:extErrText] + "…"
	}
	return text
}

// guard is the guard's state for the provider name of kind.
func (s *Server) guard(kind, name string) *extGuard {
	s.extMu.Lock()
	defer s.extMu.Unlock()
	if s.extGuards == nil {
		s.extGuards = map[string]*extGuard{}
	}
	key := kind + "/" + name
	g := s.extGuards[key]
	if g == nil {
		g = &extGuard{slots: make(chan struct{}, extInFlight)}
		s.extGuards[key] = g
	}
	return g
}

// extFailed notes a failed call of the provider name of kind, and logs it
// at warn when its last log is a minute old or more, with how many failed
// since, and detail (extText's, or the guard's own words; "" for none),
// except for an identity provider's, whose failure is logged by its kind
// and count alone.
// It calls nothing of the provider's. The free default has been answered.
func (s *Server) extFailed(kind, name, why, detail string) {
	g := s.guard(kind, name)
	now := time.Now()
	if s.extClock != nil {
		now = s.extClock()
	}
	g.mu.Lock()
	g.since++
	if !g.last.IsZero() && now.Sub(g.last) < extLogEvery {
		g.mu.Unlock()
		return
	}
	failures := g.since
	g.since, g.last = 0, now
	g.mu.Unlock()
	attrs := []any{"kind", kind, "provider", name, "failure", why, "failures", failures}
	// An identity provider's words are never quoted: its error, its panic
	// and its refused principal may carry the token it was given, and so
	// may any failure of the value registered under its name, in every
	// slot it holds (its Start among them), which was handed the host
	// token.
	quiet := kind == ext.KindIdentity || kind == kindIdentityRecheck || kind == kindIdentityRenew ||
		(name != "" && name == s.identityName())
	if detail != "" && !quiet {
		attrs = append(attrs, "err", detail)
	}
	s.log.Warn("extension call failed: its free default answered", attrs...)
}

// quietErr is err as it leaves the guard of the provider name of kind: as
// it is, unless name is the value registered in the identity slot, which
// was handed the host token: then the guard's own words, its kind and
// name, io.EOF and the context's ends kept as they are (the standard
// library's, which carry nothing of the provider's). No method of err is
// called. Every guard method that answers a provider's error, or a result
// that carries a status text (quietWords: an error's words, a signal's),
// passes it through here. What is replaced is the errors and the status
// texts; what a command the provider runs prints (a result's Head and
// Tail, a terminal's bytes, a command's Log) is that command's output and
// is passed on as it is.
func (s *Server) quietErr(kind, name string, err error) error {
	if err == nil || err == io.EOF || err == context.Canceled || err == context.DeadlineExceeded || name == "" || name != s.identityName() {
		return err
	}
	return errors.New(quietText(kind, name))
}

// quietWords is quietErr for a status text inside a result (a command's
// Err, LogErr and Signal, a terminal's exit's Err and Signal): "" stays "".
func (s *Server) quietWords(kind, name, words string) string {
	if words == "" || name == "" || name != s.identityName() {
		return words
	}
	return quietText(kind, name)
}

func quietText(kind, name string) string {
	return fmt.Sprintf("the %s provider %s failed", kind, name)
}

// extCall runs fn, a call of the provider name of kind, within wait and
// answers its result, or fallback when fn errs, panics, returns what valid
// refuses (a nil valid takes everything), or has not returned and been
// checked by then. The call's context is ctx's, ending after wait and once
// extCall returns, so a late fn's goroutine finishes on its own and its
// answer is not used. valid runs on that goroutine too, inside the wait
// and the slot, since what it reads is the provider's (a name of any
// length): a check still running when the wait ends is late, and holds its
// slot until it returns. valid must read only what fn answered and what
// the guard owns, never the caller's, which may change once extCall has
// returned. At most extInFlight calls of one provider and kind run at
// once: past it, fallback at once. A failure is logged at warn once a
// minute per provider and kind (extFailed); one that ends because ctx did,
// the caller gone, is not the provider's and is not logged.
//
// The plan's extCall takes no ctx; this one takes the caller's, so a
// request that ends ends its provider call too.
func extCall[T any](ctx context.Context, s *Server, kind, name string, wait time.Duration, fallback T, valid func(T) error, fn func(context.Context) (T, error)) T {
	v, _ := extCallSent(ctx, s, kind, name, wait, fallback, valid, fn)
	return v
}

// extCallSent is extCall, and reports whether fn was called: false when
// every slot was busy and the fallback was answered without it.
func extCallSent[T any](ctx context.Context, s *Server, kind, name string, wait time.Duration, fallback T, valid func(T) error, fn func(context.Context) (T, error)) (T, bool) {
	v, sent, _ := extCallTold(ctx, s, kind, name, wait, fallback, valid, fn)
	return v, sent
}

// extCallTold is extCallSent, and reports too whether fn answered in time
// with a value valid took (ok): false when it failed, panicked, was late
// or answered a value valid refused, the fallback answered.
func extCallTold[T any](ctx context.Context, s *Server, kind, name string, wait time.Duration, fallback T, valid func(T) error, fn func(context.Context) (T, error)) (T, bool, bool) {
	slot, ok := s.extTake(kind, name)
	if !ok {
		return fallback, false, false
	}
	v, ok := extCallIn(ctx, s, slot, kind, name, wait, fallback, valid, fn)
	return v, true, ok
}

// extSlot is one of the call slots of a provider and kind (extInFlight),
// taken before a call goes into the provider: whoever holds it gives it
// back (free) once that call has returned, and only then.
type extSlot struct{ g *extGuard }

// free gives the slot back.
func (sl extSlot) free() { <-sl.g.slots }

// extTake takes one of the call slots of the provider name of kind, or
// answers false at once, the failure logged (busy), when all are taken.
func (s *Server) extTake(kind, name string) (extSlot, bool) {
	g := s.guard(kind, name)
	select {
	case g.slots <- struct{}{}:
		return extSlot{g}, true
	default:
		s.extFailed(kind, name, "busy", fmt.Sprintf("%d calls in flight", extInFlight))
		return extSlot{}, false
	}
}

// extAwait takes one of the call slots of the provider name of kind,
// waiting on the calling goroutine until one is given back, or answers
// false once ctx ends first.
func (s *Server) extAwait(ctx context.Context, kind, name string) (extSlot, bool) {
	g := s.guard(kind, name)
	select {
	case g.slots <- struct{}{}:
		return extSlot{g}, true
	default:
	}
	if f := s.extSlotWait.Load(); f != nil {
		(*f)(kind, name)
	}
	select {
	case g.slots <- struct{}{}:
		return extSlot{g}, true
	case <-ctx.Done():
		return extSlot{}, false
	}
}

// extCallIn is extCallTold's call, made in slot, which its goroutine gives
// back once fn (and valid) has returned: it answers fn's value and whether
// it answered in time with a value valid took (ok).
func extCallIn[T any](ctx context.Context, s *Server, slot extSlot, kind, name string, wait time.Duration, fallback T, valid func(T) error, fn func(context.Context) (T, error)) (T, bool) {
	if f := extWaiting.Load(); f != nil {
		wait = *f
	}
	cctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	// failed is a failure's text, read on the call's goroutine (extText):
	// the caller never runs a method of the provider's. invalid is valid's
	// refusal, bounded the same way.
	type result struct {
		v        T
		failed   string
		invalid  string
		err      bool
		panicked bool
		late     bool
	}
	done := make(chan result, 1)
	go func() {
		var r result
		defer func() {
			if p := recover(); p != nil {
				r = result{err: true, panicked: true, failed: "panic: " + extText(p)}
			}
			// The slot is free before the answer is sent: a caller that has
			// its answer may call again at once and find it.
			slot.free()
			done <- r
		}()
		if f := extCalling.Load(); f != nil {
			(*f)(kind, name)
		}
		v, err := fn(cctx)
		r.v = v
		if err != nil {
			r.err, r.failed = true, extText(err)
		} else if valid != nil {
			// valid is the guard's own (ext's checks), over the guard's copy
			// of the answer (the guarded providers copy what they are
			// given), never the provider's; it runs here, bounded by the
			// wait and holding the slot, because its cost is the answer's.
			if verr := valid(v); verr != nil {
				r.invalid = extText(verr)
			}
		}
		// An answer given or checked once its context ended is late,
		// however soon after: the caller may already have the fallback.
		r.late = cctx.Err() != nil
	}()
	var r result
	select {
	case r = <-done:
	case <-cctx.Done():
		r.late = true
	}
	switch {
	case r.late:
		if ctx.Err() == nil {
			s.extFailed(kind, name, "late", fmt.Sprintf("no answer within %s", wait))
		}
		return fallback, false
	case r.err:
		why := "error"
		if r.panicked {
			why = "panic"
		}
		s.extFailed(kind, name, why, r.failed)
		return fallback, false
	case r.invalid != "":
		s.extFailed(kind, name, "invalid", r.invalid)
		return fallback, false
	}
	return r.v, true
}

// extCalling, when a test sets it, is told the kind and provider name of
// every direct call as its goroutine begins, before fn runs, and may hold
// it there; nil outside tests.
var extCalling atomic.Pointer[func(kind, name string)]

// extWaiting, when a test sets it, is every direct call's wait in place of
// its kind's (ext.ICEWait and the rest), so a test of what ends a call
// before its wait does not race the product's bound; nil outside tests.
var extWaiting atomic.Pointer[time.Duration]

// extDeliver runs fn, a delivery to the provider name of kind, on the
// calling goroutine (a queue's drain, or a list that drops nothing) with a
// context that ends after ext.DeliveryWait or with ctx, and answers its
// error: fn's own as its text (extText, read here, a panic in it
// recovered), a panic recovered, or the context's end. A failure is
// logged as extCall logs one. A provider that ignores its context, or
// whose error's text blocks, holds only the goroutine that delivers to it.
func extDeliver(ctx context.Context, s *Server, kind, name string, fn func(context.Context) error) (err error) {
	if f := extDeliverStarts.Load(); f != nil {
		(*f)(kind, name)
	}
	cctx, cancel := context.WithTimeout(ctx, ext.DeliveryWait)
	defer cancel()
	defer func() {
		if p := recover(); p != nil {
			err = errors.New("panic: " + extText(p))
		}
		if err == nil && cctx.Err() != nil {
			err = cctx.Err()
		}
		if err != nil && ctx.Err() == nil {
			s.extFailed(kind, name, "delivery", err.Error())
		}
		err = s.quietErr(kind, name, err)
	}()
	// An error once the context ended is the context's end (the deferred
	// check answers it), whatever the provider made of it.
	if err := fn(cctx); err != nil && cctx.Err() == nil {
		return errors.New(extText(err))
	}
	return nil
}

// extDeliverStarts, when a test sets it, is told the kind and provider
// name of every extDeliver as it begins, before its context (and so its
// ext.DeliveryWait) starts; nil outside tests.
var extDeliverStarts atomic.Pointer[func(kind, name string)]

// extQueue holds what is to be delivered to one provider of one kind, in
// order: a ring filled without waiting, whose oldest entry is dropped when
// it is full (the first drop and every hundredth logged, as a webhook's
// queue does), drained by one goroutine of its own once begun, each
// delivery through extDeliver. A webhook's queue is one too (webhooks.go):
// direct, it delivers without extDeliver, a webhook bounding and logging
// its own deliveries, and onDrop logs its drops as a webhook's. A
// notification sink's is direct as well: its delivery reads the sink's
// Events first and only then calls extDeliver (guardSink.deliver).
type extQueue[T any] struct {
	s       *Server
	kind    string
	name    string
	deliver func(context.Context, T) error
	direct  bool                 // deliver is called as it is, with the drain's context
	onDrop  func(dropped uint64) // logs a drop; nil for the extension line

	mu      sync.Mutex
	ring    []T // n entries from head
	head, n int
	dropped uint64
	begun   bool
	wake    chan struct{} // something was queued
}

// newExtQueue is a queue of size entries delivered by deliver; it drains
// once begun.
func newExtQueue[T any](s *Server, kind, name string, size int, deliver func(context.Context, T) error) *extQueue[T] {
	return &extQueue[T]{s: s, kind: kind, name: name, deliver: deliver, ring: make([]T, size), wake: make(chan struct{}, 1)}
}

// push queues v, dropping the oldest entry when the ring is full. It never
// waits on the provider.
func (q *extQueue[T]) push(v T) {
	var zero T
	q.mu.Lock()
	dropped := uint64(0)
	if q.n == len(q.ring) {
		q.ring[q.head] = zero
		q.head = (q.head + 1) % len(q.ring)
		q.n--
		q.dropped++
		dropped = q.dropped
	}
	q.ring[(q.head+q.n)%len(q.ring)] = v
	q.n++
	q.mu.Unlock()
	select {
	case q.wake <- struct{}{}:
	default:
	}
	if dropped > 0 && (dropped == 1 || dropped%100 == 0) {
		if q.onDrop != nil {
			q.onDrop(dropped)
			return
		}
		q.s.log.Warn("extension queue full: dropped the oldest entry", "kind", q.kind, "provider", q.name, "dropped", dropped)
	}
}

// pop takes the oldest entry.
func (q *extQueue[T]) pop() (T, bool) {
	var zero T
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.n == 0 {
		return zero, false
	}
	v := q.ring[q.head]
	q.ring[q.head] = zero
	q.head = (q.head + 1) % len(q.ring)
	q.n--
	return v, true
}

// stats reports how many entries wait and how many were dropped so far.
func (q *extQueue[T]) stats() (queued int, dropped uint64) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.n, q.dropped
}

// begin starts the queue's drain, once, on a goroutine of the server's own
// (track) that ends when the server's extensions stop.
func (q *extQueue[T]) begin() {
	q.mu.Lock()
	if q.begun {
		q.mu.Unlock()
		return
	}
	q.begun = true
	q.mu.Unlock()
	if f := extBegan.Load(); f != nil {
		(*f)(q.name)
	}
	ctx := q.s.extCtx
	q.s.track(func() { q.run(ctx) })
}

// extBegan, when a test sets it, is told the provider name of every queue
// whose drain begins; nil outside tests.
var extBegan atomic.Pointer[func(name string)]

// extDelivering, when a test sets it, is told the drain's context and the
// kind and provider name of every queued delivery (a webhook's kind is
// "webhook", its name its host) as it begins, and may hold it there; nil
// outside tests.
var extDelivering atomic.Pointer[func(ctx context.Context, kind, name string)]

// run delivers what is queued, in order, until ctx ends.
func (q *extQueue[T]) run(ctx context.Context) {
	for {
		if ctx.Err() != nil {
			return
		}
		v, ok := q.pop()
		if !ok {
			select {
			case <-ctx.Done():
				return
			case <-q.wake:
			}
			continue
		}
		if f := extDelivering.Load(); f != nil {
			(*f)(ctx, q.kind, q.name)
		}
		if q.direct {
			_ = q.deliver(ctx, v)
			continue
		}
		_ = extDeliver(ctx, q.s, q.kind, q.name, func(ctx context.Context) error { return q.deliver(ctx, v) })
	}
}

// errNoGrant is an identity provider's principal that may do nothing here.
var errNoGrant = errors.New("principal: no grant")

// errNotStarted is a delivery to a provider whose Start has not yet
// succeeded: not made, to be made again.
var errNotStarted = errors.New("extension: not started yet")

// guardIdentity is an identity provider behind the guard.
type guardIdentity struct {
	s     *Server
	name  string
	p     ext.IdentityProvider
	ready *atomic.Bool // nil, or the provider's Start (exthost.go)
}

func (g guardIdentity) Name() string { return g.name }

// Authenticate answers the provider's principal for token, or ok false (as
// the free default answers) when it did not judge token (judge) or answered
// a principal that holds no grant. It never answers an error.
func (g guardIdentity) Authenticate(ctx context.Context, token string) (ext.Principal, bool, error) {
	p, ok, _ := g.judge(ctx, token)
	return p, ok, nil
}

// judge is a new request's ask about token, in the requests' slots: ok
// with the provider's principal when it admits token with a grant, and
// known, whether it judged token at all, as recheck's known says (reask):
// not until its Start has succeeded, not with every slot taken, and not
// for an answer that is late, fails, panics or is a principal
// Principal.Valid refuses. A principal with no grant is a judgement (ok
// false, known), logged as an answer the guard refuses is.
func (g guardIdentity) judge(ctx context.Context, token string) (p ext.Principal, ok, known bool) {
	p, ok, known, _ = g.reask(ctx, ext.KindIdentity, token)
	if ok && len(p.Grants) == 0 {
		g.s.extFailed(ext.KindIdentity, g.name, "invalid", errNoGrant.Error())
		return ext.Principal{}, false, true
	}
	return p, ok, known
}

// kindIdentityRecheck is the guard's kind of an identity provider's
// re-asks (recheck): its calls have slots of their own, so the watches of
// many connections never take the slots a request's authentication needs,
// and its failures are logged as an identity provider's are, never with
// its words.
const kindIdentityRecheck = ext.KindIdentity + "-recheck"

// recheck asks the provider again about token, which it admitted when a
// long-lived connection was opened with it (principalWatch). known is
// whether the provider answered: in time, with no error or panic, and,
// when ok, a principal Principal.Valid takes. A principal without a grant
// is an answer (it may do nothing here), not a failure. Until its Start
// has succeeded, nothing is known and nothing asked.
func (g guardIdentity) recheck(ctx context.Context, token string) (p ext.Principal, ok, known bool) {
	p, ok, known, _ = g.reask(ctx, kindIdentityRecheck, token)
	return p, ok, known
}

// kindIdentityRenew is the guard's kind of a host connection's renewal
// (host_token): slots of its own, so renewals never take a recheck's or a
// request's, and its failures are logged without the provider's words.
const kindIdentityRenew = ext.KindIdentity + "-renew"

// renew asks the provider about token, the credential a host connection
// presents in place of the one it was admitted with, as recheck asks;
// busy says it was not asked, every renewal slot taken.
func (g guardIdentity) renew(ctx context.Context, token string) (p ext.Principal, ok, known, busy bool) {
	return g.reask(ctx, kindIdentityRenew, token)
}

// detail is who the server is signed in as (ext.IdentityDetail), asked
// only once the provider has started and only of one that says it: one
// line of 1 to ext.MaxIdentityDetail characters with no control
// character, or false. A detail is also dropped when it holds, as
// written, one of the credentials providerCredentials lists as the
// detail is asked for (the uplink's last eight distinct ones among them);
// that literal match against that list is all this filter does.
func (g guardIdentity) detail(ctx context.Context) (string, bool) {
	d, isDetail := g.p.(ext.IdentityDetail)
	if !isDetail || !live(g.ready) {
		return "", false
	}
	own := g.s.providerCredentials()
	v := extCall(ctx, g.s, ext.KindIdentity, g.name, ext.IdentityWait, "", func(v string) error {
		if v == "" {
			return nil
		}
		if n := utf8.RuneCountInString(v); !utf8.ValidString(v) || n > ext.MaxIdentityDetail || strings.ContainsFunc(v, unicode.IsControl) {
			return errors.New("detail: not one line of at most 80 characters")
		}
		if holdsCredential(own, v) {
			return errors.New("detail: it holds a token")
		}
		return nil
	}, func(context.Context) (string, error) { return d.Detail(), nil })
	return v, v != ""
}

// holdsCredential is the filter of the detail and of the sign-in's status:
// whether one of vs holds, as written, one of the credentials own lists
// (providerCredentials). A literal match, and nothing more: a caller
// passes each form of a value it compares (the sign-in's URL also
// percent-decoded once).
func holdsCredential(own []string, vs ...string) bool {
	for _, tok := range own {
		for _, v := range vs {
			if tok != "" && strings.Contains(v, tok) {
				return true
			}
		}
	}
	return false
}

// reask is judge's, recheck's and renew's ask, in kind's slots: known is
// the one definition of a token the provider judged; busy says it was not
// made, every slot of kind taken.
func (g guardIdentity) reask(ctx context.Context, kind, token string) (p ext.Principal, ok, known, busy bool) {
	if !live(g.ready) {
		return ext.Principal{}, false, false, false
	}
	type answer struct {
		p         ext.Principal
		ok, known bool
	}
	a, sent := extCallSent(ctx, g.s, kind, g.name, ext.IdentityWait, answer{}, func(a answer) error {
		if !a.ok {
			return nil
		}
		return a.p.Valid()
	}, func(ctx context.Context) (answer, error) {
		p, ok, err := g.p.Authenticate(ctx, token)
		return answer{copyPrincipal(p), ok, true}, err
	})
	if !a.known || !a.ok {
		return ext.Principal{}, false, a.known, !sent
	}
	return a.p, true, true, false
}

// guardRouter is a decision router behind the guard.
type guardRouter struct {
	s     *Server
	name  string
	p     ext.DecisionRouter
	ready *atomic.Bool
}

func (g guardRouter) Name() string { return g.name }

// Route answers the provider's route for d, or the empty route (the free
// default's) when it fails, is late or answers a route Route.Valid refuses
// for d. It never answers an error. The provider is given a copy of d and
// the route is checked against another, the guard's own: a provider that
// changes the options it was given changes neither the caller's question
// nor what its answer is checked against.
func (g guardRouter) Route(ctx context.Context, d ext.Decision) (ext.Route, error) {
	rt, _ := g.route(ctx, d)
	return rt, nil
}

// route is Route, and reports whether the provider was given d: not when
// its Start has not succeeded or every call slot of its is busy, so that
// the decision router tells Resolved only of what Route received.
func (g guardRouter) route(ctx context.Context, d ext.Decision) (ext.Route, bool) {
	rt, sent, _ := g.routeTold(ctx, d)
	return rt, sent
}

// routeTold is route, and reports too whether the provider answered in
// time with a route Route.Valid takes (ok).
func (g guardRouter) routeTold(ctx context.Context, d ext.Decision) (ext.Route, bool, bool) {
	slot, ok := g.take()
	if !ok {
		return ext.Route{}, false, false
	}
	rt, ok := g.routeIn(ctx, slot, d)
	return rt, true, ok
}

// take takes one of the provider's call slots, or answers false at once
// when its Start has not succeeded or all are taken: nothing then goes
// into the provider and no goroutine is begun for it.
func (g guardRouter) take() (extSlot, bool) {
	if !live(g.ready) {
		return extSlot{}, false
	}
	return g.s.extTake(ext.KindDecisions, g.name)
}

// routeIn is routeTold's call, made in slot (take): the caller waits for
// it until ext.RouteWait or ctx ends, and the call keeps the slot until it
// returns.
func (g guardRouter) routeIn(ctx context.Context, slot extSlot, d ext.Decision) (ext.Route, bool) {
	own := copyDecision(d)
	return extCallIn(ctx, g.s, slot, ext.KindDecisions, g.name, ext.RouteWait, ext.Route{}, func(r ext.Route) error {
		if err := g.policyShape(r.Policy); err != nil {
			return err
		}
		return r.Valid(own)
	}, func(ctx context.Context) (ext.Route, error) {
		r, err := g.p.Route(ctx, copyDecision(own))
		return copyRoute(r), err
	})
}

// Resolved tells the provider of r on the calling goroutine, the sessions'
// resolutions' (which drop nothing and drain through it in order: C5), in
// one of the provider's call slots, as Route takes one: it waits for a slot
// given back when all are taken, until ctx ends (nothing is told then).
// A router not yet started routed nothing, so it is told nothing.
func (g guardRouter) Resolved(ctx context.Context, r ext.Resolution) {
	if !live(g.ready) {
		return
	}
	slot, ok := g.s.extAwait(ctx, ext.KindDecisions, g.name)
	if !ok {
		return
	}
	g.resolveIn(ctx, slot, r)
}

// resolveIn tells the provider of r on the calling goroutine, in slot,
// within ext.DeliveryWait, its panic recovered, and gives the slot back
// once the provider has returned (a decision's end, best-effort, is told
// so on a goroutine of its own, its slot taken first: take).
func (g guardRouter) resolveIn(ctx context.Context, slot extSlot, r ext.Resolution) {
	// extDeliver recovers a panic, so this runs once the provider has
	// returned, however; one that never returns keeps its slot.
	defer slot.free()
	_ = extDeliver(ctx, g.s, ext.KindDecisions, g.name, func(ctx context.Context) error {
		g.p.Resolved(ctx, r)
		return nil
	})
}

// guardContext is a context provider behind the guard.
type guardContext struct {
	s       *Server
	name    string
	p       ext.ContextProvider
	ready   *atomic.Bool
	touches *extQueue[touch] // extcontext.go
	// commits are the commit notes queued for the provider, nil when it is
	// no ext.CommitNoter (extcontext.go).
	commits *extQueue[ext.CommitNote]
}

func (g *guardContext) Name() string { return g.name }

// NoteTouch queues f for the provider, never waiting.
func (g *guardContext) NoteTouch(_ context.Context, f ext.TouchedFile) { g.touches.push(touch{f: f}) }

// Context answers the provider's blocks for q, the first
// ext.MaxContextBlocks of them when it answers more (the rest are never
// read), or none (the free default's) when it fails, is late or answers a
// block ContextBlock.Valid refuses among those. It never answers an error.
func (g *guardContext) Context(ctx context.Context, q ext.ContextQuery) ([]ext.ContextBlock, error) {
	if !live(g.ready) {
		return nil, nil
	}
	// Copied here, before the call's goroutine begins: a caller answered
	// the default (its context ended) may reuse q's inputs at once.
	own := copyQuery(q)
	return extCall(ctx, g.s, ext.KindContext, g.name, ext.ContextWait, nil, func(bs []ext.ContextBlock) error {
		for _, b := range bs {
			if err := b.Valid(); err != nil {
				return err
			}
		}
		return nil
	}, func(ctx context.Context) ([]ext.ContextBlock, error) {
		bs, err := g.p.Context(ctx, own)
		return copyOrNil(bs[:min(len(bs), ext.MaxContextBlocks)]), err
	}), nil
}

// guardSink is a notification sink behind the guard.
type guardSink struct {
	s     *Server
	name  string
	p     ext.NotificationSink
	queue *extQueue[ext.Notification]

	eventsOnce sync.Once
	events     []string
	// eventsWait bounds the one ask of the provider's Events; 0 is
	// ext.StartWait. A test sets its own before the sink is first asked.
	eventsWait time.Duration
	// known is what events takes, once read (sinkFilter, notify.go): nil
	// until then.
	known atomic.Pointer[sinkFilter]
}

func (g *guardSink) Name() string { return g.name }

// Events answers what the sink takes, as a copy, or nothing (an empty list,
// not nil, which would take everything) when the call fails or is late.
// The provider is asked once, at its first call (its Start's supervisor,
// which decides from it whether the provider may send notices, or its
// queue's first delivery, notify.go), and every call after answers that
// same list, so what a sink takes and whether its provider may send
// notices never disagree.
func (g *guardSink) Events() []string { return g.eventsWithin(context.Background()) }

// eventsWithin is Events, its one ask of the provider ending with ctx too.
func (g *guardSink) eventsWithin(ctx context.Context) []string {
	g.eventsOnce.Do(func() {
		wait := ext.StartWait
		if g.eventsWait > 0 {
			wait = g.eventsWait
		}
		g.events = extCall(ctx, g.s, ext.KindNotifications, g.name, wait, []string{}, nil, func(context.Context) ([]string, error) {
			evs := g.p.Events()
			if evs == nil {
				return nil, nil
			}
			return append([]string{}, evs...), nil
		})
		g.known.Store(newSinkFilter(g.events))
	})
	return copyOrNil(g.events)
}

// Notify queues n for the sink, never waiting; it answers nil.
func (g *guardSink) Notify(_ context.Context, n ext.Notification) error {
	g.queue.push(n)
	return nil
}

// guardSync is a sync store behind the guard.
type guardSync struct {
	s     *Server
	name  string
	p     ext.ContinuityStore
	ready *atomic.Bool
}

func (g guardSync) Name() string { return g.name }

// Saved delivers d on the calling goroutine (the sync adapter's pending
// set, which drops nothing, drains through it: C6), within
// ext.DeliveryWait, its panic recovered; an error has d delivered again.
// Until the store's Start has succeeded it is not asked: errNotStarted,
// so the pending set keeps d for a later delivery.
func (g guardSync) Saved(ctx context.Context, d ext.Doc) error {
	if !live(g.ready) {
		return errNotStarted
	}
	return extDeliver(ctx, g.s, ext.KindSync, g.name, func(ctx context.Context) error { return g.p.Saved(ctx, d) })
}

// Deleted is Saved for a document the data directory no longer holds.
func (g guardSync) Deleted(ctx context.Context, d ext.Doc) error {
	if !live(g.ready) {
		return errNotStarted
	}
	return extDeliver(ctx, g.s, ext.KindSync, g.name, func(ctx context.Context) error { return g.p.Deleted(ctx, d) })
}

// Restore is the provider's, its panic recovered and no wait applied: only
// `conductor restore --provider` calls it, at a person's word, until it
// ends or the person stops it (C6).
func (g guardSync) Restore(ctx context.Context, r ext.RestoreRequest, w io.Writer) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = errors.New("panic")
			if g.s.quietErr(ext.KindSync, g.name, err) == err {
				err = fmt.Errorf("panic: %v", p) // not the identity's value: quoted, as before
			}
		}
		err = g.s.quietErr(ext.KindSync, g.name, err)
	}()
	return g.p.Restore(ctx, r, w)
}

// guardMedia is a media room provider behind the guard.
type guardMedia struct {
	s     *Server
	name  string
	p     ext.MediaRoomProvider
	ready *atomic.Bool
}

func (g guardMedia) Name() string { return g.name }

// ICEServers answers the provider's servers for r, the first
// ext.MaxICEServers of them when it answers more (the rest are never
// read), or none (the free default's) when it fails, is late or answers a
// server ICEServer.Valid refuses among those. It never answers an error.
func (g guardMedia) ICEServers(ctx context.Context, r ext.ICERequest) ([]ext.ICEServer, error) {
	if !live(g.ready) {
		return nil, nil
	}
	return extCall(ctx, g.s, ext.KindMedia, g.name, ext.ICEWait, nil, func(ss []ext.ICEServer) error {
		for _, sv := range ss {
			if err := sv.Valid(); err != nil {
				return err
			}
		}
		return nil
	}, func(ctx context.Context) ([]ext.ICEServer, error) {
		ss, err := g.p.ICEServers(ctx, r)
		ss = copyOrNil(ss[:min(len(ss), ext.MaxICEServers)])
		for i := range ss {
			ss[i].URLs = copyOrNil(ss[i].URLs)
		}
		return ss, err
	}), nil
}

// Room answers the provider's room for r, or ok false (the free default's)
// when it fails or is late. RoomJoin has no Valid yet: Room has no caller
// until Program item CL1, which adds its check. The provider is given a
// copy of r's grants, made before the call's goroutine begins.
func (g guardMedia) Room(ctx context.Context, r ext.RoomRequest) (ext.RoomJoin, bool, error) {
	if !live(g.ready) {
		return ext.RoomJoin{}, false, nil
	}
	own := r
	own.By = copyPrincipal(r.By)
	type answer struct {
		j  ext.RoomJoin
		ok bool
	}
	a := extCall(ctx, g.s, ext.KindMedia, g.name, ext.ICEWait, answer{}, nil, func(ctx context.Context) (answer, error) {
		j, ok, err := g.p.Room(ctx, own)
		return answer{j, ok}, err
	})
	if !a.ok {
		return ext.RoomJoin{}, false, nil
	}
	return a.j, true, nil
}

// The guarded providers implement their interfaces, so a seam calls one as
// it would the provider.
var (
	_ ext.IdentityProvider  = guardIdentity{}
	_ ext.DecisionRouter    = guardRouter{}
	_ ext.ContextProvider   = (*guardContext)(nil)
	_ ext.NotificationSink  = (*guardSink)(nil)
	_ ext.ContinuityStore   = guardSync{}
	_ ext.MediaRoomProvider = guardMedia{}
)

// The guarded providers answer copies, made on the call's goroutine as the
// provider returns, so what the guard checks (valid) and answers is the
// guard's own: a provider that changes the slices it answered afterwards
// changes nothing the seam holds. A direct call's provider is given a copy
// of what it is asked about too, made on the caller's goroutine before
// extCall begins the call's (the caller may reuse its slices as soon as
// extCall returns, which may be before that goroutine runs), so a provider
// that changes the slices it was given changes nothing of the caller's,
// nor what the guard checks.

// copyOrNil is a copy of s, nil for nil.
func copyOrNil[S ~[]E, E any](s S) S {
	if s == nil {
		return nil
	}
	return append(S{}, s...)
}

// copyPrincipal is p with its grants copied.
func copyPrincipal(p ext.Principal) ext.Principal {
	p.Grants = copyOrNil(p.Grants)
	return p
}

// copyDecision is d with its options and its record copied.
func copyDecision(d ext.Decision) ext.Decision {
	d.Options = copyOrNil(d.Options)
	d.Record = d.Record.Clone()
	return d
}

// copyQuery is q with each of its lists copied: its inputs and their
// findings, the ticket's assignees, the checks and their argv, the
// evidence, the decisions, and the reviews and their findings.
func copyQuery(q ext.ContextQuery) ext.ContextQuery {
	q.Inputs = copyOrNil(q.Inputs)
	for i := range q.Inputs {
		q.Inputs[i].Findings = copyOrNil(q.Inputs[i].Findings)
	}
	if q.Ticket != nil {
		t := *q.Ticket
		t.Assignees = copyOrNil(t.Assignees)
		q.Ticket = &t
	}
	q.Checks = copyOrNil(q.Checks)
	for i := range q.Checks {
		q.Checks[i].Argv = copyOrNil(q.Checks[i].Argv)
	}
	q.Evidence = copyOrNil(q.Evidence)
	q.Decisions = copyOrNil(q.Decisions)
	q.Reviews = copyOrNil(q.Reviews)
	for i := range q.Reviews {
		q.Reviews[i].Findings = copyOrNil(q.Reviews[i].Findings)
	}
	return q
}

// copyRoute is r with its destinations, its answer and its policy copied.
func copyRoute(r ext.Route) ext.Route {
	r.To = copyOrNil(r.To)
	r.Policy = r.Policy.Clone()
	if r.Answer != nil {
		a := *r.Answer
		a.By = copyPrincipal(a.By)
		r.Answer = &a
	}
	return r
}

// Registered is every provider the composition root gave the server
// (WithExtensions), its kind and name, in the registry's order: none for
// the free build. It is what GET /api/capabilities lists, with each
// provider's state (capabilities.go).
func (s *Server) Registered() []ext.Registration {
	out := make([]ext.Registration, 0, len(s.exts.all))
	for _, e := range s.exts.all {
		out = append(out, ext.Registration{Kind: e.Kind, Name: e.Name})
	}
	return out
}

// freeBuild is the providers of a server made without WithExtensions.
func freeBuild() ext.Providers { return local.Fill(ext.Providers{}) }

// policyShape refuses a route's policy this server does not take: one from
// a router that does not confirm policies (ext.PolicyConfirmer), and one
// that carries the server's own count of changes (Reroutes, Recent).
// Every shape ext.RoutePolicy holds is taken (up to ext.MaxPolicyGroups
// groups, quorums up to ext.MaxGroupQuorum, distinct persons, or the
// unsupported form), its bounds and relations ext.RoutePolicy.Valid's;
// one that counts approvals, from a router that answers no query with a
// Since, is then not taken by the engine (crew.Engine.PolicyUntaken),
// which keeps the router's routed row saying why. No policy is nothing to
// refuse.
func (g guardRouter) policyShape(p *ext.RoutePolicy) error {
	if p == nil {
		return nil
	}
	if _, ok := g.p.(ext.PolicyConfirmer); !ok {
		return errors.New("a policy from a router that does not confirm policies")
	}
	if p.Reroutes != 0 || len(p.Recent) != 0 {
		return errors.New("a policy's reroutes and recent changes are the server's, sent empty")
	}
	return nil
}
