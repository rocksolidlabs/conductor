import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { computed, nextTick, ref, watch, type Ref } from 'vue'
import { ApiError } from './useApi'
import { decisionsLive } from './useDecisions'
import { inboxLive } from './useInbox'
import type { RunInfo } from './useSessions'
import { useAttention, useAttentionStore } from './useAttention'

// The events stream has one owner, whichever page asked for it (#1413): Try now from another caller ends the stream before and leaves
// one open, and what the stores say of a read that failed while the connection is away is the bar's. fetch and the app's other
// composables are stubbed; the owner's clock and timers are proved apart (utils/eventsLink.test.ts).
interface Stream {
  signal: AbortSignal
  answer: () => void
  /** Answers with another reply than the stream. */
  reply: (res: Response) => void
  /** Says more once it has answered. */
  say: (text: string) => void
  end: () => void
}
const streams: Stream[] = []
const list = vi.fn()
const token = ref('workbench-token')
const gated = ref(false)

beforeEach(() => {
  streams.length = 0
  list.mockReset().mockResolvedValue([])
  token.value = 'workbench-token'
  gated.value = false
  const state = new Map<string, Ref<unknown>>()
  vi.stubGlobal('useState', (key: string, init: () => unknown) => {
    if (!state.has(key)) state.set(key, ref(init()))
    return state.get(key)
  })
  vi.stubGlobal('computed', computed)
  vi.stubGlobal('watch', watch)
  vi.stubGlobal('useWorkbenchToken', () => ({ token, gated, answered: () => {} }))
  vi.stubGlobal('useApiBase', () => ({ httpBase: ref('http://api.test') }))
  vi.stubGlobal('useSessions', () => ({ list, listRuns: async () => [], getRun: async () => null }))
  vi.stubGlobal('useEvents', () => ({ routes: ref({}), retain: () => {}, settle: () => {}, reset: () => {}, onEvent: () => () => {} }))
  vi.stubGlobal('useChatUnread', () => ({}))
  vi.stubGlobal('useLine', () => ({}))
  vi.stubGlobal('useLinkOpens', () => ({}))
  vi.stubGlobal('localStorage', { getItem: () => null, setItem: () => {} })
  vi.stubGlobal('window', globalThis)
  vi.stubGlobal('document', { visibilityState: 'visible' })
  vi.stubGlobal(
    'fetch',
    vi.fn(
      (_url: string, init: RequestInit) =>
        new Promise<Response>((resolve, reject) => {
          const signal = init.signal!
          signal.addEventListener('abort', () => reject(new DOMException('aborted', 'AbortError')))
          let body!: ReadableStreamDefaultController<Uint8Array>
          streams.push({
            signal,
            answer: () => {
              resolve(new Response(new ReadableStream({ start: (c) => void (body = c) }), { status: 200, headers: { 'content-type': 'text/event-stream' } }))
              body.enqueue(new TextEncoder().encode('event: snapshot\ndata: []\n\n'))
            },
            reply: resolve,
            say: (text) => body.enqueue(new TextEncoder().encode(text)),
            end: () => body.close(),
          })
        }),
    ),
  )
})
afterEach(() => {
  useAttention().stop()
  vi.unstubAllGlobals()
})

const open = () => streams.filter((s) => !s.signal.aborted).length

describe("the app's one events stream", () => {
  it('Try now from a second caller ends the first stream, and one is open after', async () => {
    const first = useAttention()
    first.start()
    expect(open()).toBe(1)
    const second = useAttention()
    second.start()
    expect(streams, 'started once').toHaveLength(1)
    second.tryNow()
    expect(streams).toHaveLength(2)
    expect([streams[0]!.signal.aborted, open()]).toEqual([true, 1])
    expect(first.trying.value).toBe(true)
    streams[1]!.answer()
    await vi.waitFor(() => expect(first.connected.value).toBe(true))
    expect([first.trying.value, open()]).toEqual([false, 1])
  })

  it("says of a crew's session that its agent rests for as long as its run says so, to every page", async () => {
    vi.resetModules() // the runs' store is one for the app's life, with the version of the page that made it
    const live = (await import('./useAttention')).useAttention()
    try {
      live.start()
      streams[0]!.answer()
      const of = (id: string) => ({ id, name: id, status: 'running', createdAt: '2027-01-01T12:00:00Z', turns: true, attention: { state: '', source: 'input' }, crew: { runId: 'r1', crewId: 'c', member: id } })
      streams[0]!.say(`event: snapshot\ndata: ${JSON.stringify([of('s1'), of('s2')])}\n\n`)
      await vi.waitFor(() => expect(live.sessions.value).toHaveLength(2))
      const resting = () => live.sessions.value.filter((s) => s.rests).map((s) => s.id)
      const run = (waits?: string) => ({ id: 'r1', startedAt: '2027-01-01T12:00:00Z', members: [], log: [], tasks: [{ id: 'build', member: 's1', state: 'running', attempts: 1, attempt: { n: 1, state: 'running', sessionId: 's1' }, waits }] }) as unknown as RunInfo
      expect(resting()).toEqual([])
      const list = live.sessions.value
      live.applyRun(run())
      expect(live.sessions.value, 'a run that says nothing of it makes no list anew: what waits on the list keeps its time').toBe(list)
      live.applyRun(run('s1 ended its turn without a result'))
      expect(resting()).toEqual(['s1'])
      live.applyRun(run())
      expect(resting()).toEqual([])
    } finally {
      live.stop()
    }
  })

  it('keeps what the machine has left as last told, through a drop too', async () => {
    const live = useAttention()
    live.start()
    expect(live.room.value).toBeNull()
    streams[0]!.answer()
    const room = { diskFreeBytes: 9 * 2 ** 30, diskTotalBytes: null, memoryAvailableBytes: null, memoryTotalBytes: null, low: '9 GB of disk free, less than 10 GB', crews: [], memoryBytes: 0, diskBytes: 5, leftBytes: 5, packagesBytes: 0, line: [], waiting: 0 }
    streams[0]!.say(`event: room\ndata: ${JSON.stringify(room)}\n\n`)
    await vi.waitFor(() => expect(live.room.value).toEqual(room))
    streams[0]!.end()
    await vi.waitFor(() => expect(live.connected.value).toBe(false))
    expect(live.room.value).toEqual(room)
  })

  it('a drop leaves no error over what was read; before anything was read, and with another token, it does', async () => {
    const live = useAttention()
    live.start()
    list.mockRejectedValue(new Error('Cannot reach the server'))
    streams[0]!.answer()
    await vi.waitFor(() => expect(live.loaded.value).toBe(true))
    streams[0]!.end()
    await vi.waitFor(() => expect(list).toHaveBeenCalled())
    await new Promise((r) => setTimeout(r, 0))
    expect([live.connected.value, live.error.value]).toEqual([false, ''])
    expect([decisionsLive().away(), inboxLive().away()]).toEqual([true, true])
    token.value = 'another-token'
    await nextTick()
    await live.refresh()
    expect(live.error.value).toBe('Cannot reach the server')
    expect(decisionsLive().away()).toBe(false)
  })

  it('a drop asks no page to read again while the server is not reached; one that answers beside a stream that is down does', async () => {
    const live = useAttention()
    live.start()
    streams[0]!.answer()
    await vi.waitFor(() => expect(live.loaded.value).toBe(true))
    const told = vi.fn()
    const stop = decisionsLive().subscribe(told)
    list.mockRejectedValue(new ApiError(0, 'network', 'Cannot reach the server'))
    streams[0]!.end()
    await vi.waitFor(() => expect(list).toHaveBeenCalledTimes(1))
    await new Promise((r) => setTimeout(r, 0))
    expect(told).not.toHaveBeenCalled()
    list.mockResolvedValue([])
    live.tryNow()
    streams.at(-1)!.reply(new Response('', { status: 502 }))
    await vi.waitFor(() => expect(told).toHaveBeenCalledWith(null, false))
    stop()
  })

  it("what the server itself says to the list stays said, over the stream's own failures; a proxy's bare 502 is the bar's", async () => {
    const live = useAttention()
    live.start()
    streams[0]!.answer()
    await vi.waitFor(() => expect(live.loaded.value).toBe(true))
    const words = 'the credential could not be checked for now; try again'
    list.mockRejectedValue(new ApiError(503, 'not_checked', words))
    streams[0]!.end()
    await vi.waitFor(() => expect(live.error.value).toBe(words))
    const seen: string[] = []
    const stop = watch(live.error, (e) => seen.push(e), { flush: 'sync' })
    live.tryNow()
    streams.at(-1)!.reply(new Response(JSON.stringify({ error: { code: 'not_checked', message: words } }), { status: 503 }))
    await vi.waitFor(() => expect(list).toHaveBeenCalledTimes(2))
    await new Promise((r) => setTimeout(r, 0))
    stop()
    expect([live.error.value, seen]).toEqual([words, []])
    list.mockRejectedValue(new ApiError(502, 'http_error', 'Bad Gateway'))
    await live.refresh()
    expect(live.error.value).toBe('')
  })

  const page = () => new Response('<html>Sign in</html>', { status: 200, headers: { 'content-type': 'text/html' } })
  const moved = () => Object.defineProperty(new Response('', { status: 200, headers: { 'content-type': 'text/event-stream' } }), 'redirected', { value: true })
  for (const [what, reply] of [['an HTML page', page], ['a reply reached through a redirect', moved]] as const) {
    it(`${what} is a failed try, not the stream: the words stay`, async () => {
      const live = useAttention()
      live.start()
      streams[0]!.answer()
      await vi.waitFor(() => expect(live.loaded.value).toBe(true))
      list.mockRejectedValue(new Error('Cannot reach the server'))
      streams[0]!.end()
      await vi.waitFor(() => expect(list).toHaveBeenCalled())
      useAttentionStore().value.lost = 1
      live.tryNow()
      const asked = list.mock.calls.length
      let up = false
      const stop = watch(live.connected, (c) => (up ||= c), { flush: 'sync' })
      streams.at(-1)!.reply(reply())
      await vi.waitFor(() => expect(list.mock.calls.length).toBeGreaterThan(asked))
      stop()
      expect(up).toBe(false)
    })
  }

  it("before anything was read a lost connection is the page's to say; its Try again, once the list is read, tries the stream at once", async () => {
    vi.useFakeTimers()
    try {
      const live = useAttention()
      list.mockRejectedValue(new ApiError(0, 'network', 'Cannot reach the server'))
      live.start()
      for (let i = 0; i < 8; i++) {
        if (!streams.at(-1)!.signal.aborted) streams.at(-1)!.reply(new Response('', { status: 502 }))
        await vi.advanceTimersByTimeAsync(1000)
      }
      expect(useAttentionStore().value.lost, 'the connection is lost').not.toBeNull()
      expect([live.lost.value, live.error.value !== '']).toEqual([null, true])
      list.mockResolvedValue([])
      const before = streams.length
      const said: unknown[] = []
      const stop = watch(live.lost, (l) => said.push(l), { flush: 'sync' })
      await live.refresh()
      expect([streams.length, live.error.value, live.lost.value]).toEqual([before + 1, '', null])
      // Read before, the same press wakes a stream that waits.
      streams.at(-1)!.reply(new Response('', { status: 502 }))
      await vi.advanceTimersByTimeAsync(0)
      await live.refresh()
      expect(streams).toHaveLength(before + 2)
      stop()
      expect(said).toEqual([])
    } finally {
      vi.useRealTimers()
    }
  })

  it('the page to connect ends the stream and opens none', async () => {
    const live = useAttention()
    live.start()
    gated.value = true
    await nextTick()
    expect([streams.length, open()]).toEqual([1, 0])
    live.tryNow()
    expect(streams).toHaveLength(1)
    gated.value = false
    await nextTick()
    expect([streams.length, open()]).toEqual([2, 1])
  })
})
