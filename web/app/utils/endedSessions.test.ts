import { afterEach, describe, expect, it, vi } from 'vitest'
import type { SessionSummary } from './history'
import { EndedReads, listedKey, withListedEnds } from './endedSessions'

// #1213: the one read of the ended sessions that the start screen and the sidebar's Exited share: read again only when what the
// server lists changes the list, one read in flight and one queued, each bounded, a reset dropping what an older read brings back.

const record = (id: string, over: Partial<SessionSummary> = {}): SessionSummary => ({
  id,
  name: id,
  kind: 'session',
  agent: { id: 'claude', session: { id: `c-${id}`, resumable: true } },
  host: { name: 'studio' },
  cwd: '/home/ada/code/shop-api',
  startedAt: '2026-11-30T08:00:00Z',
  ...over,
})

function held<T>() {
  let ok!: (v: T) => void
  let fail!: (e: unknown) => void
  const p = new Promise<T>((resolve, reject) => {
    ok = resolve
    fail = reject
  })
  return { p, ok, fail }
}

afterEach(() => vi.useRealTimers())

describe('listedKey', () => {
  const s = (over: Partial<{ id: string; agentId: string; status: string; agentSession: { id: string }; resumedFrom: string }>) => ({ id: 'a', agentId: 'claude', status: 'running', ...over })

  it('changes with a start, an end, a session leaving and a conversation taken up; not with the order', () => {
    const base = listedKey([s({ id: 'a' }), s({ id: 'b' })])
    expect(listedKey([s({ id: 'b' }), s({ id: 'a' })])).toBe(base)
    expect(listedKey([s({ id: 'a' }), s({ id: 'b' }), s({ id: 'c' })])).not.toBe(base)
    expect(listedKey([s({ id: 'a' }), s({ id: 'b', status: 'stopped' })])).not.toBe(base)
    expect(listedKey([s({ id: 'a' })])).not.toBe(base)
    expect(listedKey([s({ id: 'a' }), s({ id: 'b', agentSession: { id: 'c-1' } })])).not.toBe(base)
    expect(listedKey([s({ id: 'a' }), s({ id: 'b', resumedFrom: 'x' })])).not.toBe(base)
    // Exited and stopped are one: both ended. Starting and running are one: neither has.
    expect(listedKey([s({ status: 'exited' })])).toBe(listedKey([s({ status: 'stopped' })]))
    expect(listedKey([s({ status: 'starting' })])).toBe(listedKey([s({ status: 'running' })]))
  })
})

describe('withListedEnds', () => {
  it("gives a record the end the server's list told, where the record has none yet", () => {
    const ends = new Map([['a', '2026-11-30T11:55:00Z']])
    const [a, b, c] = withListedEnds([record('a'), record('b'), record('c', { lostAt: '2026-11-30T09:00:00Z' })], ends)
    expect(a!.endedAt).toBe('2026-11-30T11:55:00Z')
    expect(b!.endedAt).toBeUndefined()
    expect(c!.endedAt).toBeUndefined()
    // A record's own end stands.
    expect(withListedEnds([record('a', { endedAt: '2026-11-30T11:54:00Z' })], ends)[0]!.endedAt).toBe('2026-11-30T11:54:00Z')
  })
})

describe('EndedReads', () => {
  it('keeps one read in flight and one queued: a burst of changes is two reads, the last answer applied', async () => {
    const replies: Array<ReturnType<typeof held<SessionSummary[]>>> = []
    const applied: string[][] = []
    const reads = new EndedReads(
      () => {
        const h = held<SessionSummary[]>()
        replies.push(h)
        return h.p
      },
      (got) => applied.push(got.map((r) => r.id)),
    )
    const first = reads.changed()
    void reads.changed()
    void reads.changed()
    const last = reads.changed()
    expect(replies).toHaveLength(1)
    replies[0]!.ok([record('a')])
    await vi.waitFor(() => expect(replies).toHaveLength(2))
    replies[1]!.ok([record('a'), record('b')])
    await Promise.all([first, last])
    expect(reads.reads).toBe(2)
    expect(applied).toEqual([['a'], ['a', 'b']])
  })

  it('gives up on a read past its wait and offers nothing, and reads again after', async () => {
    vi.useFakeTimers()
    const applied: string[][] = []
    let calls = 0
    const reads = new EndedReads(
      () => {
        calls++
        return calls === 1 ? new Promise<SessionSummary[]>(() => {}) : Promise.resolve([record('a')])
      },
      (got) => applied.push(got.map((r) => r.id)),
      1000,
    )
    const hung = reads.changed()
    await vi.advanceTimersByTimeAsync(1000)
    await hung
    expect(applied).toEqual([[]])
    await reads.changed()
    expect(applied).toEqual([[], ['a']])
  })

  it('offers nothing for a read that fails (a history that is off)', async () => {
    const applied: string[][] = []
    const reads = new EndedReads(() => Promise.reject(new Error('history is off')), (got) => applied.push(got.map((r) => r.id)))
    await reads.changed()
    expect(applied).toEqual([[]])
  })

  it('drops what a read sent before a reset brings back', async () => {
    const h = held<SessionSummary[]>()
    const applied: string[][] = []
    const reads = new EndedReads(() => h.p, (got) => applied.push(got.map((r) => r.id)))
    const before = reads.changed()
    reads.reset()
    h.ok([record('old-token')])
    await before
    expect(applied).toEqual([[]])
  })
})
