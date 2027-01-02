import type { TicketStart } from '~/utils/ticketStart'
import { DispatchOrder, through, throughOrAbsent, type AbsentOptions } from '~/utils/dispatchOrder'
import type { PlanViewDoc } from '~/utils/planView'
import type { SyncResult } from '~/utils/tracker'
import { ApiError, type ApiErrorBody } from './useApi'
import type { CrewCheck, CrewManifest, CrewPerson, Finding, RunAttempt, RunInfo, RunStep, RunTask, RunTicket } from './useSessions'
import type { CrewCompare } from '~/utils/protocol'

// Dispatch's client (docs/plans/dispatch.md, "web/app"; the routes in docs/protocol.md, Dispatch): the types of every reply, as
// useSessions.ts holds the crews' and the runs', the dispatch event's beside them, and the routes over useApi. Every page's state goes
// through its own ordering gate (useDispatch().gate, utils/dispatchOrder.ts); the operations go through useDispatchOps.ts and the live
// events through useDispatchLive.ts.

/** A ticket's status (Owner decisions, 4: six, fixed). */
export type TicketStatus = 'backlog' | 'ready' | 'in_progress' | 'in_review' | 'done' | 'cancelled'
/** A ticket's horizon, a roadmap's column: Now, Next, Later, or '' for not planned. */
export type Horizon = '' | 'now' | 'next' | 'later'
/** A project's tracker: its own (native), or a pointer at another one by its URL (external). */
export type Tracker = 'native' | 'external'
/**
 * What a project's close policy may require before a ticket is done: `verified` a delivery whose candidate passed its checks (DS2),
 * `merged` a live delivery link whose pull request GitHub says is merged, read a moment ago (IN1a).
 */
export type CloseRequirement = 'acceptance' | 'delivery' | 'verified' | 'merged'
/** The twelve colours a label may have, by name; the UI maps each to one of the brand's scales (utils/dispatch.ts). */
export type LabelColor = 'gray' | 'brown' | 'red' | 'orange' | 'amber' | 'yellow' | 'lime' | 'green' | 'teal' | 'cyan' | 'blue' | 'indigo'
/** What a list is sorted by: its updated or created time, its priority, its status, its title, its key, its milestone. */
export type DispatchSort = 'updated' | 'created' | 'priority' | 'status' | 'title' | 'key' | 'milestone'
/** What a dispatch event says changed. */
export type DispatchEntity = 'project' | 'ticket' | 'comment' | 'label' | 'milestone' | 'view' | 'person' | 'plan' | 'launch' | 'capture' | 'capture_send'

/** A project as its read carries it (GET /api/dispatch/projects/{key}). Times are RFC 3339; a zero one is absent. */
export interface DispatchProject {
  id: string
  key: string
  name: string
  description: string
  cwd: string
  tracker: Tracker
  trackerUrl: string
  closeRequires: CloseRequirement[]
  nextNumber: number
  numberFrom: number
  numberTo: number
  archivedAt?: string
  createdAt: string
  updatedAt: string
  rev: number
  /**
   * The project's share (docs/plans/sync-seams.md, OS-1b): pending, completing, shared, dormant or refused, with its words; '' with
   * words for a share interrupted (this machine's data copied) or a project no longer shared, unshared again.
   */
  share?: ProjectShare
  /** Another machine's project of the same key that this one's key holds back, and how many of its rows wait. */
  heldBy?: { key: string; rows: number }
}

/** A project's share as its page shows it. */
export interface ProjectShare {
  state: '' | 'pending' | 'completing' | 'shared' | 'dormant' | 'refused'
  words?: string
  reservedTo?: number
  shared?: string
}

/** The shares from which a person may share a project (project.share): none, unshared again with its words, refused, dormant. */
const SHAREABLE: ReadonlyArray<ProjectShare['state']> = ['', 'refused', 'dormant']

/**
 * Whether a project's page offers Share this project: a project not archived whose share is none, unshared again (an interrupted
 * share's "share it again"), refused or dormant, as the store takes a share from each; never one pending, completing or shared.
 */
export function canShareProject(project: Pick<DispatchProject, 'share'>, archived: boolean): boolean {
  return !archived && (!project.share || SHAREABLE.includes(project.share.state))
}

/** A project as the projects page lists it: its counts of open and done tickets, without its description, folder, URL or policy. */
export interface ProjectSummary {
  id: string
  key: string
  name: string
  tracker: Tracker
  archivedAt?: string
  open: number
  done: number
  rev: number
  updatedAt: string
}

export interface ProjectsPage {
  projects: ProjectSummary[]
  next?: string
}

export interface DispatchLabel {
  id: string
  projectId: string
  name: string
  color: LabelColor
  createdAt: string
  deletedAt?: string
  rev: number
}

export interface DispatchMilestone {
  id: string
  projectId: string
  name: string
  description: string
  /** YYYY-MM-DD, or '' for none. */
  target: string
  state: 'open' | 'closed'
  createdAt: string
  updatedAt: string
  deletedAt?: string
  rev: number
}

/** A saved view's query: a list's filter and sort as the store keeps them (labels and the milestone by id), and its grouping. */
export interface ViewQuery {
  status?: string[]
  priority?: number[]
  labels?: string[]
  owner?: string
  assignees?: string[]
  milestone?: string
  horizon?: string[]
  parent?: string
  blocked?: boolean
  q?: string
  deleted?: boolean
  sort?: string
  desc?: boolean
  group?: string
}

/** What a saved view shows its tickets as: a list, a board or a roadmap. */
export type ViewKind = 'list' | 'board' | 'roadmap'

export interface DispatchView {
  id: string
  /** '' for a view of every project. */
  projectId: string
  name: string
  kind: ViewKind
  query: ViewQuery
  createdAt: string
  updatedAt: string
  deletedAt?: string
  rev: number
}

/** A project with what its pages offer: its live labels by name, its live milestones by target, the saved views. */
export interface ProjectRead {
  project: DispatchProject
  labels: DispatchLabel[]
  milestones: DispatchMilestone[]
  views: DispatchView[]
}

/** A name of the directory the owner and assignee pickers offer (people are local names until identity exists). */
export interface DispatchPerson {
  name: string
  createdAt: string
}

/** A ticket as a list shows it: no description, criteria or acceptance; its labels by id, its assignees as `person:<name>` or `agent:<id>`. */
export interface TicketSummary {
  id: string
  projectId: string
  number: number
  key: string
  title: string
  status: TicketStatus
  priority: number
  horizon: Horizon
  owner: string
  assignees: string[]
  labels: string[]
  milestoneId: string
  parentId: string
  blocked: boolean
  createdAt: string
  updatedAt: string
  closedAt?: string
  deletedAt?: string
  rev: number
}

export interface TicketsPage {
  tickets: TicketSummary[]
  next?: string
  /** How many tickets the whole list holds. */
  total: number
}

/** The ticket at the other end of a reference: its parent, a relation's other end, a child, the ticket a run is linked to. */
export interface RelatedTicket {
  id: string
  key: string
  title: string
  status: TicketStatus
  deletedAt?: string
}

export interface TicketRelation {
  id: string
  fromId: string
  toId: string
  kind: 'blocks' | 'relates'
  createdAt: string
  createdBy: string
  deletedAt?: string
  other: RelatedTicket
}

/** One receipt of a delivery's verification receipt: a check's or a verify step's run against the candidate's commit, where it ran. */
export interface VerifiedReceipt {
  phase: 'check' | 'verify'
  id: string
  k: number
  where: string
  /** Absent when it never finished. */
  exit?: number
  stable: boolean
  logSha256?: string
}

/**
 * A delivery's verification receipt (DS2, PR-9): the candidate's receipts as the ledger had them when the link was added, recorded then and
 * never changed; `passed` when the attempt succeeded and every receipt finished with exit 0, stable, false for a candidate with no check.
 */
export interface LinkVerified {
  at: string
  passed: boolean
  attempt: number
  receipts: VerifiedReceipt[]
}

export interface TicketLink {
  id: string
  /** `decision` is reserved for durable decision records (Program item DR1): refused on a local write, kept when a merge brings one. */
  kind: 'delivery' | 'run' | 'external' | 'decision'
  ref: string
  url: string
  note: string
  /** A delivery's candidate, `<run>/<task>/<n>@<commit>` (DS2). */
  candidate?: string
  /** That candidate's verification receipt, when it names one. */
  verified?: LinkVerified
  createdAt: string
  createdBy: string
  deletedAt?: string
}

export interface TicketAttachment {
  id: string
  ticketId: string
  name: string
  size: number
  sha256: string
  contentType: string
  createdAt: string
  createdBy: string
  deletedAt?: string
}

export interface TicketComment {
  id: string
  ticketId: string
  /** Its 1-based place among the ticket's comments, derived at read. */
  n: number
  author: string
  by: string
  body: string
  createdAt: string
  editedAt?: string
  deletedAt?: string
  rev: number
}

/** A ticket's close policy as read: what its project requires, what it meets, what it lacks, and why an acceptance on record is unmet. */
export interface CloseState {
  requires: CloseRequirement[]
  /** `verified` is absent from a server before DS2's PR-9, `merged` from one before IN1a's PR-4: each read as unmet. */
  met: { acceptance: boolean; delivery: boolean; verified?: boolean; merged?: boolean }
  missing: CloseRequirement[]
  why?: string
  /** Why `verified` is unmet: "the delivered candidate build#2 failed the check test (exit 1)", "no delivery names a candidate". */
  verifiedWhy?: string
  /** Why `merged` is unmet, in the server's words. */
  mergedWhy?: string
}

// ---------------------------------------------------------------------------
// A ticket's GitHub item (Program item IN1a, docs/plans/tracker-linking.md; docs/protocol.md, "A ticket's GitHub item"): the Go shapes of
// internal/dispatch (ExternalSnapshot, TicketRead, Owners, LinkReadSummary, LinkRead) as the ticket's read carries them; PublicationSummary is with the publications, below.

/** An image of an import's manifest: its id (its URL without its query), and once done the attachment made of it, or why it was skipped. */
export interface SnapshotImage {
  id: string
  attachmentId?: string
  sha256?: string
  skipped?: 'type' | 'size'
}

/** What a read of the ticket's linked item kept (`externalSnapshot`): GitHub's fields as read, never mapped onto the ticket's own. */
export interface ExternalSnapshot {
  v: number
  system: string
  host: string
  space: string
  kind: 'issue' | 'change'
  id: string
  nodeId: string
  databaseId?: string
  url: string
  title: string
  bodySha256: string
  bodyBytes: number
  bodyTruncated?: boolean
  state: string
  stateReason?: string
  merged?: boolean
  mergedAt?: string
  mergeSha?: string
  headSha?: string
  baseRef?: string
  labels: string[]
  labelsTotal: number
  assignees: string[]
  milestone?: string
  author?: string
  authorId?: string
  createdAt?: string
  updatedAt: string
  closedAt?: string
  repro?: string
  reproSha256?: string
  descriptionSha256: string
  images: SnapshotImage[]
}

/** A ticket's field owners: `dispatch`, or the linked item's system (`github`). */
export interface TicketOwners {
  title: string
  description: string
}

/** The ticket's last read of its linked item (its ticket_reads row): when, by whom, and a failure's words. */
export interface TicketRead {
  externalId: string
  updatedAt?: string
  readAt?: string
  readBy?: string
  error?: string
  errorAt?: string
}

/**
 * A link's checks counted: passed, failed, pending and other; `incomplete` when the set is not whole (never all passed then); `readAt`
 * when the checks were read, set only when a later read could not read them and kept these (never shown under that read's time alone).
 */
export interface ChecksSummary {
  passed: number
  failed: number
  pending: number
  other: number
  incomplete: boolean
  omitted: number
  readAt?: string
}

/** A link's last read as the ticket's read carries it (`linkReads`, by link id). */
export interface LinkReadSummary {
  state?: string
  merged: boolean
  mergedAt?: string
  mergeSha?: string
  headSha?: string
  checks: ChecksSummary
  updatedAt?: string
  readAt?: string
  error?: string
}

/** One check of a link's read, at the pull request's head commit: `job:`, `run:` or `status:` its id's prefix. */
export interface LinkCheck {
  id: string
  name: string
  status: string
  conclusion?: string
  url?: string
  app?: string
  hasLog?: boolean
  completedAt?: string
}

/** A link's read whole (GET …/links/{id}/read): its checks among it, and why a cut list is cut. */
export interface LinkRead {
  system: string
  host: string
  kind: string
  nodeId: string
  state: string
  merged: boolean
  mergedAt?: string
  mergeSha?: string
  headSha?: string
  checks: LinkCheck[]
  /**
   * Why the checks are not whole; `readAt` when they were read, when a later read kept them (ChecksSummary.readAt); `notRead` a set no
   * read read, which a later read keeps nothing of.
   */
  incomplete?: { words: string[]; omitted?: number; readAt?: string; notRead?: boolean }
  updatedAt: string
  readAt?: string
  error?: string
  errorAt?: string
}

/** A ticket in full, as its page reads it (GET /api/dispatch/tickets/{key}), from one read transaction. */
export interface DispatchTicket {
  id: string
  projectId: string
  number: number
  key: string
  title: string
  description: string
  acceptance: string
  status: TicketStatus
  priority: number
  horizon: Horizon
  owner: string
  parentId: string
  milestoneId: string
  acceptedAt?: string
  acceptedBy?: string
  acceptedFor?: string
  acceptedCriteria?: string
  acceptedNote?: string
  /** `dispatch`, or the system its linked item is of (`github`), its kind imported or linked (IN1a). */
  source: string
  /** The linked item's identity, `<system>:<host>:<node id>`, and its URL. */
  externalId?: string
  externalUrl?: string
  /** What the last read of the linked item kept. */
  externalSnapshot?: ExternalSnapshot
  createdAt: string
  createdBy: string
  updatedAt: string
  closedAt?: string
  deletedAt?: string
  /** The other live tickets of this store's shared projects linked to the same tracker item (docs/plans/sync-seams.md), at most 8. */
  alsoLinked?: string[]
  rev: number
  /** The field owners, when the ticket has a linked item. */
  owners?: TicketOwners
  /** Its last read of the linked item, when one was made. */
  externalRead?: TicketRead
  /** Its live links' last reads, by link id (absent from a server before IN1a). */
  linkReads?: Record<string, LinkReadSummary>
  /** Its newest 10 publications to GitHub, and how many older ones a person can act on. */
  publications?: PublicationSummary[]
  publicationsNeedYou?: number
  assignees: string[]
  labels: string[]
  parent?: RelatedTicket
  children: { tickets: RelatedTicket[]; total: number }
  relations: TicketRelation[]
  relationsTotal: number
  blocked: boolean
  links: TicketLink[]
  attachments: TicketAttachment[]
  comments: TicketComment[]
  close: CloseState
  /** Its approved plan revisions' summaries, newest first, at most 10: none, one on a local write, more only where a merge left them. */
  approved?: PlanSummary[]
  /** How many launches it has. */
  launchCount?: number
}

/** One row of a ticket's history, as the store recorded it: one field set, added or removed by one operation. */
export interface DispatchChange {
  seq: number
  entity: DispatchEntity
  entityId: string
  ticketId?: string
  projectId?: string
  field?: string
  /** `observe` a field set from a read of the linked item, `adopt` one taken over from it (IN1a). */
  op: 'set' | 'add' | 'remove' | 'create' | 'delete' | 'reconcile' | 'migrate' | 'observe' | 'adopt'
  value: string
  prior?: string
  at: string
  actor: string
  by?: string
  opId: string
  /** The row's place in its operation, from 0. */
  n: number
}

export interface HistoryPage {
  changes: DispatchChange[]
  /** The seq to read after for the next page. */
  next?: number
}

/** An operation's receipt (docs/protocol.md, Dispatch operations): kept under its id, answered again for the same id. */
export interface DispatchReceipt {
  opId: string
  intent: string
  status: 'done' | 'failed'
  rev?: number
  id?: string
  key?: string
  repeat?: boolean
  error?: string
  refusal?: string
  missing?: CloseRequirement[]
}

/**
 * The `dispatch` event (GET /api/events): something of Dispatch's changed, for a page to read again. `seq` is the commit's last change;
 * `entity` what changed and `id` its id (empty for a person, and for the one event a commit that changed more than 64 entities of a kind
 * in a project sends for them); `ticket` the id of the ticket it belongs to and `project` its project's key, empty where there is none.
 * A commit's events arrive together. Nothing reads an event's `id` or `ticket` without checking it is set.
 */
export interface DispatchEvent {
  seq: number
  entity: DispatchEntity
  id: string
  ticket: string
  project: string
}

// ---------------------------------------------------------------------------
// Plan revisions and launches (Program item DS2, docs/plans/dispatch-evidence.md; docs/protocol.md, Plan revisions and Launches).

/** A plan revision's state: proposed, approved, superseded by a later approval, or withdrawn. */
export type PlanState = 'proposed' | 'approved' | 'superseded' | 'withdrawn'

/** Why an approved revision's approval no longer holds, and its remedy: `approve` (an intent edit) or `revise` (a comment handed over changed). */
export interface PlanStale {
  words: string
  remedy: 'approve' | 'revise'
}

/**
 * A plan revision as the list gives it (GET /api/dispatch/tickets/{key}/plans), never with its body: `n` its place among the ticket's
 * revisions; the approval's fields while it has one; `crewChanged` the saved crew edited since or gone, `agentsChanged` an agent resolving
 * otherwise now (both cured by a new revision alone); `expectedChecks` its tasks' checks and its manifest's verify steps, a comparison's
 * candidates counted once (each runs the same checks: it equals `compare.checksAtBase`). A ticket's read
 * carries its approved ones without the last three.
 */
export interface PlanSummary {
  id: string
  ticketId: string
  n: number
  basedOn?: string
  crewId: string
  crewName: string
  crewUpdatedAt?: string
  /** A full commit id of the crew's working directory: the input revision. */
  base: string
  digest: string
  bytes: number
  state: PlanState
  approvedAt?: string
  approvedBy?: string
  approvedNote?: string
  approvedRev?: number
  approvedIntent?: string
  withdrawnAt?: string
  withdrawnBy?: string
  createdAt: string
  createdBy: string
  fingerprint: string
  rev: number
  stale?: PlanStale
  crewChanged?: boolean
  agentsChanged?: boolean
  expectedChecks?: number
  /** What a comparison's revision starts (CP1): computed from its body at each read, never stored; absent for a revision of no comparison. */
  compare?: PlanCompare
  /**
   * False for a revision made on another machine (sync's seams, OS-1a): held here as its view alone, its crew and agents on that machine,
   * so it is drawn from its view and never launched here. `origin` and `approvedOrigin` name the machines that made it and last approved
   * it, absent for this one.
   */
  bodyHere?: boolean
  origin?: string
  approvedOrigin?: string
}

/**
 * What a comparison's revision starts, as the plan reads give it (docs/protocol.md, "A comparison's crew"; CP1): `candidates` its lanes, each
 * one session once the work may start; `reviews` its review tasks, each a session only after its candidate succeeds (so "up to");
 * `checksAtBase` the checks on each submitted candidate attempt (its task's checks and the manifest's verify steps at the base);
 * `brakemanTurn` whether Brakeman drafts the comparison; `checksUnread` why a file-form manifest's verify steps could not be read at the
 * base. No total: the engine keeps none (refunds, Retries and a candidate's own manifest change it).
 */
export interface PlanCompare {
  candidates: number
  reviews: number
  checksAtBase: number
  brakemanTurn: boolean
  checksUnread?: string
}

/** An agent a revision's crew names, as the catalog resolved it when the revision was made: what a launch and every attempt compare. */
export interface PlanAgent {
  id: string
  command: string[]
  startArgs: string[]
  yoloArgs: string[]
  envNames: string[]
  envSha256: string
  sha256: string
}

/** A source reference resolved at the base: a path relative to the crew's directory, a line range, a note, the git object and its kind. */
export interface PlanReference {
  path: string
  start?: number
  end?: number
  note?: string
  object: string
  kind: 'blob' | 'tree'
}

/** A decision a person will make: recorded and shown, not held, until durable decisions (Program item DR1) hold the tasks before it. */
export interface PlanDecision {
  id: string
  question: string
  /** An approval, a clarification, or an assignment: work a person does by hand, answered Done or Not done (HM1). */
  kind: 'approval' | 'clarification' | 'assignment'
  before: string[]
  /** Whom it is for (HM1): `role:architecture` (a responsibility of the crew) or `person:nate`; absent for the operator alone. */
  for?: string
}

/** The saved crew as a revision keeps it: the fields the page shows of it, its working directory and its yolo choice fixed. */
export interface PlanCrew {
  id: string
  name: string
  cwd?: string
  yolo?: boolean
  /** How its members run: `chat`, or missing for their terminals. */
  way?: 'chat'
  updatedAt?: string
  members?: Array<{ name: string; agentId: string; args?: string[]; account?: string; model?: string }>
  tasks?: Array<{ id: string; member: string; kind: 'work' | 'review'; needs?: string[]; checks?: CrewCheck[]; owner?: string }>
  manifest?: CrewManifest
  /** The crew's people as the revision keeps them (HM1): who owns its decisions and its tasks' outcomes. */
  people?: CrewPerson[]
  /** A comparison's block (CP1), as the revision keeps it: its candidates name the lanes' tasks, in the block's order. */
  compare?: CrewCompare
  /** Files that git does not keep, by their paths in the project's folder: each folder of the crew gets a copy. */
  files?: string[]
  /** The tests left to the project's own CI, in words: nothing here runs them. */
  ci?: string[]
}

/** A plan revision's body, immutable once made: what its approval covers and what a launch runs. */
export interface PlanBody {
  base: string
  crew: PlanCrew
  agents: PlanAgent[]
  manifestFile?: { path: string; blob: string; manifest: CrewManifest }
  references: PlanReference[]
  attachments: string[]
  comments: Array<{ id: string; sha256: string }>
  constraints: string
  decisions: PlanDecision[]
  note: string
  /** What of the linked item it hands over: absent when it hands over neither the steps to reproduce nor an evidence link. */
  source?: PlanSource
  /** What the operator had the ready-made crew run: absent for a saved crew. */
  ready?: PlanReady
}

/** A plan revision read whole (GET /api/dispatch/plans/{id}): its summary and its body. */
export type PlanRead = PlanSummary & { body?: PlanBody; view?: PlanViewDoc }

/** A reference as a proposal names it: the server resolves it at the base. */
export interface NewPlanReference {
  path: string
  start?: number
  end?: number
  note?: string
}

/** A check or a setup step of a ready-made crew, as the plan gives it: an argv, never a shell line. */
export interface PlanCheck {
  id: string
  argv: string[]
  timeoutSeconds?: number
}

/**
 * The crew the server makes in place of a saved one (#1333): a builder and a checker. An agent left out is the revision's it is based on,
 * else the server's to pick; `setup` and `checks` are the plan's, for what the project's own manifest has not.
 */
export interface PlanReady {
  builder?: string
  checker?: string
  setup?: PlanCheck[]
  /** What says whether the work builds: with the checks at most 8. */
  builds?: PlanCheck[]
  checks?: PlanCheck[]
  /** As the crew's (PlanCrew). */
  files?: string[]
  ci?: string[]
  /** The press makes the first commit of a folder that has none, as the page said. */
  firstCommit?: boolean
}

/** A proposal (POST …/{key}/plans): a saved crew's id (or `ready` for the ready-made one, never both), the base (HEAD when absent), the revision it revises, and what it hands over. */
export interface NewPlan {
  crew?: string
  ready?: PlanReady
  base?: string
  basedOn?: string
  references?: NewPlanReference[]
  attachments?: string[]
  comments?: string[]
  constraints?: string
  decisions?: PlanDecision[]
  note?: string
  /** What of the ticket's linked item the revision hands over (IN1a): the steps to reproduce, pinned, and evidence links; absent for neither. */
  source?: PlanSource
}

/**
 * A revision's choice of the ticket's source (docs/protocol.md, Plan revisions; dispatch.PlanSource): `repro` pins the linked item's
 * identity (the ticket's `externalId`) and the steps' SHA-256 (its snapshot's `reproSha256`) as the proposal showed them, so the approval
 * covers the very text handed over; `evidence` the live delivery or external links' ids, at most 8, each once.
 */
export interface PlanSource {
  repro?: { identity: string; sha256: string } | null
  evidence?: string[]
}

export interface PlanReply {
  receipt: DispatchReceipt
  plan: PlanSummary | null
}

/** A member's agent at a launch's start, with the version its identity probe reported. */
export interface LaunchAgent {
  member: string
  agent: string
  version: string
}

/** A launch as its route answers it (never its package): pending until its run's first transaction is committed, then started or failed. */
export interface LaunchSummary {
  id: string
  ticketId: string
  ticketKey: string
  planId: string
  planN: number
  runId: string
  label: string
  ticketRev: number
  intent: string
  criteria: string
  packageSha256: string
  state: 'pending' | 'started' | 'failed'
  why?: string
  agents: LaunchAgent[]
  createdAt: string
  createdBy: string
  fingerprint: string
  startedAt?: string
  rev: number
}

/** A launch read whole (GET /api/dispatch/launches/{id}): its summary and its package. */
export type LaunchRead = LaunchSummary & { package: unknown }

/** A launch's reply: started, the launch and its run (as GET /api/runs/{run} answers it); refused or failed, an ApiError carrying the rest. */
export interface LaunchReply {
  receipt: DispatchReceipt
  launch: LaunchSummary | null
  run: RunInfo | null
}

/**
 * A ticket's pull request before the press (GET …/{key}/pull-request): the title and text made of the done lines and the checks, or the
 * `url` of the one its change has, or why it cannot be opened (`refused`). Null when the newest crew ended with no approved change.
 */
export interface PullOffer {
  candidate?: string
  repository?: string
  title?: string
  text?: string
  /** The commits the crew began from that the remote does not have: the press publishes them too. */
  unpublished?: number
  url?: string
  refused?: string
}

/** A press answered: the pull request `opened` at `url`, or GitHub's own `form` there, filled in, and `why` (no gh signed in). */
export interface PullOpened {
  state: 'opened' | 'form'
  url: string
  branch?: string
  found?: boolean
  /** The text did not fit the form's address whole. */
  cut?: boolean
  why?: string
  notice?: string
}

/** What changed of a ticket since a launch (its `ChangedSince`): the intent fields set since whose value is not the package's, the live comments added since, the ticket's revision now. */
export interface LaunchChanges {
  fields: Array<'title' | 'description' | 'acceptance'>
  comments: number
  rev: number
}

/** A member of a run as a ticket's runs show it: its name, its latest session (joined to the live sessions), its status. */
export interface RunSummaryMember {
  name: string
  sessionId?: string
  status: 'pending' | 'starting' | 'running' | 'ended'
}

/** What a task's attempt in flight said stops it, its reason cut to 200 characters (the run's own page has it whole). */
export interface RunSummaryBlocker {
  task: string
  reason: string
  by: string
  at: string
}

/** A run as a ticket's runs summarize it (GET …/{key}/runs): from the engine, else its record, else the ledger's rows (`record` then). */
export interface RunSummary {
  id: string
  label: string
  state: RunInfo['state']
  outcome?: RunInfo['outcome']
  paused: boolean
  startedAt: string
  stoppedAt?: string
  record: boolean
  resumedFrom?: string
  resumedBy?: string
  ticket?: RunTicket
  /** At most 12. */
  members: RunSummaryMember[]
  /** Its tasks counted by state. */
  tasks: Partial<Record<RunTask['state'], number>>
  /** How many of its members' sessions waited on a person when the reply was made: the page counts its own from the live sessions. */
  questions: number
  /** At most 20. */
  blockers: RunSummaryBlocker[]
}

/** A launched or hand-linked run's chain held by other tickets too: their keys, and the words saying how, with the remedy. */
export interface ContestedChain {
  keys: string[]
  words: string
}

/**
 * One entry of a ticket's runs: a launch (its summary, its run once it started, what changed of the ticket since), a run linked by hand
 * (the link and its run), or another run of a chain the ticket holds (the launch or the link that holds it, the run it continues).
 */
export interface TicketRunEntry {
  kind: 'launch' | 'link' | 'run'
  launch?: LaunchSummary
  link?: TicketLink
  run?: RunSummary
  changed?: LaunchChanges
  contested?: ContestedChain
  continues?: string
}

/** A page of a ticket's runs, newest first: `next` the cursor of the page after it, absent on the last. */
export interface TicketRunsPage {
  entries: TicketRunEntry[]
  next?: string
}

/** A receipt of a candidate: a check's or a verify step's run against its commit, where it ran, how it ended, its log's hash. */
export interface CandidateReceipt {
  phase: 'check' | 'verify'
  id: string
  k: number
  /** The runtime it ran in: `native` until another exists. */
  where: string
  state: RunStep['state']
  exit?: number
  signal?: string
  timedOut: boolean
  killed: boolean
  stable: boolean
  /** Cut to 120 characters (the task route has it whole). */
  error?: string
  startedAt: string
  finishedAt?: string
  logSha256?: string
  logBytes: number
  logDropped: boolean
  /** What it ran fails without the candidate's change too. */
  before?: boolean
}

/** An attempt that submitted something, as a run's candidates show it: a work attempt's commit, a review's verdict and findings counted. */
export interface RunCandidate {
  task: string
  kind: 'work' | 'review'
  attempt: number
  /** A work attempt's result. */
  commit?: string
  /** Where it started: a review's, the commit it reviewed. */
  start?: string
  state: RunAttempt['state']
  stage?: string
  /** It is the task's result now. */
  standing: boolean
  /** A withdrawal took it back. */
  withdrawn: boolean
  acceptedAnyway?: { actor: string; at: string; command: string }
  verdict?: 'approved' | 'needs_changes'
  /** A review's findings counted by severity; their text is the task route's. */
  findings?: Partial<Record<Finding['severity'], number>>
  /** A review's answers for the ticket's done lines, counted; the answers are the task route's. Absent for none. */
  doneLines?: { met: number; of: number }
  /** The attempt's check and verify rows whose subject is the commit (for a review, the commit it reviewed), at most 16. */
  receipts: CandidateReceipt[]
  /** How many blocks of context its attempt was given (CT-3); absent for none. The task route lists them. */
  context?: number
}

/** A task's candidates on a page: at most 6, newest first, `more` the rest (which the task route reads). */
export interface TaskCandidates {
  task: string
  kind: 'work' | 'review'
  candidates: RunCandidate[]
  more: number
  /** The task's last attempt a withdrawal took back, 0 for none: every attempt at or below it was, whether or not it is listed. */
  withdrawn?: number
  /** How many of its attempts not listed a person accepted anyway: decisions its older candidates (`olderCandidates`) list. */
  acceptedOlder?: number
}

/** A page of a run's candidates (GET /api/runs/{run}/candidates): at most 8 tasks in the crew's order, `next` the last one's id when more follow. */
export interface RunCandidatesPage {
  run: string
  /** False for a run not managed (no tasks, no candidates). */
  managed: boolean
  base?: string
  candidates: TaskCandidates[]
  next?: string
  /** The tests its crew left to the project's own CI, in words. */
  ci?: string[]
}

/** What every Dispatch write carries beside its fields: the op id the browser mints, the revision it expects (none: absent), the display name. */
export interface OpBody {
  opId: string
  expectedRev?: number
  byName?: string
}

/** Where work kept in a folder goes (GET /api/dispatch/keep): its project, else the letters a new one gets and the projects with no folder. */
export interface KeepAt {
  folder: string
  project?: { key: string; name: string }
  letters?: string
  free?: Array<{ key: string; name: string }>
}

/** POST /api/dispatch/keep: words kept as a ticket of the folder's project; `letters` or `project` only where it has none. */
export interface KeepBody extends OpBody {
  folder: string
  words: string
  letters?: string
  project?: string
}

export interface KeepReply {
  ticket: { key: string; title: string }
  project: { key: string; made: boolean }
}

/**
 * A press of Sync's body (POST /api/dispatch/projects/{key}/sync): the project as the page read it, its id and tracker address, which the
 * server compares with the project before it does anything; `quiet`, the page's own sync as it opens.
 */
export interface SyncBody extends OpBody {
  projectId: string
  trackerUrl: string
  quiet?: boolean
}

export interface NewProject {
  key: string
  name: string
  description?: string
  cwd?: string
  tracker?: Tracker
  trackerUrl?: string
  closeRequires?: CloseRequirement[]
}

export interface NewTicket {
  project: string
  title: string
  description?: string
  acceptance?: string
  status?: TicketStatus
  priority?: number
  horizon?: Horizon
  owner?: string
  assignees?: string[]
  labels?: string[]
  milestone?: string
  parent?: string
}

/** A ticket's edit, every change one operation: the fields set (a parent by key, a milestone by id, '' for none) and the members added and removed. */
export interface TicketEdit {
  set?: Partial<{ title: string; description: string; acceptance: string; status: TicketStatus; priority: number; horizon: Horizon; owner: string; parent: string; milestone: string }>
  add?: { assignees?: string[]; labels?: string[] }
  remove?: { assignees?: string[]; labels?: string[] }
}

/** A saved view made (POST /api/dispatch/views): of the project with the key, or of every project without one. */
export interface NewView {
  project?: string
  name: string
  kind: ViewKind
  query: ViewQuery
}

/** A saved view's edit: each field given is set; its project never changes. */
export interface ViewEdit {
  name?: string
  kind?: ViewKind
  query?: ViewQuery
}

export interface ViewReply {
  receipt: DispatchReceipt
  view: DispatchView | null
}

export interface ProjectReply {
  receipt: DispatchReceipt
  project: DispatchProject | null
}

export interface TicketReply {
  receipt: DispatchReceipt
  ticket: DispatchTicket | null
}

export interface CommentReply {
  receipt: DispatchReceipt
  comment: TicketComment | null
}

export interface AttachmentReply {
  receipt: DispatchReceipt
  attachment: TicketAttachment | null
}

export interface LabelReply {
  receipt: DispatchReceipt
  label: DispatchLabel | null
}

export interface MilestoneReply {
  receipt: DispatchReceipt
  milestone: DispatchMilestone | null
}

/** A project's edit: each field given is set, its key never changing. */
export interface ProjectEdit {
  name?: string
  description?: string
  cwd?: string
  tracker?: Tracker
  trackerUrl?: string
  closeRequires?: CloseRequirement[]
}

export interface NewLabel {
  name: string
  color: LabelColor
}

export interface LabelEdit {
  name?: string
  color?: LabelColor
}

export interface NewMilestone {
  name: string
  description?: string
  /** YYYY-MM-DD, or '' for none. */
  target?: string
  state?: 'open' | 'closed'
}

export type MilestoneEdit = Partial<NewMilestone>

/** A relation made from the ticket a route names: it `blocks` the other, or `relates` to it. */
export interface NewRelation {
  kind: 'blocks' | 'relates'
  /** The other ticket's key, of the same project. */
  to: string
}

/** What a ticket is linked to outward (PR-11): where it was delivered (a merged pull request's or a release's URL, its merged state never
 * read), a page of another tracker's, or a managed run that worked on it. */
export type LinkKind = TicketLink['kind']

/**
 * A link made from a ticket: a `delivery` or an `external` one by its `url` (its `ref` the URL when none is given), a `run` one by the
 * run's id as its `ref`, a run the engine holds or has a record of and no other live ticket holds.
 */
export interface NewLink {
  kind: Exclude<LinkKind, 'decision'>
  ref?: string
  url?: string
  note?: string
  /** A delivery's candidate, `<run>/<task>/<n>@<commit>`: the server reads its verification receipt from the ledger (DS2). */
  candidate?: string
}

/** What an import of a GitHub item would make (POST /api/dispatch/external/preview): read, nothing written. */
export interface ExternalPreview {
  ref: { system: string; host: string; space: string; kind: 'issue' | 'change'; id: string }
  url: string
  title: string
  /** The description's first 2 KiB, and its whole length in bytes. */
  description: string
  descriptionLength: number
  /** The images an import would download, by their ids (their URLs without a query). */
  images: string[]
  /** Each image's alternative text as the issue gives it, in the order of `images`, '' for none (#989): what a screen reader says. */
  imageAlts?: string[]
  repro?: string
  state: string
  stateReason?: string
  labels: string[]
  assignees: string[]
  owners: TicketOwners
  /** The key of the live ticket that has the item as its linked issue already. */
  linked?: string
}

/** An import's own fields, beside the item's: what GitHub does not own. */
export interface ExternalImport {
  url: string
  status?: TicketStatus
  priority?: number
  horizon?: Horizon
  owner?: string
  assignees?: string[]
  labels?: string[]
  milestone?: string
}

/** An import's or a refresh's images: each done (an attachment), skipped, or pending (left by the budget or a failed download). */
export interface ExternalImageState {
  id: string
  attachmentId?: string
  skipped?: string
  pending?: boolean
}

export interface ImportReply {
  receipt: DispatchReceipt
  ticket?: DispatchTicket | null
  images?: ExternalImageState[]
}

export interface RefreshReply {
  changed: boolean
  /** A quiet refresh that read nothing (the ticket not due, or another read of it under way): GitHub was not asked. */
  skipped?: boolean
  receipt?: DispatchReceipt
  ticket?: DispatchTicket | null
  images?: ExternalImageState[]
}

/** How far a file's upload has gone, in bytes. */
export type UploadProgress = (sent: number, total: number) => void

const enc = encodeURIComponent

/**
 * An attachment's upload (POST …/{key}/attachments): a multipart body whose parts are the operation's `opId`, then `expectedRev` and
 * `byName` when given, and last `file`, in that order (docs/protocol.md), sent by XMLHttpRequest, the one way a browser says how far
 * a request's body has gone. Its reply and its failures are `request`'s: an ApiError with the server's code, `network` (status 0) when
 * the server could not be reached, the reply's body beside it (a refusal's receipt).
 */
function useUpload() {
  const { httpBase } = useApiBase()
  const admin = useWorkbenchToken()
  return function upload<T>(path: string, body: OpBody, file: File, progress?: UploadProgress): Promise<T> {
    const form = new FormData()
    form.append('opId', body.opId)
    if (body.expectedRev) form.append('expectedRev', String(body.expectedRev))
    if (body.byName) form.append('byName', body.byName)
    form.append('file', file, file.name)
    return new Promise<T>((resolve, reject) => {
      const xhr = new XMLHttpRequest()
      xhr.open('POST', httpBase.value + path)
      const token = admin.token.value
      if (token) xhr.setRequestHeader('Authorization', `Bearer ${token}`)
      xhr.responseType = 'text'
      if (progress) xhr.upload.onprogress = (e) => progress(e.loaded, e.lengthComputable ? e.total : file.size)
      xhr.onerror = () => reject(new ApiError(0, 'network', 'Cannot reach the server'))
      xhr.onabort = () => reject(new ApiError(0, 'network', 'The upload was stopped'))
      xhr.onload = () => {
        let data: unknown
        try {
          data = xhr.responseText ? JSON.parse(xhr.responseText) : undefined
        } catch {
          data = undefined
        }
        if (xhr.status >= 200 && xhr.status < 300) {
          resolve(data as T)
          return
        }
        const err = (data as ApiErrorBody | undefined)?.error
        if (xhr.status === 401) admin.answered(token, false)
        reject(new ApiError(xhr.status, err?.code ?? 'http_error', err?.message ?? `HTTP ${xhr.status}`, err ?? {}, data))
      }
      xhr.send(form)
    })
  }
}

// ---------------------------------------------------------------------------
// A ticket's publications to GitHub (Program item IN1a, docs/protocol.md, "A ticket's publications").

/** A publication's state: `unconfirmed` is never sent again (GitHub may still show its comment). */
export type PublicationState = 'draft' | 'sending' | 'sent' | 'failed' | 'unconfirmed' | 'discarded'

/** A publication as a list carries it, without its body (dispatch.PublicationSummary). Times are RFC 3339; a zero one is absent. */
export interface PublicationSummary {
  id: string
  ticket: string
  /** `linked` (the ticket's linked item) or `link:<id>`. */
  target: string
  /** `issue` or `change`, GitHub's type of the item read at the prepare. */
  targetKind: string
  targetUrl: string
  /** `owner/repo#n`. */
  targetRef: string
  targetNodeId: string
  targetSpaceId: string
  /** Of another store instance (a restored data directory): never sent and never closed here. */
  restored?: boolean
  /** GitHub's hidden marker, `<!-- conductor-publication:<id> -->`: the publication's random id, nothing of the ticket. */
  marker: string
  postSha256: string
  parts: string[]
  closeIssue?: 'completed' | 'not_planned'
  state: PublicationState
  tries: number
  attempt: number
  findSince?: string
  sentAsId?: string
  sentAsLogin?: string
  remoteId?: string
  remoteUrl?: string
  closeState?: 'pending' | 'closing' | 'closed' | 'refused'
  closeTries: number
  closeError?: string
  error?: string
  sendingAt?: string
  sentAt?: string
  sentBy?: string
  createdAt: string
  createdBy: string
  rev: number
}

/** A publication in its own read, its body among it. */
export type Publication = PublicationSummary & { body: string }

/** What the composer may offer (GET …/publish/offer): each part's exact Markdown, and where a publication may go. */
export interface PublishOffer {
  parts: Array<{ name: string; markdown: string }>
  targets: Array<{ target: string; url: string }>
}

/** A publication prepared, or read: `preview` the exact bytes Send posts, `postSha256` their SHA-256, which Send names. */
export interface PublicationPreview {
  publication: Publication
  preview: string
  postSha256: string
}

/** A publication made (POST …/publications, 201). */
export type PreparedPublication = PublicationPreview & { receipt: DispatchReceipt }

/** What a publication's prepare carries beside the op's fields. */
export interface NewPublication {
  target: string
  body: string
  parts?: string[]
  closeIssue?: 'completed' | 'not_planned'
}

export interface PublicationReply {
  receipt: DispatchReceipt
  publication: PublicationSummary | null
}

export interface PublicationsPage {
  publications: PublicationSummary[]
  /** The cursor of the next page, '' at the end. */
  next: string
}

/** Dispatch's routes, over useApi: the workbench token in the header, errors as ApiError (a refused operation's `body` carries its receipt). */
export function useDispatchApi() {
  const { request, requestBlob } = useApi()
  const upload = useUpload()
  return {
    /** A page of the projects by key, after `cursor` (a page's `next`). */
    projects: (cursor = '') => request<ProjectsPage>('/api/dispatch/projects' + (cursor ? `?cursor=${enc(cursor)}` : '')),
    project: (key: string) => request<ProjectRead>(`/api/dispatch/projects/${enc(key)}`),
    createProject: (body: OpBody & NewProject) => request<ProjectReply>('/api/dispatch/projects', { method: 'POST', body }),
    people: () => request<{ people: DispatchPerson[] }>('/api/dispatch/people').then((r) => r.people ?? []),
    /** A page of a list of tickets; `query` is the API's query string (utils/dispatchQuery.ts, apiQuery), without its `?`. */
    tickets: (query: string) => request<TicketsPage>('/api/dispatch/tickets' + (query ? `?${query}` : '')),
    ticket: (key: string) => request<{ ticket: DispatchTicket }>(`/api/dispatch/tickets/${enc(key)}`).then((r) => r.ticket),
    keepAt: (folder: string) => request<KeepAt>(`/api/dispatch/keep?folder=${enc(folder)}`),
    keep: (body: KeepBody) => request<KeepReply>('/api/dispatch/keep', { method: 'POST', body }),
    createTicket: (body: OpBody & NewTicket) => request<TicketReply>('/api/dispatch/tickets', { method: 'POST', body }),
    editTicket: (key: string, body: OpBody & TicketEdit) => request<TicketReply>(`/api/dispatch/tickets/${enc(key)}/edit`, { method: 'POST', body }),
    /** A page of a ticket's history after the change `after` (its seq; 0 from the start), oldest first, at most `limit` rows (1 to 500; 100 when absent). */
    history: (key: string, after = 0, limit?: number) => {
      const q = [after ? `after=${after}` : '', limit ? `limit=${limit}` : ''].filter(Boolean).join('&')
      return request<HistoryPage>(`/api/dispatch/tickets/${enc(key)}/history` + (q ? `?${q}` : ''))
    },
    /** The saved views a project's pages offer, by name: the project's own and every project's. */
    views: (project: string) => request<{ views: DispatchView[] }>(`/api/dispatch/views?project=${enc(project)}`).then((r) => r.views ?? []),
    createView: (body: OpBody & NewView) => request<ViewReply>('/api/dispatch/views', { method: 'POST', body }),
    editView: (id: string, body: OpBody & ViewEdit) => request<ViewReply>(`/api/dispatch/views/${enc(id)}/edit`, { method: 'POST', body }),
    deleteView: (id: string, body: OpBody) => request<ViewReply>(`/api/dispatch/views/${enc(id)}/delete`, { method: 'POST', body }),
    editProject: (key: string, body: OpBody & ProjectEdit) => request<ProjectReply>(`/api/dispatch/projects/${enc(key)}/edit`, { method: 'POST', body }),
    createLabel: (project: string, body: OpBody & NewLabel) => request<LabelReply>(`/api/dispatch/projects/${enc(project)}/labels`, { method: 'POST', body }),
    editLabel: (project: string, id: string, body: OpBody & LabelEdit) => request<LabelReply>(`/api/dispatch/projects/${enc(project)}/labels/${enc(id)}/edit`, { method: 'POST', body }),
    deleteLabel: (project: string, id: string, body: OpBody) => request<LabelReply>(`/api/dispatch/projects/${enc(project)}/labels/${enc(id)}/delete`, { method: 'POST', body }),
    createMilestone: (project: string, body: OpBody & NewMilestone) => request<MilestoneReply>(`/api/dispatch/projects/${enc(project)}/milestones`, { method: 'POST', body }),
    editMilestone: (project: string, id: string, body: OpBody & MilestoneEdit) => request<MilestoneReply>(`/api/dispatch/projects/${enc(project)}/milestones/${enc(id)}/edit`, { method: 'POST', body }),
    deleteMilestone: (project: string, id: string, body: OpBody) => request<MilestoneReply>(`/api/dispatch/projects/${enc(project)}/milestones/${enc(id)}/delete`, { method: 'POST', body }),
    deleteTicket: (key: string, body: OpBody) => request<TicketReply>(`/api/dispatch/tickets/${enc(key)}/delete`, { method: 'POST', body }),
    undeleteTicket: (key: string, body: OpBody) => request<TicketReply>(`/api/dispatch/tickets/${enc(key)}/undelete`, { method: 'POST', body }),
    /** A ticket's comments numbered after `after`, at most `limit` (1 to 50), tombstones among them so the numbers have no gap. */
    comments: (key: string, after: number, limit: number) =>
      request<{ comments: TicketComment[] }>(`/api/dispatch/tickets/${enc(key)}/comments?after=${after}&limit=${limit}`).then((r) => r.comments ?? []),
    addComment: (key: string, body: OpBody & { body: string }) => request<CommentReply>(`/api/dispatch/tickets/${enc(key)}/comments`, { method: 'POST', body }),
    editComment: (key: string, id: string, body: OpBody & { body: string }) => request<CommentReply>(`/api/dispatch/tickets/${enc(key)}/comments/${enc(id)}/edit`, { method: 'POST', body }),
    deleteComment: (key: string, id: string, body: OpBody) => request<CommentReply>(`/api/dispatch/tickets/${enc(key)}/comments/${enc(id)}/delete`, { method: 'POST', body }),
    addRelation: (key: string, body: OpBody & NewRelation) => request<TicketReply>(`/api/dispatch/tickets/${enc(key)}/relations`, { method: 'POST', body }),
    removeRelation: (key: string, id: string, body: OpBody) => request<TicketReply>(`/api/dispatch/tickets/${enc(key)}/relations/${enc(id)}/delete`, { method: 'POST', body }),
    /** A file attached to the ticket, its upload's progress said as it goes. */
    addAttachment: (key: string, body: OpBody, file: File, progress?: UploadProgress) => upload<AttachmentReply>(`/api/dispatch/tickets/${enc(key)}/attachments`, body, file, progress),
    removeAttachment: (key: string, id: string, body: OpBody) => request<AttachmentReply>(`/api/dispatch/tickets/${enc(key)}/attachments/${enc(id)}/delete`, { method: 'POST', body }),
    /** An attachment's content, fetched with the token, as the type the server serves it as (an SVG as application/octet-stream). */
    attachment: (id: string) => requestBlob(`/api/dispatch/attachments/${enc(id)}`),
    /** The owner's acceptance recorded, for the owner the ticket has now and against its criteria as they stand, with a note. */
    accept: (key: string, body: OpBody & { note?: string }) => request<TicketReply>(`/api/dispatch/tickets/${enc(key)}/accept`, { method: 'POST', body }),
    /** The acceptance on record cleared. */
    unaccept: (key: string, body: OpBody) => request<TicketReply>(`/api/dispatch/tickets/${enc(key)}/unaccept`, { method: 'POST', body }),
    addLink: (key: string, body: OpBody & NewLink) => request<TicketReply>(`/api/dispatch/tickets/${enc(key)}/links`, { method: 'POST', body }),
    removeLink: (key: string, id: string, body: OpBody) => request<TicketReply>(`/api/dispatch/tickets/${enc(key)}/links/${enc(id)}/delete`, { method: 'POST', body }),
    /** The ticket a run is linked to, for the run page's chip: the live one, else the latest-linked tombstone with `deletedAt`, else null. */
    runTicket: (run: string) => request<{ ticket: RelatedTicket | null }>(`/api/dispatch/links?run=${enc(run)}`).then((r) => r.ticket ?? null),
    /** A ticket's plan revisions' summaries, newest first, never a body. */
    plans: (key: string) => request<{ plans: PlanSummary[] }>(`/api/dispatch/tickets/${enc(key)}/plans`).then((r) => r.plans ?? []),
    /** A plan revision whole, by its id; `signal` ends the request. */
    plan: (id: string, signal?: AbortSignal) => request<{ plan: PlanRead }>(`/api/dispatch/plans/${enc(id)}`, { signal }).then((r) => r.plan),
    /** Who builds and who checks the ticket when nobody chose: the server's pick, from what is installed. */
    start: (key: string) => request<{ start: TicketStart }>(`/api/dispatch/tickets/${enc(key)}/start`).then((r) => r.start),
    /** The ticket's pull request, to read and change before the press. Nothing of it is asked of GitHub. */
    pullOffer: (key: string) => request<{ pullRequest: PullOffer | null }>(`/api/dispatch/tickets/${enc(key)}/pull-request`).then((r) => r.pullRequest),
    /** The press: the change pushed to a branch of its own and its pull request opened. The server's bound is the only one. */
    openPull: (key: string, body: { candidate: string; repository: string; title: string; text: string; byName?: string }) =>
      request<{ pullRequest: PullOpened; ticket?: DispatchTicket }>(`/api/dispatch/tickets/${enc(key)}/pull-request`, { method: 'POST', body }),
    /** The project's offer to have its rules written was answered: Start makes it no more. */
    rulesAnswered: (project: string) => request<void>('/api/launch/rules-answered', { method: 'POST', body: { project } }),
    proposePlan: (key: string, body: OpBody & NewPlan) => request<PlanReply>(`/api/dispatch/tickets/${enc(key)}/plans`, { method: 'POST', body }),
    /** The operator's approval of a revision: `expectedRev` the revision's, `ticketRev` the ticket's as shown, with a note. */
    approvePlan: (id: string, body: OpBody & { ticketRev?: number; note?: string }) => request<PlanReply>(`/api/dispatch/plans/${enc(id)}/approve`, { method: 'POST', body }),
    withdrawPlan: (id: string, body: OpBody) => request<PlanReply>(`/api/dispatch/plans/${enc(id)}/withdraw`, { method: 'POST', body }),
    /**
     * A managed run launched from the ticket's approved revision `plan`: `expectedRev` the ticket's, `label` the run's own name; for a
     * comparison's revision, `candidates` its count as the launch dialog stated it (refused `409 confirm_candidates` without it or with
     * another, `400 invalid` on any other revision).
     */
    launch: (key: string, body: OpBody & { plan: string; label?: string; candidates?: number; start?: boolean }) => request<LaunchReply>(`/api/dispatch/tickets/${enc(key)}/launch`, { method: 'POST', body }),
    /** Approves a plan of one builder and one checker and starts its run, as one act of the server's (#1358): answered as a launch is. */
    startPlan: (id: string, body: OpBody & { ticketRev?: number; label?: string }) => request<LaunchReply>(`/api/dispatch/plans/${enc(id)}/start`, { method: 'POST', body }),
    /** A launch whole, by its id. */
    launchRead: (id: string) => request<{ launch: LaunchRead }>(`/api/dispatch/launches/${enc(id)}`).then((r) => r.launch),
    /** A page of a ticket's launches, hand-linked runs and their chains' runs, newest first, `before` a page's `next`. */
    ticketRuns: (key: string, before = '') => request<TicketRunsPage>(`/api/dispatch/tickets/${enc(key)}/runs` + (before ? `?before=${enc(before)}` : '')),
    /** A page of a run's candidates with their receipts, from the ledger, `after` a page's `next` (a task's id). */
    runCandidates: (run: string, after = '') => request<RunCandidatesPage>(`/api/runs/${enc(run)}/candidates` + (after ? `?after=${enc(after)}` : '')),
    /** A task's candidates older than attempt `before`, six at most, newest first: the page holds that task alone. */
    olderCandidates: (run: string, task: string, before: number) =>
      request<RunCandidatesPage>(`/api/runs/${enc(run)}/candidates?task=${enc(task)}&before=${before}`),
    /** An operation's receipt, read without acting. */
    receipt: (opId: string) => request<{ receipt: DispatchReceipt }>(`/api/dispatch/ops/${enc(opId)}`).then((r) => r.receipt),
    // A ticket's publications to GitHub (IN1a): no timeout of the page's own, the server's deadline bounds each.
    publishOffer: (key: string) => request<PublishOffer>(`/api/dispatch/tickets/${enc(key)}/publish/offer`),
    preparePublication: (key: string, body: OpBody & NewPublication) => request<PreparedPublication>(`/api/dispatch/tickets/${enc(key)}/publications`, { method: 'POST', body }),
    /** A page of a ticket's publications, newest first, after `cursor`; `needYou` those a person can act on. */
    publications: (key: string, cursor = '', needYou = false) => {
      const q = [cursor ? `cursor=${enc(cursor)}` : '', needYou ? 'needYou=1' : ''].filter(Boolean).join('&')
      return request<PublicationsPage>(`/api/dispatch/tickets/${enc(key)}/publications` + (q ? `?${q}` : ''))
    },
    publication: (id: string) => request<PublicationPreview>(`/api/dispatch/publications/${enc(id)}`),
    sendPublication: (id: string, body: OpBody & { postSha256: string }) => request<PublicationReply>(`/api/dispatch/publications/${enc(id)}/send`, { method: 'POST', body }),
    checkPublication: (id: string) => request<{ publication: PublicationSummary }>(`/api/dispatch/publications/${enc(id)}/check`, { method: 'POST', body: {} }),
    closePublication: (id: string, body: OpBody) => request<{ publication: PublicationSummary }>(`/api/dispatch/publications/${enc(id)}/close`, { method: 'POST', body }),
    discardPublication: (id: string, body: OpBody) => request<PublicationReply>(`/api/dispatch/publications/${enc(id)}/discard`, { method: 'POST', body }),
    // A ticket's GitHub item (IN1a). These routes ask GitHub: they set no timeout of their own, so the server's deadline bounds them.
    /** What importing a GitHub item would make, read with the token kept for its host; `project` gives a short form its repository. */
    externalPreview: (url: string, project?: string) =>
      request<{ preview: ExternalPreview }>('/api/dispatch/external/preview', { method: 'POST', body: { url, ...(project ? { project } : {}) } }).then((r) => r.preview),
    /** A ticket made of a GitHub item, GitHub owning its title and description; its images downloaded as attachments. */
    importExternal: (project: string, body: OpBody & ExternalImport) => request<ImportReply>(`/api/dispatch/projects/${enc(project)}/import`, { method: 'POST', body }),
    /**
     * The project synced with its GitHub repository (issue 1323): each open issue it does not hold imported, the tickets it holds
     * refreshed, nothing written to GitHub. `quiet` is the page's own, as it opens: skipped within ten minutes of a sync's start.
     */
    syncProject: (project: string, body: SyncBody) =>
      request<{ sync: SyncResult }>(`/api/dispatch/projects/${enc(project)}/sync`, { method: 'POST', body }).then((r) => r.sync),
    /** The ticket's linked issue set, every field staying Dispatch's. */
    linkExternal: (key: string, body: OpBody & { url: string }) => request<TicketReply>(`/api/dispatch/tickets/${enc(key)}/external`, { method: 'POST', body }),
    /** The linked issue taken off: each field GitHub owned becomes Dispatch's with its text. */
    unlinkExternal: (key: string, body: OpBody) => request<TicketReply>(`/api/dispatch/tickets/${enc(key)}/external/delete`, { method: 'POST', body }),
    /** The linked item read again: the fields GitHub owns follow it; the ticket's status never moves. */
    refreshExternal: (key: string, body: OpBody & { images?: boolean; quiet?: boolean }) => request<RefreshReply>(`/api/dispatch/tickets/${enc(key)}/external/refresh`, { method: 'POST', body }),
    /** A field's owner moved: `dispatch` takes it over, `github` gives it back (read from GitHub first). */
    externalAuthority: (key: string, body: OpBody & { field: 'title' | 'description'; owner: 'dispatch' | 'github' }) =>
      request<TicketReply>(`/api/dispatch/tickets/${enc(key)}/external/authority`, { method: 'POST', body }),
    /** A link's item read again from GitHub, its checks among it. */
    readLink: (key: string, id: string) => request<{ read: LinkRead }>(`/api/dispatch/tickets/${enc(key)}/links/${enc(id)}/read`, { method: 'POST', body: {} }).then((r) => r.read),
    /** A link's last read whole, or null when it was never read. */
    linkRead: (key: string, id: string) => request<{ read: LinkRead | null }>(`/api/dispatch/tickets/${enc(key)}/links/${enc(id)}/read`).then((r) => r.read ?? null),
    /** The tickets whose linked item, or one of whose live links, is the GitHub item at `url` (at most 2 KiB). */
    ticketsOfExternal: (url: string) => request<TicketsPage>(`/api/dispatch/tickets?external=${enc(url)}`).then((r) => r.tickets ?? []),
  }
}

export type DispatchApi = ReturnType<typeof useDispatchApi>

/**
 * A Dispatch page's client and its ordering gate (utils/dispatchOrder.ts): `read` sends a request about one thing the page shows and
 * applies its reply only when the gate takes it, so every read and every operation's reply on the page lands in the order the gate keeps;
 * `readOrAbsent` the same for a thing that may not exist, its 404 ordered as any reply. One gate per page: each call makes its own.
 */
export function useDispatch() {
  const api = useDispatchApi()
  const gate = new DispatchOrder()
  function read<T>(thing: string, send: () => Promise<T>, apply: (reply: T) => void, rev?: (reply: T) => number | undefined): Promise<boolean> {
    return through(gate, thing, send, apply, rev)
  }
  function readOrAbsent<T>(thing: string, send: () => Promise<T>, o: AbsentOptions<T>): Promise<boolean> {
    return throughOrAbsent(gate, thing, send, o)
  }
  return { api, gate, read, readOrAbsent }
}
