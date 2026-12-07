import type { SessionWay } from './protocol'

// The Launch agent dialog's Run as: Terminal | Chat (issue 1174). A launch as a chat starts in its terminal and moves to Chat by
// itself at the first moment the move can be made (docs/protocol.md, Moving between ways); the dialog shows the choice alone, offers
// it only for an agent whose catalog entry has a protocol, in the order and shape of the header's switch (WaySwitch.vue), and
// remembers the side each agent was last launched with in this browser.

/** The two sides, in the header switch's order. */
export const RUN_AS_SIDES: ReadonlyArray<{ way: SessionWay; label: string }> = [
  { way: 'terminal', label: 'Terminal' },
  { way: 'protocol', label: 'Chat' },
]

/** Whether the dialog offers Run as for an agent: one whose catalog entry has a protocol (`AgentInfo.protocol`). */
export function offersRunAs(agent: { protocol?: { name?: string } } | null | undefined): boolean {
  return !!agent?.protocol?.name
}

/** The side an arrow key moves the choice to from `current`, or null for a key that moves nothing (two sides: every arrow is the other). */
export function sideForKey(current: SessionWay, key: string): SessionWay | null {
  switch (key) {
    case 'ArrowLeft':
    case 'ArrowUp':
    case 'ArrowRight':
    case 'ArrowDown':
      return current === 'terminal' ? 'protocol' : 'terminal'
    case 'Home':
      return 'terminal'
    case 'End':
      return 'protocol'
  }
  return null
}

/** Where this browser keeps the side each agent was last launched with: `{agentId: way}`, a per-viewer convenience. */
export const RUN_AS_KEY = 'conductor.launch.runAs'
/** At most this many agents are kept; the oldest written goes first. */
export const RUN_AS_KEPT = 64

function readAll(storage: Pick<Storage, 'getItem'> | null): Array<[string, SessionWay]> {
  try {
    const v = JSON.parse(storage?.getItem(RUN_AS_KEY) ?? '{}') as unknown
    if (!v || typeof v !== 'object' || Array.isArray(v)) return []
    return Object.entries(v as Record<string, unknown>).filter((e): e is [string, SessionWay] => e[1] === 'terminal' || e[1] === 'protocol')
  } catch {
    return []
  }
}

/** The side `agentId` was last launched with in this browser; `terminal` the first time, and whenever nothing can be read. */
export function readRunAs(storage: Pick<Storage, 'getItem'> | null, agentId: string): SessionWay {
  return readAll(storage).find(([id]) => id === agentId)?.[1] ?? 'terminal'
}

/** Keeps the side `agentId` was launched with: written at Launch alone. A browser that keeps nothing is told nothing. */
export function writeRunAs(storage: Pick<Storage, 'getItem' | 'setItem'> | null, agentId: string, way: SessionWay) {
  if (!agentId) return
  const kept = readAll(storage).filter(([id]) => id !== agentId)
  kept.push([agentId, way])
  try {
    storage?.setItem(RUN_AS_KEY, JSON.stringify(Object.fromEntries(kept.slice(-RUN_AS_KEPT))))
  } catch {
    // The browser may refuse storage; the next opening then starts at Terminal.
  }
}

/**
 * What a launch does with the dialog's task (`What should it do?`): sent with the launch as its first message (`message`), as every
 * launch has; or, for a launch as Chat (`way` protocol) of an agent whose catalog listing says it opens in Chat (`opensChat`, absent
 * from an older server and for an agent that cannot), withheld from the launch and kept as the session's first line (`firstLine`), which
 * the page sends as an ordinary chat line once the chat is ready. Nothing is inferred: without the listing's word the task goes as
 * today. An empty task is neither. `opens` says the session opens in Chat, task or none.
 */
export function launchTask(o: { takesMessage: boolean; message: string; way: SessionWay; opensChat?: boolean }): { message?: string; firstLine?: string; opens: boolean } {
  const opens = o.way === 'protocol' && o.opensChat === true
  if (!o.takesMessage || !o.message.trim()) return { opens }
  return opens ? { firstLine: o.message, opens } : { message: o.message, opens }
}

/**
 * The Launch dialog's task field as filled from a task a session left (usePendingLines' `takeLeft`): it is that task's, under the
 * credentials' era it came under, whatever has been typed into it since, until it is emptied (a launch empties it too). A change of
 * the window's credentials to another era empties the field.
 */
export class RecoveredField {
  private under: number | null = null

  /** A kept task was put into the field under `era`. */
  filled(era: number): void {
    this.under = era
  }

  /** The field was emptied (cleared, or launched): it holds nothing recovered. */
  emptied(): void {
    this.under = null
  }

  /** The credentials are now of `era`: true when the field must be emptied (it holds a kept task of another era); the mark goes. */
  changed(era: number): boolean {
    const clear = this.under !== null && this.under !== era
    this.under = null
    return clear
  }
}
