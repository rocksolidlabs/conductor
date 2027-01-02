import type { CandidateReceipt, CloseRequirement, CloseState, DispatchChange, DispatchSort, DispatchTicket, Horizon, LabelColor, LaunchSummary, LinkVerified, PlanSummary, RelatedTicket, RunCandidate, TaskCandidates, TicketAttachment, TicketComment, TicketEdit, TicketLink, TicketRelation, TicketStatus, TicketSummary, Tracker, VerifiedReceipt } from '~/composables/useDispatch'
import { retried } from './dispatchOrder'
import { planReasons } from './dispatchPlans'
import type { Tone } from './tasks'

// Dispatch's words (docs/plans/dispatch.md, "web/app"): the key parser; the vocabularies of a ticket's fields with their words, colours
// and icons; a ticket's state in words; the close policy's words; the list's sorts; the board's and the roadmap's columns; the list's
// keyboard model, a roving focus by key; a ticket's history in words. Pure: the pages read them, vitest proves them.

// ---------------------------------------------------------------------------
// Keys

/** A project's key: one upper-case letter, then one to five upper-case letters or digits (CND), chosen at creation and never changed. */
export const PROJECT_KEY_PATTERN = /^[A-Z][A-Z0-9]{1,5}$/

/** Whether `key` is a project's key. */
export function validProjectKey(key: string): boolean {
  return PROJECT_KEY_PATTERN.test(key)
}

export interface TicketKeyParts {
  /** The project's key: CND. */
  project: string
  /** The ticket's number in its project: 12. */
  number: number
  /** The key as the store writes it: CND-12. */
  key: string
}

/**
 * A ticket's key read as the store reads one (dispatch.ParseKey): its project's key, a dash and its number, digits without a leading zero,
 * 1 or more, at most 18 of them; null for anything else, a key in lower case among it.
 */
export function parseTicketKey(s: string): TicketKeyParts | null {
  const m = /^([A-Z][A-Z0-9]{1,5})-([1-9][0-9]{0,17})$/.exec(s)
  if (!m) return null
  return { project: m[1]!, number: Number(m[2]), key: s }
}

/** A project's page: /dispatch/CND. */
export function projectPath(project: string): string {
  return `/dispatch/${encodeURIComponent(project)}`
}

/** A ticket's page by its key: /dispatch/CND/12; '' for what is no ticket's key. */
export function ticketPath(key: string): string {
  const k = parseTicketKey(key)
  return k ? `/dispatch/${k.project}/${k.key.slice(k.project.length + 1)}` : ''
}

// ---------------------------------------------------------------------------
// The vocabularies

/** A colour of Nuxt UI's palette (app.config.ts): status colours, never the brand's terracotta. */
export type WordColor = 'primary' | 'success' | 'info' | 'warning' | 'error' | 'neutral'

/** A value in words, with its icon and its colour. */
export interface Word {
  label: string
  icon: string
  color: WordColor
}

/** A ticket's statuses in a board's order (Owner decisions, 4). */
export const TICKET_STATUSES: readonly TicketStatus[] = ['backlog', 'ready', 'in_progress', 'in_review', 'done', 'cancelled']

/** As a run's task: in progress green as running, in review blue as checking, done the brand's colour, the waiting hollow, cancelled grey. */
const STATUS_WORDS: Record<TicketStatus, Word> = {
  backlog: { label: 'Backlog', icon: 'i-lucide-circle-dashed', color: 'neutral' },
  ready: { label: 'Ready', icon: 'i-lucide-circle', color: 'neutral' },
  in_progress: { label: 'In progress', icon: 'i-lucide-circle-play', color: 'success' },
  in_review: { label: 'In review', icon: 'i-lucide-circle-dot', color: 'info' },
  done: { label: 'Done', icon: 'i-lucide-circle-check', color: 'primary' },
  cancelled: { label: 'Cancelled', icon: 'i-lucide-circle-x', color: 'neutral' },
}

/** A status in words; one the vocabulary lacks (a newer server's) as it is. */
export function statusWord(status: string): Word {
  return STATUS_WORDS[status as TicketStatus] ?? { label: status, icon: 'i-lucide-circle', color: 'neutral' }
}

export interface PriorityWord extends Word {
  /** The priority's number, 0 (none) to 4 (urgent). */
  value: number
  /** Its name in a link's query: ?priority=high. */
  name: 'none' | 'low' | 'medium' | 'high' | 'urgent'
}

/** A ticket's priorities by their number: none 0 to urgent 4. Urgent alone is coloured: a priority is no operational status. */
export const PRIORITIES: readonly PriorityWord[] = [
  { value: 0, name: 'none', label: 'No priority', icon: 'i-lucide-minus', color: 'neutral' },
  { value: 1, name: 'low', label: 'Low', icon: 'i-lucide-signal-low', color: 'neutral' },
  { value: 2, name: 'medium', label: 'Medium', icon: 'i-lucide-signal-medium', color: 'neutral' },
  { value: 3, name: 'high', label: 'High', icon: 'i-lucide-signal-high', color: 'neutral' },
  { value: 4, name: 'urgent', label: 'Urgent', icon: 'i-lucide-triangle-alert', color: 'error' },
]

/** A priority in words; one outside 0 to 4 as its number. */
export function priorityWord(p: number): PriorityWord {
  return PRIORITIES[p] ?? { value: p, name: 'none', label: `Priority ${p}`, icon: 'i-lucide-minus', color: 'neutral' }
}

export interface HorizonWord extends Word {
  value: Horizon
  /** Its name in a link's query: ?horizon=now, `none` for not planned. */
  name: 'now' | 'next' | 'later' | 'none'
}

/** A ticket's horizons in the roadmap's order: Now, Next, Later, then Not planned. */
export const HORIZONS: readonly HorizonWord[] = [
  { value: 'now', name: 'now', label: 'Now', icon: 'i-lucide-zap', color: 'neutral' },
  { value: 'next', name: 'next', label: 'Next', icon: 'i-lucide-arrow-right', color: 'neutral' },
  { value: 'later', name: 'later', label: 'Later', icon: 'i-lucide-clock', color: 'neutral' },
  { value: '', name: 'none', label: 'Not planned', icon: 'i-lucide-minus', color: 'neutral' },
]

/** A horizon in words; one the vocabulary lacks as it is. */
export function horizonWord(h: string): HorizonWord {
  return HORIZONS.find((x) => x.value === h) ?? { value: h as Horizon, name: 'none', label: h, icon: 'i-lucide-minus', color: 'neutral' }
}

/**
 * A label's colour as a dot: each of the store's twelve names on one of the brand's scales at a shade (docs/design/brand.md; the store
 * keeps a name, never a value a client chose), terracotta never among them, since it is the brand's artwork.
 */
export const LABEL_COLORS: Record<LabelColor, string> = {
  gray: 'bg-zinc-400',
  brown: 'bg-signal-800',
  red: 'bg-brick-500',
  orange: 'bg-signal-500',
  amber: 'bg-signal-400',
  yellow: 'bg-signal-200',
  lime: 'bg-active-300',
  green: 'bg-active-500',
  teal: 'bg-forest-400',
  cyan: 'bg-harbor-300',
  blue: 'bg-harbor-500',
  indigo: 'bg-harbor-700',
}

/** A label's dot; grey for a colour the vocabulary lacks. */
export function labelDot(color: string): string {
  return LABEL_COLORS[color as LabelColor] ?? LABEL_COLORS.gray
}

/** The twelve colours a label may be given, in the order a picker offers them, each with its name in words and its dot. */
export const LABEL_COLOR_CHOICES: ReadonlyArray<{ value: LabelColor; label: string; dot: string }> = (Object.keys(LABEL_COLORS) as LabelColor[]).map((value) => ({
  value,
  label: value[0]!.toUpperCase() + value.slice(1),
  dot: LABEL_COLORS[value],
}))

/** Whether `color` is one of the store's twelve names: a label is never given a value of the client's own. */
export function isLabelColor(color: string): color is LabelColor {
  return Object.hasOwn(LABEL_COLORS, color)
}

/** A project's tracker in words: Dispatch itself, or a pointer at another one. */
export const TRACKERS: Record<Tracker, { label: string; icon: string }> = {
  native: { label: 'Dispatch', icon: 'i-lucide-ticket' },
  external: { label: 'External', icon: 'i-lucide-external-link' },
}

// ---------------------------------------------------------------------------
// A ticket in words

/** A ticket's state in words, as a run's task has its own: deleted, closed, blocked by an open ticket, or its status. */
export function ticketWords(t: Pick<TicketSummary, 'status' | 'blocked'> & { deletedAt?: string }): { text: string; tone: Tone } {
  if (t.deletedAt) return { text: 'Deleted', tone: 'muted' }
  const status = statusWord(t.status).label
  if (t.status === 'done') return { text: status, tone: 'success' }
  if (t.status === 'cancelled') return { text: status, tone: 'muted' }
  if (t.blocked) return { text: `${status} · blocked`, tone: 'warning' }
  return { text: status, tone: 'default' }
}

/**
 * The tickets a crew is at work on, by their keys, each with its run (#1358): the runs launched from a ticket that are running, or wait
 * on a person, and neither stopped nor ended. A ticket's row and its page say so beside its status, which a launch does not change.
 */
export function ticketsAtWork(runs: readonly { id: string; state: string; stoppedAt?: string; outcome?: string; ticket?: { key: string } }[]): Map<string, string> {
  const out = new Map<string, string>()
  for (const r of runs) {
    if (r.ticket && (r.state === 'running' || r.state === 'needs_input') && !r.stoppedAt && !r.outcome && !out.has(r.ticket.key)) out.set(r.ticket.key, r.id)
  }
  return out
}

/**
 * The edit that takes a ticket's assignees from `before` to `next`: the members to add and to remove, in one operation; null when they
 * are the same, since the store refuses an edit that changes nothing.
 */
export function assigneesEdit(before: readonly string[], next: readonly string[]): TicketEdit | null {
  return membersEdit('assignees', before, next)
}

/**
 * The edit that takes a ticket's members of a set (its assignees or its labels) from `before` to `next`: the members to add and to remove,
 * in one operation; null when they are the same.
 */
export function membersEdit(field: 'assignees' | 'labels', before: readonly string[], next: readonly string[]): TicketEdit | null {
  const add = next.filter((a) => !before.includes(a))
  const remove = before.filter((a) => !next.includes(a))
  if (!add.length && !remove.length) return null
  const change: TicketEdit = {}
  if (add.length) change.add = { [field]: add }
  if (remove.length) change.remove = { [field]: remove }
  return change
}

/**
 * A person's picks of a ticket's assignees, from the click until the edit that carries them has answered (DispatchTicketPage): each member
 * ticked or unticked, as the person did it, against the list the picker showed. The picker shows the ticket's assignees with the picks
 * applied (`shown`), so a second tick made while the first one's edit is on its way builds on it. An edit is made when it is sent, from
 * the picks pending then and the ticket as the edit before it left it (`take`): it adds and removes only the members the person touched,
 * and a member ticked and unticked before it went is no change at all. A pick stays pending until the edit that carried it has answered,
 * done or not (`settle`), unless the person picked that member again since.
 */
export class AssigneePicks {
  /** By actor: whether the person wants it assigned, and the number of the pick; a later pick of the same actor replaces it. */
  private readonly picks = new Map<string, { on: boolean; n: number }>()
  private n = 0

  /** The set the picks are of: a ticket's assignees (actors), or its labels (ids), picked the same way. */
  constructor(private readonly field: 'assignees' | 'labels' = 'assignees') {}

  /** What the picker shows: the ticket's assignees without those unticked, then those ticked, in the order picked. */
  shown(assignees: readonly string[]): string[] {
    const out = assignees.filter((a) => this.picks.get(a)?.on !== false)
    for (const [a, p] of this.picks) if (p.on && !out.includes(a)) out.push(a)
    return out
  }

  /** The picker's new list, against the list it showed: each member ticked or unticked is a pick. Answers the picks made, to settle. */
  pick(shown: readonly string[], next: readonly string[]): Map<string, number> {
    const made = new Map<string, number>()
    for (const a of next) if (!shown.includes(a)) made.set(a, ++this.n)
    for (const a of shown) if (!next.includes(a)) made.set(a, ++this.n)
    for (const [a, n] of made) this.picks.set(a, { on: next.includes(a), n })
    return made
  }

  /**
   * The edit that makes every pending pick hold on the ticket's assignees as they are now (null when they all hold already), and the
   * picks it carries, to settle once it has answered.
   */
  take(assignees: readonly string[]): { edit: TicketEdit | null; carried: Map<string, number> } {
    return { edit: membersEdit(this.field, assignees, this.shown(assignees)), carried: new Map([...this.picks].map(([a, p]) => [a, p.n])) }
  }

  /** The picks given are no longer pending (their edit answered, done or not), each unless its member was picked again since. */
  settle(picks: ReadonlyMap<string, number>): void {
    for (const [a, n] of picks) if (this.picks.get(a)?.n === n) this.picks.delete(a)
  }

  /** Every pick forgotten: the page shows another ticket. */
  clear(): void {
    this.picks.clear()
  }
}

/** An assignee's actor read: a person by name (person:Alice), or one of the catalog's agents by id (agent:claude). */
export function assigneeOf(actor: string): { kind: 'person' | 'agent'; name: string } {
  if (actor.startsWith('agent:')) return { kind: 'agent', name: actor.slice(6) }
  return { kind: 'person', name: actor.startsWith('person:') ? actor.slice(7) : actor }
}

// ---------------------------------------------------------------------------
// The close policy

const REQUIREMENT_WORDS: Record<CloseRequirement, string> = {
  acceptance: "the owner's acceptance",
  delivery: 'a delivery link',
  verified: 'a verified delivery',
  merged: 'a delivery GitHub says is merged',
}

/** What a close policy requires, in words: "the owner's acceptance". */
export function requirementWords(r: string): string {
  return REQUIREMENT_WORDS[r as CloseRequirement] ?? r
}

/** "a", "a and b", "a, b and c". */
export function andList(items: readonly string[]): string {
  if (items.length <= 1) return items[0] ?? ''
  return `${items.slice(0, -1).join(', ')} and ${items.at(-1)}`
}

export interface ClosePolicyWords {
  /** "To close: the owner's acceptance · a delivery link", or that nothing is required. */
  summary: string
  /** Each requirement with whether the ticket meets it. */
  items: Array<{ requirement: CloseRequirement; words: string; met: boolean }>
  /** Why an acceptance on record is unmet ("accepted for Alice; the owner is now Bob"), '' when none is. */
  why: string
}

/** A ticket's close policy in words, from its read's `close`. */
export function closePolicyWords(close: CloseState): ClosePolicyWords {
  const items = close.requires.map((r) => ({ requirement: r, words: requirementWords(r), met: !!close.met[r] }))
  return {
    summary: items.length ? `To close: ${items.map((i) => i.words).join(' · ')}` : 'Closes with nothing required',
    items,
    why: close.why ?? '',
  }
}

/** A move to Done the policy refused (409 close_policy), from the receipt's `missing`: "It needs the owner's acceptance to be done." */
export function closeRefusalWords(missing: readonly string[]): string {
  if (!missing.length) return 'The close policy refused it.'
  return `It needs ${andList(missing.map(requirementWords))} to be done.`
}

/** A run link refused (409 run_linked) because another live ticket holds the run, the receipt's key naming it: a run belongs to one ticket. */
export function runLinkedWords(holder?: string): string {
  return holder ? `The run is linked to ${holder} already: a run belongs to one ticket.` : 'The run is linked to another ticket already: a run belongs to one ticket.'
}

/**
 * What a project's close policy may require, in the order a policy is kept and said: `verified` is DS2's (PR-9), and implies a delivery;
 * `merged` IN1a's, a live delivery link whose pull request GitHub says is merged, read again as the ticket closes.
 */
export const CLOSE_REQUIREMENTS: ReadonlyArray<{ value: CloseRequirement; label: string; description: string }> = [
  { value: 'acceptance', label: "The owner's acceptance", description: 'Recorded by a button of its own, for the owner and against the criteria as they stand' },
  { value: 'delivery', label: 'A delivery link', description: "The merged pull request's or the release's URL" },
  { value: 'verified', label: 'A verified delivery', description: 'A delivery link naming a candidate of its runs whose checks all passed on its commit' },
  { value: 'merged', label: 'Merged on GitHub', description: 'A delivery pull request GitHub says is merged: read again when the ticket is closed' },
]

/** A close policy as the person ticked it, in the order the policy keeps (acceptance, delivery, verified, then merged), each once. */
export function closeRequiresOf(picked: readonly string[]): CloseRequirement[] {
  return CLOSE_REQUIREMENTS.map((r) => r.value).filter((r) => picked.includes(r))
}

/** Whether two close policies require the same things, whatever their order. */
export function samePolicy(a: readonly string[], b: readonly string[]): boolean {
  const x = closeRequiresOf(a)
  const y = closeRequiresOf(b)
  return x.length === y.length && x.every((r, i) => r === y[i])
}

/** The owner and the acceptance criteria an Accept was clicked for: what it records the acceptance of. */
export interface AcceptSeen {
  owner: string
  acceptance: string
}

/**
 * Why an Accept waiting its turn (behind an upload, an edit) is not sent: another person changed the owner or the criteria after it was
 * clicked, and the store would record it for the owner and the criteria it holds then, which the person never saw. '' when neither
 * changed. Accepting again is the person's own choice, made for what is shown now.
 */
export function acceptChangedWords(seen: AcceptSeen, now: AcceptSeen): string {
  const owner = seen.owner !== now.owner
  const criteria = seen.acceptance !== now.acceptance
  if (!owner && !criteria) return ''
  const what = [owner ? (now.owner ? `the owner changed to ${now.owner}` : 'the owner was taken off') : '', criteria ? 'the acceptance criteria changed' : ''].filter(Boolean)
  const said = andList(what)
  return `${said.charAt(0).toUpperCase()}${said.slice(1)} before it was recorded, so nothing was accepted: read the ticket as it is now, and accept again if it holds.`
}

/** A close policy in words, for a sentence: "the owner's acceptance and a delivery link", or "nothing". */
export function policyWords(requires: readonly string[]): string {
  const r = closeRequiresOf(requires)
  return r.length ? andList(r.map(requirementWords)) : 'nothing'
}

/**
 * What a close policy's draft on the project's settings does when the project's policy changes under it. 'saved': the policy this page
 * sent (`sent`, null when no save of it is on its way) is the project's now, so it becomes the draft's base, and the draft is kept as it
 * is ticked, a tick made while the save was on its way included. 'follow': the draft was left untouched (it is its base) or is the new
 * policy already, so it follows the project's. 'keep': something else is ticked and not saved, so it keeps its base and Save says theirs.
 */
export function policyOnChange(
  draft: readonly string[],
  base: readonly string[],
  sent: readonly string[] | null,
  now: readonly string[],
): 'saved' | 'follow' | 'keep' {
  if (sent && samePolicy(now, sent)) return 'saved'
  if (samePolicy(draft, base) || samePolicy(draft, now)) return 'follow'
  return 'keep'
}

/**
 * What Save does with a close policy ticked on the project's settings. The draft was ticked from `base`, the policy the project held
 * then; `project` is the project as the page holds it now. Nothing to send when the draft is the project's policy already. When the
 * project's policy is no longer the draft's base, another person changed it meanwhile: theirs is said and nothing sent, so it is never
 * replaced unseen (the next Save, made from theirs, replaces it knowingly). Otherwise the draft is sent on the project's revision, which
 * another person's edit of the project's other fields may have moved: only the policy is sent, so their edit is kept.
 */
export function policySave(
  draft: readonly string[],
  base: readonly string[],
  project: { closeRequires: readonly string[]; rev: number },
): { send: CloseRequirement[]; expectedRev: number } | { theirs: CloseRequirement[] } | null {
  if (samePolicy(draft, project.closeRequires)) return null
  if (!samePolicy(base, project.closeRequires)) return { theirs: closeRequiresOf(project.closeRequires) }
  return { send: closeRequiresOf(draft), expectedRev: project.rev }
}

/** A ticket as its close card reads it: its policy's state, its owner, its acceptance on record, its links. */
export type ClosingTicket = Pick<DispatchTicket, 'close' | 'owner' | 'status' | 'acceptedAt' | 'acceptedBy' | 'acceptedFor' | 'acceptedNote' | 'links'>

/** One line of the close card: a requirement of the policy, whether the ticket meets it, and its state in words. */
export interface CloseCardItem {
  requirement: CloseRequirement
  words: string
  met: boolean
  /** "Accepted by Nate for Alice", "accepted for Alice; the owner is now Bob", "No delivery link yet", "Verified: build#2 passed 2 checks". */
  state: string
}

/** The close card's words (DispatchClosePolicy.vue): what closing takes, each requirement's state, the acceptance's own, and the Close. */
export interface CloseCard {
  /** "To close: the owner's acceptance · a delivery link", or that nothing is required. */
  summary: string
  items: CloseCardItem[]
  /** The acceptance on record in words, whether the policy requires it or not: it is a fact of its own. */
  acceptance: { text: string; tone: Tone; recorded: boolean; met: boolean }
  /** Why Accept cannot be made now ('' when it can): a ticket with no owner has no one to accept it for. */
  acceptBlocked: string
  /** Whether the ticket is closed (done or cancelled): the card offers no Close then. */
  closed: boolean
  /** Whether the policy is met, as read: the Close is still sent and the store decides, its refusal said in words. */
  ready: boolean
}

/** The live delivery links of a ticket. */
export function deliveryLinks(links: readonly TicketLink[]): TicketLink[] {
  return links.filter((l) => l.kind === 'delivery' && !l.deletedAt)
}

/** A ticket's close card, from its read: `close` as the server computed it, never re-derived here, the words around it. */
export function closeCard(t: ClosingTicket): CloseCard {
  const policy = closePolicyWords(t.close)
  const recorded = !!t.acceptedAt
  const met = !!t.close.met.acceptance
  const by = t.acceptedBy || 'admin'
  let acceptance: CloseCard['acceptance']
  if (recorded && met) acceptance = { text: `Accepted by ${by} for ${t.acceptedFor || t.owner}`, tone: 'success', recorded, met }
  else if (recorded) acceptance = { text: t.close.why || `Accepted by ${by} for ${t.acceptedFor}, no longer met`, tone: 'warning', recorded, met }
  else if (t.owner) acceptance = { text: `Not accepted yet: ${t.owner} is the owner`, tone: 'muted', recorded, met }
  else acceptance = { text: 'Not accepted yet: the ticket has no owner to accept it', tone: 'muted', recorded, met }
  const deliveries = deliveryLinks(t.links ?? [])
  const delivered = deliveries.length
  const items = policy.items.map((i): CloseCardItem => {
    if (i.requirement === 'acceptance') return { ...i, state: acceptance.text }
    if (i.requirement === 'verified') return { ...i, state: verifiedState(t.close, deliveries) }
    if (i.requirement === 'merged') return { ...i, state: t.close.met.merged ? 'Merged: a delivery pull request GitHub says is merged' : t.close.mergedWhy || 'No delivery pull request GitHub says is merged yet' }
    return { ...i, state: delivered ? `Delivered: ${delivered === 1 ? 'one link' : `${delivered} links`}` : 'No delivery link yet' }
  })
  return {
    summary: policy.summary,
    items,
    acceptance,
    acceptBlocked: t.owner ? '' : 'It needs an owner to accept it for.',
    closed: t.status === 'done' || t.status === 'cancelled',
    ready: !t.close.missing.length,
  }
}

/**
 * A link's URL in short, for its row: a GitHub pull request or issue as `owner/repo#12`, a release as `owner/repo v1.2`, else its host
 * and path. The whole URL is the row's link and its title.
 */
export function linkLabel(url: string): string {
  let u: URL
  try {
    u = new URL(url)
  } catch {
    return url
  }
  const parts = u.pathname.split('/').filter(Boolean)
  if (u.hostname === 'github.com' && parts.length >= 4) {
    const [owner, repo, kind, ...rest] = parts
    if ((kind === 'pull' || kind === 'issues') && /^\d+$/.test(rest[0] ?? '')) return `${owner}/${repo}#${rest[0]}`
    if (kind === 'releases' && rest[0] === 'tag' && rest[1]) return `${owner}/${repo} ${decodedSegment(rest[1])}`
  }
  const path = u.pathname === '/' ? '' : u.pathname.replace(/\/$/, '')
  return `${u.host}${path}`
}

/**
 * A path segment decoded for reading, or as the URL has it when its escapes are not UTF-8 (`%E0%A4`, `%FF`): the store accepts such a
 * URL, and a label that threw would take the ticket's Links section, and the row's Remove, with it.
 */
function decodedSegment(segment: string): string {
  try {
    return decodeURIComponent(segment)
  } catch {
    return segment
  }
}

// ---------------------------------------------------------------------------
// The list's sorts

export interface SortWord {
  value: DispatchSort
  label: string
  /** The sort's own direction: the newest, the most urgent first; the rest in their order. */
  desc: boolean
}

/** A list's sorts, as the store sorts (dispatch.Sorts), each with the direction it is read in unless turned. */
export const LIST_SORTS: readonly SortWord[] = [
  { value: 'updated', label: 'Updated', desc: true },
  { value: 'created', label: 'Created', desc: true },
  { value: 'priority', label: 'Priority', desc: true },
  { value: 'status', label: 'Status', desc: false },
  { value: 'title', label: 'Title', desc: false },
  { value: 'key', label: 'Key', desc: false },
  { value: 'milestone', label: 'Milestone', desc: false },
]

/**
 * A list's row from a 48rem container up (DispatchTicketList.vue): one grid template for every row, so that each column reads straight
 * down. The select track is `--ticket-select`, 0 or 1.25rem while any row is selected, so that every row moves together; then the status,
 * the key, the title (cut, its blocked badge and at most two labels), the milestone, the priority, the owner, the assignees and the age.
 */
export const TICKET_ROW_TRACKS = 'var(--ticket-select) 1rem 4.5rem minmax(0,1fr) 8rem 1.25rem 7rem 4.5rem 3rem'

/** Whether `sort` is a list's sort. */
export function isSort(sort: string): sort is DispatchSort {
  return LIST_SORTS.some((s) => s.value === sort)
}

/** The direction a sort is read in unless turned: true for the newest or most urgent first. */
export function sortDesc(sort: string): boolean {
  return LIST_SORTS.find((s) => s.value === sort)?.desc ?? false
}

// ---------------------------------------------------------------------------
// The board's and the roadmap's columns

export interface BoardColumn<T> {
  status: TicketStatus
  word: Word
  tickets: T[]
}

/** A board's columns: one per status in its order, each with its tickets in the list's order; a status the vocabulary lacks has none. */
export function boardColumns<T extends { status: string }>(tickets: readonly T[]): BoardColumn<T>[] {
  return TICKET_STATUSES.map((status) => ({ status, word: statusWord(status), tickets: tickets.filter((t) => t.status === status) }))
}

export interface RoadmapColumn<T> {
  horizon: Horizon
  word: HorizonWord
  tickets: T[]
  /** Not planned: drawn folded, its count alone, until opened. */
  folded: boolean
}

/** A roadmap's columns: Now, Next and Later, then a folded Not planned, each with its tickets in the list's order. */
export function roadmapColumns<T extends { horizon: string }>(tickets: readonly T[]): RoadmapColumn<T>[] {
  return HORIZONS.map((word) => ({ horizon: word.value, word, tickets: tickets.filter((t) => (t.horizon ?? '') === word.value), folded: word.value === '' }))
}

// ---------------------------------------------------------------------------
// The list's keyboard model (Owner decisions, 10): a roving focus by key over the rows in their order, as the palette's rows, and the
// selection `x` toggles. Pure: the list holds the focus and the selection, and these say where they go.

/** The key of the row `delta` steps from `focus`, wrapping at the ends; from no row (or one gone), the first down or the last up; null when there are none. */
export function listFocusStep(keys: readonly string[], focus: string | null, delta: 1 | -1): string | null {
  if (!keys.length) return null
  const i = focus === null ? -1 : keys.indexOf(focus)
  if (i < 0) return delta === 1 ? keys[0]! : keys[keys.length - 1]!
  return keys[(i + delta + keys.length) % keys.length]!
}

/** The selection with `key` toggled: added when it was not there, taken out when it was; unchanged for no row. */
export function listToggle(selected: ReadonlySet<string>, key: string | null): Set<string> {
  const out = new Set(selected)
  if (key === null) return out
  if (out.has(key)) out.delete(key)
  else out.add(key)
  return out
}

/**
 * Where the focus goes when the rows change (a re-read, a filter): it stays on its row while the row is there; a row gone hands it on to
 * the first row after it that is still there, else the last one before it, else nowhere.
 */
export function listRefocus(before: readonly string[], after: readonly string[], focus: string | null): string | null {
  if (focus === null) return null
  if (after.includes(focus)) return focus
  const there = new Set(after)
  const i = before.indexOf(focus)
  if (i < 0) return null
  for (let j = i + 1; j < before.length; j++) if (there.has(before[j]!)) return before[j]!
  for (let j = i - 1; j >= 0; j--) if (there.has(before[j]!)) return before[j]!
  return null
}

/** The selection kept to the rows still there. */
export function listKeepSelected(selected: ReadonlySet<string>, after: readonly string[]): Set<string> {
  const there = new Set(after)
  return new Set([...selected].filter((k) => there.has(k)))
}

// ---------------------------------------------------------------------------
// A ticket's history in words, as the store recorded it, field by field (GET …/history).

/** What a change names by id, in words: its project's labels and milestones, the catalog's agents, tickets by their keys. */
export interface ChangeNames {
  labels?: ReadonlyMap<string, string>
  milestones?: ReadonlyMap<string, string>
  agents?: ReadonlyMap<string, string>
  tickets?: ReadonlyMap<string, string>
  /** A ticket's plan revisions' numbers by id (DS2): a revision's rows say `plan revision 3`. */
  plans?: ReadonlyMap<string, number>
}

/** An assignee's actor in words: the person's name, or the agent's name from the catalog (its id when the catalog lacks it). */
function actorWords(actor: string, names: ChangeNames): string {
  const a = assigneeOf(actor)
  return a.kind === 'agent' ? (names.agents?.get(a.name) ?? a.name) : a.name
}

/** What a set's member names in a change row's value: an id inside its JSON (a relation, a link, an attachment). */
function memberJSON(value: string): Record<string, unknown> {
  try {
    const v = JSON.parse(value) as unknown
    return v !== null && typeof v === 'object' ? (v as Record<string, unknown>) : {}
  } catch {
    return {}
  }
}

/** A text field's change: written, edited or cleared. */
function textChange(what: string, c: DispatchChange): string {
  if (!c.value) return `cleared ${what}`
  return c.prior ? `edited ${what}` : `wrote ${what}`
}

/** One change of a ticket's own fields or sets, in words: "set the priority to High", "assigned Alice". */
function ticketChange(c: DispatchChange, names: ChangeNames): string {
  if (c.op === 'create') return 'made the ticket'
  // A linked GitHub item's rows (IN1a): a field set from a read of it, and a field taken over from it, each by its own kind.
  if (c.op === 'observe' || c.op === 'adopt') {
    const what = c.field === 'title' ? 'the title' : c.field === 'description' ? 'the description' : (c.field ?? 'a field')
    if (c.op === 'adopt') return `${what}, taken over from ${systemWord(c.prior)}`
    return c.field === 'title' ? `${what}, from GitHub: "${c.value}"` : `${what}, from GitHub`
  }
  if (c.op === 'add' || c.op === 'remove') {
    const adds = c.op === 'add'
    switch (c.field) {
      case 'assignees':
        return `${adds ? 'assigned' : 'unassigned'} ${actorWords(c.value, names)}`
      case 'labels':
        return `${adds ? 'added' : 'removed'} the label ${names.labels?.get(c.value) ?? 'a label since deleted'}`
      case 'relations': {
        const kind = memberJSON(c.value).kind
        return `${adds ? 'added' : 'removed'} ${kind === 'blocks' ? 'a blocking relation' : 'a relation'}`
      }
      case 'links': {
        const { kind, candidate } = memberJSON(c.value)
        const naming = adds && kind === 'delivery' && typeof candidate === 'string' && candidate ? ` naming ${candidateName(candidate)}` : ''
        return `${adds ? 'added' : 'removed'} ${typeof kind === 'string' ? `a ${kind} link` : 'a link'}${naming}`
      }
      case 'attachments': {
        const name = memberJSON(c.value).name
        return adds ? `attached ${typeof name === 'string' ? name : 'a file'}` : 'removed an attachment'
      }
    }
    return `${adds ? 'added to' : 'removed from'} ${c.field ?? 'a set'}`
  }
  const v = c.value
  switch (c.field) {
    case 'title':
      return `set the title to "${v}"`
    case 'description':
      return textChange('the description', c)
    case 'acceptance':
      return textChange('the acceptance criteria', c)
    case 'status':
      return c.prior ? `moved it from ${statusWord(c.prior).label} to ${statusWord(v).label}` : `set the status to ${statusWord(v).label}`
    case 'priority':
      return `set the priority to ${priorityWord(Number(v)).label}`
    case 'horizon':
      return `set the horizon to ${horizonWord(v).label}`
    case 'owner':
      return v ? `made ${v} the owner` : 'cleared the owner'
    case 'parent_id':
      return v ? `set the parent to ${names.tickets?.get(v) ?? 'a ticket'}` : 'cleared the parent'
    case 'milestone_id':
      return v ? `set the milestone to ${names.milestones?.get(v) ?? 'a milestone since deleted'}` : 'cleared the milestone'
    case 'closed_at':
      // It follows the status, whose row says so.
      return ''
    case 'deleted_at':
      return v ? 'deleted it' : 'restored it'
    case 'accepted_for':
      return v ? `accepted it for ${v}` : ''
    case 'accepted_at':
      // Set by every acceptance. One for an owner it was not made for says so in accepted_for's row, beside which historyEntries leaves
      // this one out; one made again for the same owner has no such row (the store records only the fields that change), and this
      // one says it.
      if (!v) return 'took the acceptance back'
      return c.prior ? 'accepted it again' : 'accepted it'
    case 'accepted_by':
    case 'accepted_criteria':
      // The acceptance's own record: accepted_for's row and accepted_at's say it.
      return ''
    case 'accepted_note':
      return v ? `noted "${v}"` : ''
  }
  return v ? `set ${c.field ?? 'a field'} to "${v}"` : `cleared ${c.field ?? 'a field'}`
}

/**
 * One change of a ticket's history in words, its own or one of its comments'; a repair a merge made says so. '' for a row that says
 * nothing its operation's other rows do not (a comment's body as it is added, the time an edit or a close was made).
 */
export function changeWords(c: DispatchChange, names: ChangeNames = {}): string {
  const words = c.entity === 'comment' ? commentChange(c) : c.entity === 'plan' ? planChange(c, names) : c.entity === 'launch' ? launchChange(c, names) : ticketChange(c, names)
  if (!words) return ''
  return c.op === 'reconcile' ? `${words} (a merge's repair)` : c.op === 'migrate' ? `${words} (an upgrade's)` : words
}

/** A linked item's system in words: GitHub for `github`. */
function systemWord(system: string | undefined): string {
  return !system || system === 'github' ? 'GitHub' : system
}

/** One change of a comment in words: its add (the create row; the body's row beside it says nothing more), its edit, its delete. */
function commentChange(c: DispatchChange): string {
  if (c.op === 'create') return 'commented'
  if (c.field === 'deleted_at') return c.value ? 'deleted a comment' : 'restored a comment'
  if (c.field === 'body') return c.prior ? 'edited a comment' : ''
  return ''
}

/** A plan revision by its id in words: `plan revision 3`, or `a plan revision` for one the page has not read. */
function revisionWords(id: string, names: ChangeNames): string {
  const n = names.plans?.get(id)
  return n ? `plan revision ${n}` : 'a plan revision'
}

/**
 * One change of a ticket's plan revision (DS2) in words: its proposal, its approval (one entry with the revision it superseded), its
 * withdrawal. An approval is said by its state's row, which every approval writes: one made again of a revision approved already carries
 * the state it had (approved), and is said so. A log written before every approval wrote its state has no such row for an approval made
 * again, and its time's row says it, which historyEntries leaves out beside a state's row of the same operation. The
 * approval's other fields (who, at which revision of the ticket, its intent's digest) are its own record; its note is said when it has one.
 */
function planChange(c: DispatchChange, names: ChangeNames): string {
  const rev = revisionWords(c.entityId, names)
  if (c.op === 'create') return `proposed ${rev}`
  switch (c.field) {
    case 'state':
      if (c.value === 'approved') return c.prior === 'approved' ? `approved ${rev} again` : `approved ${rev}`
      if (c.value === 'superseded') return `superseded ${rev}`
      if (c.value === 'withdrawn') return `withdrew ${rev}`
      return ''
    case 'approved_at':
      if (!c.value) return ''
      return c.prior ? `approved ${rev} again` : `approved ${rev}`
    case 'approved_note':
      return c.value ? `noted "${c.value}"` : ''
  }
  return ''
}

/** One change of a ticket's launch (DS2) in words: the launch, naming its run and its revision, and how its run's start came out. */
function launchChange(c: DispatchChange, names: ChangeNames): string {
  if (c.op === 'create') {
    let v: { runId?: unknown; planId?: unknown } = {}
    try {
      v = JSON.parse(c.value) as typeof v
    } catch {
      v = {}
    }
    const run = typeof v.runId === 'string' && v.runId ? ` ${v.runId}` : ''
    return `launched the run${run} from ${typeof v.planId === 'string' ? revisionWords(v.planId, names) : 'a plan revision'}`
  }
  switch (c.field) {
    case 'state':
      return c.value === 'started' ? 'its run started' : ''
    case 'why':
      return c.value ? `the launch failed: ${c.value}` : ''
  }
  return ''
}

/** One operation of a ticket's history: who made it, when, and its changes in words, in the order it made them. */
export interface HistoryEntry {
  /** Its operation's identity: (actor, opId). */
  key: string
  /** The display name it recorded, else its actor. */
  who: string
  at: string
  lines: string[]
  /** Its last change's seq. */
  seq: number
}

/**
 * A ticket's history as entries, one per operation: an operation's changes are consecutive in the log, so a run of rows of one (actor,
 * opId) is one entry, oldest first. An acceptance is said once: by accepted_for's row when its operation has one, else by its time's (an
 * acceptance made again for the same owner, whose operation records its time and whatever else changed, and no accepted_for). A plan
 * revision's approval the same way: by its state's row when its operation has one, else by its time's (an approval made again, as a
 * log before every approval wrote its state holds it).
 */
export function historyEntries(changes: readonly DispatchChange[], names: ChangeNames = {}): HistoryEntry[] {
  const ops: DispatchChange[][] = []
  for (const c of changes) {
    const last = ops.at(-1)
    if (last && last[0]!.actor === c.actor && last[0]!.opId === c.opId) last.push(c)
    else ops.push([c])
  }
  const out: HistoryEntry[] = []
  for (const rows of ops) {
    const first = rows[0]!
    const forOwner = rows.some((c) => accepting(c, 'accepted_for'))
    const approvedBy = new Set(rows.filter((c) => c.entity === 'plan' && c.field === 'state' && c.value === 'approved').map((c) => c.entityId))
    const lines = rows
      .filter((c) => !(forOwner && accepting(c, 'accepted_at')))
      .filter((c) => !(c.entity === 'plan' && c.field === 'approved_at' && approvedBy.has(c.entityId)))
      .map((c) => changeWords(c, names))
      .filter((words) => words)
    if (lines.length) out.push({ key: `${first.actor}\n${first.opId}`, who: first.by || first.actor, at: first.at, lines, seq: rows.at(-1)!.seq })
  }
  return out
}

/** Whether `c` is a ticket's row of an acceptance's `field` as one is made, not as one is taken back: set to a value. */
function accepting(c: DispatchChange, field: 'accepted_for' | 'accepted_at'): boolean {
  return c.entity === 'ticket' && c.field === field && !!c.value
}

// ---------------------------------------------------------------------------
// The board's and the roadmap's moves (PR-9): a card moved by drag and drop, or by ← → on a focused card, one column at a time; a move
// never wraps, so → on the last column, or ← on the first, is no move.

/** The status of the board's column `delta` columns from `status`'s; null past either end, and for a status the board has no column of. */
export function boardStep(status: string, delta: 1 | -1): TicketStatus | null {
  const i = TICKET_STATUSES.indexOf(status as TicketStatus)
  if (i < 0) return null
  return TICKET_STATUSES[i + delta] ?? null
}

/** The horizon of the roadmap's column `delta` columns from `horizon`'s (Now, Next, Later, Not planned); null past either end. */
export function roadmapStep(horizon: string, delta: 1 | -1): Horizon | null {
  const i = HORIZONS.findIndex((h) => h.value === horizon)
  if (i < 0) return null
  return HORIZONS[i + delta]?.value ?? null
}

/** A move on its way: the column a card was dropped in, shown until the store has answered. */
export interface CardMove {
  status?: TicketStatus
  horizon?: Horizon
}

/**
 * The rows as a board or a roadmap shows them while moves are on their way: each card moved in the column it was dropped in, every other
 * row as the store last answered. A move refused takes its entry away, and its card is back in the column the store holds: it snaps back.
 */
export function withMoves<T extends { key: string; status: TicketStatus; horizon: Horizon }>(rows: readonly T[], moves: ReadonlyMap<string, CardMove>): T[] {
  if (!moves.size) return [...rows]
  return rows.map((r) => {
    const m = moves.get(r.key)
    return m ? { ...r, ...m } : r
  })
}

/** The edit a card's move makes: its status set (a board), or its horizon (a roadmap); null when the ticket is in that column already. */
export function moveEdit(t: Pick<TicketSummary, 'status' | 'horizon'>, to: CardMove): TicketEdit | null {
  if (to.status !== undefined) return to.status === t.status ? null : { set: { status: to.status } }
  if (to.horizon !== undefined) return to.horizon === (t.horizon ?? '') ? null : { set: { horizon: to.horizon } }
  return null
}

/** A ticket's summary, as a list holds it, from the ticket in full an operation answers with. */
export function ticketSummaryOf(t: DispatchTicket): TicketSummary {
  const s: TicketSummary = {
    id: t.id,
    projectId: t.projectId,
    number: t.number,
    key: t.key,
    title: t.title,
    status: t.status,
    priority: t.priority,
    horizon: t.horizon,
    owner: t.owner,
    assignees: [...t.assignees],
    labels: [...t.labels],
    milestoneId: t.milestoneId,
    parentId: t.parentId,
    blocked: t.blocked,
    createdAt: t.createdAt,
    updatedAt: t.updatedAt,
    rev: t.rev,
  }
  if (t.closedAt) s.closedAt = t.closedAt
  if (t.deletedAt) s.deletedAt = t.deletedAt
  return s
}

/**
 * The rows with the one of `t`'s key replaced by `t`, an operation's answer, when `t` is at that row's revision or later (the store's
 * `rev` orders a ticket's states; an older answer never replaces a newer row) and is the same ticket, by its id (a key is no ticket's for
 * good: a rekey gives it to another project's); the rows unchanged otherwise, and when none has the key.
 */
export function patchRows(rows: readonly TicketSummary[], t: TicketSummary): TicketSummary[] {
  return rows.map((r) => (r.key === t.key && r.id === t.id && t.rev >= r.rev ? t : r))
}

/**
 * Keeps an edit's answer `t` in `known` (by key, the latest answer the page has of each ticket) when it is at the revision kept or later,
 * or another ticket than the one kept under its key (a key is no ticket's for good): a revision orders one ticket's states alone.
 */
export function keepAnswer(known: Map<string, TicketSummary>, t: TicketSummary): void {
  const k = known.get(t.key)
  if (!k || k.id !== t.id || t.rev >= k.rev) known.set(t.key, t)
}

/**
 * A list's rows as read, each replaced by the ticket `known` holds for its key when that one is the same ticket, by its id, at a later
 * revision: an edit's answer this page applied, newer than a row of a read sent before it and served after. Rows `known` has nothing
 * newer for, or holds another ticket for under the same key (the key given to another project since), are as read.
 */
export function newestRows(rows: readonly TicketSummary[], known: ReadonlyMap<string, TicketSummary>): TicketSummary[] {
  return rows.map((r) => {
    const k = known.get(r.key)
    return k && k.id === r.id && k.rev > r.rev ? k : r
  })
}

// ---------------------------------------------------------------------------
// The pickers of the list's letters (Owner decisions, 10): S P A L M O pick a ticket's status, priority, assignees, labels, milestone
// and owner, for the focused ticket or for the tickets selected with X, one operation per ticket.

/** What a picker sets. */
export type PickField = 'status' | 'priority' | 'assignees' | 'labels' | 'milestone' | 'owner'

/** The letter of each picker, as the list takes it. */
export const PICK_KEYS: Readonly<Record<string, PickField>> = { s: 'status', p: 'priority', a: 'assignees', l: 'labels', m: 'milestone', o: 'owner' }

/** A picker's field in words: its title ("Status") and what a row of the palette says it sets ("Set status of"). */
export const PICK_WORDS: Readonly<Record<PickField, { title: string; set: string; icon: string }>> = {
  status: { title: 'Status', set: 'Set status of', icon: 'i-lucide-circle-dot' },
  priority: { title: 'Priority', set: 'Set priority of', icon: 'i-lucide-signal-high' },
  assignees: { title: 'Assignees', set: 'Assign', icon: 'i-lucide-users' },
  labels: { title: 'Labels', set: 'Label', icon: 'i-lucide-tag' },
  milestone: { title: 'Milestone', set: 'Set the milestone of', icon: 'i-lucide-milestone' },
  owner: { title: 'Owner', set: 'Set the owner of', icon: 'i-lucide-user' },
}

/** What of a ticket a picker reads. */
export type Pickable = Pick<TicketSummary, 'key' | 'status' | 'priority' | 'assignees' | 'labels' | 'milestoneId' | 'owner'>

/** A ticket's value of a scalar field, as a picker's choices carry it: a status, a priority's number, a milestone's id, an owner's name. */
function scalarOf(field: 'status' | 'priority' | 'milestone' | 'owner', t: Pickable): string | number {
  switch (field) {
    case 'status':
      return t.status
    case 'priority':
      return t.priority
    case 'milestone':
      return t.milestoneId ?? ''
    case 'owner':
      return t.owner ?? ''
  }
}

/** A ticket's members of a set field: its assignees' actors, its labels' ids. */
function membersOf(field: 'assignees' | 'labels', t: Pickable): readonly string[] {
  return field === 'assignees' ? t.assignees : t.labels
}

/**
 * The choices a picker marks as held over `tickets`: a scalar's value when every ticket holds the same one (none when they differ), a
 * set's members every ticket holds.
 */
export function pickHeld(field: PickField, tickets: readonly Pickable[]): Array<string | number> {
  if (!tickets.length) return []
  if (field === 'assignees' || field === 'labels') {
    const [first, ...rest] = tickets
    return membersOf(field, first!).filter((m) => rest.every((t) => membersOf(field, t).includes(m)))
  }
  const v = scalarOf(field, tickets[0]!)
  return tickets.every((t) => scalarOf(field, t) === v) ? [v] : []
}

/**
 * Whether picking `member` of a set (an assignee, a label) over `tickets` adds it: some ticket lacks it. When every one holds it already,
 * the pick takes it away from every one, so picking a member twice puts things back.
 */
export function pickAdds(field: 'assignees' | 'labels', tickets: readonly Pickable[], member: string): boolean {
  return tickets.some((t) => !membersOf(field, t).includes(member))
}

/**
 * One ticket's edit for a pick: the scalar set to `value` ('' clears a milestone or an owner), or the set's `value` added (`adds`) or
 * taken away; null when the ticket holds it already, since the store refuses an edit that changes nothing.
 */
export function pickEdit(field: PickField, t: Pickable, value: string | number, adds = true): TicketEdit | null {
  if (field === 'assignees' || field === 'labels') {
    const member = String(value)
    const has = membersOf(field, t).includes(member)
    if (adds === has) return null
    return adds ? { add: { [field]: [member] } } : { remove: { [field]: [member] } }
  }
  if (scalarOf(field, t) === value) return null
  switch (field) {
    case 'status':
      return { set: { status: value as TicketStatus } }
    case 'priority':
      return { set: { priority: Number(value) } }
    case 'milestone':
      return { set: { milestone: String(value) } }
    case 'owner':
      return { set: { owner: String(value) } }
  }
}

/** The tickets a pick acts on, in words: the key of one, "3 tickets" of several. */
export function targetWords(keys: readonly string[]): string {
  return keys.length === 1 ? keys[0]! : `${keys.length} tickets`
}

// ---------------------------------------------------------------------------
// The roadmap's milestones (PR-9), beside its columns: each with how many of the tickets shown are in it and how many of those are done.

export interface MilestoneProgress<M> {
  milestone: M
  /** The tickets shown in it, the cancelled left out: what is planned for it. */
  total: number
  /** Of those, the ones done. */
  done: number
}

/**
 * The project's milestones with their progress over the tickets given, the open ones first by their target (the soonest first, one with
 * no target after those with one), then the closed ones; a cancelled ticket counts in neither number, since it will never be done.
 */
export function milestoneProgress<M extends { id: string; target: string; state: string; name: string }>(milestones: readonly M[], tickets: readonly { milestoneId: string; status: string }[]): MilestoneProgress<M>[] {
  const order = (m: M) => (m.state === 'closed' ? 2 : m.target ? 0 : 1)
  return [...milestones]
    .sort((a, b) => order(a) - order(b) || a.target.localeCompare(b.target) || a.name.localeCompare(b.name))
    .map((milestone) => {
      const mine = tickets.filter((t) => t.milestoneId === milestone.id && t.status !== 'cancelled')
      return { milestone, total: mine.length, done: mine.filter((t) => t.status === 'done').length }
    })
}

// ---------------------------------------------------------------------------
// A ticket's discussion (PR-10): its comments as the page shows them, numbered as the store derives them.

/** The most comments a page of them holds: the ticket's read carries its last 50, and the comments route 50 at a time. */
export const COMMENT_PAGE = 50

/**
 * A ticket's comments as its page shows them, in their order (their number `n`, which the store derives from their place, tombstones
 * keeping theirs): the ticket's read's last page, the earlier pages read since, and the comments an operation of this page answered with,
 * each comment by its id at the latest revision any of them holds, so a read served before a comment's edit committed never shows the
 * older body once the edit's answer is in, nor leaves out a comment just made. Those of another ticket are left out. A comment the read
 * lacks (one of an earlier page) keeps the number it was read with. `earlierOutdated` says the earlier pages were read before the stream
 * started again (a store restored from a backup, whose `rev`s may be below those read): the read's comment is shown over theirs then,
 * whatever its `rev`, until they are read again. `held` is the comment being edited as it was last shown: kept in its place when no
 * other source holds it (the read's window moved past it and no earlier page has it yet), so its editor and its draft stay; any other
 * source's copy is shown over it.
 */
export function shownComments(
  ticketId: string,
  read: readonly TicketComment[],
  earlier: readonly TicketComment[],
  known: ReadonlyMap<string, TicketComment> = new Map(),
  o: { earlierOutdated?: boolean; held?: TicketComment } = {},
): TicketComment[] {
  const byId = new Map<string, TicketComment>()
  const keep = (c: TicketComment, over = false) => {
    const had = byId.get(c.id)
    if (!had || over || c.rev > had.rev) byId.set(c.id, c)
  }
  for (const c of earlier) keep(c)
  for (const c of read) keep(c, o.earlierOutdated)
  for (const c of known.values()) if (c.ticketId === ticketId) keep(c)
  if (o.held && o.held.ticketId === ticketId && !byId.has(o.held.id)) byId.set(o.held.id, o.held)
  return [...byId.values()].sort((a, b) => a.n - b.n || a.createdAt.localeCompare(b.createdAt) || a.id.localeCompare(b.id))
}

/**
 * The page of comments before those shown, whose first is numbered `first`: those numbered after `after`, at most `limit`, so the page
 * ends at the comment before it; null when the first shown is the ticket's first (or none is shown).
 */
export function earlierComments(first: number | undefined): { after: number; limit: number } | null {
  if (!first || first <= 1) return null
  const after = Math.max(0, first - 1 - COMMENT_PAGE)
  return { after, limit: first - 1 - after }
}

/** Comments not shown between two that are, whose numbers are those after `after`, `limit` of them, before the comment `before`. */
export interface CommentGap {
  before: string
  after: number
  limit: number
}

/**
 * The comments missing among those shown (shownComments), each run of them before the comment that follows it: a comment an operation of
 * this page answered with can sit below the read's window (the 50 it carries moved on since), and earlier pages read before the window
 * moved end below its first, until they are read again. Only below the read's first comment (`readFirst`), where the earlier pages
 * reach; a gap above it is the read's own to fill, on the event of what made it. None when the read carries no comment.
 */
export function commentGaps(shown: readonly TicketComment[], readFirst: number | undefined): CommentGap[] {
  if (!readFirst) return []
  const out: CommentGap[] = []
  for (let i = 1; i < shown.length; i++) {
    const prev = shown[i - 1]!
    const next = shown[i]!
    if (next.n > readFirst) break
    if (next.n > prev.n + 1) out.push({ before: next.id, after: prev.n, limit: next.n - prev.n - 1 })
  }
  return out
}

/**
 * Where a re-read of a ticket's earlier comments starts (DispatchComments), the read's first comment being `readFirst` and the earlier
 * pages' `earlierFirst`: the first comment shown below the read's window, an earlier page's or one an operation of this page answered
 * with that the window has moved past since (a comment posted here, then 50 more), so an edit or a delete of it made elsewhere is read
 * and shown; else the earlier pages' first; 0 when nothing is shown below the read, and nothing is read again.
 */
export function commentsRereadFrom(shown: readonly TicketComment[], readFirst: number | undefined, earlierFirst?: number): number {
  const first = shown[0]?.n
  if (first && readFirst && first < readFirst) return Math.min(first, earlierFirst ?? first)
  return earlierFirst ?? 0
}

/** A link's comment as the ticket page shows it at the head: the one numbered `n` of the ticket `key`, none when it has no such comment. */
export interface LinkedComment {
  key: string
  n: number
  comment: TicketComment | null
  /** The first read's failure, shown while no copy of the comment is: a read again that fails keeps the copy shown instead. */
  error: string
}

/**
 * Reads a link's comment (`?comment=<n>`, Program item HS1, PR-6) by `read` (the comment route's page after n-1, limit 1) and hands it
 * to `set`, asked again as a re-read is (retried: after `firstMs`, doubled up to `maxMs`) until one answers or `stop` says a later read
 * took its place or the page went. A read that fails keeps the copy already shown (`shown`) and is asked again, so a comment deleted or
 * edited elsewhere is not left as it was for want of another event; with no copy shown its failure is said. Answers whether one answered.
 */
export function readLinkedComment(o: {
  key: string
  n: number
  read: () => Promise<readonly TicketComment[]>
  shown: () => LinkedComment | null
  set: (c: LinkedComment) => void
  stop: () => boolean
  wait: (ms: number) => Promise<void>
  firstMs: number
  maxMs: number
}): Promise<boolean> {
  return retried({
    read: async () => {
      try {
        const page = await o.read()
        if (!o.stop()) o.set({ key: o.key, n: o.n, comment: page.find((c) => c.n === o.n) ?? null, error: '' })
      } catch (e) {
        if (!o.stop() && !o.shown()?.comment) o.set({ key: o.key, n: o.n, comment: null, error: (e as Error).message || 'The comment could not be read.' })
        throw e
      }
    },
    stop: o.stop,
    wait: o.wait,
    firstMs: o.firstMs,
    maxMs: o.maxMs,
  })
}

/** Who wrote a comment, in words: the display name it recorded, else its actor (an agent's by its member's name). */
export function commentAuthor(c: Pick<TicketComment, 'author' | 'by'>): string {
  if (c.by) return c.by
  return c.author.startsWith('agent:') ? c.author.slice(6) : c.author || 'admin'
}

/** A comment a plan revision hands over, as its Plan says it: its number and who wrote it (commentAuthor), or that it is not read. */
export function handedCommentWords(comments: readonly Pick<TicketComment, 'id' | 'n' | 'author' | 'by' | 'deletedAt'>[] | undefined, id: string): string {
  const c = comments?.find((x) => x.id === id)
  if (!c) return 'a comment not among the latest read'
  return `#${c.n} by ${commentAuthor(c)}${c.deletedAt ? ' (deleted since)' : ''}`
}

// ---------------------------------------------------------------------------
// A ticket's relations (PR-10): what it blocks, what blocks it ("depends on" is a blocks read from the other end), what it relates to.

export interface RelationRow {
  relation: TicketRelation
  /** The ticket at the other end. */
  other: RelatedTicket
  /** Whether it counts: a relation whose other end is deleted is kept, inactive, and comes back with that ticket's undelete. */
  active: boolean
}

export interface RelationGroups {
  /** The tickets this one blocks. */
  blocks: RelationRow[]
  /** The tickets that block this one: it depends on them. */
  blockedBy: RelationRow[]
  /** The tickets it relates to, either way. */
  relates: RelationRow[]
  /** Of those blocking it, the ones that hold it: live, neither done nor cancelled. */
  blocking: RelationRow[]
}

/** Whether a ticket's status is a close: done or cancelled. */
export function closedStatus(status: string): boolean {
  return status === 'done' || status === 'cancelled'
}

/** A ticket's live relations by what they are from its side, each with its other end, the active ones first, then by the other's key. */
export function relationGroups(ticketId: string, relations: readonly TicketRelation[]): RelationGroups {
  const out: RelationGroups = { blocks: [], blockedBy: [], relates: [], blocking: [] }
  for (const relation of relations) {
    if (relation.deletedAt) continue
    const row: RelationRow = { relation, other: relation.other, active: !relation.other.deletedAt }
    if (relation.kind === 'relates') out.relates.push(row)
    else if (relation.fromId === ticketId) out.blocks.push(row)
    else if (relation.toId === ticketId) out.blockedBy.push(row)
  }
  const order = (a: RelationRow, b: RelationRow) => Number(b.active) - Number(a.active) || keyOrder(a.other.key, b.other.key)
  out.blocks.sort(order)
  out.blockedBy.sort(order)
  out.relates.sort(order)
  out.blocking = out.blockedBy.filter((r) => r.active && !closedStatus(r.other.status))
  return out
}

/** Two keys in their project's order: by number, then as text for keys of other projects. */
function keyOrder(a: string, b: string): number {
  const pa = parseTicketKey(a)
  const pb = parseTicketKey(b)
  if (pa && pb && pa.project === pb.project) return pa.number - pb.number
  return a.localeCompare(b)
}

/** What a relation is made as from the page's ticket: it blocks the other, it is blocked by it (made from the other's side), or relates. */
export type RelationChoice = 'blocks' | 'blocked_by' | 'relates'

export const RELATION_CHOICES: ReadonlyArray<{ value: RelationChoice; label: string; icon: string }> = [
  { value: 'blocks', label: 'Blocks', icon: 'i-lucide-octagon-x' },
  { value: 'blocked_by', label: 'Is blocked by', icon: 'i-lucide-octagon-pause' },
  { value: 'relates', label: 'Relates to', icon: 'i-lucide-link-2' },
]

/**
 * The tickets a relation of `choice` from the page's ticket cannot be made with, not to be offered: the ticket itself, and those it
 * holds that relation with already (the store refuses a second of the same kind between the same two, a `relates` either way). A
 * relation of another kind with the same ticket can be made, so it is offered: a ticket related to may also be blocked. A `blocks` that
 * would close a cycle is offered too, and refused in the store's words.
 */
export function relationExcluded(ticketId: string, relations: readonly TicketRelation[], choice: RelationChoice): string[] {
  const out = [ticketId]
  for (const r of relations) {
    if (r.deletedAt) continue
    const held =
      choice === 'relates' ? r.kind === 'relates' : r.kind === 'blocks' && (choice === 'blocks' ? r.fromId === ticketId : r.toId === ticketId)
    if (held) out.push(r.other.id)
  }
  return out
}

/**
 * The route a relation is added through, from the page's ticket (`self`) and the one picked (`other`): a ticket blocks or relates to
 * another from its own route, so "is blocked by" is the other's `blocks` of this one, made through the other's route.
 */
export function relationAdd(choice: RelationChoice, self: string, other: string): { on: string; kind: 'blocks' | 'relates'; to: string } {
  if (choice === 'blocked_by') return { on: other, kind: 'blocks', to: self }
  return { on: self, kind: choice, to: other }
}

// ---------------------------------------------------------------------------
// The ticket picker (PR-10): a search over a project's tickets by key and title, for a parent and a relation's other end.

/** What a picker offers of a ticket. */
export type PickTicket = Pick<TicketSummary, 'id' | 'key' | 'number' | 'title' | 'status'> & { deletedAt?: string }

/**
 * The tickets offered for what is typed, best first: the key typed whole (CND-12, cnd-12, or the number alone, 12), then the keys it
 * begins (CND-1 offers CND-1, CND-10…), then the titles it begins, then the titles holding every word of it, each by number; the tickets
 * `exclude` names (the page's own, those related already) and the deleted ones left out. With nothing typed, every ticket, by number,
 * the newest first.
 */
export function rankTickets<T extends PickTicket>(typed: string, tickets: readonly T[], exclude: ReadonlySet<string> = new Set()): T[] {
  const q = typed.trim()
  const pool = tickets.filter((t) => !exclude.has(t.id) && !t.deletedAt)
  const seen = new Set<string>()
  const unique = pool.filter((t) => (seen.has(t.id) ? false : (seen.add(t.id), true)))
  if (!q) return [...unique].sort((a, b) => b.number - a.number)
  const upper = q.toUpperCase()
  const lower = q.toLowerCase()
  const words = lower.split(/\s+/).filter(Boolean)
  const rank = (t: T): number => {
    const key = t.key.toUpperCase()
    const title = t.title.toLowerCase()
    if (key === upper || (/^[1-9][0-9]*$/.test(q) && t.number === Number(q))) return 0
    if (key.startsWith(upper)) return 1
    if (title.startsWith(lower)) return 2
    if (words.every((w) => title.includes(w))) return 3
    return -1
  }
  return unique
    .map((t) => ({ t, r: rank(t) }))
    .filter((x) => x.r >= 0)
    .sort((a, b) => a.r - b.r || a.t.number - b.t.number)
    .map((x) => x.t)
}

/** A page of a picker's search: the list route's (GET /api/dispatch/tickets), 50 tickets at a time. */
export const PICKER_PAGE = 50
/** The most pages a picker's search reads for what is typed: 500 tickets of the project searched, past which the key typed whole still is. */
export const PICKER_PAGES = 10

/**
 * The ticket of `project` whose key is typed whole (CND-12, cnd-12, or its number alone, 12): its key as the store writes it, for the
 * picker to read it by itself; null for anything else, another project's key among it.
 */
export function typedTicketKey(project: string, typed: string): string | null {
  const m = /^(?:([A-Za-z][A-Za-z0-9]{1,5})-)?([1-9][0-9]{0,17})$/.exec(typed.trim())
  if (!m || (m[1] !== undefined && m[1].toUpperCase() !== project.toUpperCase())) return null
  return `${project}-${m[2]}`
}

/** How pickerSearch reads: a page of the list for its query, and a ticket by its key (null, or a rejection, when there is none). */
export interface PickerReads<T extends PickTicket> {
  list: (query: string) => Promise<{ tickets?: T[] | null; next?: string }>
  ticket: (key: string) => Promise<T | null>
}

/**
 * The tickets a picker offers from for what is typed, before rankTickets ranks them: the project's tickets the list's search finds, its
 * pages read on until a page's worth of them rank (or PICKER_PAGES are read, or none is left), since the search matches descriptions
 * and comments too, which can fill a page with tickets the ranking leaves out; and the ticket whose key is typed whole, read by itself,
 * so it is offered whatever the search's pages hold. With nothing typed, the first page of the project's tickets.
 */
export async function pickerSearch<T extends PickTicket>(project: string, typed: string, reads: PickerReads<T>, exclude: ReadonlySet<string> = new Set()): Promise<T[]> {
  const q = typed.trim()
  const key = typedTicketKey(project, q)
  const exact = key ? reads.ticket(key).catch(() => null) : Promise.resolve(null)
  const found: T[] = []
  let cursor = ''
  for (let i = 0; i < PICKER_PAGES; i++) {
    const query = new URLSearchParams({ project, limit: String(PICKER_PAGE), ...(q ? { q } : { sort: 'updated' }), ...(cursor ? { cursor } : {}) }).toString()
    const page = await reads.list(query)
    found.push(...(page.tickets ?? []))
    cursor = page.next ?? ''
    if (!q || !cursor || rankTickets(q, found, exclude).length >= PICKER_PAGE) break
  }
  const t = await exact
  return t ? [t, ...found] : found
}

// ---------------------------------------------------------------------------
// A ticket's attachments (PR-10).

/** The types an attachment is shown inline as, once fetched: the images the server serves as their own type. An SVG is never one. */
const INLINE_IMAGES = new Set(['image/png', 'image/jpeg', 'image/gif', 'image/webp'])

/** Whether an attachment of `contentType` is shown as an image: one of the four the server serves inline, never an SVG, which can script. */
export function inlineImage(contentType: string): boolean {
  return INLINE_IMAGES.has(contentType.split(';', 1)[0]!.trim().toLowerCase())
}

/** How AttachmentImages makes and revokes an object URL: the browser's, or a test's. */
export interface ObjectUrls {
  create: (blob: Blob) => string
  revoke: (url: string) => void
}

/**
 * A ticket page's images of its attachments as object URLs (useDispatchAttachments): each content fetched once by its id, a fetch that
 * failed forgotten, to be asked again; an answer the server serves as no image the page shows (an SVG comes as
 * application/octet-stream) is none. `dispose`, as the page goes, revokes every URL made, and a fetch that answers after it makes none,
 * so no blob is kept past the page.
 */
export class AttachmentImages {
  private readonly images = new Map<string, Promise<string | null>>()
  private readonly made: string[] = []
  private disposed = false

  constructor(
    private readonly fetch: (id: string) => Promise<Blob>,
    private readonly urls: ObjectUrls = { create: (b) => URL.createObjectURL(b), revoke: (u) => URL.revokeObjectURL(u) },
  ) {}

  image(id: string): Promise<string | null> {
    if (this.disposed) return Promise.resolve(null)
    let p = this.images.get(id)
    if (!p) {
      p = this.fetch(id).then(
        (blob) => {
          if (this.disposed || !inlineImage(blob.type)) return null
          const url = this.urls.create(blob)
          this.made.push(url)
          return url
        },
        () => {
          this.images.delete(id)
          return null
        },
      )
      this.images.set(id, p)
    }
    return p
  }

  /** How many object URLs are held, not yet revoked. */
  get held(): number {
    return this.made.length
  }

  dispose(): void {
    this.disposed = true
    for (const url of this.made) this.urls.revoke(url)
    this.made.length = 0
    this.images.clear()
  }
}

/** An attachment's id as a Markdown image names it: `attachment:<id>`, 16 lower-case hex characters; null for any other source. */
export function attachmentRef(src: string): string | null {
  const m = /^attachment:([0-9a-f]{16})$/.exec(src)
  return m ? m[1]! : null
}

/** The Markdown that shows an image attachment in a description or a comment: ![name](attachment:<id>). */
export function attachmentMarkdown(a: Pick<TicketAttachment, 'id' | 'name'>): string {
  const alt = a.name.replace(/[[\]\\]/g, '\\$&')
  return `![${alt}](attachment:${a.id})`
}

/** A size in words: 512 B, 3.2 KiB, 15.1 MiB. */
export function sizeWords(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${Math.round((bytes / 1024) * 10) / 10} KiB`
  return `${Math.round((bytes / (1024 * 1024)) * 10) / 10} MiB`
}

/** What became of an upload: done, swept before its row was written (409 expired: sent again under a new op id), or failed. */
export type UploadOutcome = 'done' | 'expired' | 'failed'

/** A ticket's attachments' bounds (the store's): 16 MiB each, 50 on a ticket. */
export const MAX_ATTACHMENT_SIZE = 16 << 20
export const MAX_ATTACHMENTS = 50

// ---------------------------------------------------------------------------
// The palette's Tickets cache (usePalette.ts): the pages read whole, and a read that answers after an edit's answer it was served before.

/** Every page of a list read in turn by its cursor (`read('')` first, then each page's `next`), at most `max` items. */
export async function allPages<T>(read: (cursor: string) => Promise<{ items: readonly T[]; next?: string }>, max = Infinity): Promise<T[]> {
  const all: T[] = []
  let cursor = ''
  do {
    const page = await read(cursor)
    all.push(...page.items)
    cursor = page.next ?? ''
  } while (cursor && all.length < max)
  return all.slice(0, max)
}

/** Whether the palette's Tickets group lists a ticket: one not done, cancelled or deleted. */
export function paletteListed(t: Pick<TicketSummary, 'status' | 'deletedAt'>): boolean {
  return (t.status === 'backlog' || t.status === 'ready' || t.status === 'in_progress' || t.status === 'in_review') && !t.deletedAt
}

/**
 * The palette's tickets from a read, beside the tickets its edits answered with (`patched`, by key): a row the read carries below the
 * revision an edit answered with shows the edit's ticket instead, or goes when that ticket is no longer listed (a read served before the
 * commit and answered after it never brings the older row back). `keep` is what of `patched` a later read may still need: an entry the
 * read carries at its revision or later is done with.
 */
export function withPatched(read: readonly TicketSummary[], patched: ReadonlyMap<string, TicketSummary>): { rows: TicketSummary[]; keep: Map<string, TicketSummary> } {
  const keep = new Map(patched)
  const rows = read.flatMap((r) => {
    const p = patched.get(r.key)
    if (!p) return [r]
    if (p.rev > r.rev) return paletteListed(p) ? [p] : []
    keep.delete(r.key)
    return [r]
  })
  return { rows, keep }
}

// ---------------------------------------------------------------------------
// A name typed into the owner's or the assignees' picker (DispatchPicker.vue).

/**
 * The value a name typed into the owner's or the assignees' picker offers as a choice of its own, or null when a choice is it already:
 * the owner's is the name, the assignees' the person (`person:<name>`), compared without case with the values offered (`values`), so an
 * agent whose display name is the name typed never stands for the person. At most 60 characters of the name.
 */
export function typedPick(field: 'owner' | 'assignees', query: string, values: readonly string[]): string | null {
  const typed = query.trim().slice(0, 60)
  if (!typed) return null
  const value = field === 'owner' ? typed : `person:${typed}`
  const v = value.toLowerCase()
  return values.some((x) => x.toLowerCase() === v) ? null : value
}

// ---------------------------------------------------------------------------
// A delivery's candidate, its verification, the decisions and the people (Program item DS2, docs/plans/dispatch-evidence.md, PR-12)

/** A delivery's candidate parsed: the run, the task, the attempt and its result commit (`<run>/<task>/<n>@<commit>`, as the store keeps it). */
export interface CandidateRef {
  run: string
  task: string
  attempt: number
  commit: string
}

/** A candidate as a link names it: `<run>/<task>/<n>@<commit>`, the ledger's own reference to the attempt with its result commit. */
export function candidateRef(c: CandidateRef): string {
  return `${c.run}/${c.task}/${c.attempt}@${c.commit}`
}

/** A link's candidate read, or null for none or one not of its shape (the store parses it; the page only names it). */
export function parseCandidate(s: string | undefined): CandidateRef | null {
  const m = /^([^/@]+)\/([^/@]+)\/([1-9][0-9]*)@([0-9a-f]{40}|[0-9a-f]{64})$/.exec(s ?? '')
  if (!m) return null
  return { run: m[1]!, task: m[2]!, attempt: Number(m[3]), commit: m[4]! }
}

/** A candidate as words name it, the store's way: `build#2`; the link's text as it is when it is not of the shape. */
export function candidateName(s: string): string {
  const c = parseCandidate(s)
  return c ? `${c.task}#${c.attempt}` : s
}

/** A verification receipt's receipt as words name it, the store's way: "the check test", "the verify step lint". */
function verifiedWhat(r: Pick<VerifiedReceipt, 'phase' | 'id'>): string {
  return r.phase === 'verify' ? `the verify step ${r.id}` : `the check ${r.id}`
}

function verifiedPasses(r: VerifiedReceipt): boolean {
  return r.exit === 0 && r.stable
}

/**
 * How a recorded receipt that did not pass fell short, the store's words (internal/dispatch, delivery.go, shortfall): the first receipt
 * that did not pass, else no check at all, else the attempt.
 */
export function verifiedShortfall(v: Pick<LinkVerified, 'receipts'>): string {
  if (!v.receipts.length) return 'ran no check'
  for (const r of v.receipts) {
    if (r.exit === undefined || r.exit === null) return `did not finish ${verifiedWhat(r)}`
    if (r.exit !== 0) return `failed ${verifiedWhat(r)} (exit ${r.exit})`
    if (!r.stable) return `passed ${verifiedWhat(r)} but not stably`
  }
  return 'passed its checks, but its attempt did not succeed'
}

/** A delivery row's verification in words: verified or not, and how; `withdrawn` when the result was taken back since it was recorded. */
export interface VerificationWords {
  state: 'verified' | 'unverified' | 'none'
  text: string
  tone: Tone
  /** "Its result was withdrawn after this was recorded": the recorded receipt stays true of its commit (the checks did pass on it). */
  withdrawn: string
}

/**
 * A delivery link's verification, from the receipt it recorded when it was added (never re-derived from the ledger): "Verified: build#2
 * passed 2 checks", "Not verified: build#3 failed the check never (exit 1)", or nothing for a delivery naming no candidate. `withdrawn`
 * says a withdrawal took the candidate's result back since, which leaves the receipt as it was.
 */
export function verificationWords(l: Pick<TicketLink, 'candidate' | 'verified'>, withdrawn = false): VerificationWords {
  if (!l.candidate) return { state: 'none', text: '', tone: 'muted', withdrawn: '' }
  const name = candidateName(l.candidate)
  const later = withdrawn ? `${name}'s result was withdrawn after this was recorded; the receipt stays true of its commit.` : ''
  const v = l.verified
  if (!v || !Array.isArray(v.receipts)) return { state: 'unverified', text: `Not verified: ${name}'s verification receipt cannot be read`, tone: 'warning', withdrawn: later }
  if (v.passed) {
    const n = v.receipts.length
    return { state: 'verified', text: `Verified: ${name} passed ${n === 1 ? 'its check' : `${n} checks`}`, tone: 'success', withdrawn: later }
  }
  return { state: 'unverified', text: `Not verified: ${name} ${verifiedShortfall(v)}`, tone: 'warning', withdrawn: later }
}

/** The close card's line for `verified`: the passing delivery's candidate named, else why not in the server's words (`verifiedWhy`). */
function verifiedState(close: CloseState, deliveries: readonly TicketLink[]): string {
  if (close.met.verified) {
    const passing = [...deliveries].reverse().find((l) => l.candidate && l.verified?.passed)
    return passing ? verificationWords(passing).text : 'Verified'
  }
  const why = close.verifiedWhy || 'no delivery names a candidate'
  return why.charAt(0).toUpperCase() + why.slice(1)
}

/** A candidate a delivery may name, as the form offers it: its reference, its name and commit, and its receipts in short. */
export interface CandidateOption {
  value: string
  label: string
  description: string
  run: string
}

/**
 * Whether a receipt passes as the server's verification of a delivery reads it (api's candidateVerified): finished with exit 0, its tree
 * unchanged, not timed out, no signal. A leftover child killed after the check's process exited (`killed`) is no failure of the check,
 * as the engine's own reading of it says.
 */
export function receiptVerifies(r: Pick<CandidateReceipt, 'state' | 'exit' | 'signal' | 'stable' | 'timedOut'>): boolean {
  return r.state === 'finished' && r.exit === 0 && r.stable && !r.timedOut && !r.signal
}

/** How an attempt that did not succeed ended, after "its attempt". */
const ATTEMPT_ENDS: Partial<Record<RunCandidate['state'], string>> = {
  failed: 'failed',
  cancelled: 'was cancelled',
  stopped: 'was stopped',
  interrupted: 'was interrupted',
  uncertain: 'ended uncertain',
}

/**
 * A candidate's receipts in short, for the delivery form's choices, by the server's rule for a delivery's verification (passed when its
 * attempt succeeded and every receipt passes, `receiptVerifies`): "2 checks passed", "1 of 2 failed: check never (exit 1)", "its check
 * passed, but its attempt failed: it cannot be verified", "no check: it cannot be verified", each with "accepted anyway" when a person
 * took it so. What the server records is its own read of the ledger.
 */
export function candidateSummary(c: Pick<RunCandidate, 'receipts' | 'acceptedAnyway' | 'state'>): string {
  const n = c.receipts.length
  const anyway = c.acceptedAnyway ? ', accepted anyway' : ''
  if (!n) return `no check: it cannot be verified${anyway}`
  const failed = c.receipts.filter((r) => !receiptVerifies(r))
  if (failed.length) {
    const f = failed[0]!
    const how =
      f.state !== 'finished'
        ? ` (${f.state})`
        : f.signal
          ? ` (signal ${f.signal})`
          : f.timedOut
            ? ' (timed out)'
            : f.exit !== undefined && f.exit !== 0
              ? ` (exit ${f.exit})`
              : !f.stable
                ? ' (changed the tree)'
                : ''
    return `${failed.length} of ${n} failed: ${f.phase} ${f.id}${how}${anyway}`
  }
  const passed = `${n === 1 ? 'its check' : `${n} checks`} passed`
  if (c.state !== 'succeeded') return `${passed}, but its attempt ${ATTEMPT_ENDS[c.state] ?? `is ${c.state}`}: it cannot be verified${anyway}`
  return `${passed}${anyway}`
}

/**
 * The candidates a delivery may name, from the ticket's runs' candidates (each run's tasks as the candidates route answers them), the
 * runs in the order the Runs section shows them: each task's standing work result, a commit, not withdrawn, the same candidate once.
 * The store takes only a run of a chain the ticket holds alone, and checks the rest itself; the form only offers.
 */
export function candidateOptions(runs: ReadonlyArray<{ run: string; label?: string; tasks: readonly TaskCandidates[] }>): CandidateOption[] {
  const out: CandidateOption[] = []
  const seen = new Set<string>()
  for (const r of runs) {
    for (const t of r.tasks) {
      if (t.kind !== 'work') continue
      for (const c of t.candidates) {
        if (!c.standing || c.withdrawn || !c.commit) continue
        const value = candidateRef({ run: r.run, task: t.task, attempt: c.attempt, commit: c.commit })
        if (seen.has(value)) continue
        seen.add(value)
        out.push({ value, label: `${t.task}#${c.attempt} · ${c.commit.slice(0, 7)}`, description: `${r.label || r.run}: ${candidateSummary(c)}`, run: r.run })
      }
    }
  }
  return out
}

/**
 * Whether the candidate a link names was withdrawn, as its run's candidates read say: its result taken back since it was delivered. A
 * withdrawal takes back every attempt of the task up to its last one then, which the task's `withdrawn` says, so an attempt older than
 * the six newest the read lists is known withdrawn too, not taken for one that was not.
 */
export function candidateWithdrawn(candidate: string | undefined, runs: ReadonlyMap<string, readonly TaskCandidates[]>): boolean {
  const c = parseCandidate(candidate)
  if (!c) return false
  const task = runs.get(c.run)?.find((t) => t.task === c.task)
  if (!task) return false
  if (c.attempt <= (task.withdrawn ?? 0)) return true
  return !!task.candidates.find((x) => x.attempt === c.attempt && x.commit === c.commit)?.withdrawn
}

/** One of a ticket's decisions as its Decisions section shows it, newest first. */
export interface DecisionRow {
  key: string
  kind: 'approval' | 'acceptance' | 'accepted-anyway' | 'record'
  /** RFC 3339. */
  at: string
  by: string
  /** "Approved plan r2 (the login crew)", "Accepted for Alice", "Accepted build#3 anyway". */
  title: string
  /** Its standing now: "superseded by a later approval", "the owner is now Bob". */
  state: string
  tone: Tone
  note: string
  /** The run an Accept anyway was of, a decision record's URL. */
  run?: string
  url?: string
}

/**
 * A ticket's decisions (DS2's DispatchDecisions.vue), newest first, from the records the page reads: each plan revision's approval with its
 * note (the one each revision holds now: an approval made again is in the history beside the one before), the owner's acceptance on
 * record with its note, each candidate a person accepted anyway (the run's command receipt), and the `decision` links a merge brought
 * (reserved for durable decision records, Program item DR1). A required decision of a revision is the Plan's: recorded, not held.
 */
export function ticketDecisions(o: {
  plans: readonly PlanSummary[]
  ticket: Pick<DispatchTicket, 'acceptedAt' | 'acceptedBy' | 'acceptedFor' | 'acceptedNote' | 'close' | 'links'>
  runs: ReadonlyArray<{ run: string; label?: string; tasks: readonly TaskCandidates[] }>
}): DecisionRow[] {
  const out: DecisionRow[] = []
  for (const p of o.plans) {
    if (!p.approvedAt) continue
    // An approved revision holds only while nothing stops its launch: the same blocking reasons Launch and the Plan's remedy read (a stale
    // approval, an agent that resolves otherwise now), so Decisions never says "holds" of a revision that must be revised first.
    const blocking = p.state === 'approved' ? planReasons(p).filter((r) => r.blocks) : []
    const state =
      p.state === 'approved'
        ? blocking.length
          ? blocking.map((r) => r.words).join('; ')
          : 'holds'
        : p.state === 'superseded'
          ? 'superseded by a later approval'
          : p.state === 'withdrawn'
            ? 'withdrawn since'
            : p.state
    out.push({
      key: `approval:${p.id}`,
      kind: 'approval',
      at: p.approvedAt,
      by: p.approvedBy || 'admin',
      title: `Approved plan r${p.n} (${p.crewName})`,
      state,
      tone: p.state === 'approved' ? (blocking.length ? 'warning' : 'success') : 'muted',
      note: p.approvedNote ?? '',
    })
  }
  const t = o.ticket
  if (t.acceptedAt) {
    const met = !!t.close.met.acceptance
    out.push({
      key: 'acceptance',
      kind: 'acceptance',
      at: t.acceptedAt,
      by: t.acceptedBy || 'admin',
      title: `Accepted for ${t.acceptedFor || 'the owner'}`,
      state: met ? 'holds' : t.close.why || 'no longer met',
      tone: met ? 'success' : 'warning',
      note: t.acceptedNote ?? '',
    })
  }
  for (const r of o.runs) {
    for (const task of r.tasks) {
      for (const c of task.candidates) {
        if (!c.acceptedAnyway) continue
        out.push({
          key: `anyway:${r.run}/${task.task}/${c.attempt}`,
          kind: 'accepted-anyway',
          at: c.acceptedAnyway.at,
          by: c.acceptedAnyway.actor || 'admin',
          title: `Accepted ${task.task}#${c.attempt} anyway`,
          // Its title says it was accepted anyway: the summary says what of its checks it was accepted over.
          state: `${r.label || r.run}: ${candidateSummary({ ...c, acceptedAnyway: undefined })}${c.withdrawn ? '; withdrawn since' : ''}`,
          tone: 'warning',
          note: '',
          run: r.run,
        })
      }
    }
  }
  for (const l of o.ticket.links ?? []) {
    if (l.kind !== 'decision' || l.deletedAt) continue
    out.push({ key: `record:${l.id}`, kind: 'record', at: l.createdAt, by: l.createdBy || 'admin', title: 'A decision record', state: l.ref, tone: 'default', note: l.note, ...(l.url ? { url: l.url } : {}) })
  }
  return out.sort((a, b) => b.at.localeCompare(a.at) || a.key.localeCompare(b.key))
}

/** A person on a ticket, and what they are to it. */
export interface PersonRow {
  name: string
  kind: 'person' | 'agent'
  /** Of: owner, assignee, approver, launcher, commenter, in that order. */
  roles: Array<'owner' | 'assignee' | 'approver' | 'launcher' | 'commenter'>
}

const ROLE_ORDER: PersonRow['roles'] = ['owner', 'assignee', 'approver', 'launcher', 'commenter']

/**
 * A ticket's people (DS2's DispatchPeople.vue): its owner and assignees, who approved its plan revisions, who launched its runs, and who
 * commented (the comments the ticket's read carries, its last 50), each name once with every role it holds, people first in the order
 * their first role comes, then agents. An agent assigned is named by its catalog name when `agentName` has it.
 */
export function ticketPeople(o: {
  ticket: Pick<DispatchTicket, 'owner' | 'assignees' | 'comments'>
  plans: readonly Pick<PlanSummary, 'approvedAt' | 'approvedBy'>[]
  launches: readonly Pick<LaunchSummary, 'createdBy'>[]
  agentName?: (id: string) => string | undefined
}): PersonRow[] {
  const rows = new Map<string, PersonRow>()
  const add = (kind: PersonRow['kind'], name: string, role: PersonRow['roles'][number]) => {
    const n = name.trim()
    if (!n) return
    const k = `${kind}:${n}`
    const row = rows.get(k) ?? { name: n, kind, roles: [] }
    if (!row.roles.includes(role)) row.roles.push(role)
    rows.set(k, row)
  }
  const actor = (a: string): { kind: PersonRow['kind']; name: string } => {
    const x = assigneeOf(a)
    return x.kind === 'agent' ? { kind: 'agent', name: o.agentName?.(x.name) ?? x.name } : x
  }
  if (o.ticket.owner) add('person', o.ticket.owner, 'owner')
  for (const a of o.ticket.assignees ?? []) {
    const x = actor(a)
    add(x.kind, x.name, 'assignee')
  }
  for (const p of o.plans) if (p.approvedAt) add('person', p.approvedBy || 'admin', 'approver')
  for (const l of o.launches) add('person', l.createdBy || 'admin', 'launcher')
  for (const c of o.ticket.comments ?? []) {
    if (c.deletedAt) continue
    add(c.author.startsWith('agent:') ? 'agent' : 'person', commentAuthor(c), 'commenter')
  }
  const out = [...rows.values()]
  for (const r of out) r.roles.sort((a, b) => ROLE_ORDER.indexOf(a) - ROLE_ORDER.indexOf(b))
  const first = (r: PersonRow) => ROLE_ORDER.indexOf(r.roles[0]!)
  return out.sort((a, b) => Number(a.kind === 'agent') - Number(b.kind === 'agent') || first(a) - first(b))
}

/** A member's agent at a launch's start in words: its version as its identity probe reported it, or that none was. */
export function agentVersionWords(version: string): string {
  return version ? version : 'no version reported'
}
