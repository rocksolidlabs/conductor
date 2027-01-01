// Package api exposes the HTTP and WebSocket surface of `conductor serve`.
package api

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/user"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rocksolidlabs/conductor"
	"github.com/rocksolidlabs/conductor/ext"
	"github.com/rocksolidlabs/conductor/internal/agents"
	"github.com/rocksolidlabs/conductor/internal/catalog"
	"github.com/rocksolidlabs/conductor/internal/config"
	"github.com/rocksolidlabs/conductor/internal/crew"
	"github.com/rocksolidlabs/conductor/internal/crew/ledger"
	"github.com/rocksolidlabs/conductor/internal/dispatch"
	"github.com/rocksolidlabs/conductor/internal/gitcli"
	"github.com/rocksolidlabs/conductor/internal/journal"
	"github.com/rocksolidlabs/conductor/internal/session"
	"github.com/rocksolidlabs/conductor/internal/share"
	"github.com/rocksolidlabs/conductor/internal/signal"
	"github.com/rocksolidlabs/conductor/internal/store"
	"github.com/rocksolidlabs/conductor/internal/version"
)

// Server holds the shared state behind every route.
type Server struct {
	// firstCommitEnv, when set, is set in the environment of every git of
	// a first commit (crew.FirstCommitIn.GitEnv): the tests' way to keep
	// the machine's system configuration out (GIT_CONFIG_NOSYSTEM).
	firstCommitEnv atomic.Pointer[map[string]string]
	notices        string // served at /third-party-notices.txt (WithNotices)
	cfg            *config.Config
	registry       *session.Registry
	links          *share.Store
	hosts          *signal.Hub
	// machine is this start's key, sent to the hosts it accepts, and its
	// own row's key among its hosts' machines (machine.go).
	machine  *serverMachine
	events   *eventHub
	webhooks *webhookSender
	notifier *notifier // the webhooks and the providers' sinks (notify.go)
	limiter  *rateLimiter
	// hostLimiter, openHosts and openRelay bound open hosts on a switchyard,
	// per address: how often one registers, how many live sessions it holds,
	// and what all of them relay together.
	hostLimiter *rateLimiter
	openHosts   *addrCounter
	openRelay   *addrBuckets
	// viewerRelay bounds, per address, what the viewers of hosted sessions
	// send their hosts through this server (cfg.ViewerRelayKBps).
	viewerRelay *addrBuckets
	// pingEvery is how often a WebSocket is pinged (the package's pingEvery
	// when the server was made).
	pingEvery time.Duration
	// hostPingEvery is how often a host's control connection is pinged
	// while a link a viewer joined its session through still stands (the
	// package's hostPingEvery when the server was made).
	hostPingEvery time.Duration
	// relayBurstFloor is the least burst of a relay bound (relayBurst; the
	// package's relayBurstFloor when the server was made).
	relayBurstFloor int
	// hostGoneWait is how long a hosted viewer's reader waits for Pump to
	// write what a host that left still owed the viewer (hostGone):
	// writeTimeout, which a test whose viewer reads slowly may lengthen.
	hostGoneWait time.Duration
	// viewerCloseWait is how long a viewer the session closed is kept while
	// it is written what it is owed (wsSink.Closing): closeWait, which a
	// test whose viewer reads slowly may lengthen.
	viewerCloseWait time.Duration
	// viewerSeam is nil but in tests (see viewerSeam).
	viewerSeam *viewerSeam
	// laneSeam is nil but in tests; lanes the decision links' desks and
	// watches (lane.go).
	laneSeam *laneSeams
	lanes    laneState
	// decideSeam is nil but in tests; decideLists the decide lists being
	// read, decideWork the decide requests being worked (decide.go).
	decideSeam  atomic.Pointer[decideSeams]
	decideLists decideListing
	decideWork  decideWorking
	// decisionItemSeam is nil but in tests: called with a DR1 record's n
	// as its item is about to be made, after the read of the record and
	// what it holds (inbox_decisions.go).
	decisionItemSeam func(n int64)
	// deliveryReplayed is nil but in tests: called once a delivery naming
	// a candidate found no receipt in its first replay, before the ledger
	// is read, so a test can commit a twin try of the operation there
	// (addDelivery).
	deliveryReplayed func(ctx context.Context, op dispatch.Op, key string, l dispatch.NewLink)
	// personDispatch is nil but in tests: what a person's work reads of
	// Dispatch in its store's place (ticketReads), so a test fails one of
	// its reads alone.
	personDispatch ticketDirectory
	// keeper keeps the links a switchyard mints across its restarts
	// (linkfiles.go); nil elsewhere.
	keeper *linkKeeper
	// appURLSaid says once that switchyard.appURL was out of form
	// (switchyardAppURL).
	appURLSaid sync.Once
	// native and offered are the server's two Runtimes, set in New and
	// never changed after (extruntime.go): the native one, every session
	// starts in but an attempt of a run the offered one took, and the one
	// its engine offers managed runs.
	native, offered ext.Runtime
	log             *slog.Logger
	web             http.Handler
	store           *store.Store
	// shells is the agents' side shells, the operator's own (sideshell.go):
	// in no registry, reached through their owners' ids alone.
	shells sideShells
	// uiMu orders the UI documents' reads and writes (ui_state.go).
	uiMu sync.Mutex
	// outputs is the index of what the server captured and copyCheck the
	// copied-output check over it (output_index.go, output_guard.go); nil
	// on a switchyard and without a data directory.
	outputs   *outputIndex
	copyCheck *outputGuard
	// termText is the index as a registered session's feeder of its
	// terminal's history takes it (output_term.go); nil with no index.
	termText *termText
	// chatLaunches is what each listed server session's chat's child starts
	// from (chatLaunch, by session id); chatInitWait and chatMaxInput, when a
	// test sets them before a start, the driver's wait for its initialize
	// answer and its input's bound (agentproto.ClaudeOptions).
	chatLaunches sync.Map
	chatInitWait time.Duration
	chatMaxInput int64
	// moveSeam, a test's, runs in a move once the old process is proven
	// gone, before the new one starts (session.MoveStarts.AfterOldExit).
	moveSeam func(id string)
	// createdSeam, a test's, runs in a person's launch once its session is
	// made and listed, before the launch goes on (its first message, its
	// opening or its noted move).
	createdSeam func(local *session.Local)
	// formed is the crews formed from sessions here whose sessions are told
	// how they go (selfcrew.go).
	formed formedCrews
	// hookDropped holds, by session, that a chat has noted the hook reports
	// it dropped (dropForChat): once.
	hookDropped sync.Map
	// transcriptKeys is, by session, the pieces of each chat's transcript
	// the copied-output index keeps (transcriptPiece).
	transcriptKeys struct {
		sync.Mutex
		m map[string]map[string]bool
	}
	// settleDue is set when the ledger's check writes a part pending, and
	// settleWake wakes the decisions' settle loop once that write's commit
	// is told (pokeSettle); settleTick, when a test sets it, is that loop's
	// tick and Dispatch's in place of settleEvery.
	settleDue  atomic.Bool
	settleWake chan struct{}
	// rowsDue is set when Dispatch's check writes a row pending, and
	// rowsWake wakes Dispatch's settle loop once its commit is told.
	rowsDue  atomic.Bool
	rowsWake chan struct{}
	// presence is this server's lock in its data folder (presence.go).
	presence   *presence
	settleTick time.Duration
	// settlePass and settleWaits are the tests' seams on the loop
	// (options.settlePass, options.settleWaits); nil outside them.
	settlePass    func(context.Context) (int, bool)
	settleWaits   func()
	settleBetween func(text string)
	// seen is the host overview's recently seen machines (hosts_seen.go);
	// probeLock, when a test sets it, tries the ledger's owner lock in
	// place of ledger.Probe (hostsHolder).
	seen      *hostsSeen
	probeLock func(dir string) (ledger.ProbeResult, error)
	// hostsLedgerRead, when a test sets it, is called as the host overview
	// reads the ledger's open runs.
	hostsLedgerRead func()
	// others keeps that the sync status has been current once
	// (otherMachinesShown); hostsSync is the host summary's computed
	// source, nil where none is registered (hosts_summary.go).
	others    othersSeen
	hostsSync *hostsSync
	// remoteMu orders the writes of other machines' records (remote.go);
	// remoteMax, when a test sets it before any is written, bounds their
	// files in place of ext.MaxRemoteFiles.
	remoteMu  sync.Mutex
	remoteMax int
	// hostedKept counts the texts a hosted session's agent wrote that were
	// kept on the machine (judgeRow), for the sync status.
	hostedKept atomic.Int64
	// recheckAfter, when set, is what a held answer's recheck waits on
	// between asks (time.After): a test's seam.
	recheckAfter func(time.Duration) <-chan time.Time
	// trackers keeps the person's GitHub token (trackers.go); external the
	// locks of a ticket's GitHub reads (dispatch_external.go).
	trackers *trackerKeep
	external externalState
	// crews holds the saved crews, one file each in crews/ of the data
	// directory; nil when there is no store.
	crews *crew.Store
	// resuming holds the agent conversations a session is being made for
	// (createLocalSession with a resume id): taken before the process
	// starts, released once the session is registered (liveAgentSession
	// holds the conversation from then) or the start failed, so two resumes
	// of one conversation at once make one session (#126). Under resumingMu.
	resumingMu sync.Mutex
	resuming   map[string]struct{}
	// cloneNames holds the names clones are being made under (#434).
	cloneNames cloneNames
	// recordMarks are the continuations of records resumed (source to
	// continuation) whose mark on the record (ResumedBy) could not be
	// written: the claim stands in memory, a second resume answering the
	// continuation and trying the mark again (resumeRecord). Under
	// resumingMu.
	recordMarks map[string]string
	// continuations are the resumes and continuations under way
	// (beginContinuation), whose runs no chain's walk judges until they
	// end (continuingAt). Under resumingMu.
	continuations map[*continuation]struct{}
	// rechecking is held by one Check again at a time, from its chain's
	// read to its answer (handleRecheckTask): one command id is taken in
	// one run of a chain, never in two.
	rechecking chan struct{}
	// journaling holds the runs whose record is about to be written again
	// (scheduleJournal), under journalMu.
	journalMu  sync.Mutex
	journaling map[string]bool
	// records keeps the runs that ended, under runs/ in the data directory
	// (crew.Records); nil without one.
	records *crew.Records
	// ledger is the managed runs' ledger (internal/crew/ledger), opened
	// beside the records; nil without a store.
	ledger *ledger.Ledger
	// dispatch is Dispatch's store (internal/dispatch), opened beside the
	// ledger under the data directory's dispatch/ (openDispatch); nil
	// without a data directory, on a switchyard, which keeps no tickets,
	// and when it could not be opened.
	dispatch *dispatch.Store
	// brakeman is Brakeman's desk (brakeman.go), opened beside Dispatch;
	// nil without a data directory and on a switchyard.
	brakeman *brakemanDesk
	// capacity is the accounts and the readings of usage (capacity.go);
	// nil without a data directory and on a switchyard. usageReaders, a
	// test's, stands for the adapters' readers when set.
	capacity     *capacityDesk
	usageReaders map[string]*agents.UsageReader
	// found is how GET /api/accounts checks the login folders the entries
	// set (accounts.go): its bound and seam, set here at New, and the
	// checks still under way.
	found foundChecks
	// sessionRecords is the session journal (history_journal.go), opened
	// beside Brakeman's desk; nil without a data directory, on a
	// switchyard, and when it could not be opened. readRevision is how a
	// record's git facts are read (gitcli.RevisionOf; a test's seam).
	sessionRecords *journal.Journal
	// history feeds the history's index from the session records and the
	// runs (history_index.go); nil where there are no session records.
	history *historyIndexer
	// historyReads counts the history's reads in flight (history_search.go).
	// A test's seams: historyHold holds a read once it has its slot, with
	// the read's context; historyDeadline, when set, is a read's deadline
	// in place of historyReadTimeout.
	historyReads    historyGate
	historyHold     func(ctx context.Context, r *http.Request)
	historyDeadline time.Duration
	// historySeal seals a Brakeman history read's continuations
	// (brakeman_history.go); historyTurnReply, a test's seam, is when set
	// that read's reply bound in place of maxObserveReply.
	historySeal      historySealer
	historyTurnReply atomic.Int64
	commits          *commitFan // the commit hooks' observers (commits.go)
	readRevision     func(ctx context.Context, dir string) (gitcli.Revision, error)
	// recordRepos is each native server session's launch repository, by
	// the identity of its common git directory (*gitcli.LaunchRepo, which holds
	// it open where the system reuses identities), until its end commit is
	// read (recordEndCommit) or none is to be read; recCur, under recMu, the
	// registration each record follows (*recorder), by its id, until its
	// last reconcile (history_journal.go); recordsStop, closed as the
	// journal's close begins (closeSessionRecords), ends the waits for
	// processes still running (awaitProcessEnd).
	recordRepos    sync.Map
	recMu          sync.Mutex
	recCur         map[string]*recorder
	recordsStop    chan struct{}
	stopRecordsOne sync.Once
	// recordsClosed, under recMu, is the final pass's mark: no recorder is
	// put in place, settled or fed after it (closeSessionRecords).
	recordsClosed bool
	// recordDeliver, when a test sets it, is handed each hint and stream
	// callback of a recorded session in place of running it (deliver),
	// with its session's id and what it carries; recordHook is run at each
	// of the lifecycle's stages (recordSeam).
	recordDeliver atomic.Pointer[func(id string, what any, run func())]
	recordHook    atomic.Pointer[func(stage, id string)]
	// resumeHook, when a test sets it, is run at each stage of a resume
	// from a record ("reserved", "launched"; resumeStops): true says the
	// server stops there, the receipt left as the stop would leave it.
	resumeHook atomic.Pointer[func(stage, id string) bool]
	// starting marks the server sessions whose process runs before the
	// registry holds them, for a report in that window to wait for
	// (launching.go); launchHook, when a test sets it, runs at a launch's
	// stages (launchSeam).
	starting   startingSessions
	launchHook atomic.Pointer[func(stage, id string)]
	// agentTokens is the set of the live agent tokens (liveTokens).
	agentTokens liveTokens
	// captureWait, when a test sets it, bounds a hosted hook's wait for its
	// recorder in place of launchWait (captureHostedAgentSession).
	captureWait atomic.Int64
	// planFacts keeps what the plan revisions' reads take from each
	// revision's body, by its digest (dispatch_plans.go), so a list reads
	// no body it has read before.
	planFacts planFactsCache
	// pastes are the paste-invite peers of each server session (paste.go).
	pastes pasteStore
	// runs launches crews and keeps their runs, in memory.
	runs *crew.Engine
	// policyClock holds a decision router to ext.MaxBehind (policy.go).
	policyClock policyClock
	// trees reads the trees of the previews, their indexes kept
	// (preview_label.go).
	trees treeReads
	// afterCaptureRead, when a test sets it, is called once a capture's
	// tree read has returned, before what it read is scrubbed
	// (captures.go).
	afterCaptureRead func()
	// repoTop, when a test sets it, stands in for gitcli.TopOf in a
	// capture's look for its run's repository (topOf, captures.go).
	repoTop func(ctx context.Context, dir string) (string, error)
	// inScreenshotGate, when a test sets it, is called inside the
	// screenshots' gate, at "decoding" and at "kept" (keptScreenshot);
	// keptImageMax, when set, stands in for the kept file's bound.
	inScreenshotGate func(at string)
	keptImageMax     int
	// runOf answers the run a session is a member of, for run links (see
	// principal.role). It takes no lock of the engine.
	runOf func(sessionID string) (runID string, ok bool)
	// fileDeny gives, for each file request, the directories and files no
	// file read may reach, even inside a session's working directory (see
	// fileDeny). It is safe to call from many goroutines.
	fileDeny func() []string
	// roots are the folders agents may use, from the configuration's
	// allowedRoots when the server is made (roots.go); every check of a
	// working directory reads them here.
	roots *rootList
	// treeRoots keeps the root commits a context provider's reads found
	// (exttree.go).
	treeRoots rootsCache
	// contextFiles keep the text of the context each attempt was given
	// (crew/attempt_context.go); nil without a ledger.
	contextFiles *crew.ContextFiles
	// contextLookups counts each session's lookups of a context provider
	// in flight (extlookup.go).
	contextLookups lookupFlights
	// lookups says, for 30 s at a time, whether the programs of the catalog's
	// agents resolve on this server (see lookupCache); probes, for 10 min,
	// what their version output says they are (see probeCache).
	lookups *lookupCache
	probes  *probeCache
	// home is the server user's home directory: the integrations routes
	// report and install the agents' hooks there, and nowhere else, and a
	// launch puts the Conductor skill there (skillDone: the adapters tried
	// since the server started, one attempt each). Empty when it is unknown.
	home      string
	skillMu   sync.Mutex
	skillDone map[string]bool
	// instance identifies this process on /api/health, for the reach
	// self-check; reach and certs are what SetReach gave (see reach.go).
	instance string
	// started is when this process began serving (the switchyard page's uptime);
	// relayed counts the bytes its relay carried, for the operator's figures.
	started time.Time
	relayed *relayMeter
	reachMu sync.Mutex
	reach   reachSource
	certs   certSource
	// bridge is the preview bridge and the listener's address (previewbridge.go).
	bridge previewBridge
	// opens holds the links agents opened that wait for a desktop app (opens.go).
	opens *openDesk
	// publisher publishes sessions to a rendezvous (SetPublisher); published
	// holds the publications by session id, pubGone the ids that left before
	// their publication landed (see publish.go).
	// selfLimits bounds what an agent does with its own session's token
	// (selfservice.go).
	selfLimits *selfCounters
	pubMu      sync.Mutex
	publisher  Publisher
	published  map[string]PublishedSession
	pubGone    map[string]bool
	// remoteLinks are the links minted at the rendezvous per published session;
	// pubPending the publications still being made, pubErr why one failed.
	remoteLinks map[string]map[string]remoteLink
	// remoteRunLinks are the records of runs' links minted at the rendezvous;
	// runSyncing the runs whose members are about to be sent, runSent what was
	// last sent of each (publishrun.go). Guarded by pubMu.
	remoteRunLinks map[string]map[string]remoteLink
	// desks are the runs' desks open at the rendezvous (desk_publish.go),
	// by run; deskLingerSeam, in tests, is handed each desk's linger as it
	// is armed. Guarded by pubMu.
	desks          map[string]*runDesk
	deskLingerSeam func(runID string, fire func())
	// deskOpenings are the runs' desks being opened (openRunDesk), one per
	// run, desksStopped set once the server's stop has stopped the desks
	// (stopRunDesks: none is opened after); deskOpenSeam, in tests, runs as an opening is about to ask the
	// rendezvous, deskAwaitSeam as a request begins to wait for another's
	// opening, and deskStopSeam is handed the context of the desks' stop
	// as the server stops (stopRunDesks). Guarded by pubMu.
	deskOpenings  map[string]*deskOpening
	desksStopped  bool
	deskOpenSeam  func(runID string)
	deskAwaitSeam func(runID string)
	deskStopSeam  func(ctx context.Context)
	// deskCheckSeam, in tests, runs as a desk's judgement is about to be
	// made (deskCheck), its desk seen live.
	deskCheckSeam func(runID string)
	// runLinkEndedSeam, in tests, runs as an ended run link's forget is
	// about to wait for its run's turn (remoteRunLinkEnded).
	runLinkEndedSeam func(runID string)
	// remoteHeldSeam, in tests, runs as a session's decision link minted
	// at the rendezvous has been held here and is not yet recorded
	// (handleCreateLink). Guarded by pubMu.
	remoteHeldSeam func(linkID string)
	// revokeRetries are the decision links whose revoke at the rendezvous
	// is being tried again (retryRevokeThere), revokesCtx ends them as the
	// server stops (revokesStopped: none begun after); revokeRetrySeam, in
	// tests, is handed each retry's next try to start when it chooses.
	// Guarded by pubMu.
	revokeRetries   map[string]bool
	revokesStopped  bool
	revokesCtx      context.Context
	revokesCancel   context.CancelFunc
	revokeRetrySeam func(linkID string, next func())
	runSyncing      map[string]bool
	runSent         map[string]string
	pubPending      map[string]chan struct{}
	pubErr          map[string]string
	// pubStopped are the sessions owed a publication: the rendezvous ended
	// theirs with a stop of its own, or refused it for a credential the
	// identity provider withheld. The next Share publishes them again.
	pubStopped map[string]bool
	// runSyncMu orders, per run, what tells the rendezvous a run's members
	// (lockRunSync); the map is guarded by pubMu.
	runSyncMu map[string]*sync.Mutex
	// runRevision is the last revision given a run's members as they were
	// sent (nextRunRevision); runSyncRetry how long after a sync that failed
	// it is first made again (the package's runSyncRetry when the server
	// was made); runRetrying the runs whose next try is scheduled, and
	// runSyncFails how many syncs of each failed in a row
	// (scheduleRunSyncAfter). All under pubMu.
	runRevision  int64
	runSyncRetry time.Duration
	runRetrying  map[string]bool
	runSyncFails map[string]int

	// catalogEditMu serialises the catalog's editors. An edit holds it from
	// reading overlay to publishing the new catalog, across the write and
	// fsync of catalog.json, so two admins cannot lose each other's change.
	// Readers never take it.
	catalogEditMu sync.Mutex
	// catalogMu guards overlay and catalog for the instant they are read or
	// swapped. catalog is the effective catalog, base with overlay applied;
	// it is replaced as a whole and never edited in place, so a copy taken
	// under the lock (see Catalog) is a stable snapshot. An editor also holds
	// catalogEditMu, so it may read overlay without this lock.
	//
	// overlay's slices (Agents, Hidden) are copy-on-write: an editor reads
	// them under catalogEditMu alone while handleCatalog reads Hidden under
	// catalogMu, so an editor builds new slices (upsertAgent, withoutAgent,
	// withoutID, slices.Clone before append) and publishes them in the swap.
	// Changing one in place, with slices.Delete or an append into its spare
	// capacity, would race with those readers.
	catalogMu sync.Mutex
	base      catalog.Catalog // the configured catalog, before the overlay; never changed after New
	overlay   catalog.Overlay // the UI-managed layer, as saved in catalog.json
	catalog   catalog.Catalog
	// writeCatalog writes an overlay to catalog.json in the store; a test
	// holds it to show that only another edit waits for the write.
	writeCatalog func(catalog.Overlay) error

	mu      sync.Mutex
	counter int

	// bg counts the goroutines the server starts on its own, outside any
	// request: Shutdown waits for them. bgMu guards bgDone, which is set once
	// Shutdown waits; what starts after that is not counted.
	bg     sync.WaitGroup
	bgMu   sync.Mutex
	bgDone bool

	// sends is a capture's sends' gates and their settlement
	// (capture_sends.go), ended at the start of Shutdown.
	sends captureSends

	// firstCtx bounds the launches' first messages waiting to be typed
	// (typeFirstMessage, on track): firstStop ends it at the start of
	// Shutdown and WaitBackground, so that both wait for none. firstWait is
	// their readiness wait (crew.AwaitReady), a test's gate in its place.
	firstCtx  context.Context
	firstStop context.CancelFunc
	firstWait func(ctx context.Context, l *session.Local, held func(question string)) error

	// exts is the providers the composition root gave New (WithExtensions),
	// the free defaults where nothing is registered, each behind the guard
	// (extensions.go). extCtx ends with stopExtensions, and the queues'
	// drains with it; extMu guards extGuards (the guard's state per
	// provider and kind), extQueues (a Starter's queues, held until its
	// Start has succeeded) and extFree (the other queues, held until New
	// can no longer fail). extClock is the clock of the guard's
	// once-a-minute log; nil is time.Now, and a test holds its own.
	// extStarts is the providers the server starts (exthost.go), each with
	// its ready flag, and extStarting is set by the one StartExtensions
	// that starts them; extAfter is the clock of their starts' waits and
	// backoffs and of an identity provider's re-asks (principalWatch), nil
	// for time.After, a test's own otherwise. extSlotWait, when a test sets
	// it, is told the kind and provider name of each call that found every
	// slot taken and waits for one (extAwait); nil outside tests.
	exts        extSlots
	extCtx      context.Context
	extStop     context.CancelFunc
	extMu       sync.Mutex
	extGuards   map[string]*extGuard
	extQueues   map[string][]func()
	extFree     []func()
	extClock    func() time.Time
	extStarts   []*extStarter
	extStarting atomic.Bool
	extAfter    func(time.Duration) <-chan time.Time
	extSlotWait atomic.Pointer[func(kind, name string)]
	// hostCred holds a host connection's credential steps in tests
	// (hostCredSeam); nil outside them.
	hostCred *hostCredSeam
	// uplinkHeld answers the tokens the uplink's credential took from the
	// identity provider (SetUplinkHeld); watched is every long-lived
	// connection's credential a provider's principal holds (principalWatch).
	// The provider's detail is refused when it holds one (guardIdentity).
	uplinkHeld atomic.Pointer[func() []string]
	watchedMu  sync.Mutex
	watched    map[*watchedToken]struct{}
	// syncs is the sync adapter (sync.go): what the data directory, the
	// ledger and Dispatch commit, told to the sync store.
	syncs *syncAdapter
	// router is the decision router's seam over the sessions' questions
	// (router.go).
	router *decisionRouter
	// hostedSeen is how the hosted sessions' questions went on, as their
	// hosts synced them (the decision inbox's track, inbox.go).
	hostedSeen hostedResumes
	// launches admits and settles the launches from a ticket
	// (dispatch_launch.go).
	launches launchGate
	// reviews applies the reviews' requests for changes and settles those
	// left to its worker (dispatch_reviews.go).
	reviews reviewGate
	// drafts queues a comparison's Brakeman request once its lanes settle
	// (compare_drafts.go).
	drafts compareDrafts

	// lastLaunchMu serialises the record of the last launch (last_launch.go).
	lastLaunchMu sync.Mutex
}

// New wires the server. cat is the configured catalog; when st holds a
// catalog.json overlay it is applied on top. A corrupt or invalid overlay, or
// crews.json that cannot be moved, is an error, so that startup fails instead
// of a later save overwriting the file; a crew file that cannot be used, and
// a crew of crews.json not moved over an existing file, are logged and left
// out. An override env value equal to the configured agent's is saved back
// as the mask first (maskConfiguredEnv), and a failure to save it stops
// startup too. web serves the embedded SPA and may be nil.
// st persists UI-managed state in the data directory and may be nil when
// there is none. The options are read before anything is written; without
// WithExtensions the server is the free build (extensions.go).
func New(cfg *config.Config, cat catalog.Catalog, log *slog.Logger, web http.Handler, st *store.Store, opts ...Option) (*Server, error) {
	if log == nil {
		log = slog.Default()
	}
	o := options{providers: freeBuild(), notices: conductor.ThirdPartyNotices}
	for _, opt := range opts {
		opt(&o)
	}
	// The sync hooks before the first write (the masked catalog, the crews'
	// migration, the ledger's recovery), so the start-up's commits are told
	// too; taken off the data directory again when New fails.
	// The commit hooks go through one fan (commits.go): the sync adapter
	// first, the history's indexer after it.
	fan := newCommitFan()
	syncs := newSyncAdapter(st)
	fan.add(syncs.observer())
	fan.observeData(st)
	made := false
	defer func() {
		if !made {
			fan.detachData(st)
		}
	}()
	base := cat.Clone()
	effective, overlay, err := loadCatalog(st, base)
	if err != nil {
		return nil, err
	}
	// An override an earlier version saved holds its env values in full.
	// Those equal to the configured agent's become the mask, as a save stores
	// them now, so a secret rotated in the config later reaches the agent.
	// The values the catalog runs with are the same either way.
	if masked, ids := maskConfiguredEnv(overlay, base); len(ids) > 0 {
		if err := st.Save(catalogFile, masked); err != nil {
			return nil, fmt.Errorf("%s: save with the env values equal to the config's masked: %w", filepath.Join(st.Dir(), catalogFile), err)
		}
		overlay = masked
		log.Info("saved agents now follow the config for env values equal to it", "agents", ids)
	}
	var crews *crew.Store
	if st != nil {
		var problems []error
		if crews, problems, err = crew.NewStore(st); err != nil {
			return nil, err
		}
		// Each problem names its files and says why: a crew file that
		// cannot be used (fix or delete it), or a crew of crews.json that
		// was not moved over a file of the same id.
		for _, p := range problems {
			log.Error("crew left out", "err", p)
		}
	}
	// A home that is not an absolute path (HOME=relative) is no home.
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		home = ""
	}
	firstCtx, firstStop := context.WithCancel(context.Background())
	s := &Server{
		firstCtx:    firstCtx,
		firstStop:   firstStop,
		firstWait:   crew.AwaitReady,
		notices:     o.notices,
		cfg:         cfg,
		base:        base,
		overlay:     overlay,
		catalog:     effective,
		registry:    session.NewRegistry(cfg.MaxSessions),
		links:       share.NewStore(),
		seen:        newHostsSeen(),
		machine:     newServerMachine(),
		limiter:     newRateLimiter(5, 20),
		hostLimiter: newRateLimiter(float64(max(1, cfg.Switchyard.OpenHostRegistrationsPerMinute))/60, float64(max(1, cfg.Switchyard.OpenHostRegistrationsPerMinute))),
		openHosts:   &addrCounter{},
		openRelay:   &addrBuckets{},
		viewerRelay: &addrBuckets{},
		pingEvery:   pingEvery,
		log:         log,
		web:         web,
		store:       st,
		trackers:    newTrackers(cfg, st, log),
		crews:       crews,
		fileDeny:    fileDeny(cfg, st, log),
		roots:       newRootList(cfg),
		lookups:     newLookupCache(),
		probes:      newProbeCache(),
		home:        home,
		skillDone:   map[string]bool{},
		instance:    newInstance(),
		started:     time.Now(),
		relayed:     newRelayMeter(nil),
		rechecking:  make(chan struct{}, 1),
		settleWake:  make(chan struct{}, 1),
		rowsWake:    make(chan struct{}, 1),
	}
	// Every provider behind the guard before the server's first write of
	// its own (the ledger's recovery, the records): nothing calls them yet.
	s.readRevision = gitcli.RevisionOf
	// The folders the app's press allowed before, judged again now (roots.go).
	s.takePressed(cfg.PressedRoots)
	s.settleTick = o.settleTick
	s.settlePass, s.settleWaits, s.settleBetween = o.settlePass, o.settleWaits, o.settleBetween
	if len(o.previewBridge) > 0 {
		s.bridge.script = append([]byte(nil), o.previewBridge...)
	}
	s.installExtensions(o.providers)
	s.installRuntimes(o.providers, o.native)
	s.syncs = syncs
	s.commits = fan
	syncs.attach(s)
	s.holdQueue(o.providers.Continuity, s.exts.sync.Name(), syncs.begin)
	s.router = newDecisionRouter(s)
	// The decision router reads the ledger's decisions once its provider
	// answers (its Start succeeded, or it needs none: at New's end).
	s.holdQueue(o.providers.Router, s.exts.router.Name(), s.router.begin)
	s.relayBurstFloor = relayBurstFloor
	s.hostPingEvery = hostPingEvery
	s.hostGoneWait = writeTimeout
	s.viewerCloseWait = closeWait
	// A revoke or an expiry that returns with acts of the link still
	// under way says how many (share.Store.HoldWait).
	s.links.Log = log
	s.runSyncRetry = runSyncRetry
	s.selfLimits = newSelfCounters()
	s.opens = newOpenDesk()
	s.writeCatalog = func(ov catalog.Overlay) error { return st.Save(catalogFile, ov) }
	s.events = newEventHub()
	s.registerHostSummary()
	s.runs = crew.NewEngine(s, s.lookupLocal)
	// The Runtime the engine offers its managed runs, before any run is
	// launched or continued (the ledger's recovery, a route's).
	if err := s.runs.SetRuntime(s.offered); err != nil {
		s.stopExtensions()
		return nil, err
	}
	// A member's session starts in the native Runtime that counts what the
	// run takes, as its checks do.
	s.native = s.runs.Metered(s.native)
	s.runs.SetWaitForRoom(cfg.CrewsWaitForRoom())
	s.runs.SetMostAtWork(cfg.Checks.MaxConcurrent)
	s.runOf = func(sessionID string) (string, bool) {
		runID, _, ok := s.runs.MemberOf(sessionID)
		return runID, ok
	}
	// A run the engine forgets takes its links: under the engine's lock only
	// the share store's maps change (the store never calls the engine); the
	// viewers attached through them are closed as on a revoke, on a goroutine
	// of the server's own (walk), which Shutdown waits for. Its links minted
	// at the switchyard are revoked there the same way, over a member's
	// publication still up, else any of this server's (liveCarriers,
	// revokeRemoteRunLinks); with none up nothing can carry the revoke, and
	// the switchyard lets them expire or sweeps them with the host's others.
	s.runs.OnForget = func(run crew.Run) {
		remote := s.remoteRunLinksOf(run.ID)
		var carriers []runCarrier
		for _, pub := range s.liveCarriers(run) {
			carriers = append(carriers, pub)
		}
		// The run's desk carries its links' revokes too, and ends after
		// them: no decision of a forgotten run is answered.
		desk := s.liveDesk(run.ID)
		if desk != nil {
			carriers = append(carriers, desk)
		}
		// The run is gone here: its records go with it, settled
		// (forgetRemote), their revokes carried once more below.
		s.forgetRemote("", run.ID, "", true)
		if live := s.links.DeleteRun(run.ID); len(live) > 0 {
			// Not done here once the stop has made its last wait: this
			// hook runs under the engine's lock and may not wait (walk).
			s.walk(func() { s.disconnectLinks(live) }, false)
		}
		if (len(carriers) > 0 && len(remote) > 0) || desk != nil {
			s.track(func() {
				if len(remote) > 0 {
					s.revokeRemoteRunLinks(run.ID, carriers, remote)
				}
				s.endRunDesk(run.ID)
			})
		}
		s.events.run(run.ID, true)
		// A review waiting on a command of the run is settled now: nothing
		// left can commit it (dispatch_reviews.go).
		s.reviews.runChanged(run.ID)
	}
	// What a session change does not carry of a run reaches the browsers as
	// a run event, which they read the run again for.
	// A comparison settled before this server started asks nothing of it
	// (compare_drafts.go).
	s.drafts.since = time.Now()
	s.runs.OnRunChange = func(runID string) {
		s.events.run(runID, false)
		// Its desk at the switchyard lives while the engine takes its
		// commands (desk_publish.go), judged off the engine's call.
		if s.liveDesk(runID) != nil {
			s.track(func() { s.deskCheck(runID) })
		}
		// Its links at the switchyard follow its members (nothing for a run without any).
		s.scheduleRunSync(runID)
		// Its record follows it from its launch on (the journal).
		s.scheduleJournal(runID)
		// Brakeman's background role reads it on its next pass.
		if s.brakeman != nil {
			s.brakeman.runChanged(runID)
		}
		// A review waiting on its command's receipt is looked at by the
		// reviews' worker, never here (dispatch_reviews.go).
		s.reviews.runChanged(runID)
		// A comparison whose lanes settled asks Brakeman for its draft,
		// read off the engine's call (compare_drafts.go).
		s.drafts.runChanged(s, runID)
	}
	// A run's chat reaches the browsers' unread counts the same way a session's does.
	s.runs.OnRunChat = func(runID string, m session.ChatMessage) {
		s.events.chat("", runID, m)
	}
	if st != nil {
		records, err := crew.NewRecords(st)
		if err != nil {
			// No queue's drain has begun (beginFreeQueues, below), so
			// nothing of the providers' outlives this New.
			s.stopExtensions()
			return nil, err
		}
		s.records = records
		s.runs.RecordEnds(records, func(runID string, err error) { log.Warn("run record not saved", "run", runID, "err", err) }, s.track)
		// Dispatch's store, beside the ledger and opened before it: the
		// reconcile of its launches runs at the ledger's recovery
		// (dispatch_launch.go). A switchyard keeps no tickets. Its changes
		// reach the pages as dispatch events, a commit's together
		// (OnChange hands the hub a commit at a time), and a run link names
		// a run the engine holds or has a record of.
		if !cfg.Switchyard.Enabled {
			s.dispatch = openDispatch(st, log, s.trackers.gh)
			if s.dispatch == nil {
				syncs.unopened("Dispatch")
			}
		}
		// The copied-output check (docs/plans/sync-seams.md, OS-1c): its index
		// opened, every verdict a process before this one left pending made
		// output (the output it may have quoted lived in that process), and
		// only then the check given to Dispatch's writes. With no sync store
		// registered nothing leaves the machine to be judged, and the index
		// is not opened: it does no work at all.
		//
		// Every server that runs sessions over a data folder marks its
		// presence there first, with a sync store or with none
		// (presence.go): its sessions' output is in no index but its own,
		// and a server with a store over the same folder keeps every text
		// as output while this one runs.
		var unseen string
		if !cfg.Switchyard.Enabled && st != nil {
			s.presence, unseen = takePresence(st.Dir())
		}
		if !cfg.Switchyard.Enabled && st != nil && s.syncName() != "" {
			if x, err := openOutputIndex(st.Dir(), 0); err == nil {
				s.outputs, s.copyCheck = x, &outputGuard{index: x}
				s.termText = &termText{x: x}
				// Another live server over this folder: every text is output
				// while it runs, and so it is where this server cannot tell
				// whether it is alone.
				if unseen != "" {
					log.Warn("the server cannot tell whether it is alone in its data folder: every text is kept as output", "why", unseen)
				}
				s.copyCheck.shared = s.presence.shared
				s.copyCheck.terms = s.termModels
				s.readLogs(x)
				s.readHistory(x)
				x.watchScreens(s.liveScreens)
				fan.add(commitObserver{prune: s.logsPruned})
				// A decision's part written pending wakes its settle.
				fan.add(commitObserver{decisions: s.pokeSettle})
				if why := x.state(); why != "" {
					log.Warn("the copied-output check cannot use its index", "why", why)
				}
			}
		}
		// With no sync store registered nothing of Dispatch leaves the
		// machine, and its writes are judged by no check, as before.
		if s.dispatch != nil && s.copyCheck != nil && s.syncName() != "" {
			if n, err := s.dispatch.WithholdPending(context.Background()); err != nil {
				log.Warn("pending verdicts could not be withheld", "err", err)
			} else if n > 0 {
				log.Info("verdicts left pending by the server before this one withheld", "rows", n)
			}
			s.dispatch.SetOutputCheck(s.judgeRow)
			// A row written pending wakes the settle once its commit is told.
			s.dispatch.OnChange(func([]dispatch.Change) {
				if s.rowsDue.Swap(false) {
					select {
					case s.rowsWake <- struct{}{}:
					default:
					}
				}
			})
			// A verdict left pending (the index behind, past its bound) is judged
			// again once it is whole, until the server ends.
			ctx := s.extCtx
			s.track(func() { s.settleLoop(ctx) })
		}
		if s.dispatch != nil {
			fan.observeDispatch(s.dispatch)
			s.dispatch.SetRunExists(s.runKnown)
			s.dispatch.OnChange(s.events.dispatch)
			s.dispatch.OnChange(s.formed.changed)
			s.dispatch.OnRead(s.events.dispatchRead)
			// The sync store told when a shared project's block runs low,
			// after the commit, from the store's goroutine; a panic of its
			// is the provider's, recovered and logged.
			if w, ok := o.providers.Continuity.(ext.DispatchWatcher); ok {
				s.dispatch.OnBlockLow(func(project string) {
					defer func() {
						if p := recover(); p != nil {
							log.Warn("the sync store's BlockLow panicked", "project", project, "panic", extText(p))
						}
					}()
					w.BlockLow(project)
				})
			}
		}
		if !cfg.Switchyard.Enabled {
			s.brakeman = s.openBrakemanDesk(st)
			s.usageReaders = o.usageReaders
			s.found = foundChecks{wait: cmp.Or(o.foundWait, foundCheckWait), seam: o.foundCheck, join: o.foundJoin, under: map[string]*folderLook{}}
			s.capacity = s.openCapacity(st)
			s.sessionRecords = s.openSessionRecords(st)
			// The history's indexer, which opens the index off the start
			// path once the journal holds history/owner.lock.
			s.openHistoryIndexer(fan)
		}
		recordRunEnd := s.runs.OnEnd
		s.runs.OnEnd = func(r crew.Run) {
			recordRunEnd(r)
			s.formed.ended(r)
		}
		if s.brakeman != nil {
			// A run's end reaches Brakeman's background role too: a legacy
			// run's last member ending is told to OnEnd alone, never to
			// OnRunChange (its session's change carries it).
			recordEnd := s.runs.OnEnd
			s.runs.OnEnd = func(r crew.Run) {
				if recordEnd != nil {
					recordEnd(r)
				}
				s.brakeman.runChanged(r.ID)
			}
		}
		s.wireLaunches()
		s.ledger = openLedger(context.Background(), st, s.records, log, func(ld *ledger.Ledger) { fan.observeLedger(ld); s.observeLogs(ld) }, syncs.ledgerOwned,
			s.ledgerRecovered, s.restoreLaunchPeople)
		// A fresh copied-output index is made again from the ledger's logs;
		// a decision's part a process before this one left pending is output.
		s.rebuildIndex()
		// What a process before this one left pending the ledger withholds
		// itself, as the check is given or as it takes the owner lock
		// (ledger.SetOutputCheck).
		if s.ledger != nil && s.copyCheck != nil && s.syncName() != "" {
			// A decision's part left pending is judged again once the index
			// is whole, until the server ends: a loop of its own, started once
			// the server has its ledger (sync_decision.go).
			ctx := s.extCtx
			s.track(func() { s.settleDecisionLoop(ctx) })
		}
		if s.ledger == nil {
			// Its runs are not gone: the sync store is never told they are.
			syncs.unopened("the ledger")
		}
		if s.ledger != nil {
			// The engine writes managed runs to it; while it is read-only
			// (another server holds the owner lock, for a while after a
			// restart), or with none, managed launches are refused and
			// legacy runs work.
			// A held answer waits for AdmitsAnswer again before it is
			// applied (sync_answers.go).
			s.runs.SetRecheck(s.recheckHeld)
			s.runs.UseLedger(crew.SQLLedgerTold(s.ledger, s.decisionTold))
			// The text of the context each attempt is given, beside the
			// ledger's rows (crew/attempt_context.go): without it no
			// context is asked for an attempt (contextFor), since none
			// could be recorded.
			if cf, err := crew.OpenContextFiles(s.ledger.Dir()); err != nil {
				log.Warn("the context files cannot be opened: no attempt is given context", "err", err)
			} else {
				s.contextFiles = cf
				s.runs.UseContextFiles(cf)
			}
		}
		// The host's names a project manifest's env may pass on to its
		// steps and sessions: the server's envPassthrough, as the server
		// started with it.
		s.runs.SetEnvPassthrough(cfg.EnvPassthrough)
		// A registered decision router that confirms policies routes the
		// records' policies (policy.go); with none, nothing changes.
		s.runs.SetRouterPolicies(s.routerConfirms(), s.policyCheck)
		if s.routerConfirmsSince() {
			// A router that says it answers a query with a Since
			// (ext.SinceConfirmer): every counted approval, and the deciding
			// one, is confirmed since its response's time before the answer
			// is applied. Any other router is asked no Since: the deciding
			// answer of a policy of one place is confirmed by the plain
			// query, and a policy that counts approvals is not taken
			// (crew.Engine.PolicyUntaken).
			s.runs.SetPolicySince(s.policyCheckSince)
		}
	}
	s.webhooks = s.startNotifier(cfg.Webhooks)
	// The runs take every entry too: a member's done starts the members after
	// it, and its handoff is typed into the member it names. OnActivity never
	// waits, as a sink must not. The changes of server sessions reach the runs
	// through localChange.
	// Brakeman's background role takes a question opened (it only notes
	// the session, and never waits), before the engine, whose sink and the
	// touches' end the list.
	if s.brakeman != nil {
		s.events.addSink(s.brakeman.activity)
	}
	s.events.addSink(s.runs.OnActivity)
	// The context providers: an attempt's context, and the files touched.
	s.wireContext()
	s.hosts = signal.NewHub(s.registry, log)
	// A hosted session's live agent token is one of the server's own, as a
	// launched session's is (liveTokens).
	s.hosts.Tokens = &s.agentTokens
	// A switchyard keeps nothing of a host's machine: no key, no platform,
	// no version.
	s.hosts.Switchyard = cfg.Switchyard.Enabled
	if cfg.MaxViewersPerSession > 0 {
		s.hosts.MaxViewers = cfg.MaxViewersPerSession
	}
	s.hosts.OnChange = func(info session.Info) {
		// How a question went on is read from what the host said, never
		// from a change the server forwarded and the host has not applied;
		// noted before the change is published, so that a browser that
		// reads the track as the change reaches it reads what it says.
		if d, ok := s.registry.Get(info.ID); ok {
			if hs, ok := d.(*signal.HostedSession); ok {
				s.hostedSeen.change(hs.HostViewSeq())
				// Removed while its change was noted, its OnRemove may
				// have forgotten it before the note: what the note kept
				// goes with it (the registry lets a session go before
				// its OnRemove, so one of the two forgets it last).
				if _, ok := s.registry.Get(info.ID); !ok {
					s.hostedSeen.gone(info.ID)
				}
			}
		}
		s.seen.changed(info, s.listed)
		s.events.publishIf(info, s.listed)
		s.router.mark(info.ID)
		// A hosted session that ended takes its links with it, as a server
		// session does, and closes their viewers as its end.
		if info.Status.Ended() {
			s.endLinks(info.ID)
		}
		s.recordHostedHint(info.ID)
	}
	s.hosts.OnActivity = func(id string, e session.ActivityEntry, st session.AttentionState, kind string) {
		s.events.activity(id, e, st, kind)
		s.recordHostedActivity(id, e)
	}
	// An entry a host sends late is recorded and shown in its order, and
	// offered to no sink: nobody is paged for what the session moved past.
	s.hosts.OnLateActivity = func(id string, e session.ActivityEntry, st session.AttentionState, kind string) {
		s.events.activityLate(id, e, st, kind)
		s.recordHostedActivity(id, e)
	}
	// A hosted session's chat reaches the browsers' unread counts as a server session's does.
	s.hosts.OnChat = func(id string, m session.ChatMessage) {
		s.events.chat(id, "", m)
		s.recordHostedChat(id, m)
	}
	// A hosted session's record (history_hosted.go).
	s.hosts.OnAdded, s.hosts.OnSessionInfo = s.beginHostedRecord, s.recordSessionInfo
	s.registry.OnRemove = func(id string, d session.Driver) {
		// Its viewers go with it first, and none attaches after: a run
		// link's revoke, or its run forgotten, looks for them in the
		// registry, so none may still be written anything (Retire) while
		// the rest, its publication's end among it, takes its time. What
		// they change as they leave reaches no browser's list (publishIf:
		// the session is no longer listed).
		// Its ring goes with it, and its terminal's history: the index lets
		// their fingerprints go, the prunes' time recorded.
		if s.outputs != nil {
			s.outputs.prune("ring:" + id)
			s.outputs.prune("screen:" + id)
			s.outputs.prune("term:" + id)
			// What the status said of it goes with it.
			s.outputs.termClear("term:" + id)
		}
		// The session hands the check no piece from now on, and none it
		// was handing on is left to come after the forgetting.
		if l, ok := d.(*session.Local); ok {
			l.StopPieces()
		}
		s.forgetTranscript(id)
		s.forgetChatLaunch(id)
		s.forgetSideShell(id)
		s.hookDropped.Delete(id)
		switch drv := d.(type) {
		case *session.Local:
			drv.LeaveRunChat()
			drv.Retire()
		case *signal.HostedSession:
			drv.Retire()
		}
		// A durable link outlives a host that went away (its session only
		// expired) and goes with a session that ended.
		for _, lid := range s.links.DeleteSession(id, d.Info().Status.Ended()) {
			s.dropLinkFile(lid)
		}
		s.events.removed(id)
		s.unpublish(id)
		s.pastes.closeAll(id)
		s.router.mark(id)
		s.recordRemoved(id, d)
		s.hostedSeen.gone(id)
		s.seen.removed(d.Info(), s.OwnHostKey(), s.registry.List)
	}
	if cfg.Switchyard.Enabled && s.store != nil {
		s.openLinkKeeper(s.store)
	}
	s.links.OnRevoke = func(sessionID, linkID string) {
		s.dropLinkFile(linkID)
		if l, ok := s.links.Get(linkID); ok && l.Remote {
			s.remoteRevoked(l)
		}
		if d, ok := s.registry.Get(sessionID); ok {
			d.DisconnectLink(linkID)
		}
	}
	s.links.OnRevokeRun = func(runID, linkID string) {
		s.dropLinkFile(linkID)
		if l, ok := s.links.Get(linkID); ok && l.Remote {
			s.remoteRevoked(l)
		}
		// A switchyard's group link holds viewers on its group's sessions
		// alone (a session that leaves the group takes them along,
		// hostRunLinkUpdate): those are asked, not every session, whoever
		// sends the revoke and however often.
		if l, ok := s.links.Get(linkID); ok && l.Group != nil {
			s.closeLinkViewers(l)
			return
		}
		// Its viewers, through the switchyard too, are on this server's
		// sessions and its runs' desks: disconnectLinks starts ending them
		// all at once, with neither the store's lock nor the publications'
		// held, on a goroutine of the server's own (walk), and the hook
		// returns: the revoke is answered without waiting for this link's
		// viewers' closes. Shutdown waits, within its bound, for one begun
		// before its last wait (bgDone); one begun after is done here,
		// before the hook returns (no caller of the hook holds the store's
		// lock, the publications' or the engine's).
		s.walk(func() { s.disconnectLinks([]string{linkID}) }, true)
	}
	// Nothing fails past here: the queues of the providers that are no
	// Starter drain from now on (a Starter's once its Start has succeeded).
	s.beginFreeQueues()
	made = true
	if s.history != nil {
		s.history.start()
	}
	// The reviews' worker, ended before the stores close (stopReviews).
	s.startReviews()
	// The capture sends' settlement, ended before the desk quiesces.
	s.startCaptureSends()
	return s, nil
}

// closeLinkViewers closes the viewers attached through l, which its store
// no longer opens anything with (revoked, expired or dropped): on its
// session, on the sessions its switchyard group names, or, for a run link
// here, on every session (disconnectLinks).
func (s *Server) closeLinkViewers(l *share.Link) {
	switch {
	case l.RunID == "":
		if d, ok := s.registry.Get(l.SessionID); ok {
			d.DisconnectLink(l.ID)
		}
	case l.Group != nil:
		for _, m := range l.Group.Members {
			if m.SessionID == "" {
				continue
			}
			if d, ok := s.registry.Get(m.SessionID); ok {
				d.DisconnectLink(l.ID)
			}
		}
		if l.Group.Desk != "" {
			s.disconnectHosted(l.Group.Desk, l.ID)
		}
	default:
		s.disconnectLinks([]string{l.ID})
	}
}

// disconnectLinks closes the viewers attached through any of linkIDs, run
// links, and returns once the sessions' closes are done: a desk at the
// switchyard is told and not waited for. Their viewers may be on any session
// that was a member of the run, the run forgotten meanwhile included, or on
// a run's desk at the switchyard: every session and every desk there is
// asked, all at once, since each session's close waits for its viewer's
// reply (a desk there tells its viewers and does not wait). A desk's
// viewers are told why as the store holds it (linkEndedWhy). The runs'
// desks on this server (closeDesks) are closed beside the sessions' closes,
// inside the same wait.
func (s *Server) disconnectLinks(linkIDs []string) {
	var wg sync.WaitGroup
	wg.Go(func() { s.closeDesks(nil, linkIDs...) })
	s.registry.Each(func(d session.Driver) {
		wg.Go(func() {
			for _, id := range linkIDs {
				d.DisconnectLink(id)
			}
		})
	})
	s.pubMu.Lock()
	for _, rd := range s.desks {
		desk := rd.desk
		wg.Go(func() {
			for _, id := range linkIDs {
				desk.DisconnectLink(id, s.linkEndedWhy(id))
			}
		})
	}
	s.pubMu.Unlock()
	wg.Wait()
}

// walk runs f, a walk that ends the viewers of links that ended, on a
// goroutine of its own that Shutdown waits for (track), until the stop has
// made its last wait (bgDone): from then on nothing would wait for such a
// goroutine. Then, with inline, f is done in its caller before the caller
// returns; without (a caller that may not wait: the engine's forget,
// under the engine's lock), f is not begun, for Shutdown has closed every
// viewer the server held, each session and desk refuses a new one from
// then on (errShuttingDown: CloseAllBy, shutDesks), and the store refuses
// the ended links from their mark on.
func (s *Server) walk(f func(), inline bool) {
	s.bgMu.Lock()
	if !s.bgDone {
		s.bg.Go(f)
		s.bgMu.Unlock()
		return
	}
	s.bgMu.Unlock()
	if inline {
		f()
	}
}

// trackWhileOpen is track before the server's background wait begins
// (WaitBackground), and nothing after it: false when f was not started.
func (s *Server) trackWhileOpen(f func()) bool {
	s.bgMu.Lock()
	defer s.bgMu.Unlock()
	if s.bgDone {
		return false
	}
	s.bg.Go(f)
	return true
}

// track runs f on a goroutine of its own that Shutdown waits for.
func (s *Server) track(f func()) {
	s.bgMu.Lock()
	defer s.bgMu.Unlock()
	if s.bgDone {
		go f()
		return
	}
	s.bg.Go(f)
}

// WaitBackground waits, as long as ctx allows, for the goroutines the
// server started on its own (track): a run's record being written, the
// viewers of a forgotten run's links being closed. It ends the identity
// probes as Shutdown does. Shutdown does the same at its end; tests call it
// before their directories go.
func (s *Server) WaitBackground(ctx context.Context) {
	// No capture's send is tried or cancel finished from now on.
	s.stopCaptureSends()
	// No identity probe starts from now on, and every one under way is
	// sent its end, waited for with the usage reads below (#961).
	s.probes.stop()
	// A first message still waiting is typed by no one now.
	s.firstStop()
	// From now on no call enters the one door to GitHub of a ticket's
	// item (atGitHub).
	s.external.end()
	s.stopExtensions()
	s.stopRevokeRetries()
	s.bgMu.Lock()
	s.bgDone = true
	s.bgMu.Unlock()
	done := make(chan struct{})
	go func() {
		s.bg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
	// No record lands after this: the directories may be going. The
	// reviews' worker and the history's indexer end first: they write and
	// read the stores closed after them.
	s.stopReviews()
	s.stopHistory()
	s.capacity.close()
	s.probes.close(ctx)
	if s.brakeman != nil {
		s.brakeman.release(ctx)
	}
	if s.records != nil {
		s.records.Close()
	}
	if s.ledger != nil {
		s.ledger.Close()
	}
	if s.contextFiles != nil {
		s.contextFiles.Close()
	}
	if s.dispatch != nil {
		s.dispatch.Close()
	}
	if s.outputs != nil {
		s.outputs.close()
	}
	s.presence.release()
	s.closeSessionRecords(false)
}

// Handler returns the routed handler with middleware applied.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /third-party-notices.txt", s.handleNotices)
	mux.HandleFunc("GET /preview-bridge.js", s.handlePreviewBridge)
	mux.HandleFunc("GET /api/reach", s.requireAdmin(s.handleReach))
	mux.HandleFunc("GET /.well-known/acme-challenge/{token}", s.handleACMEChallenge)
	mux.HandleFunc("GET /api/whoami", s.requireAdmin(s.handleWhoAmI))
	mux.HandleFunc("GET /api/me", s.handleMe)
	mux.HandleFunc("GET /api/switchyard/status", s.requireAdmin(s.handleSwitchyardStatus))
	mux.HandleFunc("GET /api/export", s.requireAdmin(s.handleExport))
	mux.HandleFunc("GET /api/capabilities", s.requireAdmin(s.handleCapabilities))
	mux.HandleFunc("GET /api/remote", s.requireAdmin(s.handleRemote))
	mux.HandleFunc("GET /api/hosts", s.requireAdmin(s.handleHosts))
	mux.HandleFunc("GET /api/sync", s.requireAdmin(s.handleSyncStatus))
	mux.HandleFunc("GET /api/launch/last", s.launching(s.handleLastLaunch))
	mux.HandleFunc("GET /api/launch/folders", s.launching(s.handleLaunchFolders))
	mux.HandleFunc("POST /api/launch/chat-noted", s.launching(s.handleChatNoted))
	mux.HandleFunc("POST /api/launch/rules-answered", s.launching(s.handleRulesAnswered))
	mux.HandleFunc("GET /api/ui/{name}", s.requireAdmin(s.handleUIGet))
	mux.HandleFunc("PUT /api/ui/{name}", s.requireAdmin(s.handleUIPut))
	mux.HandleFunc("GET /api/signin", s.requireAdmin(s.handleSignIn))
	mux.HandleFunc("POST /api/signin", s.requireAdmin(s.handleSignInBegin))
	mux.HandleFunc("DELETE /api/signin", s.requireAdmin(s.handleSignOut))
	mux.HandleFunc("GET /api/history/sessions", s.requireAdmin(s.handleHistorySessions))
	mux.HandleFunc("GET /api/history/sessions/{id}", s.requireAdmin(s.handleHistorySession))
	mux.HandleFunc("DELETE /api/history/sessions/{id}", s.requireAdmin(s.handleForgetHistorySession))
	mux.HandleFunc("DELETE /api/history/sessions", s.requireAdmin(s.handleForgetHistorySessions))
	mux.HandleFunc("POST /api/history/sessions/{id}/resume", s.launching(s.handleResumeHistorySession))
	mux.HandleFunc("POST /api/history/reindex", s.requireAdmin(s.handleHistoryReindex))
	mux.HandleFunc("GET /api/history", historyRoute(s.requireAdmin(s.handleHistorySearch)))
	mux.HandleFunc("GET /api/history/entry", historyRoute(s.requireAdmin(s.handleHistoryEntry)))
	mux.HandleFunc("GET /api/history/similar", historyRoute(s.requireAdmin(s.handleHistorySimilar)))
	mux.HandleFunc("GET /api/history/command", historyRoute(s.requireAdmin(s.handleHistoryCommand)))
	// The decision inbox, read-only (inbox.go, inbox_track.go).
	mux.HandleFunc("GET /api/inbox", s.inboxOnly(s.handleInbox))
	mux.HandleFunc("GET /api/inbox/item", s.inboxOnly(s.handleInboxItem))
	mux.HandleFunc("GET /api/inbox/track", s.inboxOnly(s.handleInboxTrack))
	mux.HandleFunc("GET /api/catalog", s.launching(s.handleCatalog))
	mux.HandleFunc("POST /api/catalog", s.launching(s.handleSaveAgent))
	mux.HandleFunc("POST /api/catalog/check", s.launching(s.handleCheckCommand))
	mux.HandleFunc("GET /api/catalog/{id}", s.launching(s.handleCatalogAgent))
	mux.HandleFunc("GET /api/catalog/{id}/flags", s.launching(s.handleCatalogFlags))
	mux.HandleFunc("DELETE /api/catalog/{id}", s.launching(s.handleDeleteAgent))
	mux.HandleFunc("POST /api/catalog/{id}/unhide", s.launching(s.handleUnhideAgent))
	mux.HandleFunc("POST /api/catalog/{id}/clone", s.launching(s.handleCloneAgent))
	mux.HandleFunc("GET /api/crews", s.launching(s.handleListCrews))
	mux.HandleFunc("GET /api/crews/{id}", s.launching(s.handleGetCrew))
	mux.HandleFunc("POST /api/crews", s.launching(s.handleCreateCrew))
	mux.HandleFunc("POST /api/crews/examples", s.launching(s.handleSeedExamples))
	// A comparison's crew from its template, and a comparison's read
	// (compare.go, Program item CP1).
	mux.HandleFunc("POST /api/crews/templates/compare", s.launching(s.handleCompareTemplate))
	mux.HandleFunc(comparisonPattern, s.readable(comparisonPattern, s.launchingAny(s.handleRunComparison)))
	mux.HandleFunc("PUT /api/crews/{id}", s.launching(s.handleUpdateCrew))
	mux.HandleFunc("DELETE /api/crews/{id}", s.launching(s.handleDeleteCrew))
	mux.HandleFunc("POST /api/crews/{id}/duplicate", s.launching(s.handleDuplicateCrew))
	mux.HandleFunc("POST /api/crews/{id}/launch", s.launching(s.handleLaunchCrew))
	mux.HandleFunc("GET /api/crews/{id}/runs", s.launching(s.handleCrewRuns))
	// The people Conductor knows: Dispatch's and the crews' (people.go).
	mux.HandleFunc("GET /api/people", s.launching(s.handlePeople))
	mux.HandleFunc("GET /api/people/{name}", s.launching(s.handlePerson))
	mux.HandleFunc("GET /api/paths", s.launching(s.handleListPaths))
	mux.HandleFunc("GET /api/roots/check", s.launching(s.handleCheckRoot))
	mux.HandleFunc("POST /api/roots", s.launching(s.handleAddRoot))
	mux.HandleFunc("GET /api/git/check", s.launching(s.handleGitCheck))
	mux.HandleFunc("GET /api/runs", s.readable("GET /api/runs", s.launchingAny(s.handleListRuns)))
	mux.HandleFunc("GET /api/runs/{run}", s.readable("GET /api/runs/{run}", s.launchingAny(s.handleGetRun)))
	mux.HandleFunc("POST /api/runs/{run}/members", s.launching(s.handleAddRunMember))
	mux.HandleFunc("POST /api/runs/{run}/members/{name}/start", s.launching(s.handleStartRunMember))
	mux.HandleFunc("POST /api/runs/{run}/stop", s.launching(s.handleStopRun))
	mux.HandleFunc("POST /api/runs/{run}/resume", s.launching(s.handleResumeRun))
	mux.HandleFunc("POST /api/runs/{run}/members/{name}/resume", s.launching(s.handleResumeRunMember))
	mux.HandleFunc("POST /api/runs/{run}/broadcast", s.launching(s.handleBroadcast))
	mux.HandleFunc("GET /api/runs/{run}/commands/{command}", s.readable("GET /api/runs/{run}/commands/{command}", s.handleGetCommand))
	// Managed runs: the tasks, and the commands with receipts (tasks.go).
	mux.HandleFunc("GET /api/runs/{run}/tasks/{task}", s.readable("GET /api/runs/{run}/tasks/{task}", s.handleGetTask))
	// A project manifest's receipts, from the ledger (manifest.go).
	mux.HandleFunc("GET /api/runs/{run}/tasks/{task}/attempts/{n}/steps", s.readable("GET /api/runs/{run}/tasks/{task}/attempts/{n}/steps", s.handleAttemptSteps))
	mux.HandleFunc("GET /api/runs/{run}/tasks/{task}/attempts/{n}/steps/{id}/{k}/log", s.readable("GET /api/runs/{run}/tasks/{task}/attempts/{n}/steps/{id}/{k}/log", s.handleStepLog))
	mux.HandleFunc("GET /api/runs/{run}/prerequisites", s.requireAdmin(s.handlePrerequisites))
	mux.HandleFunc("GET /api/runs/{run}/prerequisites/{id}/{k}/log", s.requireAdmin(s.handlePrerequisiteLog))
	mux.HandleFunc("POST /api/runs/{run}/pause", s.requireAdmin(s.handlePauseRun))
	mux.HandleFunc("POST /api/runs/{run}/unpause", s.requireAdmin(s.handleUnpauseRun))
	mux.HandleFunc("POST /api/runs/{run}/tasks/{task}/cancel", s.requireAdmin(s.handleCancelTask))
	mux.HandleFunc("POST /api/runs/{run}/tasks/{task}/retry", s.requireAdmin(s.handleRetryTask))
	mux.HandleFunc("POST /api/runs/{run}/tasks/{task}/accept", s.requireAdmin(s.handleAcceptTask))
	mux.HandleFunc("POST /api/runs/{run}/tasks/{task}/recheck", s.launching(s.handleRecheckTask))
	// A candidate's diff and its prepared failed-check request (review_diff.go, review_repair.go).
	mux.HandleFunc("GET /api/runs/{run}/tasks/{task}/attempts/{n}/diff", s.launching(s.handleCandidateDiff))
	mux.HandleFunc("GET /api/runs/{run}/tasks/{task}/attempts/{n}/diff/file", s.launching(s.handleCandidateDiffFile))
	// The text of a block of context an attempt was given (attempt_context.go).
	mux.HandleFunc("GET /api/runs/{run}/tasks/{task}/attempts/{n}/context/{seq}", s.launching(s.handleAttemptContextBody))
	mux.HandleFunc("GET /api/runs/{run}/tasks/{task}/attempts/{n}/steps/{id}/{k}/repair", s.launching(s.handlePrepareRepair))
	// Brakeman's desk and its turn's session routes (brakeman.go).
	s.routeBrakeman(mux)
	s.routeCapacity(mux)
	// The operating guide, the admin's and a session's (guide.go).
	mux.HandleFunc("GET /api/guide", s.requireAdmin(s.handleGuide))
	mux.HandleFunc("GET /api/sessions/{id}/guide", s.handleSessionGuide)
	// An attempt's session reads its task and submits its result.
	mux.HandleFunc("GET /api/sessions/{id}/task", s.handleSessionTask)
	mux.HandleFunc("POST /api/sessions/{id}/task/result", s.handleSessionTaskResult)
	// A lookup an attempt's agent asks a context provider (extlookup.go).
	mux.HandleFunc("POST /api/sessions/{id}/context/lookup", s.handleContextLookup)
	// Messages between members, a blocker, a checkpoint (rows 9 and 10).
	mux.HandleFunc("POST /api/sessions/{id}/messages", s.handleSessionMessages)
	mux.HandleFunc("GET /api/sessions/{id}/inbox", s.handleSessionInbox)
	mux.HandleFunc("POST /api/sessions/{id}/inbox/ack", s.handleSessionInboxAck)
	mux.HandleFunc("POST /api/sessions/{id}/task/blocked", s.handleSessionTaskBlocked)
	mux.HandleFunc("POST /api/sessions/{id}/task/checkpoint", s.handleSessionTaskCheckpoint)
	// The app of an attempt, asked for by its agent (app.go).
	mux.HandleFunc("POST /api/sessions/{id}/task/app", s.handleSessionTaskApp)
	// A heavy command its agent hands over (job.go).
	mux.HandleFunc("POST /api/sessions/{id}/task/job", s.handleSessionTaskJob)
	// Durable decisions: an attempt's, the operator's (decisions.go).
	s.routeDecisions(mux)
	mux.HandleFunc("GET /api/runs/{run}/messages", s.readable("GET /api/runs/{run}/messages", s.handleRunMessages))
	mux.HandleFunc("GET /api/runs/{run}/links", s.launching(s.handleListRunLinks))
	mux.HandleFunc("POST /api/runs/{run}/links", s.launching(s.handleCreateRunLink))
	mux.HandleFunc("DELETE /api/runs/{run}/links/{linkId}", s.launching(s.handleRevokeRunLink))
	// Dispatch, the work tracking: the projects with their labels and
	// milestones, the people, the tickets with their comments, relations
	// and links, the saved views, a run's ticket and the receipts
	// (dispatch.go), the admin's alone.
	s.routeDispatch(mux)
	// An attempt's preview label (preview_label.go), the admin's alone.
	s.routePreviewLabel(mux)
	s.routeCaptures(mux)     // a preview's captures (captures.go), the admin's alone
	s.routeCaptureSends(mux) // a capture's sends (capture_sends.go)
	s.routeTrackers(mux)     // the GitHub token (trackers.go)
	mux.HandleFunc("GET /api/integrations", s.launching(s.handleIntegrations))
	mux.HandleFunc("POST /api/integrations/{id}/install", s.launching(s.handleInstallIntegration))
	mux.HandleFunc("GET /api/sessions", s.readable("GET /api/sessions", s.handleListSessions))
	mux.HandleFunc("GET /api/touched", s.readable("GET /api/touched", s.handleTouched))
	mux.HandleFunc("POST /api/sessions", s.launching(s.handleCreateSession))
	mux.HandleFunc("GET /api/sessions/{id}", s.handleGetSession)
	// What an agent may do with its own session's token (selfservice.go).
	mux.HandleFunc("POST /api/sessions/{id}/crew", s.launchingAny(s.handleSelfCrew))
	mux.HandleFunc("POST /api/sessions/{id}/run/members", s.launchingAny(s.handleSelfAddMember))
	mux.HandleFunc("GET /api/sessions/{id}/run", s.launchingAny(s.handleSelfRun))
	mux.HandleFunc("POST /api/sessions/{id}/links/agent", s.handleSelfLink)
	// An agent's links, opened by the desktop app in its agent's browser (opens.go).
	mux.HandleFunc("POST /api/sessions/{id}/open", s.handleSelfOpen)
	mux.HandleFunc("POST /api/opens/{id}/claim", s.requireAdmin(s.handleClaimOpen))
	mux.HandleFunc("POST /api/opens/{id}/result", s.requireAdmin(s.handleOpenResult))
	mux.HandleFunc("DELETE /api/sessions/{id}", s.requireAdmin(s.handleDeleteSession))
	mux.HandleFunc("PATCH /api/sessions/{id}", s.launching(s.handleRenameSession))
	mux.HandleFunc("POST /api/sessions/{id}/resume", s.launching(s.handleResumeSession))
	// The move between ways is the operator's alone, as Stop is (move.go).
	mux.HandleFunc("POST /api/sessions/{id}/way", s.requireAdmin(s.handleSessionWay))
	mux.HandleFunc("POST /api/sessions/{id}/clone", s.launching(s.handleCloneSession))
	// An agent's side shell, the operator's alone (sideshell.go).
	mux.HandleFunc("POST /api/sessions/{id}/shell", s.launching(s.handleSessionShell))
	mux.HandleFunc("GET /api/sessions/{id}/links", s.requireAdmin(s.handleListLinks))
	mux.HandleFunc("POST /api/sessions/{id}/links", s.requireAdmin(s.handleCreateLink))
	mux.HandleFunc("POST /api/sessions/{id}/paste", s.requireAdmin(s.handlePaste))
	mux.HandleFunc("GET /api/ice", s.handleICE)
	mux.HandleFunc("DELETE /api/sessions/{id}/links/{linkId}", s.requireAdmin(s.handleRevokeLink))
	mux.HandleFunc("GET /api/sessions/{id}/files", s.handleGetFile)
	mux.HandleFunc("POST /api/sessions/{id}/attention", s.handleAttention)
	// A chat's permission request, held open until it is answered
	// (permission.go): the session's agent token alone.
	mux.HandleFunc("POST /api/sessions/{id}/permission", s.handlePermission)
	mux.HandleFunc("POST /api/sessions/{id}/events", s.handleEvent)
	mux.HandleFunc("GET /api/events", s.handleEvents)
	mux.HandleFunc("GET /api/join/{token}", s.handleJoin)
	mux.HandleFunc("GET /ws/sessions/{id}", s.handleViewerWS)
	mux.HandleFunc("GET /ws/sessions/{id}/shell", s.handleShellWS)
	mux.HandleFunc("GET /ws/runs/{run}/desk", s.handleRunDesk)
	mux.HandleFunc("GET /ws/host", s.handleHostWS)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "no such route")
	})
	mux.HandleFunc("/ws/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "no such route")
	})
	if s.cfg.Switchyard.Enabled {
		// A switchyard serves its own pages and the app only for joining.
		mux.Handle("/", s.switchyardFront())
	} else if s.web != nil {
		mux.Handle("/", s.web)
	} else {
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "web UI not built; run make web-build", http.StatusServiceUnavailable)
		})
	}
	return s.middleware(mux)
}

func (s *Server) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("Cache-Control", "no-store")
		}
		if origin := r.Header.Get("Origin"); origin != "" && s.crossOriginAllowed(origin, r.URL.Path) {
			h.Set("Access-Control-Allow-Origin", origin)
			h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
			h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			// A receipt's log hash, and a diff file's commit and cut, reach the app's script across origins.
			h.Set("Access-Control-Expose-Headers", logHashHeader+", "+commitHeader+", "+truncatedHeader+", "+contextSHAHeader)
			h.Set("Vary", "Origin")
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		rw := &statusWriter{ResponseWriter: w, status: 200}
		defer func() {
			if rec := recover(); rec != nil {
				if rec == http.ErrAbortHandler {
					// A handler aborting its response on purpose: net/http
					// drops the connection (or resets the stream) rather
					// than end the response.
					s.log.Debug("request aborted", "method", logMethod(r.Method), "path", logPath(r, s.webHolds), "ms", time.Since(start).Milliseconds())
					panic(rec)
				}
				s.log.Error("panic in handler", "path", logPath(r, s.webHolds), "panic", rec)
				if !rw.wrote {
					// Through rw, so the request line below records the 500.
					writeError(rw, http.StatusInternalServerError, "internal", "internal error")
				}
			}
			s.log.Debug("request", "method", logMethod(r.Method), "path", logPath(r, s.webHolds), "status", rw.status, "ms", time.Since(start).Milliseconds())
		}()
		next.ServeHTTP(rw, r)
	})
}

// logPath is how the request and panic log lines name a request: by what
// the server holds, never by what a client sent. That is the route
// pattern the mux matched (it sets r.Pattern before the handler runs),
// without its method, so a path wildcard such as the join route's {token}
// stays out; a catch-all route (one ending in /) is named by its pattern
// alone, and no route by "(no route)", except a path that is exactly one
// of the embedded app's files (holds), the server's own text. The query
// string is never logged.
func logPath(r *http.Request, holds func(string) bool) string {
	p := r.Pattern
	if i := strings.IndexAny(p, " \t"); i >= 0 {
		p = strings.TrimLeft(p[i:], " \t")
	}
	if p != "" && !strings.HasSuffix(p, "/") {
		return p
	}
	if holds != nil && holds(r.URL.Path) {
		return r.URL.Path
	}
	return cmp.Or(p, "(no route)")
}

// logMethod names a request's method in the log: a standard one, or one fixed word.
func logMethod(m string) string {
	switch m {
	case "GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "CONNECT", "OPTIONS", "TRACE":
		return m
	}
	return "(other)"
}

// webHolds reports whether path is exactly one of the embedded app's
// files (internal/web).
func (s *Server) webHolds(path string) bool {
	h, ok := s.web.(interface{ Holds(string) bool })
	return ok && h.Holds(path)
}

// launching wraps an admin route that launches or edits what is launched
// (sessions, crews, runs, the catalog, the integrations): a switchyard has
// none of it and answers 403 switchyard.
func (s *Server) launching(next http.HandlerFunc) http.HandlerFunc {
	return s.requireAdmin(s.launchingAny(next))
}

// launchingAny is launching for a route with its own authentication.
func (s *Server) launchingAny(next http.HandlerFunc) http.HandlerFunc {
	if !s.cfg.Switchyard.Enabled {
		return next
	}
	return func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusForbidden, "switchyard", "this server coordinates hosted sessions and launches none")
	}
}

// crossOriginAllowed reports whether a browser page at origin may call path
// from another origin: any localhost origin and any path in dev mode (the
// Nuxt dev server), and, on a switchyard, its allowed origins (loopback by
// default: the desktop app's own workbench) for the join route alone. The
// WebSocket routes check origins on their own (acceptOptions).
func (s *Server) crossOriginAllowed(origin, path string) bool {
	if s.cfg.Dev && isDevOrigin(origin) {
		return true
	}
	if s.cfg.Switchyard.Enabled && strings.HasPrefix(path, "/api/join/") {
		return originMatches(origin, s.cfg.SwitchyardOrigins())
	}
	return false
}

// originMatches reports whether origin's host matches one of the patterns,
// in the form the WebSocket accept takes (host[:port], with * wildcards).
func originMatches(origin string, patterns []string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	for _, p := range patterns {
		if ok, err := path.Match(p, u.Host); err == nil && ok {
			return true
		}
	}
	return false
}

func isDevOrigin(origin string) bool {
	for _, p := range []string{"http://localhost:", "http://127.0.0.1:"} {
		if strings.HasPrefix(origin, p) {
			return true
		}
	}
	return false
}

type statusWriter struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.wrote = true
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	w.wrote = true
	return w.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach the hijacker for WebSockets.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// handleWhoAmI tells an admin which OS user runs the server: the workbench
// uses it as the default display name. It is a label, not authentication.
func (s *Server) handleWhoAmI(w http.ResponseWriter, r *http.Request) {
	host, _ := os.Hostname()
	out := map[string]any{"user": serverUser(), "host": host, "switchyard": s.cfg.Switchyard.Enabled, "version": version.String()}
	// Where the folders agents may use come from: the desktop app may allow
	// one more while the server runs, or the configuration alone sets them.
	out["folders"] = s.foldersFrom()
	// The server user's home: where the settings picker's Home goes.
	if home, err := os.UserHomeDir(); err == nil {
		out["home"] = home
	}
	writeJSON(w, http.StatusOK, out)
}

// serverUser is the OS user running this process, bounded to 64 bytes.
func serverUser() string {
	name := ""
	if u, err := user.Current(); err == nil {
		name = u.Username
	}
	if name == "" {
		name = os.Getenv("USER")
	}
	if i := strings.LastIndexAny(name, `\/`); i >= 0 {
		name = name[i+1:]
	}
	if len(name) > 64 {
		name = name[:64]
	}
	return name
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"version":    version.Version,
		"commit":     version.Commit,
		"sessions":   s.registry.Count(),
		"instance":   s.instance,
		"switchyard": s.cfg.Switchyard.Enabled,
		"relay":      !s.cfg.Switchyard.Enabled || s.cfg.SwitchyardRelay(),
	})
}

// handleNotices serves THIRD_PARTY_NOTICES, or the text a main handed in
// (WithNotices), on a switchyard too: the licences of what the binary and
// the app ship, for anyone (Settings → The app links it, and the
// switchyard's footer).
func (s *Server) handleNotices(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = io.WriteString(w, s.notices)
}

// newInstance is a random id for this process (16 hex digits).
func newInstance() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "unknown"
	}
	return hex.EncodeToString(b[:])
}

// RunMaintenance garbage-collects ended sessions, and has the engine remove the
// folders of finished runs whose work is merged and watch the room that this
// machine has left, until ctx is cancelled.
func (s *Server) RunMaintenance(ctx context.Context) {
	if s.ledger != nil {
		go s.runs.TidyFolders(ctx, s.ledger, s.worksIn, s.log)
	}
	if !s.cfg.Switchyard.Enabled {
		go s.runs.WatchRoom(ctx, s.cfg.DefaultCwd, s.events.room)
	}
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			for _, id := range s.registry.GC(time.Duration(s.cfg.ExitedRetention), now.UTC()) {
				s.log.Info("session garbage collected", "session", id)
			}
			s.hosts.Expire(now)
			// The links that expired go as revoked ones do, their viewers
			// closed (each viewer was also given its own deadline at the
			// link's expiry as it attached), before the sweep drops the
			// kept ones.
			s.links.ExpireDue(now)
			s.sweepLinks(now)
		}
	}
}

// worksIn reports whether a session that has not ended works in dir or below,
// or one whose process runs on after a stop that failed.
func (s *Server) worksIn(dir string) bool {
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real // as a session's folder is named
	}
	in := func(info session.Info) bool {
		return info.Cwd == dir || strings.HasPrefix(info.Cwd, dir+string(filepath.Separator))
	}
	return slices.ContainsFunc(s.registry.List(), func(info session.Info) bool { return !info.Status.Ended() && in(info) }) ||
		slices.ContainsFunc(s.registry.Holders(), func(d session.Driver) bool { return in(d.Info()) })
}

// recordsGrace is how long Shutdown waits, past its own context, for the
// records of the runs it stopped to be written before the records close:
// a budget spent on the stops must not cost the records, each a file
// written in a moment.
const recordsGrace = 5 * time.Second

// Shutdown first ends the identity probes (probeCache.stop: none starts,
// each under way has its process group killed), waited for within ctx with
// the usage reads. It arms the managed runs' teardown cut-off (crew's
// Draining: ctx's deadline less the reserve their rows need), stops the
// webhooks, then the
// runs, so that no crew member starts any more and the services of their
// trees end, then waits for the trees being ended (crew's Drain), then
// every session, and closes every viewer. The webhooks go first: the
// entries the sessions record as they stop are not sent. The runs are
// stopped together, so that one slow to stop costs the others none of the
// budget; a finished run is stopped too (its stop waits for its trees).
// The goroutines the server started on its own (track) are waited for
// last, once every viewer is closed, until they end or ctx does; the
// records of the runs stopped are then waited for within recordsGrace,
// whatever ctx says, and closed, and the ledger after them.
func (s *Server) Shutdown(ctx context.Context) {
	// The capture sends' settlement first: its pass in progress ends, and
	// no send is tried at the desk, or cancel finished, from now on (the
	// next start's settlement finishes them).
	s.stopCaptureSends()
	// No identity probe starts from now on, and every one under way is
	// sent its end, before any wait (#961); they are waited for below.
	s.probes.stop()
	// A first message still waiting is typed by no one now: its goroutine
	// ends, and the wait for the server's own below finds it gone.
	s.firstStop()
	// From now on no call enters the one door to GitHub of a ticket's
	// item (atGitHub), and a tree's read that ends is unread (the reads'
	// mark; their indexes go below), before any wait.
	s.external.end()
	s.trees.mark()
	// Brakeman's desk next: it writes no request's state from now on, so
	// the turn the stops below end is left running in its records and the
	// next start finds it interrupted; its launch outstanding is waited
	// for, and every act whose operation has begun (no other begins), so
	// the runs and sessions they make are among those stopped below.
	// Its records, and their owner lock, are let go once the sessions are
	// stopped (release, below).
	// A comparison's drafts read nothing more: the run stops below would
	// start reads of a desk about to be let go.
	s.drafts.close()
	if s.brakeman != nil {
		s.brakeman.quiesce(ctx)
	}
	// No usage read starts from now on, and those under way are ended,
	// their outcomes recorded, before capacity/owner.lock goes.
	s.capacity.close()
	// The probes ended above are waited for within ctx: none still runs,
	// writing in the HOME it was given, once the stop returns, but a helper
	// that left its probe's process group (probeCache.stop).
	s.probes.close(ctx)
	s.runs.Draining(ctx)
	s.shutDesks()
	s.stopRevokeRetries()
	s.stopRunDesks(ctx)
	s.webhooks.close(ctx)
	// The providers' queues end as the webhooks' do: what waits in them is
	// not delivered, and their goroutines are waited for with the others.
	s.stopExtensions()
	// No run from a ticket starts from now on (an act's or a route's
	// launch past every other wait): those given to the engine before are
	// waited for, so the stops below list them, and one still starting
	// past ctx stops its own run.
	s.launches.closeRuns(ctx)
	var stops sync.WaitGroup
	for _, run := range s.runs.List() {
		if run.StoppedAt == nil {
			stops.Go(func() { _ = s.runs.Stop(ctx, run.ID) })
		}
	}
	stops.Wait()
	// The trees still being ended, a run's stopped before the shutdown
	// among them, end in the ledger they end in.
	s.runs.Drain(ctx)
	s.trees.close(s.log)
	if f := gateSeam(&s.launches, &s.launches.afterStops); f != nil {
		f()
	}
	// The sessions close together, their editors by one deadline: a
	// hung editor per session, one after another, would outlast the
	// desktop's grace for the server (Codex's review of #281).
	editorsBy := time.Now().Add(session.EditorShutdownWait)
	var closes sync.WaitGroup
	s.registry.Each(func(d session.Driver) {
		if local, ok := d.(*session.Local); ok {
			closes.Go(func() {
				_ = local.Stop(ctx)
				local.CloseAllBy(errShuttingDown, editorsBy)
			})
		}
	})
	// The agents' side shells with them: each ends whatever its owner did.
	closes.Go(func() { s.closeSideShells(ctx) })
	closes.Wait()
	// The turn's processes stopped (or ctx spent), Brakeman's owner lock
	// goes: another server takes no queued request while one of this
	// server's turns still runs.
	if s.brakeman != nil {
		s.brakeman.release(ctx)
	}
	// The publications end with their sessions; wait for them to tell the
	// rendezvous, all at once, as long as ctx allows.
	s.pubMu.Lock()
	pubs := make([]PublishedSession, 0, len(s.published))
	for _, p := range s.published {
		pubs = append(pubs, p)
	}
	s.published = nil
	s.pubMu.Unlock()
	if len(pubs) > 0 {
		var wg sync.WaitGroup
		for _, p := range pubs {
			wg.Go(p.Stop)
		}
		stopped := make(chan struct{})
		go func() { wg.Wait(); close(stopped) }()
		select {
		case <-stopped:
		case <-ctx.Done():
		}
	}
	s.hosts.CloseAll()
	// What the server started on its own (the viewers of a forgotten run's
	// links being closed) ends before Shutdown returns, or ctx does.
	s.bgMu.Lock()
	s.bgDone = true
	s.bgMu.Unlock()
	done := make(chan struct{})
	go func() {
		s.bg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
	// The reviews' worker ends before the stores it writes close.
	s.stopReviews()
	// The history's indexer ends before the stores it reads close, and
	// closes its index (the next start then owes it no check).
	s.stopHistory()
	if s.records != nil {
		wctx, cancel := context.WithTimeout(context.Background(), recordsGrace)
		if !s.runs.WaitRecorded(wctx) {
			s.log.Warn("run records still being written as the server exits", "grace", recordsGrace)
		}
		cancel()
		s.records.Close()
	}
	if s.ledger != nil {
		if err := s.ledger.Close(); err != nil {
			s.log.Warn("the ledger did not close cleanly", "err", err)
		}
	}
	if s.contextFiles != nil {
		s.contextFiles.Close()
	}
	if s.dispatch != nil {
		if err := s.dispatch.Close(); err != nil {
			s.log.Warn("Dispatch's store did not close cleanly", "err", err)
		}
	}
	if s.outputs != nil {
		s.outputs.close()
	}
	s.presence.release()
	// The sessions stopped and the hosts let go, every record is
	// reconciled a last time from its session and written
	// (closeSessionRecords).
	s.closeSessionRecords(true)
}

// Registry exposes the session index (used by tests and the CLI).
func (s *Server) Registry() *session.Registry { return s.registry }

// Links exposes the share store.
func (s *Server) Links() *share.Store { return s.links }

// Catalog returns a snapshot of the launchable agents: the configured catalog
// with the data directory overlay applied. A snapshot is never changed by later
// edits, so it can be read without a lock.
func (s *Server) Catalog() catalog.Catalog {
	s.catalogMu.Lock()
	defer s.catalogMu.Unlock()
	return s.catalog
}
