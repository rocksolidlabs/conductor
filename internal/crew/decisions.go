package crew

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/rocksolidlabs/conductor/internal/crew/ledger"
	"github.com/rocksolidlabs/conductor/internal/gitcli"
	"github.com/rocksolidlabs/conductor/internal/session"
)

// Durable decisions (Program item DR1, docs/plans/decisions.md, The changes,
// internal/crew). A decision request is a question an attempt's agent, or a
// ticket's plan revision (a gate), puts to a person, kept in the ledger with
// its scope, the response a person gives and the receipt of Yardmaster
// applying it. Yardmaster owns the wait: a decision holds the tasks it is
// about (the asking task, or the tasks a gate's plan decision names
// before), and pump dispatches no held task; an answer is recorded
// (RespondDecision), then validated and applied (applyDecisions) in a
// transaction of its own: typed into the asking attempt's live session by
// its member's deliverer, or its holds released (a gate's tasks may
// start), or a rejected gate's tasks cancelled. Every change of a decision
// is a transaction of the run that holds it, with its task rows, its
// history and the run's event; an attempt's session shows the decision as
// its agent's own question (session.Local.TryAskDecision), which only the
// decision's application answers.
//
// The keys a decision is looked up by, and which a caller controls: the
// package's doc comment (crew.go).

// The policy of this repository (local/1): one response from a principal
// with the admin grant decides a decision.
const (
	policyLocal = "local/1"
	// grantAdmin is an authority's admin grant (ext.GrantAdmin's words).
	grantAdmin = "admin"
	// The ways a response's principal authenticated (Authority.Via).
	ViaWorkbench = "workbench"
	ViaIdentity  = ledger.ViaIdentity
	ViaRouter    = "router"
	// ViaSync is a held answer the sync store handed in (decisions_sync.go).
	ViaSync = ledger.ViaSync
)

// policyJSON is the policy every decision of this repository is opened
// under.
const policyJSON = `{"revision":"local/1","approver":"operator","quorum":1,"authority":[{"kind":"operator"}]}`

// Bounds of a response (The changes, Responding).
const (
	maxAnswerText    = 4096    // ext.MaxAnswerText
	maxRationale     = 2 << 10 // as encoded
	maxDecisionTries = 3       // a response retried against the run that holds it
	// maxReceiptWords bounds a response receipt's words as encoded
	// (cutReceiptWords), so that a response whose fields are within their
	// bounds always has a receipt within ledger.MaxDecisionReceipt, the
	// sum of its fields' encoded worst cases (#751).
	maxReceiptWords = 3 << 10
)

// The codes a decision's refusal names (DecisionError.Code), the routes'
// error codes (internal/api, PR-4).
const (
	CodeInvalid             = "invalid"
	CodeNotFound            = "not_found"
	CodeNotRunning          = "not_running"
	CodeArtifactUncommitted = "artifact_uncommitted"
	CodeDecisionConflict    = "decision_conflict"
	CodeDecisionLimit       = "decision_limit"
	CodeDecisionOpen        = "decision_open"
	CodeDecisionAnswered    = "decision_answered"
	CodeDecisionClosed      = "decision_closed"
	CodeStaleDecision       = "stale_decision"
	CodeStalePolicy         = "stale_policy"
	CodeResponseConflict    = "response_conflict"
	CodeNotHeld             = "not_held"
	CodeNotApprover         = "not_approver"
	CodeDecisionMoved       = "decision_moved"
)

// ErrDecision matches every DecisionError (errors.Is).
var ErrDecision = errors.New("decision refused")

// DecisionError is a decision's refusal: its code and its words, which say
// what a person or an agent does next.
type DecisionError struct {
	Code  string
	Words string
}

func (e *DecisionError) Error() string        { return e.Words }
func (e *DecisionError) Is(target error) bool { return target == ErrDecision }

func refuse(code, format string, args ...any) *DecisionError {
	return &DecisionError{Code: code, Words: fmt.Sprintf(format, args...)}
}

// DecisionOption is one of a request's alternatives.
type DecisionOption struct {
	Label     string `json:"label"`
	Tradeoffs string `json:"tradeoffs,omitempty"`
}

// DecisionSubject is the exact thing a decision is about: a commit, a
// candidate (a task's submitted result), an artifact (a file's blob at a
// commit) or a plan revision (a gate's).
type DecisionSubject struct {
	Kind   string `json:"kind"`
	Commit string `json:"commit,omitempty"`
	Run    string `json:"run,omitempty"`
	Task   string `json:"task,omitempty"`
	N      int    `json:"n,omitempty"`
	Path   string `json:"path,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
	Plan   string `json:"plan,omitempty"`
	Digest string `json:"digest,omitempty"`
}

// DecisionRequest is a request as an attempt's agent sends it.
type DecisionRequest struct {
	RequestID      string           `json:"requestId,omitempty"`
	Type           string           `json:"type"`
	Question       string           `json:"question"`
	Context        string           `json:"context,omitempty"`
	Options        []DecisionOption `json:"options,omitempty"`
	Recommendation *int             `json:"recommendation,omitempty"`
	Uncertainty    string           `json:"uncertainty,omitempty"`
	Authorizes     string           `json:"authorizes,omitempty"`
	Evidence       []string         `json:"evidence,omitempty"`
	Expertise      []string         `json:"expertise,omitempty"`
	Subject        *DecisionSubject `json:"subject,omitempty"`
	Supersedes     string           `json:"supersedes,omitempty"`
	// For is whom the decision is for (HM1): role:<responsibility> or
	// person:<name> of the run's crew as launched, "" for none.
	For string `json:"for,omitempty"`
	// Baseline is the evidence's baseline the server made at the request
	// (one {ref, seen} per evidence ref, in order: The changes, evidence),
	// never the requester's; nil for none.
	Baseline json.RawMessage `json:"-"`
}

// requestBody is a request as the ledger's request column keeps it.
type requestBody struct {
	Question       string           `json:"question"`
	Context        string           `json:"context,omitempty"`
	Options        []DecisionOption `json:"options,omitempty"`
	Recommendation *int             `json:"recommendation,omitempty"`
	Uncertainty    string           `json:"uncertainty,omitempty"`
	Authorizes     string           `json:"authorizes,omitempty"`
	Evidence       []string         `json:"evidence,omitempty"`
	Expertise      []string         `json:"expertise,omitempty"`
	Subject        *DecisionSubject `json:"subject"`
	Supersedes     string           `json:"supersedes,omitempty"`
	// For is whom it is for, resolved when it opened (HM1); omitted for
	// none, so a request without one is kept as before.
	For *DecisionFor `json:"for,omitempty"`
}

// Authority is what a response's principal authenticated as, which the
// policy checks: its grant (admin, or none), how (the workbench token, an
// identity provider's principal, a router's answer), the identity's
// subject, and the server process that accepted it (Engine.Boot), which
// RespondDecision sets: a caller's Boot is not read.
type Authority struct {
	Grant   string `json:"grant,omitempty"`
	Via     string `json:"via"`
	Subject string `json:"subject,omitempty"`
	Boot    string `json:"boot"`
	// A held answer's (ViaSync) alone, each omitted for every other
	// response (decisions_sync.go): the membership and the sign-in or
	// device it was made under, when (RFC 3339), its statement's SHA-256,
	// the provider's id of it and its fence.
	Membership      string `json:"membership,omitempty"`
	SignIn          string `json:"signIn,omitempty"`
	AppDevice       string `json:"appDevice,omitempty"`
	At              string `json:"at,omitempty"`
	StatementSHA256 string `json:"statementSha256,omitempty"`
	// RequestSHA256 is the request part's hash the door admitted the
	// answer against, which its recheck shows the provider again.
	RequestSHA256 string `json:"requestSha256,omitempty"`
	Held          string `json:"held,omitempty"`
	Fence         string `json:"fence,omitempty"`
}

// Response is a person's answer to a decision: an option's index, a text
// (a clarification's), or both, with a rationale, against the rev the
// person saw.
type Response struct {
	ResponseID  string `json:"responseId"`
	Choice      *int   `json:"choice,omitempty"`
	Text        string `json:"text,omitempty"`
	Rationale   string `json:"rationale,omitempty"`
	ExpectedRev int    `json:"expectedRev"`
	ByName      string `json:"byName,omitempty"`
	// Override is the operator's explicit answer in a router's policy's
	// place, where the policy allows one, its reason the rationale.
	Override bool `json:"override,omitempty"`
}

// ResponseReceipt is what a response gets, kept with it: accepted, or
// refused with its code and words. Repeat marks the receipt given before
// for the same response; Kept false a refusal past the decision's bound,
// which keeps no row and binds nothing.
//
// As the operator's read gives it (Engine.Decision), a counted approval
// that no longer counts (its sign-in's recheck refused it, or a restart
// found it unrechecked) reads Status refused, Code not_confirmed, with the
// server's words; the row as kept is not changed (decisions_quorum.go).
type ResponseReceipt struct {
	Decision  string    `json:"decision"`
	K         int       `json:"k,omitempty"`
	Status    string    `json:"status"`
	Code      string    `json:"code,omitempty"`
	Words     string    `json:"words"`
	Actor     string    `json:"actor"`
	ByName    string    `json:"byName,omitempty"`
	Choice    *int      `json:"choice,omitempty"`
	Text      string    `json:"text,omitempty"`
	Rationale string    `json:"rationale,omitempty"`
	At        time.Time `json:"at"`
	Rev       int       `json:"rev"`
	Repeat    bool      `json:"repeat,omitempty"`
	Kept      *bool     `json:"kept,omitempty"`
	// For is whom an accepted response answered for (HM1): the request's
	// for at the rev it was accepted at, beside Actor and ByName, who
	// answered.
	For *ReceiptFor `json:"for,omitempty"`
	// Under a router's policy (decisions_policy.go): Policy is local/1 and
	// PolicyWhy the router's why when the operator answered with the
	// policy not in force; Groups, Via and Ref the groups an eligible
	// answer counted for and how its subject is eligible; Override an
	// override's.
	Policy    string   `json:"policy,omitempty"`
	PolicyWhy string   `json:"policyWhy,omitempty"`
	Groups    []string `json:"groups,omitempty"`
	Via       string   `json:"via,omitempty"`
	Ref       string   `json:"ref,omitempty"`
	Override  bool     `json:"override,omitempty"`
}

// The ways an answer is applied (Application.How).
const (
	HowTyped     = "typed"
	HowTaskFile  = "task_file"
	HowReleased  = "released"
	HowCancelled = "cancelled"
	HowNoted     = "noted"
	// HowSelected is a comparison's selection applied (origin compare):
	// the selected candidate (Application.Selected), or None of these
	// (Application.None).
	HowSelected = "selected"
)

// Application is Yardmaster's receipt of an answer applied.
type Application struct {
	At        time.Time `json:"at"`
	By        string    `json:"by"`
	Run       string    `json:"run"`
	Task      string    `json:"task,omitempty"`
	Attempt   int       `json:"attempt,omitempty"`
	Response  int       `json:"response"`
	Validated bool      `json:"validated"`
	How       string    `json:"how"`
	Tasks     []string  `json:"tasks,omitempty"`
	Words     string    `json:"words"`
	// Selected is a selection's chosen candidate, None its None of these
	// (how selected): omitted for every other application.
	Selected *SettledCandidate `json:"selected,omitempty"`
	None     bool              `json:"none,omitempty"`
}

// DecisionAsker is an agent's decision's asking attempt, and whether it is
// live: the same run, task, attempt and session, the session not ended.
type DecisionAsker struct {
	Task    string `json:"task"`
	Attempt int    `json:"attempt"`
	Live    bool   `json:"live"`
}

// DecisionEntry is a row of a decision's history.
type DecisionEntry struct {
	Seq    int             `json:"seq"`
	At     time.Time       `json:"at"`
	Kind   string          `json:"kind"`
	By     string          `json:"by,omitempty"`
	Detail json.RawMessage `json:"detail,omitempty"`
}

// Decision is a decision as the engine and the routes report it.
type Decision struct {
	ID           string            `json:"id"`
	Run          string            `json:"run"`
	OpenedIn     string            `json:"openedIn"`
	Origin       string            `json:"origin"`
	Type         string            `json:"type"`
	Gate         string            `json:"gate,omitempty"`
	Asker        *DecisionAsker    `json:"asker,omitempty"`
	Member       string            `json:"member,omitempty"`
	Ticket       string            `json:"ticket,omitempty"`
	Plan         string            `json:"plan,omitempty"`
	PlanDigest   string            `json:"planDigest,omitempty"`
	RequestID    string            `json:"requestId,omitempty"`
	Request      json.RawMessage   `json:"request"`
	Evidence     json.RawMessage   `json:"evidence,omitempty"`
	Policy       json.RawMessage   `json:"policy"`
	State        string            `json:"state"`
	Rev          int               `json:"rev"`
	Why          string            `json:"why,omitempty"`
	SupersededBy string            `json:"supersededBy,omitempty"`
	Answer       string            `json:"answer,omitempty"` // the accepted response in words
	Responses    []ResponseReceipt `json:"responses,omitempty"`
	Applied      *Application      `json:"applied,omitempty"`
	History      []DecisionEntry   `json:"history,omitempty"`
	CreatedAt    time.Time         `json:"createdAt"`
	AnsweredAt   *time.Time        `json:"answeredAt,omitempty"`
	ClosedAt     *time.Time        `json:"closedAt,omitempty"`
	// Waiting says, while a held answer's recheck cannot be made yet (the
	// identity provider cannot say now), whose answer waits and why, at
	// most MaxWaitingWords bytes: the engine's view alone (decisionOf).
	Waiting string `json:"waiting,omitempty"`
}

// decision is an open or answered decision as a run holds it (run.decisions):
// what pump, the result's refusal, the application and the mirror read
// under e.mu. n is 0 until its opening commits.
type decision struct {
	n           int64
	origin, typ string
	gate        string
	t           *task    // the asking task (origin agent)
	a           *attempt // the asking attempt (origin agent)
	question    string
	options     []string // the labels
	state       string
	rev         int
	holds       []*task
	mirror      string // the id of the question that mirrors it in a's session
	answer      *accepted
	applying    bool
	// subject is what the decision is about (S1 to S4); openedAt when its
	// opening committed, which a done must come after to end its agent's
	// turn (turnEnded).
	subject  *DecisionSubject
	openedAt time.Time
	// delivery is how its applied answer's line went: delivery.typing
	// while it is queued or being typed, then entered, untyped or
	// uncertain; "" before. withdrawn is closed when the line must not go
	// in any more (a supersession: session.Submission.Withdrawn).
	// taskFiled says delivery.task_file is written.
	delivery  string
	withdrawn chan struct{}
	taskFiled bool
	// cands are a comparison's selection's options' candidates, in order,
	// nil for None of these (origin compare alone).
	cands []*SettledCandidate
	// spare says its policy holds a place for its replacement from its
	// opening (a record opened while the router routes policies: the
	// ledger's spare); own that it was opened in this run (the ledger's
	// run_id), so its voiding frees one of this run's decisions; voided
	// that its accepted answer was voided, counted once (decisionsHeld).
	spare, own, voided bool
	// replaced says it was superseded by its replacement (replaceDecision):
	// only so is it voided, as the ledger's voidedCond has it. counted
	// says an identity's counted approval of it is kept: an open decision
	// holds a place for its replacement then (the ledger's placeCond).
	replaced, counted bool
}

// accepted is a decision's accepted response, for its application.
type accepted struct {
	k                       int
	choice                  *int
	text, rationale, byName string
	actor                   string
	auth                    Authority
	forWho                  *ReceiptFor // whom it answered for (HM1)
	// groups are the groups of a router's policy an eligible answer
	// counted for: confirmed again before it is applied.
	groups []string
}

// id is the decision's id, "dr-<n>".
func (d *decision) id() string {
	if d.n == 0 {
		return "a decision"
	}
	return ledger.DecisionID(d.n)
}

// waits reports whether the decision is open, or answered and not applied.
func (d *decision) waits() bool {
	return d.state == ledger.DecisionOpen || d.state == ledger.DecisionAnswered
}

// decisionTx is a transaction's writer of decisions: ledger.Tx. A test's
// fake ledger that keeps none refuses every decision (errNoDecisions).
type decisionTx interface {
	OpenDecision(ledger.DecisionRow) (ledger.DecisionRow, bool, error)
	PutDecision(ledger.DecisionRow) error
	RouteFor(n int64, request string) error
	PutPolicy(n int64, policy string, rev int) (bool, error)
	Answer(n int64, run string, rev int) (bool, error)
	Respond(n int64, r ledger.ResponseRow) (ledger.Responded, error)
	History(n int64, h ledger.HistoryRow) (ledger.HistoryRow, bool, error)
	Operations(n int64) (int, error)
	Hold(run, task string, n int64) error
	Release(run, task string, n int64) (bool, error)
	Decision(n int64) (ledger.DecisionRow, bool, error)
	Record(n int64) (ledger.DecisionRecord, bool, error)
	Now() time.Time
}

// decisionReader is the ledger's read of a decision: ledger.Ledger's.
type decisionReader interface {
	Decision(ctx context.Context, n int64) (ledger.DecisionRecord, bool, error)
}

// requestReader is the ledger's read of a decision by its request id, and
// of one decision for one task: ledger.Ledger's.
type requestReader interface {
	DecisionByRequest(ctx context.Context, run, member, task, requestID string) (ledger.DecisionRow, bool, error)
	TaskDecision(ctx context.Context, n int64, run, task string) (ledger.DecisionRecord, bool, error)
}

var errNoDecisions = errors.New("the ledger keeps no decisions")

func decisionsOf(ltx LedgerTx) (decisionTx, error) {
	if dtx, ok := ltx.(decisionTx); ok {
		return dtx, nil
	}
	return nil, errNoDecisions
}

func (s sqlLedger) Decision(ctx context.Context, n int64) (ledger.DecisionRecord, bool, error) {
	return s.l.Decision(ctx, n)
}

func (s sqlLedger) DecisionByRequest(ctx context.Context, run, member, task, requestID string) (ledger.DecisionRow, bool, error) {
	return s.l.DecisionByRequest(ctx, run, member, task, requestID)
}

func (s sqlLedger) TaskDecision(ctx context.Context, n int64, run, task string) (ledger.DecisionRecord, bool, error) {
	return s.l.TaskDecision(ctx, n, run, task)
}

// readDecision reads decision n from the ledger.
func (e *Engine) readDecision(ctx context.Context, n int64) (ledger.DecisionRecord, bool, error) {
	dr, ok := e.ledger.(decisionReader)
	if !ok {
		return ledger.DecisionRecord{}, false, errNoDecisions
	}
	return dr.Decision(ctx, n)
}

// newBoot mints the id of this server process (Authority.Boot).
func newBoot() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// Boot is the id of this server process, minted at its start: an
// identity's response is applied only by the process that accepted it.
func (e *Engine) Boot() string { return e.boot }

// responseID is the shape of a response's, a command's and an operation's
// id: 1 to 32 of A-Z a-z 0-9 . _ ~ -.
var responseID = regexp.MustCompile(`^[A-Za-z0-9._~-]{1,32}$`)

// evidenceRef is the shape an evidence ref is checked for: a kind and what
// it names (Brakeman's ref syntax), no space or control character.
var evidenceRef = regexp.MustCompile(`^[a-z][a-z_]*:[^\s\x00-\x1f\x7f]+$`)

// holdWords is what a held task's reason says: the decisions it waits for.
func holdWords(t *task) string { return wordsOf(t.holds, (*decision).id) }

// wordsOf is holdWords for the holds given, each named by id.
func wordsOf(holds []*decision, id func(*decision) string) string {
	if len(holds) == 0 {
		return ""
	}
	ids := make([]string, 0, len(holds))
	for _, d := range holds {
		ids = append(ids, id(d))
	}
	if len(ids) == 1 {
		return "waits for decision " + ids[0]
	}
	return "waits for decisions " + strings.Join(ids, ", ")
}

// hold puts d's hold on t, in memory: a ready task says so. The caller
// holds e.mu, in a transaction whose rows hold it too.
func (r *run) hold(t *task, d *decision) {
	if !slices.Contains(t.holds, d) {
		t.holds = append(t.holds, d)
	}
	if !slices.Contains(d.holds, t) {
		d.holds = append(d.holds, t)
	}
	r.holdReason(t)
}

// release takes d's hold off t, in memory. The caller holds e.mu.
func (r *run) release(t *task, d *decision) {
	t.holds = slices.DeleteFunc(t.holds, func(x *decision) bool { return x == d })
	d.holds = slices.DeleteFunc(d.holds, func(x *task) bool { return x == t })
	r.holdReason(t)
}

// holdReason gives a ready task the words of its holds.
func (r *run) holdReason(t *task) {
	if t.state != ledger.TaskReady {
		return
	}
	if w := holdWords(t); w != t.reason {
		t.reason = w
		r.markTask(t)
	}
}

// heldRow is a ready task's row in a snapshot (snapshot.held) whose reason
// names a decision the ledger has not numbered yet: the commit that opens
// that decision writes the row again with its number (renumber). i is the
// row's index among the snapshot's tasks; ns the holds' numbers as the
// snapshot was taken, 0 for one not numbered; reason what the commit
// wrote, set once it has.
type heldRow struct {
	i      int
	holds  []*decision
	ns     []int64
	reason string
}

// unnumbered is t's heldRow as row i of a snapshot, ok when t is ready and
// one of its holds is not numbered yet. The caller holds e.mu.
func unnumbered(t *task, i int) (heldRow, bool) {
	if t.state != ledger.TaskReady || !slices.ContainsFunc(t.holds, func(d *decision) bool { return d.n == 0 }) {
		return heldRow{}, false
	}
	h := heldRow{i: i, holds: slices.Clone(t.holds)}
	for _, d := range t.holds {
		h.ns = append(h.ns, d.n)
	}
	return h, true
}

// opened records that the transaction under way opened d as decision n:
// the snapshot's held rows name it by n (renumber). Called in a
// transaction's writes, under txMu.
func (r *run) opened(d *decision, n int64) {
	if r.numbered != nil {
		r.numbered[d] = n
	}
}

// renumber writes the snapshot's held rows again, as the snapshot has
// them, their reasons naming the decisions the transaction opened by their
// numbers (numbered): the row is the task's newest, whatever change wrote
// it, so a carried change's opening never puts back a state a later change
// left (a task cancelled since). A row whose words do not change is not
// written again.
func (s *snapshot) renumber(ltx LedgerTx, numbered map[*decision]int64) error {
	for k := range s.held {
		h := &s.held[k]
		row := s.tasks[h.i]
		row.Reason = wordsOf(h.holds, func(d *decision) string {
			n := h.ns[slices.Index(h.holds, d)]
			if n == 0 {
				n = numbered[d]
			}
			if n == 0 {
				return "a decision"
			}
			return ledger.DecisionID(n)
		})
		h.reason = row.Reason
		if row.Reason == s.tasks[h.i].Reason {
			continue
		}
		if err := ltx.PutTask(row); err != nil {
			return err
		}
	}
	return nil
}

// written gives each held row's task, once the snapshot committed and its
// decisions have their numbers, the words its row was written with, or
// marks it for the next transaction when they are not its words now (its
// holds changed since, or it is no longer ready). The caller holds e.mu.
func (r *run) written(s snapshot) {
	for _, h := range s.held {
		t := s.ts[h.i]
		if t.state == ledger.TaskReady && h.reason != "" && holdWords(t) == h.reason {
			t.reason = h.reason
			continue
		}
		r.holdReason(t)
	}
}

// waitingDecision is a decision the attempt asked that is open, or
// answered and not applied, nil for none. The caller holds e.mu.
func (r *run) waitingDecision(a *attempt) *decision {
	for _, d := range r.decisions {
		if d.a == a && d.waits() {
			return d
		}
	}
	return nil
}

// decisionN is the run's decision n, nil when the run does not hold it.
func (r *run) decisionN(n int64) *decision {
	for _, d := range r.decisions {
		if d.n == n {
			return d
		}
	}
	return nil
}

// dropDecision takes d from the run's open and answered ones: the place an
// identity's answer held may be free now, so a gate found with no room is
// asked again at the next pump (regateLater).
func (r *run) dropDecision(d *decision) {
	r.decisions = slices.DeleteFunc(r.decisions, func(x *decision) bool { return x == d })
	r.dec.noRoom = false
	if d.state == ledger.DecisionSuperseded && d.spare && d.own && d.replaced && (d.answer != nil || d.counted) && !d.voided {
		// An accepted answer or counted approvals voided (the ledger's
		// voidedCond): the record no longer counts among the run's
		// decisions, its replacement in its place.
		d.voided = true
		r.dec.voided++
	}
}

// cleanRequest cleans a request and checks it against its bounds: the
// body the ledger keeps, less its subject, and the fingerprint of the
// request as sent.
func cleanRequest(req DecisionRequest) (requestBody, string, error) {
	sent, err := json.Marshal(req)
	if err != nil {
		return requestBody{}, "", refuse(CodeInvalid, "the request: %v", err)
	}
	sum := sha256.Sum256(sent)
	fp := hex.EncodeToString(sum[:])
	if req.RequestID != "" && !responseID.MatchString(req.RequestID) {
		return requestBody{}, "", refuse(CodeInvalid, "a request id is 1 to 32 of A-Z a-z 0-9 . _ ~ -")
	}
	switch req.Type {
	case ledger.DecisionClarification, ledger.DecisionApproval, ledger.DecisionAssignment:
	default:
		return requestBody{}, "", refuse(CodeInvalid, "a decision is a clarification, an approval or an assignment, not %q", req.Type)
	}
	b := requestBody{
		Question:       strings.TrimSpace(oneLine.Replace(cleanText(req.Question))),
		Context:        cleanText(req.Context),
		Recommendation: req.Recommendation,
		Uncertainty:    cleanText(req.Uncertainty),
		Authorizes:     cleanText(req.Authorizes),
		Supersedes:     req.Supersedes,
	}
	if n := utf8.RuneCountInString(b.Question); n < 1 || n > ledger.MaxDecisionQuestion {
		return requestBody{}, "", refuse(CodeInvalid, "the question is one line of 1 to %d characters", ledger.MaxDecisionQuestion)
	}
	if utf8.RuneCountInString(b.Context) > ledger.MaxDecisionContext {
		return requestBody{}, "", refuse(CodeInvalid, "the context is more than %d characters", ledger.MaxDecisionContext)
	}
	lo, hi := 0, ledger.MaxDecisionOptions
	switch req.Type {
	case ledger.DecisionApproval:
		lo = 2
	case ledger.DecisionAssignment:
		hi = 0
	}
	if len(req.Options) < lo || len(req.Options) > hi {
		article := "an" // an approval, an assignment
		if req.Type == ledger.DecisionClarification {
			article = "a"
		}
		return requestBody{}, "", refuse(CodeInvalid, "%s %s has %d to %d options, not %d", article, req.Type, lo, hi, len(req.Options))
	}
	for _, o := range req.Options {
		label := strings.TrimSpace(oneLine.Replace(cleanText(o.Label)))
		if n := utf8.RuneCountInString(label); n < 1 || n > ledger.MaxOptionLabel {
			return requestBody{}, "", refuse(CodeInvalid, "an option's label is one line of 1 to %d characters", ledger.MaxOptionLabel)
		}
		trade := cleanText(o.Tradeoffs)
		if len(trade) > ledger.MaxOptionTradeoffs {
			return requestBody{}, "", refuse(CodeInvalid, "an option's tradeoffs are more than %d bytes", ledger.MaxOptionTradeoffs)
		}
		b.Options = append(b.Options, DecisionOption{Label: label, Tradeoffs: trade})
	}
	if rec := b.Recommendation; rec != nil && (*rec < -1 || *rec >= len(b.Options)) {
		return requestBody{}, "", refuse(CodeInvalid, "the recommendation %d names no option", *rec)
	}
	if len(b.Uncertainty) > ledger.MaxDecisionUncertainty || len(b.Authorizes) > ledger.MaxDecisionAuthorizes {
		return requestBody{}, "", refuse(CodeInvalid, "the uncertainty and what a yes authorizes are at most %d bytes each", ledger.MaxDecisionAuthorizes)
	}
	if req.Type == ledger.DecisionApproval && b.Authorizes == "" {
		return requestBody{}, "", refuse(CodeInvalid, "an approval says what a yes authorizes")
	}
	if len(req.Evidence) > ledger.MaxDecisionEvidence {
		return requestBody{}, "", refuse(CodeInvalid, "%d evidence refs, more than %d", len(req.Evidence), ledger.MaxDecisionEvidence)
	}
	for _, ref := range req.Evidence {
		if len(ref) > ledger.MaxEvidenceRef || !evidenceRef.MatchString(ref) {
			return requestBody{}, "", refuse(CodeInvalid, "an evidence ref is a kind and what it names, at most %d bytes, not %q", ledger.MaxEvidenceRef, shortText(ref))
		}
		b.Evidence = append(b.Evidence, ref)
	}
	if len(req.Expertise) > ledger.MaxDecisionExpertise {
		return requestBody{}, "", refuse(CodeInvalid, "%d expertise labels, more than %d", len(req.Expertise), ledger.MaxDecisionExpertise)
	}
	for _, x := range req.Expertise {
		x = strings.TrimSpace(oneLine.Replace(cleanText(x)))
		if n := utf8.RuneCountInString(x); n < 1 || n > ledger.MaxExpertiseLabel {
			return requestBody{}, "", refuse(CodeInvalid, "an expertise label is 1 to %d characters", ledger.MaxExpertiseLabel)
		}
		b.Expertise = append(b.Expertise, x)
	}
	if b.Supersedes != "" {
		if _, ok := ledger.ParseDecisionID(b.Supersedes); !ok {
			return requestBody{}, "", refuse(CodeInvalid, "supersedes %q is not a decision's id", b.Supersedes)
		}
	}
	return b, fp, nil
}

// artifactPath cleans an artifact subject's path: relative to the
// worktree, inside it, and not Conductor's.
func artifactPath(p string) (string, error) {
	c := path.Clean(strings.ReplaceAll(p, "\\", "/"))
	if p == "" || path.IsAbs(c) || c == "." || c == ".." || strings.HasPrefix(c, "../") {
		return "", refuse(CodeInvalid, "an artifact's path is a file's, relative to the worktree, not %q", shortText(p))
	}
	if slices.Contains(strings.Split(c, "/"), taskDir) {
		return "", refuse(CodeInvalid, "an artifact's path is not Conductor's %s directory", taskDir)
	}
	return c, nil
}

// blobDigest is the SHA-256 of the blob path names at commit in the
// repository dir is in, read from its object store with git cat-file (an
// argv), never from a file in a working tree.
func blobDigest(ctx context.Context, dir, commit, p string) (string, error) {
	oid, err := blobOID(ctx, dir, commit, p)
	if err != nil {
		return "", err
	}
	return oidDigest(ctx, dir, commit, p, oid)
}

// blobOID is the object id of the blob p names at commit.
func blobOID(ctx context.Context, dir, commit, p string) (string, error) {
	oid, err := git(ctx, dir, "rev-parse", "--verify", "--quiet", commit+":"+p)
	if err != nil {
		return "", fmt.Errorf("%s cannot be read at %s: %w", p, short(commit), err)
	}
	oid = strings.TrimSpace(oid)
	if kind, err := git(ctx, dir, "cat-file", "-t", oid); err != nil || strings.TrimSpace(kind) != "blob" {
		return "", fmt.Errorf("%s at %s is not a file", p, short(commit))
	}
	return oid, nil
}

// oidDigest is the SHA-256 of blob oid (p's at commit), hashed as git
// writes it out (gitcli.RunTo): however large the file, the server holds
// no copy of it.
func oidDigest(ctx context.Context, dir, commit, p, oid string) (string, error) {
	h := sha256.New()
	if err := gitcli.RunTo(ctx, dir, h, "cat-file", "blob", oid); err != nil {
		return "", fmt.Errorf("%s cannot be read at %s: %w", p, short(commit), err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// asCommitted reports whether the worktree's file p is blob oid, compared
// through an index of its own (read-tree, add -u), as checkoutIntact
// compares a checkout: no flag of the worktree's index (assume-unchanged,
// skip-worktree) hides a change from it, as it hides one from git status.
func asCommitted(ctx context.Context, dir, commit, p, oid string) (bool, error) {
	f, err := os.CreateTemp("", "conductor-index-")
	if err != nil {
		return false, err
	}
	index := f.Name()
	f.Close()
	os.Remove(index) // git makes it
	defer os.Remove(index)
	env := map[string]string{"GIT_INDEX_FILE": index}
	if _, err := gitcli.RunEnv(ctx, dir, env, "read-tree", commit); err != nil {
		return false, err
	}
	if _, err := gitcli.RunEnv(ctx, dir, env, "add", "-u", "--", ":(literal)"+p); err != nil {
		return false, err
	}
	out, err := gitcli.RunEnv(ctx, dir, env, "ls-files", "-s", "-z", "--", ":(literal)"+p)
	if err != nil {
		return false, err
	}
	// "<mode> <oid> <stage>\t<path>\x00", none when the file is gone.
	fields := strings.Fields(strings.SplitN(out, "\t", 2)[0])
	return len(fields) == 3 && fields[1] == oid, nil
}

// subjectOf binds a request's subject: a commit (the attempt's HEAD,
// filled in when the request names none), an artifact (a file as committed
// at HEAD, its blob's digest, refused artifact_uncommitted when the
// worktree's file differs from it), or a candidate (a submitted result of
// the run). The caller does not hold e.mu.
func (e *Engine) subjectOf(ctx context.Context, r *run, worktree string, s *DecisionSubject) (*DecisionSubject, error) {
	if s == nil {
		s = &DecisionSubject{Kind: "commit"}
	}
	switch s.Kind {
	case "commit", "artifact":
	case "candidate":
		e.mu.Lock()
		defer e.mu.Unlock()
		if s.Run != r.id {
			return nil, refuse(CodeInvalid, "a candidate subject is a result of this run, %s", r.id)
		}
		t := r.task(s.Task)
		if t == nil {
			return nil, refuse(CodeInvalid, "the run has no task %q", s.Task)
		}
		for _, a := range t.attempts {
			if a.n == s.N && a.submitted != nil && a.result != "" && (s.Commit == a.result || len(s.Commit) >= 7 && strings.HasPrefix(a.result, s.Commit)) {
				return &DecisionSubject{Kind: "candidate", Run: r.id, Task: t.def.ID, N: a.n, Commit: a.result}, nil
			}
		}
		return nil, refuse(CodeInvalid, "attempt %d of %s submitted no result %s", s.N, s.Task, shortText(s.Commit))
	default:
		return nil, refuse(CodeInvalid, "a request's subject is a commit, a candidate or an artifact, not %q", s.Kind)
	}
	if worktree == "" {
		return nil, refuse(CodeNotRunning, "the attempt has no worktree yet")
	}
	head, err := headCommit(ctx, worktree)
	if err != nil || head == "" {
		return nil, refuse(CodeInvalid, "the worktree has no commit for the decision to be about")
	}
	if s.Kind == "commit" {
		if s.Commit != "" && s.Commit != head && !(len(s.Commit) >= 7 && strings.HasPrefix(head, s.Commit)) {
			return nil, refuse(CodeInvalid, "a commit subject is the attempt's HEAD, %s, not %s", short(head), shortText(s.Commit))
		}
		return &DecisionSubject{Kind: "commit", Commit: head}, nil
	}
	p, err := artifactPath(s.Path)
	if err != nil {
		return nil, err
	}
	status, err := git(ctx, worktree, "status", "--porcelain=v1", "--untracked-files=all", "--", ":(literal)"+p)
	if err != nil {
		return nil, refuse(CodeInvalid, "%s's status cannot be read: %v", p, err)
	}
	if strings.TrimSpace(status) != "" {
		return nil, refuse(CodeArtifactUncommitted, "%s has changes not committed: commit what you ask about, then ask", p)
	}
	oid, err := blobOID(ctx, worktree, head, p)
	if err != nil {
		return nil, refuse(CodeArtifactUncommitted, "%v: commit what you ask about, then ask", err)
	}
	if same, err := asCommitted(ctx, worktree, head, p, oid); err != nil {
		return nil, refuse(CodeInvalid, "%s cannot be compared with its commit: %v", p, err)
	} else if !same {
		return nil, refuse(CodeArtifactUncommitted, "%s differs from its blob at %s: commit what you ask about, then ask", p, short(head))
	}
	digest, err := oidDigest(ctx, worktree, head, p, oid)
	if err != nil {
		return nil, refuse(CodeArtifactUncommitted, "%v: commit what you ask about, then ask", err)
	}
	return &DecisionSubject{Kind: "artifact", Path: p, Commit: head, SHA256: digest}, nil
}

// decisionFailure is a decision's transaction's refusal by the ledger (a
// bound, a repeat's conflict, a shape), as a DecisionError; nil for an
// error that is the ledger's failure.
func decisionFailure(err error) *DecisionError {
	var de *DecisionError
	switch {
	case errors.As(err, &de):
		return de
	case errors.Is(err, ledger.ErrDecisionLimit):
		return refuse(CodeDecisionLimit, "%s", strings.TrimPrefix(err.Error(), "ledger: "))
	case errors.Is(err, ledger.ErrDecisionConflict):
		return refuse(CodeDecisionConflict, "%s", strings.TrimPrefix(err.Error(), "ledger: "))
	case errors.Is(err, ledger.ErrInvalidDecision), errors.Is(err, ledger.ErrTooLarge):
		return refuse(CodeInvalid, "%s", strings.TrimPrefix(err.Error(), "ledger: "))
	case errors.Is(err, errNoDecisions):
		return refuse(CodeInvalid, "%s", err.Error())
	}
	return nil
}

// repeatRequest aborts an opening whose request id was sent before: the
// decision is that one.
type repeatRequest struct{ n int64 }

func (repeatRequest) Error() string { return "the request was sent before" }

// historyDetail encodes a history row's detail within the ledger's bound
// (ledger.MaxHistoryDetail), whatever it holds: a change that hands its
// commit a row the ledger would refuse for its size has already changed
// the engine, and a refused commit carries its writes to every later one,
// which the same row then fails too (#636, review round 3). Past the
// bound, its longest strings and lists are cut, longest first, the detail
// marked "cut" (fitObject).
func historyDetail(v any) string {
	return fitJSON(v, ledger.MaxHistoryDetail)
}

// fitJSON encodes v, a JSON object, in at most limit bytes: as it is when it
// fits, else as fitObject cuts it. An unencodable v is "" (no detail).
func fitJSON(v any, limit int) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	if len(b) <= limit {
		return string(b)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return ""
	}
	return fitObject(m, len(b), limit)
}

// fitObject encodes m, whose encoding was size bytes, in at most limit: the
// longest of its strings and lists cut first (a string to what fits, with
// "…"; a list by its last elements), m["cut"] true, until it fits; when
// nothing is left to cut, only its size, which always fits.
func fitObject(m map[string]any, size, limit int) string {
	m["cut"] = true
	for range 64 {
		b, err := json.Marshal(m)
		if err != nil {
			break
		}
		if len(b) <= limit {
			return string(b)
		}
		over := len(b) - limit
		key, longest := "", 0
		for k, v := range m {
			n := 0
			switch v := v.(type) {
			case string:
				if len(v) > len("…") {
					n = len(v)
				}
			case []any:
				if len(v) > 0 {
					vb, _ := json.Marshal(v)
					n = len(vb)
				}
			}
			if n > longest || n == longest && n > 0 && k < key {
				key, longest = k, n
			}
		}
		if longest == 0 {
			break
		}
		switch v := m[key].(type) {
		case string:
			keep := max(len(v)-over-8, 0)
			for keep > 0 && !utf8.RuneStart(v[keep]) {
				keep--
			}
			m[key] = v[:keep] + "…"
		case []any:
			m[key] = v[:len(v)/2]
		}
	}
	b, _ := json.Marshal(map[string]any{"cut": true, "oversized": size})
	return string(b)
}

// routedOperator is the routed row of a decision opened under local/1.
var routedOperator = historyDetail(map[string]any{"to": []map[string]string{{"kind": "operator"}}, "rule": "local/1: the operator answers", "by": "policy"})

// DecisionSent answers the decision a request names when the attempt's
// member sent its request id before (sent true): that decision as it is
// now, or decision_conflict for another body. The server asks it before
// it resolves the request's evidence again (internal/api), so a request
// sent again after a lost reply answers its decision whatever its
// evidence has become. sent false for a request not sent before, or one
// that is not a request (RequestDecision refuses it).
func (e *Engine) DecisionSent(ctx context.Context, sessionID string, req DecisionRequest) (Decision, bool, error) {
	r, a, err := e.attemptOf(sessionID)
	if err != nil {
		return Decision{}, false, nil
	}
	_, fp, err := cleanRequest(req)
	if err != nil {
		return Decision{}, false, nil
	}
	return e.requestSent(ctx, r, a, req.RequestID, fp)
}

// RequestDecision opens a decision that the session's attempt asks
// (docs/plans/decisions.md, Opening): the attempt must be running; the
// request is cleaned and checked against its bounds, its subject bound
// (subjectOf); one transaction writes the decision's row, its opened and
// routed history, the hold of the asking task, a superseded request's
// supersession (made final before the opening, so its place among the
// bounds is this one's; its hold moved to this one) and the run's event. A request
// id the attempt's member sent before answers that decision (created
// false), or decision_conflict for another body, before anything that may
// have changed since it was first sent is checked again (the attempt
// running, the decision it supersedes, its subject). After the commit, and
// never before it, the session's question mirrors the decision, on the
// attempt's askMu; the reply does not wait for it.
func (e *Engine) RequestDecision(ctx context.Context, sessionID string, req DecisionRequest) (Decision, bool, error) {
	r, a, err := e.attemptOf(sessionID)
	if err != nil {
		return Decision{}, false, err
	}
	body, fp, err := cleanRequest(req)
	if err != nil {
		return Decision{}, false, err
	}
	if dec, ok, err := e.requestSent(ctx, r, a, req.RequestID, fp); ok || err != nil {
		return dec, false, err
	}
	e.mu.Lock()
	running := a.closedAt.IsZero() && a.state == ledger.AttemptRunning && !r.stopping
	worktree := a.worktree
	e.mu.Unlock()
	if !running {
		return Decision{}, false, refuse(CodeNotRunning, "the attempt is not running: a decision is asked while it runs")
	}
	if body.Subject, err = e.subjectOf(ctx, r, worktree, req.Subject); err != nil {
		return Decision{}, false, err
	}
	// Whom it is for, resolved in the run's crew as launched (HM1), kept
	// in the request the opening writes.
	if body.For, err = r.resolveFor(req.For); err != nil {
		return Decision{}, false, err
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return Decision{}, false, err
	}
	if len(raw) > ledger.MaxDecisionRequest {
		return Decision{}, false, refuse(CodeInvalid, "the request is %d bytes as kept, more than %d", len(raw), ledger.MaxDecisionRequest)
	}
	baseline := "[]"
	if len(req.Baseline) > 0 {
		baseline = string(req.Baseline)
	}
	var supN int64
	if body.Supersedes != "" {
		supN, _ = ledger.ParseDecisionID(body.Supersedes)
	}
	var (
		d, sup  *decision
		opened  int64
		refused *DecisionError
	)
	err = e.transact(ctx, r, func() tx {
		if !a.closedAt.IsZero() || a.state != ledger.AttemptRunning || r.stopping {
			refused = refuse(CodeNotRunning, "the attempt is not running: a decision is asked while it runs")
			return tx{}
		}
		if supN != 0 {
			sup = r.decisionN(supN)
			if sup == nil || sup.origin != ledger.OriginAgent || sup.t != a.t || sup.state != ledger.DecisionOpen {
				sup = nil
				refused = refuse(CodeInvalid, "supersedes names %s, which is no open decision of task %s", body.Supersedes, a.t.def.ID)
				return tx{}
			}
		}
		t := a.t
		d = &decision{origin: ledger.OriginAgent, typ: req.Type, t: t, a: a, question: body.Question, state: ledger.DecisionOpen, rev: 1, subject: body.Subject, spare: e.RoutesPolicies(), own: true}
		for _, o := range body.Options {
			d.options = append(d.options, o.Label)
		}
		r.decisions = append(r.decisions, d)
		r.hold(t, d)
		if sup != nil {
			sup.state = ledger.DecisionSuperseded
			r.dropDecision(sup)
			r.release(t, sup)
		}
		row := ledger.DecisionRow{Origin: ledger.OriginAgent, Type: req.Type, TaskID: t.def.ID, Attempt: a.n, SessionID: a.sessionID, Member: a.m.def.Name,
			RequestID: req.RequestID, Fingerprint: fp, Request: string(raw), Evidence: baseline, Policy: e.openingPolicy(ledger.OriginAgent)}
		if r.pkg != nil {
			row.Ticket, row.Plan, row.PlanDigest = r.pkg.p.Ticket.ID, r.pkg.p.Plan.ID, r.pkg.p.Plan.Digest
		}
		supRev := 0
		if sup != nil {
			supRev = sup.rev
		}
		by := a.m.def.Name
		return tx{more: func(ltx LedgerTx) error {
			dtx, err := decisionsOf(ltx)
			if err != nil {
				return err
			}
			// The decision it supersedes final first: its place among the
			// bounds is the new one's, as a replacement's is (Tx.OpenDecision),
			// so a request that takes an open decision's place at the
			// attempt's or the run's bound opens (#635, review round 2).
			var prior ledger.DecisionRow
			if supN != 0 {
				var ok bool
				if prior, ok, err = dtx.Decision(supN); err != nil {
					return err
				}
				if !ok || prior.State != ledger.DecisionOpen || prior.CurrentRun != r.id || prior.Origin != ledger.OriginAgent || prior.TaskID != t.def.ID {
					// A request sent before answers its decision first, as it
					// did when the opening came first; anything this opened
					// is rolled back with the refusal.
					if got, created, err := dtx.OpenDecision(row); err == nil && !created {
						return repeatRequest{got.N}
					}
					return refuse(CodeInvalid, "supersedes names %s, which is no open decision of task %s", body.Supersedes, t.def.ID)
				}
				prior.State, prior.Rev, prior.Why = ledger.DecisionSuperseded, max(prior.Rev, supRev)+1, "a newer request of "+t.def.ID+" takes its place"
				if err := dtx.PutDecision(prior); err != nil {
					return err
				}
			}
			got, created, err := dtx.OpenDecision(row)
			if err != nil {
				return err
			}
			if !created {
				return repeatRequest{got.N}
			}
			opened = got.N
			r.opened(d, got.N)
			if _, _, err := dtx.History(got.N, ledger.HistoryRow{Kind: ledger.HistoryOpened, By: by, Detail: historyDetail(map[string]any{"task": t.def.ID, "attempt": a.n})}); err != nil {
				return err
			}
			if _, _, err := dtx.History(got.N, ledger.HistoryRow{Kind: ledger.HistoryRouted, By: policyLocal, Detail: routedDetail(body.For)}); err != nil {
				return err
			}
			if err := dtx.Hold(r.id, t.def.ID, got.N); err != nil {
				return err
			}
			if err := ltx.Event("decision.opened", map[string]any{"decision": got.ID(), "origin": ledger.OriginAgent, "type": req.Type, "task": t.def.ID, "attempt": a.n}); err != nil {
				return err
			}
			if supN == 0 {
				return nil
			}
			why := fmt.Sprintf("%s takes its place", got.ID())
			prior.Why, prior.SupersededBy = why, got.ID()
			if err := dtx.PutDecision(prior); err != nil {
				return err
			}
			if _, _, err := dtx.History(supN, ledger.HistoryRow{Kind: ledger.HistorySuperseded, By: by, Detail: historyDetail(map[string]any{"by": got.ID(), "why": why})}); err != nil {
				return err
			}
			if _, err := dtx.Release(r.id, t.def.ID, supN); err != nil {
				return err
			}
			return ltx.Event("decision.superseded", map[string]any{"decision": prior.ID(), "by": got.ID(), "task": t.def.ID})
		}, done: func() {
			d.n, d.openedAt = opened, time.Now().UTC()
			r.dec.opened++
			r.holdReason(t)
			r.note(session.ActivityStatus, "task %s: attempt %d asks decision %s: %s", t.def.ID, a.n, d.id(), shortText(d.question))
		}}
	}, func() {
		if d != nil {
			r.dropDecision(d)
			r.release(a.t, d)
		}
		if sup != nil {
			sup.state = ledger.DecisionOpen
			r.decisions = append(r.decisions, sup)
			r.hold(a.t, sup)
		}
	})
	if refused != nil {
		// The same request sent twice at once: the other one's commit is
		// its decision.
		if dec, ok, err := e.requestSent(ctx, r, a, req.RequestID, fp); ok || err != nil {
			return dec, false, err
		}
		return Decision{}, false, refused
	}
	var repeat repeatRequest
	switch {
	case errors.As(err, &repeat):
		dec, err := e.Decision(ctx, ledger.DecisionID(repeat.n))
		return dec, false, err
	case err != nil:
		if de := decisionFailure(err); de != nil {
			return Decision{}, false, de
		}
		e.afterTransact(r, err)
		return Decision{}, false, err
	}
	if sup != nil {
		e.withdrawMirror(a, sup)
	}
	go e.askMirror(r, a, d)
	dec, err := e.Decision(ctx, ledger.DecisionID(opened))
	return dec, true, err
}

// requestSent is the decision the attempt's member opened in r for the
// attempt's task under request id, read from the ledger (ok), refused
// decision_conflict when it was sent with another body (fp the
// fingerprint of this one's); not ok for none, or no request id. The task
// is part of the key the ledger looks it up by (DecisionByRequest), so
// another task's request under the same id is none.
func (e *Engine) requestSent(ctx context.Context, r *run, a *attempt, id, fp string) (Decision, bool, error) {
	rr, can := e.ledger.(requestReader)
	if id == "" || !can {
		return Decision{}, false, nil
	}
	row, ok, err := rr.DecisionByRequest(ctx, r.id, a.m.def.Name, a.t.def.ID, id)
	if err != nil || !ok {
		return Decision{}, false, err
	}
	if row.Fingerprint != fp {
		return Decision{}, true, refuse(CodeDecisionConflict, "request %s was sent before with another body, as %s", id, row.ID())
	}
	dec, err := e.Decision(ctx, row.ID())
	return dec, true, err
}

// askMirror puts the decision's question to the asking attempt's session
// as its agent's own (session.Local.TryAskDecision), on the attempt's
// askMu: the decision is read as open before the ask and again after it,
// and one answered, superseded or cancelled meanwhile withdraws the
// question at once by its id. The question's id is kept on the decision,
// for its application and its withdrawal. A decision the attempt opened
// after this one and still open is asked instead (only the newest's
// mirror shows): asks that take askMu out of their order never put an
// older question back over it.
func (e *Engine) askMirror(r *run, a *attempt, d *decision) {
	a.askMu.Lock()
	defer a.askMu.Unlock()
	e.mu.Lock()
	open := d.state == ledger.DecisionOpen && a.closedAt.IsZero()
	sid, id, question, n := a.sessionID, d.id(), d.question, d.n
	e.mu.Unlock()
	if !open {
		return
	}
	if e.beforeMirror != nil {
		// Read as open, before the ask: a test holds it here while the
		// decision is answered or superseded.
		e.beforeMirror(n)
	}
	e.mu.Lock()
	newer := r.newerOpen(a, d)
	e.mu.Unlock()
	if newer {
		// A newer decision's ask follows on askMu, or came first: its
		// question is the one that shows.
		return
	}
	l, ok := e.lookup(sid)
	if !ok {
		return
	}
	ask := l.TryAskDecision
	if e.tryAsk != nil {
		ask = func(id, question string) (string, error) { return e.tryAsk(l, id, question) }
	}
	q, err := ask(id, question)
	if err != nil || q == "" {
		return
	}
	e.mu.Lock()
	still := d.state == ledger.DecisionOpen && a.closedAt.IsZero()
	if still {
		d.mirror = q
	}
	e.mu.Unlock()
	if !still {
		l.WithdrawQuestion(q)
	}
}

// newerOpen reports whether the attempt asked a decision after d that is
// open and numbered: their numbers are their openings' order, which no
// change of r.decisions moves (a supersession refused puts its target
// back last, #635, review round 2). One not numbered yet is not counted:
// its ask follows its commit, and a commit refused never asks it. d is
// numbered (its ask follows its commit). The caller holds e.mu.
func (r *run) newerOpen(a *attempt, d *decision) bool {
	return slices.ContainsFunc(r.decisions, func(x *decision) bool {
		return x != d && x.a == a && x.state == ledger.DecisionOpen && x.n > d.n
	})
}

// withdrawMirror takes away the question that mirrors d, if one was put
// up, on the asking attempt's askMu: after any ask under way.
func (e *Engine) withdrawMirror(a *attempt, d *decision) {
	if a == nil {
		return
	}
	go func() {
		a.askMu.Lock()
		defer a.askMu.Unlock()
		e.mu.Lock()
		q, sid := d.mirror, a.sessionID
		d.mirror = ""
		e.mu.Unlock()
		if q == "" {
			return
		}
		if l, ok := e.lookup(sid); ok {
			l.WithdrawQuestion(q)
		}
	}()
}

// gate is a plan decision's opening, in a run's first transaction.
type gate struct {
	d   *decision
	row ledger.DecisionRow
	pd  PackageDecision
	who *DecisionFor // whom it is for, resolved at the opening (HM1)
}

// openGates opens one decision per decision the run's launch package
// names (a gate: origin plan, its plan decision's id, the plan revision as
// its subject, an approval's options Approve and Reject), each holding
// every task its before names, in the run's first transaction: so no
// attempt of a held task is reserved before its hold exists (O2). It
// returns the transaction's part and its undo; nothing for a run launched
// without a ticket (Owner decisions, 6). The caller holds e.mu, in that
// transaction's change.
func (e *Engine) openGates(r *run) (tx, func()) {
	if r.pkg == nil || len(r.pkg.p.Decisions) == 0 {
		return tx{}, func() {}
	}
	p := r.pkg.p
	var gates []*gate
	// The run's gates' requirements, none released yet (I14).
	r.dec.gates = map[string]bool{}
	for _, pd := range p.Decisions {
		r.dec.gates[pd.ID] = false
		typ, body := gateRequest(p, pd)
		body.For = r.gateFor(pd)
		raw, _ := json.Marshal(body)
		sum := sha256.Sum256(raw)
		d := &decision{origin: ledger.OriginPlan, typ: typ, gate: pd.ID, question: body.Question, state: ledger.DecisionOpen, rev: 1, subject: body.Subject, spare: e.RoutesPolicies(), own: true}
		for _, o := range body.Options {
			d.options = append(d.options, o.Label)
		}
		g := &gate{who: body.For, d: d, pd: pd, row: ledger.DecisionRow{Origin: ledger.OriginPlan, Type: typ, Gate: pd.ID, Ticket: p.Ticket.ID, Plan: p.Plan.ID, PlanDigest: p.Plan.Digest,
			Fingerprint: hex.EncodeToString(sum[:]), Request: string(raw), Policy: e.openingPolicy(ledger.OriginPlan)}}
		r.decisions = append(r.decisions, d)
		for _, id := range pd.Before {
			if t := r.task(id); t != nil {
				r.hold(t, d)
			}
		}
		gates = append(gates, g)
	}
	opened := make([]int64, len(gates))
	out := tx{last: func(ltx LedgerTx) error {
		dtx, err := decisionsOf(ltx)
		if err != nil {
			return err
		}
		for i, g := range gates {
			got, _, err := dtx.OpenDecision(g.row)
			if err != nil {
				return err
			}
			opened[i] = got.N
			r.opened(g.d, got.N)
			if _, _, err := dtx.History(got.N, ledger.HistoryRow{Kind: ledger.HistoryOpened, By: "plan", Detail: historyDetail(map[string]any{"gate": g.pd.ID, "before": g.pd.Before})}); err != nil {
				return err
			}
			if _, _, err := dtx.History(got.N, ledger.HistoryRow{Kind: ledger.HistoryRouted, By: policyLocal, Detail: routedDetail(g.who)}); err != nil {
				return err
			}
			for _, t := range g.d.holds {
				if err := dtx.Hold(r.id, t.def.ID, got.N); err != nil {
					return err
				}
			}
			if err := ltx.Event("decision.opened", map[string]any{"decision": got.ID(), "origin": ledger.OriginPlan, "type": g.row.Type, "gate": g.pd.ID, "before": g.pd.Before}); err != nil {
				return err
			}
		}
		// The held tasks' rows name their gates by number (renumber).
		return nil
	}, done: func() {
		r.dec.opened += len(gates)
		for i, g := range gates {
			g.d.n = opened[i]
		}
	}}
	undo := func() {
		r.dec.gates = nil
		for _, g := range gates {
			for _, t := range slices.Clone(g.d.holds) {
				r.release(t, g.d)
			}
			r.dropDecision(g.d)
		}
	}
	return out, undo
}

// Decision reads decision id through the ledger, with the asking attempt's
// liveness from the engine.
func (e *Engine) Decision(ctx context.Context, id string) (Decision, error) {
	n, ok := ledger.ParseDecisionID(id)
	if !ok {
		return Decision{}, refuse(CodeNotFound, "%q is not a decision's id", shortText(id))
	}
	rec, ok, err := e.readDecision(ctx, n)
	if err != nil {
		return Decision{}, err
	}
	if !ok {
		return Decision{}, refuse(CodeNotFound, "no decision %s", id)
	}
	return e.decisionOf(rec), nil
}

// TaskDecision reads decision id for the session's attempt: one of its
// task's in the run that holds the attempt (asked by the task, or holding
// it), read whole in the one read that judges it so (the ledger's
// TaskDecision). Another task's decision is refused not_found in the
// words of an id no decision has.
func (e *Engine) TaskDecision(ctx context.Context, sessionID, id string) (Decision, error) {
	r, a, err := e.attemptOf(sessionID)
	if err != nil {
		return Decision{}, err
	}
	n, ok := ledger.ParseDecisionID(id)
	if !ok {
		return Decision{}, refuse(CodeNotFound, "%q is not a decision's id", shortText(id))
	}
	rr, can := e.ledger.(requestReader)
	if !can {
		return Decision{}, errNoDecisions
	}
	rec, ok, err := rr.TaskDecision(ctx, n, r.id, a.t.def.ID)
	if err != nil {
		return Decision{}, err
	}
	if !ok {
		return Decision{}, refuse(CodeNotFound, "no decision %s of task %s", id, a.t.def.ID)
	}
	return e.decisionOf(rec), nil
}

// decisionOf is a decision's record as the engine reports it: DecisionOf,
// with the asking attempt's liveness, which only the engine knows.
func (e *Engine) decisionOf(rec ledger.DecisionRecord) Decision {
	d := DecisionOf(rec)
	// A counted approval that no longer counts reads so (decisions_quorum.go).
	stands := CountedStands(rec, e.boot, e.CountedPending)
	for i, rc := range d.Responses {
		if rc.Status == ledger.ResponseCounted && !stands(rc.K) {
			d.Responses[i] = voidedReceipt(rec, rc)
		}
	}
	if d.Asker != nil {
		d.Asker.Live = e.AskerLive(rec.DecisionRow)
	}
	if rec.State == ledger.DecisionAnswered {
		d.Waiting = e.recheckWaiting(rec)
	}
	return d
}

// DecisionOf is a decision's record as the routes report it, read from
// the ledger's rows alone: its asking attempt never said live (the
// engine's decisionOf knows that). The history's indexer reads a decision
// through it, so the index shows what DR1 serves and adds no field to it.
func DecisionOf(rec ledger.DecisionRecord) Decision {
	d := Decision{ID: rec.ID(), Run: rec.CurrentRun, OpenedIn: rec.RunID, Origin: rec.Origin, Type: rec.Type, Gate: rec.Gate, Member: rec.Member,
		Ticket: rec.Ticket, Plan: rec.Plan, PlanDigest: rec.PlanDigest, RequestID: rec.RequestID, Request: json.RawMessage(rec.Request),
		Policy: json.RawMessage(rec.Policy), State: rec.State, Rev: rec.Rev, Why: rec.Why, SupersededBy: rec.SupersededBy, CreatedAt: rec.CreatedAt}
	if rec.Evidence != "" && rec.Evidence != "[]" {
		d.Evidence = json.RawMessage(rec.Evidence)
	}
	if !rec.AnsweredAt.IsZero() {
		at := rec.AnsweredAt
		d.AnsweredAt = &at
	}
	d.Answer, _, _ = answerOf(rec)
	if !rec.ClosedAt.IsZero() {
		at := rec.ClosedAt
		d.ClosedAt = &at
	}
	if rec.Applied != "" {
		var app Application
		if json.Unmarshal([]byte(rec.Applied), &app) == nil {
			d.Applied = &app
		}
	}
	for _, rr := range rec.Responses {
		var rc ResponseReceipt
		if json.Unmarshal([]byte(rr.Receipt), &rc) == nil {
			// The receipt is kept as made before its row was numbered;
			// its number and its actor are the row's, which the ledger
			// requires.
			rc.K, rc.Actor = rr.K, rr.Actor
			d.Responses = append(d.Responses, rc)
		}
	}
	for _, h := range rec.History {
		entry := DecisionEntry{Seq: h.Seq, At: h.At, Kind: h.Kind, By: h.By}
		if h.Detail != "" {
			entry.Detail = json.RawMessage(h.Detail)
		}
		d.History = append(d.History, entry)
	}
	if rec.Origin == ledger.OriginAgent {
		d.Asker = &DecisionAsker{Task: rec.TaskID, Attempt: rec.Attempt}
	}
	return d
}

// DecisionOf is the record rec, read whole once, as Decision reports it:
// for a reader that has judged that read (a decision link's scope) and
// must report the same, not a read made after it.
func (e *Engine) DecisionOf(rec ledger.DecisionRecord) Decision { return e.decisionOf(rec) }

// AskerLive says whether an agent's decision's asking attempt is its
// task's active one, in the session that asked, and that session lives:
// the one a request for more information reaches (Decision's
// Asker.Live). False for a plan's.
func (e *Engine) AskerLive(row ledger.DecisionRow) bool {
	if row.Origin != ledger.OriginAgent {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if r := e.runs[row.CurrentRun]; r != nil {
		if t := r.task(row.TaskID); t != nil {
			if a := t.active(); a != nil && a.n == row.Attempt && a.sessionID == row.SessionID && e.sessionLive(a.sessionID) {
				return true
			}
		}
	}
	return false
}

// sessionLive reports whether the session is the server's and has not
// ended.
func (e *Engine) sessionLive(id string) bool {
	if id == "" {
		return false
	}
	l, ok := e.lookup(id)
	return ok && !isClosed(l.Ended())
}

// fingerprintOf is the SHA-256 of a body as sent.
func fingerprintOf(v any) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// checkResponse refuses a response that is not of its shape (invalid, no
// row): its id, its text, rationale and name UTF-8 as sent (so the
// fingerprint of the body as sent tells every two bodies apart:
// RespondDecision), its text and rationale within their bounds, cleaned.
func checkResponse(resp Response) (Response, error) {
	if !responseID.MatchString(resp.ResponseID) {
		return resp, refuse(CodeInvalid, "a response id is 1 to 32 of A-Z a-z 0-9 . _ ~ -")
	}
	if !utf8.ValidString(resp.Text) || !utf8.ValidString(resp.Rationale) || !utf8.ValidString(resp.ByName) {
		return resp, refuse(CodeInvalid, "a response's text, rationale and name are UTF-8")
	}
	resp.Text = cleanText(resp.Text)
	resp.Rationale = cleanText(resp.Rationale)
	resp.ByName = strings.TrimSpace(oneLine.Replace(cleanText(resp.ByName)))
	if len(resp.Text) > maxAnswerText {
		return resp, refuse(CodeInvalid, "an answer's text is at most %d bytes", maxAnswerText)
	}
	if b, _ := json.Marshal(resp.Rationale); len(b) > maxRationale {
		return resp, refuse(CodeInvalid, "a rationale is at most %d bytes as encoded", maxRationale)
	}
	if utf8.RuneCountInString(resp.ByName) > 64 {
		resp.ByName = string([]rune(resp.ByName)[:64])
	}
	if resp.Choice != nil && *resp.Choice < 0 || resp.ExpectedRev < 1 {
		return resp, refuse(CodeInvalid, "a response names an option's index and the rev it answers")
	}
	return resp, nil
}

// answerFits refuses an answer that does not fit the decision's type
// (invalid, no row): an approval and an assignment take a choice, a
// clarification a choice or a text or both.
func answerFits(typ string, options int, resp Response) error {
	if resp.Choice != nil && *resp.Choice >= options {
		return refuse(CodeInvalid, "choice %d names no option of the %d", *resp.Choice, options)
	}
	switch typ {
	case ledger.DecisionApproval, ledger.DecisionAssignment:
		if resp.Choice == nil {
			return refuse(CodeInvalid, "this %s is answered with a choice", typ)
		}
	default:
		if resp.Choice == nil && resp.Text == "" {
			return refuse(CodeInvalid, "a clarification is answered with a choice or a text")
		}
	}
	return nil
}

// DecisionOptions is a decision's options' labels by its type and its
// request as the ledger keeps it, in order (a response's choice indexes
// them): optionsOf.
func DecisionOptions(typ, request string) []string { return optionsOf(typ, request) }

// optionsOf is the labels of a decision's options as its request keeps
// them: an assignment's two fixed answers.
func optionsOf(typ, request string) []string {
	if typ == ledger.DecisionAssignment {
		return []string{"Done", "Not done"}
	}
	var b requestBody
	_ = json.Unmarshal([]byte(request), &b)
	out := make([]string, 0, len(b.Options))
	for _, o := range b.Options {
		out = append(out, o.Label)
	}
	return out
}

// membership is what the engine knows of a held run's asking attempt, for
// a response's recheck: whether the asking task is a task of the run and
// the attempt one a withdrawal did not take back.
type membership struct {
	known, member bool
}

// respond is a response's transaction (Responding, 1 to 3): the repeat,
// the rechecks, the row and its receipt, and, accepted, the decision
// answered by the conditional Tx.Answer. moved says the decision is held
// by another run than run now: nothing was written.
type respondOutcome struct {
	receipt  ResponseReceipt
	accepted bool
	moved    bool
	// unheld says the run stopped between RespondDecision's choice of it
	// and its transaction: nothing was written, and the response is
	// chosen again as one to a run not held.
	unheld  bool
	refusal *DecisionError
	rev     int
	// counted says the response was kept counted: the decision stays open.
	counted bool
}

func respondTx(ltx LedgerTx, run string, n int64, resp Response, actor string, auth Authority, authRaw, fp string, mem membership, moved string, pol policyIn, out *respondOutcome) error {
	dtx, err := decisionsOf(ltx)
	if err != nil {
		return err
	}
	// The record as this transaction judges it: a refusal's words (who
	// answered first, what changed since the rev read) are its, never a
	// read made before another response committed (#635, review round 2).
	rec, ok, err := dtx.Record(n)
	if err != nil {
		return err
	}
	d := rec.DecisionRow
	if !ok {
		return refuse(CodeNotFound, "no decision %s", ledger.DecisionID(n))
	}
	// A response sent before is answered from its saved row first, before
	// any recheck or receipt of this send is made (#635, review round 3):
	// see replayed.
	if rc, found, err := replayed(rec, actor, resp.ResponseID, fp); found {
		if err != nil {
			return err
		}
		out.receipt, out.accepted, out.rev = rc, rc.Status == "accepted", d.Rev
		if rc.Code != "" {
			out.refusal = refuse(rc.Code, "%s", rc.Words)
		}
		return nil
	}
	if d.CurrentRun != run {
		out.moved = true
		return nil
	}
	id := d.ID()
	if resp.ExpectedRev > d.Rev {
		return refuse(CodeInvalid, "%s is at rev %d: no rev %d has been read", id, d.Rev, resp.ExpectedRev)
	}
	options := optionsOf(d.Type, d.Request)
	if auth.Via != ViaRouter {
		// A router's answer is refused (not_approver, below) and kept
		// whatever its shape: a line to an approval too (Owner decisions,
		// 8; #638, review round 1).
		if err := answerFits(d.Type, len(options), resp); err != nil {
			return err
		}
	}
	rc := ResponseReceipt{Decision: id, Actor: actor, ByName: resp.ByName, Choice: resp.Choice, Text: resp.Text, Rationale: resp.Rationale, At: dtx.Now(), Rev: d.Rev}
	var policy struct {
		Revision string `json:"revision"`
	}
	_ = json.Unmarshal([]byte(d.Policy), &policy)
	who := Admittee{Grants: []string{auth.Grant}, Via: auth.Via, Subject: auth.Subject}
	// A decision no longer open (answered, applied, superseded, closed) is
	// answered by nobody under any policy: its state is said first, by
	// DR1's checks below, as on a server with no router, whatever its
	// router's policy or a held answer's rule would say (#1063). For an
	// open one, a held answer is refused, kept, where it is never taken
	// (decisions_sync.go); else a router's policy judges first
	// (decisions_policy.go): an unkept refusal is answered as an error, a
	// kept one in rc.
	judged, counted := false, false
	if d.State == ledger.DecisionOpen && moved == "" {
		if auth.Via == ViaSync {
			if judged, err = heldRefused(rec, pol, &rc); err != nil {
				return err
			}
		}
		if !judged {
			if judged, counted, err = judgePolicy(rec, resp, who, pol, &rc); err != nil {
				return err
			}
		}
	}
	routed := ledger.RouterPolicy(d.Policy)
	switch {
	case judged:
		// Refused by its router's policy (rc).
	case !routed && !who.operator() && !Admits(EntriesOf(rec), who):
		// The operator by its own rule (AdmissionOf's), everyone else by the
		// entries this transaction reads (docs/plans/decide-grant.md).
		rc.Code, rc.Words = CodeNotApprover, fmt.Sprintf("%s is the operator's to answer: refused under local/1", id)
	case !routed && policy.Revision != policyLocal:
		rc.Code, rc.Words = CodeStalePolicy, fmt.Sprintf("%s was opened under policy %s, and %s is in force", id, policy.Revision, policyLocal)
	case d.State == ledger.DecisionAnswered || d.State == ledger.DecisionApplied:
		rc.Code, rc.Words = CodeDecisionAnswered, answeredWords(id, rec)
	case moved != "" && (d.State == ledger.DecisionOpen || d.State == ledger.DecisionSuperseded):
		// Its subject moved (S2, S4): superseded before this transaction,
		// in a change of its own (supersede), whose rows a commit refused
		// meanwhile carries ahead of these.
		rc.Code, rc.Words = CodeStaleDecision, fmt.Sprintf("%s was superseded: %s", id, moved)
	case d.State != ledger.DecisionOpen:
		why := d.Why
		if why == "" {
			why = "it is " + d.State
		}
		rc.Code, rc.Words = CodeDecisionClosed, fmt.Sprintf("%s is %s: %s", id, d.State, why)
	case resp.ExpectedRev < d.Rev:
		rc.Code, rc.Words = CodeStaleDecision, staleWords(id, resp.ExpectedRev, rec)
		if moved := forSince(rec, resp.ExpectedRev); moved != "" {
			// Whom it is for changed since the card was read (HM1): said
			// first, so no answer is recorded for a person its responder
			// did not see.
			rc.Words = moved + ": " + rc.Words
		}
	case mem.known && !mem.member:
		rc.Code, rc.Words = CodeStaleDecision, fmt.Sprintf("%s's asking attempt is no longer its task's in this run", id)
	}
	status := ledger.ResponseAccepted
	switch {
	case rc.Code != "":
		status = ledger.ResponseRefused
		rc.Status = "refused"
		// A refused answer carries nothing of a router's policy's
		// judgement: no override, no group, no local policy was answered.
		rc.Override, rc.Groups, rc.Via, rc.Ref, rc.Policy, rc.PolicyWhy = false, nil, "", "", "", ""
	case counted:
		// An eligible approval that fills a place and leaves one: kept
		// counted, the decision open at rev + 1 (decisions_quorum.go). Its
		// words are judgePolicy's.
		status = ledger.ResponseCounted
		rc.Status = ledger.ResponseCounted
		rc.For = receiptFor(d.Request)
		rc.Rev = d.Rev + 1
	default:
		rc.Status = "accepted"
		rc.Words = fmt.Sprintf("Recorded: %s answered by %s", id, nameOf(resp.ByName, actor))
		// Whom it answered for: the request's for at the rev it is accepted
		// at, which no route changes once it is answered (HM1).
		if rc.For = receiptFor(d.Request); rc.For != nil {
			rc.Words += " for " + rc.For.words()
		}
		switch {
		case rc.Override:
			rc.Words += ", overriding its router's policy"
		case len(rc.Groups) > 0:
			rc.Words += " (eligible for " + strings.Join(rc.Groups, ", ") + ")"
		case rc.Policy != "":
			rc.Words += " under " + rc.Policy + ": its router's policy is not in force (" + rc.PolicyWhy + ")"
		}
		rc.Rev = d.Rev + 1
	}
	if status == ledger.ResponseRefused && routed && d.State == ledger.DecisionOpen && keepsNoRoom(rec, pol) {
		// Every place the policy still needs keeps its row: a refusal past
		// the rows those places need is not kept (decisions_quorum.go).
		kept := false
		rc.Kept = &kept
		rc.Words = cutReceiptWords(rc.Words) + ": this refusal was not kept: sending it again is judged again"
		out.receipt, out.refusal, out.rev = rc, refuse(rc.Code, "%s", rc.Words), d.Rev
		return nil
	}
	if rc.Policy != "" || len(rc.Groups) > 0 || rc.Override {
		// A router's policy's fields take their room from the words', so
		// the receipt keeps its bound (decisions_policy.go).
		rc.Words = cutWordsTo(rc.Words, maxReceiptWords-maxPolicyReceipt)
	}
	rc.Words = cutReceiptWords(rc.Words)
	statement := ""
	if auth.Via == ViaSync {
		// A held answer's statement, beside its row (accepted or a kept
		// refusal), in this transaction.
		statement = pol.statement
	}
	got, err := dtx.Respond(n, ledger.ResponseRow{Actor: actor, Authority: authRaw, ResponseID: resp.ResponseID, Fingerprint: fp, Status: status, Receipt: receiptJSON(rc), Statement: statement})
	switch {
	case errors.Is(err, ledger.ErrDecisionLimit) && (auth.Via == ViaIdentity || auth.Via == ViaSync):
		return refuse(CodeDecisionLimit, "%s's run has no room for the decision this answer would need if its recheck failed: answer with the workbench token", id)
	case err != nil:
		return err
	}
	if got.Repeat {
		// Never: replayed answered every row of (decision, actor,
		// responseId) that rec holds, and rec is read in this
		// transaction, whose writes are one at a time. A row Tx.Respond
		// found that rec did not show fails the transaction, never
		// answered with a receipt constructed again (#635, final step).
		return fmt.Errorf("response %s to %s: the ledger holds a row this transaction's record did not show", resp.ResponseID, id)
	}
	rc.K = got.Row.K
	if !got.Kept {
		kept := false
		rc.Kept = &kept
		rc.Words += ": this refusal was not kept: sending it again is judged again"
		out.receipt, out.refusal, out.rev = rc, refuse(rc.Code, "%s", rc.Words), d.Rev
		return nil
	}
	if _, _, err := dtx.History(n, ledger.HistoryRow{Kind: ledger.HistoryResponded, By: actor, Detail: historyDetail(map[string]any{"k": got.Row.K, "status": status})}); err != nil {
		return err
	}
	if status == ledger.ResponseRefused {
		out.receipt, out.refusal, out.rev = rc, refuse(rc.Code, "%s", rc.Words), d.Rev
		return nil
	}
	if status == ledger.ResponseCounted {
		// The decision stays open, its rev moved: the counted approval is a
		// change of it a card read before must see (stale_decision).
		row, ok, err := dtx.Decision(n)
		if err != nil {
			return err
		}
		if !ok || row.State != ledger.DecisionOpen || row.CurrentRun != run || row.Rev != d.Rev {
			return errDecisionMoved
		}
		row.Rev++
		if err := dtx.PutDecision(row); err != nil {
			return err
		}
		if err := ltx.Event("decision.counted", map[string]any{"decision": id, "k": got.Row.K, "actor": actor}); err != nil {
			return err
		}
		out.receipt, out.counted, out.rev = rc, true, d.Rev+1
		return nil
	}
	answered, err := dtx.Answer(n, run, d.Rev)
	if err != nil {
		return err
	}
	if !answered {
		// Nothing a transaction of this run did since its look: another run
		// holds the decision now (a continuation), its response is made there.
		return errDecisionMoved
	}
	if err := ltx.Event("decision.answered", map[string]any{"decision": id, "k": got.Row.K, "actor": actor}); err != nil {
		return err
	}
	out.receipt, out.accepted, out.rev = rc, true, d.Rev+1
	return nil
}

var errDecisionMoved = errors.New("the decision moved to another run")

// replayed answers a response its actor sent before (Responding, 1) from
// the row the ledger saved for (decision, actor, responseId), found says
// there is one: the same body (fp, the fingerprint of the body as sent) is
// that row's receipt as saved, byte for byte, with repeat and its k, and a
// refusal kept is refused again with its own words; another body is
// response_conflict. Invariant (one application): a repeat constructs
// nothing and writes nothing, so no recheck made again, no receipt built
// again and no bound counted again can turn a response accepted once into
// another outcome; it is looked up before any of them, in RespondDecision
// on the record read before the transaction and again in the transaction
// (respondTx), where a row Tx.Respond's own lookup finds after it fails
// the transaction instead of being answered. A saved row is never changed, so a record read outside a transaction answers it
// as well as one read inside.
func replayed(rec ledger.DecisionRecord, actor, responseID, fp string) (ResponseReceipt, bool, error) {
	for _, r := range rec.Responses {
		if r.Actor != actor || r.ResponseID != responseID {
			continue
		}
		if r.Fingerprint != fp {
			return ResponseReceipt{}, true, refuse(CodeResponseConflict, "response %s to %s was sent before with another body", responseID, rec.ID())
		}
		var rc ResponseReceipt
		if err := json.Unmarshal([]byte(r.Receipt), &rc); err != nil {
			return ResponseReceipt{}, true, fmt.Errorf("response %s to %s: its saved receipt: %w", responseID, rec.ID(), err)
		}
		rc.Repeat, rc.K = true, r.K
		return rc, true, nil
	}
	return ResponseReceipt{}, false, nil
}

// nameOf is the name a responder is told by: the name it gave, or its
// actor.
func nameOf(byName, actor string) string {
	if byName != "" {
		return byName
	}
	return actor
}

// receiptJSON encodes a receipt as the ledger keeps it.
func receiptJSON(rc ResponseReceipt) string {
	b, _ := json.Marshal(rc)
	return string(b)
}

// cutReceiptWords are a receipt's words cut where a character ends to
// maxReceiptWords bytes as encoded, their quotes and the mark of a cut
// ("…") counted: the words are the engine's own (a stale response's
// changes, a closed decision's why), never a field of the response.
func cutReceiptWords(w string) string { return cutWordsTo(w, maxReceiptWords) }

// cutWordsTo is w cut where a character ends to n bytes as encoded, its
// quotes and the mark of a cut counted.
func cutWordsTo(w string, n int) string {
	if CutEncoded(w, n-2) == w {
		return w
	}
	return CutEncoded(w, n-2-len("…")) + "…"
}

// CutEncoded is s cut where a character ends to at most n bytes as
// encoding/json encodes it: a character JSON escapes counts as its escape
// (a control character, <, > and & six bytes, " and \ two, U+2028 and
// U+2029 six, a byte that is not UTF-8 six, as �).
func CutEncoded(s string, n int) string {
	size := 0
	for i := 0; i < len(s); {
		c, w := utf8.DecodeRuneInString(s[i:])
		enc := w
		switch {
		case c == utf8.RuneError && w == 1:
			enc = 6
		case c == '"' || c == '\\' || c == '\n' || c == '\r' || c == '\t':
			enc = 2
		case c < 0x20 || c == '<' || c == '>' || c == '&' || c == '\u2028' || c == '\u2029':
			enc = 6
		}
		if size+enc > n {
			return s[:i]
		}
		size += enc
		i += w
	}
	return s
}

// answeredWords say who answered a decision and when, from its record as
// the transaction reads it.
func answeredWords(id string, rec ledger.DecisionRecord) string {
	for _, r := range rec.Responses {
		if r.Status != ledger.ResponseAccepted {
			continue
		}
		var rc ResponseReceipt
		_ = json.Unmarshal([]byte(r.Receipt), &rc)
		return fmt.Sprintf("%s was answered by %s at %s", id, nameOf(rc.ByName, rc.Actor), r.At.UTC().Format(time.RFC3339))
	}
	if !rec.AnsweredAt.IsZero() {
		return fmt.Sprintf("%s was answered at %s", id, rec.AnsweredAt.UTC().Format(time.RFC3339))
	}
	return id + " was answered"
}

// staleWords say what changed a decision since the rev a response read
// (Responding, 2: the history rows since that rev in words), from its
// record as the transaction reads it. Only the changes after the rev read
// are told, never one the response already saw (#635, review round 3).
// staleWords is asked of an open decision only (respondTx's order: an
// answered or closed one is refused before), and an open decision's rev
// moves past its first only by an operation (a comment, a request for
// information, a re-route), whose history row names the rev it made
// ("rev" in its detail). A row that names no rev made none past the first
// (the opening's, a refused response's, a notification): every response
// has read rev 1, so none of them is a change since. Each change is told
// by its rev, kind and author and its words (the detail's text, note or
// why, on one line, cut to staleText bytes), at most staleChanges of them,
// the newest, with how many earlier ones were left out.
func staleWords(id string, read int, rec ledger.DecisionRecord) string {
	var changes []string
	for _, h := range rec.History {
		var dt struct {
			Rev  int    `json:"rev"`
			Text string `json:"text"`
			Note string `json:"note"`
			Why  string `json:"why"`
		}
		if h.Detail == "" || json.Unmarshal([]byte(h.Detail), &dt) != nil || dt.Rev <= read {
			continue
		}
		c := fmt.Sprintf("rev %d, %s by %s", dt.Rev, h.Kind, h.By)
		if w := strings.TrimSpace(oneLine.Replace(cmp.Or(dt.Text, dt.Note, dt.Why))); w != "" {
			if cut := cutBytes(w, staleText); cut != w {
				w = cut + "…"
			}
			c += ": " + w
		}
		changes = append(changes, c)
	}
	words := fmt.Sprintf("%s changed since rev %d: it is at rev %d", id, read, rec.Rev)
	if left := len(changes) - staleChanges; left > 0 {
		changes = append([]string{fmt.Sprintf("%d earlier changes", left)}, changes[left:]...)
	}
	if len(changes) > 0 {
		words += " (" + strings.Join(changes, "; ") + ")"
	}
	return words + ": read it again, then answer"
}

// The bounds of staleWords: at most staleChanges changes told, each one's
// words cut to staleText bytes, so a stale refusal's words stay well under
// a receipt's bound (ledger.MaxDecisionReceipt).
const (
	staleChanges = 5
	staleText    = 160
)

// RespondDecision records a response to decision id (Responding), under
// the actor the API names and the authority it authenticated: through the
// run that holds the decision when the engine holds it (its transact), else
// through the ledger on that run directly, changing no engine state, for
// the workbench token, and a router's answer, which is refused there as
// anywhere (not_held for an identity). The transaction
// does not trust that choice: its answer is conditional on the run
// (Tx.Answer), and a decision moved meanwhile is looked up and answered
// again, at most maxDecisionTries times (decision_moved after). The
// receipt is returned, with the refusal's DecisionError; an accepted
// response of a held run is then applied (applyDecisions).
func (e *Engine) RespondDecision(ctx context.Context, id string, resp Response, actor string, auth Authority) (ResponseReceipt, error) {
	return e.respond(ctx, id, resp, actor, auth, policyIn{routes: e.RoutesPolicies(), counted: e.takesCounted()})
}

// respond is RespondDecision with what the route handed in of the
// router's policy (RespondDecisionWith).
func (e *Engine) respond(ctx context.Context, id string, resp Response, actor string, auth Authority, pol policyIn) (ResponseReceipt, error) {
	n, ok := ledger.ParseDecisionID(id)
	if !ok {
		return ResponseReceipt{}, refuse(CodeNotFound, "%q is not a decision's id", shortText(id))
	}
	// The fingerprint that tells a repeat from a conflict is of the body as
	// sent, before checkResponse cleans a field (#635, review round 3), the
	// rule RequestDecision follows: a cleaned body could make two bodies
	// one ("yes" and "yes "), and a body is fingerprinted the same on every
	// send (encoding/json's encoding is a function of the value). Two bodies
	// that differ never share it: checkResponse refuses a field that is not
	// UTF-8, and on valid UTF-8 the encoding decodes back to the value it
	// encodes, so it is one to one.
	fp := fingerprintOf(resp)
	resp, err := checkResponse(resp)
	if err != nil {
		return ResponseReceipt{}, err
	}
	if actor == "" || len(actor) > ledger.MaxDecisionActor {
		return ResponseReceipt{}, refuse(CodeInvalid, "a response names its actor")
	}
	// RouterResponseID is a decision router's id and no one else's, and a
	// router answers under it alone: judged before any record is read.
	if (resp.ResponseID == RouterResponseID) != (auth.Via == ViaRouter) {
		return ResponseReceipt{}, refuse(CodeInvalid, "the response id %s is reserved: a decision router's answer is sent under it, and nothing else is", RouterResponseID)
	}
	// The process that accepts the response is this one, whatever the
	// caller says: an identity's is applied only here (applyDecisions).
	auth.Boot = e.boot
	// A counted approval stands by its recheck, or by this process's wait
	// for it (decisions_quorum.go).
	pol.boot, pol.pending = e.boot, e.CountedPending
	authRaw, _ := json.Marshal(auth)
	for range maxDecisionTries {
		prior, ok, err := e.readDecision(ctx, n)
		if err != nil {
			return ResponseReceipt{}, err
		}
		if !ok {
			return ResponseReceipt{}, refuse(CodeNotFound, "no decision %s", id)
		}
		if prior.Origin == ledger.OriginCompare && strings.TrimSpace(resp.Rationale) == "" {
			// A selection's rationale is its record (I7): every path meets
			// this, the route, the CLI and the card, before any row.
			return ResponseReceipt{}, refuse(CodeInvalid, "%s", selectRationaleSay)
		}
		// A response sent before is answered from its saved row whatever
		// holds the decision now, a run not held after a restart included
		// (replayed).
		if rc, found, err := replayed(prior, actor, resp.ResponseID, fp); found {
			if err != nil {
				return ResponseReceipt{}, err
			}
			if rc.Code != "" {
				return rc, refuse(rc.Code, "%s", rc.Words)
			}
			return rc, nil
		}
		r, held := e.holder(prior.CurrentRun)
		if e.beforeRespond != nil {
			e.beforeRespond(n)
		}
		var out respondOutcome
		if held {
			err = e.respondHeld(ctx, r, n, resp, actor, auth, string(authRaw), fp, prior, pol, &out)
		} else {
			// A router's answer is kept refused (not_approver) through the
			// ledger as well: its refusal is the record's, held or not
			// (#638, review round 1).
			if auth.Via != ViaWorkbench && auth.Via != ViaRouter {
				return ResponseReceipt{}, refuse(CodeNotHeld, "%s's run is not running: continue it, or answer with the workbench token", id)
			}
			_, err = e.ledger.Transition(ctx, prior.CurrentRun, func(ltx LedgerTx) error {
				return respondTx(ltx, prior.CurrentRun, n, resp, actor, auth, string(authRaw), fp, membership{}, "", pol, &out)
			})
		}
		if errors.Is(err, errDecisionMoved) || err == nil && (out.moved || out.unheld) {
			continue
		}
		if err != nil {
			if de := decisionFailure(err); de != nil {
				return ResponseReceipt{}, de
			}
			return ResponseReceipt{}, err
		}
		if out.accepted && held && !out.receipt.Repeat {
			e.applyDecisions(r)
		} else if held {
			// A refusal may have superseded the decision (its subject
			// moved): what it held may start.
			e.pumpLocked(r)
		}
		if out.refusal != nil {
			return out.receipt, out.refusal
		}
		return out.receipt, nil
	}
	return ResponseReceipt{}, refuse(CodeDecisionMoved, "%s moved to another run while it was answered: send it again", id)
}

// holder is the run the engine holds a decision through, the run the
// ledger says holds it (current), and whether it is held: its launch
// recorded, not stopping. A transaction of the run under way is waited
// for first (txMu): the launch's first commit writes the run's gates to
// the ledger before it marks the run created, and a response read
// between the two answered the ledger past the engine, whose gate then
// stayed open (#635, review round 2). Once it is through, a run the ledger
// holds a decision of is created, or its first commit was refused and
// wrote none. The caller holds no lock.
func (e *Engine) holder(current string) (*run, bool) {
	e.mu.Lock()
	r := e.runs[current]
	managed := r != nil && r.managed
	e.mu.Unlock()
	if !managed {
		return r, false
	}
	r.txMu.Lock()
	defer r.txMu.Unlock()
	e.mu.Lock()
	defer e.mu.Unlock()
	return r, r.created && !r.stopping && r.ctx.Err() == nil
}

// respondHeld is RespondDecision's transaction through a run the engine
// holds: the asking attempt's membership read under e.mu, the row written
// in its transaction, the engine's copy answered once it commits. A
// subject that moved (S2, S4) is superseded first, unless the response is
// a repeat, in a change of its own that is never undone (supersede): what
// the response's transaction then refuses or fails, it has nothing in the
// engine to put back (#636, review round 1).
func (e *Engine) respondHeld(ctx context.Context, r *run, n int64, resp Response, actor string, auth Authority, authRaw, fp string, prior ledger.DecisionRecord, pol policyIn, out *respondOutcome) error {
	// The subject rechecked first, read before the transaction at the
	// place the supersession checks it is still read at.
	e.mu.Lock()
	d := r.decisionN(n)
	e.mu.Unlock()
	moved := ""
	if d != nil {
		at, words, err := e.recheckSubject(ctx, r, d)
		if err != nil {
			// The recheck was cut short by the response's own context: it
			// says nothing of the subject, and nothing is changed (#636,
			// review round 2).
			return err
		}
		if words != "" {
			if moved, err = e.supersede(ctx, r, n, at, words, actor, resp.ResponseID, fp); err != nil {
				return err
			}
		}
	}
	if moved == "" && prior.State == ledger.DecisionOpen {
		// Counted approvals whose response rows ran short (a re-route or a
		// recheck took places away since): superseded first, as a moved
		// subject is, and this response refused stale_decision.
		if p, routed := routedOf(prior.Policy); routed && p.counts() {
			standing, _ := countedRows(prior, e.boot, pol.pendingOf(n))
			if rowsShort(prior, p, standing) {
				var err error
				if moved, err = e.supersedeShort(ctx, r, n, actor, resp.ResponseID, fp); err != nil {
					return err
				}
			}
		}
	}
	return e.transact(ctx, r, func() tx {
		if r.stopping || r.ctx.Err() != nil {
			// Stopped since RespondDecision chose it: no longer held.
			out.unheld = true
			return tx{}
		}
		d = r.decisionN(n)
		mem := membership{}
		if prior.Origin == ledger.OriginAgent {
			mem.known = true
			if t := r.task(prior.TaskID); t != nil {
				mem.member = t.kept(prior.Attempt)
			}
		}
		return tx{more: func(ltx LedgerTx) error {
			return respondTx(ltx, r.id, n, resp, actor, auth, authRaw, fp, mem, moved, pol, out)
		}, done: func() {
			if out.counted && !out.receipt.Repeat {
				// Kept counted: the decision stays open at its new rev, and its
				// identity's sign-in is rechecked (ConfirmAuthority) before the
				// approval stands for good.
				if d != nil {
					d.rev = max(d.rev, out.rev)
					d.counted = d.counted || auth.Via == ViaIdentity
				}
				if auth.Via == ViaIdentity {
					if e.countedPending == nil {
						e.countedPending = map[confirmKey]bool{}
					}
					e.countedPending[confirmKey{n, out.receipt.K}] = true
				}
				r.note(session.ActivityStatus, "decision %s: an approval by %s counted", ledger.DecisionID(n), nameOf(resp.ByName, actor))
				return
			}
			if !out.accepted || out.receipt.Repeat || d == nil || d.state != ledger.DecisionOpen {
				return
			}
			d.state, d.rev = ledger.DecisionAnswered, out.rev
			d.answer = &accepted{k: out.receipt.K, choice: resp.Choice, text: resp.Text, rationale: resp.Rationale, byName: resp.ByName, actor: actor, auth: auth, forWho: out.receipt.For, groups: out.receipt.Groups}
			r.note(session.ActivityStatus, "decision %s answered by %s", d.id(), nameOf(resp.ByName, actor))
		}}
	}, func() {})
}

// supersede supersedes the run's open decision n, whose subject the read
// at found moved (words), for the response actor sent as responseID (fp
// its body's fingerprint), in a transaction of its own with no undo: a
// refused commit carries it, and the run pauses until the pause's commit
// writes it, so the engine, which has superseded it, and the ledger never
// disagree for good. It answers the words it was superseded with, "" when
// the decision was no longer open at at by the change (answered, closed,
// or its subject read elsewhere since), or when the ledger holds a row of
// that response already: a repeat changes nothing (replayed), and the
// response's transaction answers it from its row. The repeat is looked
// for where it would act, under the run's txMu with the change that
// supersedes, so a copy of the response that committed after
// RespondDecision's own look, a transaction of this run, is seen before
// anything is superseded (#636, review round 4). Its commit is under no
// request's context: a caller gone does not refuse it. An error is the
// ledger's read, with nothing changed. The caller holds no lock.
func (e *Engine) supersede(ctx context.Context, r *run, n int64, at subjectAt, words, actor, responseID, fp string) (string, error) {
	r.txMu.Lock()
	rec, ok, err := e.readDecision(ctx, n)
	if err != nil {
		r.txMu.Unlock()
		return "", err
	}
	if _, found, _ := replayed(rec, actor, responseID, fp); !ok || found {
		r.txMu.Unlock()
		return "", nil
	}
	done := ""
	err = e.commitHeld(context.Background(), r, notFirst, nil, func() tx {
		d := r.decisionN(n)
		if r.stopping || r.ctx.Err() != nil || d == nil || d.state != ledger.DecisionOpen || !e.sameSubject(r, d, at) {
			return tx{}
		}
		e.supersedeAgent(r, d, words)
		done = words
		return tx{}
	}, nil)
	r.txMu.Unlock()
	e.afterTransact(r, err)
	return done, nil
}

// confirmKey names an accepted response: its decision and its k.
type confirmKey struct {
	n int64
	k int
}

// confirmation is what the recheck of d's accepted identity response
// answered (ConfirmAuthority): 1 admitted again, -1 not, 0 not yet told.
// The caller holds e.mu.
func (e *Engine) confirmation(d *decision) int {
	if d.answer == nil {
		return 0
	}
	return e.confirms[confirmKey{d.n, d.answer.k}]
}

// ConfirmAuthority tells the engine whether the identity provider admitted
// the token of decision id's accepted response k again after the response
// committed (the response route's recheck, Applying): an identity's
// response is applied only once admitted; not admitted, the decision is
// superseded by a fresh one with its holds. The answer is the engine's,
// kept by the response it names, not by a run's copy of the decision:
// whichever run holds the decision reads it, a continuation that moved it
// included, and a run being continued or continued leaves it to its
// continuation, which applies what it moved once its move commits (#636,
// review round 2).
func (e *Engine) ConfirmAuthority(id string, k int, admitted bool) {
	n, ok := ledger.ParseDecisionID(id)
	if !ok {
		return
	}
	e.mu.Lock()
	if e.countedPending[confirmKey{n, k}] {
		// A counted approval's recheck (decisions_quorum.go).
		e.mu.Unlock()
		e.recheckedCounted(n, k, admitted)
		return
	}
	var holders []*run
	known := false
	for _, r := range e.runs {
		d := r.decisionN(n)
		if d == nil || d.answer == nil || d.answer.k != k || d.state != ledger.DecisionAnswered {
			continue
		}
		known = true
		if e.continued(r) == nil && !r.unrecorded() {
			holders = append(holders, r)
		}
	}
	if known {
		if e.confirms == nil {
			e.confirms = map[confirmKey]int{}
		}
		e.confirms[confirmKey{n, k}] = -1
		if admitted {
			e.confirms[confirmKey{n, k}] = 1
		}
	} else {
		// No run holds it answered by k now: a held answer's recheck is
		// asked again by the pass that finds it (askRecheck).
		delete(e.asked, confirmKey{n, k})
	}
	delete(e.waiting, confirmKey{n, k})
	e.mu.Unlock()
	for _, r := range holders {
		e.applyDecisions(r)
	}
}

// applyDecisions applies the run's answered decisions, one transaction
// each (Applying): the rechecks again, then the hold released and the
// answer typed into the asking attempt's live session, or its task's next
// attempt reads it; a gate's tasks released, or cancelled once the
// decision is final; the receipt, applied, the event. An identity's
// response waits for its recheck (ConfirmAuthority); one not admitted, or
// accepted by another server process, is superseded by a fresh decision
// with its holds. A decision is applied at most once (I1). The caller
// holds no lock.
func (e *Engine) applyDecisions(r *run) {
	var asks []confirmKey
	defer func() { e.askRecheck(asks) }()
	for {
		e.mu.Lock()
		if e.continued(r) != nil {
			// Its decisions are its continuation's to apply (ConfirmAuthority).
			e.mu.Unlock()
			return
		}
		var next *decision
		for _, d := range r.decisions {
			if d.state != ledger.DecisionAnswered || d.applying || d.answer == nil || d.n == 0 {
				continue
			}
			if d.answer.auth.Via == ViaIdentity && d.answer.auth.Boot == e.boot && e.confirmation(d) == 0 {
				continue // its recheck has not answered yet
			}
			if len(d.answer.groups) > 0 && approvesRecord(d.typ, Response{Choice: d.answer.choice}) && e.countedWaits(d.n) {
				// The combined answer of counted approvals: one of theirs has
				// not been rechecked yet. A Reject or an override answers
				// whole, and waits for none.
				continue
			}
			if d.answer.auth.Via == ViaSync && e.confirmation(d) == 0 {
				// A held answer is applied only once AdmitsAnswer says yes
				// again, in this process or after a restart (not by its
				// boot: nothing it was judged by is gone); a no supersedes
				// it (applyTx).
				asks = append(asks, confirmKey{d.n, d.answer.k})
				continue
			}
			next = d
			break
		}
		if next != nil {
			next.applying = true
		}
		e.mu.Unlock()
		if next == nil {
			return
		}
		e.applyOne(r, next)
		e.mu.Lock()
		next.applying = false
		e.mu.Unlock()
	}
}

// applyOne applies d, answered, in one transaction of r's. What follows
// the application (its line queued, its mirror withdrawn, a replacement's
// question asked) is the transaction's done: it follows the commit that
// writes the application, this one or the next (a refused commit's change
// is carried), and never one that did not.
func (e *Engine) applyOne(r *run, d *decision) {
	if e.beforeApply != nil {
		e.beforeApply(d.n)
	}
	var err error
	for try := 0; ; try++ {
		// Under no request's context: nothing cuts the recheck short.
		at, moved, _ := e.recheckSubject(context.Background(), r, d)
		// An answer that counted as eligible under a router's policy is
		// confirmed again, outside the transaction, with every counted
		// approval beside it (decisions_policy.go).
		confirmed, why := e.confirmAtApply(d)
		again := false
		err = e.transact(context.Background(), r, func() tx {
			if d.state != ledger.DecisionAnswered || r.decisionN(d.n) != d || e.continued(r) != nil {
				return tx{}
			}
			if !confirmed && d.answer != nil && len(d.answer.groups) > 0 {
				replace, t := e.replaceDecision(r, d, why)
				opened := t.done
				t.done = func() {
					opened()
					e.withdrawMirror(d.a, d)
					if replace.a != nil {
						go e.askMirror(r, replace.a, replace)
					}
				}
				return t
			}
			if !e.sameSubject(r, d, at) && try < maxDecisionTries {
				// Its asking attempt went, or its start moved, since the
				// read: read again.
				again = true
				return tx{}
			}
			if moved != "" {
				e.supersedeAgent(r, d, moved)
				return tx{}
			}
			return e.applyTx(r, d)
		}, nil)
		if !again {
			break
		}
	}
	if err != nil {
		// Carried by the pause's commit, whose done then queues the line.
		e.afterTransact(r, err)
		return
	}
	e.pumpLocked(r)
}

// applyTx is applyOne's change: the application receipt, applied, the
// holds released or the gate's tasks cancelled, the delivery's intent, and
// what follows its commit. The caller holds e.mu, in the transaction's
// change.
func (e *Engine) applyTx(r *run, d *decision) tx {
	ans := d.answer
	revoked := e.confirmation(d) < 0
	delete(e.confirms, confirmKey{d.n, ans.k})
	if ans.auth.Via == ViaIdentity && (ans.auth.Boot != e.boot || revoked) || ans.auth.Via == ViaSync && revoked {
		replace, t := e.replaceDecision(r, d, fmt.Sprintf("%s's answer could not be rechecked", nameOf(ans.byName, ans.actor)))
		opened := t.done
		t.done = func() {
			opened()
			e.withdrawMirror(d.a, d)
			if replace.a != nil {
				go e.askMirror(r, replace.a, replace)
			}
		}
		return t
	}
	var line *answerLine
	var selected *AppliedSelection
	app := Application{At: time.Now().UTC(), By: "yardmaster", Run: r.id, Response: ans.k, Validated: true}
	words := answerWords(d, ans)
	var events []event
	held := slices.Clone(d.holds)
	switch {
	case d.origin == ledger.OriginAgent && d.a != nil && d.t.active() == d.a && d.a.closedAt.IsZero() && e.sessionLive(d.a.sessionID):
		app.How, app.Task, app.Attempt = HowTyped, d.t.def.ID, d.a.n
		app.Words = fmt.Sprintf("typed into %s's attempt %d", d.t.def.ID, d.a.n)
		line = &answerLine{d: d, a: d.a, text: words, byName: nameOf(ans.byName, ans.actor)}
		// Its typing's intent, before the line (I6), and the channel a
		// supersession withdraws the line by.
		d.delivery, d.withdrawn = ledgerTyping, make(chan struct{})
	case d.origin == ledger.OriginAgent:
		app.How, app.Task = HowTaskFile, d.t.def.ID
		if d.a != nil {
			app.Attempt = d.a.n
		}
		app.Words = fmt.Sprintf("%s's next attempt reads the answer in its task file", d.t.def.ID)
	case d.origin == ledger.OriginCompare:
		// A comparison's selection: the chosen candidate, or None of these
		// (compare_select.go), never a gate's release or rejection.
		sel := selectionApplication(d, ans, &app)
		selected = &sel
	case len(held) == 0:
		app.How, app.Words = HowNoted, "noted: the plan's decision holds no task"
	case rejects(d, ans):
		app.How = HowCancelled
		for _, t := range held {
			app.Tasks = append(app.Tasks, t.def.ID)
		}
		app.Words = "cancelled " + strings.Join(app.Tasks, ", ")
	default:
		app.How = HowReleased
		for _, t := range held {
			app.Tasks = append(app.Tasks, t.def.ID)
		}
		app.Words = "released " + strings.Join(app.Tasks, ", ")
	}
	// Final first (A decision is final before the tasks it cancels):
	// the engine's copy and its holds, then the tasks it cancels, whose
	// settlement finds it final.
	d.state, d.rev = ledger.DecisionApplied, d.rev+1
	r.dropDecision(d)
	for _, t := range held {
		r.release(t, d)
	}
	switch {
	case d.origin == ledger.OriginAgent && d.typ == ledger.DecisionApproval:
		// Superseded still by a new candidate (S1), or rechecked at the
		// next start while its line is not known to have gone in (S4).
		r.dec.settled = append(r.dec.settled, d)
	case d.gate != "" && app.How == HowCancelled:
		r.dec.endGate(d.gate, gateEnd{id: d.id(), rejected: true})
	case d.gate != "" && r.dec.gates != nil:
		// Released for the run chain (I14).
		r.dec.gates[d.gate] = true
	}
	typing := app.How == HowTyped
	if app.How == HowCancelled {
		why := fmt.Sprintf("rejected in %s by %s", d.id(), nameOf(ans.byName, ans.actor))
		if ans.rationale != "" {
			why += ": " + shortText(ans.rationale)
		}
		// The run's end once, after every cancellation: one that dooms a
		// task held with it settles the run before that task's own.
		was := r.outcome
		for _, t := range held {
			if cancellable(t) == nil {
				for _, ev := range e.cancelTask(r, t) {
					if ev.kind != "run.finished" {
						events = append(events, ev)
					}
				}
				if t.state == ledger.TaskCancelled {
					t.reason = why
					r.markTask(t)
				}
			}
		}
		if was == "" && r.outcome != "" {
			events = append(events, event{"run.finished", map[string]any{"outcome": r.outcome}})
		}
	}
	if selected != nil {
		// The chain's selection, from this change on: the lanes not
		// selected take no command, and the run settles as it does once
		// selected (O5: compare.selected and the run's end in the
		// application's transaction).
		r.sel.applied = selected
		payload := map[string]any{"decision": selected.Decision}
		if selected.None {
			payload["none"] = true
		} else {
			payload["task"], payload["run"], payload["attempt"], payload["commit"] = selected.Task, selected.Run, selected.Attempt, selected.Commit
		}
		events = append(events, event{"compare.selected", payload})
		was := r.outcome
		e.settleRun(r)
		if was == "" && r.outcome != "" {
			events = append(events, event{"run.finished", map[string]any{"outcome": r.outcome}})
		}
	}
	r.note(session.ActivityStatus, "decision %s applied: %s", d.id(), app.Words)
	// Within the ledger's bound whatever the gate held (128 tasks' ids are
	// more than it): the change below cannot be put back (#636, review
	// round 3).
	appJSON := fitJSON(app, ledger.MaxDecisionApplied)
	n, rev := d.n, d.rev
	return tx{events: events, more: func(ltx LedgerTx) error {
		dtx, err := decisionsOf(ltx)
		if err != nil {
			return err
		}
		row, ok, err := dtx.Decision(n)
		if err != nil {
			return err
		}
		if !ok || row.State != ledger.DecisionAnswered || row.CurrentRun != r.id {
			return fmt.Errorf("%w: %s is not answered in %s", ledger.ErrDecisionState, ledger.DecisionID(n), r.id)
		}
		row.State, row.Rev, row.Applied = ledger.DecisionApplied, max(rev, row.Rev+1), appJSON
		if err := dtx.PutDecision(row); err != nil {
			return err
		}
		if _, _, err := dtx.History(n, ledger.HistoryRow{Kind: ledger.HistoryApplied, By: "yardmaster", Detail: historyDetail(map[string]any{"how": app.How, "tasks": app.Tasks})}); err != nil {
			return err
		}
		if typing {
			if _, _, err := dtx.History(n, ledger.HistoryRow{Kind: ledger.HistoryDeliveryTyping, By: "yardmaster", Detail: historyDetail(map[string]any{"task": app.Task, "attempt": app.Attempt})}); err != nil {
				return err
			}
		}
		for _, t := range held {
			if _, err := dtx.Release(r.id, t.def.ID, n); err != nil {
				return err
			}
		}
		return ltx.Event("decision.applied", map[string]any{"decision": row.ID(), "how": app.How, "tasks": app.Tasks})
	}, done: func() {
		if line != nil {
			e.queueAnswer(r, line)
		} else if d.a != nil {
			e.withdrawMirror(d.a, d)
		}
	}}
}

// rejects reports whether a gate's answer cancels its tasks: an approval's
// Reject, an assignment's Not done.
func rejects(d *decision, ans *accepted) bool {
	if ans.choice == nil {
		return false
	}
	switch d.typ {
	case ledger.DecisionApproval, ledger.DecisionAssignment:
		return *ans.choice == 1
	}
	return false
}

// answerWords is the line an answer is typed as.
func answerWords(d *decision, ans *accepted) string {
	var answer string
	if ans.choice != nil && *ans.choice < len(d.options) {
		answer = d.options[*ans.choice]
	} else if ans.choice != nil && d.typ == ledger.DecisionAssignment {
		answer = []string{"Done", "Not done"}[min(*ans.choice, 1)]
	}
	if ans.text != "" {
		if answer != "" {
			answer += ": "
		}
		answer += ans.text
	}
	by := nameOf(ans.byName, ans.actor)
	if ans.forWho != nil {
		by += " for " + ans.forWho.words()
	}
	line := fmt.Sprintf("Decision %s (%s) answered by %s: %s.", d.id(), d.typ, by, strings.TrimSuffix(answer, "."))
	if ans.rationale != "" {
		line += " Why: " + strings.TrimSuffix(ans.rationale, ".") + "."
	}
	line += fmt.Sprintf(" (receipt %s/%d)", d.id(), ans.k)
	return strings.TrimSpace(oneLine.Replace(line))
}

// replaceDecision supersedes answered d, whose answer's authority could
// not be rechecked, by a fresh decision of the same request with the same
// holds, in the caller's transaction: the operator answers again. The
// fresh decision counts against the run's bound from the change on
// (decisionsHeld), as the place it takes over did. The caller holds e.mu,
// in that transaction's change, which has no undo.
func (e *Engine) replaceDecision(r *run, d *decision, why string) (*decision, tx) {
	return e.replaceDecisionFrom(r, d, why, ledger.DecisionAnswered)
}

// replaceDecisionFrom is replaceDecision of d in the state from: answered
// (an answer that could not be rechecked), or open (counted approvals
// whose response rows ran short, supersedeShort).
func (e *Engine) replaceDecisionFrom(r *run, d *decision, why, from string) (*decision, tx) {
	// A comparison's selection keeps its options' candidates: the
	// replacement lists the same ones, and its answer selects one of them.
	// The replacement holds a spare only where the decision it replaces did:
	// the place it takes over is that one's, and no more.
	fresh := &decision{origin: d.origin, typ: d.typ, gate: d.gate, t: d.t, a: d.a, question: d.question, options: slices.Clone(d.options), state: ledger.DecisionOpen, rev: 1, subject: d.subject, cands: slices.Clone(d.cands),
		spare: d.spare && d.origin != ledger.OriginCompare, own: true}
	if d.origin == ledger.OriginCompare {
		r.sel.last = d.id()
	}
	held := slices.Clone(d.holds)
	d.state, d.replaced = ledger.DecisionSuperseded, true
	r.dropDecision(d)
	r.decisions = append(r.decisions, fresh)
	// Counted as it is carried, in the change that frees the answer's
	// place, never at its commit: a commit refused (and the pause's after
	// it) leaves the replacement carried and the place gone, and a count
	// made at the commit said there was room the replacement holds (#636,
	// review round 4). The change is never undone (applyOne).
	r.dec.opened++
	for _, t := range held {
		r.release(t, d)
		r.hold(t, fresh)
	}
	var opened int64
	n := d.n
	return fresh, tx{more: func(ltx LedgerTx) error {
		dtx, err := decisionsOf(ltx)
		if err != nil {
			return err
		}
		old, ok, err := dtx.Decision(n)
		if err != nil {
			return err
		}
		if !ok || old.State != from || old.CurrentRun != r.id {
			return fmt.Errorf("%w: %s is not %s in %s", ledger.ErrDecisionState, ledger.DecisionID(n), from, r.id)
		}
		row := old
		// Opened in the run that holds the decision now, a continuation's
		// when it moved there; the copied request's verdicts go with it.
		row.N, row.RequestID, row.RunID, row.From = 0, "", "", old.N
		if d.origin != ledger.OriginCompare {
			// Opened under the server's own policy, with a spare only where
			// the decision it replaces held one (fresh.spare); told to the
			// router as any opening is.
			row.Policy = policyJSON
			if fresh.spare {
				row.Policy = policySpareJSON
			}
		}
		if GivenToGrant(row.Request) {
			// The replacement is the operator's alone: the operator routes it
			// again if a holder of the decide grant should answer it.
			if row.Request, err = withFor(row.Request, nil); err != nil {
				return err
			}
		}
		if d.origin == ledger.OriginCompare {
			// A selection's replacement names the record it replaces.
			if row.Request, err = withSupersedes(row.Request, old.ID()); err != nil {
				return err
			}
		}
		// Superseded first: the answer's place among the run's bounds is the
		// replacement's (A replacement always has its place).
		old.State, old.Rev, old.Why = ledger.DecisionSuperseded, old.Rev+1, why
		if err := dtx.PutDecision(old); err != nil {
			return err
		}
		got, _, err := dtx.OpenDecision(row)
		if err != nil {
			return err
		}
		opened = got.N
		r.opened(fresh, got.N)
		words := fmt.Sprintf("%s; %s asks again", why, got.ID())
		if _, _, err := dtx.History(got.N, ledger.HistoryRow{Kind: ledger.HistoryOpened, By: "yardmaster", Detail: historyDetail(map[string]any{"follows": old.ID(), "why": words})}); err != nil {
			return err
		}
		if _, _, err := dtx.History(got.N, ledger.HistoryRow{Kind: ledger.HistoryRouted, By: policyLocal, Detail: routedDetail(requestFor(row.Request))}); err != nil {
			return err
		}
		old.Why, old.SupersededBy = words, got.ID()
		if err := dtx.PutDecision(old); err != nil {
			return err
		}
		if _, _, err := dtx.History(n, ledger.HistoryRow{Kind: ledger.HistorySuperseded, By: "yardmaster", Detail: historyDetail(map[string]any{"by": got.ID(), "why": words})}); err != nil {
			return err
		}
		for _, t := range held {
			if _, err := dtx.Release(r.id, t.def.ID, n); err != nil {
				return err
			}
			if err := dtx.Hold(r.id, t.def.ID, got.N); err != nil {
				return err
			}
		}
		if err := ltx.Event("decision.superseded", map[string]any{"decision": old.ID(), "by": got.ID(), "why": words}); err != nil {
			return err
		}
		return ltx.Event("decision.opened", map[string]any{"decision": got.ID(), "origin": old.Origin, "type": old.Type, "follows": old.ID()})
	}, done: func() {
		fresh.n, fresh.openedAt = opened, time.Now().UTC()
		r.note(session.ActivityStatus, "decision %s superseded: %s; %s asks again", d.id(), why, fresh.id())
	}}
}

// answerLine is a decision's answer waiting to be typed into the asking
// attempt's session by its member's deliverer (handoff.go): ahead of the
// member's handoffs, the one whose mirror shows first.
type answerLine struct {
	d      *decision
	a      *attempt
	text   string
	byName string
	// plain says the line goes as a line naming its decision, never as
	// its mirror's answer: the mirror was set aside between the look and
	// the line (typeAnswer). Its id stays, for its withdrawal.
	plain bool
	// notice marks a line about the decision that is not its answer (a
	// supersession told, the operator's request for more): typed as a line
	// naming the decision, never as the answer to its question, and with
	// no delivery of its own.
	notice bool
	// held is set once the run's log has said the line waits for a screen
	// that is not its agent's prompt (typeAnswer): said once per line.
	held bool
}

// queueAnswer queues an applied answer for the asking attempt's member's
// deliverer and wakes it, starting one when none runs. The caller holds
// e.mu: the application's commit (its done).
func (e *Engine) queueAnswer(r *run, line *answerLine) {
	m := line.a.m
	m.answers = append(m.answers, line)
	if m.delivering.Load() {
		m.poke()
		return
	}
	l, ok := e.lookup(line.a.sessionID)
	if !ok || isClosed(l.Ended()) {
		m.answers = slices.DeleteFunc(m.answers, func(x *answerLine) bool { return x == line })
		r.note(session.ActivityError, "decision %s's answer was not typed: %s's session has ended", line.d.id(), m.def.Name)
		if !line.notice {
			go e.lineEnded(r, line.d, ledgerUntyped, "the asking session has ended")
		}
		return
	}
	m.delivering.Store(true)
	r.deliveries.Add(1)
	go e.deliver(r, m, l)
}

// nextAnswer takes the decision answer the deliverer types next into l, its
// member's session: the one whose mirror is the question l shows, read on
// its attempt's askMu, else the first in their order; nil for none. An
// answer whose attempt's session is not l, or has ended, is dropped (it
// reaches only the work it is for, I4). The caller holds no lock.
func (e *Engine) nextAnswer(r *run, m *member, l *session.Local) (*answerLine, string) {
	e.mu.Lock()
	lines := slices.Clone(m.answers)
	e.mu.Unlock()
	if len(lines) == 0 {
		return nil, ""
	}
	shown := l.Info().Attention.ID
	var pick *answerLine
	mirror := ""
	for _, al := range lines {
		al.a.askMu.Lock()
		e.mu.Lock()
		q := al.d.mirror
		e.mu.Unlock()
		al.a.askMu.Unlock()
		if q != "" && q == shown && !al.plain && !al.notice {
			pick, mirror = al, q
			break
		}
	}
	if pick == nil {
		pick = lines[0]
	}
	e.mu.Lock()
	m.answers = slices.DeleteFunc(m.answers, func(x *answerLine) bool { return x == pick })
	e.mu.Unlock()
	return pick, mirror
}

// typeAnswer types a decision's answer into l: answering its mirror when
// that is the question shown (Question and Decision), else as a line that
// names its decision (Decision, UnlessWaiting), which passes every other
// decision's mirror. It reports whether the line must wait (back to the
// head of the answers, until the session's next activity wakes the
// deliverer). An answer leaves the queue only for good: typed, or its
// session or run gone; a refusal that typed nothing because a question or
// a dialog came first puts it back (#635, review round 2). The mirror is
// withdrawn once the line is in: at once, or when a line the program took
// slowly has finished (Submission.Finished), never while its Enter may
// still answer it.
func (e *Engine) typeAnswer(r *run, m *member, l *session.Local, al *answerLine, mirror string) (wait bool) {
	e.mu.Lock()
	ok := al.a.sessionID == l.Info().ID && al.a.closedAt.IsZero()
	e.mu.Unlock()
	if !ok {
		e.mu.Lock()
		r.note(session.ActivityError, "decision %s's answer was not typed: its attempt's session is not %s's now", al.d.id(), m.def.Name)
		e.mu.Unlock()
		if !al.notice {
			e.lineEnded(r, al.d, ledgerUntyped, "the asking attempt's session has ended")
		}
		return false
	}
	sub := session.Submission{Text: al.text, ByName: al.byName, Decision: al.d.id(), RunDelivered: r.delivers(), ByPerson: !al.notice, Finished: func(res session.SubmitResult, err error) {
		// Accepted while the program took it slowly (ErrSubmitPending): how
		// it ended, and the mirror withdrawn only now, off the session's
		// goroutine (lineDone commits a delivery row).
		e.mu.Lock()
		e.noteAnswer(r, m, al, res, err)
		e.mu.Unlock()
		go e.lineDone(r, al, res, err)
	}}
	if mirror != "" {
		sub.Question = mirror
	} else {
		sub.UnlessWaiting = true
	}
	if !al.notice {
		e.mu.Lock()
		if al.d.withdrawn != nil {
			sub.Withdrawn = al.d.withdrawn
		}
		e.mu.Unlock()
		if e.beforeTyping != nil {
			e.beforeTyping(al.d.n)
		}
	}
	submit := l.Submit
	if e.submitAnswer != nil {
		submit = func(ctx context.Context, sub session.Submission) (session.SubmitResult, error) {
			return e.submitAnswer(ctx, l, sub)
		}
	}
	res, err := submit(r.ctx, sub)
	if e.tried != nil {
		e.tried(m.def.Name, res.Typed)
	}
	switch {
	case mirror != "" && errors.Is(err, session.ErrQuestionAnswered) && !res.Typed:
		// Its mirror set aside or gone between the look and the line: typed
		// again as a line naming its decision, at the next pass, and the
		// mirror, which the session keeps aside, withdrawn by its id once
		// the line is in (#635, review round 1).
		e.mu.Lock()
		al.plain = true
		m.answers = slices.Insert(m.answers, 0, al)
		e.mu.Unlock()
		return false
	case !res.Typed && (errors.Is(err, session.ErrNotAtPrompt) || err == nil && res.NotAtPrompt):
		// The member's screen was not its agent's prompt (its answer is
		// typed only there): nothing typed, the answer waits as for a
		// question, said once.
		e.mu.Lock()
		m.answers = slices.Insert(m.answers, 0, al)
		if !al.held {
			al.held = true
			r.note(session.ActivityStatus, "decision %s's answer waits: %s shows a screen that is not its prompt", al.d.id(), m.def.Name)
		}
		e.mu.Unlock()
		return true
	case !res.Typed && (errors.Is(err, session.ErrQuestion) || errors.Is(err, session.ErrTrustQuestion)):
		// A dialog or a question found on the screen as the line began, or
		// as its text was taken (the session's look, its writer's guard),
		// nothing typed: the answer waits for it to be answered, as a line
		// that waits on a prompt does, and is looked at again then.
		e.mu.Lock()
		m.answers = slices.Insert(m.answers, 0, al)
		r.noteQueued(m, "is waiting for input")
		e.mu.Unlock()
		return true
	case err == nil && !res.Typed:
		e.mu.Lock()
		m.answers = slices.Insert(m.answers, 0, al)
		if inChat(l) {
			r.noteQueued(m, chatBusyWords)
		} else {
			r.noteQueued(m, "is waiting for input")
		}
		e.mu.Unlock()
		return true
	case errors.Is(err, session.ErrSubmitPending) && inChat(l):
		e.mu.Lock()
		r.note(session.ActivityStatus, "decision %s's answer sent to %s's chat: it is entered once its agent takes it", al.d.id(), m.def.Name)
		e.mu.Unlock()
		return false
	case errors.Is(err, session.ErrSubmitPending):
		e.mu.Lock()
		r.note(session.ActivityStatus, "decision %s's answer waits for %s to take its input: it is entered once it has", al.d.id(), m.def.Name)
		e.mu.Unlock()
		return false
	}
	e.mu.Lock()
	e.noteAnswer(r, m, al, res, err)
	e.mu.Unlock()
	e.lineDone(r, al, res, err)
	return false
}

// noteAnswer notes how a decision's line ended: entered, or not. The
// caller holds e.mu.
func (e *Engine) noteAnswer(r *run, m *member, al *answerLine, res session.SubmitResult, err error) {
	if err == nil && res.Entered {
		r.note(session.ActivityStatus, "decision %s's answer typed into %s", al.d.id(), m.def.Name)
		return
	}
	if res.Unconfirmed {
		r.note(session.ActivityError, "decision %s's answer sent to %s, and its agent did not confirm taking it: it is never sent again", al.d.id(), m.def.Name)
		return
	}
	if err == nil {
		err = errors.New("typed without its Enter")
	}
	r.note(session.ActivityError, "decision %s's answer was not entered into %s: %v", al.d.id(), m.def.Name, err)
}

// lineDone follows a decision's line that ended, now or once its program
// took it (ErrSubmitPending): an answer's delivery row, entered or
// untyped (I6), and its mirror withdrawn; a notice's line (a
// supersession's, a cancel's, the operator's request for more) answers
// nothing, and leaves the decision's mirror be. The caller holds no lock.
func (e *Engine) lineDone(r *run, al *answerLine, res session.SubmitResult, err error) {
	if al.notice {
		return
	}
	switch {
	case err == nil && res.Entered:
		e.lineEnded(r, al.d, ledgerEntered, "")
	case res.Unconfirmed:
		// Sent into a chat, its agent not saying it took it: uncertain, as
		// a restart finds a typing without its end, and never sent again.
		e.lineEnded(r, al.d, ledgerUncertain, errWords(err))
	default:
		e.lineEnded(r, al.d, ledgerUntyped, errWords(err))
	}
	e.withdrawMirror(al.a, al.d)
}

// errWords is an error in words.
func errWords(err error) string {
	if err == nil {
		return "its Enter was not written"
	}
	return session.CleanMessage(err.Error())
}
