import { MAX_PERMISSION_CHOICES, MAX_PLAN, MAX_TRANSCRIPT_ENTRY, MAX_TRANSCRIPT_PAGE, type CardHead, type TranscriptEntry, type TranscriptMessage, type TranscriptPartName, type TranscriptReply, type TranscriptRequest, type Welcome } from './protocol'
import { parseAsk } from './cardTree'
import type { MarkView } from './status'
import { EVENT_INFO, type EventType } from './events'
import { mentionsIn } from './chatBoxMenu'

// A chat's transcript as the page keeps it (docs/plans/chat-or-terminal.md, designs 5, 6 and 11): the entries the owner sent, each
// kept at its latest revision by `seq`, the highest `mark` held (the next hello's `transcriptAfter`, so a connection made again is
// sent only what changed after it), and the chat's view of them: turns, their steps folded into one line, a file change's line,
// a permission question, a notice. What the wire bounds, the parser refuses past its bound; what the page keeps is bounded too.

/** An entry's bounds, as the session cuts them (internal/session: MaxEntryText, MaxEntryRef, MaxEntrySummary, MaxEventTool, ...). */
export const MAX_ENTRY_TEXT = 4 * 1024
export const MAX_ENTRY_REF = 128
export const MAX_ENTRY_SUMMARY = 1024
export const MAX_ENTRY_TOOL = 100
/** A tool server's permission request's tool, as the request claims it, whole (session.MaxRequestTool). */
export const MAX_SERVER_TOOL = 256
export const MAX_ENTRY_PATH = 1024
export const MAX_ENTRY_WORDS = 500
export const MAX_ENTRY_BY_NAME = 40
export const MAX_ENTRY_QUESTION = 32
/** What the page keeps, as the session's ring does (MaxTranscriptEntries, MaxTranscriptBytes): past either, the oldest go first. */
export const MAX_KEPT_ENTRIES = 1000
export const MAX_KEPT_BYTES = 2 * 1024 * 1024
/** How many pages a replay that left changes out is read back over at most: the ring's whole (1,000 entries, 100 a page). */
export const MAX_PAGES_BACK = 10

const KINDS = new Set(['prompt', 'text', 'tool', 'file', 'permission', 'turn', 'notice'])
const enc = new TextEncoder()
const bytes = (s: string) => enc.encode(s).length
const uint = (v: unknown, max = Number.MAX_SAFE_INTEGER) => typeof v === 'number' && Number.isInteger(v) && v >= 0 && v <= max
const within = (v: unknown, max: number) => v === undefined || (typeof v === 'string' && bytes(v) <= max)

/** Whether a permission entry is a question the agent asks with its own question tool: drawn as one, not as a call to allow. */
export const asksQuestion = (e: TranscriptEntry): e is TranscriptEntry & { ask: CardHead } => e.ask !== undefined

/** Whether a permission entry is a plan the agent asks approval for with its own plan tool: drawn as one, not as a call to allow. */
export const asksPlan = (e: TranscriptEntry): e is TranscriptEntry & Required<Pick<TranscriptEntry, 'plan'>> => e.plan !== undefined

/** Whether p names a plan within its bounds: its size, its text's digest and whether the agent then asks nobody. */
const planValid = (p: TranscriptEntry['plan']) =>
  !!p && typeof p === 'object' && uint(p.bytes, MAX_PLAN) && p.bytes > 0 && typeof p.sha256 === 'string' && /^[0-9a-f]{64}$/.test(p.sha256) && (p.unasked === undefined || typeof p.unasked === 'boolean')

/** Whether e is an entry within the wire's bounds: what the page takes. Anything past a bound is refused whole, never cut here. */
export function entryValid(e: unknown): e is TranscriptEntry {
  if (!e || typeof e !== 'object') return false
  const x = e as TranscriptEntry
  if (!uint(x.seq) || x.seq < 1 || !uint(x.mark) || !uint(x.rev, 0xffffffff) || !uint(x.turn, 0xffffffff)) return false
  if (!KINDS.has(x.kind) || typeof x.at !== 'string') return false
  if (!within(x.text, MAX_ENTRY_TEXT) || !within(x.ref, MAX_ENTRY_REF) || !within(x.parent, MAX_ENTRY_REF) || !within(x.call, MAX_ENTRY_REF)) return false
  const toolBound = x.kind === 'permission' && x.permissionKind === 'server' ? MAX_SERVER_TOOL : MAX_ENTRY_TOOL
  if (!within(x.summary, MAX_ENTRY_SUMMARY) || !within(x.tool, toolBound) || !within(x.path, MAX_ENTRY_PATH) || !within(x.cwd, MAX_ENTRY_PATH)) return false
  if (!within(x.words, MAX_ENTRY_WORDS) || !within(x.why, MAX_ENTRY_WORDS) || !within(x.question, MAX_ENTRY_QUESTION)) return false
  if (x.byName !== undefined && (typeof x.byName !== 'string' || Array.from(x.byName).length > MAX_ENTRY_BY_NAME)) return false
  if (x.inputSha256 !== undefined && !/^[0-9a-f]{64}$/.test(x.inputSha256)) return false
  if (x.cardSha256 !== undefined && !/^[0-9a-f]{64}$/.test(x.cardSha256)) return false
  if ((x.ask !== undefined && !parseAsk(x.ask)) || (x.picked !== undefined && !uint(x.picked, MAX_PERMISSION_CHOICES))) return false
  if (x.plan !== undefined && !planValid(x.plan)) return false
  if (x.byPerson !== undefined && typeof x.byPerson !== 'boolean') return false
  return bytes(JSON.stringify(x)) <= MAX_TRANSCRIPT_ENTRY
}

/** Whether a page is within its bounds: at most a page's entries, each one valid. */
export function pageValid(entries: unknown): entries is TranscriptEntry[] {
  return Array.isArray(entries) && entries.length <= MAX_TRANSCRIPT_PAGE && entries.every(entryValid)
}

/** Whether a kept entry outranks one come in for the same seq: a later revision, or the same one marked later. */
function keeps(kept: TranscriptEntry, e: TranscriptEntry): boolean {
  return kept.rev > e.rev || (kept.rev === e.rev && kept.mark >= e.mark)
}

const openRequest = (e: TranscriptEntry) => e.kind === 'permission' && e.state === 'open'
/** A message that waited as a Stop was accepted: nothing but a person sends it or takes it back. */
export const heldPrompt = (e: TranscriptEntry) => e.kind === 'prompt' && e.state === 'held'
/** A message that may still be sent: the owner keeps its entry past its bounds and replays it, whatever its age. */
const waitingPrompt = (e: TranscriptEntry) => heldPrompt(e) || (e.kind === 'prompt' && e.state === 'queued')

/**
 * The page's transcript of one session: fed the TRANSCRIPT frames its connection hears (`take`), told of each welcome (`welcome`),
 * read back over a gap a replay left (`readBack`). `mark` is the highest mark of a run of changes it holds whole: what the next
 * hello carries. `version` rises with every change, for a view to redraw by.
 *
 * While the session runs in its terminal the owner sends no entry (see Chat sessions), though the session adds some (the move's
 * notice, "Moved to the terminal."): the page is told it left (`leave`, at a `way` message or a welcome of a session in its terminal), takes
 * what comes as the session returns (the move's notice to Chat comes before the `way` message) without raising its mark past what
 * it missed, and on its return (`rejoin`, at the `way` message that says protocol) reads what was added while it was away
 * (`readBack` reads that window first: `readAway`). That read is apart from a replay's gap (`readBack`): a gap a refused or unanswered read-back left stays for the next
 * connection, as it was, and the read of what the terminal added asks for its own window whatever that gap holds.
 */
export class Transcript {
  readonly entries = new Map<number, TranscriptEntry>()
  /** The resume point: the highest mark held with nothing missing below it. */
  mark = 0
  version = 0
  /**
   * A replay that left changes out (`more`): the seq below which it is read back, the mark held once it has been, and the seqs heard
   * since the replay began. `before` is the low end of the unbroken run heard from the transcript's last seq down (`lower`), never
   * the lowest seq a page carries: a replay is in the order of marks, so an old entry changed late comes with the newest.
   */
  private back: { before: number; mark: number; heard: Set<number> } | null = null
  /** The session runs in its terminal: the highest seq held as it left, and the lowest seq and highest mark taken since. */
  private away: { after: number; low: number; mark: number } | null = null
  /** Back from its terminal: the window `readAway` reads (after `after`, before `before`), and the highest mark taken since it left. */
  private returning: { after: number; before: number; mark: number } | null = null
  private size = 0
  /** The chat is still read in: what its welcome named, until the page holds all of it or its own read-back ended. Null on a resume. */
  due: Welcome['transcript'] | null = null

  /** The entries in seq order. */
  list(): TranscriptEntry[] {
    return [...this.entries.values()].sort((a, b) => a.seq - b.seq)
  }

  /** Whether a replay left changes out that the page has not read back yet. */
  get gap(): number | null {
    return this.back?.before ?? null
  }

  /** A welcome: a transcript whose mark is below the one held is a new one (the session's life began again), and the page starts afresh. */
  welcome(w: Pick<Welcome, 'way' | 'transcript'>): void {
    if (w.way !== 'protocol') {
      this.leave()
      return
    }
    // A chat's welcome: the replay after the hello's mark covers what the page missed while away.
    this.away = null
    this.returning = null
    // Its replay opens its own gap, from its own last seq down; what an earlier connection heard may have changed since.
    this.back = null
    if (w.transcript && w.transcript.mark < this.mark) this.clear()
    this.due = (!this.mark && w.transcript?.last && w.transcript) || null
  }

  /** The session runs in its terminal now (a `way` message, a welcome): what it adds meanwhile is read back on its return. */
  leave(): void {
    if (this.away) return
    const top = this.list().at(-1)?.seq ?? 0
    this.away = { after: top, low: 0, mark: 0 }
  }

  /**
   * The session is a chat again on this connection (a `way` message): true when it had left. What it added while away (after the
   * seq held as it left, before the first entry taken since) is then the window `readAway` reads; a window an earlier return has
   * not read yet is read with it.
   */
  rejoin(): boolean {
    const a = this.away
    if (!a) return false
    this.away = null
    const before = a.low || Number.MAX_SAFE_INTEGER
    const r = this.returning
    this.returning = { after: Math.min(a.after, r?.after ?? a.after), before, mark: Math.max(a.mark, r?.mark ?? 0) }
    return true
  }

  /**
   * Reads what the session added while in its terminal (`rejoin`'s window), oldest first, a page at a time, at most MAX_PAGES_BACK
   * pages; then the marks taken since it left are held: the resume point's, or, while a replay's gap is still open below (a
   * read-back refused or unanswered), that gap's, so that the next connection is still sent what the gap holds. A read refused or
   * unanswered leaves the window for the next connection: its hello's mark is below it.
   */
  async readAway(get: (req: TranscriptRequest) => Promise<TranscriptReply>): Promise<void> {
    for (let n = 0; this.returning && n < MAX_PAGES_BACK; n++) {
      const w = this.returning
      const r = await get({ after: w.after, limit: MAX_TRANSCRIPT_PAGE })
      if (r.t !== 'page' || !pageValid(r.entries) || this.returning !== w) return
      const inside = r.entries.filter((e) => e.seq < w.before)
      for (const e of inside) {
        this.put(e)
        w.mark = Math.max(w.mark, e.mark)
      }
      this.version++
      const top = r.entries.reduce((m, e) => Math.max(m, e.seq), 0)
      if (!r.more || !r.entries.length || top >= w.before - 1 || inside.length < r.entries.length) break
      w.after = top
    }
    const w = this.returning
    if (w) {
      this.returning = null
      if (this.back) this.back.mark = Math.max(this.back.mark, w.mark)
      else this.mark = Math.max(this.mark, w.mark)
    }
  }

  /** The connection's own read-back ended, whole or not, or a page of its replay is refused: the chat counts as read in, which its page is told. */
  readIn(): void {
    this.due = null
    this.version++
  }

  clear(): void {
    this.entries.clear()
    this.mark = 0
    this.size = 0
    this.back = null
    this.away = null
    this.returning = null
    this.version++
  }

  /** One TRANSCRIPT message the connection heard (an entry, or the replay's page; a reply to a read is the read's). False when refused. */
  take(msg: TranscriptMessage): boolean {
    if (msg.t === 'entry') {
      if (!entryValid(msg.entry)) return false
      this.put(msg.entry)
      this.back?.heard.add(msg.entry.seq)
      if (this.away) {
        this.away.low = this.away.low ? Math.min(this.away.low, msg.entry.seq) : msg.entry.seq
        this.away.mark = Math.max(this.away.mark, msg.entry.mark)
      } else if (this.returning) this.returning.mark = Math.max(this.returning.mark, msg.entry.mark)
      else if (!this.back) this.mark = Math.max(this.mark, msg.entry.mark)
      else this.back.mark = Math.max(this.back.mark, msg.entry.mark)
      this.bound()
      this.version++
      return true
    }
    if (msg.t !== 'page' || msg.reqId) return false
    if (!pageValid(msg.entries)) return this.readIn(), false
    for (const e of msg.entries) this.put(e)
    let seq = this.due?.first ?? 0
    while (this.entries.has(seq)) seq++
    if (this.due && seq > this.due.last) this.due = null
    const top = msg.entries.reduce((m, e) => Math.max(m, e.mark), 0)
    if (msg.more && msg.entries.length) {
      this.back ??= { before: msg.last + 1, mark: this.mark, heard: new Set() }
      this.back.mark = Math.max(this.back.mark, top)
      this.lower(msg.entries)
    } else if (this.back) this.back.mark = Math.max(this.back.mark, top)
    else this.mark = Math.max(this.mark, top)
    this.bound()
    this.version++
    return true
  }

  /** Entries heard: the gap's low end goes down over what has been heard without a break. */
  private lower(entries: TranscriptEntry[]): void {
    const b = this.back
    if (!b) return
    for (const e of entries) b.heard.add(e.seq)
    while (b.heard.has(b.before - 1)) b.before--
  }

  /**
   * Reads back what a replay left out (`gap`), a page at a time with `transcript_get before`, at most MAX_PAGES_BACK pages, then holds
   * the replay's mark: the next connection is sent only what changes after it. A read refused leaves the gap for the next connection.
   * What the session added while in its terminal (`rejoin`) is read first, in a window of its own (`readAway`). One at a time for a
   * connection: a replay's page that comes meanwhile lowers the gap's end (`take`), and the next turn reads below it; the read it
   * overtook is not counted.
   */
  async readBack(get: (req: TranscriptRequest) => Promise<TranscriptReply>): Promise<void> {
    try {
      await this.readAway(get)
    } finally {
      this.version++
    }
    for (let n = 0; this.back && n < MAX_PAGES_BACK; ) {
      const before = this.back.before
      const r = await get({ before, limit: MAX_TRANSCRIPT_PAGE })
      if (r.t !== 'page' || !pageValid(r.entries) || !this.back) return
      for (const e of r.entries) this.put(e)
      this.version++
      const low = r.entries.reduce((m, e) => Math.min(m, e.seq), Number.MAX_SAFE_INTEGER)
      if (!r.more || !r.entries.length || low >= before) break
      if (this.back.before === before) n++
      // The page holds all there is from its lowest seq up to `before`: a seq missing in it is one the owner no longer keeps.
      this.back.before = Math.min(this.back.before, low)
      this.lower(r.entries)
    }
    if (this.back) {
      this.mark = Math.max(this.mark, this.back.mark)
      this.back = null
    }
    this.bound()
    this.version++
  }

  private put(e: TranscriptEntry): void {
    const kept = this.entries.get(e.seq)
    if (kept && keeps(kept, e)) return
    if (kept) this.size -= bytes(JSON.stringify(kept))
    this.entries.set(e.seq, e)
    this.size += bytes(JSON.stringify(e))
  }

  /** Past MAX_KEPT_ENTRIES or MAX_KEPT_BYTES the oldest entries go, an open request's and a waiting message's never. */
  private bound(): void {
    if (this.entries.size <= MAX_KEPT_ENTRIES && this.size <= MAX_KEPT_BYTES) return
    for (const e of this.list()) {
      if (this.entries.size <= MAX_KEPT_ENTRIES && this.size <= MAX_KEPT_BYTES) return
      if (openRequest(e) || waitingPrompt(e)) continue
      this.entries.delete(e.seq)
      this.size -= bytes(JSON.stringify(e))
    }
  }
}

/** A message's text as the chat shows it: none for one that answers a question (#364: only its sender's browser shows what they typed). */
export function promptText(e: TranscriptEntry): string {
  return e.answers ? '' : (e.text ?? '')
}

/** The bubble of a message that answers a question, to everyone but its sender's own browser: its text is never kept (#364). */
export const ANSWERED_WORDS = "Answered the agent's question."
/** The line under the answer its sender's own browser shows. */
export const OWN_ANSWER_LINE = 'Only you see your answer.'

/**
 * What the chat draws of a message that answers a question (docs/plans/chat-or-terminal.md, the transcript's `prompt`: it carries
 * `answers` and no `text`, its text shown to its sender by their own browser alone): the answer this browser sent, with the line that
 * says only they see it, or, to anyone else and after a reload, the words that say a question was answered. Null for any other
 * message. `own` is the text this browser's answer to the question carried, when the owner took it.
 */
export function answerShown(e: Pick<TranscriptEntry, 'answers'>, own: string | undefined): { text: string; own: boolean } | null {
  if (!e.answers) return null
  return own ? { text: own, own: true } : { text: ANSWERED_WORDS, own: false }
}

/**
 * answerShown with this browser's answer read from the tab's own store of them (`useTypedAnswers().of`): what every way of answering
 * fills once the owner took the answer (the session page's bar, a link's page, the inbox, the palette, a row), for as long as the tab
 * lives, whichever page the answer was sent from. The entry's `answers` is the reply's question id.
 */
export function answerOf(e: Pick<TranscriptEntry, 'answers'>, typed: (question: string) => string): { text: string; own: boolean } | null {
  return answerShown(e, e.answers ? typed(e.answers) || undefined : undefined)
}

/** The label Conductor signs its own lines with (UX3 R7), as the design signs a crew's prompt. */
export const CONDUCTOR_SIGNATURE = 'Conductor'
/** The label after a person's name on a line Conductor passed on for them. */
export const THROUGH_CONDUCTOR = 'through Conductor'
/** A person with no name left once cleaned (internal/session: GuestName, CleanName's fall-back). */
export const GUEST_NAME = 'guest'

/**
 * A message's signature as the chat draws it: a person's name, drawn as text in a direction isolate of its own, and Conductor's label,
 * drawn as the app's badge, in a form no name can take. One or both.
 */
export interface PromptSignature {
  name?: string
  label?: typeof CONDUCTOR_SIGNATURE | typeof THROUGH_CONDUCTOR
}

/**
 * Who a message is signed by, under its bubble (UX3 R7): a person's own line (`by` `person`) by their name alone; a line Conductor
 * wrote for the agent (`by` `conductor`) by Conductor's label, or, when the server says the name is a person's whose words it carries
 * (`byPerson`: a line from a run's message bar, a people's chat's message sent on, a decision's answer), by that name followed by the
 * label `through Conductor`, whatever is left of the name (`guest` for none). What Conductor vouches for is the label, never a name: a
 * person called `Conductor` is a name. An entry of
 * an older server, which has no `byPerson`, is signed by Conductor's label; one that says neither `by`, by nobody (null).
 */
export function promptSigner(e: Pick<TranscriptEntry, 'by' | 'byName' | 'byPerson'>): PromptSignature | null {
  if (e.by === 'person') return e.byName ? { name: e.byName } : null
  if (e.by !== 'conductor') return null
  // `byPerson` alone chooses the label: a person's words are never signed as Conductor's own, a name left empty is a guest's.
  if (e.byPerson === true) return { name: (e.byName ?? '').trim() || GUEST_NAME, label: THROUGH_CONDUCTOR }
  return { label: CONDUCTOR_SIGNATURE }
}

/**
 * What a chat's open permission card offers its viewer: `buttons` on the operator's own page (its connection the operator's: `answerer`);
 * `elsewhere` on a tile of the operator's own page, which takes no answer and is answered where it opens (`Open it to answer`), with no
 * line; `operator-only` to a viewer who cannot answer anywhere (a link's page, a read-only view), told so.
 */
export function permissionFoot(v: { tile: boolean; readOnly: boolean; answerer: boolean }): 'buttons' | 'elsewhere' | 'operator-only' {
  if (!v.answerer) return 'operator-only'
  if (v.tile) return 'elsewhere'
  return v.readOnly ? 'operator-only' : 'buttons'
}

/** A message written to the agent that it has not acknowledged (design 13); a run's broadcast says such a line so too. */
export const UNCONFIRMED_LINE = 'Sent, not yet confirmed.'

/** The line under a message the agent has not taken yet (design 13): queued during a turn, held since a Stop, or sent and not acknowledged. */
export function promptLine(e: TranscriptEntry): string {
  if (e.state === 'queued') return 'Sends when the turn ends.'
  if (e.state === 'held') return 'Held, not sent.'
  if (e.state === 'unconfirmed') return UNCONFIRMED_LINE
  return ''
}

/** One thing of a turn's the agent wrote, changed or asked, in the order its stream gave it. */
export type TurnItem =
  | { kind: 'text'; seq: number; ref: string; text: string; final: boolean }
  | { kind: 'file'; entry: TranscriptEntry }
  | { kind: 'permission'; entry: TranscriptEntry }

/**
 * A turn: the messages written for it, what the agent wrote and did in it, its tool steps folded apart, and how it ended. A message
 * sent into a turn that had already said or done something begins another block of the same turn, so that it stands after what it
 * answers; the last of a turn's blocks is the one that runs, and carries its end.
 */
export interface ChatTurn {
  kind: 'turn'
  key: string
  turn: number
  prompts: TranscriptEntry[]
  items: TurnItem[]
  steps: TranscriptEntry[]
  running: boolean
  /** The turn's end (`done`, `interrupted`, `error`, `limit`), '' while it runs or before its end is kept. */
  outcome: string
}

export interface ChatNotice {
  kind: 'notice'
  key: string
  entry: TranscriptEntry
}

export type ChatBlock = ChatTurn | ChatNotice

/** The key of the last block, the held messages', which are of no turn. */
export const HELD_KEY = 'held'

/**
 * The entries as the conversation went, without the messages never sent: a message sent long after it was written (one held, or one
 * of several that waited) stands where the turn it went into began, not among the turns before it. Only such a message moves: one
 * after which a lower turn began, before any move between ways (which counts the turns anew).
 */
function asItWent(entries: readonly TranscriptEntry[]): TranscriptEntry[] {
  const late = new Set<TranscriptEntry>()
  let lowest = Infinity
  for (let i = entries.length - 1; i >= 0; i--) {
    const e = entries[i]!
    if (e.kind === 'notice' && e.code === 'moved') lowest = Infinity
    else if (e.kind === 'turn' && e.phase === 'start') lowest = Math.min(lowest, e.turn)
    else if (e.kind === 'prompt' && e.turn > lowest) late.add(e)
  }
  const out: TranscriptEntry[] = []
  let waiting: TranscriptEntry[] = []
  for (const e of entries) {
    if (e.kind === 'prompt' && (e.state === 'withdrawn' || e.state === 'held')) continue
    if (late.has(e)) {
      waiting.push(e)
      continue
    }
    const all = e.kind === 'notice' && e.code === 'moved'
    if (waiting.length && (all || (e.kind === 'turn' && e.phase === 'start'))) {
      out.push(...waiting.filter((p) => all || p.turn <= e.turn))
      waiting = waiting.filter((p) => !all && p.turn > e.turn)
    }
    out.push(e)
  }
  return [...out, ...waiting]
}

/**
 * The chat's blocks from the entries in seq order: each turn (a new one after a move between ways, which counts the turns anew, and
 * wherever the turn's number goes back, as where the page does not hold the move's notice), its messages, the agent's words joined by `ref` with its file changes and permission questions where they came,
 * and its tool steps apart (the one folded line); a notice as a block of its own. The held messages are the last block (HELD_KEY),
 * above the box whatever came after them; a message never sent (`withdrawn`) is in none.
 */
export function chatBlocks(entries: readonly TranscriptEntry[]): ChatBlock[] {
  const blocks: ChatBlock[] = []
  const turns = new Map<string, ChatTurn>()
  const started = new Set<string>()
  /** The block before a turn's last: a text that was being written as a message was sent goes on in it. */
  const before = new Map<ChatTurn, ChatTurn>()
  let epoch = 0
  let top = 0
  const turnOf = (n: number): ChatTurn => {
    const key = `${epoch}:${n}`
    let t = turns.get(key)
    if (!t) {
      t = { kind: 'turn', key, turn: n, prompts: [], items: [], steps: [], running: false, outcome: '' }
      turns.set(key, t)
      blocks.push(t)
    }
    return t
  }
  for (const e of asItWent(entries)) {
    if (e.kind === 'notice') {
      blocks.push({ kind: 'notice', key: `n${e.seq}`, entry: e })
      if (e.code === 'moved') {
        epoch++
        top = 0
      }
      continue
    }
    // A turn's start where its number was already begun (or a lower one): the session's count began again (a move whose notice is not here).
    if (e.kind === 'turn' && e.phase === 'start' && (e.turn < top || started.has(`${epoch}:${e.turn}`))) {
      epoch++
      top = 0
    }
    top = Math.max(top, e.turn)
    const t = turnOf(e.turn)
    switch (e.kind) {
      case 'turn':
        if (e.phase === 'start') {
          started.add(`${epoch}:${e.turn}`)
          t.running = !t.outcome
        }        else {
          t.running = false
          t.outcome = e.outcome || 'done'
        }
        break
      case 'tool':
        t.steps.push(e)
        break
      case 'text': {
        const last = (t.items.length ? t : before.get(t))?.items.at(-1)
        if (last?.kind === 'text' && e.ref && last.ref === e.ref) {
          last.text += e.text ?? ''
          last.final = !!e.final
        } else t.items.push({ kind: 'text', seq: e.seq, ref: e.ref ?? '', text: e.text ?? '', final: !!e.final })
        break
      }
      case 'prompt': {
        if (!t.running || (!t.items.length && !t.steps.length)) {
          t.prompts.push(e)
          break
        }
        const next: ChatTurn = { kind: 'turn', key: `${t.key}:${e.seq}`, turn: t.turn, prompts: [e], items: [], steps: [], running: true, outcome: '' }
        t.running = false
        before.set(next, t)
        turns.set(`${epoch}:${e.turn}`, next)
        // Before a later turn's line that waits, else at the end: what came between, a notice, stays above it.
        const last = blocks.indexOf(t)
        const later = blocks.findIndex((b, i) => i > last && b.kind === 'turn')
        blocks.splice(later < 0 ? blocks.length : later, 0, next)
        break
      }
      case 'file':
        t.items.push({ kind: 'file', entry: e })
        break
      case 'permission':
        t.items.push({ kind: 'permission', entry: e })
        break
    }
  }
  const held = entries.filter(heldPrompt)
  if (held.length) blocks.push({ kind: 'turn', key: HELD_KEY, turn: 0, prompts: held, items: [], steps: [], running: false, outcome: '' })
  return blocks
}

/** The folded steps' line (design 11): "Working." while the turn runs, else how many steps it took; none for a turn with none. */
export function stepsLine(t: Pick<ChatTurn, 'running' | 'steps'>): string {
  if (t.running) return 'Working.'
  if (!t.steps.length) return ''
  return t.steps.length === 1 ? '1 step' : `${t.steps.length} steps`
}

/** A tool step's state as the one status language draws it, by the entry's status. */
export function toolStepMark(status: TranscriptEntry['status']): MarkView {
  switch (status) {
    case 'running':
      return { key: 'working', word: 'running', legend: 'running: the step has not ended yet' }
    case 'error':
      return { key: 'failed', word: 'failed', legend: 'failed: the step ended with an error' }
    case 'denied':
      return { key: 'cancelled', word: 'denied', legend: 'denied: the step was not allowed to run' }
    case 'interrupted':
      return { key: 'cancelled', word: 'stopped', legend: 'stopped: the turn was stopped while the step ran' }
  }
  return { key: 'done', word: 'done', legend: 'done: the step ended' }
}

/** Conductor's own tools an agent calls (`conductor mcp`): a step of one is drawn as what it did, never as its name and input. */
const CONDUCTOR_TOOL = /^mcp__conductor__(report|set_state|ask)$/

/**
 * A step of Conductor's own tools as what it did: a report as its kind and its message, a state as its word, a question as its words
 * and choices; null for any other tool, and for one whose input the summary does not hold whole (a cut one is drawn as it is).
 */
export function conductorStep(e: Pick<TranscriptEntry, 'tool' | 'summary'>): { name: string; words: string } | null {
  const m = CONDUCTOR_TOOL.exec(e.tool ?? '')
  if (!m) return null
  let v: unknown
  try {
    v = JSON.parse(e.summary ?? '')
  } catch {
    return null
  }
  if (!v || typeof v !== 'object' || Array.isArray(v)) return null
  const input = v as Record<string, unknown>
  const str = (k: string) => (typeof input[k] === 'string' ? (input[k] as string).trim() : '')
  const said = (head: string, rest: string) => (rest ? `${head}: ${rest}` : head)
  switch (m[1]) {
    case 'report': {
      const ev = str('event')
      const info = Object.hasOwn(EVENT_INFO, ev) ? EVENT_INFO[ev as EventType] : undefined
      if (!info) return null
      const head = ev === 'handoff' && str('to') ? `${info.label} to ${str('to')}` : ev === 'file' && str('path') ? `${info.label} ${str('path')}` : info.label
      return { name: 'Report', words: said(head, [str('message'), str('url')].filter(Boolean).join(' ')) }
    }
    case 'set_state': {
      const state = str('state')
      if (!['working', 'done', 'clear'].includes(state)) return null
      return { name: 'State', words: said(state === 'clear' ? 'cleared' : state, str('message')) }
    }
    default: {
      const choices = Array.isArray(input.choices) ? input.choices.filter((c): c is string => typeof c === 'string') : []
      return { name: 'Question', words: str('message') + (choices.length ? ` (${choices.join(' · ')})` : '') }
    }
  }
}

/**
 * A file change's one line (design 11; UX3 R9): "`main.go` changed · +38 −2" (the path's last part, what was done, and the lines
 * added and removed as the entry counts them: none of them where it gives neither).
 */
export function fileLine(e: Pick<TranscriptEntry, 'path' | 'op' | 'outside' | 'added' | 'removed'>): { name: string; words: string; added: string; removed: string } {
  const name = e.outside || !e.path ? 'A file outside the folder' : e.path.split('/').pop() || e.path
  const words = e.op === 'create' ? 'created' : e.op === 'delete' ? 'deleted' : 'changed'
  return { name, words, added: e.added ? `+${e.added}` : '', removed: e.removed ? `−${e.removed}` : '' }
}

/** The lines of a change's diff the chat draws at most (design 11); the rest is in the editor's diff tab. */
export const INLINE_DIFF_LINES = 40

/** What a permission question says once it is no longer open: who answered, or why it ended (the entry's fixed words). */
export function permissionEnd(e: Pick<TranscriptEntry, 'state' | 'byName' | 'why' | 'permissionKind' | 'ask' | 'picked' | 'plan'>): string {
  // A question's answer: a pick, its label drawn after it, or words shown to their sender alone.
  if (e.ask && e.state === 'allowed') {
    if (e.picked) return `Picked${e.byName ? ` by ${e.byName}` : ''}:`
    return e.byName ? `Answered by ${e.byName} in their own words.` : "Answered in the person's own words."
  }
  if (e.plan && e.state === 'allowed') return e.byName ? `Plan approved by ${e.byName}.` : 'Plan approved.'
  if (e.plan && e.state === 'denied') return e.why || (e.byName ? `Sent back by ${e.byName}.` : 'Sent back.')
  // A request a tool server passed on names no call: it was allowed, never "allowed once".
  const server = e.permissionKind === 'server'
  switch (e.state) {
    case 'allowed':
      if (server) return e.byName ? `Allowed by ${e.byName}.` : 'Allowed.'
      return e.byName ? `Allowed once by ${e.byName}.` : 'Allowed once.'
    case 'allowedSession':
      return e.byName ? `Allowed for this chat by ${e.byName}.` : 'Allowed for this chat.'
    case 'denied':
      return e.why || (e.byName ? `Denied by ${e.byName}.` : 'Denied.')
    case 'withdrawn':
      return e.why || 'The request was lost.'
  }
  return ''
}

/** The last line of the agent's words, for a tile that shows a chat (design 11): the newest text entry's last line with any words. */
export function lastWords(entries: readonly TranscriptEntry[]): string {
  for (let i = entries.length - 1; i >= 0; i--) {
    const e = entries[i]!
    if (e.kind !== 'text' || !e.text) continue
    const lines = e.text.split('\n').map((l) => l.trim()).filter(Boolean)
    if (lines.length) return lines[lines.length - 1]!
  }
  return ''
}

/** A part read whole: its bytes as kept, its whole size, and whether the session kept less than the whole (`cut`). */
export interface ReadPart {
  bytes: Uint8Array
  total: number
  cut: boolean
}

/** A part's most the page reads (the session's MaxTranscriptPart): past it, the session keeps none of it either. */
export const MAX_PART_READ = 256 * 1024

/**
 * A part of an entry read whole, a piece at a time (each `transcript_get part` at most MAX_TRANSCRIPT_DATA), up to what the session
 * keeps of it and at most MAX_PART_READ bytes. A reply that names another part, or a piece that does not follow on, is refused.
 */
export async function readPart(get: (req: TranscriptRequest) => Promise<TranscriptReply>, seq: number, name: TranscriptPartName): Promise<ReadPart> {
  const chunks: Uint8Array[] = []
  let offset = 0
  let total = 0
  let cut = false
  for (;;) {
    const r = await get({ part: { seq, name, offset } })
    if (r.t !== 'part' || r.seq !== seq || r.name !== name || r.offset !== offset) throw new Error('the owner answered another part')
    total = r.total
    cut = !!r.cut || r.kept < r.total
    chunks.push(r.bytes)
    offset += r.bytes.length
    if (!r.bytes.length || offset >= r.kept || offset >= MAX_PART_READ) break
  }
  const out = new Uint8Array(offset)
  let at = 0
  for (const c of chunks) {
    out.set(c, at)
    at += c.length
  }
  return { bytes: out.subarray(0, Math.min(out.length, MAX_PART_READ)), total, cut }
}

/**
 * get with at most n of its reads on their way at once (the owner's MAX_TRANSCRIPT_IN_FLIGHT a connection): a read past them waits
 * its turn, in order, and goes when one before it has settled, rather than being refused. A chat that draws many questions, steps
 * and diffs at once reads them all.
 */
export function limitReads<Q, R>(get: (req: Q) => Promise<R>, n: number): (req: Q) => Promise<R> {
  let going = 0
  const waiting: Array<() => void> = []
  const next = () => {
    going--
    waiting.shift()?.()
  }
  return (req) =>
    new Promise<R>((resolve, reject) => {
      const go = () => {
        going++
        get(req).then(resolve, reject).finally(next)
      }
      if (going < n) go()
      else waiting.push(go)
    })
}

/** How near its end a chat's scroll may be and still be at its end, in pixels. */
export const CHAT_END_SLACK = 48

/** Whether a chat's scroll shows its end now: what a new entry follows, measured before the entry is drawn. */
export function atChatEnd(el: Pick<HTMLElement, 'scrollHeight' | 'scrollTop' | 'clientHeight'>): boolean {
  return el.scrollHeight - el.scrollTop - el.clientHeight < CHAT_END_SLACK
}

/** One part of a message the agent was sent to expand (UX3 R10): its leading command, a file it names, or text. */
export type PromptPart = { kind: 'text'; text: string } | { kind: 'command'; text: string } | { kind: 'mention'; text: string }

const PART_COMMAND = /^\/([A-Za-z0-9_][A-Za-z0-9_.:-]*)(?=\s|$)/

/**
 * A message's parts as the conversation draws them (UX3 R10): only for an entry sent for the agent to expand (`expanded`), a leading
 * `/name` and each `@word` at a word's start; everything else, and every part of an entry sent as written, is text. An address
 * (a@b) is text.
 */
export function promptParts(e: Pick<TranscriptEntry, 'text' | 'expanded' | 'answers'>): PromptPart[] {
  const text = e.answers ? '' : (e.text ?? '')
  if (!text) return []
  if (!e.expanded) return [{ kind: 'text', text }]
  const parts: PromptPart[] = []
  let rest = text
  const cmd = PART_COMMAND.exec(rest)
  if (cmd) {
    parts.push({ kind: 'command', text: cmd[0] })
    rest = rest.slice(cmd[0].length)
  }
  let at = 0
  // Each file as the agent reads it: a quoted path is one mention, a sentence's punctuation after a bare one is text.
  for (const f of mentionsIn(rest)) {
    if (f.start > at) parts.push({ kind: 'text', text: rest.slice(at, f.start) })
    parts.push({ kind: 'mention', text: rest.slice(f.start, f.end) })
    at = f.end
  }
  if (at < rest.length) parts.push({ kind: 'text', text: rest.slice(at) })
  return parts
}
