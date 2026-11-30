import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import * as vue from 'vue'
import type { SessionInfo } from './useSessions'
import type { SessionSummary } from '~/utils/history'
// Imported with the file, not inside a test. Its auto-imports are globals read when it is called, stubbed below.
import { endedSessionsForTest, useEndedSessions } from './useEndedSessions'

// #1213: the one list the start screen and the sidebar's Exited draw. Two places share one state and one chain of reads; the app's
// stream of events connecting again reads the list once, whatever the sessions then are.

function held<T>() {
  let ok!: (v: T) => void
  let fail!: (e: unknown) => void
  const p = new Promise<T>((resolve, reject) => {
    ok = resolve
    fail = reject
  })
  return { p, ok, fail }
}

const record = (id: string): SessionSummary => ({
  id,
  name: id,
  kind: 'session',
  agent: { id: 'claude', session: { id: `c-${id}`, resumable: true } },
  host: { name: 'studio' },
  cwd: '/home/ada/code/shop-api',
  startedAt: '2026-11-30T08:00:00Z',
  endedAt: '2026-11-30T09:00:00Z',
})

let sent: Array<ReturnType<typeof held<SessionSummary[]>>>
let sessions: vue.Ref<SessionInfo[]>
let connected: vue.Ref<boolean>

beforeEach(() => {
  vi.useFakeTimers()
  sent = []
  sessions = vue.ref([])
  connected = vue.ref(true)
  const states = new Map<string, vue.Ref<unknown>>()
  vi.stubGlobal('computed', vue.computed)
  vi.stubGlobal('useState', (key: string, init: () => unknown) => {
    if (!states.has(key)) states.set(key, vue.ref(init()))
    return states.get(key)
  })
  vi.stubGlobal('useAttention', () => ({ sessions, connected }))
  vi.stubGlobal('useWorkbenchToken', () => ({ token: vue.ref('t') }))
  vi.stubGlobal('useHistory', () => ({
    sessions: () => {
      const h = held<SessionSummary[]>()
      sent.push(h)
      return h.p
    },
  }))
  endedSessionsForTest()
})
afterEach(() => {
  endedSessionsForTest()
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

describe('useEndedSessions', () => {
  it('gives two places one state and one chain of reads: a failure is asked again once, not once a place', async () => {
    const one = vue.effectScope()
    const two = vue.effectScope()
    const a = one.run(() => useEndedSessions())!
    const b = two.run(() => useEndedSessions())!
    expect(sent).toHaveLength(1)
    sent[0]!.ok([record('x')])
    await vi.advanceTimersByTimeAsync(0)
    expect(a.offer.value.rows.map((r) => r.id)).toEqual(['x'])
    expect(b.offer.value.rows.map((r) => r.id)).toEqual(['x'])
    // A failure: both keep the rows; one retry after a second, not two.
    void a.changed()
    sent[1]!.fail(new Error('connection lost'))
    await vi.advanceTimersByTimeAsync(0)
    expect(b.offer.value.rows.map((r) => r.id)).toEqual(['x'])
    await vi.advanceTimersByTimeAsync(1000)
    expect(sent).toHaveLength(3)
    sent[2]!.ok([record('x'), record('y')])
    await vi.advanceTimersByTimeAsync(0)
    expect(a.offer.value.rows.map((r) => r.id)).toEqual(['x', 'y'])
    one.stop()
    two.stop()
  })

  it('reads once when the stream connects again, the sessions unchanged', async () => {
    const scope = vue.effectScope()
    scope.run(() => useEndedSessions())
    sent[0]!.ok([record('x')])
    await vi.advanceTimersByTimeAsync(0)
    connected.value = false
    await vi.advanceTimersByTimeAsync(0)
    expect(sent).toHaveLength(1)
    connected.value = true
    await vi.advanceTimersByTimeAsync(0)
    expect(sent).toHaveLength(2)
    sent[1]!.ok([record('x')])
    await vi.advanceTimersByTimeAsync(60_000)
    expect(sent).toHaveLength(2)
    scope.stop()
  })
})
