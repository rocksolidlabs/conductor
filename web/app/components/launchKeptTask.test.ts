import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'
import { RecoveredField } from '~/utils/launchWay'

// The Launch dialog and the task a session left (usePendingLines): what the window's credentials changing does to it.
const modal = readFileSync(new URL('./LaunchSessionModal.vue', import.meta.url), 'utf8')

describe('RecoveredField: the task field owned by the credentials it was filled under', () => {
  it('a change of credentials empties a field a kept task filled, whatever was typed into it since', () => {
    const f = new RecoveredField()
    f.filled(3)
    // The person edits it (nothing is told: the field stays the kept task's), then the credentials change.
    expect(f.changed(4)).toBe(true)
    // The mark went with it: a later change empties nothing.
    expect(f.changed(5)).toBe(false)
  })
  it('a field emptied, or launched, is no longer the kept task\'s; a field never filled is never emptied', () => {
    const f = new RecoveredField()
    expect(f.changed(1)).toBe(false)
    f.filled(1)
    f.emptied()
    expect(f.changed(2)).toBe(false)
  })
})

describe("the Launch dialog across a change of the window's credentials", () => {
  it('the field filled from a kept task is marked, emptied at the change, at once, and unmarked when emptied', () => {
    expect(modal).toContain('message.value = left.text\n      recovered.filled(firstLines.era)')
    const w = modal.slice(modal.indexOf('watch(\n  () => firstLines.era,'), modal.indexOf("{ flush: 'sync' },\n)") + 20)
    expect(w).toContain("if (!recovered.changed(era)) return\n    message.value = ''")
    expect(w).toContain("{ flush: 'sync' }")
    expect(modal).toContain('watch(message, (m) => {\n  if (!m) recovered.emptied()\n})')
  })
  it('a launch answered after the change keeps nothing for the session it made', () => {
    const send = modal.slice(modal.indexOf('const session = await api.create(body)'), modal.indexOf('if (asRunAs)'))
    expect(send).toContain('const same = firstLines.era === era')
    expect(send).toContain('if (task.opens && same) firstLines.open(session.id)')
    expect(send).toContain('if (same) firstLines.put(session.id, task.firstLine, ownFirst)')
    expect(send).toContain('if (same) firstLines.wantCursor(session.id)')
  })
})
