import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'

// The Launch dialog's launch and the window's credentials (the store's era, usePendingLines): a change on the way sends nothing and
// keeps nothing.
const work = readFileSync(new URL('../composables/useNewWork.ts', import.meta.url), 'utf8')

describe("the Launch dialog across a change of the window's credentials", () => {
  it('the era is taken at the press, before anything is read or awaited, and a change on the way sends nothing', () => {
    const submit = work.slice(work.indexOf('async function submit('), work.indexOf('if (asRunAs)', work.indexOf('async function submit(')))
    const era = submit.indexOf('const era = firstLines.era')
    expect(era).toBeGreaterThan(-1)
    expect(era).toBeLessThan(submit.indexOf('launchTask({'))
    expect(era).toBeLessThan(submit.indexOf('await '))
    expect(submit.match(/const era = firstLines\.era/g)).toHaveLength(1)
    // After the folder's check: a change aborts before the clone or the launch is sent.
    const check = submit.indexOf('await Promise.all([folderReady()')
    expect(check).toBeGreaterThan(-1)
    const abort = submit.indexOf('if (firstLines.era !== era) {', check)
    expect(abort).toBeGreaterThan(check)
    expect(abort).toBeLessThan(submit.indexOf('submitClone('))
    expect(abort).toBeLessThan(submit.indexOf('await api.create(body)'))
  })
  it('a launch answered after the change keeps nothing for the session it made', () => {
    const send = work.slice(work.indexOf('const era = firstLines.era'), work.indexOf('if (asRunAs)'))
    expect(send.indexOf('const era = firstLines.era')).toBeLessThan(send.indexOf('await api.create(body)'))
    expect(send).toContain('const same = firstLines.era === era')
    expect(send).toContain('if (task.opens && same) firstLines.open(session.id)')
    expect(send).toContain('if (same) firstLines.put(session.id, task.firstLine, ownFirst)')
    expect(send).toContain('if (same) firstLines.wantCursor(session.id)')
  })
})
