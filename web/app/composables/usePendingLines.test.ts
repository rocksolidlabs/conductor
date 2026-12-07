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
