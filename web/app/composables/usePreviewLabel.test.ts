import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import * as vue from 'vue'

// New tab for a preview that names its tree's secret (docs/plans/browser-evidence.md, "Run page and candidates"): its label read ahead
// as the pointer or the focus comes to the button, so the click opens the tab at once, within a click's leave to open one; a label it
// could not read is said. usePreviewOpen reads Nuxt's auto-imports as globals: each is stubbed.

let opened: string[]
let toasts: string[]
let answer: () => Promise<{ url: string }>
let asks: number
let changes: { value: number }

beforeEach(() => {
  opened = []
  toasts = []
  answer = async () => ({ url: 'http://127.0.0.1:41000/#token=s3cret' })
  asks = 0
  changes = { value: 0 }
  for (const k of ['ref', 'watch'] as const) vi.stubGlobal(k, vue[k])
  vi.stubGlobal('useApi', () => ({ request: () => (asks++, answer()) }))
  vi.stubGlobal('useWorkbenchToken', () => ({ changes }))
  vi.stubGlobal('useLine', () => ({ add: (t: { title: string; description?: string }) => toasts.push(`${t.title}: ${t.description ?? ''}`) }))
  vi.stubGlobal('window', { open: (u: string) => void opened.push(u) })
})
afterEach(() => vi.unstubAllGlobals())

const SECRET = 'http://127.0.0.1:41000/#token=${CONDUCTOR_TREE_SECRET}'

describe('usePreviewOpen', () => {
  it('opens at once, inside the click, a label read ahead', async () => {
    const { usePreviewOpen } = await import('./usePreviewLabel')
    const o = usePreviewOpen()
    const t = { run: 'r-12345678', task: 'build', attempt: 7 }
    o.prime(t, SECRET)
    await new Promise((r) => setTimeout(r, 0))
    // The click's own tick: nothing awaited before the tab is opened.
    void o.newTab(t, SECRET)
    expect(opened).toEqual(['http://127.0.0.1:41000/#token=s3cret'])
  })

  it('says so when the label could not be read, never silent', async () => {
    const { usePreviewOpen } = await import('./usePreviewLabel')
    answer = async () => {
      throw new Error('no preview is open')
    }
    await usePreviewOpen().newTab({ run: 'r-12345678', task: 'build', attempt: 8 }, SECRET)
    expect(opened).toEqual([])
    expect(toasts).toEqual(['The preview did not open: Its address could not be read: no preview is open'])
  })

  it('holds a label read ahead only for the token it was read under: a token forgotten or changed drops it', async () => {
    const { usePreviewOpen } = await import('./usePreviewLabel')
    const o = usePreviewOpen()
    const t = { run: 'r-12345678', task: 'build', attempt: 10 }
    o.prime(t, SECRET)
    await new Promise((r) => setTimeout(r, 0))
    expect(asks).toBe(1)
    // The token changes in the page (Forget token, another token): the address read under the earlier one is gone, and the
    // click reads the label again, under the token the page holds now.
    changes.value++
    answer = async () => ({ url: 'http://127.0.0.1:41000/#token=other' })
    await o.newTab(t, SECRET)
    expect(asks).toBe(2)
    expect(opened).toEqual(['http://127.0.0.1:41000/#token=other'])
  })

  it('does not ask again at every read ahead for a label that could not be read, and asks again at a click', async () => {
    const { usePreviewOpen } = await import('./usePreviewLabel')
    const o = usePreviewOpen()
    const t = { run: 'r-12345678', task: 'build', attempt: 11 }
    answer = async () => {
      throw new Error('no preview is open')
    }
    // A list that primes at each redraw: one ask, not one a redraw.
    for (let i = 0; i < 5; i++) {
      o.prime(t, SECRET)
      await new Promise((r) => setTimeout(r, 0))
    }
    expect(asks).toBe(1)
    // The person's own click asks again.
    answer = async () => ({ url: 'http://127.0.0.1:41000/#token=s3cret' })
    await o.newTab(t, SECRET)
    expect(asks).toBe(2)
    expect(opened).toEqual(['http://127.0.0.1:41000/#token=s3cret'])
  })

  it('opens a preview with no secret at its own address at once', async () => {
    const { usePreviewOpen } = await import('./usePreviewLabel')
    void usePreviewOpen().newTab({ run: 'r-12345678', task: 'build', attempt: 9 }, 'http://127.0.0.1:41000/')
    expect(opened).toEqual(['http://127.0.0.1:41000/'])
  })
})

// The app behind an attempt's preview runs only once somebody asks for it: opening its preview asks, once for each target, and the pane
// is told its state from the ask on.
describe("usePreviewLabel's app", () => {
  type App = { app?: string; appWhy?: string }
  /** A server that answers the label with \`now\` and starts the app at a POST: \`posts\` are the routes asked. */
  async function server(now: App, start: () => App | Promise<App> = () => ({ app: 'starting' })) {
    const s = { now, posts: [] as string[] }
    vi.stubGlobal('useApi', () => ({
      request: async (path: string, init?: { method?: string }) => {
        if (init?.method !== 'POST') return { url: 'http://127.0.0.1:41000/', ...s.now }
        s.posts.push(path)
        s.now = await start()
        return { app: s.now }
      },
    }))
    const { usePreviewLabel } = await import('./usePreviewLabel')
    const target = vue.ref({ run: 'r-12345678', task: 'build', attempt: 1 } as { run: string; task: string; attempt: number; seq?: number })
    const moves = vue.ref(0)
    const l = usePreviewLabel(
      () => target.value,
      () => moves.value,
    )
    const settle = () => new Promise((r) => setTimeout(r, 0))
    await settle()
    return { ...s, s, l, target, settle, move: async (to: App) => ((s.now = to), moves.value++, await settle()) }
  }
  const PATH = '/api/runs/r-12345678/tasks/build/attempts/1/app'

  it('is asked for once as the preview opens, and never again by itself', async () => {
    const { s, l, move } = await server({ app: 'stopped' })
    expect([s.posts, l.app.value, l.why.value]).toEqual([[PATH], 'starting', ''])
    await move({ app: 'running' })
    expect(l.app.value).toBe('running')
    // It ends by itself: said, with why, and started again by the person alone.
    await move({ app: 'stopped', appWhy: 'service web exited with 3' })
    expect([s.posts.length, l.app.value, l.why.value]).toEqual([1, 'stopped', 'service web exited with 3'])
    await l.startApp()
    expect([s.posts.length, l.app.value]).toEqual([2, 'starting'])
    l.stop()
  })

  it('that runs as the preview opens is not asked for, nor is it once it stops', async () => {
    const { s, l, move } = await server({ app: 'running' })
    await move({ app: 'stopped', appWhy: 'service web exited with 3' })
    expect([s.posts, l.app.value]).toEqual([[], 'stopped'])
    l.stop()
  })

  it("is asked for again for another attempt, and not for a candidate's checkout, whose services run with it", async () => {
    const { s, l, target, settle } = await server({ app: 'stopped' }, () => ({ app: 'stopped' }))
    target.value = { run: 'r-12345678', task: 'build', attempt: 2 }
    await settle()
    expect(s.posts).toEqual([PATH, PATH.replace('/1/', '/2/')])
    s.now = {}
    target.value = { run: 'r-12345678', task: 'build', attempt: 3, seq: 1 }
    await settle()
    expect([s.posts.length, l.app.value]).toEqual([2, undefined])
    l.stop()
  })

  it('is asked for as another attempt is chosen while the first ask is still out, and what comes of that one is not said there', async () => {
    const asks: { answer: (a: App) => void; refuse: (e: Error) => void }[] = []
    const { s, l, target, settle } = await server({ app: 'stopped' }, () => new Promise((answer, refuse) => asks.push({ answer, refuse })))
    target.value = { run: 'r-12345678', task: 'build', attempt: 2 }
    await settle()
    expect([s.posts, l.app.value]).toEqual([[PATH, PATH.replace('/1/', '/2/')], 'starting'])
    asks[0]!.refuse(new Error('the attempt has ended'))
    await settle()
    expect([l.app.value, l.why.value]).toEqual(['starting', ''])
    asks[1]!.answer({ app: 'running' })
    await settle()
    expect([s.posts.length, l.app.value]).toEqual([2, 'running'])
    l.stop()
  })

  it('that could not be asked for keeps its own reason, whatever another ask says later', async () => {
    const refuse: ((e: Error) => void)[] = []
    const { l, target, settle } = await server({ app: 'stopped' }, () => new Promise((_, no) => refuse.push(no)))
    target.value = { run: 'r-12345678', task: 'build', attempt: 2 }
    await settle()
    refuse[1]!(new Error('the second has ended'))
    await settle()
    refuse[0]!(new Error('the first has ended'))
    await settle()
    expect([l.app.value, l.why.value]).toEqual(['stopped', 'the second has ended'])
    l.stop()
  })

  it('that could not be asked for says so', async () => {
    const { l } = await server({ app: 'stopped' }, () => {
      throw new Error('the attempt has ended')
    })
    expect([l.app.value, l.why.value]).toEqual(['stopped', 'the attempt has ended'])
    l.stop()
  })
})
