// Mirror of internal/proto (see docs/protocol.md). Keep both in sync.

import type { NvimHolds } from './nvimHold'

export const FrameType = {
  Output: 0x01,
  Input: 0x02,
  Control: 0x03,
  Scrollback: 0x04,
  Signal: 0x05,
  File: 0x06,
  Chunk: 0x07,
  /** client -> owner: one part of a file save (design round 12, F6). */
  FileWrite: 0x08,
  /** owner -> client: a decision link's lane reply (see Decision links, below). */
  Decision: 0x09,
  /** client -> owner: one action on a decision, to an owner whose welcome says `decisions`. */
  Decide: 0x0a,
  Relay: 0x10,
  /** owner -> client: a chat's entries and replies to its reads (see Chat sessions); never from a session in its terminal. */
  Transcript: 0x0b,
} as const

export const ProtoVersion = 1

/**
 * A hello of 0 × 0 follows the session's size (proto.HelloSize): a scaled tile or a quick reply never resizes a
 * session. Any other size a controller sends sets it, latest controller wins (docs/protocol.md, Resize policy).
 */
export const FOLLOW_SIZE = { cols: 0, rows: 0 } as const

/**
 * A hello's ask for the session's terminal as its state (proto.StateAsk, issue 1228): the emulator the page runs (STATE_FORMAT,
 * the xterm.js it bundles) and the rows of history its terminal keeps, 0 to MAX_STATE_LINES (0: the screen and the modes alone).
 */
export interface StateAsk {
  format: string
  lines: number
}
export const STATE_FORMAT = 'xterm-6.0.0'
/** The most rows of history a state ask names (proto.MaxStateLines), and the longest format (proto.MaxStateFormat). */
export const MAX_STATE_LINES = 5000
export const MAX_STATE_FORMAT = 32

/** The ask for a terminal that keeps `lines` rows of history: its real retention, held to 0 to MAX_STATE_LINES. */
export function stateAsk(lines: number): StateAsk {
  const n = Number.isFinite(lines) ? Math.trunc(lines) : 0
  return { format: STATE_FORMAT, lines: Math.min(MAX_STATE_LINES, Math.max(0, n)) }
}

/** What the SCROLLBACK frames after a welcome hold (the welcome's `replay`): a state, the raw output, or nothing. */
export type Replay = 'state' | 'raw' | 'none'

/**
 * What follows a welcome: its `replay` when it says one of the three, and otherwise the raw replay, which is what a welcome
 * without `replay` (a hello that did not ask, an older owner) is followed by.
 */
export function replayOf(w: Pick<Welcome, 'replay'>): Replay {
  return w.replay === 'state' || w.replay === 'none' ? w.replay : 'raw'
}

/** The longest line a `submit` control message carries, in bytes (proto.MaxSubmit). */
export const MAX_SUBMIT = 4096

/** A CONTROL frame's payload, in bytes as encoded (proto.MaxControl): each connection's bound, which does not grow. */
export const MAX_CONTROL = 8 * 1024

/**
 * Why a line was not sent when its `submit` or `answer`, encoded, would pass MAX_CONTROL (proto.ControlTooLargeWords, the same
 * words): JSON writes a quotation mark, a backslash, a tab or a line break as two bytes and another control character as six, so a
 * line within MAX_SUBMIT can pass it. The owner answers such a frame with them (`bad_frame`); the page refuses it first.
 */
export const CONTROL_TOO_LARGE =
  'not sent: the line is past 8 KiB as sent, where each quotation mark, backslash, tab or line break counts two bytes and each other control character six: shorten the line'

/** The page's own code for a line refused as CONTROL_TOO_LARGE: nothing was sent. */
export const TOO_LONG = 'too_long'

/** A session's name, in bytes (proto.MaxSessionName): a launch's and a rename's (PATCH /api/sessions/{id}); the server cuts one longer. */
export const MAX_SESSION_NAME = 120

/** An answer's bounds (proto.MaxQuestionID, MaxAnswerReqID, MaxAnswerInput): the question's id, the request's, a choice's keys, in bytes. */
export const MAX_QUESTION_ID = 32
export const MAX_ANSWER_REQ_ID = 32
export const MAX_ANSWER_INPUT = 48

/** The error code of an answer whose question is no longer the one waiting: answered by another reply first, or gone. Nothing was sent. */
export const QUESTION_ANSWERED = 'question_answered'

/**
 * The error code of an answer whose question mirrors a durable decision (the attention's `decision`): it is answered as that
 * decision, never as the session's question, and the message names it. Nothing was sent.
 */
export const ANSWER_DECISION = 'decision'

/** A durable decision's id where the protocol carries it (`dr-<n>`), in bytes (proto.MaxDecisionRef). */
export const MAX_DECISION_REF = 16

/**
 * A reply to the question a person was shown (`answer`, client → owner, controllers only; only to an owner whose welcome says
 * `answer`): `question` is that attention's `id`; exactly one of `input` (a choice's keys, written as INPUT is) and `text` (a line,
 * submitted as `submit` is). The owner writes nothing unless the question still waits, and answers `reqId` with `answer_ok` or an
 * `error` naming it (`question_answered` once the question no longer waits).
 */
export interface AnswerMsg {
  t: 'answer'
  reqId?: string
  question: string
  input?: string
  text?: string
}

/**
 * The owner's words for a line refused, nothing typed, because the agent's screen was not its prompt (`not_sent`, docs/protocol.md
 * `submit`): the palette shows them as they are; any other `not_sent` word is the session asking.
 */
export const NOT_AT_PROMPT_WORDS = "the agent's screen is not recognised as its prompt: nothing was typed. Look at its terminal."

/**
 * A line to type (`submit`, client → owner, controllers only), as a reply box does. With `reqId` (at most 32 bytes of printable
 * ASCII, to an owner whose welcome said `submitAck`, #322) the owner answers it with `submit_ok` once the line is entered, or an
 * `error` naming it (`not_sent` when `unlessWaiting` held it back from a session that asks, or when the line was refused with nothing
 * typed, its words saying why: a question on the screen, or, for an agent with a prompt shape, a screen that is not its prompt;
 * `input_failed` when the line was typed and not entered). Without `reqId` nothing is answered.
 */
export interface SubmitMsg {
  t: 'submit'
  text: string
  reqId?: string
  unlessWaiting?: boolean
  /**
   * Asks that a chat's agent get the line without its as-written mark, to expand its `@path` and run its `/command` (I19): sent
   * only by the Chat box, and only where this connection's welcome (or, after a move, its `way` message) said `expand`. The owner
   * honours it from the operator's own chat connection alone; anywhere else it refuses the line (`not_sent`), nothing written.
   * Absent means the mark.
   */
  expand?: boolean
  /**
   * With `reqId`, asks to be told which transcript entry the line made (`submit_entry`), sent only where the owner's welcome said
   * `submitEntry`: the Chat box's lines ask it (usePendingLine, sendChatLine). It is no acknowledgement: the request's word still comes.
   */
  wantEntry?: boolean
}

/**
 * Which transcript entry a `submit` asking `wantEntry` made (`submit_entry`, owner → that connection alone): `reqId` the request (1 to
 * MAX_ANSWER_REQ_ID bytes of printable ASCII, no space), `seq` the entry's (a whole number above zero). Sent once the chat took the
 * line, before the entry's own TRANSCRIPT frame, before or after the request's own word; never in a terminal, nor for a line refused.
 */
export interface SubmitEntryMsg {
  t: 'submit_entry'
  reqId: string
  seq: number
}

/** A `submit_entry` read strictly: its request and its entry as ruled, else null (it is dropped). */
export function decodeSubmitEntry(m: unknown): SubmitEntryMsg | null {
  if (!m || typeof m !== 'object') return null
  const x = m as Record<string, unknown>
  if (x.t !== 'submit_entry' || typeof x.reqId !== 'string' || typeof x.seq !== 'number') return null
  if (x.reqId.length === 0 || byteLength(x.reqId) > MAX_ANSWER_REQ_ID || !printableASCII(x.reqId)) return null
  if (!Number.isSafeInteger(x.seq) || x.seq <= 0) return null
  return { t: 'submit_entry', reqId: x.reqId, seq: x.seq }
}

/** A chat message's text, in bytes after cleaning (proto.MaxChatText); the composer counts from CHAT_COUNTER_FROM. */
export const MAX_CHAT_TEXT = 2048
export const CHAT_COUNTER_FROM = 1536
/** One connection may post this many a second, this many at once (proto.ChatRatePerSecond, ChatBurst). */
export const CHAT_RATE_PER_SECOND = 10
export const CHAT_BURST = 20
/** The `to` of a post that is also typed into this session's agent. */
export const CHAT_TO_AGENT = 'agent'

export type ChatScope = 'session' | 'run'
export type ChatKind = 'message' | 'system' | 'sent_to_agent' | 'question'
/** Who a chat message is from: the viewer's subscription, as the roster names it. */
export interface ChatBy {
  id: string
  name: string
  /** `agent` on a question: the agent's, no viewer's. */
  role: Role | 'agent'
}
/** One message of a chat (`chat`, owner → client): a message, a join or leave line about `by`, or a marker that `by` typed `ref` into the agent (`to` names a run's member). */
export interface ChatMessage {
  t: 'chat'
  id: string
  at: string
  scope: ChatScope
  kind: ChatKind
  by: ChatBy
  text?: string
  ref?: string
  to?: string
  on?: string
  /** `answered` names, in `ref`, the question `by` answered, `text` the label of the choice picked when it was one (never a line typed: it may be a credential; #364); `withdrawn` one that left without an answer through Conductor, `text` saying why: `terminal` (keys typed there answered it) or `agent` (it moved on). */
  event?: 'join' | 'leave' | 'answered' | 'withdrawn'
  /** The sender's own id of the post, echoed. */
  nonce?: string
  /** A question's choices (at most 6), typed as the attention's are. */
  options?: AttentionOption[]
  /** Lines of a file the message is about (F7). */
  quote?: ChatQuote
}
/** A viewer's post (`chat`, client → owner). */
export interface ChatPost {
  t: 'chat'
  nonce?: string
  scope?: ChatScope
  text: string
  on?: string
  to?: string
  /** Lines of a file the message is about (design round 12, F7). */
  quote?: ChatQuote
}
/** Types a kept message into the agent (`chat_send`, client → owner, controllers only). */
export interface ChatSend {
  t: 'chat_send'
  ref: string
  scope?: ChatScope
  to?: string
}
/** The kept chat replayed to a new viewer, oldest first; `more` says another frame follows. */
export interface ChatHistory {
  t: 'chat_history'
  scope: ChatScope
  messages: ChatMessage[]
  more?: boolean
}
/** One person on a run's chat: a viewer of any member, one row per name; `on` is the member they look at, when one. */
export interface ChatPerson {
  id: string
  name: string
  role: Role
  on?: string
}
/** Who is on a run's chat (`chat_roster`, owner → client), sent to every member's viewers as any member's roster changes; `count` counts everyone, `list` the first 32. */
export interface ChatRoster {
  t: 'chat_roster'
  scope: 'run'
  count: number
  list: ChatPerson[]
}

export const CloseCode = {
  Normal: 1000,
  GoingAway: 1001,
  ProtocolError: 4400,
  Unauthorized: 4401,
  Forbidden: 4403,
  NotFound: 4404,
  TooManyViewers: 4409,
  SessionEnded: 4410,
} as const

export type Role = 'view' | 'control'
export type AttentionState = '' | 'working' | 'needs_input' | 'done'

export type AttentionKind = '' | 'permission' | 'prompt' | 'done'

/** A quick-reply choice; `input` is exactly what a client sends as INPUT. */
export interface AttentionOption {
  label: string
  input: string
  /**
   * The choice lasts beyond this one answer (a permission mode: a dialog's "switch to auto mode"; an approval that is remembered:
   * Codex's "Always allow"): no number key, never offered first (#288, #716).
   */
  mode?: boolean
}

export interface Attention {
  state: AttentionState
  message?: string
  source?: string
  since?: string
  kind?: AttentionKind
  options?: AttentionOption[]
  /** The question's id, new with each change (absent with the empty state and from an older owner): a reply to it names it (`answer`). */
  id?: string
  /**
   * `terminal` for a question that keys typed in the session's terminal have answered, shown still while the program's dialog is
   * on the screen: no page offers it (`liveAttention`, #258).
   */
  answered?: 'terminal'
  /**
   * The path of the plan the question asks approval for (Claude Code's ExitPlanMode, #289), which the session reads and saves as the
   * folder's files: a page offers to open it. Absent from any other question, and from an older owner.
   */
  plan?: string
  /**
   * The durable decision the question mirrors (`dr-<n>`, at most MAX_DECISION_REF bytes; Program item DR1): it is answered only as
   * that decision, so a page offers it no reply, choice or number key (`decisionOf`), and an `answer` naming it is refused
   * (`decision`). Absent from every other question, and from an older owner.
   */
  decision?: string
}
export type TransportKind = 'ws' | 'webrtc' | 'relay'

/** One attached client, as listed in the `viewers` roster. */
export interface ViewerInfo {
  id: string
  name: string
  role: Role
  /** Label of the share link the viewer joined through, if any. */
  link?: string
  since: string
  lastInputAt?: string
  /** A connection for a run's chat alone (`hello.chatOnly`): left out of a session's `viewers`, on the run's roster. */
  quiet?: boolean
}

/** One line of a session's activity log (`activity` control message). */
export interface ActivityEntry {
  at: string
  type:
    | 'attention' | 'input' | 'join' | 'leave' | 'link' | 'status'
    | 'progress' | 'artifact' | 'handoff' | 'tool_use' | 'tool_denied' | 'error' | 'file'
  by?: string
  byName?: string
  message?: string
  /** `artifact`: where the result lives (≤ 2048 bytes). Stored as sent: link it only when it is http(s). */
  url?: string
  /** `handoff`: who the work goes to (≤ 40 characters). */
  to?: string
  /** `tool_use`, `tool_denied`, `error`, `file`: the tool involved (≤ 100 bytes). */
  tool?: string
  /** `file`: what the agent did to the file, and its path as the agent named it (≤ 1024 bytes). `input`: `typed` for a line Conductor typed into the session (a crew's prompt, a broadcast), absent for a reply to a question. */
  op?: 'read' | 'edit' | 'write' | 'delete' | 'typed'
  path?: string
  /** GET /api/events only: for an attention entry, the state it records. Absent from a session's own replay and from an older host's entries. */
  state?: 'needs_input' | 'working' | 'done'
  /**
   * GET /api/events only: the entry reached the server late (its host recorded it while its connection was down, or sent it
   * again): shown in its order, never a live event, so it changes no badge and tells no listener (no browser notification, no
   * wall, no jump). Absent otherwise.
   */
  late?: boolean
}

/** Data of an `activity` event on GET /api/events: an activity entry and the session it belongs to. */
export type SessionActivity = ActivityEntry & { sessionId: string }

/**
 * What this machine has left, and what the crews take of it, as the server tells every page (`event: room` of `GET /api/events`, docs/protocol.md): at
 * every look it takes at the machine, and the last one as the page's stream opens. A size that could not be read is null.
 */
export interface Room {
  diskFreeBytes: number | null
  diskTotalBytes: number | null
  memoryAvailableBytes: number | null
  memoryTotalBytes: number | null
  /** What the next crew waits for, "9.9 GB of disk free, less than 10 GB"; absent while nothing is low, and where crews do not wait. */
  low?: string
  /** The crews at work or waiting, those with the most memory first, at most 20. */
  crews: Array<{ run: string; memoryBytes: number; diskBytes: number }>
  /** What all of them hold; what every crew's folders take; those of the crews that ended among them; the packages they share. */
  memoryBytes: number
  diskBytes: number
  leftBytes: number
  packagesBytes: number
  /** The heavy work (the checks of crews' results, and what their agents hand over), what is at work before what waits for its turn, at most 12. */
  line: RoomTurn[]
  /** How much waits for its turn, over all of it. */
  waiting: number
}

/** A piece of heavy work: whose, its command, and since when that waits for its turn (`waits`), or runs. */
export interface RoomTurn {
  run: string
  task: string
  attempt: number
  what: string
  since: string
  waits?: boolean
}

/** What a run took so far (crew.Took); a number that was not read is absent. */
export interface RunTook {
  /** Processor time, over all its processors. */
  cpuSeconds: number
  /** The most its programs held at once. */
  memoryBytes?: number
  /** What its folders held as it ended, without the packages they share. */
  diskBytes?: number
  /** What its agents' models were sent, and what they wrote. */
  tokensIn?: number
  tokensOut?: number
  /** How many of its agents' sessions ended without a count of theirs. */
  uncounted?: number
}

/** A browser an agent's links open in (#436): the catalog's `browser` (internal/catalog/browser.go). */
export interface AgentBrowser {
  /** chrome, edge, firefox, brave or safari; absent is the computer's default browser. */
  name?: 'chrome' | 'edge' | 'firefox' | 'brave' | 'safari'
  /** A Chromium profile directory (`Profile 2`), for chrome, edge and brave alone; at most 100 characters. */
  profile?: string
}

/**
 * Data of an `open` event on GET /api/events (#436, docs/protocol.md "Opening a link"): a link an agent opened (≤ 2048 bytes), the
 * browser its settings name, and whether it waits for a desktop app to claim it (`pending`) or is offered in the workbench because
 * none did (`offered`). At most 15,200 bytes of data.
 */
export interface OpenEvent {
  id: string
  sessionId: string
  url: string
  browser?: AgentBrowser
  state: 'pending' | 'offered'
}

/**
 * Data of a `decision` event on GET /api/events (Program item DR1, docs/protocol.md "Decisions"): a durable decision changed
 * (opened, answered, applied, superseded, cancelled, commented), sent after each commit, for a page to read it again with
 * `GET /api/decisions/{id}`. `task` is the asking task's, absent for a plan's gate. At most 256 bytes of data
 * (`MAX_DECISION_EVENT`).
 */
export interface DecisionEvent {
  id: string
  run: string
  task?: string
  state: 'open' | 'answered' | 'applied' | 'superseded' | 'cancelled' | 'expired'
  rev: number
}

/** The bound of a `decision` event's data, in bytes (internal/api, maxDecisionEvent). */
export const MAX_DECISION_EVENT = 256

/**
 * A comparison's block of a crew (docs/protocol.md, "A comparison's crew"; internal/crew Compare): 1 to 12 criteria, 2 to 4 candidates, each
 * a work task of the crew named once. The crew routes take and answer it with the rest of the crew; the server holds it to its rules
 * (`400 invalid_crew` in their words), `selector` refused when set.
 */
export interface CrewCompare {
  criteria: CrewCriterion[]
  candidates: CrewCandidate[]
  brakeman?: boolean
  selector?: string
}

/** A criterion of a comparison: an `id` as a task's, unique, and a `text` of 1 to 500 characters on one line. */
export interface CrewCriterion {
  id: string
  text: string
}

/** A candidate of a comparison: its task, and the approach it is to take (at most 2,000 characters). */
export interface CrewCandidate {
  task: string
  approach?: string
}

/**
 * The decide grant (docs/protocol.md "Decisions", docs/plans/decide-grant.md; internal/proto/decide.go): a principal an identity
 * provider gives `decide` and not `admin` is admitted to `GET /api/me`, `GET /api/me/decisions` and the read and the respond
 * route of a decision given to the grant, and is answered by every other route as without it.
 */
export const GRANT_DECIDE = 'decide'

/** `GET /api/me`: who the credential is and the grants it holds here; at most MAX_ME_REPLY bytes. */
export interface MeReply {
  subject?: string
  name?: string
  grants: string[]
}
export const MAX_ME_REPLY = 1024

/** Where the identity provider's sign-in stands (docs/protocol.md, `GET /api/signin`; ext.SignInState). */
export type SignInState = 'signed-out' | 'starting' | 'code' | 'signed-in'

/**
 * `GET`, `POST` and `DELETE /api/signin` (admin): the identity provider's sign-in, or `{supported: false}` where none is offered; at
 * most MAX_SIGNIN_REPLY bytes. `who` only in `signed-in`; `code`, `url` (https, by the rule docs/protocol.md states) and `expires`
 * (RFC 3339, in UTC) only in `code`; `why` in any; `who` and `why` one line with no control character, sent without their
 * characters of Unicode's Cf, Zl and Zp, and trimmed of white space at both ends. A 503 is SIGNIN_UNAVAILABLE_CODE (the
 * provider was not asked, refused, or gave a status the server does not take) or SIGNIN_STATUS_UNKNOWN_CODE (a begin or a
 * sign-out that may have been taken, its status not known yet).
 */
export interface SignInReply {
  supported: boolean
  state?: SignInState
  who?: string
  code?: string
  url?: string
  expires?: string
  why?: string
}
export const MAX_SIGNIN_REPLY = 1024
export const SIGNIN_UNAVAILABLE_CODE = 'signin_unavailable'
export const SIGNIN_STATUS_UNKNOWN_CODE = 'signin_status_unknown'
/** The bounds of SignInReply's fields, in bytes (ext.MaxSignInWho and the rest). */
export const MAX_SIGNIN_WHO = 80
export const MAX_SIGNIN_CODE = 16
export const MAX_SIGNIN_URL = 200
export const MAX_SIGNIN_WHY = 120

/** `GET /api/me/decisions`: the open decisions that admit the caller, newest first; `cut` when more may await it. */
export interface DecideList {
  decisions: DecideEntry[]
  cut?: boolean
}
export interface DecideEntry {
  id: string
  rev: number
}
export const MAX_DECIDE_LIST = 16 * 1024
export const MAX_DECIDE_LIST_ENTRIES = 200

/** One of a decision's options as a decide view gives it, at the index a response's `choice` names. */
export interface DecideOption {
  label: string
  tradeoffs?: string
}

/** One of a decide principal's own responses: never its words or its actor. */
export interface DecideReceipt {
  k: number
  responseId: string
  /**
   * `counted`: an eligible approval that fills a place of a router's policy of several groups or a quorum above one; the decision stays
   * open until every place is filled. A counted approval that no longer counts (its sign-in could not be rechecked) reads `refused`
   * with the code `not_confirmed`, here and in the operator's read's `decision.responses` alike (its words there the server's, saying
   * "answer again" only while the decision is open). Its outcome is `refused`/`not_confirmed` only while the decision is open, and
   * `not_used` once it is answered or final.
   */
  status: 'accepted' | 'refused' | 'counted'
  /** A kept refusal's code; for a decide principal also `not_needed` and `already_counted` (unkept: no receipt) and `not_confirmed`. */
  code?: string
  rev: number
  at: string
  choice?: number
}

/**
 * How far a record under a router's policy is from its answer (`quorum` on the operator's read, `GET /api/decisions/{did}`, beside
 * `policyNow`; `proto.DecisionQuorum`): the places its groups' quorums ask for in all, how many the counted approvals that stand and
 * the approval that answered it (never a Reject or an override) fill now, and
 * each group's count, in the policy's order, named by its role (its label is the policy's). Absent for any other record. At most
 * MAX_DECISION_QUORUM bytes. A card says "1 of 2 for the architecture owner" from it.
 */
export interface DecisionQuorum {
  places: number
  filled: number
  groups: QuorumGroup[]
}
/** One group's count: `counted` places filled now, at most `quorum`; `met` when they are equal. */
export interface QuorumGroup {
  role: string
  quorum: number
  counted: number
  met: boolean
}
export const MAX_DECISION_QUORUM = 512

/** The outcome of a decide principal's own answer. */
export type DecideOutcome = 'applied' | 'waiting' | 'not_used' | 'refused'

/**
 * A decide principal's read of a decision (`GET /api/decisions/{did}`): every field while it is open; once answered or final,
 * `id`, `rev`, `own` and `outcome` alone. At most MAX_DECIDE_VIEW bytes.
 */
export interface DecideView {
  id: string
  rev: number
  state?: 'open'
  type?: 'clarification' | 'approval' | 'assignment'
  question?: string
  context?: string
  options?: DecideOption[]
  recommendation?: number
  uncertainty?: string
  authorizes?: string
  createdAt?: string
  own: DecideReceipt[]
  outcome?: DecideOutcome
  /** The newest own response's code, with `outcome: 'refused'`. */
  outcomeCode?: string
}
export const MAX_DECIDE_VIEW = 32 * 1024

/** The respond route's reply to a decide principal, and its refusal (the server's fixed words of the code). */
export interface DecideReply {
  receipt: DecideReceipt
  decision?: DecideView
}
export interface DecideRefusal {
  error: { code: string; message: string }
  receipt?: DecideReceipt
}
export const MAX_DECIDE_REPLY = MAX_DECIDE_VIEW + 1024
export const MAX_DECIDE_REFUSAL_WORDS = 200

/**
 * The decide page's own bounds (docs/protocol.md "Decisions"): at most DECIDE_CARDS cards open, each read and the list read one at a
 * time, the next due DECIDE_READ_EVERY ms after the last began while the tab is shown, each aborted at DECIDE_READ_WAIT ms. A new
 * answer is sent only on a view whose read began within the last DECIDE_FRESH_FOR ms on both the steady and the wall clock, and after
 * an answer was taken only on a view read after it; an answer whose outcome is not known is sent again whatever the view's age. The
 * list opens a card only while its own read is that fresh.
 */
export const DECIDE_CARDS = 4
export const DECIDE_READ_EVERY = 10_000
export const DECIDE_READ_WAIT = 10_000
export const DECIDE_FRESH_FOR = 25_000

/** A route's destinations (`POST /api/decisions/{did}/route`): the grant's beside the operator, a person and a responsibility. */
export type DecisionDestination =
  | { kind: 'operator' }
  | { kind: 'person'; name: string }
  | { kind: 'role'; name: string }
  | { kind: 'grant'; grant: typeof GRANT_DECIDE }
  /** Ask the registered decision router for a route again (SW1); `409 no_router` with none. */
  | { kind: 'router' }

/** The route to the grant's refusal on a server with no identity provider registered. */
export const NO_IDENTITY = 'no_identity'

/**
 * Data of a `capacity` event on GET /api/events (Program item AC1, docs/protocol.md "Capacity"): a reading of an agent's usage on
 * an account was kept, for a page to read its view again with `GET /api/capacity?agent=&account=`. It names the key, the reading's
 * state and when it was read, never a label, a folder or a figure. At most 512 bytes of data (`MAX_CAPACITY_EVENT`).
 */
export interface CapacityEvent {
  agent: string
  account: string
  state: 'ok' | 'signed_out' | 'key_paid' | 'unqualified' | 'error' | 'never_read'
  readAt: string
}

/** The bound of a `capacity` event's data, in bytes (internal/api, maxCapacityEvent). */
export const MAX_CAPACITY_EVENT = 512

export interface ICEServer {
  urls: string[]
  username?: string
  credential?: string
}

export interface Welcome {
  t: 'welcome'
  proto: number
  sessionId: string
  role: Role
  subscriberId?: string
  viewerId?: string
  cols: number
  rows: number
  /** The owner sizes the session by one viewer (round 14): `sizedBy` is that viewer's subscriber id ("" or absent: nobody holds it). */
  sizer?: boolean
  sizedBy?: string
  status: string
  scrollbackBytes: number
  transport: TransportKind
  fileView: boolean
  /** This connection may edit files (control, on a session whose `fileEdit` allows it), and the machine has `nvim`: `nvim_open` may be sent (design round 12, F8). */
  fileEdit?: boolean
  nvim?: boolean
  /** This connection may edit but not through Neovim, which is kept for the owner's own windows: a link's controller edits with the page's own keys and saves (`nvim` is then absent). */
  nvimOwnerOnly?: boolean
  /** The owner's Neovim says when keys are done (`settled`) and names refused keys; absent from an older owner, whose acknowledgement stands for it. */
  nvimSettled?: boolean
  /** The owner takes `chat` and `chat_send`; absent from an older owner, which must be sent neither. */
  chat?: boolean
  /** The session is a run's member with a run chat: scope `run` posts and sends, and `chat_roster`. */
  runChat?: boolean
  /** The owner takes `answer` and refuses one whose question no longer waits; absent from an older owner, which is sent none (replies go as INPUT and `submit`). */
  answer?: boolean
  /** The owner answers a `submit` naming a `reqId` with `submit_ok` or an `error` naming it, and takes `unlessWaiting` (#322); absent from an older owner, which types the line and says nothing. */
  submitAck?: boolean
  /** The owner takes a `submit`'s `wantEntry` and tells its sender which entry the line made (`submit_entry`); absent from an older owner, which is asked nothing. */
  submitEntry?: boolean
  /** This connection is a decision link's: it takes the lane's reads and `Decide` frames (see Decision links). Absent otherwise and from an older owner, which is sent none. */
  decisions?: boolean
  /** The session's working directory, from the owner itself, to a role that may read files (at most 4096 bytes; absent from an older owner): a guest's Files root. */
  cwd?: string
  iceServers?: ICEServer[]
  relayTimeoutMs?: number
  relayOnly?: boolean
  /** `protocol` on a chat (see Chat sessions), which sends TRANSCRIPT and no SCROLLBACK; absent for a session in its terminal, as from an older owner. */
  way?: 'protocol'
  /** A chat's messages reach the agent as written. */
  verbatim?: boolean
  /** What a chat's transcript keeps: its first and last seq (0 when none) and its mark, the resume point a hello carries. */
  transcript?: WelcomeTranscript
  /** The owner takes `interrupt`, a chat's Stop. */
  interrupt?: boolean
  /** The way a move pressed during a turn goes to at its end (see Moving between ways); absent while none is noted, and from an older owner. */
  noted?: SessionWay
  /** A move between ways is under way as the connection is welcomed (the `way` message's `moving`); absent otherwise, and from an older owner. */
  moving?: boolean
  /**
   * The session opens in Chat, and its terminal is shown meanwhile (the `way` message's `opens` and `opensShown`) as the connection is
   * welcomed: only on a session in its terminal, `opensShown` only beside `opens`; absent otherwise and from an older owner (the terminal).
   */
  opens?: boolean
  opensShown?: boolean
  /**
   * The session can still take a fresh move to Chat as the connection is welcomed (the `way` message's `fresh`): only on a session in its
   * terminal; absent otherwise and from an older owner.
   */
  fresh?: boolean
  /**
   * The owner takes this connection's `key` naming a standalone Escape (proto.Key): on a session that opens in Chat, or whose launch
   * could start a fresh chat, alone, whatever way the session runs in as the connection is welcomed (a chat's welcome too: no `way`
   * message says it); absent otherwise and from an older owner, to which a page sends no `key` (an older one closes on it). A page sends
   * one only while the session opens in Chat, or while it is `fresh` in its terminal.
   */
  escapeKey?: boolean
  /** The owner takes this connection's `permission_answer`: a chat's welcome to the operator's own connection alone, so only it is drawn a request's buttons. */
  permissionAnswer?: boolean
  /** The owner sends this connection's `submit` with `expand` for the agent to expand (I19): the operator's own chat connection alone, on a chat whose agent has an as-written mark. After a move, the `way` message says it again. */
  expand?: boolean
  /**
   * This connection's lines cannot reach this chat (a Codex chat takes the operator's own chat connection's alone): its box is not
   * drawn, OPERATOR_ONLY_LINE in its place. Only with `way: "protocol"`, never with `expand`; absent means it may write, as from an
   * older owner. After a move, the `way` message says it again.
   */
  noMessage?: boolean
  /**
   * What the SCROLLBACK frames before `ready` hold, to a hello that asked for a `state` alone (see The replay): absent to one that
   * did not and from an older owner, read as `raw` (replayOf).
   */
  replay?: Replay
}

/** Where a connection's lines cannot reach a chat (the welcome's and the `way` message's `noMessage`), in place of its box. */
export const OPERATOR_ONLY_LINE = "Only the person who runs this server, signed in to it directly, can message a Codex chat."

export type ControlMessage =
  | Welcome
  | { t: 'ready' }
  /** `by` names the viewer that sizes the session now (absent: nobody holds the size) when the welcome said `sizer` (round 14). */
  | { t: 'resize'; cols: number; rows: number; by?: string }
  | { t: 'status'; status: string; exitCode?: number }
  | { t: 'attention'; state: AttentionState; message?: string; source?: string; kind?: AttentionKind; options?: AttentionOption[]; id?: string; answered?: 'terminal'; plan?: string; decision?: string }
  /** The owner took the answer `requestId`: its keys are written, or its line accepted. */
  | { t: 'answer_ok'; requestId: string }
  /** The owner entered the line of the submit `requestId` (#322): its text typed and its Enter written. */
  | { t: 'submit_ok'; requestId: string }
  /** Which entry the submit `reqId` made (SubmitEntryMsg): handed to its waiter, never settling it. */
  | SubmitEntryMsg
  | { t: 'viewers'; count: number; list?: ViewerInfo[] }
  | { t: 'activity'; at: string; type: ActivityEntry['type']; by?: string; byName?: string; message?: string; url?: string; to?: string; tool?: string; op?: ActivityEntry['op']; path?: string }
  | { t: 'error'; code: string; message: string; requestId?: string }
  | NvimEvent
  | { t: 'pong'; ts: number }
  | ChatMessage
  | ChatHistory
  | ChatRoster
  | DecideOkMsg
  | DecideRefusedMsg
  | DecisionsChangedMsg
  /** The owner asked the agent to stop the turn (`interrupt` of that `reqId`); the turn's end follows in the transcript. */
  | { t: 'interrupt_ok'; requestId: string }
  /** The owner did what a `held_line` of that `reqId` asked; the entry's change follows in the transcript. */
  | { t: 'held_ok'; requestId: string }
  | WayMessage
  | FreshMessage

export interface FileEntry {
  name: string
  dir: boolean
  size: number
}

/** One changed file of a `status` reply: the path from the tree's top, M A D R or ? (untracked), its lines against the base. */
export interface FileChange {
  path: string
  /** A rename's old path, in a `commit` reply. */
  from?: string
  status: 'M' | 'A' | 'D' | 'R' | '?'
  added?: number
  removed?: number
  binary?: boolean
}

/** One commit of a `log` or `commit` reply (design 4e). `at` is the committer's time, RFC 3339; `body` comes with a `commit` reply only. */
export interface CommitInfo {
  sha: string
  short: string
  subject: string
  body?: string
  author?: string
  at: string
  parent?: string
  parents?: number
}

/**
 * What a file request may ask for beyond a read: git `status` against `base` (HEAD when empty), `show` of the path at `rev`, `log` (the
 * commits on HEAD after `base`, or since the session started), `commit` (commit `rev`'s files against its first parent), `find`,
 * `touched`, or `plans` (the agent's plans outside the working directory, #289: the path ignored, answered with kind `plans`).
 */
export interface FileGetExtra {
  op?: 'status' | 'show' | 'log' | 'commit' | 'find' | 'touched' | 'plans'
  base?: string
  rev?: string
}

/** How a page reads a file (or asks git) over its terminal's connection. */
export type FileRequester = (path: string, stat?: boolean, extra?: FileGetExtra) => Promise<FileResponse>

export interface FileHeader {
  reqId: string
  path: string
  kind: 'file' | 'dir' | 'error' | 'status' | 'show' | 'log' | 'commit' | 'written' | 'find' | 'touched' | 'plans'
  /** A `find` reply: the files under `path` whose name holds the words, as paths from it (at most 200). */
  matches?: string[]
  /** A `touched` reply: the files the agent touched since the session started, one per file, the most recently touched first. */
  touched?: TouchedFile[]
  /**
   * A `file` reply's sha256 (hex) and mtime: what a save sends back to tell a file changed on disk since (F6); absent when the read was
   * cut. A `written` reply carries the saved file's; an `error` of code `changed_on_disk` the file's now, with the last file event on it.
   */
  sha256?: string
  mtime?: string
  by?: string
  tool?: string
  at?: string
  /** A `file` reply the owner takes no save of (one in a repository's .git): the editor shows it read only, Neovim does not open it. */
  readOnly?: boolean
  /** A `log` reply: the commits newest first, and the time they start from when no base was asked for. A `commit` reply: the commit (its files in `changes`). */
  commits?: CommitInfo[]
  since?: string
  commit?: CommitInfo
  /** A `status` reply: the branch checked out, the base's short id (empty when it does not resolve), the changes and their totals. */
  branch?: string
  base?: string
  rev?: string
  changes?: FileChange[]
  added?: number
  removed?: number
  size?: number
  truncated?: boolean
  binary?: boolean
  mime?: string
  exists: boolean
  entries?: FileEntry[]
  error?: { code: string; message: string }
}

/** One file of a `touched` reply (round 13, G1): the latest op, every op seen, how many touches, the latest's tool and agent, the first and latest times. */
export interface TouchedFile {
  path: string
  op: 'read' | 'edit' | 'write' | 'delete'
  ops?: Array<'read' | 'edit' | 'write' | 'delete'>
  count: number
  tool?: string
  by?: string
  first: string
  last: string
}

export interface FileResponse {
  header: FileHeader
  body: Uint8Array
}

const encoder = new TextEncoder()
const decoder = new TextDecoder()

export function encodeFrame(type: number, payload: Uint8Array): Uint8Array<ArrayBuffer> {
  const out = new Uint8Array(1 + payload.length)
  out[0] = type
  out.set(payload, 1)
  return out
}

export function encodeJSONFrame(type: number, value: unknown): Uint8Array<ArrayBuffer> {
  return encodeFrame(type, encoder.encode(JSON.stringify(value)))
}

export function encodeControl(value: Record<string, unknown>): Uint8Array<ArrayBuffer> {
  return encodeJSONFrame(FrameType.Control, value)
}

/** Whether a CONTROL frame (encodeControl's) is within MAX_CONTROL, which the owner reads no frame past (CONTROL_TOO_LARGE). */
export function controlFits(frame: Uint8Array): boolean {
  return frame.length - 1 <= MAX_CONTROL
}

export function encodeInput(data: Uint8Array): Uint8Array<ArrayBuffer> {
  return encodeFrame(FrameType.Input, data)
}

/** The one key a `key` message names (proto.KeyEscape): a standalone Escape. */
export const KEY_ESCAPE = 'escape'
/** A `key` message's payload bound, in bytes (proto.MaxKeyMessage). */
export const MAX_KEY_MESSAGE = 64

/**
 * A `key` message (proto.Key): the key a person pressed, told as that whole key apart from the bytes the terminal writes for it, to an
 * owner whose welcome says `escapeKey`. The owner writes its bytes (0x1b) in their turn among the connection's keys; on a session launched
 * to open in Chat, its opening alive or over, it is exempt, and answers the startup question, only when the session has observed that
 * question's form as asked, the observation still holds when the key is committed, the form offers Escape and no terminal report is
 * left unfinished before the key, and a write anywhere else; on a session not launched to open in Chat that can still take a fresh
 * move to Chat, always a write, which ends the fresh fact.
 */
export function encodeKey(key: typeof KEY_ESCAPE): Uint8Array<ArrayBuffer> {
  return encodeControl({ t: 'key', key })
}

export function encodeText(text: string): Uint8Array {
  return encoder.encode(text)
}

export interface Frame {
  type: number
  payload: Uint8Array
}

export function decodeFrame(data: ArrayBuffer | Uint8Array): Frame | null {
  const bytes = data instanceof Uint8Array ? data : new Uint8Array(data)
  if (bytes.length === 0) return null
  return { type: bytes[0]!, payload: bytes.subarray(1) }
}

export function parseJSON<T = Record<string, unknown>>(payload: Uint8Array): T | null {
  try {
    return JSON.parse(decoder.decode(payload)) as T
  } catch {
    return null
  }
}

export function decodeText(payload: Uint8Array): string {
  return decoder.decode(payload)
}

/** A save from the editor (design round 12, F6): the parts are at most MAX_WRITE_PART bytes, the file at most 1 MiB. */
export const MAX_WRITE_PART = 32 * 1024
export const MAX_WRITE_BYTES = 1024 * 1024
/** A part's JSON header is at most this many bytes (proto.MaxWriteHeader): past it the owner cannot read the part, nor answer the save. */
export const MAX_WRITE_HEADER = 4 * 1024
export interface FileWriteOptions {
  /** The sha256 of the file as it was read: the owner refuses with `changed_on_disk` when the file differs now. */
  baseSha256?: string
  /** Save anyway, over a file changed on disk. */
  force?: boolean
  /**
   * Called once when the save has had no answer for 20 s. It goes on waiting while the connection lives (the owner answers every
   * save, and a relayed one may be slowed on its way), so the page can say it is still on its way.
   */
  onSlow?: () => void
}
/** How a page saves a file over its terminal's connection: the reply is the FILE frame, kind `written` or `error`. */
export type FileWriter = (path: string, data: Uint8Array, opts?: FileWriteOptions) => Promise<FileResponse>

/** The parts of a save: [offset, end) ranges of at most size bytes, one (empty) part for an empty file. */
export function writeParts(length: number, size = MAX_WRITE_PART): Array<[number, number]> {
  const out: Array<[number, number]> = []
  for (let off = 0; off < length || off === 0; off += size) {
    out.push([off, Math.min(off + size, length)])
    if (off + size >= length) break
  }
  return out
}

/** One part of a save: [type][8-byte reqId][uint32 headerLen][JSON header][bytes], the FILE frame's layout. */
export function encodeFileWrite(header: { reqId: string; path: string; offset: number; total: number; baseSha256?: string; force?: boolean }, part: Uint8Array): Uint8Array<ArrayBuffer> {
  const hb = encoder.encode(JSON.stringify(header))
  const out = new Uint8Array(1 + 8 + 4 + hb.length + part.length)
  out[0] = FrameType.FileWrite
  out.set(encoder.encode(header.reqId).subarray(0, 8), 1)
  new DataView(out.buffer).setUint32(9, hb.length)
  out.set(hb, 13)
  out.set(part, 13 + hb.length)
  return out
}

// FILE payload: [8-byte reqId][uint32 headerLen][JSON header][bytes]
export function decodeFile(payload: Uint8Array): FileResponse | null {
  if (payload.length < 12) return null
  const view = new DataView(payload.buffer, payload.byteOffset, payload.byteLength)
  const headerLen = view.getUint32(8)
  if (12 + headerLen > payload.length) return null
  const header = parseJSON<FileHeader>(payload.subarray(12, 12 + headerLen))
  if (!header) return null
  return { header, body: payload.subarray(12 + headerLen) }
}

// Reassembles Chunk frames ([uint16 msgId][uint32 total][uint32 offset][data])
// into the original frame bytes.
export class ChunkAssembler {
  private buffers = new Map<number, { data: Uint8Array; received: number }>()

  push(payload: Uint8Array): Uint8Array | null {
    if (payload.length < 10) return null
    const view = new DataView(payload.buffer, payload.byteOffset, payload.byteLength)
    const id = view.getUint16(0)
    const total = view.getUint32(2)
    const offset = view.getUint32(6)
    const data = payload.subarray(10)
    if (offset + data.length > total || total > 4 * 1024 * 1024) return null
    let entry = this.buffers.get(id)
    if (!entry) {
      entry = { data: new Uint8Array(total), received: 0 }
      this.buffers.set(id, entry)
    }
    entry.data.set(data, offset)
    entry.received += data.length
    if (entry.received >= total) {
      this.buffers.delete(id)
      return entry.data
    }
    return null
  }
}

/**
 * Whether a close says the session ended: 4410 `session ended`, after its `session_ended` error, which a viewer attached through a
 * link is closed with as the session ends (its links end with it), its last output first, on a server session and a hosted one
 * alike; not a host that went away (4410 `host disconnected`), nor a link revoked or expired (4403).
 */
export function closedByTheEnd(code: number, reason: string): boolean {
  return code === CloseCode.SessionEnded && reason === 'session ended'
}

export function closeReason(code: number, reason: string): string {
  switch (code) {
    case CloseCode.Normal:
      return 'Connection closed'
    case CloseCode.GoingAway:
      return 'Server is restarting'
    case CloseCode.Unauthorized:
      return 'Not authorized for this session'
    case CloseCode.Forbidden:
      // A link that reached its expiry is closed with the same code as a revoked one; the reason (and the `expired` error before it) tells them apart.
      // An identity provider's principal the provider no longer admits is closed so too, with no link to name (`access revoked`).
      if (reason === 'access revoked') return 'Your access to this session was revoked'
      return reason === 'link expired' ? 'This share link expired' : 'This share link was revoked'
    case CloseCode.NotFound:
      return 'Session not found'
    case CloseCode.TooManyViewers:
      return 'Too many viewers on this session'
    case CloseCode.SessionEnded:
      return reason || 'Session ended'
    case CloseCode.ProtocolError:
      return 'Protocol error'
    case 1006:
      return 'Connection lost'
  }
  return reason || `Connection closed (${code})`
}

/**
 * Host control connection (`/ws/host`, docs/protocol.md): a host asks the
 * server for a share link to its session and the server answers, or refuses
 * with an `error` naming the request. The web never sends these; they are
 * mirrored here with their limits, as every message is.
 */
export interface HostLinkMessage {
  t: 'link'
  /** ≤ 32 bytes. */
  requestId: string
  role: 'view' | 'control'
  /** ≤ 86400 (a day). */
  ttlSeconds?: number
  /** ≤ 120 bytes. */
  label?: string
}

export interface HostLinkCreatedMessage {
  t: 'link_created'
  requestId: string
  url: string
  /** `conductor://<host>/join/<token>`, which the desktop app opens itself. */
  invite: string
  linkId: string
  role: 'view' | 'control'
  label?: string
  expiresAt?: string
}

export interface HostLinkRevokeMessage {
  t: 'link_revoke'
  /** ≤ 32 bytes. */
  requestId: string
  /** ≤ 64 bytes: a linkId from link_created. */
  linkId: string
}

export interface HostLinkRevokedMessage {
  t: 'link_revoked'
  requestId: string
  linkId: string
}

/**
 * server → host: a link no longer opens what the connection carries. ended (a switchyard's open admission past its bound) says
 * the link itself opens nothing any more, so the publisher stops listing it; absent from an older switchyard and every other end.
 */
export interface HostLinkGoneMessage {
  t: 'link_gone'
  /** ≤ 64 bytes. */
  linkId: string
  ended?: boolean
}

/** A host connection may ask for this many links a minute (a revoke is never counted). */
export const HOST_LINK_REQUESTS_PER_MINUTE = 5
/** A link id in a revoke is at most this long. */
export const HOST_MAX_LINK_ID = 64

/** What a host's register says of the host and its session that fixes the session's id across a server restart (docs/protocol.md). */
export interface HostIdentity {
  /** A secret of the host process: with the session's local id, the session's id on the server. Never shown or logged. */
  instance?: string
  /** The session's id on the host. */
  localId?: string
}
/** The bounds of HostIdentity's fields. */
export const HOST_MAX_INSTANCE = 64
export const HOST_MAX_LOCAL_ID = 64

/**
 * What a host's register says of its machine (docs/protocol.md, Host control connection), each optional: an older host
 * sends neither `machine` nor `platform`. A register with a `machine` out of its form is refused whole; a `platform` or a
 * `version` out of its form is not kept and the register stands. A host sends `machine` and `platform` only to a server
 * whose upgrade carried its key; a switchyard keeps none of the three.
 */
export interface HostMachine {
  /**
   * Exactly HOST_MAX_MACHINE lowercase hex digits: a key for the host's machine made from its machine id and the key this
   * server sent in the upgrade's `Conductor-Server-Key` header, never the id itself. The server keeps and serves only a hash
   * of it (a session's `hostKey`).
   */
  machine?: string
  /** `<GOOS>/<GOARCH>`, with `+wsl` inside WSL: kept when at most HOST_MAX_PLATFORM bytes of `^[a-z0-9]{1,15}/[a-z0-9]{1,15}(\+wsl)?$`. */
  platform?: string
  /** The host's release, kept when at most HOST_MAX_VERSION bytes of `^[0-9A-Za-z][0-9A-Za-z.+_-]*$`. */
  version?: string
}
/** The bounds of HostMachine's fields. */
export const HOST_MAX_MACHINE = 32
export const HOST_MAX_PLATFORM = 32
export const HOST_MAX_VERSION = 64

/**
 * Routed answers (the decision seam, docs/protocol.md, Host control connection): what a host's
 * register says when it takes `answer_as` and sends `kept`. `conductor host` says it; a server
 * publishing to a switchyard never does; an older host leaves it out.
 */
export interface HostAnswerAsInfo {
  answerAs?: boolean
}

/**
 * Forms (docs/protocol.md, Host control connection, #970): what a host's register says when it reads a
 * recipe's forms by the form's rules (Codex's MCP tool approval), so that the owner's own server puts
 * them in `registered.recipe`. A bool. `conductor host` says it; a server publishing to a switchyard
 * never does; an older host leaves it out and an older server ignores it.
 */
export interface HostFormsInfo {
  forms?: boolean
}

/**
 * The prompt shape (docs/protocol.md, Host control connection, #1093): what a host's register says when its session judges a
 * line by the agent's prompt shape, so that a server puts the shape in `registered.recipe` (`promptShape`). A bool. `conductor
 * host` says it; a server publishing to a switchyard never does; an older host leaves it out and is sent no shape, and an older
 * server ignores it.
 */
export interface HostPromptShapeInfo {
  promptShape?: boolean
}

/** host → server, on `attention`, from a host that said answerAs: the questions its session keeps without showing them. */
export interface HostAttentionKept {
  /** At most HOST_MAX_KEPT question ids (1–32 bytes of printable ASCII each); a message past that is dropped whole. */
  kept?: string[]
}
export const HOST_MAX_KEPT = 2

/**
 * host → server, on `attention`: the host's session's agent reports its turns (its `Info.turns`, from the same snapshot as the
 * attention). The server's copy learns `true` and never clears it on a message without it; an older host sends none and an older
 * server ignores it. A bool: the message's bound does not change.
 */
export interface HostAttentionTurns {
  turns?: boolean
}

/**
 * The part of a host's attention message that only a server whose registered said activitySeq is sent: retold, on the retell
 * as its connection began, of a question its session was asked before it: the server pages that question once, as a live
 * event, when its copy does not hold it already (its entries come late and page no one). A bool. The web never sends it.
 */
export interface HostAttentionRetold {
  retold?: boolean
}

/**
 * server → host, on `attention`: the agent's own name for the turn the report belongs to (Codex's turn id), as the
 * attention route took it (its `turnId`). The host's session records a turn's end told twice once. At most
 * HOST_MAX_TURN_ID bytes: a letter or a digit, then letters, digits and `._:-`; a host takes a frame whose name is out
 * of that without the name, and an older host ignores it. The web never sends it.
 */
export interface HostAttentionTurnId {
  turnId?: string
}
export const HOST_MAX_TURN_ID = 128

/**
 * server → host, only to a host whose register said answerAs, never from a switchyard: an answer
 * a decision router or a provider holds for the question the host's session shows, applied there
 * under the question's claim, the first answer winning. The web never sends it.
 */
export interface HostAnswerAsMessage {
  t: 'answer_as'
  /** The question's id: 1–32 bytes of printable ASCII. */
  question: string
  /** Exactly one of input (a choice's keys, at most 48 bytes, one of the question's own) and text (a line, at most 4096 bytes). */
  input?: string
  text?: string
  /** Who answered: 1–40 characters, one line. */
  byName: string
  /** At most HOST_MAX_ANSWER_AS_SUBJECT bytes of printable ASCII, no space. */
  bySubject?: string
}
export const HOST_MAX_ANSWER_AS_SUBJECT = 48

/**
 * What a host reports of its session for its record (docs/protocol.md, Host control connection; HS1 PR-12), beside the register's
 * session fields: its Runtime (`where`, ext.Where's slug), its agent's version, and, read before its process starts and only on a
 * native Runtime, its working tree's top, its repository's common git directory and its start commit. Each optional: an older host
 * sends none, and its record says "not reported by its host". A register past a bound is refused. The web never sends it.
 */
export interface HostReport {
  where?: string
  agentVersion?: string
  repo?: string
  repoCommon?: string
  startCommit?: string
}
export const HOST_MAX_REPORT_WHERE = 32
export const HOST_MAX_AGENT_VERSION = 64
export const HOST_MAX_REPORT_PATH = 4096
/** A session_info message (below) is at most this many bytes. */
export const HOST_MAX_SESSION_INFO = 2048

/** A full commit id: 40 (SHA-1) or 64 (SHA-256) lowercase hex digits. */
export function validCommit(s: string): boolean {
  return /^(?:[0-9a-f]{40}|[0-9a-f]{64})$/.test(s)
}

/** Whether a HostReport is within its bounds, as the server's hub holds it (proto.HostReport.Check): lengths in UTF-8 bytes. */
export function hostReportValid(r: HostReport): boolean {
  const bytes = (s: string) => new TextEncoder().encode(s).length
  // Made of what a reported field may hold (proto's oneLine): letters, numbers, punctuation, symbols and the space, each followed by
  // any combining marks, so none first; nothing a renderer ignores by default (a variation selector, the grapheme joiner). The
  // server's verdict is the one that counts: this mirror is for the tests, and where its Unicode tables and Go's differ, Go's rule.
  const oneLine = (s: string) =>
    /^(?:[\p{L}\p{N}\p{P}\p{S} ]\p{M}*)*$/u.test(s) && !/[\p{Default_Ignorable_Code_Point}\p{Variation_Selector}]/u.test(s)
  const path = (p?: string) => !p || (bytes(p) <= HOST_MAX_REPORT_PATH && oneLine(p) && /^(?:\/|\\\\|[A-Za-z]:[\\/])/.test(p))
  if (r.where && !new RegExp(`^[a-z][a-z0-9-]{0,${HOST_MAX_REPORT_WHERE - 1}}$`).test(r.where)) return false
  if (r.agentVersion && (bytes(r.agentVersion) > HOST_MAX_AGENT_VERSION || !oneLine(r.agentVersion))) return false
  return path(r.repo) && path(r.repoCommon) && (!r.startCommit || validCommit(r.startCommit))
}

/**
 * host → server, only to a server whose registered said sessionInfo, never to a switchyard: what the host read of its session once
 * its process ended (`endCommit`, a full commit id, or none), sent before the status that ends it; at most HOST_MAX_SESSION_INFO
 * bytes, else dropped. The web never sends it.
 */
export interface HostSessionInfoMessage {
  t: 'session_info'
  sessionId?: string
  endCommit?: string
}

/** The part of registered that says the server takes session_info; absent from an older server, a switchyard and a desk's. */
export interface HostRegisteredSessionInfo {
  sessionInfo?: boolean
}

/** An agent_session message (below) is at most this many bytes, and its agentSession at most HOST_MAX_AGENT_SESSION. */
export const HOST_MAX_AGENT_SESSION_MESSAGE = 512
export const HOST_MAX_AGENT_SESSION = 128

/**
 * host → server, only to a server whose registered said agentSessions: the agent's own session id an attention report to the
 * host's socket named (1 to HOST_MAX_AGENT_SESSION bytes), and whether the report was of a turn; the server keeps it in the
 * hosted session's record as its attention route keeps agentSession. One object of these fields alone, at most
 * HOST_MAX_AGENT_SESSION_MESSAGE bytes, else dropped. The web never sends it.
 */
export interface HostAgentSessionMessage {
  t: 'agent_session'
  sessionId?: string
  agentSession: string
  turn?: boolean
}

/** The part of registered that says the server takes agent_session; absent from an older server and a desk's. */
export interface HostRegisteredAgentSessions {
  agentSessions?: boolean
}

/** activity's leftOut (below) is at most this; a larger one is taken as this. */
export const HOST_MAX_ACTIVITY_LEFT_OUT = 1 << 20

/**
 * The part of a host's activity message that only a server whose registered said activitySeq is sent: seq numbers the host's
 * entries from 1 for the life of its process (one sent again keeps its number, and the server takes a number once), leftOut how
 * many entries before this one the host did not send (at most HOST_MAX_ACTIVITY_LEFT_OUT). The web never sends it.
 */
export interface HostActivitySeq {
  seq?: number
  leftOut?: number
  /** The entry was recorded before the connection that carries it began, or is sent again: the server records and shows it, marked late on GET /api/events, and pages no one for it. */
  late?: boolean
}

/** The part of registered that says the server takes activity's seq and leftOut; absent from an older server, a switchyard and a desk's. */
export interface HostRegisteredActivitySeq {
  activitySeq?: boolean
}

/** The part of registered that says which links the server still holds for the session; absent from an older server. */
export interface HostRegisteredLinks {
  links?: string[]
}

/**
 * The part of registered that says the switchyard carries a decision link's lane (docs/protocol.md, Decision links, Through
 * a switchyard): it relays DECISION and DECIDE, keeps run desks and serves the join page's Needs you tab. A publisher mints a
 * decision link only at one that says so; absent from an older switchyard. The web never sees it.
 */
export interface HostRegisteredDecisions {
  decisions?: boolean
}

/**
 * The part of registered that says the switchyard rechecks the connection's credential and takes host_token on it
 * (docs/protocol.md, Host control connection): only on a connection admitted through an identity provider's principal;
 * absent from an older switchyard. The web never sees it.
 */
export interface HostRegisteredRenews {
  renews?: boolean
}

/**
 * host → switchyard, after a registered that said renews: the credential that replaces the one the connection was admitted
 * with, at most one per 30 s step and only when it changed. The token is 1 to HOST_MAX_TOKEN bytes of token68 (A-Z a-z 0-9
 * - . _ ~ + / =), the message at most HOST_MAX_TOKEN_MESSAGE bytes; anything but its one success closes the connection 4403
 * (access revoked). The web never sends it.
 */
export interface HostTokenMsg {
  t: 'host_token'
  token: string
}
export const HOST_MAX_TOKEN = 2048
export const HOST_MAX_TOKEN_MESSAGE = 2560

/**
 * host → switchyard, the first message of a run's desk's connection in place of register (docs/protocol.md, A run's desk):
 * a connection with no session that carries a run decision link's lane, so the run's decisions are reached with no member
 * alive. host.instance is required; localId is hostDeskLocalId(run.id); the whole message is at most 64 KiB (a host
 * message's bound). The web never sends it.
 */
export interface HostRegisterDeskMessage {
  t: 'register_desk'
  proto: number
  host: { name: string; version: string; instance: string }
  localId: string
  run: { id: string; name: string }
  resume?: { sessionId: string; secret: string }
}
/** A desk's id where a message carries it (a run group's desk, a resume): a hosted session's id. */
export const HOST_MAX_DESK_ID = 64
/** The local id of the desk of the run runId. */
export function hostDeskLocalId(runId: string): string {
  return `desk:${runId}`
}

/**
 * The part of registered that says what the hosted session watches on its screen (#293): the catalog's recipe for the agent the
 * host registered, as a server session of it watches. Absent when the catalog has no such agent or nothing to watch, from an older
 * server, past HOST_MAX_RECIPE bytes encoded, and when registered with it would be past a host message (64 KiB); a host refuses one
 * past the bounds below. confirmSubmit is set on the hosted session, but no submission on a host asks for the second Enter yet.
 * promptShape, the agent's prompt at rest (a pattern of at most HOST_MAX_RECIPE_PATTERN bytes, as the catalog's), goes only to a
 * host whose register said promptShape (HostPromptShapeInfo); a host that cannot take the one it is sent starts nothing.
 * The workbench never sees it.
 */
export interface HostRegisteredRecipe {
  recipe?: HostRecipe
}
export interface HostRecipe {
  trustPrompt?: string
  trustAnswers?: HostRecipeAnswer[]
  questions?: HostRecipeQuestion[]
  workingTitle?: string
  confirmSubmit?: boolean
  promptShape?: string
}
export interface HostRecipeAnswer {
  label: string
  input: string
}
export interface HostRecipeQuestion {
  prompt: string
  words?: string
  anytime?: boolean
  answers?: HostRecipeAnswer[]
  answersFromScreen?: boolean
  modeAnswers?: string
  typedAnswers?: string
  /**
   * A startup question answered in its terminal by the program's own keys (Claude Code's about a folder's tool servers): only on
   * one with no answers, not asked at any time and with no answers read off the screen; nothing of Conductor's answers it.
   */
  inTerminal?: boolean
}
/** The recipe's bounds: questions, answers to each (labels in characters once trimmed, as the catalog counts; keys in bytes), a pattern's bytes, the encoding's bytes. */
export const HOST_MAX_RECIPE_QUESTIONS = 8
export const HOST_MAX_RECIPE_ANSWERS = 6
export const HOST_MAX_RECIPE_ANSWER_LABEL = 60
export const HOST_MAX_RECIPE_ANSWER_INPUT = 48
export const HOST_MAX_RECIPE_PATTERN = 200
export const HOST_MAX_RECIPE = 24 << 10

/**
 * A crew run as a switchyard shows it: what a host sends with link_run and link_run_update. desk is the run's desk there
 * (at most HOST_MAX_DESK_ID bytes), which the run's links open for its decisions; with one, members may be empty.
 */
export interface HostRunGroup {
  id: string
  name: string
  members: Array<{ name: string; sessionId?: string; agentId: string; status: 'pending' | 'starting' | 'running' | 'ended' }>
  desk?: string
}
/** host → server: one link to the sessions of a run's members; answered by link_created with runId. */
export interface HostRunLinkMessage {
  t: 'link_run'
  requestId: string
  role: 'view' | 'control'
  ttlSeconds?: number
  label?: string
  run: HostRunGroup
}
/** host → server: the run's members now; answered by link_run_updated, or error not_found. */
export interface HostRunLinkUpdateMessage {
  t: 'link_run_update'
  requestId: string
  run: HostRunGroup
}
/** server → host: how many of the run's links follow the new members. */
export interface HostRunLinkUpdatedMessage {
  t: 'link_run_updated'
  requestId: string
  runId: string
  links: number
}
/** The bounds of a run group, and how many updates a connection may send a minute. */
export const HOST_MAX_RUN_LINK_MEMBERS = 32
export const HOST_MAX_RUN_ID = 64
export const HOST_MAX_RUN_NAME = 120
export const HOST_MAX_RUN_MEMBER_NAME = 40
export const HOST_RUN_LINK_UPDATES_PER_MINUTE = 30

/**
 * The editor's Neovim as a page offers it to the editor (design round 12, F8):
 * what the welcome allows here, the calls, and the events by editor id.
 */
export interface NvimBridge {
  /** The welcome arrived, the machine has nvim, and this connection may edit. `ownerOnly` when editing is allowed but Neovim is kept for the owner's own window. */
  offer: { welcome: boolean; nvim: boolean; fileEdit: boolean; ownerOnly?: boolean; machine?: string; settled?: boolean; connected?: boolean }
  open(path: string): Promise<NvimEvent>
  /** Keys for editor id; seq, when given, comes back as the `ack` of the cursor once Neovim has handled them (round 13, G5). */
  input(id: string, keys: string, seq?: number): void
  /** Ends editor id; `discard` drops its changes not written and its swap file with them (the person said Don't save). */
  close(id: string, discard?: boolean): void
  /** Answers the swap file the editor found (round 13, G3). */
  swap(id: string, choice: NvimSwapChoice): void
  subscribe(cb: (ev: NvimEvent) => void): () => void
  /** The Neovims of tabs not in front that hold changes not written, kept for when their tab is in front again. */
  holds: NvimHolds
}

/** The editor's Neovim bridge (design round 12, F8): what a viewer sends. */
export const MAX_NVIM_KEYS = 256
export interface NvimOpen {
  t: 'nvim_open'
  reqId: string
  path: string
}
export interface NvimInput {
  t: 'nvim_input'
  id: string
  keys: string
  /** The page's number for these keys, rising (round 13, G5). */
  seq?: number
}
export interface NvimClose {
  t: 'nvim_close'
  id: string
  /** Drop the changes not written, and the swap file with them (else it stays for recovery, as when the connection ends). */
  discard?: boolean
}
/** The answers to a swap file (round 13, G3): edit anyway; recover its text; delete it and edit (the last two once its writer is gone). */
export type NvimSwapChoice = 'edit' | 'recover' | 'delete'
export interface NvimSwap {
  t: 'nvim_swap'
  id: string
  choice: NvimSwapChoice
}
/** Another editor's swap file for the file opened: the file opened read-only. */
export interface NvimSwapInfo {
  file: string
  pid?: number
  /** The process that wrote it still runs on the session's machine. */
  running: boolean
  user?: string
  host?: string
  /** It holds changes not written to the file. */
  modified?: boolean
  mtime?: string
}
export type NvimEventKind = 'opened' | 'lines' | 'cursor' | 'mode' | 'cmdline' | 'message' | 'written' | 'closed' | 'error' | 'swap' | 'modified' | 'settled'
/**
 * What the editor reports. `kind` says which fields are set: `opened` (reqId on the first, path), `lines` (the buffer lines [first, last) become
 * `lines`, last -1 to the end, `truncated` when a line was cut), `cursor` (1-based line and col, the mode, the other end of a visual selection),
 * `mode`, `cmdline` (show, content, pos, prompt), `message` (text, messageKind), `written` (path), `closed` (reason), `error` (reqId, code, message),
 * `modified` (modified: the buffer holds changes not written, or no longer does), `settled` (ack: Neovim has done the keys numbered up to it, nothing
 * pending, every change they made sent; a cursor's ack can come before those changes).
 */
export interface NvimEvent {
  t: 'nvim_event'
  id?: string
  kind: NvimEventKind
  reqId?: string
  path?: string
  first?: number
  last?: number
  lines?: string[]
  truncated?: boolean
  line?: number
  col?: number
  mode?: string
  visualLine?: number
  visualCol?: number
  /** A `swap` event's swap file. */
  swap?: NvimSwapInfo
  /** On a `cursor` event: Neovim has handled the keys of this seq and every one before, their line changes sent already (round 13, G5). */
  ack?: number
  /** On a `modified` event: the buffer holds changes not written. */
  modified?: boolean
  show?: boolean
  content?: string
  pos?: number
  prompt?: string
  text?: string
  messageKind?: string
  reason?: string
  code?: string
  message?: string
}

/**
 * Lines of a file a chat message is about (design round 12, F7): the path (relative to the working directory when inside it), the
 * 1-based range, the lines as the person saw them (at most MAX_QUOTE_LINES of at most MAX_QUOTE_LINE bytes), `cut` when some were left out.
 */
export interface ChatQuote {
  path: string
  from: number
  to: number
  lines: string[]
  cut?: boolean
}
export const MAX_QUOTE_LINES = 12
export const MAX_QUOTE_LINE = 200
export const MAX_QUOTE_PATH = 512

/*
 * Decision links (docs/protocol.md, Decision links; internal/proto/decisions.go): over the connection a decision link opens (a
 * session's viewer, or a run's desk, `/ws/runs/{run}/desk`), the holder lists the decisions in the link's scope, reads one, unfolds
 * its evidence, reads the four steps of what it did and acts on one. Reads are controls; an action is a `Decide` frame. Every read and
 * every decide is answered by exactly one reply naming its `reqId`: a `Decision` frame, `decide_ok` or `decide_refused`.
 */

/** A `Decision` frame's payload and a `Decide` frame's, in bytes (proto.MaxDecision, MaxDecide). */
export const MAX_DECISION = 128 * 1024
export const MAX_DECIDE = 32 * 1024
/** The lane's bounds, in bytes (proto.MaxDecisionReqID, …): ids, refs, cursors, receipts, an action's name and revision, a rationale encoded. */
export const MAX_DECISION_REQ_ID = 32
export const MAX_LANE_REF = 512
export const MAX_DECISION_CURSOR = 600
export const MAX_DECISION_RECEIPT = 512
export const MAX_DECISION_RECORD_REV = 20
export const MAX_DECISION_RECORD_AFTER = 64
export const MAX_DECIDE_ACTION = 32
export const MAX_DECIDE_REVISION = 64
export const MAX_RATIONALE = 2048
export const MAX_DECIDE_CHOICE = 5
/** How many summaries a page holds, and how many decides and reads one connection may have under way. */
export const DECISION_PAGE = 25
export const MAX_DECIDE_IN_FLIGHT = 4
export const MAX_DECISION_READS_IN_FLIGHT = 4

/** The codes a `decide_refused` carries; an operation may give one of its own besides. */
export const DecideCode = {
  StaleRevision: 'stale_revision',
  NotInScope: 'not_in_scope',
  NotDecisionLink: 'not_decision_link',
  NotFound: 'not_found',
  QuestionAnswered: 'question_answered',
  TooManyRequests: 'too_many_requests',
  Unsupported: 'unsupported',
  Invalid: 'invalid',
  RecordMoved: 'record_moved',
  Revoked: 'revoked',
  Expired: 'expired',
  /** The opId was taken before for another request (another item, action or argument): nothing was done. */
  OpConflict: 'op_conflict',
} as const

export interface DecisionsListMsg { t: 'decisions_list'; reqId: string; after?: string }
export interface DecisionReadMsg { t: 'decision_read'; reqId: string; ref: string }
/** The four steps of an action taken through this link: `attempt` is its identity (its decide's `opId`), apart from `reqId`. */
export interface DecisionTrackMsg { t: 'decision_track'; reqId: string; ref: string; receipt: string; attempt: string }
/** One part of a DR1 record; answered `unsupported` until DR1's records are items. */
export interface DecisionRecordMsg { t: 'decision_record'; reqId: string; ref: string; part: 'head' | 'responses' | 'history'; rev?: string; after?: string }
/** A bounded read of one evidence entry of the item `ref`, named by the entry's own ref. */
export interface DecisionEvidenceMsg { t: 'decision_evidence'; reqId: string; ref: string; evidence: string }
export type DecisionRequest = DecisionsListMsg | DecisionReadMsg | DecisionTrackMsg | DecisionRecordMsg | DecisionEvidenceMsg

/** The scope's items changed: list again, and track again what was acted on. */
export interface DecisionsChangedMsg { t: 'decisions_changed'; seq: number }
/** The owner took a decide: its steps are read by `ref` and `receipt`; `repeat` when its `opId` was taken before. */
export interface DecideOkMsg { t: 'decide_ok'; reqId: string; ref: string; receipt: string; repeat?: boolean }
/** A refused read or decide: `rev` a record's new revision with `record_moved`; `ref` and `receipt` a refusal kept as a receipt. */
export interface DecideRefusedMsg { t: 'decide_refused'; reqId: string; code: string; message: string; rev?: string; ref?: string; receipt?: string }

/** One action on an item (a `Decide` frame), `revision` the action's `expect`; the actor is the link, never a field. */
export interface DecideMsg {
  reqId: string
  ref: string
  action: string
  revision: string
  ticketRev?: number
  input?: string
  choice?: number
  text?: string
  rationale?: string
  opId: string
}

/** A `Decision` frame's payload: the reply to the read `reqId` names, one of its fields set. */
export interface DecisionReply {
  reqId: string
  list?: unknown
  item?: unknown
  track?: unknown
  evidence?: unknown
  record?: unknown
}

const OP_ID = /^[A-Za-z0-9._~-]{1,32}$/

/** UTF-8 bytes of s. */
function byteLength(s: string): number {
  return encoder.encode(s).length
}

/** Printable ASCII, no space (proto's `printable`). */
function printableASCII(s: string): boolean {
  for (let i = 0; i < s.length; i++) {
    const c = s.charCodeAt(i)
    if (c <= 0x20 || c >= 0x7f) return false
  }
  return true
}

/** How many bytes s takes as Go's encoder writes it in JSON, quotes left out: `<`, `>`, `&`, a control character (but `\\b`, `\\f`, `\\n`, `\\r`, `\\t`), U+2028 and U+2029 in six. */
export function goJSONLength(s: string): number {
  let n = 0
  for (const ch of s) {
    const c = ch.codePointAt(0)!
    if (ch === '"' || ch === '\\' || ch === '\n' || ch === '\r' || ch === '\t' || ch === '\b' || ch === '\f') n += 2
    else if (c < 0x20 || ch === '<' || ch === '>' || ch === '&' || c === 0x2028 || c === 0x2029) n += 6
    else n += byteLength(ch)
  }
  return n
}

function validReqId(id: string): boolean {
  return id.length > 0 && byteLength(id) <= MAX_DECISION_REQ_ID && printableASCII(id)
}

function validRef(ref: string): boolean {
  return ref.length > 0 && byteLength(ref) <= MAX_LANE_REF
}

/** Whether a lane request is within its bounds, as the owner checks it (proto's Valid). */
export function decisionRequestValid(m: DecisionRequest): boolean {
  if (!validReqId(m.reqId)) return false
  switch (m.t) {
    case 'decisions_list':
      return byteLength(m.after ?? '') <= MAX_DECISION_CURSOR
    case 'decision_read':
      return validRef(m.ref)
    case 'decision_track':
      return validRef(m.ref) && m.receipt.length > 0 && byteLength(m.receipt) <= MAX_DECISION_RECEIPT && OP_ID.test(m.attempt)
    case 'decision_record': {
      const rev = m.rev ?? ''
      if (!validRef(m.ref) || byteLength(m.after ?? '') > MAX_DECISION_RECORD_AFTER || !printableASCII(m.after ?? '')) return false
      if (!['head', 'responses', 'history'].includes(m.part) || (m.part !== 'head' && rev === '')) return false
      return rev.length <= MAX_DECISION_RECORD_REV && /^[0-9]*$/.test(rev)
    }
    case 'decision_evidence':
      return validRef(m.ref) && validRef(m.evidence)
  }
  return false
}

/** Whether a decide is within its bounds, as the owner checks it (proto.Decide.Valid): which fields an action takes is the owner's. */
export function decideValid(m: DecideMsg): boolean {
  if (!validReqId(m.reqId) || !OP_ID.test(m.opId) || !validRef(m.ref)) return false
  if (m.action.length === 0 || byteLength(m.action) > MAX_DECIDE_ACTION || !printableASCII(m.action)) return false
  if (byteLength(m.revision) > MAX_DECIDE_REVISION || (m.ticketRev ?? 0) < 0) return false
  if (byteLength(m.input ?? '') > MAX_ANSWER_INPUT || byteLength(m.text ?? '') > MAX_SUBMIT) return false
  if (m.choice !== undefined && (!Number.isInteger(m.choice) || m.choice < 0 || m.choice > MAX_DECIDE_CHOICE)) return false
  return goJSONLength(m.rationale ?? '') <= MAX_RATIONALE
}

/** A `Decide` frame for m; null for one past its bounds or past MAX_DECIDE encoded. */
export function encodeDecide(m: DecideMsg): Uint8Array<ArrayBuffer> | null {
  if (!decideValid(m)) return null
  const frame = encodeJSONFrame(FrameType.Decide, m)
  return frame.length - 1 > MAX_DECIDE ? null : frame
}

/** A `Decision` frame's reply; null for one that does not parse, names no request or passes MAX_DECISION. */
export function decodeDecision(payload: Uint8Array): DecisionReply | null {
  if (payload.length > MAX_DECISION) return null
  const d = parseJSON<DecisionReply>(payload)
  return d && typeof d.reqId === 'string' && d.reqId !== '' ? d : null
}

// The preview bridge's messages (internal/proto/preview.go; docs/protocol.md, Preview bridge): what the workbench and the bridge,
// a script in a previewed page, say through postMessage. Both parsers are held to internal/proto/testdata/preview-messages.json.

/** Every message's `conductor` field, and the bridge's version a `ready` names. */
export const PREVIEW_MARK = 'preview/1'
export const PREVIEW_VERSION = 1

/** A message to the bridge, one to the workbench and the element report one carries, as previewMeasure counts them. */
export const MAX_PREVIEW_TO_BRIDGE = 4 * 1024
export const MAX_PREVIEW_TO_WORKBENCH = 64 * 1024
export const MAX_ELEMENT_REPORT = 32 * 1024
/** A describe's selector, a page's URL, its title (in characters), the user agent and the revision a page declares. */
export const MAX_PREVIEW_SELECTOR = 1024
export const MAX_PREVIEW_URL = 2048
export const MAX_PREVIEW_TITLE = 200
export const MAX_PREVIEW_USER_AGENT = 512
export const MAX_PREVIEW_REVISION = 128

/** The element report's fields, each cut to its bound by the bridge (proto.MaxElementName and the rest), in measured bytes. */
export const ELEMENT_BOUNDS = {
  name: 1024,
  text: 1024,
  selector: 1024,
  attributes: 32,
  attributeName: 64,
  attributeValue: 512,
  html: 12 * 1024,
  neighbourhood: 24 * 1024,
  ancestors: 12,
  ancestor: 512,
  styles: 64,
  styleName: 64,
  styleValue: 256,
  hints: 8,
  hintFile: 1024,
  hintComponent: 256,
} as const

/** How a page says what drew an element: a data-conductor-source attribute, Vue's, Svelte's, React's dev hooks. */
export const PREVIEW_HINT_KINDS = ['attribute', 'vue', 'svelte', 'react'] as const
export type PreviewHintKind = (typeof PREVIEW_HINT_KINDS)[number]

/** The steps the bridge cuts a report by to fit MAX_ELEMENT_REPORT, in their order: a report's cut is always a prefix of them. */
export const ELEMENT_CUTS = ['neighbourhood', 'html', 'styles', 'attributes', 'tag', 'hints', 'ancestors', 'attribute-count', 'names', 'style-count'] as const
export type ElementCut = (typeof ELEMENT_CUTS)[number]

const PREVIEW_NONCE = /^[A-Za-z0-9_-]{16,64}$/
const PREVIEW_REVISION = /^[0-9a-f]{4,64}(?:\+[0-9a-f]{4,64})?$/
const MAX_PREVIEW_INT = Number.MAX_SAFE_INTEGER

export interface PreviewViewport {
  width: number
  height: number
  dpr: number
  scrollX: number
  scrollY: number
  colorScheme: 'light' | 'dark'
  userAgent: string
}

export interface ElementReport {
  tag: string
  id: string
  classes: string
  role: string
  name: string
  text: string
  selector: string
  box: { x: number; y: number; width: number; height: number }
  attributes: Array<[string, string]>
  state: { disabled: boolean; hidden: boolean; ariaDisabled: string; ariaExpanded: string; pointerEvents: string; inert: boolean; hovered: boolean; motion: number }
  hit: { self: boolean; selector: string; tag: string }
  html: string
  neighbourhood: string
  ancestors: Array<{ tag: string; id: string; classes: string; role: string }>
  styles: Array<[string, string]>
  hints: Array<{ how: PreviewHintKind; file: string; line: number; column: number; component: string }>
  cut: ElementCut[]
}

/** What every answer carries of the page, read at that moment. */
export interface PreviewPage {
  url: string
  title: string
  viewport: PreviewViewport
  epoch: number
  revision: string
}

interface Marked {
  conductor: typeof PREVIEW_MARK
  nonce: string
}

export type PreviewToBridge = Marked & ({ t: 'hello' | 'select' | 'look' | 'cancel' } | { t: 'describe'; selector: string })
export type PreviewToWorkbench = Marked &
  (
    | ({ t: 'ready'; version: number; hints: PreviewHintKind[] } & PreviewPage)
    | ({ t: 'selected'; element: ElementReport } & PreviewPage)
    | ({ t: 'described'; element?: ElementReport; missing?: true } & PreviewPage)
    | ({ t: 'looked' } & PreviewPage)
    | { t: 'cancelled' }
  )
export type PreviewMessage = PreviewToBridge | PreviewToWorkbench
/** The way a message travels: to the bridge (the workbench's) or to the workbench (the bridge's answers). */
export type PreviewDirection = 'bridge' | 'workbench'

const LONE_SURROGATE = /[\uD800-\uDBFF](?![\uDC00-\uDFFF])|(?<![\uD800-\uDBFF])[\uDC00-\uDFFF]/
const LONE_SURROGATES = new RegExp(LONE_SURROGATE.source, 'g')

/** s with every lone surrogate made U+FFFD, as Go's encoder writes invalid UTF-8 (String.prototype.toWellFormed). */
export function wellFormed(s: string): string {
  return s.replace(LONE_SURROGATES, '�')
}

/** How deep a message's values go: the message, its element, a list of the element's, an item of that list. */
const PREVIEW_DEPTH = 4
/** The most members an object of a message has: an element report's. */
const PREVIEW_MEMBERS = 17

/**
 * How many own keys v has, counted as they are met and no further than one past most: the parser inspects at most most + 1 of them.
 * Enumerating them costs the engine time in proportion to v, which the browser has already spent, several times over, deserialising it.
 */
function keyCount(v: object, most: number): number {
  let n = 0
  for (const k in v) if (Object.hasOwn(v, k) && ++n > most) break
  return n
}

type Obj = Record<string, unknown>

/** Whether v is a plain object: not an array, a date, a map or any other kind a structured clone carries. */
function plain(v: unknown): v is Obj {
  if (typeof v !== 'object' || v === null || Array.isArray(v)) return false
  const p = Object.getPrototypeOf(v)
  return p === Object.prototype || p === null
}

/** Whether v is an array with every index present and no member beside them, its length judged before its keys are counted. */
function dense(v: unknown): v is unknown[] {
  return Array.isArray(v) && Object.getPrototypeOf(v) === Array.prototype && keyCount(v, v.length) === v.length
}

/**
 * v's size as the bridge and the server count it (proto.PreviewMeasure): the UTF-8 length of its JSON as Go writes it with HTML
 * escaping off, U+2028 and U+2029 in six bytes each, a negative zero as 0. A string's measure counts its quotes. It is one walk of v
 * that stops past most: Infinity for a value past most and for one a message does not hold (a big integer, a symbol, a function,
 * undefined, a number not finite, a string with a lone surrogate, an object of another kind than a plain object or an array, an
 * object of more members than PREVIEW_MEMBERS, an array with a hole or a named member, nesting past a message's depth), so nothing
 * is written out to be measured, at most PREVIEW_MEMBERS + 1 of an object's keys are inspected, a list's length is judged before any
 * of it is read, and nothing throws. Enumerating a value's keys costs the engine time in proportion to the value (keyCount).
 */
export function previewMeasure(v: unknown, most = Infinity): number {
  let n = 0
  const add = (k: number) => (n += k) <= most
  const walk = (x: unknown, depth: number): boolean => {
    switch (typeof x) {
      case 'string':
        // Every code unit is a byte at least: a string longer than what is left is past it unread.
        return x.length <= most - n && !LONE_SURROGATE.test(x) && add(measuredBytes(x) + 2)
      case 'number':
        return Number.isFinite(x) && add(String(x).length) // String(-0) is "0", as JSON.stringify writes it
      case 'boolean':
        return add(x ? 4 : 5)
      case 'object':
        break
      default:
        return false
    }
    if (x === null) return add(4)
    if (depth >= PREVIEW_DEPTH) return false
    if (Array.isArray(x)) {
      if (x.length > most - n || !dense(x) || !add(2 + Math.max(0, x.length - 1))) return false
      for (let i = 0; i < x.length; i++) if (!walk(x[i], depth + 1)) return false
      return true
    }
    if (!plain(x) || !add(2)) return false
    let members = 0
    for (const k in x) {
      if (!Object.hasOwn(x, k)) continue
      if (++members > PREVIEW_MEMBERS || k.length > most - n || !add(measuredBytes(k) + (members > 1 ? 4 : 3)) || !walk(x[k], depth + 1)) return false
    }
    return true
  }
  return walk(v, 0) ? n : Infinity
}

/** A string's measure in a message, its quotes left out: U+2028, U+2029 and control characters but \b, \f, \n, \r and \t in six bytes. */
export function measuredBytes(s: string): number {
  let n = 0
  for (let i = 0; i < s.length; i++) {
    const c = s.charCodeAt(i)
    if (c < 0x20) n += c === 8 || c === 9 || c === 10 || c === 12 || c === 13 ? 2 : 6
    else if (c === 0x22 || c === 0x5c) n += 2
    else if (c < 0x80) n += 1
    else if (c < 0x800) n += 2
    else if (c === 0x2028 || c === 0x2029) n += 6
    else if (c >= 0xd800 && c <= 0xdbff && (s.charCodeAt(i + 1) & 0xfc00) === 0xdc00) {
      n += 4
      i++
    } else n += 3 // the rest of the plane, and a lone surrogate as U+FFFD
  }
  return n
}

function exactKeys(m: Obj, keys: string[]): boolean {
  return keyCount(m, keys.length) === keys.length && keys.every((k) => Object.hasOwn(m, k))
}

function object(v: unknown, ...keys: string[]): Obj | null {
  return plain(v) && exactKeys(v, keys) ? v : null
}

const str = (v: unknown, most: number) => typeof v === 'string' && v.length <= most && measuredBytes(v) <= most
const num = (v: unknown, min: number) => typeof v === 'number' && Number.isFinite(v) && v >= min
const integer = (v: unknown) => Number.isInteger(v) && (v as number) >= 0 && (v as number) <= MAX_PREVIEW_INT
const bool = (v: unknown) => typeof v === 'boolean'

/** Whether v is a list of at most most items, every index judged (a hole is no item). */
function list(v: unknown, most: number, item: (x: unknown, i: number) => boolean): boolean {
  if (!Array.isArray(v) || v.length > most || !dense(v)) return false
  for (let i = 0; i < v.length; i++) if (!item(v[i], i)) return false
  return true
}

const pair = (name: number, value: number) => (v: unknown) => Array.isArray(v) && v.length === 2 && dense(v) && str(v[0], name) && str(v[1], value)

function pageFields(m: Obj): boolean {
  if (typeof m.title !== 'string' || [...m.title].length > MAX_PREVIEW_TITLE || !str(m.url, MAX_PREVIEW_URL) || !integer(m.epoch)) return false
  if (typeof m.revision !== 'string' || (m.revision !== '' && (m.revision.length > MAX_PREVIEW_REVISION || !PREVIEW_REVISION.test(m.revision)))) return false
  const vp = object(m.viewport, 'width', 'height', 'dpr', 'scrollX', 'scrollY', 'colorScheme', 'userAgent')
  if (!vp || !num(vp.width, 0) || !num(vp.height, 0) || !num(vp.dpr, Number.MIN_VALUE) || !num(vp.scrollX, -Infinity) || !num(vp.scrollY, -Infinity)) return false
  return str(vp.userAgent, MAX_PREVIEW_USER_AGENT) && (vp.colorScheme === 'light' || vp.colorScheme === 'dark')
}

function hintKinds(v: unknown): boolean {
  return list(v, PREVIEW_HINT_KINDS.length, (x, i) => (PREVIEW_HINT_KINDS as readonly unknown[]).includes(x) && (v as unknown[]).indexOf(x) === i)
}

/** Whether v is an element report by its schema, each field within its bound and the whole within MAX_ELEMENT_REPORT. */
export function validElement(v: unknown): v is ElementReport {
  const B = ELEMENT_BOUNDS
  const e = object(v, 'tag', 'id', 'classes', 'role', 'name', 'text', 'selector', 'box', 'attributes', 'state', 'hit', 'html', 'neighbourhood', 'ancestors', 'styles', 'hints', 'cut')
  if (!e || previewMeasure(e, MAX_ELEMENT_REPORT) > MAX_ELEMENT_REPORT) return false
  if (!['tag', 'id', 'classes', 'role', 'name'].every((k) => str(e[k], B.name))) return false
  if (!str(e.text, B.text) || !str(e.selector, B.selector) || !str(e.html, B.html) || !str(e.neighbourhood, B.neighbourhood)) return false
  const box = object(e.box, 'x', 'y', 'width', 'height')
  if (!box || !num(box.x, -Infinity) || !num(box.y, -Infinity) || !num(box.width, 0) || !num(box.height, 0)) return false
  const st = object(e.state, 'disabled', 'hidden', 'ariaDisabled', 'ariaExpanded', 'pointerEvents', 'inert', 'hovered', 'motion')
  if (!st || !bool(st.disabled) || !bool(st.hidden) || !bool(st.inert) || !bool(st.hovered) || !integer(st.motion)) return false
  if (!str(st.ariaDisabled, B.name) || !str(st.ariaExpanded, B.name) || !str(st.pointerEvents, B.name)) return false
  const hit = object(e.hit, 'self', 'selector', 'tag')
  if (!hit || !bool(hit.self) || !str(hit.selector, B.selector) || !str(hit.tag, B.name)) return false
  const ancestor = (x: unknown) => {
    const a = object(x, 'tag', 'id', 'classes', 'role')
    return !!a && ['tag', 'id', 'classes', 'role'].every((k) => str(a[k], B.ancestor)) && previewMeasure(a, B.ancestor) <= B.ancestor
  }
  const hint = (x: unknown) => {
    const h = object(x, 'how', 'file', 'line', 'column', 'component')
    return !!h && (PREVIEW_HINT_KINDS as readonly unknown[]).includes(h.how) && str(h.file, B.hintFile) && integer(h.line) && integer(h.column) && str(h.component, B.hintComponent)
  }
  return (
    list(e.attributes, B.attributes, pair(B.attributeName, B.attributeValue)) &&
    list(e.ancestors, B.ancestors, ancestor) &&
    list(e.styles, B.styles, pair(B.styleName, B.styleValue)) &&
    list(e.hints, B.hints, hint) &&
    // The cut is a prefix of ELEMENT_CUTS: its first steps, in their order.
    list(e.cut, ELEMENT_CUTS.length, (x, i) => x === ELEMENT_CUTS[i])
  )
}

const PREVIEW_FIELDS: Record<string, string[]> = {
  hello: [],
  select: [],
  look: [],
  cancel: [],
  cancelled: [],
  describe: ['selector'],
  ready: ['version', 'url', 'title', 'viewport', 'epoch', 'revision', 'hints'],
  selected: ['element', 'url', 'title', 'viewport', 'epoch', 'revision'],
  described: ['url', 'title', 'viewport', 'epoch', 'revision'],
  looked: ['url', 'title', 'viewport', 'epoch', 'revision'],
}
const TO_BRIDGE = new Set(['hello', 'select', 'describe', 'look', 'cancel'])

/**
 * v, a message travelling to, as one of the bridge's messages held to its type's schema (proto.ParsePreviewMessage): a type of to's
 * way, every field the type carries and no other, each within its bound, the whole within to's bound and an element within
 * MAX_ELEMENT_REPORT. A hello gives the nonce (any well-formed one passes); every other message must carry `nonce`, the one the
 * hello gave. v is a value a page made (a structured clone), so it is judged in one walk that stops at the bound before anything else reads it
 * whole (previewMeasure), the type's keys first: null for anything else, never an exception.
 */
export function parsePreviewMessage(v: unknown, to: PreviewDirection, nonce: string): PreviewMessage | null {
  if (!plain(v)) return null
  const m = v
  const t = typeof m.t === 'string' ? m.t : ''
  const fields = Object.hasOwn(PREVIEW_FIELDS, t) ? PREVIEW_FIELDS[t]! : null
  if (!fields || m.conductor !== PREVIEW_MARK || TO_BRIDGE.has(t) !== (to === 'bridge')) return null
  const keys = ['conductor', 't', 'nonce', ...fields]
  if (t === 'described') keys.push(Object.hasOwn(m, 'element') ? 'element' : 'missing')
  if (!exactKeys(m, keys)) return null
  const most = to === 'bridge' ? MAX_PREVIEW_TO_BRIDGE : MAX_PREVIEW_TO_WORKBENCH
  if (previewMeasure(m, most) > most) return null
  if (typeof m.nonce !== 'string' || !PREVIEW_NONCE.test(m.nonce) || (t !== 'hello' && m.nonce !== nonce)) return null
  if (t === 'describe' && (typeof m.selector !== 'string' || m.selector === '' || measuredBytes(m.selector) > MAX_PREVIEW_SELECTOR)) return null
  if (['ready', 'selected', 'described', 'looked'].includes(t) && !pageFields(m)) return null
  if (t === 'ready' && (m.version !== PREVIEW_VERSION || !hintKinds(m.hints))) return null
  if (t === 'selected' && !validElement(m.element)) return null
  if (t === 'described' && (Object.hasOwn(m, 'element') ? !validElement(m.element) : m.missing !== true)) return null
  return m as unknown as PreviewMessage
}

/**
 * A crew's revision (crew.Revision), as `GET /api/crews/{id}` and a save answer it: 64 lower-case hex digits, the bound the routes that
 * take one hold it to (`400 invalid_request` for any other). `POST /api/crews/{id}/launch` takes it as `revision`: the launch starts the
 * crew only while that is the revision stored, judged on the launch's own read of the crew, and is refused `409 crew_changed` otherwise,
 * nothing started or recorded; a body without it launches the crew as stored.
 */
export const CREW_REVISION = /^[0-9a-f]{64}$/
export const MAX_CREW_REVISION = 64
/** The launch's refusal of a revision other than the crew's at the launch: the crew was saved since it was read. */
export const CREW_CHANGED = 'crew_changed'

/**
 * The body of `POST /api/crews/{id}/launch` as the launch sheet sends it: the run's name when one was typed, and the revision of the copy
 * the launch was read from, always (the route takes none from the CLI and providers; the sheet launches only a copy it has one for).
 */
export interface CrewLaunchBody {
  label?: string
  revision: string
}

/** A sheet launch's body: the run's name trimmed (none when empty) and the revision as it was read; null without one, so nothing is sent. */
export function crewLaunchBody(label: string, revision: string | undefined): CrewLaunchBody | null {
  if (!revision) return null
  const name = label.trim()
  return name ? { label: name, revision } : { revision }
}

/**
 * The `external` parameter of GET /api/dispatch/tickets (docs/protocol.md, the tickets' list): a pasted GitHub
 * item's address the palette searches for, at most this many bytes (`dispatch.MaxLinkURL`; the server answers
 * `400 invalid_request` past it). The admin's alone: a Brakeman turn's read of the list does not take it.
 */
export const MAX_TICKET_EXTERNAL_SEARCH = 2048

/**
 * GET and PUT /api/ui/{layout,palette,pins} (docs/protocol.md; utils/uiState.ts holds each document's content): a document as the
 * server keeps it, with `at` (when its content last changed) and `by` (the data directory's writer id); `{}` for none.
 */
export type UiDocReply = { v?: 1; at?: string; by?: string } & Record<string, unknown>

/**
 * GET /api/remote (docs/protocol.md; docs/plans/sync-seams.md, OS-4): what other machines hold, as the sync store wrote it, read only. A
 * record's `data` is its kind's body: a decision's document, a run's pointer, a pins document, a device, a host summary. At most
 * REMOTE_PAGE records a page; `next` names the page after. `{records: []}` with no sync store.
 */
export type RemoteKind = 'decision' | 'pointer' | 'pins' | 'device' | 'hosts'
export interface RemoteRecord {
  kind: RemoteKind
  device: string
  deviceName: string
  id: string
  rev: number
  at: string
  data: unknown
}
export interface RemoteReply {
  records: RemoteRecord[]
  next?: string
}
export const REMOTE_PAGE = 200
/** The records other machines hold, at most (ext.MaxRemoteFiles): every page of a kind is at most REMOTE_FILES / REMOTE_PAGE. */
export const REMOTE_FILES = 10_000

/**
 * GET /api/sync (docs/protocol.md, OS-4): the sync store's report when it gives one, `{}` with no sync store; `here`, what this server
 * keeps on the machine of its own judgement. At most 128 KiB.
 */
export type SyncState = 'current' | 'behind' | 'unreachable' | 'lapsed' | 'signed_out'
export interface SyncStatusReply {
  state?: SyncState
  since?: string
  waiting?: number
  withheld?: Array<{ ref: string; words: string }>
  answerUrl?: string
  device?: string
  deviceName?: string
  workspace?: string
  person?: string
  here?: { check?: string; cut?: number; hosted?: number }
}

/**
 * GET /api/hosts (docs/protocol.md; docs/plans/hosts.md): every machine this server knows, what runs and waits on each, and who
 * holds this data directory's managed runs. Admin only, no query. At most HOSTS_REPLY_MAX bytes; every list is bounded and the rows
 * left out are counted in `more` (and `other.more`, a row's `moreSessionIds`, a summary's `moreHosts`).
 */
export type HostAvailability = 'here' | 'connected' | 'away' | 'seen'
export type HostsHolder = 'this' | 'this_read_only' | 'other' | 'none' | 'unknown'
export interface HostsSessions {
  /** Sessions starting, running or away. */
  running: number
  /** Sessions waiting for a person: not ended, a question shown, not answered, and no decision's mirror. */
  waiting: number
  /** MB0's item ref when exactly one thing waits (at most HOSTS_REF_MAX bytes); missing otherwise. */
  waitingRef?: string
}
export interface HostsDecisions {
  open: number
  waitingRef?: string
}
export interface HostsHosted {
  sessions: HostsSessions
  sessionIds: string[]
  moreSessionIds?: number
  /** The Runtimes these sessions run in, as their host reported them (at most HOSTS_MAX_WHERE). */
  where?: string[]
}
export interface HostsThis {
  /** This machine's group key: a host of this machine is kept under the same one. */
  key: string
  kind: 'server'
  name: string
  platform: string
  version: string
  availability: 'here'
  sessions: HostsSessions
  /** Sessions hosted from this server's own machine: no card of their own. */
  hosted?: HostsHosted
  /** The open decisions of the runs this server holds; null for any other holder. */
  decisions: HostsDecisions | null
}
export interface HostRow {
  /** The sessions' hostKey: a hash that groups, never what the host sent. */
  key: string
  kind: 'host'
  /** The newest of its sessions' host names. */
  name: string
  /** How many names its sessions report, when more than one. */
  names?: number
  platform?: string
  version?: string
  user?: string
  availability: 'connected' | 'away' | 'seen'
  /** away: when its last link dropped; seen: when its last session went; missing while connected. */
  since?: string
  sessions: HostsSessions
  /** Its listed sessions, newest first (at most HOSTS_MAX_SESSION_IDS); empty when seen. */
  sessionIds: string[]
  moreSessionIds?: number
  where?: string[]
  keyFrom: 'machine' | 'process' | 'session'
}
export interface HostsSwitchyard {
  /** Scheme, host and path only. */
  url: string
  publishing: number
  connected: number
}
export interface HostsRun {
  id: string
  /** The run's own name while this server's engine holds it, else the crew's name as the run's row holds it. */
  name: string
  /** The crew's id. */
  crew: string
  state: string
  paused: boolean
  /** What waits for a person on the run; null when another process holds it (counted on the server that holds it). */
  waiting: number | null
  waitingRef?: string
  heldBy: HostsHolder
}
export interface HostsSummaryHost {
  name: string
  platform?: string
  version?: string
  availability: 'connected' | 'away' | 'seen'
  since?: string
  sessions: HostsSessions
}
export interface HostsRemoteSummary {
  platform: string
  version: string
  sessions: HostsSessions
  runs: { held: number; waiting: number }
  /** At most HOSTS_SUMMARY_ROWS; the rest counted in moreHosts. */
  hosts: HostsSummaryHost[]
  moreHosts?: number
}
export interface HostsRemoteRun {
  id: string
  crew: string
  state: string
  waiting: number
  /** The name of the device that reported the run, and when: never a holder. */
  reportedBy: string
  reportedAt?: string
}
export interface HostsMachine {
  device: string
  name: string
  platform?: string
  version?: string
  /** When the sync service last heard from the device: said as a time, never as connected. */
  lastReport?: string
  own: boolean
  summary?: HostsRemoteSummary
  runs: HostsRemoteRun[]
  decisions: HostsDecisions
}
export interface HostsOther {
  state: Exclude<SyncState, 'signed_out'>
  since?: string
  /** Empty while other machines are not shown (a state that is not current). */
  machines: HostsMachine[]
  more: { machines: number; remoteRuns: number }
}
/**
 * Who holds this data directory's managed runs, as the owner lock is when the reply is built. `note` is always one of the
 * server's own sentences (never a time, a pid, a path or anything read from a file or an error); `pid` (at most
 * HOSTS_PID_DIGITS digits) only under `other`, as that server wrote it; `since` (RFC 3339) under `other` the time its lock line
 * gives, under `none` when this server stopped waiting for the lock or since when it has been waiting. The page says every time
 * itself, in the viewer's local time.
 */
export interface HostsLedger {
  holder: HostsHolder
  note: string
  pid?: number
  since?: string
}
export interface HostsReply {
  at: string
  /** When this server started: machines are seen since then. */
  started: string
  this: HostsThis
  hosts: HostRow[]
  switchyard?: HostsSwitchyard
  runs: HostsRun[]
  ledger: HostsLedger
  more: { hosts: number; runs: number }
  /** Present only while a registered sync store has been current in this server's life and is not signed out. */
  other?: HostsOther
}
export const HOSTS_REPLY_MAX = 256 << 10
export const HOSTS_MAX_HOST_ROWS = 256
export const HOSTS_MAX_RUNS = 500
export const HOSTS_MAX_SESSION_IDS = 64
export const HOSTS_MAX_WHERE = 8
export const HOSTS_REF_MAX = 512
export const HOSTS_PID_DIGITS = 10
export const HOSTS_MAX_MACHINES = 64
export const HOSTS_MAX_REMOTE_RUNS = 200
export const HOSTS_SUMMARY_ROWS = 8

// Chat sessions (docs/protocol.md): a session that runs its agent through the agent's own protocol keeps its conversation as typed
// entries, sent in TRANSCRIPT frames (FrameType.Transcript); a viewer reads more with `transcript_get` and stops a turn with
// `interrupt`, to an owner whose welcome says `way: "protocol"` and `interrupt`.

/** A TRANSCRIPT frame's payload, in bytes (proto.MaxTranscript); one entry as sent (proto.MaxTranscriptEntry). */
export const MAX_TRANSCRIPT = 128 * 1024
export const MAX_TRANSCRIPT_ENTRY = 12 * 1024
/** A page's entries at most (proto.MaxTranscriptPage), and the bytes of a part one piece carries (proto.MaxTranscriptData). */
export const MAX_TRANSCRIPT_PAGE = 100
export const MAX_TRANSCRIPT_DATA = 95 * 1024
/** What a viewer is sent of the transcript after its ready, the open requests' entries outside it (proto.TranscriptReplayBytes). */
export const TRANSCRIPT_REPLAY_BYTES = 256 * 1024
/**
 * What a person does with a held line (proto.HeldLine): a prompt entry whose `state` is `held`, a message that waited as a Stop was
 * given to the agent. `held_line {reqId, seq, rev, act}` sends it or takes it back, for the connection that wrote it and the operator's
 * own; `rev` is the entry's as the press saw it, so a press answers that hold and no later one. Answered `held_ok`, or an error naming
 * the request (`not_held` once it is not held so, `not_sent` in the owner's words).
 */
export type HeldAct = 'send' | 'take_back'
/** A `transcript_get`'s, an `interrupt`'s and a `held_line`'s reqId, in bytes (proto.MaxTranscriptReqID). */
export const MAX_TRANSCRIPT_REQ_ID = 32
/** A connection's reads whose replies are not yet written to it (proto.MaxTranscriptInFlight): one more is refused `too_many_requests`. */
export const MAX_TRANSCRIPT_IN_FLIGHT = 4
/** A permission request's card part whole, in bytes (session.MaxCardBytes); its head as its entry encodes it (session.MaxCardHead). */
export const MAX_CARD_BYTES = 2 * 1024 * 1024
export const MAX_CARD_HEAD = 1024

/** The chat's error codes. */
export const ERR_NOT_TERMINAL = 'not_terminal'
export const ERR_NOT_PROTOCOL = 'not_protocol'
export const ERR_NO_TURN = 'no_turn'
export const ERR_TRANSCRIPT_GONE = 'transcript_gone'
export const ERR_UNCONFIRMED = 'unconfirmed'
export const ERR_NOT_HELD = 'not_held'
export const ERR_TAKEN_BACK = 'taken_back'
export const ERR_PERMISSION_CARD = 'permission'

// Moving between ways (docs/protocol.md): the operator moves a person's own server session between its terminal and its chat
// (POST /api/sessions/{id}/way) once a turn has ended; the owner tells every viewer with `way`, the welcome carries a noted move.

/** How a session runs its agent: in its terminal, or as a chat (the agent's own protocol). */
export type SessionWay = 'terminal' | 'protocol'

/**
 * The session's way now (owner -> client): sent when a move changed it, and when a move is noted (pressed during a turn), replaced
 * or pressed away. `protocol` names a chat's protocol (at most MAX_WAY_PROTOCOL bytes), `noted` the way a noted move goes to,
 * `why` one sentence (at most MAX_WAY_WHY bytes): why the noted move waits, or why the session is back the way it came from.
 */
export interface WayMessage {
  t: 'way'
  way: SessionWay
  protocol?: string
  noted?: SessionWay
  why?: string
  /** The welcome's `expand`, said again to the operator's own chat connection alone while the session is a chat (I19). */
  expand?: boolean
  /** The welcome's `noMessage`, said again to each connection whose lines cannot reach the chat: only on a `protocol` way, never with `expand`. */
  noMessage?: boolean
  /** A move between ways is under way, whatever began it: sent as it begins and on every way message until its end. Never with `noted`. */
  moving?: boolean
  /**
   * The session opens in Chat (a launch as Chat that carried no first message): it runs in its terminal until the agent draws its
   * prompt, then moves to a fresh chat by itself. Sent while the opening lives; a way message without it says the opening is over.
   * Only with `way: "terminal"`.
   */
  opens?: boolean
  /** The terminal is shown while the session still opens; never cleared while the opening lives. Only beside `opens`. */
  opensShown?: boolean
  /**
   * The session can still take a fresh move to Chat: nothing written to its terminal yet and no turn begun, of an agent and a launch that
   * could start one. A page keeps a pointer's moves with no button held from the program while it is true. Only with `way: "terminal"`,
   * never with `moving`; a way message without it says it no longer can. Between way messages, a fresh message says it alone.
   */
  fresh?: boolean
}

/**
 * The session's fresh fact alone (proto.FreshMsg, the way message's `fresh`), when nothing else a way message says changed: a page takes
 * `fresh` from it and nothing else, and keeps everything it shows. A page that does not know it leaves it. The owner sends it saying
 * false (every change back to true comes with a way message); a page takes true from one only where a way message may say it, in the
 * session's terminal with no move under way, and acts on nothing else of a message past its bounds.
 */
export interface FreshMessage {
  t: 'fresh'
  fresh: boolean
}

/** Whether m is a fresh message: what a client acts on. */
export function validFresh(m: { t?: unknown; fresh?: unknown }): m is FreshMessage {
  return m.t === 'fresh' && typeof m.fresh === 'boolean'
}

/** The way message's bounds, in bytes (proto.MaxWayProtocol, proto.MaxWayWhy); the move's body (the route's). */
export const MAX_WAY_PROTOCOL = 32
export const MAX_WAY_WHY = 200
export const MAX_WAY_BODY = 64

/** The move's error codes: a submission, an answer or an interrupt during a move; a move whose conditions do not hold. */
export const ERR_MOVING = 'moving'
export const ERR_MOVE_REFUSED = 'move_refused'

/** Whether m is a way message within its bounds: what a client acts on. */
export function validWay(m: {
  t?: unknown
  way?: unknown
  protocol?: unknown
  noted?: unknown
  why?: unknown
  expand?: unknown
  noMessage?: unknown
  moving?: unknown
  opens?: unknown
  opensShown?: unknown
  fresh?: unknown
}): m is WayMessage {
  const ways = ['terminal', 'protocol']
  const bytes = (v: unknown) => new TextEncoder().encode(String(v)).length
  return (
    m.t === 'way' &&
    ways.includes(m.way as string) &&
    (m.noted === undefined || ways.includes(m.noted as string)) &&
    (m.protocol === undefined || (typeof m.protocol === 'string' && bytes(m.protocol) <= MAX_WAY_PROTOCOL)) &&
    (m.why === undefined || (typeof m.why === 'string' && bytes(m.why) <= MAX_WAY_WHY)) &&
    (m.expand === undefined || typeof m.expand === 'boolean') &&
    // A connection that cannot write is told so on a chat alone, and is never one whose line may be expanded.
    (m.noMessage === undefined || typeof m.noMessage === 'boolean') &&
    !(m.noMessage === true && (m.way !== 'protocol' || m.expand === true)) &&
    // A move under way is never one noted.
    (m.moving === undefined || typeof m.moving === 'boolean') &&
    !(m.moving === true && m.noted !== undefined) &&
    // An opening is said of a session in its terminal alone, its terminal shown only beside it.
    (m.opens === undefined || typeof m.opens === 'boolean') &&
    (m.opensShown === undefined || typeof m.opensShown === 'boolean') &&
    !((m.opens === true || m.opensShown === true) && m.way !== 'terminal') &&
    !(m.opensShown === true && m.opens !== true) &&
    // A fresh move is said of a session at rest in its terminal alone.
    (m.fresh === undefined || typeof m.fresh === 'boolean') &&
    !(m.fresh === true && (m.way !== 'terminal' || m.moving === true))
  )
}

export type TranscriptKind = 'prompt' | 'text' | 'tool' | 'file' | 'permission' | 'turn' | 'notice'
export type TranscriptPartName = 'input' | 'output' | 'diff' | 'card' | 'plan'

/** One entry of a chat's transcript (session.TranscriptEntry): `seq` its place, `mark` the session's count of changes as of its last. */
export interface TranscriptEntry {
  seq: number
  mark: number
  rev: number
  at: string
  kind: TranscriptKind
  turn: number
  ref?: string
  parent?: string
  /** A prompt: who sent it, their name, its text (none for an answer to a question: `answers` names it), its state. A text: `final` once closed. */
  by?: 'person' | 'conductor'
  byName?: string
  text?: string
  state?: string
  answers?: string
  final?: boolean
  /** A prompt sent without the as-written mark, for the agent to expand (I19): the operator's own typed line. */
  expanded?: boolean
  /** A prompt Conductor wrote (`by` `conductor`) whose `byName` is the person whose words it carries: signed `<name>, through Conductor`. */
  byPerson?: boolean
  /** A tool step, and a permission request. */
  tool?: string
  summary?: string
  inputBytes?: number
  inputSha256?: string
  /**
   * A permission request's head as the session made it (session.CardHead: the question's words, the tool or the tool server that
   * asks, the one line), and, for one that was taken, `cardSha256`, the SHA-256 of its card part's bytes (the part `card`).
   */
  head?: CardHead
  cardSha256?: string
  status?: 'running' | 'ok' | 'error' | 'denied' | 'interrupted'
  exit?: number
  durationMs?: number
  measured?: 'conductor'
  outputBytes?: number
  /** A file a tool changed. */
  path?: string
  outside?: boolean
  op?: 'create' | 'edit' | 'delete'
  added?: number
  removed?: number
  /** A permission request. */
  question?: string
  call?: string
  plain?: string
  cwd?: string
  choices?: string[]
  why?: string
  /**
   * A permission request's sort: absent for a request about a call; `server` for one the agent's program passes on from a tool server,
   * which names no call (`call` empty): `server` is that server's name as the program registered it (at most MAX_REQUEST_SERVER bytes)
   * and `message` its message (at most MAX_REQUEST_MESSAGE), both as its input holds them; its `tool` and its input's `arguments` are the
   * server's claims. `offersSession` says the request offers an answer for the rest of the agent's child's session (`choices` then hold
   * `allow_session`); its state is `allowedSession` once that answer was written. `denyStopsTurn` says a deny of it also stops the
   * agent's turn (its Deny reads "Deny and stop turn"); `denyNoMessage` that a deny reaches the agent with no message, so the card asks
   * for none. Each absent: a deny that goes on, carrying its message, as before.
   */
  permissionKind?: 'server'
  server?: string
  message?: string
  offersSession?: boolean
  denyStopsTurn?: boolean
  denyNoMessage?: boolean
  /**
   * A question the agent asks with its own question tool: its text as the session made it (utils/cardTree.ts parseAsk; at most
   * MAX_ASKED bytes as encoded); `choices` are then `answer` and `deny`, or `answer` alone for one asked while the agent's turn goes
   * on, which names no call (`call` empty): there is nothing to deny. `picked`, once a choice's answer was delivered, is its place,
   * from 1; none for an answer in the person's own words, shown to its sender alone.
   */
  ask?: CardHead
  picked?: number
  /**
   * A plan the agent asks approval for with its own plan tool: its text is the entry's part `plan` (at most MAX_PLAN bytes), `bytes` and
   * `sha256` that text's. `unasked` says the agent, once it is approved, goes back to a mode in which it asks nobody before it acts.
   */
  plan?: { bytes: number; sha256: string; unasked?: boolean }
  /** A turn. */
  phase?: 'start' | 'end'
  outcome?: string
  usage?: { inputTokens?: number; outputTokens?: number; costUsd?: number }
  /** A notice. */
  code?: string
  words?: string
}

/** What a chat's welcome says of its transcript (proto.WelcomeTranscript). */
export interface WelcomeTranscript {
  first: number
  last: number
  mark: number
}

/** A TRANSCRIPT frame's message: one entry, new or revised; a page (a reply naming `reqId`, or the replay after ready); a piece of a part. */
export type TranscriptMessage =
  | { t: 'entry'; entry: TranscriptEntry }
  | { t: 'page'; reqId?: string; entries: TranscriptEntry[]; first: number; last: number; more?: boolean }
  | { t: 'part'; reqId: string; seq: number; name: TranscriptPartName; offset: number; total: number; kept: number; data: string; cut?: boolean }
  | TranscriptCommands

/**
 * One of the agent's own commands (proto.Command): its name without the slash, the agent's own words for it, its argument hint,
 * its aliases.
 */
export interface AgentCommand {
  name: string
  words?: string
  hint?: string
  aliases?: string[]
}

/**
 * The agent's own commands (owner -> client, a TRANSCRIPT message, row 12 of the chat plan): the whole list as the session keeps
 * it, `rev` raised by each change, `more` when the agent listed more than MAX_COMMANDS. Sent to the operator's own chat connection
 * alone; a link's viewer and a peer are never sent it.
 */
export interface TranscriptCommands {
  t: 'commands'
  rev: number
  commands: AgentCommand[]
  more?: boolean
}

/** The commands message's bounds (proto.MaxCommands, MaxCommandName, MaxCommandAliases, MaxCommandAlias, MaxCommandWords, MaxCommandHint), in bytes but the counts. */
export const MAX_COMMANDS = 200
export const MAX_COMMAND_NAME = 64
export const MAX_COMMAND_ALIASES = 2
export const MAX_COMMAND_ALIAS = 32
export const MAX_COMMAND_WORDS = 120
export const MAX_COMMAND_HINT = 64

/** What a command's name and an alias are made of (proto.CommandNameShape). */
export const COMMAND_NAME = /^[A-Za-z0-9_][A-Za-z0-9_.:-]*$/

/**
 * Whether m is a commands message within its bounds (proto.TranscriptCommandsMsg.Valid): what a client acts on. A field it does not
 * know, on the message or on a command, refuses the whole message: nothing is taken without what it did not read.
 */
export function commandsValid(m: { t?: unknown; rev?: unknown; commands?: unknown; more?: unknown }): m is TranscriptCommands {
  const bytes = (v: string) => new TextEncoder().encode(v).length
  // eslint-disable-next-line no-control-regex
  const control = /[\u0000-\u001f\u007f-\u009f]/
  const text = (v: unknown, max: number) => v === undefined || (typeof v === 'string' && bytes(v) <= max && !control.test(v))
  const name = (v: unknown, max: number) => typeof v === 'string' && bytes(v) <= max && COMMAND_NAME.test(v)
  const known = (o: object, keys: string[]) => Object.keys(o).every((k) => keys.includes(k))
  if (m.t !== 'commands' || typeof m.rev !== 'number' || !Array.isArray(m.commands) || m.commands.length > MAX_COMMANDS) return false
  if (!known(m, ['t', 'rev', 'commands', 'more'])) return false
  if (m.more !== undefined && typeof m.more !== 'boolean') return false
  const seen = new Set<string>()
  for (const c of m.commands as AgentCommand[]) {
    if (!c || typeof c !== 'object' || !known(c, ['name', 'words', 'hint', 'aliases']) || !name(c.name, MAX_COMMAND_NAME) || seen.has(c.name)) return false
    seen.add(c.name)
    if (!text(c.words, MAX_COMMAND_WORDS) || !text(c.hint, MAX_COMMAND_HINT)) return false
    if (c.aliases !== undefined && (!Array.isArray(c.aliases) || c.aliases.length > MAX_COMMAND_ALIASES || !c.aliases.every((a) => name(a, MAX_COMMAND_ALIAS)))) return false
  }
  return true
}

/** A read of the transcript: entries after `after`, or the newest before `before`, at most `limit`; or a piece of a part. */
export interface TranscriptRequest {
  after?: number
  before?: number
  limit?: number
  part?: { seq: number; name: TranscriptPartName; offset?: number }
}

/** A piece of a part as the transport hands it back: its bytes decoded from `data`. */
export type TranscriptReply =
  | Extract<TranscriptMessage, { t: 'page' }>
  | (Omit<Extract<TranscriptMessage, { t: 'part' }>, 'data'> & { bytes: Uint8Array })

/** Whether r is within a `transcript_get`'s bounds (proto.TranscriptGet.Valid), its reqId aside. */
export function transcriptRequestValid(r: TranscriptRequest): boolean {
  const n = (v: number | undefined) => v === undefined || (Number.isInteger(v) && v >= 0)
  if (!n(r.after) || !n(r.before) || !n(r.limit) || (r.limit ?? 0) > MAX_TRANSCRIPT_PAGE) return false
  if (r.part) {
    return ['input', 'output', 'diff', 'card', 'plan'].includes(r.part.name) && Number.isInteger(r.part.seq) && r.part.seq > 0 && n(r.part.offset) && r.after === undefined && r.before === undefined && r.limit === undefined
  }
  return true
}

/** Decodes a TRANSCRIPT frame's payload; null for one past MAX_TRANSCRIPT or not a message of the four within its bounds. */
export function decodeTranscript(payload: Uint8Array): TranscriptMessage | null {
  if (payload.length > MAX_TRANSCRIPT) return null
  const m = parseJSON<TranscriptMessage>(payload)
  if (!m) return null
  switch (m.t) {
    case 'entry':
      return m.entry && typeof m.entry.seq === 'number' ? m : null
    case 'page':
      return Array.isArray(m.entries) ? m : null
    case 'part':
      return typeof m.reqId === 'string' && typeof m.data === 'string' ? m : null
    case 'commands':
      return commandsValid(m) ? m : null
  }
  return null
}

/** The bytes of a part's piece (its `data`, base64). */
export function partBytes(data: string): Uint8Array {
  const bin = atob(data)
  const out = new Uint8Array(bin.length)
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i)
  return out
}

// A chat's permission request (docs/protocol.md, Chat sessions): a call the agent put to Conductor's prompt tool is a `permission`
// entry and the session's question (kind `permission`, source `protocol`), answered by the operator alone with `permission_answer`,
// bound to the request by its call and its input's digest. Every other answer path is refused `permission`.

/**
 * A permission request's head (session.CardHead): `tree` its leaves in drawn order, each `[kind, [style, bytes]...]`, over `text`, the
 * leaves' pieces in order with one line feed between two leaves; `hidden` that a piece is a hidden character's mark. A card part
 * (`card`) is one JSON line `{"v":1,"inputSha256","short","hidden","head","tree"}`, a line feed, then its text, its tree of
 * containers `[type, ...children]` and leaves.
 */
export interface CardHead {
  tree: unknown[]
  text: string
  hidden: boolean
}

/**
 * The choices of a permission answer: no "always". `allow_session` only for a request whose entry says `offersSession`; `answer` only
 * for one whose entry carries a question (`ask`), which takes no allow.
 */
export type PermissionChoice = 'allow_once' | 'allow_session' | 'answer' | 'deny'

/**
 * The operator's answer to an open permission request (client -> owner): `question` the entry's question id, `call` and `sha256`
 * the entry's `call` and `inputSha256`, `cardSha256` where the page read the card the entry's `cardSha256`, `message` with a deny
 * what the agent is told. Answered `answer_ok` naming `reqId` once the
 * verdict was delivered, or `error` naming it: `question_answered`, `stale_request`, `not_answerer`, `read_only`, `moving`,
 * `not_protocol`, `bad_frame`.
 */
export interface PermissionAnswer {
  t: 'permission_answer'
  reqId: string
  question: string
  call: string
  sha256: string
  /** The digest of the card's bytes the page drew (the entry's `cardSha256`), where it read the card: 64 lowercase hex digits. */
  cardSha256?: string
  choice: PermissionChoice
  message?: string
  /** With `answer`, one of the two: the place of the question's choice, from 1, or the person's own words. */
  pick?: number
  text?: string
  /** With a deny of a plan (the entry's `plan`) and no `message`: what should be different, line breaks and all (MAX_PERMISSION_REVISE). */
  revise?: string
}

/** A permission answer's bounds, in bytes (proto.MaxPermissionQuestion, MaxPermissionCall, PermissionSha256Len, MaxPermissionMessage). */
export const MAX_PERMISSION_QUESTION = 32
export const MAX_PERMISSION_CALL = 128
export const PERMISSION_SHA256_LEN = 64
export const MAX_PERMISSION_MESSAGE = 500
/** A question's choices, the person's own words that answer it in bytes, and the question as its entry encodes it (session.MaxAsked). */
export const MAX_PERMISSION_CHOICES = 4
export const MAX_PERMISSION_TEXT = 1000
export const MAX_ASKED = 5 * 1024
/** A plan's text (session.MaxPlan), and what a person writes it should do differently (proto.MaxPermissionRevise), in bytes. */
export const MAX_PLAN = 64 * 1024
export const MAX_PERMISSION_REVISE = MAX_SUBMIT
/** A request a tool server passes on: its server's name and its message, in bytes (session.MaxRequestServer, MaxRequestMessage). */
export const MAX_REQUEST_SERVER = 128
export const MAX_REQUEST_MESSAGE = 2000

/** The permission request's error codes: an answer that no longer matches its request; an answer from anyone but the operator. */
export const ERR_STALE_REQUEST = 'stale_request'
export const ERR_NOT_ANSWERER = 'not_answerer'


/** Whether an answer is within permission_answer's bounds (proto.PermissionAnswer's), its reqId aside: what a page sends. */
export function permissionAnswerValid(a: Omit<PermissionAnswer, 't' | 'reqId'>): boolean {
  const n = (v: string) => new TextEncoder().encode(v).length
  return (
    typeof a.question === 'string' && n(a.question) >= 1 && n(a.question) <= MAX_PERMISSION_QUESTION &&
    typeof a.call === 'string' && n(a.call) <= MAX_PERMISSION_CALL &&
    typeof a.sha256 === 'string' && a.sha256.length === PERMISSION_SHA256_LEN && /^[0-9a-f]+$/.test(a.sha256) &&
    (a.cardSha256 === undefined || (typeof a.cardSha256 === 'string' && a.cardSha256.length === PERMISSION_SHA256_LEN && /^[0-9a-f]+$/.test(a.cardSha256))) &&
    (a.choice === 'answer'
      ? a.message === undefined &&
        (a.pick === undefined
          ? typeof a.text === 'string' && a.text.trim() !== '' && n(a.text) <= MAX_PERMISSION_TEXT
          : a.text === undefined && Number.isInteger(a.pick) && a.pick >= 1 && a.pick <= MAX_PERMISSION_CHOICES)
      : (a.choice === 'allow_once' || a.choice === 'allow_session' || a.choice === 'deny') && a.pick === undefined && a.text === undefined) &&
    (a.revise === undefined || (a.choice === 'deny' && a.message === undefined && typeof a.revise === 'string' && a.revise.trim() !== '' && n(a.revise) <= MAX_PERMISSION_REVISE)) &&
    (a.message === undefined || (typeof a.message === 'string' && n(a.message) <= MAX_PERMISSION_MESSAGE))
  )
}

/**
 * An agent's side shell (docs/protocol.md, An agent's side shell): `POST /api/sessions/{id}/shell`'s answer, the owner's id in the
 * path, then a terminal on `GET /ws/sessions/{id}/shell`. `started` is false when one ran and this is it.
 */
export interface SideShellAnswer {
  started: boolean
  cols: number
  rows: number
}

/** The side shell's body bound in bytes (api.maxShellBody); its size's bound is tile.ts's MAX_DIMENSION. */
export const MAX_SIDE_SHELL_BODY = 1024

/** The refusal of a shell for a session that runs elsewhere (a hosted one, one on another Runtime): the page offers no Shell. */
export const ERR_SHELL_NOT_HERE = 'shell_not_here'
