package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rocksolidlabs/conductor/ext"
	"github.com/rocksolidlabs/conductor/internal/crew"
	"github.com/rocksolidlabs/conductor/internal/crew/ledger"
	"github.com/rocksolidlabs/conductor/internal/dispatch"
	"github.com/rocksolidlabs/conductor/internal/session"
)

// Host and Start: a provider that needs the server (an ext.Starter) is
// started once the server is made and before it serves (StartExtensions),
// with an ext.Host, its one door into the app: launch a saved crew as a
// run through the engine, type into a server session or answer its
// question through the session's own Submit, hand a notice to the sinks,
// a directory of its own, a logger. Until a provider's Start has
// succeeded, every slot it holds answers its free default (the guard's
// ready check) and its queues hold what reaches them; one that errs,
// panics or is late is tried again with backoff for as long as the
// server runs, never while an earlier try of it is still running.

// The backoff between two tries of a provider's Start: from extStartFirst,
// doubling to extStartMost.
const (
	extStartFirst = time.Second
	extStartMost  = 5 * time.Minute
)

// The states of a provider the server starts, as extState answers them
// and GET /api/capabilities lists them (capabilities.go).
const (
	extStarting = "starting" // its Start has not yet succeeded: its slots answer the free default
	extStarted  = "ready"    // its Start succeeded, or it needs none
)

// extStarter is a provider the server starts: one per registered name
// whose value is an ext.Starter (one name is one value, the registry's
// rule), whatever slots it holds.
type extStarter struct {
	name  string
	value ext.Starter
	// started is set once a try of Start has succeeded; every guarded slot
	// of the provider reads it (ready) and answers the free default until
	// it is.
	started atomic.Bool
	// mayNotify is false for a provider one of whose sinks takes provider
	// notices (ext.TypeProvider): its Host's Notify refuses, so no notice
	// is handed back round through providers. Decided once, at start.
	mayNotify bool
	// cancel ends the context of the try that succeeded, with the server's.
	cancel context.CancelFunc
	// tried is closed once the first try of Start has returned or been
	// given up, whichever comes first (ProviderStarted).
	tried     chan struct{}
	triedOnce sync.Once
}

// markTried closes tried, once.
func (st *extStarter) markTried() { st.triedOnce.Do(func() { close(st.tried) }) }

// ProviderStarted reports whether the provider name has started: true at
// once for one that is no ext.Starter; otherwise once its first try of
// Start has returned or been given up (or ctx ends), whether a try has
// succeeded. The uplink's credential asks it before the provider's first
// UplinkToken (hostagent.UplinkCredential).
func (s *Server) ProviderStarted(ctx context.Context, name string) bool {
	for _, st := range s.extStarts {
		if st.name == name {
			select {
			case <-st.tried:
			case <-ctx.Done():
				return st.started.Load()
			}
			return st.started.Load()
		}
	}
	return true
}

// identityName is the name the identity slot's provider registered under,
// "" when nothing is registered there.
func (s *Server) identityName() string {
	for _, e := range s.exts.all {
		if e.Kind == ext.KindIdentity {
			return e.Name
		}
	}
	return ""
}

// extStarters answers, for p.All, a starter per distinct name whose value
// is an ext.Starter, in the registry's order.
func extStarters(p ext.Providers) []*extStarter {
	var out []*extStarter
	seen := map[string]bool{}
	for _, e := range p.All {
		st, ok := e.Value.(ext.Starter)
		if !ok || seen[e.Name] {
			continue
		}
		seen[e.Name] = true
		out = append(out, &extStarter{name: e.Name, value: st, mayNotify: true, tried: make(chan struct{})})
	}
	return out
}

// readyOf is the ready flag a guarded slot of the provider name holding v
// reads: the starter's when v is one the server starts, nil (always
// ready) for a free default or a provider that needs no Start.
func (s *Server) readyOf(name string, v any) *atomic.Bool {
	if _, ok := v.(ext.Starter); !ok {
		return nil
	}
	for _, st := range s.extStarts {
		if st.name == name {
			return &st.started
		}
	}
	return nil
}

// live reports whether a slot whose ready flag is r answers through its
// provider: always for nil, once the provider's Start has succeeded
// otherwise.
func live(r *atomic.Bool) bool { return r == nil || r.Load() }

// extState answers the state of the provider name: extStarting until its
// Start has succeeded, extStarted after, and for one that needs no Start.
func (s *Server) extState(name string) string {
	for _, st := range s.extStarts {
		if st.name == name && !st.started.Load() {
			return extStarting
		}
	}
	return extStarted
}

// StartExtensions starts every provider that is an ext.Starter, once per
// distinct value (the entitlement source's slot among them), all at once,
// each on a goroutine of the server's own (track), and returns at once: it
// asks no provider anything itself, so nothing a provider does holds up
// the listeners. runServe calls it once the server is made and before the
// listeners serve, with the maintenance context: ctx's end, or the
// server's extensions stopping (Shutdown), ends every try and every retry.
// A second call does nothing.
func (s *Server) StartExtensions(ctx context.Context) {
	if !s.extStarting.CompareAndSwap(false, true) {
		return
	}
	if len(s.extStarts) == 0 {
		return
	}
	// Derived from the server's own context, so stopExtensions (Shutdown)
	// ends every try at once, before it waits for the supervisors; ctx's
	// end reaches them too.
	base, cancel := context.WithCancel(s.extCtx)
	context.AfterFunc(ctx, cancel)
	for _, st := range s.extStarts {
		s.track(func() { s.superviseStart(base, st) })
	}
}

// superviseStart tries st's Start until one try succeeds or ctx ends,
// waiting a backoff between two tries (extStartFirst doubling to
// extStartMost) that begins once the last try has returned. On success
// the provider's slots answer through it from their next call and its
// queues begin to drain. Before the first try it decides whether the
// provider may send notices (takesNotices), on its own goroutine, so a
// sink whose Events is slow holds up only its own provider's Start.
func (s *Server) superviseStart(ctx context.Context, st *extStarter) {
	st.mayNotify = !s.takesNotices(ctx, st.name)
	delay := extStartFirst
	// A first try given up closes tried itself (tryStart); one never made
	// (ctx ended first) closes it here.
	defer st.markTried()
	for ctx.Err() == nil {
		ok := s.tryStart(ctx, st)
		if ok {
			st.started.Store(true)
		}
		st.markTried()
		if ok {
			s.beginQueues(st.name)
			s.log.Info("extension started", "provider", st.name)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-s.extAfterOr(delay):
		}
		delay = min(2*delay, extStartMost)
	}
}

// takesNotices reports whether one of the provider name's sinks takes
// provider notices (ext.TypeProvider): such a provider's Host refuses to
// send one, so no notice is handed back round through providers. Each
// sink's Events is read once (guardSink keeps it), within ext.StartWait,
// and ends with ctx.
func (s *Server) takesNotices(ctx context.Context, name string) bool {
	for _, sink := range s.exts.sinks {
		if g, ok := sink.(*guardSink); ok && g.name == name && slices.Contains(g.eventsWithin(ctx), ext.TypeProvider) {
			return true
		}
	}
	return false
}

// tryStart runs one try of st's Start with a context and a Host of its
// own, and reports whether it succeeded: returned nil within
// ext.StartWait. A try that errs or panics is logged (once a minute, as
// the guard logs) and its context cancelled, which revokes its Host. One
// that has not returned by ext.StartWait is given up the same way, and
// tryStart then waits for it to return (or for ctx to end), so a
// provider never has two Starts running, logging once a minute that it
// has not; its answer, once it comes, is ignored.
func (s *Server) tryStart(ctx context.Context, st *extStarter) bool {
	tctx, cancel := context.WithCancel(ctx)
	h := &extHost{s: s, name: st.name, ctx: tctx, mayNotify: st.mayNotify}
	// Asked for before the try begins, so a test's clock sees the wait of
	// each try ahead of what the try does.
	wait := s.extAfterOr(ext.StartWait)
	type result struct {
		why, text string // "" for a success
	}
	done := make(chan result, 1)
	go func() {
		var r result
		defer func() {
			if p := recover(); p != nil {
				r = result{why: "panic", text: "panic: " + extText(p)}
			}
			done <- r
		}()
		if err := st.value.Start(tctx, h); err != nil {
			// The error's text is the provider's code: read here.
			r = result{why: "error", text: extText(err)}
		}
	}()
	select {
	case r := <-done:
		if r.why == "" && ctx.Err() == nil {
			st.cancel = cancel
			return true
		}
		cancel()
		if ctx.Err() == nil {
			s.extFailed(extKindStart, st.name, r.why, r.text)
		}
		return false
	case <-wait:
		cancel()
		st.markTried()
		s.extFailed(extKindStart, st.name, "late", fmt.Sprintf("Start did not return within %s", ext.StartWait))
		if f := extAbandoned.Load(); f != nil {
			(*f)(st.name)
		}
		for {
			select {
			case <-done:
				return false
			case <-ctx.Done():
				return false
			case <-s.extAfterOr(extLogEvery):
				s.extFailed(extKindStart, st.name, "late", "Start has not returned since it was given up")
			}
		}
	case <-ctx.Done():
		cancel()
		return false
	}
}

// extKindStart is the kind the guard's log gives a failed Start.
const extKindStart = "start"

// extAbandoned, when a test sets it, is told the name of a provider whose
// try of Start was given up, as tryStart begins to wait for it to return;
// nil outside tests.
var extAbandoned atomic.Pointer[func(name string)]

// extAfterOr is time.After, or the server's clock seam when a test set
// one (extAfter): the waits of the providers' starts and their backoffs,
// and those between an identity provider's re-asks (principalWatch).
func (s *Server) extAfterOr(d time.Duration) <-chan time.Time {
	if s.extAfter != nil {
		return s.extAfter(d)
	}
	return time.After(d)
}

// extHost is the ext.Host of one try of a provider's Start: it acts for
// the provider name while ctx, the try's, lasts, and answers every call
// context.Canceled once it has ended (the try given up, or the server
// shutting down), so goroutines a given-up try began cannot act.
type extHost struct {
	s         *Server
	name      string
	ctx       context.Context
	mayNotify bool
	// desk is set on the Host the server gives Brakeman's desk
	// (BrakemanHost), never on a provider's, whatever its name: only it
	// launches a turn (LaunchTurn).
	desk bool
	// UnsupportedSync answers sync's doors until their rows give the sync
	// store its own (docs/plans/sync-seams.md).
	ext.UnsupportedSync
}

var _ ext.Host = (*extHost)(nil)

// gone is context.Canceled once the host's try has ended.
func (h *extHost) gone() error {
	if h.ctx.Err() != nil {
		return context.Canceled
	}
	return nil
}

// bound is ctx ending also when the host's try does, so a launch already
// under way when its try is given up (waiting on an agent's lookup) stops
// waiting then. It is passed on by a goroutine of its own, so it only
// shortens the wait: whether the call acts is asked of the try itself (h.gone
// as the engine is asked; Submission.Withdrawn as the writer takes a line),
// never of this context.
func (h *extHost) bound(ctx context.Context) (context.Context, context.CancelFunc) {
	cctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(h.ctx, cancel)
	return cctx, func() { stop(); cancel() }
}

// refused is ext.ErrRefused with the words why.
func refused(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ext.ErrRefused}, args...)...)
}

// Launch launches the saved crew r.Crew as a run, as POST
// /api/crews/{id}/launch does (launchSaved), notes in the run's log who
// launched it through which provider, and answers the run's id, its crew
// and its page's URL on the public base. A switchyard answers
// ext.ErrUnsupported; a crew the server does not hold, ext.ErrNotFound;
// a request past its bounds or a launch the server refuses, ext.ErrRefused
// with the words why. A launch whose try is given up before the engine is
// asked answers context.Canceled and launches nothing.
func (h *extHost) Launch(ctx context.Context, r ext.LaunchRequest) (ext.RunRef, error) {
	if err := h.gone(); err != nil {
		return ext.RunRef{}, err
	}
	if h.s.cfg.Switchyard.Enabled {
		return ext.RunRef{}, fmt.Errorf("%w: this server coordinates hosted sessions and launches none", ext.ErrUnsupported)
	}
	r.Label = strings.TrimSpace(r.Label)
	if err := r.Valid(); err != nil {
		return ext.RunRef{}, refusedCode(ext.RefusalInvalidRequest, "%v", err)
	}
	if !crew.ValidID(r.Crew) {
		return ext.RunRef{}, refusedCode(ext.RefusalInvalidRequest, "crew %q is not a crew id", r.Crew)
	}
	if r.Origin != (ext.Origin{}) {
		// A provider's launch, with its operation id (exthost_launch.go).
		return h.launchOrigin(ctx, r)
	}
	bctx, end := h.bound(ctx)
	defer end()
	// The try's end is checked once more as the engine is asked (admit):
	// a lookup the try's end cut short counts as an answer, and the launch
	// itself runs on to its end once admitted.
	run, c, release, err := h.s.launchSaved(bctx, r.Crew, r.Label, "", h.gone, crew.LaunchOpts{}, false)
	defer release()
	if err != nil {
		if h.gone() != nil {
			return ext.RunRef{}, context.Canceled
		}
		return ext.RunRef{}, h.launchError(r.Crew, err)
	}
	// Noted while the engine holds the run (release, deferred), as the
	// route notes its view link.
	h.s.runs.Note(run.ID, session.ActivityStatus, "launched by "+r.By.Name+" through "+h.name)
	h.s.log.Info("crew launched", "crew", c.ID, "run", run.ID, "provider", h.name)
	return ext.RunRef{ID: run.ID, Crew: c.ID, URL: h.s.publicBase(nil) + "/runs/" + url.PathEscape(run.ID)}, nil
}

// launchError is a launch's error as the provider is told it: a refusal
// keeps the launch route's code (ext.Refusal).
func (h *extHost) launchError(id string, err error) error {
	var refusal launchRefused
	var stored crewStoreErr
	switch {
	case errors.As(err, &refusal) && refusal.e.Code == "store_unavailable":
		return fmt.Errorf("%w: %s", ext.ErrUnsupported, refusal.e.Message)
	case errors.As(err, &refusal):
		return refusedCode(refusal.e.Code, "%s", refusal.e.Message)
	case errors.As(err, &stored) && errors.Is(stored.err, crew.ErrNotFound):
		return fmt.Errorf("%w: no such crew", ext.ErrNotFound)
	case errors.As(err, &stored) && (errors.Is(stored.err, crew.ErrUnreadable) || errors.Is(stored.err, crew.ErrInvalid)):
		return refusedCode(ext.RefusalInvalidCrew, "%v", stored.err)
	case errors.As(err, &stored):
		h.s.log.Error("crew read failed", "crew", id, "provider", h.name, "err", stored.err)
		return refusedCode("crews_unreadable", "could not read the crews")
	}
	h.s.log.Warn("crew launch failed", "crew", id, "provider", h.name, "err", err)
	return refusedCode("launch_failed", "%v", err)
}

// refusedCode is a refusal with its code (ext.Refusal), ext.ErrRefused
// with the words why.
func refusedCode(code, format string, args ...any) error {
	return &ext.Refusal{Code: code, Why: fmt.Sprintf(format, args...)}
}

// LaunchTurn launches the turn of the Brakeman request r.Request, the one
// holding the desk's slot, as a read-only one-member run (turnCrew, then
// launchTurn: the engine and crew.Launcher), and answers its run. Only the
// desk's Host launches one: a provider's answers ext.ErrUnsupported, as a
// switchyard and a server with no desk do. A request past its bounds, or
// one not holding the slot, is ext.ErrRefused with the words why; an agent
// the catalog lacks ext.ErrNotFound. A launch the engine or the folder
// refuses answers its own error, which is ext.ErrRefused and keeps its
// words (hostRefusal); one whose context ended, that context's error.
func (h *extHost) LaunchTurn(ctx context.Context, r ext.TurnLaunch) (ext.RunRef, error) {
	if err := h.gone(); err != nil {
		return ext.RunRef{}, err
	}
	d := h.s.brakeman
	switch {
	case !h.desk:
		return ext.RunRef{}, fmt.Errorf("%w: a Brakeman turn is launched by its desk, from a request it holds", ext.ErrUnsupported)
	case h.s.cfg.Switchyard.Enabled || d == nil:
		return ext.RunRef{}, fmt.Errorf("%w: this server keeps no Brakeman desk", ext.ErrUnsupported)
	}
	if err := r.Valid(); err != nil {
		return ext.RunRef{}, refused("%v", err)
	}
	if _, _, ok := d.turnLaunch(r.Request); !ok {
		return ext.RunRef{}, refused("the request %s does not hold the desk's slot", r.Request)
	}
	a, ok := h.s.Catalog().Get(r.Agent)
	if !ok {
		return ext.RunRef{}, fmt.Errorf("%w: no agent %s in the catalog", ext.ErrNotFound, r.Agent)
	}
	// The folders it may read are resolved as its own is (launchTurn's
	// openCwd): each within the allowed roots, as it is now.
	reads := make([]string, 0, len(r.Reads))
	for _, dir := range r.Reads {
		real, err := h.s.resolveCwd(dir)
		if err != nil {
			return ext.RunRef{}, refused("a folder the turn reads: %v", err)
		}
		reads = append(reads, real)
	}
	r.Reads = reads
	c, err := turnCrew(a, r)
	if err != nil {
		return ext.RunRef{}, hostRefusal{err}
	}
	bctx, end := h.bound(ctx)
	defer end()
	run, err := h.s.launchTurn(bctx, c, r.Label, crew.LaunchOpts{Class: crew.ClassBrakeman, Request: r.Request})
	switch {
	case err != nil && ctx.Err() != nil:
		return ext.RunRef{}, ctx.Err()
	case err != nil && h.gone() != nil:
		return ext.RunRef{}, context.Canceled
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return ext.RunRef{}, err
	case err != nil:
		return ext.RunRef{}, hostRefusal{err}
	}
	return ext.RunRef{ID: run.ID, Crew: run.CrewID, URL: h.s.publicBase(nil) + "/runs/" + url.PathEscape(run.ID)}, nil
}

// LaunchApproved launches a managed run from the ticket r.Ticket's plan
// revision r.Plan, which the operator approved and which still holds,
// through DS2's one launch function (ticketLaunch), as POST
// /api/dispatch/tickets/{key}/launch does: under r.OpID, so a retry
// answers the launch it made and never starts a second run, and with
// r.ExpectedRev the ticket's revision the caller read. The operation is
// kept under the actor of the provider's principal (user:<subject>), or,
// on the desk's Host, the actor brakeman. It answers the run; a revision
// or ticket the store does not hold ext.ErrNotFound; every refusal (a
// revision not approved, an approval that no longer holds, a ticket that
// moved, managed runs off) ext.ErrRefused with the route's words; a
// switchyard, or a server without a writable Dispatch store,
// ext.ErrUnsupported. A revision whose crew is a comparison is refused
// ext.ErrRefused before anything is written ("a comparison is launched by
// a person, who reads what it starts"; comparisonRevisionRefused). A
// launch whose try is given up before the store keeps it, at the call or
// while it waited, answers context.Canceled and launches nothing. When ctx carries a reply sink (withReplySink), the
// route's own answer is written there too.
func (h *extHost) LaunchApproved(ctx context.Context, r ext.ApprovedLaunch) (ext.RunRef, error) {
	if err := h.gone(); err != nil {
		return ext.RunRef{}, err
	}
	if h.s.cfg.Switchyard.Enabled {
		return ext.RunRef{}, fmt.Errorf("%w: this server coordinates hosted sessions and launches none", ext.ErrUnsupported)
	}
	r.Label = strings.TrimSpace(r.Label)
	if err := r.Valid(); err != nil {
		return ext.RunRef{}, refused("%v", err)
	}
	rec := newReplyRecorder()
	defer func() {
		if sink, ok := ctx.Value(replySinkKey{}).(*replyRecorder); ok && rec.status != 0 {
			copyReply(sink, rec)
		}
	}()
	ds, ok := h.s.dispatchWriter(rec)
	if !ok {
		return ext.RunRef{}, fmt.Errorf("%w: %s", ext.ErrUnsupported, replyWords(rec))
	}
	actor := ext.SubjectActor + r.By.Subject
	if h.desk {
		actor = brakemanActor
	}
	op := dispatch.Op{Actor: actor, ID: r.OpID, ExpectedRev: r.ExpectedRev, By: r.By.Name}
	// The try's end is asked once more where the launch is kept, in the
	// store's transaction (as Launch asks it as the engine is asked): a
	// try given up while the call waited launches nothing and keeps no
	// receipt. Once admitted, as the route's, the launch runs to its end,
	// each step within its own bound, so what it kept is settled.
	withdrawn := false
	admit := func() error {
		if err := h.gone(); err != nil {
			withdrawn = true
			return err
		}
		return nil
	}
	lctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), LaunchTimeout)
	defer cancel()
	// A comparison is a person's to launch, who read what it starts: a
	// provider's launch of one is refused before anything is written, and
	// carries no count, which the launch of one also needs.
	if h.s.comparisonRevisionRefused(lctx, rec, ds, r.Plan) {
		return h.s.launchedRef(rec)
	}
	h.s.ticketLaunch(lctx, rec, ds, op, r.Ticket, r.Plan, r.Label, 0, admit)
	if withdrawn {
		rec = newReplyRecorder()
		writeError(rec, http.StatusServiceUnavailable, "withdrawn", "the provider's start was given up before the launch was kept: nothing was launched")
		return ext.RunRef{}, context.Canceled
	}
	return h.s.launchedRef(rec)
}

// replySinkKey is the context key of a reply sink: a replyRecorder a
// Host call that answers as a route does (LaunchApproved) writes that
// route's answer into, for a caller that answers it on (an act).
type replySinkKey struct{}

// withReplySink is ctx with the reply sink rec.
func withReplySink(ctx context.Context, rec *replyRecorder) context.Context {
	return context.WithValue(ctx, replySinkKey{}, rec)
}

// copyReply writes the answer from holds into to, as it was written.
func copyReply(to, from *replyRecorder) {
	for k, v := range from.header {
		to.header[k] = v
	}
	to.WriteHeader(from.status)
	_, _ = to.Write(from.body.Bytes())
}

// launchReply is a launch's answer as the route writes it.
type launchReply struct {
	Receipt *dispatch.Receipt `json:"receipt"`
	Launch  *struct {
		RunID string `json:"runId"`
	} `json:"launch"`
	Run *struct {
		ID     string `json:"id"`
		CrewID string `json:"crewId"`
	} `json:"run"`
	Error *apiError `json:"error"`
}

// replyWords is the error's words of a recorded answer, else its status.
func replyWords(rec *replyRecorder) string {
	var reply launchReply
	if json.Unmarshal(rec.body.Bytes(), &reply) == nil && reply.Error != nil {
		return reply.Error.Message
	}
	return http.StatusText(rec.status)
}

// launchedRef is the run a launch's recorded answer names, or its
// refusal as the Host tells it: a run started answers its ref; 404
// ext.ErrNotFound; any other refusal ext.ErrRefused with the route's
// words and code (hostRefusal over its *apiError).
func (s *Server) launchedRef(rec *replyRecorder) (ext.RunRef, error) {
	var reply launchReply
	_ = json.Unmarshal(rec.body.Bytes(), &reply)
	if rec.status == http.StatusOK || rec.status == http.StatusCreated {
		ref := ext.RunRef{}
		if reply.Launch != nil {
			ref.ID = reply.Launch.RunID
		}
		if reply.Run != nil {
			ref.ID, ref.Crew = cmpOr(reply.Run.ID, ref.ID), reply.Run.CrewID
		}
		ref.URL = s.publicBase(nil) + "/runs/" + url.PathEscape(ref.ID)
		return ref, nil
	}
	e := newAPIError(rec.status, "", http.StatusText(rec.status))
	if reply.Error != nil {
		e.Code, e.Message = reply.Error.Code, reply.Error.Message
	}
	if rec.status == http.StatusNotFound {
		return ext.RunRef{}, fmt.Errorf("%w: %s", ext.ErrNotFound, e.Message)
	}
	return ext.RunRef{}, hostRefusal{e}
}

// hostRefusal is the server's own refusal of a Host's call, an
// ext.ErrRefused that keeps the server's words (its Error) and its error
// (Unwrap: an *apiError's code reaches errors.As).
type hostRefusal struct{ err error }

func (e hostRefusal) Error() string        { return e.err.Error() }
func (e hostRefusal) Unwrap() error        { return e.err }
func (e hostRefusal) Is(target error) bool { return target == ext.ErrRefused }

// Submit types r.Text into the server session r.Session, never into a
// question it shows (Local.Submit with UnlessWaiting), or, with
// r.Question, answers that question with the line or with a choice's keys
// (r.Input, Local.AnswerAs), through the question's claim as a viewer's
// reply does: the first answer wins, and one to a question that no longer
// waits answers ext.ErrQuestionAnswered; keys that are not one of the
// question's own choices are refused, nothing written. Either is recorded
// as by r.By's name. A hosted session takes only an answer to its question,
// sent to its host (answerHosted: "sent"; a ctx already ended answers
// its error, nothing sent), and a line blank once cleaned is refused; a line or a choice's keys accepted while its
// program reads slowly answers "pending". The try's end withdraws the submission as a revoked
// link does (session.Submission.Withdrawn, looked at as the writer takes
// the text): one whose text is not yet typed when its try is given up
// answers context.Canceled and types nothing; one whose text is typed and
// whose Enter is not answers context.Canceled too, its Enter left out and
// the session's turn held for a person (a reply's claim let go as the
// hold shows), so that no later line joins the text. A choice's keys not
// yet written when it is given up are withdrawn the same way.
func (h *extHost) Submit(ctx context.Context, r ext.SubmitRequest) (ext.SubmitResult, error) {
	if err := h.gone(); err != nil {
		return ext.SubmitResult{}, err
	}
	if err := r.Valid(); err != nil {
		return ext.SubmitResult{}, refused("%v", err)
	}
	d, ok := h.s.registry.Get(r.Session)
	if !ok {
		return ext.SubmitResult{}, fmt.Errorf("%w: no such session", ext.ErrNotFound)
	}
	local, ok := d.(*session.Local)
	if !ok {
		return h.s.answerHosted(ctx, d, r)
	}
	res, err, raw := h.s.submitTo(ctx, local, r, h.ctx.Done())
	if raw != nil && !errors.Is(raw, session.ErrSubmitPending) && h.gone() != nil {
		return ext.SubmitResult{}, context.Canceled
	}
	return res, err
}

// submitTo is what Host.Submit and the decision router's answers do to a
// server session, r checked: a choice's keys answer r.Question through
// Local.AnswerAs, a line is Local.Submit's (a reply to r.Question, or with
// UnlessWaiting a line answering none), each as by r.By, withdrawn once
// withdrawn closes (nil: never). It answers the result as ext names it,
// and the session's own error (raw), nil when the session took it.
func (s *Server) submitTo(ctx context.Context, local *session.Local, r ext.SubmitRequest, withdrawn <-chan struct{}) (res ext.SubmitResult, err, raw error) {
	sctx, cancel := context.WithTimeout(ctx, submitTimeout)
	defer cancel()
	if r.Input != "" {
		raw := local.AnswerAs(sctx, r.Question, r.Input, session.Actor{Subject: r.By.Subject, Name: r.By.Name, Withdrawn: withdrawn})
		switch {
		case raw == nil:
			return ext.SubmitResult{Status: "entered"}, nil, nil
		case errors.Is(raw, session.ErrSubmitPending):
			// Their write begun, they land as the program reads and answer
			// the question then.
			return ext.SubmitResult{Status: "pending"}, nil, raw
		case errors.Is(raw, session.ErrQuestionAnswered):
			return ext.SubmitResult{}, fmt.Errorf("%w: %v", ext.ErrQuestionAnswered, raw), raw
		case errors.Is(raw, session.ErrNotAChoice):
			return ext.SubmitResult{}, refused("the keys are not one of the question's choices"), raw
		case errors.Is(raw, session.ErrSessionEnded):
			return ext.SubmitResult{}, refused("the session has ended"), raw
		}
		return ext.SubmitResult{}, refused("%v", raw), raw
	}
	// A text blank once cleaned (spaces, line breaks) would be typed as a
	// bare Enter, which into a question picks what the question
	// highlights, as only a choice's keys may: refused, nothing written.
	if session.SubmitLine(r.Text) == "" {
		return ext.SubmitResult{}, refused("the line is blank"), nil
	}
	// The try's end is the submission's withdrawal, not its context's: a
	// closed channel the writer sees at once, and that leaves a typed text
	// held rather than its turn given to the next line.
	sub := session.Submission{Text: r.Text, ByName: r.By.Name, ByPerson: true, Question: r.Question, Withdrawn: withdrawn}
	// A line that answers no question is never typed into one.
	sub.UnlessWaiting = r.Question == ""
	got, raw := local.Submit(sctx, sub)
	switch {
	case errors.Is(raw, session.ErrSubmitPending):
		return ext.SubmitResult{Status: "pending"}, nil, raw
	case errors.Is(raw, session.ErrQuestionAnswered):
		return ext.SubmitResult{}, fmt.Errorf("%w: %v", ext.ErrQuestionAnswered, raw), raw
	case errors.Is(raw, session.ErrSessionEnded):
		return ext.SubmitResult{}, refused("the session has ended"), raw
	case raw != nil:
		return ext.SubmitResult{}, refused("%v", raw), raw
	case !got.Typed && got.NotAtPrompt:
		// Held back: the agent's screen is not its prompt, and it asks
		// nothing.
		return ext.SubmitResult{}, refused("%s", session.NotAtPromptWords), nil
	case !got.Typed:
		return ext.SubmitResult{}, refused("the session asks a question"), nil
	case got.TextBefore:
		return ext.SubmitResult{}, refused("%s", session.LineEditWords), nil
	case !got.Entered:
		return ext.SubmitResult{}, refused("%s", session.LineStrandedWords), nil
	}
	return ext.SubmitResult{Status: "entered"}, nil, nil
}

// Notify checks n as a provider's notice (at most ext.MaxNoticeMessage
// bytes of message, ext.MaxNoticeURL of URL, one line each), types it
// ext.TypeProvider from this provider at the time it is handed over, and
// hands it to the sinks that take provider notices. A provider one of
// whose sinks takes them answers ext.ErrUnsupported: it may take notices
// or send them, never both.
// Decision reads the durable decision request as the ledger holds it now
// (ext.Host.Decision): a router told of a decision and not of its end
// reads it. It reads the ledger whether or not this server owns it (a
// read-only ledger is read as it stands).
func (h *extHost) Decision(ctx context.Context, request string) (ext.DecisionState, error) {
	if err := h.gone(); err != nil {
		return ext.DecisionState{}, err
	}
	if h.s.cfg.Switchyard.Enabled || h.s.ledger == nil {
		return ext.DecisionState{}, fmt.Errorf("%w: this server keeps no ledger of decisions", ext.ErrUnsupported)
	}
	n, ok := ledger.ParseDecisionID(request)
	if !ok || len(request) > ext.MaxDecisionRef {
		return ext.DecisionState{}, refused("%q is not a decision's id", cutBytes(request, ext.MaxDecisionRef))
	}
	bctx, end := h.bound(ctx)
	defer end()
	rec, found, err := h.s.ledger.Decision(bctx, n)
	switch {
	case err != nil:
		return ext.DecisionState{}, err
	case !found:
		return ext.DecisionState{}, fmt.Errorf("%w: no decision %s", ext.ErrNotFound, request)
	}
	return ext.DecisionState{Request: rec.ID(), State: rec.State, Final: rec.Final(), Rev: rec.Rev, ClosedAt: rec.ClosedAt}, nil
}

// OpenDecisionRefs reads the refs of the decisions open in the ledger now,
// a page after after's decision (ext.Host.OpenDecisionRefs): the numbers
// alone, from the ledger's index of the open decisions, never a provider.
// A ledger error (its ErrUnavailable among them) is answered as it is.
func (h *extHost) OpenDecisionRefs(ctx context.Context, after string) ([]string, string, error) {
	if err := h.gone(); err != nil {
		return nil, "", err
	}
	if h.s.cfg.Switchyard.Enabled || h.s.ledger == nil {
		return nil, "", fmt.Errorf("%w: this server keeps no ledger of decisions", ext.ErrUnsupported)
	}
	var from int64
	if after != "" {
		id, ok := ext.ParseDecisionRef(after)
		n, ok2 := ledger.ParseDecisionID(id)
		if !ok || !ok2 {
			return nil, "", refused("%q is not a decision's ref", cutBytes(after, ext.MaxNotificationRef))
		}
		from = n
	}
	bctx, end := h.bound(ctx)
	defer end()
	ns, more, err := h.s.ledger.OpenDecisionsAfter(bctx, from, ext.MaxOpenDecisionRefs)
	if err != nil {
		return nil, "", err
	}
	refs := make([]string, 0, len(ns))
	for _, n := range ns {
		refs = append(refs, ext.DecisionRef(ledger.DecisionID(n)))
	}
	next := ""
	if more && len(refs) > 0 {
		next = refs[len(refs)-1]
	}
	return refs, next, nil
}

func (h *extHost) Notify(_ context.Context, n ext.Notification) error {
	if err := h.gone(); err != nil {
		return err
	}
	if !h.mayNotify {
		return fmt.Errorf("%w: a provider that takes provider notices cannot send them", ext.ErrUnsupported)
	}
	if err := n.Valid(); err != nil {
		return refused("%v", err)
	}
	n.Type, n.Origin, n.At = ext.TypeProvider, h.name, time.Now().UTC()
	h.s.deliverNotice(n)
	return nil
}

// DataDir is <dataDir>/ext/<name>, made 0700 through the store; a server
// with no data directory answers ext.ErrUnsupported.
func (h *extHost) DataDir() (string, error) {
	if err := h.gone(); err != nil {
		return "", err
	}
	if h.s.store == nil {
		return "", fmt.Errorf("%w: no data directory is configured", ext.ErrUnsupported)
	}
	root, err := h.s.store.Sub("ext")
	if err != nil {
		return "", err
	}
	own, err := root.Sub(h.name)
	if err != nil {
		return "", err
	}
	return own.Dir(), nil
}

// Log is the server's logger, naming the provider.
func (h *extHost) Log() *slog.Logger { return h.s.log.With("provider", h.name) }

// HostToken is Settings' Host token (rendezvous.token) while the server
// publishes to a switchyard, on the Host of the identity slot's provider
// alone (by its registered name); "" on every other Host, on a
// switchyard, on Brakeman's desk's, and once the try has ended.
func (h *extHost) HostToken() string {
	if h.desk || h.gone() != nil || h.s.cfg.RendezvousServer() == "" || h.name == "" || h.name != h.s.identityName() {
		return ""
	}
	return h.s.cfg.Rendezvous.Token
}

// Mode is ext.ModeSwitchyard on a switchyard, ext.ModeServer otherwise.
func (h *extHost) Mode() string {
	if h.s.cfg.Switchyard.Enabled {
		return ext.ModeSwitchyard
	}
	return ext.ModeServer
}
