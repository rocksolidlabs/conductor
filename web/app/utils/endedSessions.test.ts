import { afterEach, describe, expect, it, vi } from 'vitest'
import type { SessionSummary } from './history'
import { EndedReads, listedKey, withListedEnds } from './endedSessions'
import { ApiError } from '~/composables/useApi'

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

/** A read the test answers, fails or holds: each request's signal kept, and how many are open at once. */
function reads(o: ConstructorParameters<typeof EndedReads>[2] = {}) {
  const sent: Array<{ signal: AbortSignal } & ReturnType<typeof held<SessionSummary[]>>> = []
  const applied: string[][] = []
  let open = 0
  let most = 0
  const r = new EndedReads(
    (signal) => {
      const h = held<SessionSummary[]>()
      open++
      most = Math.max(most, open)
      const end = () => (open = Math.max(0, open - 1))
      signal.addEventListener('abort', end, { once: true })
      h.p.then(end, end)
      sent.push({ signal, ...h })
      return h.p
    },
    (got) => applied.push(got.map((x) => x.id)),
    o,
  )
  return { r, sent, applied, most: () => most }
}

describe('EndedReads', () => {
  it('keeps one read in flight and one queued: a burst of changes is two reads, the last answer applied', async () => {
    const { r, sent, applied } = reads()
    const first = r.changed()
    void r.changed()
    void r.changed()
    const last = r.changed()
    expect(sent).toHaveLength(1)
    sent[0]!.ok([record('a')])
    await vi.waitFor(() => expect(sent).toHaveLength(2))
    sent[1]!.ok([record('a'), record('b')])
    await Promise.all([first, last])
    expect(r.reads).toBe(2)
    expect(applied).toEqual([['a'], ['a', 'b']])
  })

  // S2: a read past its bound is ended, and the next starts only once it has: one request open at any moment.
  it('aborts a read held past its bound, and starts the next only after it: never two requests open', async () => {
    vi.useFakeTimers()
    const { r, sent, most } = reads({ waitMs: 1000 })
    r.show()
    const hung = r.changed()
    void r.changed()
    await vi.advanceTimersByTimeAsync(999)
    expect(sent[0]!.signal.aborted).toBe(false)
    expect(sent).toHaveLength(1)
    await vi.advanceTimersByTimeAsync(1)
    expect(sent[0]!.signal.aborted).toBe(true)
    await vi.waitFor(() => expect(sent).toHaveLength(2))
    sent[1]!.ok([record('a')])
    await hung
    expect(most()).toBe(1)
    expect(r.open).toBe(0)
  })

  // S1: a read that fails is asked again, backing off to a cap, and the rows of the last answer stay meanwhile.
  it('asks a failed read again after 1 s, doubling up to 30 s, the last answer kept on screen, until a read answers', async () => {
    vi.useFakeTimers()
    const { r, sent, applied } = reads()
    r.show()
    void r.changed()
    sent[0]!.ok([record('a')])
    await vi.waitFor(() => expect(applied).toEqual([['a']]))
    void r.changed()
    sent[1]!.fail(new Error('connection lost'))
    await vi.advanceTimersByTimeAsync(0)
    // Nothing applied for the failure: the rows of the last answer stay.
    expect(applied).toEqual([['a']])
    const waits: number[] = []
    for (let i = 2; i < 9; i++) {
      let waited = 0
      while (sent.length <= i) {
        await vi.advanceTimersByTimeAsync(1000)
        waited += 1000
      }
      waits.push(waited)
      sent[i]!.fail(new Error('connection lost'))
      await vi.advanceTimersByTimeAsync(0)
    }
    expect(waits).toEqual([1000, 2000, 4000, 8000, 16000, 30000, 30000])
    expect(applied).toEqual([['a']])
    // One answers: applied, and the chain ends there.
    await vi.advanceTimersByTimeAsync(30000)
    sent[9]!.ok([record('a'), record('b')])
    await vi.advanceTimersByTimeAsync(0)
    expect(applied).toEqual([['a'], ['a', 'b']])
    await vi.advanceTimersByTimeAsync(120_000)
    expect(sent).toHaveLength(10)
  })

  it('ends the chain at a reset, and when no place shows the list; a place showing it again reads at once', async () => {
    vi.useFakeTimers()
    const { r, sent, applied } = reads()
    const gone = r.show()
    void r.changed()
    sent[0]!.fail(new Error('connection lost'))
    await vi.advanceTimersByTimeAsync(0)
    r.reset()
    await vi.advanceTimersByTimeAsync(120_000)
    expect(sent).toHaveLength(1)
    expect(applied).toEqual([[]])
    void r.changed()
    sent[1]!.fail(new Error('connection lost'))
    await vi.advanceTimersByTimeAsync(0)
    gone()
    await vi.advanceTimersByTimeAsync(120_000)
    expect(sent).toHaveLength(2)
    r.show()
    expect(sent).toHaveLength(3)
  })

  it('takes a server that keeps no history as an answer: nothing offered, nothing asked again', async () => {
    vi.useFakeTimers()
    const { r, sent, applied } = reads()
    r.show()
    void r.changed()
    sent[0]!.ok([record('a')])
    await vi.advanceTimersByTimeAsync(0)
    void r.changed()
    sent[1]!.fail(new ApiError(404, 'history_unavailable', 'this server keeps no history'))
    await vi.advanceTimersByTimeAsync(0)
    expect(applied).toEqual([['a'], []])
    await vi.advanceTimersByTimeAsync(120_000)
    expect(sent).toHaveLength(2)
  })

  it('sends nothing while no token is held', async () => {
    let ready = false
    const { r, sent } = reads({ ready: () => ready })
    await r.changed()
    expect(sent).toHaveLength(0)
    ready = true
    void r.changed()
    expect(sent).toHaveLength(1)
  })

  // T1: a record forgotten leaves at once, and no read sent before its delete brings it back.
  it('applies the answer of a read sent before a delete without the forgotten record', async () => {
    const { r, sent, applied } = reads()
    r.show()
    void r.changed()
    sent[0]!.ok([record('a'), record('b')])
    await vi.waitFor(() => expect(applied).toEqual([['a', 'b']]))
    // A read sent before the delete, held.
    void r.changed()
    r.forget('a')
    // Off at once, with no read answered.
    expect(applied.at(-1)).toEqual(['b'])
    sent[1]!.ok([record('a'), record('b'), record('c')])
    await vi.waitFor(() => expect(applied).toHaveLength(3))
    expect(applied.at(-1)).toEqual(['b', 'c'])
  })

  it('keeps a forgotten record off through a chain of failed reads, the other rows kept', async () => {
    vi.useFakeTimers()
    const { r, sent, applied } = reads()
    r.show()
    void r.changed()
    sent[0]!.ok([record('a'), record('b')])
    await vi.advanceTimersByTimeAsync(0)
    r.forget('a')
    void r.changed()
    sent[1]!.fail(new Error('connection lost'))
    await vi.advanceTimersByTimeAsync(1000)
    sent[2]!.fail(new Error('connection lost'))
    await vi.advanceTimersByTimeAsync(0)
    expect(sent).toHaveLength(3)
    expect(applied).toEqual([['a', 'b'], ['b']])
  })

  it("applies a read sent after the delete as the server's word, and keeps the id no longer", async () => {
    const { r, sent, applied } = reads()
    r.show()
    void r.changed()
    sent[0]!.ok([record('a'), record('b')])
    await vi.waitFor(() => expect(applied).toHaveLength(1))
    r.forget('a')
    expect(r.forgottenKept).toBe(1)
    void r.changed()
    // The server still lists it (another tab made it again, say): its word stands.
    sent[1]!.ok([record('a'), record('b')])
    await vi.waitFor(() => expect(applied).toHaveLength(3))
    expect(applied.at(-1)).toEqual(['a', 'b'])
    expect(r.forgottenKept).toBe(0)
  })

  it('forgets the forgotten ids at a reset', () => {
    const { r } = reads()
    r.forget('a')
    r.reset()
    expect(r.forgottenKept).toBe(0)
  })

  it('aborts the read under way at a reset and drops what it brings back', async () => {
    const { r, sent, applied } = reads()
    const before = r.changed()
    r.reset()
    expect(sent[0]!.signal.aborted).toBe(true)
    sent[0]!.ok([record('old-token')])
    await before
    expect(applied).toEqual([[]])
  })
})
