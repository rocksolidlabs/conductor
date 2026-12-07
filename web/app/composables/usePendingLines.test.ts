import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import * as vue from 'vue'
// Imported with the file, not inside a test. Its auto-imports are globals read when it is called, stubbed below.
import { pendingLinesForTest, usePendingLines } from './usePendingLines'

// The app's one store of first lines, as the app keeps it: the workbench token watched, the server's removals told; the sessions' list
// (stubbed, as the app would hand it) is not what takes a line away.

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
  it('every line goes at once, before the list the change empties is read; nothing comes back with the next list', async () => {
    const lines = usePendingLines()
    sessions.value = [{ id: 's', status: 'running' }]
    await vue.nextTick()
    lines.open('s')
    lines.put('s', 'Rename the billing job.', true)
    const era = lines.era
    // The count first, as the token's store counts it: the store is emptied in the same tick, before any watcher reads the list.
    token.value = 'another'
    changes.value++
    expect(lines.era).toBe(era + 1)
    expect(lines.get('s')).toBeUndefined()
    expect(lines.opening('s')).toBe(false)
    sessions.value = []
    await vue.nextTick()
    // The list read with the new token names the session again: nothing of its line comes back.
    sessions.value = [{ id: 's', status: 'running' }]
    await vue.nextTick()
    expect(lines.get('s')).toBeUndefined()
    expect(lines.dispatch('s', 0)).toBeNull()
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
    // An empty snapshot, loaded, takes nothing either.
    sessions.value = []
    await vue.nextTick()
    expect(lines.get('s')?.state).toBe('pending')
    // The chat ready: the line is dispatched once.
    expect(lines.dispatch('s', 0)?.text).toBe('Rename the billing job.')
    expect(lines.dispatch('s', 0)).toBeNull()
  })
  it("the server removed it (the stream's removed): what is kept for it goes, and nothing of another session", async () => {
    const lines = usePendingLines()
    lines.open('s')
    lines.put('s', 'Rename the billing job.', true)
    lines.put('t', 'Add a route', true)
    removedByServer('s')
    expect(lines.get('s')).toBeUndefined()
    expect(lines.opening('s')).toBe(false)
    expect(lines.get('t')?.state).toBe('pending')
  })
})
