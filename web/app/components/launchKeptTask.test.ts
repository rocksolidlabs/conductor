import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'

// The Launch dialog and the task a session left (usePendingLines): what the window's credentials changing does to it.
const modal = readFileSync(new URL('./LaunchSessionModal.vue', import.meta.url), 'utf8')

describe("the Launch dialog across a change of the window's credentials", () => {
  it('a field filled from a kept task is emptied at the change, at once, unless the person changed it', () => {
    expect(modal).toContain('message.value = recovered = left.text')
    const w = modal.slice(modal.indexOf('watch(\n  () => firstLines.era,'), modal.indexOf("{ flush: 'sync' },\n)") + 20)
    expect(w).toContain('if (recovered && message.value === recovered) {\n      message.value = \'\'')
    expect(w).toContain("{ flush: 'sync' }")
  })
  it('a launch answered after the change keeps nothing for the session it made', () => {
    const send = modal.slice(modal.indexOf('const era = firstLines.era'), modal.indexOf('if (asRunAs)'))
    expect(send.indexOf('const era = firstLines.era')).toBeLessThan(send.indexOf('await api.create(body)'))
    expect(send).toContain('const same = firstLines.era === era')
    expect(send).toContain('if (task.opens && same) firstLines.open(session.id)')
    expect(send).toContain('if (same) firstLines.put(session.id, task.firstLine, ownFirst)')
    expect(send).toContain('if (same) firstLines.wantCursor(session.id)')
  })
})
