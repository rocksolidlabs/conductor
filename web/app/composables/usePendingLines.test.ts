import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import * as vue from 'vue'
// Imported with the file, not inside a test. Its auto-imports are globals read when it is called, stubbed below.
import { pendingLinesForTest, usePendingLines } from './usePendingLines'

// The app's one store of first lines, as the app keeps it: the sessions' list read, the workbench token watched.

type Listed = { id: string; status: string }
let sessions: vue.Ref<Listed[]>
let loaded: vue.Ref<boolean>
let token: vue.Ref<string>
let changes: vue.Ref<number>
/** What is told of the sessions the server removes (useAttention's onSessionRemoved). */
let removedTo: Set<(id: string) => void>
const removedByServer = (id: string) => {
  for (const f of removedTo) f(id)
}

/** The token changed as the workbench token's store changes it: its count first, then the attention store empties its list, still loaded. */
function changeToken(to: string) {
  token.value = to
  changes.value++
  sessions.value = []
}

beforeEach(() => {
  sessions = vue.ref([])
  loaded = vue.ref(true)
  token = vue.ref('t')
  changes = vue.ref(0)
  vi.stubGlobal('useAttention', () => ({ sessions, loaded }))
  vi.stubGlobal('useWorkbenchToken', () => ({ token, changes }))
  removedTo = new Set()
  vi.stubGlobal('onSessionRemoved', (f: (id: string) => void) => {
    removedTo.add(f)
    return () => removedTo.delete(f)
  })
  pendingLinesForTest()
})
afterEach(() => {
  pendingLinesForTest()
  vi.unstubAllGlobals()
})

describe("the window's credentials change: nothing of the person before is kept", () => {
  it('a line never sent of a session that never ended is not made recoverable by the list the change empties', async () => {
    const lines = usePendingLines()
    sessions.value = [{ id: 's', status: 'running' }]
    await vue.nextTick()
    lines.open('s')
    lines.put('s', 'Rename the billing job.', true)
    changeToken('another')
    await vue.nextTick()
    expect(lines.takeLeft()).toBeUndefined()
    expect(lines.get('s')).toBeUndefined()
    expect(lines.opening('s')).toBe(false)
    // The list read with the new token names other sessions: nothing comes back.
    sessions.value = [{ id: 'x', status: 'running' }]
    await vue.nextTick()
    expect(lines.takeLeft()).toBeUndefined()
  })
  it('a task already kept for the Launch dialog goes too, and the count of changes moves on, at once', async () => {
    const lines = usePendingLines()
    sessions.value = [{ id: 'e', status: 'running' }]
    await vue.nextTick()
    lines.put('e', 'Add a route', true)
    sessions.value = [{ id: 'e', status: 'stopped' }]
    await vue.nextTick()
    const era = lines.era
    // Forgotten: the token goes; the store is emptied in the same tick, before any watcher reads the list.
    token.value = ''
    changes.value++
    expect(lines.era).toBe(era + 1)
    expect(lines.takeLeft()).toBeUndefined()
  })
})

describe('the store keeps the task of a session the list says has ended, its page mounted or not', () => {
  it('a line never sent of a session stopped while it opened is kept once; a dispatched one never', async () => {
    const lines = usePendingLines()
    sessions.value = [{ id: 's', status: 'running' }, { id: 't', status: 'running' }]
    await vue.nextTick()
    lines.put('s', 'Rename the billing job.', true)
    lines.put('t', 'Add a route', true)
    lines.dispatch('t', 0)
    // Nothing yet: both live.
    expect(lines.takeLeft()).toBeUndefined()
    sessions.value = [{ id: 't', status: 'exited' }, { id: 's', status: 'stopped' }]
    await vue.nextTick()
    expect(lines.takeLeft()).toEqual({ text: 'Rename the billing job.', own: true })
    expect(lines.takeLeft()).toBeUndefined()
    expect(lines.get('t')?.state).toBe('dispatched')
  })
  it('a session away from its host is not ended: its line waits', async () => {
    const lines = usePendingLines()
    sessions.value = [{ id: 's', status: 'running' }]
    await vue.nextTick()
    lines.put('s', 'Rename the billing job.', true)
    sessions.value = [{ id: 's', status: 'host_disconnected' }]
    await vue.nextTick()
    expect(lines.takeLeft()).toBeUndefined()
    expect(lines.get('s')?.state).toBe('pending')
  })
})

describe('a list that omits a session is not a session that ended', () => {
  it('a session the stream added, then a snapshot answered from before it: its line stays, never sent, and goes when the chat is ready', async () => {
    const lines = usePendingLines()
    sessions.value = [{ id: 'a', status: 'running' }]
    await vue.nextTick()
    // Launched: the stream adds it, its line kept.
    lines.open('s')
    lines.put('s', 'Rename the billing job.', true)
    sessions.value = [{ id: 'a', status: 'running' }, { id: 's', status: 'starting' }]
    await vue.nextTick()
    // A poll answered from before the launch: the list names it no more.
    sessions.value = [{ id: 'a', status: 'running' }]
    await vue.nextTick()
    expect(lines.get('s')?.state).toBe('pending')
    expect(lines.opening('s')).toBe(true)
    expect(lines.takeLeft()).toBeUndefined()
    // An empty snapshot, loaded, takes nothing either.
    sessions.value = []
    await vue.nextTick()
    expect(lines.get('s')?.state).toBe('pending')
    // The chat ready: the line is dispatched once.
    expect(lines.dispatch('s', 0)?.text).toBe('Rename the billing job.')
    expect(lines.dispatch('s', 0)).toBeNull()
  })
  it('the server removed it (the stream\'s removed): its line never sent is kept for the Launch dialog, and nothing else of it', async () => {
    const lines = usePendingLines()
    sessions.value = [{ id: 's', status: 'running' }]
    await vue.nextTick()
    lines.open('s')
    lines.put('s', 'Rename the billing job.', true)
    removedByServer('s')
    expect(lines.get('s')).toBeUndefined()
    expect(lines.opening('s')).toBe(false)
    expect(lines.takeLeft()).toEqual({ text: 'Rename the billing job.', own: true })
  })
})
