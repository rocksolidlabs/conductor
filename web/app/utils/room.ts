import { lengthWords, runSpan } from './crewWords'
import type { Room, RunTook } from './protocol'
import type { RunInfo } from '~/composables/useSessions'

/** The event's data, null for anything else. */
export function asRoom(v: unknown): Room | null {
  const r = v as Room | null
  return r && [r.crews, r.line].every(Array.isArray) && [r.memoryBytes, r.diskBytes, r.leftBytes, r.packagesBytes, r.waiting].every(Number.isFinite) ? r : null
}

/** A size, rounded down: "42 GB", "9.9 GB", "820 MB" (1024 of one make the next, as `df -h` counts). */
export function sizeWords(bytes: number): string {
  const gb = bytes / 2 ** 30
  return gb < 1 ? `${Math.floor(gb * 1024)} MB` : `${gb < 10 ? Math.floor(gb * 10) / 10 : Math.floor(gb)} GB`
}

/** "11 GB disk, 42 GB RAM", without one that is not known. */
export function diskAndMemory(disk: number | null, memory: number | null): string {
  return [disk !== null && `${sizeWords(disk)} disk`, memory !== null && `${sizeWords(memory)} RAM`].filter((w) => w).join(', ')
}

const tokens = new Intl.NumberFormat('en', { notation: 'compact', maximumFractionDigits: 1 })

/**
 * What runs that ended took together, a ticket's or one alone: "took 1 h 12 min, 32 min of processor, 1.2 GB RAM, 3.1 GB disk, 45.3M
 * tokens in, 120K out"; '' while none of them has ended with a count. The memory is the most of any one of them, the rest their sum.
 * "took at least" with one the server's end cut off: what ran then was not counted, and nobody knows when it was.
 */
export function usedWords(runs: ReadonlyArray<RunInfo | null | undefined>, now = Date.now()): string {
  const ended = runs.filter((r): r is RunInfo & { took: RunTook } => !!r?.took && (!!r.stoppedAt || !!r.outcome || r.state === 'finished' || r.state === 'interrupted'))
  if (!ended.length) return ''
  const sum = (f: (t: RunTook) => number | undefined) => ended.reduce((n, r) => n + (f(r.took) ?? 0), 0)
  const memory = Math.max(...ended.map((r) => r.took.memoryBytes ?? 0))
  const [disk, read, wrote, uncounted] = [sum((t) => t.diskBytes), sum((t) => t.tokensIn), sum((t) => t.tokensOut), sum((t) => t.uncounted)]
  const sessions = `${uncounted} ${uncounted === 1 ? 'session' : 'sessions'}`
  const whole = ended.filter((r) => r.state !== 'interrupted')
  const words = [
    whole.length && lengthWords(whole.reduce((ms, r) => ms + runSpan(r, false, now), 0)),
    `${lengthWords(sum((t) => t.cpuSeconds) * 1000)} of processor`,
    memory && `${sizeWords(memory)} RAM`,
    disk && `${sizeWords(disk)} disk`,
    read + wrote > 0 && `${tokens.format(read)} tokens in, ${tokens.format(wrote)} out`,
    uncounted && (read + wrote > 0 ? `without ${sessions}` : `the tokens of ${sessions} not known`),
  ]
  return `took ${whole.length < ended.length ? 'at least ' : ''}${words.filter((w) => w).join(', ')}`
}
