import { readFileSync } from 'node:fs'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createRenderer, h, nextTick, ref, type Ref } from 'vue'
import type { AgentInfo, SessionInfo } from './useSessions'
import type { KeepAt, KeepReply } from './useDispatch'
import { ApiError } from './useApi'
import { useLaunchModal } from './useLaunchModal'
// Imported with the file, not inside a test. Its auto-imports are globals read when it is made, stubbed below.
import { provideNewWork, useNewWork, type NewWorkPage } from './useNewWork'

// What a launch knows, in one shared place (#1435): one instance for whoever shows it in a frame, each press telling the page it was made in and no
// other, and an answer that comes in a later opening touching nothing there. The app's functions are globals: each is stubbed, what the
// server is asked held until the test answers it.

type Held<T> = { args: unknown[]; answer: (v: T) => void; fail: (e: Error) => void }
/** A function whose every call is held in `calls` until the test answers it. */
function held<T>() {
  const calls: Held<T>[] = []
  const ask = (...args: unknown[]) => new Promise<T>((answer, fail) => calls.push({ args, answer, fail }))
  return { calls, ask }
}

const AGENTS = [
  { id: 'claude', name: 'Claude Code', command: ['claude'], allowArgs: true, firstMessage: true, adapter: 'claude-code' },
  { id: 'codex', name: 'Codex', command: ['codex'], allowArgs: true, firstMessage: true, adapter: 'claude-code' },
] as AgentInfo[]
type Catalog = { agents: AgentInfo[]; yoloDefault: boolean }
const catalogOf = (...ids: string[]): Catalog => ({ agents: AGENTS.filter((a) => ids.includes(a.id)), yoloDefault: false })
const made = (id: string) => ({ id, name: id, kind: 'server', status: 'running' }) as SessionInfo

let states: Map<string, Ref<unknown>>
let sessions: Ref<SessionInfo[]>
let changes: Ref<number>
let catalog: ReturnType<typeof held<Catalog>>
let create: ReturnType<typeof held<SessionInfo>>
let clone: ReturnType<typeof held<SessionInfo>>
let keeps: ReturnType<typeof held<KeepReply>>
let keepsAt: KeepAt
let place: 'start' | 'keep' | ''
let said: Array<{ title: string; actions: Array<{ label: string; to: string }> }>
let checked: string[]
let reads: { accounts: number; paths: number; last: number }

/** The server as the launch asks it. */
const sessionsStub = () => ({
  catalogInfo: catalog.ask,
  create: create.ask,
  clone: clone.ask,
  lastLaunch: async () => (reads.last++, place ? { v: 1, models: {}, place } : null),
  listPaths: async () => (reads.paths++, { dir: '/home/me' }),
  launchFolders: async () => ({ folders: [] as Array<{ path: string; name: string }> }),
  checkRoot: async (path: string) => (checked.push(path), { path: path || '/home/me', state: 'allowed', branch: 'main' }),
})

beforeEach(() => {
  states = new Map()
  sessions = ref([])
  changes = ref(0)
  catalog = held()
  create = held()
  clone = held()
  keeps = held()
  keepsAt = { folder: '/home/me', project: { key: 'CND', name: 'Conductor' } }
  said = []
  place = ''
  checked = []
  reads = { accounts: 0, paths: 0, last: 0 }
  const kept = new Map<string, string>()
  vi.stubGlobal('localStorage', { getItem: (k: string) => kept.get(k) ?? null, setItem: (k: string, v: string) => void kept.set(k, v) })
  vi.stubGlobal('useState', <T>(key: string, init: () => T) => {
    if (!states.has(key)) states.set(key, ref(init()))
    return states.get(key) as Ref<T>
  })
  vi.stubGlobal('useLaunchModal', useLaunchModal)
  vi.stubGlobal('useSessions', sessionsStub)
  vi.stubGlobal('useDispatchApi', () => ({ keepAt: async () => ({ ...keepsAt }), keep: keeps.ask }))
  vi.stubGlobal('useLine', () => ({ add: (m: (typeof said)[number]) => void said.push(m) }))
  vi.stubGlobal('useWorkbenchToken', () => ({ token: ref('t'), hasToken: ref(true), changes }))
  vi.stubGlobal('useAttention', () => ({ sessions }))
  vi.stubGlobal('useApiBase', () => ({ httpBase: ref('http://conductor.test') }))
  vi.stubGlobal('usePendingLines', () => ({ era: 0 }))
  vi.stubGlobal('useDesktop', () => ({ isDesktop: ref(false) }))
  vi.stubGlobal('useAccounts', () => ({ store: { load: async () => void reads.accounts++ }, doc: ref({ adapters: [{ adapter: 'claude-code', default: 'default' }], accounts: [] }), problem: ref('') }))
  vi.stubGlobal('useCapacity', () => ({ store: { watch: async () => {}, unwatch: () => {} }, entry: () => ({ view: null }) }))
})
afterEach(() => {
  for (const f of up) f.gone()
  vi.unstubAllGlobals()
})

// Vue's own renderer, drawing nothing: a frame's setup, what it gives to those inside it, and its end are the app's.
const { createApp } = createRenderer<object, object>({
  insert: () => {},
  remove: () => {},
  patchProp: () => {},
  createElement: () => ({}),
  createText: () => ({}),
  createComment: () => ({}),
  setText: () => {},
  setElementText: () => {},
  parentNode: () => null,
  nextSibling: () => null,
})
type Work = ReturnType<typeof useNewWork>
type Frame = { work: Work; beside: Work; gone: () => void }
const up = new Set<Frame>()
/** The app's frame put up, as layouts/default.vue: two inside it show the launch. */
function frame(): Frame {
  const inside: Work[] = []
  const Shows = { setup: () => (inside.push(useNewWork()), () => null) }
  const app = createApp({ setup: () => (provideNewWork(), () => h('div', [h(Shows), h(Shows)])) })
  app.mount({})
  const made: Frame = { work: inside[0]!, beside: inside[1]!, gone: () => up.delete(made) && app.unmount() }
  up.add(made)
  return made
}
/** The launch in the test's one frame. */
const here = (): Work => ([...up][0] ?? frame()).work

/** Everything the stubs answer by themselves has answered, and what follows from it is done. */
const settle = () => new Promise((r) => setTimeout(r, 0))

/** A page that shows the launch, with what it was told; its folder's check is held until the test answers it. */
function pageOf() {
  const told: string[] = []
  const check = held<boolean>()
  const page: NewWorkPage = {
    emit: (_, s) => void told.push(`launched ${s.id}`),
    holdFocus: () => (told.push('held'), () => void told.push('back')),
    folderReady: check.ask as () => Promise<boolean>,
    focusFolder: () => void told.push('folder'),
    folderLine: () => null,
    keepCursorAway: () => void told.push('cursor away'),
  }
  return { page, told, check }
}

/** A page that opens the launch, its catalog answered. */
async function opened(p?: Parameters<ReturnType<typeof useLaunchModal>['show']>[0], list = catalogOf('claude', 'codex')) {
  const work = here()
  useLaunchModal().show(p)
  await settle()
  catalog.calls.at(-1)!.answer(list)
  await settle()
  return work
}
async function closed() {
  useLaunchModal().open.value = false
  useLaunchModal().box.value = false
  await settle()
}
const SOURCE = { id: 'src', name: 'source', attempt: false, cwd: '/repo/src' }
const cloneOf = { agentId: 'claude', cwd: '/repo/src', args: '--verbose', argv: ['--verbose'], clone: SOURCE }

function type(work: Work) {
  Object.assign(work.state, { name: 'mine', cwd: '/repo/mine', args: '--fast' })
  work.message.value = 'Fix the tests.'
  work.model.value = 'opus'
}
const fields = (work: Work) => ({ ...work.state, message: work.message.value, model: work.model.value, error: work.error.value, refusal: work.folderRefusal.value, open: useLaunchModal().open.value || useLaunchModal().box.value })

describe('one place, whoever shows it', () => {
  it('gives every caller the same instance: words written through one are read through the other', async () => {
    const one = await opened()
    const other = [...up][0]!.beside
    expect(other).toBe(one)
    one.message.value = 'Fix the tests.'
    one.state.name = 'mine'
    expect([other.message.value, other.state.name]).toEqual(['Fix the tests.', 'mine'])
  })

  it('a press sends what stood there at the press, and tells the page it was made in alone', async () => {
    const work = await opened()
    const [a, b] = [pageOf(), pageOf()]
    type(work)
    const first = work.submit(a.page)
    Object.assign(work.state, { name: 'later', cwd: '/later', args: '--later' })
    work.message.value = 'Later.'
    a.check.calls[0]!.answer(true)
    await settle()
    expect(create.calls).toHaveLength(1)
    expect(create.calls[0]!.args[0]).toMatchObject({ agentId: 'claude', name: 'mine', cwd: '/repo/mine', args: ['--fast'], message: 'Fix the tests.', model: 'opus' })
    create.calls[0]!.answer(made('s1'))
    await first
    expect(a.told).toEqual(['held', 'launched s1'])
    expect(b.told).toEqual([])
    expect(b.check.calls).toHaveLength(0)

    // The other's press, a clone: its own page is told, never the one before.
    await opened(cloneOf)
    work.state.name = 'copy'
    const second = work.submit(b.page)
    b.check.calls[0]!.answer(true)
    await settle()
    clone.calls[0]!.answer(made('s2'))
    await second
    expect(b.told).toEqual(['held', 'launched s2'])
    expect(a.told).toEqual(['held', 'launched s1'])
  })

  it('reads nothing as it is made, and at each opening the agents, the accounts and the default folder', async () => {
    const asked = () => ({ catalog: catalog.calls.length, ...reads })
    here()
    await settle()
    expect(asked()).toEqual({ catalog: 0, accounts: 0, paths: 0, last: 0 })
    // The server's record of the last start: once, at the first opening that is not a clone's.
    await opened(cloneOf)
    expect(asked()).toEqual({ catalog: 1, accounts: 1, paths: 1, last: 0 })
    await closed()
    await opened()
    expect(asked()).toEqual({ catalog: 2, accounts: 2, paths: 2, last: 1 })
    await closed()
    await opened()
    expect(asked()).toEqual({ catalog: 3, accounts: 3, paths: 3, last: 1 })
  })
})

describe('an answer that comes in a later opening touches nothing in it', () => {
  it("closed during the folder's check: nothing is sent, and the next opening takes input", async () => {
    const work = await opened()
    const { page, told, check } = pageOf()
    const press = work.submit(page)
    expect(work.submitting.value).toBe(true)
    await closed()
    await opened()
    expect(work.submitting.value).toBe(false)
    type(work)
    const before = fields(work)
    check.calls[0]!.answer(false)
    await press
    expect(create.calls).toHaveLength(0)
    expect(told).toEqual(['held'])
    expect(work.submitting.value).toBe(false)
    expect(fields(work)).toEqual(before)
  })

  /** A press sent, the dialog closed and opened again for an ordinary launch, and typed in. */
  async function late(p?: Parameters<typeof opened>[0]) {
    const work = await opened(p)
    type(work)
    const { page, told, check } = pageOf()
    const press = work.submit(page)
    check.calls[0]!.answer(true)
    await settle()
    await closed()
    await opened()
    type(work)
    work.state.name = 'the next one'
    work.message.value = 'Something else.'
    return { work, press, told, before: fields(work) }
  }
  for (const [what, prefill, sent] of [['a clone', cloneOf, () => clone], ['a launch', undefined, () => create]] as const) {
    it(`${what} made: the page is told once, and no field changes`, async () => {
      const { work, press, told, before } = await late(prefill)
      expect(sent().calls).toHaveLength(1)
      sent().calls[0]!.answer(made('s1'))
      await press
      expect(told).toEqual(['held', 'launched s1'])
      expect(fields(work)).toEqual(before)
      expect(before.open).toBe(true)
    })
    it(`${what} refused: no refusal is said, and no field changes`, async () => {
      const { work, press, told, before } = await late(prefill)
      expect(sent().calls).toHaveLength(1)
      sent().calls[0]!.fail(new ApiError(400, 'invalid_cwd', 'the folder does not exist'))
      await press
      expect(told).toEqual(['held'])
      expect(fields(work)).toEqual(before)
    })
  }

  it('a catalog answered for an earlier opening sets nothing', async () => {
    const work = here()
    useLaunchModal().show({ agentId: 'codex' })
    await settle()
    await closed()
    await opened(undefined, catalogOf('claude'))
    expect(work.state.agentId).toBe('claude')
    catalog.calls[0]!.answer({ ...catalogOf('claude', 'codex'), yoloDefault: true })
    await settle()
    expect(work.offered.value.map((a) => a.id)).toEqual(['claude'])
    expect(work.state.agentId).toBe('claude')
    expect(work.yoloShown.value).toBe(false)
  })
})

it("the app's frame makes the place for everything in it, and a caller with no frame above it gets one of its own", () => {
  const layout = readFileSync(new URL('../layouts/default.vue', import.meta.url), 'utf8')
  expect(layout).toMatch(/^provideNewWork\(\)$/m)
  const { work } = frame()
  const alone = useNewWork()
  alone.state.name = 'mine'
  expect(work.state.name).toBe('')
  expect(useNewWork().state.name).toBe('')
})

// The join page puts up a frame of its own before the one it came from is taken off.
for (const [how, overlap] of [['taken off before the next is up', false], ['taken off once the next is up', true]] as const) {
  describe(`it belongs to a frame, ${how}`, () => {
    /** The next frame up and `first` gone, in this order or the other. */
    function next(first: Frame): Frame {
      if (!overlap) first.gone()
      const second = frame()
      first.gone()
      return second
    }

    it("the next one starts empty and reads the server's record again, whose model goes with the launch; a late catalog of before says nothing", async () => {
      vi.stubGlobal('useSessions', () => ({
        catalogInfo: catalog.ask,
        create: create.ask,
        listPaths: async () => ({ dir: '/home/me' }),
        checkRoot: async () => ({ path: '/home/me', state: 'allowed' }),
        launchFolders: async () => ({ folders: [] }),
        lastLaunch: async () => (reads.last++, { agent: 'claude', models: { claude: { model: 'opus', names: ['opus'] } } }),
      }))
      const first = frame()
      useLaunchModal().show()
      await settle()
      type(first.work)
      await closed()

      const { work } = next(first)
      useLaunchModal().show()
      await settle()
      expect(reads.last).toBe(2)
      expect(work.state).toMatchObject({ name: '', cwd: '', args: '' })
      expect(work.message.value).toBe('')
      catalog.calls[0]!.fail(new Error('the network is down'))
      await settle()
      expect(work.error.value).toBe('')
      expect(work.listNote.value).toBe('checking')
      expect(catalog.calls).toHaveLength(2)
      catalog.calls[1]!.answer(catalogOf('claude', 'codex'))
      await settle()
      expect(work.model.value).toBe('opus')
      const { page, check } = pageOf()
      void work.submit(page)
      check.calls[0]!.answer(true)
      await settle()
      expect(create.calls[0]!.args[0]).toMatchObject({ agentId: 'claude', model: 'opus' })
    })

    for (const [what, prefill, sent] of [['a clone', cloneOf, () => clone], ['a launch', undefined, () => create]] as const) {
      it(`${what} answered once its frame is gone leaves the next one's as it is`, async () => {
        const first = frame()
        await opened(prefill)
        type(first.work)
        const { page, check } = pageOf()
        const press = first.work.submit(page)
        check.calls[0]!.answer(true)
        await settle()
        // The frame went with the launch open; it is closed and opened again in the next.
        const { work } = next(first)
        await closed()
        await opened()
        type(work)
        const before = fields(work)
        expect(before.open).toBe(true)
        sent().calls[0]!.answer(made('s1'))
        await press
        expect(fields(work)).toEqual(before)
      })
    }
  })
}

describe('the box and the dialog show one opening', () => {
  it('nothing brought along opens the box, something does the dialog, and neither opens over the other by itself', async () => {
    const modal = useLaunchModal()
    const shows = () => [modal.box.value, modal.open.value]
    await opened()
    expect(shows()).toEqual([true, false])
    modal.show()
    expect(modal.shown.value).toBe(1)
    modal.show({ agentId: 'codex' })
    expect(shows()).toEqual([false, true])
    modal.show()
    expect(shows()).toEqual([false, true])
    expect(modal.shown.value).toBe(2)
  })

  it('All choices shows the dialog with everything as it stands, reads nothing again, and closing closes both', async () => {
    const work = await opened()
    type(work)
    work.yoloShown.value = true
    const before = { ...fields(work), asked: catalog.calls.length, ...reads }
    work.allChoices(null)
    await settle()
    expect([useLaunchModal().box.value, useLaunchModal().open.value]).toEqual([false, true])
    expect({ ...fields(work), asked: catalog.calls.length, ...reads }).toEqual(before)
    useLaunchModal().open.value = false
    await settle()
    expect(fields(work).open).toBe(false)
  })

  it('the box starts work on this server, whatever the dialog was left on', async () => {
    const work = await opened({ agentId: 'claude' })
    work.state.runsOn = 'local'
    await closed()
    await opened()
    expect(work.state.runsOn).toBe('server')
  })
})

describe('the folder the line beside Enter names', () => {
  const said = (work: Work) => work.enterSays(false).map((p) => p.text).join('')
  async function boxed() {
    const work = await opened()
    useLaunchModal().open.value = false
    useLaunchModal().box.value = true
    await settle()
    work.message.value = 'Go.'
    return work
  }
  it("is the one the start would use, read as it changes: the one typed, else the agent's own, else the server's default", async () => {
    vi.stubGlobal('useSessions', () => ({ ...sessionsStub(), checkRoot: async (path: string) => (checked.push(path), { path: path || '/home/me', state: path === '/gone' ? 'missing' : 'allowed', branch: path === '/plain' ? undefined : 'main' }) }))
    const work = await boxed()
    expect(said(work)).toBe('Enter starts Claude Code in me, on main.')
    work.state.cwd = '/repo/shop'
    await settle()
    expect(said(work)).toBe('Enter starts Claude Code in shop, on main.')
    work.state.cwd = '/plain'
    await settle()
    expect(said(work)).toBe('Enter starts Claude Code in plain.')
    work.state.cwd = '/gone'
    await settle()
    expect(said(work)).toBe('Nothing starts in this folder.')
    expect(checked.slice(-4)).toEqual(['', '/repo/shop', '/plain', '/gone'])
  })
  it('an answer for a folder since changed says nothing of the one that stands', async () => {
    const late = held<{ path: string; state: string; branch?: string }>()
    vi.stubGlobal('useSessions', () => ({ ...sessionsStub(), checkRoot: late.ask }))
    const work = await boxed()
    work.state.cwd = '/repo/shop'
    await settle()
    expect(late.calls.at(-1)!.args[0]).toBe('/repo/shop')
    late.calls.at(-1)!.answer({ path: '/repo/shop', state: 'allowed', branch: 'pay' })
    await settle()
    late.calls[0]!.answer({ path: '/home/me', state: 'allowed', branch: 'main' })
    await settle()
    expect(said(work)).toBe('Enter starts Claude Code in shop, on pay.')
  })
  it('a branch changed by the press starts nothing and is shown; the next press starts there', async () => {
    const creates = held<SessionInfo>()
    let branch = 'main'
    vi.stubGlobal('useSessions', () => ({ ...sessionsStub(), create: creates.ask, checkRoot: async (path: string) => ({ path: path || '/home/me', state: 'allowed', branch }) }))
    const work = await boxed()
    expect(said(work)).toBe('Enter starts Claude Code in me, on main.')
    branch = 'pay'
    const { page, told } = pageOf()
    page.folderReady = async () => true
    await work.submit(page)
    expect(creates.calls).toHaveLength(0)
    expect(told).toEqual(['held', 'back'])
    expect(said(work)).toBe('Enter starts Claude Code in me, on pay.')
    expect(work.message.value).toBe('Go.')
    expect(useLaunchModal().box.value).toBe(true)
    const sent = work.submit(page)
    await settle()
    expect(creates.calls).toHaveLength(1)
    creates.calls[0]!.answer({ id: 'x' } as SessionInfo)
    await sent
  })
  it('a branch that cannot be read at the press starts nothing once; the line then names none, and the next press starts', async () => {
    let down = false
    vi.stubGlobal('useSessions', () => ({ ...sessionsStub(), checkRoot: async (path: string) => (down ? Promise.reject(new Error('down')) : { path: path || '/home/me', state: 'allowed', branch: 'main' }) }))
    const work = await boxed()
    down = true
    const { page } = pageOf()
    page.folderReady = async () => true
    await work.submit(page)
    expect(create.calls).toHaveLength(0)
    expect(said(work)).not.toContain('main')
    void work.submit(page)
    await settle()
    expect(create.calls).toHaveLength(1)
  })
  it('never says it asks first for an agent whose own command holds flags; with Yolo on it still says so', async () => {
    const work = await boxed()
    const yolo = { args: ['--dangerously-bypass-approvals-and-sandbox'] }
    const as = async (command: string[]) => {
      const c = catalogOf('claude')
      c.agents = [{ ...c.agents[0]!, command, yolo } as AgentInfo]
      useLaunchModal().box.value = false
      await settle()
      useLaunchModal().box.value = true
      await settle()
      catalog.calls.at(-1)!.answer(c)
      await settle()
    }
    await as(['codex'])
    expect(said(work)).toContain('It asks first.')
    await as(['codex', '--yolo'])
    expect(said(work)).toBe('Enter starts Claude Code in me, on main.')
    work.yoloShown.value = true
    expect(said(work)).toContain('with Yolo')
  })
  it('an answer that fails names the folder alone', async () => {
    vi.stubGlobal('useSessions', () => ({ ...sessionsStub(), checkRoot: async () => Promise.reject(new Error('down')) }))
    const work = await boxed()
    work.state.cwd = '/repo/shop'
    await settle()
    expect(said(work)).toBe('Enter starts Claude Code in shop.')
  })
})

describe('Keep in Dispatch', () => {
  /** The box open on words, its folder read, and its page. */
  async function box(words = 'Cart total\nIt is wrong.') {
    const work = here()
    useLaunchModal().box.value = true
    await settle()
    catalog.calls.at(-1)?.answer(catalogOf('claude'))
    work.message.value = words
    work.moveTo('keep')
    await settle()
    const p = pageOf()
    p.page.folderReady = async () => true
    return { work, ...p }
  }
  const sent = (i: number) => keeps.calls[i]!.args[0] as { opId: string; words: string; folder: string; letters?: string; project?: string }
  const kept = (key: string): KeepReply => ({ ticket: { key, title: 'Cart total' }, project: { key: 'CND', made: false } })

  it('keeps the words once however often it is pressed, says it at the foot with the way there, and empties the box', async () => {
    const { work, page } = await box()
    void work.keep(page)
    void work.keep(page)
    await settle()
    expect(work.enterSays(false)).toEqual([{ text: 'It is being kept.' }])
    void work.submit(page)
    await settle()
    expect(keeps.calls).toHaveLength(1)
    expect(create.calls).toHaveLength(0)
    expect(sent(0)).toEqual({ opId: expect.stringMatching(/^[0-9a-f]{16}$/), words: 'Cart total\nIt is wrong.', folder: '' })
    keeps.calls[0]!.answer(kept('CND-7'))
    await settle()
    expect(said).toMatchObject([{ title: 'Kept as CND-7', actions: [{ label: 'Open', to: '/dispatch/CND/7' }] }])
    expect([work.message.value, useLaunchModal().box.value, work.starting.value, work.submitting.value]).toEqual(['', false, false, false])
  })
  it('a keep that was made takes the arguments typed for a start with it; a refused or a closed one leaves them', async () => {
    const { work, page } = await box()
    work.state.name = 'cart'
    work.state.args = '--model=earlier'
    void work.keep(page)
    await settle()
    keeps.calls[0]!.fail(new ApiError(503, 'dispatch_unavailable', 'no'))
    await settle()
    expect(work.state).toMatchObject({ name: 'cart', args: '--model=earlier' })
    await closed()
    useLaunchModal().box.value = true
    await settle()
    expect(work.state).toMatchObject({ name: 'cart', args: '--model=earlier' })
    void work.keep(page)
    await settle()
    keeps.calls[1]!.answer(kept('CND-7'))
    await settle()
    expect(work.state).toMatchObject({ name: '', args: '' })
  })
  it('a keep answered in a later opening takes no field of it but its own words: a clone opened meanwhile keeps its arguments', async () => {
    const { work, page } = await box()
    work.state.args = '--verbose'
    void work.keep(page)
    await settle()
    await closed()
    useLaunchModal().show(cloneOf)
    await settle()
    work.state.name = 'copy'
    keeps.calls[0]!.answer(kept('CND-7'))
    await settle()
    expect(work.state).toMatchObject({ name: 'copy', args: '--verbose' })
    expect([work.message.value, useLaunchModal().open.value]).toEqual(['', true])
  })
  it('with no answer the same words go again under the same id, other words under another; after a refusal too', async () => {
    const { work, page, told } = await box()
    const press = async (fail: Error) => {
      void work.keep(page)
      await settle()
      keeps.calls.at(-1)!.fail(fail)
      await settle()
    }
    await press(new ApiError(0, 'network', 'Cannot reach the server'))
    expect([work.error.value, work.message.value, useLaunchModal().box.value]).toEqual(['Cannot reach the server', 'Cart total\nIt is wrong.', true])
    expect(told).toEqual(['held', 'back'])
    await press(new ApiError(409, 'key_taken', 'taken'))
    expect(sent(1).opId).toBe(sent(0).opId)
    await press(new ApiError(503, 'dispatch_unavailable', 'no'))
    expect(sent(2).opId).not.toBe(sent(0).opId)
    work.message.value = 'other words'
    await press(new ApiError(0, 'network', 'no'))
    expect(sent(3).opId).not.toBe(sent(2).opId)
    expect(said).toEqual([])
  })
  it('a folder with no project offers its letters, which go with the words; wrong ones keep nothing; a project with no folder goes in their place', async () => {
    keepsAt = { folder: '/home/me/shop', letters: 'SHO', free: [{ key: 'FREE', name: 'Ideas' }] }
    const { work, page } = await box()
    expect(work.keepLetters.value).toBe('SHO')
    work.keepLetters.value = 'S'
    expect(work.keepable.value).toBe(false)
    work.keepLetters.value = 'SHOP'
    void work.keep(page)
    await settle()
    expect(sent(0)).toMatchObject({ letters: 'SHOP' })
    keeps.calls[0]!.fail(new ApiError(409, 'key_taken', 'taken'))
    await settle()
    // The same offer read again leaves what was typed.
    expect(work.keepLetters.value).toBe('SHOP')
    work.keepFree.value = 'FREE'
    void work.keep(page)
    await settle()
    expect(sent(1)).toMatchObject({ project: 'FREE' })
    expect(sent(1)).not.toHaveProperty('letters')
  })
  it('the switch opens where it was used last on this server, then stays where it was put; a move while the words go is none', async () => {
    place = 'keep'
    const work = here()
    useLaunchModal().box.value = true
    await settle()
    expect(work.place.value).toBe('keep')
    work.moveTo('start')
    useLaunchModal().box.value = false
    await settle()
    useLaunchModal().box.value = true
    await settle()
    expect(work.place.value).toBe('start')
    work.submitting.value = true
    work.moveTo('keep')
    expect(work.place.value).toBe('start')
  })
  it('one closed while its folder was read lets go of no start made since', async () => {
    const { work, page } = await box()
    const slow = pageOf()
    const first = work.keep(slow.page)
    useLaunchModal().box.value = false
    await settle()
    useLaunchModal().box.value = true
    await settle()
    work.moveTo('start')
    void work.submit(page)
    await settle()
    expect(create.calls).toHaveLength(1)
    slow.check.calls[0]!.answer(true)
    await first
    expect(work.starting.value).toBe(true)
    useLaunchModal().box.value = false
    await settle()
    useLaunchModal().box.value = true
    await settle()
    void work.submit(page)
    await settle()
    expect(create.calls).toHaveLength(1)
  })
  it('the project picked for a folder goes with the words also while where they go is read again', async () => {
    const reads = held<KeepAt>()
    vi.stubGlobal('useDispatchApi', () => ({ keepAt: reads.ask, keep: keeps.ask }))
    const at: KeepAt = { folder: '/home/me/shop', letters: 'SHO', free: [{ key: 'FREE', name: 'Ideas' }] }
    const { work, page } = await box()
    reads.calls.at(-1)!.answer(at)
    await settle()
    work.keepFree.value = 'FREE'
    work.moveTo('start')
    await settle()
    work.moveTo('keep')
    await settle()
    void work.keep(page)
    await settle()
    for (const c of reads.calls.slice(1)) c.answer(at)
    await settle()
    expect(sent(0)).toMatchObject({ project: 'FREE' })
  })
  it('letters never shown for this folder are shown first: that press keeps nothing, the next one does', async () => {
    const reads = held<KeepAt>()
    vi.stubGlobal('useDispatchApi', () => ({ keepAt: reads.ask, keep: keeps.ask }))
    const { work, page, told } = await box()
    void work.keep(page)
    await settle()
    for (const c of reads.calls) c.answer({ folder: '/home/me/shop', letters: 'SHO' })
    await settle()
    expect(keeps.calls).toHaveLength(0)
    expect([work.keepLetters.value, work.keepAt.value?.folder, work.submitting.value, work.starting.value]).toEqual(['SHO', '/home/me/shop', false, false])
    expect(told).toEqual(['held', 'back'])
    void work.keep(page)
    await settle()
    reads.calls.at(-1)!.answer({ folder: '/home/me/shop', letters: 'SHO' })
    await settle()
    expect(sent(0)).toMatchObject({ letters: 'SHO' })
  })
  it('a folder whose project went away has its letters shown first; letters since emptied are never sent', async () => {
    const { work, page } = await box()
    keepsAt = { folder: '/home/me', letters: 'ME' }
    await work.keep(page)
    expect([keeps.calls.length, work.keepLetters.value]).toEqual([0, 'ME'])
    // Emptied, and the place read again while the press is made: the field's own refusal comes back in its place.
    work.keepLetters.value = ''
    work.moveTo('start')
    await nextTick()
    work.moveTo('keep')
    await work.keep(page)
    expect([keeps.calls.length, !!work.lettersWrong.value]).toEqual([0, true])
  })
  it('a picked project that is no longer free is let go, and the letters stand in its place', async () => {
    keepsAt = { folder: '/home/me/shop', letters: 'SHO', free: [{ key: 'FREE', name: 'Ideas' }] }
    const { work, page } = await box()
    work.keepFree.value = 'FREE'
    keepsAt = { folder: '/home/me/shop', letters: 'SHO' }
    void work.keep(page)
    await settle()
    keeps.calls[0]!.fail(new ApiError(409, 'invalid', 'FREE has a folder of its own already'))
    await settle()
    expect([work.keepFree.value, work.keepLetters.value]).toEqual(['', 'SHO'])
  })
  it('a read refused between two sends of the same words leaves their id as it was', async () => {
    let gone = false
    vi.stubGlobal('useDispatchApi', () => ({ keepAt: async () => (gone ? Promise.reject(new ApiError(400, 'invalid_cwd', 'gone')) : { ...keepsAt }), keep: keeps.ask }))
    const { work, page } = await box()
    const send = async () => (void work.keep(page), await settle())
    await send()
    keeps.calls[0]!.fail(new ApiError(0, 'network', 'lost'))
    await settle()
    gone = true
    await send()
    expect(work.error.value).toBe('gone')
    gone = false
    await send()
    expect(keeps.calls).toHaveLength(2)
    expect(sent(1).opId).toBe(sent(0).opId)
  })
  it('without words nothing is kept', async () => {
    const { work, page } = await box(' ')
    void work.keep(page)
    await settle()
    expect(keeps.calls).toHaveLength(0)
  })
})

it("what the server's record says of the last launch stands at the second opening too, with nothing started between", async () => {
  vi.stubGlobal('useSessions', () => ({ ...sessionsStub(), lastLaunch: async () => ({ v: 1, agent: 'claude', models: { claude: { model: 'opus', effort: 'high' } } }) }))
  const list = catalogOf('claude')
  list.agents = list.agents.map((a) => ({ ...a, efforts: ['low', 'high'] }))
  const work = await opened(undefined, list)
  expect([work.model.value, work.effort.value]).toEqual(['opus', 'high'])
  await closed()
  await opened(undefined, list)
  expect([work.model.value, work.effort.value]).toEqual(['opus', 'high'])
})

it("the server's record come after its frame is gone writes over nothing kept since", async () => {
  const late = held<unknown>()
  vi.stubGlobal('useSessions', () => ({ ...sessionsStub(), lastLaunch: late.ask }))
  const old = frame()
  useLaunchModal().show()
  await settle()
  old.gone()
  const written = vi.spyOn(localStorage, 'setItem')
  late.calls[0]!.answer({ v: 1, agent: 'claude', models: { claude: { model: 'opus', effort: 'high' } } })
  await settle()
  expect(written).not.toHaveBeenCalled()
})

describe('the effort goes as the model does', () => {
  const list = () => {
    const c = catalogOf('claude', 'codex', 'plain')
    for (const a of c.agents.slice(0, 2)) Object.assign(a, { efforts: ['low', 'high'], allowArgs: true })
    return c
  }
  it('is the picked agent\'s own, one of its levels, and sent with the launch', async () => {
    const work = await opened(undefined, list())
    work.effort.value = 'high'
    expect(work.whoSays.value).toContain('igh effort')
    work.state.agentId = 'codex'
    await settle()
    expect(work.effort.value).toBe('')
    work.state.agentId = 'claude'
    await settle()
    expect(work.effort.value).toBe('high')
    const { page } = pageOf()
    page.folderReady = async () => true
    const sent = work.submit(page)
    await settle()
    expect(create.calls[0]!.args[0]).toMatchObject({ agentId: 'claude', effort: 'high' })
    create.calls[0]!.answer({ id: 's1' } as SessionInfo)
    await sent
    // Kept for that agent's next start, and for no other.
    const next = await opened(undefined, list())
    next.state.agentId = 'claude'
    await settle()
    expect(next.effort.value).toBe('high')
    next.state.agentId = 'codex'
    await settle()
    expect(next.effort.value).toBe('')
  })
  it('a level the agent does not have now is none; typed as well, it is said', async () => {
    const work = await opened(undefined, list())
    work.effort.value = 'enormous'
    expect(work.effort.value).toBe('')
    work.effort.value = 'low'
    work.state.args = '--effort high'
    expect(work.modelTwice.value).toBe('The effort is set here and in Effort. Keep one of them.')
  })
})

describe('the box opens on the agent used last, never on the shell', () => {
  const SHELL = { id: 'shell', name: 'Shell', command: ['sh'] } as AgentInfo
  /** The shell first in the list: nothing falls to it for that. */
  const list = (...ids: string[]): Catalog => ({ agents: [SHELL, ...catalogOf(...ids).agents], yoloDefault: false })
  async function start(work: Work, agentId: string) {
    work.state.agentId = agentId
    await settle()
    const { page } = pageOf()
    page.folderReady = async () => true
    const sent = work.submit(page)
    await settle()
    create.calls.at(-1)!.answer(made(agentId))
    await sent
    await settle()
  }
  it('after a shell was started, or only picked, it is the last agent, with its model; a pick made in the box stands', async () => {
    const work = await opened(undefined, list('claude', 'codex'))
    expect(work.state.agentId).toBe('claude')
    work.state.agentId = 'codex'
    await settle()
    work.model.value = 'gpt'
    await start(work, 'codex')
    await opened(undefined, list('claude', 'codex'))
    await start(work, 'shell')
    useLaunchModal().show()
    await settle()
    // Before the catalog is read again: the page's last one names it.
    expect([work.state.agentId, work.model.value]).toEqual(['codex', 'gpt'])
    work.state.agentId = 'shell'
    await settle()
    catalog.calls.at(-1)!.answer(list('claude', 'codex'))
    await settle()
    expect(work.state.agentId).toBe('shell')
    await closed()
    await opened(undefined, list('claude', 'codex'))
    expect(work.state.agentId).toBe('codex')
  })
  it('the last agent gone, it is the first one there; with nothing but the shell, the shell', async () => {
    const work = await opened(undefined, list('claude', 'codex'))
    await start(work, 'codex')
    await opened(undefined, list('claude'))
    await start(work, 'shell')
    await opened(undefined, list('claude'))
    expect(work.state.agentId).toBe('claude')
    await closed()
    await opened(undefined, list())
    expect(work.state.agentId).toBe('shell')
  })
  it('the list read again moves no pick, though the last agent is back in it: not the one put there, not one pressed', async () => {
    const work = await opened(undefined, list('claude', 'codex'))
    await start(work, 'codex')
    for (const pick of ['claude', 'shell']) {
      // The page's last catalog has no Codex.
      await opened(undefined, list('claude'))
      await start(work, 'shell')
      useLaunchModal().show()
      await settle()
      expect(work.state.agentId).toBe('claude')
      work.state.agentId = 'shell'
      await settle()
      work.state.agentId = pick
      await settle()
      catalog.calls.at(-1)!.answer(list('codex', 'claude'))
      await settle()
      expect(work.state.agentId).toBe(pick)
      await closed()
    }
  })
  it('an agent installed since the page read its list with nothing but the shell is picked', async () => {
    const work = await opened(undefined, list())
    expect(work.state.agentId).toBe('shell')
    await closed()
    await opened(undefined, list('claude'))
    expect(work.state.agentId).toBe('claude')
  })
  it('an agent picked for this computer in the dialog, while the list is read again, stands', async () => {
    const work = await opened(undefined, list())
    await closed()
    useLaunchModal().show()
    await settle()
    work.allChoices(null)
    work.state.runsOn = 'local'
    await settle()
    work.state.agentId = 'codex'
    await settle()
    catalog.calls.at(-1)!.answer(list('claude', 'codex'))
    await settle()
    expect(work.state).toMatchObject({ agentId: 'codex', runsOn: 'local' })
  })
  it('the dialog opened for the shell keeps it', async () => {
    const work = await opened({ agentId: 'shell' }, list('claude'))
    expect(work.state.agentId).toBe('shell')
  })
})

describe('one start at a time, and its words', () => {
  /** A press sent, its folder checked: the start is on its way. */
  async function sent(work: Work) {
    const { page, check } = pageOf()
    const press = work.submit(page)
    check.calls[0]!.answer(true)
    await settle()
    return press
  }
  it('a start on its way holds the next one, also in a later opening, until it is answered', async () => {
    const work = await opened()
    work.message.value = 'Once.'
    void sent(work)
    await settle()
    expect(create.calls).toHaveLength(1)
    await closed()
    await opened()
    expect(work.launchable.value).toBe(false)
    const again = pageOf()
    await work.submit(again.page)
    expect(again.told).toEqual([])
    expect(again.check.calls).toHaveLength(0)
    create.calls[0]!.answer(made('s1'))
    await settle()
    expect(work.launchable.value).toBe(true)
    expect(work.message.value).toBe('')
    expect(create.calls).toHaveLength(1)
  })

  it('an agent that takes no words leaves them where they are', async () => {
    const work = await opened(undefined, { agents: [{ ...AGENTS[0]!, firstMessage: false }], yoloDefault: false })
    work.message.value = 'For the next one.'
    expect(work.hasWords.value).toBe(false)
    const press = sent(work)
    await settle()
    expect((create.calls[0]!.args[0] as { message?: string }).message).toBeUndefined()
    create.calls[0]!.answer(made('s1'))
    await press
    expect(fields(work)).toMatchObject({ message: 'For the next one.', open: false })
  })

  it("another sign-in of the window empties the words, the Name and the arguments, each agent's", async () => {
    const work = await opened()
    type(work)
    work.state.agentId = 'codex'
    await nextTick()
    work.state.args = '--codex'
    changes.value++
    expect(work.message.value).toBe('')
    expect(work.state).toMatchObject({ name: '', args: '', cwd: '/repo/mine' })
    work.state.agentId = 'claude'
    await nextTick()
    expect(work.state.args).toBe('')
  })
})

describe('the rules of the fields', () => {
  it('on this computer, a session of the name given that was not there at the opening has arrived', async () => {
    const hosted = (id: string) => ({ id, name: 'laptop', kind: 'hosted', status: 'running' }) as SessionInfo
    sessions.value = [hosted('before')]
    const work = await opened()
    Object.assign(work.state, { runsOn: 'local', name: 'laptop' })
    expect(work.localReady.value).toBe(true)
    expect(work.arrived.value).toBeNull()
    sessions.value = [hosted('before'), hosted('new')]
    expect(work.arrived.value?.id).toBe('new')
    await closed()
    expect(work.arrived.value).toBeNull()
  })

  it('a problem inside More options opens it', async () => {
    const work = await opened()
    for (const bad of [() => (work.argsProblem.value = '--model wants a value'), () => (work.model.value = 'two words'), () => Object.assign(work.state, { args: '--model opus' }) && (work.model.value = 'opus')]) {
      work.argsProblem.value = work.model.value = work.state.args = ''
      await nextTick()
      work.moreOpen.value = false
      bad()
      await nextTick()
      expect(work.moreOpen.value).toBe(true)
    }
  })

  it("a pick the list no longer offers gives way to the first offered, a clone's to none", async () => {
    const work = await opened({ agentId: 'codex' })
    expect(work.state.agentId).toBe('codex')
    await closed()
    await opened(undefined, catalogOf('claude'))
    expect(work.state.agentId).toBe('claude')
    await closed()
    await opened({ ...cloneOf, agentId: 'codex' })
    expect(work.state.agentId).toBe('codex')
    await closed()
    await opened({ ...cloneOf, agentId: 'codex' }, catalogOf('claude'))
    expect(work.state.agentId).toBe('')
  })

  it('a launch that was made empties the words, the Name, the model and the arguments, and closes', async () => {
    const work = await opened()
    type(work)
    const { page, check } = pageOf()
    const press = work.submit(page)
    check.calls[0]!.answer(true)
    await settle()
    create.calls[0]!.answer(made('s1'))
    await press
    expect(fields(work)).toMatchObject({ agentId: 'claude', cwd: '/repo/mine', name: '', args: '', message: '', model: '', open: false })
  })

  it("a clone's opening and the one after it keep nothing typed in another; an ordinary one keeps it", async () => {
    const work = await opened()
    type(work)
    await closed()
    await opened()
    expect(work.state).toMatchObject({ name: 'mine', cwd: '/repo/mine', args: '--fast' })
    await closed()
    await opened(cloneOf)
    expect(work.state).toMatchObject({ name: '', cwd: '/repo/src', args: '--verbose' })
    work.state.name = 'copy'
    await closed()
    await opened()
    expect(work.state).toMatchObject({ agentId: 'claude', name: '', cwd: '', args: '' })
  })
})
