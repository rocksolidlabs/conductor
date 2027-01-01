/**
 * The line at the foot of the page (docs/design/system.md, Saying what happened, #1270): what no screen shows in place is said on
 * one row under the page being worked on, in place of toasts. This file is its store's rules, with no DOM and no clock of its own:
 * every step takes the time it happens at, so that a test drives a word's five seconds on a clock of its own. The row
 * (`MessageLine.vue`) and the function every caller holds (`useLine`) are thin over it.
 *
 * What a caller passes is what a toast took, field for field (`LineMessage`), and the class of a message is read from that shape,
 * never from a list:
 *   - a failure (`color` warning or error) stands at the row's left, amber, until it is dismissed or one of its own buttons is
 *     pressed; a newer one takes the left and the older waits under it;
 *   - a message with a button stands at the row's left until the next thing is said or one of its buttons is pressed;
 *   - a word (anything else) shows after what stands (at a dialog's and a phone's row's end) for five seconds (its `duration` when longer), time that does not run while
 *     the window is hidden, nor while the pointer rests on it.
 * Everything said is kept for Earlier, the last 50 of it, a failure not yet dismissed never leaving, except a Copy with no
 * description (`earlier: false`).
 */

/** The colours a caller passes, as a toast took them. */
export type LineColor = 'primary' | 'secondary' | 'success' | 'info' | 'warning' | 'error' | 'neutral'

/** A message's button, as a toast's action: what it is called, its mark, and what it does (a press, or a link's `to`). */
export interface LineAction {
  label: string
  icon?: string
  onClick?: (e?: Event) => unknown
  to?: string
  /** Not read: every button on the line is drawn alike (outline, neutral). Kept so that a toast's action moves unchanged. */
  color?: string
  variant?: string
  /**
   * The button acts on the page that said it (Preview in pane opens a tab in that page's editor): drawn only while that page stays
   * open. When the person leaves it, the message goes behind Earlier without it.
   */
  page?: boolean
}

/** What a caller says: a toast's fields, every one of them. */
export interface LineMessage {
  id?: string
  title?: string
  description?: string
  icon?: string
  color?: LineColor
  actions?: LineAction[]
  /** A word's time on the line, never under five seconds; not read for a failure or a message with a button. */
  duration?: number
  /** Not read. */
  ui?: unknown
  /** False for what Earlier does not list: a Copy with no description. */
  earlier?: boolean
}

export type LineKind = 'failure' | 'button' | 'word'

/** One thing said, as Earlier keeps it. */
export interface LineEntry {
  key: number
  id?: string
  kind: LineKind
  title: string
  description: string
  icon?: string
  color?: LineColor
  /** Its buttons: a page's own button goes once the page is left. Earlier draws none that only closes (earlierActions). */
  actions: LineAction[]
  /** When it was said (the later time, for the same failure said again). */
  at: number
  /** A failure dismissed, or one whose own button was pressed. */
  dismissed: boolean
  /** Whether Earlier lists it. */
  listed: boolean
}

/** The passing word. */
export interface LineWord {
  key: number
  title: string
  description: string
  icon?: string
  color?: LineColor
  /** How long it still shows once its time runs. */
  remaining: number
  /** When its time last started to run; null while it does not run. */
  since: number | null
}

/** What the live parts read: a failure's words into the alert part, anything else's into the status part. */
export interface LineSaid {
  part: 'alert' | 'status'
  text: string
  /** Counts every message said, the same one again too, so that a screen reader hears it again. */
  n: number
}

/** Why a word's time does not run: the window hidden (or under the connect page), or the pointer resting on the word. */
export type LinePause = 'hidden' | 'covered' | 'hover'

/** A word shows for this long at least (rule 5.3). */
export const WORD_MS = 5000
/** Earlier lists at most this many (rule 7.5). */
export const EARLIER_MAX = 50
/**
 * A message's words are kept to these lengths (UTF-16 units), cut at their end with an ellipsis as they are said: Earlier draws them
 * whole and keeps them until a reload, and how long a server's or an agent's words are is not the page's to trust.
 */
export const TITLE_MAX = 200
export const DESCRIPTION_MAX = 2000
/**
 * A far backstop on the failures waiting on the row at once, for memory alone: up to it no failure leaves before a person
 * dismisses it (rule 7.5); past it the oldest is let go, as nothing else bounds a loop of failing requests whose words differ each
 * time.
 */
export const FAILURES_MAX = 1000

/** `text` within `max` UTF-16 units: cut at its end with an ellipsis, never through a surrogate pair. */
export function keptWords(text: string, max: number): string {
  if (text.length <= max) return text
  let end = max - 1
  const last = text.charCodeAt(end - 1)
  if (last >= 0xd800 && last <= 0xdbff) end--
  return `${text.slice(0, end)}\u2026`
}

/**
 * The row's height, its 1 px hairline in it, all day: with a mouse 40 px as a page's bar (#1385) and 29 px as a dialog's
 * row; 44 px on a touch screen (`pointer: coarse`). The one place the answer lives; the rows
 * and the tests read it.
 */
export function lineRowHeight(coarse: boolean, bar = false): number {
  if (coarse) return 44
  return bar ? 40 : 29
}

/** A row narrower than this is the narrow form: Earlier is its mark alone, and a message shows one button (rule 8.5). */
export const NARROW_ROW_PX = 640

/**
 * From this width up the bar's presses (Earlier, Commands, Shortcuts) show their words; under it Earlier is its mark alone and the
 * others their key. It follows the room: the three with their words, what the machine has left and what the crews take (LineRoom, up
 * to 470 px), and a message with two buttons beside them, whose text keeps about 260 px. It grows when more comes to stand on the row. By
 * the row's width alone, never by what stands, so that nothing moves when something is said.
 */
export const BAR_WORDS_PX = 1370

/**
 * What the machine has left (up to 200 px) stands in a bar from this width, and what the crews take and have in line (270 px more) from the next: so
 * wide that a message with two buttons and a passing word keep their least widths beside them. A fact beside them (what is wrong with
 * the app now, an update) needs ROOM_FACT_PX more.
 */
export const ROOM_PX = 840
export const ROOM_CREWS_PX = 1150
export const ROOM_FACT_PX = 200

/**
 * A bar narrower than this has no room for a message beside what is wrong with the app now (the presses take some 150 px, the fact with
 * its button up to 295, a message with one button some 170): one of them stands alone (LineRow).
 */
export const FACT_ALONE_PX = 600
/** Beside the fact in a bar narrower than this a message shows its first button alone. */
export const FACT_ONE_BUTTON_PX = 760

/** A message's class, from its shape alone (section 5). */
export function lineKind(m: Pick<LineMessage, 'color' | 'actions'>): LineKind {
  if (m.color === 'warning' || m.color === 'error') return 'failure'
  if (m.actions && m.actions.length > 0) return 'button'
  return 'word'
}

/**
 * Whether a message with a button that stands on the line leaves it when the next thing is said, by that thing's class (rule 5.2,
 * the maintainers' open question 2: "until the next thing is said", a word too). The one place the answer lives.
 */
export function buttonGivesWayTo(next: LineKind): boolean {
  void next
  return true
}

/** A button with nothing to do but close (Later): it takes its message off the row and is not drawn in Earlier (rule 5.7). */
export function onlyCloses(a: LineAction): boolean {
  return !a.onClick && !a.to
}

/** A message's buttons as Earlier draws them: not one that only closes (rule 7.7). */
export function earlierActions(e: Pick<LineEntry, 'actions'>): LineAction[] {
  return e.actions.filter((a) => !onlyCloses(a))
}

/** A description's line breaks, on the row: " · " between its lines (rule 1.4). Earlier keeps the breaks. */
export function oneLine(text: string): string {
  return text
    .split(/\r?\n/)
    .map((l) => l.trim())
    .filter((l) => l.length > 0)
    .join(' · ')
}

/** A run of text cut into plain and evidence parts: a run without a space that starts with http://, https://, ~/ or / (rule 5.9). */
export function evidenceParts(text: string): Array<{ text: string; mono: boolean }> {
  const out: Array<{ text: string; mono: boolean }> = []
  const re = /(^|\s)((?:https?:\/\/|~\/|\/)\S*)/g
  let at = 0
  for (let m = re.exec(text); m; m = re.exec(text)) {
    const start = m.index + m[1]!.length
    if (start > at) out.push({ text: text.slice(at, start), mono: false })
    out.push({ text: m[2]!, mono: true })
    at = start + m[2]!.length
  }
  if (at < text.length) out.push({ text: text.slice(at), mono: false })
  return out
}

function words(title: string, description: string): string {
  return [title, description].filter((w) => w).join(' ')
}

/**
 * The line's store: what stands at the left, what waits under it, the passing word, and what Earlier lists. Plain: every change
 * takes the time it happens at, and nothing runs by itself; `deadline` says when the word's time ends, for its caller's timer.
 */
export class LineStore {
  /** Everything Earlier keeps, the oldest first; an entry not listed (a bare Copy) is never kept here. */
  entries: LineEntry[] = []
  /** The failures on the row, not yet dismissed: the last one stands at the left, the others wait under it. */
  failures: number[] = []
  /** A message with a button standing at the left (only while no failure does). */
  standing: number | null = null
  /** The passing word. */
  word: LineWord | null = null
  /** The last thing said, for the live parts. */
  said: LineSaid | null = null
  /** Why the word's time does not run now. */
  paused: LinePause[] = []
  private next = 1
  /** Counts what was said and never starts again, an emptying or not: the next thing said is always a new one to hear. */
  private saidCount = 0

  /** The entry by its key. */
  entry(key: number | null | undefined): LineEntry | undefined {
    return key == null ? undefined : this.entries.find((e) => e.key === key)
  }

  /** What stands at the row's left: the newest failure not yet dismissed, else a message with a button, else nothing. */
  get left(): LineEntry | undefined {
    const f = this.failures[this.failures.length - 1]
    return this.entry(f ?? this.standing)
  }

  /** What Earlier lists: the oldest first, the newest nearest the line; the message standing on the row now listed last (7.3, 7.4). */
  get earlier(): LineEntry[] {
    const listed = this.entries.filter((e) => e.listed)
    const left = this.left
    // One Earlier does not list (a late answer to the holder before) stands on the row alone.
    if (!left || !left.listed) return listed
    return [...listed.filter((e) => e !== left), left]
  }

  /** Says a message, at `now`; its entry's key. */
  add(m: LineMessage, now: number): number {
    if (m.id) this.drop(m.id)
    const kind = lineKind(m)
    const title = keptWords(m.title ?? '', TITLE_MAX)
    const description = keptWords(m.description ?? '', DESCRIPTION_MAX)
    if (kind === 'failure') {
      const same = this.failures.map((k) => this.entry(k)!).find((e) => e.title === title && e.description === description)
      if (same) {
        // The same failure again: one entry, with the later time; the row does not change, a screen reader hears it again.
        same.at = now
        this.entries = [...this.entries.filter((e) => e !== same), same]
        this.announce('alert', words(title, description))
        return same.key
      }
    }
    if (kind === 'word' && this.word && this.word.title === title && this.word.description === description) {
      // The same word again while it shows: one word, its time started again; nothing blinks.
      const w = this.word
      w.remaining = Math.max(WORD_MS, m.duration ?? WORD_MS)
      w.since = this.paused.length ? null : now
      const kept = this.entry(w.key)
      if (kept) {
        kept.at = now
        this.entries = [...this.entries.filter((e) => e !== kept), kept]
      }
      if (this.standing !== null && buttonGivesWayTo('word')) this.standing = null
      this.announce('status', words(title, description))
      return w.key
    }
    const key = this.next++
    const actions = [...(m.actions ?? [])]
    const entry: LineEntry = { key, id: m.id, kind, title, description, icon: m.icon, color: m.color, actions, at: now, dismissed: false, listed: m.earlier !== false }
    this.entries = [...this.entries, entry]
    if (kind === 'failure') {
      if (this.standing !== null && buttonGivesWayTo('failure')) this.standing = null
      this.failures = [...this.failures, key]
      // Past the backstop the oldest waiting failure is let go: the row and Earlier stay bounded whatever keeps failing.
      while (this.failures.length > FAILURES_MAX) {
        const oldest = this.entry(this.failures[0])
        if (oldest) oldest.dismissed = true
        this.failures = this.failures.slice(1)
      }
      this.prune()
      this.announce('alert', words(title, description))
      return key
    }
    if (kind === 'button') {
      if (this.failures.length > 0) {
        // While a failure stands: its title shows at the end for five seconds, without its button; it waits behind Earlier with
        // its button, and does not take the left later.
        this.showWord({ key, title, description: '', icon: m.icon, color: m.color }, WORD_MS, now)
      } else {
        // A newer message with a button takes the left; the older is behind Earlier.
        this.standing = key
      }
      this.prune()
      this.announce('status', words(title, description))
      return key
    }
    if (this.standing !== null && buttonGivesWayTo('word')) this.standing = null
    this.showWord({ key, title, description, icon: m.icon, color: m.color }, Math.max(WORD_MS, m.duration ?? WORD_MS), now)
    this.prune()
    this.announce('status', words(title, description))
    return key
  }

  /** Dismiss: a failure leaves the row; Earlier keeps it, dismissed. */
  dismiss(key: number): void {
    const e = this.entry(key)
    if (e && e.kind === 'failure') e.dismissed = true
    this.failures = this.failures.filter((k) => k !== key)
    if (this.standing === key) this.standing = null
    this.prune()
  }

  /** One of a message's own buttons was pressed (on the row or in Earlier): the message leaves the row, a failure dismissed. */
  pressed(key: number): void {
    this.dismiss(key)
  }

  /** Taking a message back by its id (a toast's remove): off the line, still behind Earlier. */
  remove(id: string): void {
    for (const e of this.entries.filter((x) => x.id === id)) this.dismiss(e.key)
    if (this.word && this.entryById(id)?.key === this.word.key) this.word = null
  }

  /** The page that said these messages was left: their page's own buttons go, and one that stands goes behind Earlier (6.4). */
  pageLeft(keys: readonly number[]): void {
    for (const key of keys) {
      const e = this.entry(key)
      if (!e) continue
      if (e.actions.some((a) => a.page)) e.actions = e.actions.filter((a) => !a.page)
      if (this.standing === key) this.standing = null
    }
    this.prune()
  }

  /** The window's credentials changed: what was said to one person is never shown to the next. Everything goes at once. */
  clear(): void {
    this.entries = []
    this.failures = []
    this.standing = null
    this.word = null
    this.said = null
  }

  /** A reason for the word's time not to run begins or ends, at `now`. */
  pause(reason: LinePause, on: boolean, now: number): void {
    const was = this.paused.length > 0
    this.paused = on ? (this.paused.includes(reason) ? this.paused : [...this.paused, reason]) : this.paused.filter((r) => r !== reason)
    const is = this.paused.length > 0
    const w = this.word
    if (!w || was === is) return
    if (is && w.since !== null) {
      w.remaining = Math.max(0, w.remaining - (now - w.since))
      w.since = null
    } else if (!is) {
      w.since = now
    }
  }

  /** When the word's time ends, while it runs; null otherwise. */
  deadline(): number | null {
    const w = this.word
    return w && w.since !== null ? w.since + w.remaining : null
  }

  /** The word leaves once its time has run out by `now`. */
  expire(now: number): void {
    const d = this.deadline()
    if (d !== null && now >= d) {
      this.word = null
      this.prune()
    }
  }

  private entryById(id: string): LineEntry | undefined {
    return this.entries.find((e) => e.id === id)
  }

  /** A message replaced by a later one with its id: it goes from the row and from Earlier, the later one taking its place. */
  private drop(id: string): void {
    const gone = this.entries.filter((e) => e.id === id).map((e) => e.key)
    if (gone.length === 0) return
    this.entries = this.entries.filter((e) => !gone.includes(e.key))
    this.failures = this.failures.filter((k) => !gone.includes(k))
    if (this.standing !== null && gone.includes(this.standing)) this.standing = null
    if (this.word && gone.includes(this.word.key)) this.word = null
  }

  private showWord(w: Omit<LineWord, 'remaining' | 'since'>, ms: number, now: number): void {
    this.word = { ...w, remaining: ms, since: this.paused.length ? null : now }
  }

  private announce(part: LineSaid['part'], text: string): void {
    this.said = { part, text, n: ++this.saidCount }
  }

  /** Kept for Earlier, the last 50: the oldest leaves first, a failure not yet dismissed never; one Earlier does not list, only while on the row. */
  private prune(): void {
    const onRow = new Set<number>([...this.failures, ...(this.standing !== null ? [this.standing] : []), ...(this.word ? [this.word.key] : [])])
    // A message Earlier does not list is kept only while it is on the row.
    this.entries = this.entries.filter((e) => e.listed || onRow.has(e.key))
    let over = this.entries.filter((e) => e.listed).length - EARLIER_MAX
    if (over <= 0) return
    this.entries = this.entries.filter((e) => {
      if (over > 0 && e.listed && !(e.kind === 'failure' && !e.dismissed)) {
        over--
        return false
      }
      return true
    })
  }
}
