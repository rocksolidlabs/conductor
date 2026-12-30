import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'

// The answers of one waiting item (#1436). The app's vitest mounts no component: the source is checked for the bindings that draw the
// rules; what a browser does with a press is answer-keys.spec.ts's.

const src = readFileSync(new URL('./BoardAnswers.vue', import.meta.url), 'utf8')
const template = src.slice(src.indexOf('<template>'))
/** The opening tag of each element named, whole. */
const tags = (name: string) => template.match(new RegExp(`<${name}\\s(?:"[^"]*"|[^">])*>`, 'g')) ?? []

describe('a board that rests', () => {
  it('disables every answer, the Send of its line, every command and the yes of a question asked first', () => {
    const pressed = tags('UButton').filter((t) => /data-inbox-action=|data-inbox-line-send|data-inbox-confirm/.test(t))
    expect(pressed.length).toBeGreaterThanOrEqual(4)
    for (const t of pressed) expect(t).toMatch(/:disabled="[^"]*\bresting\b[^"]*"/)
  })

  it('sends nothing for a press that reaches it all the same: a click, Send, Enter in the field, a yes', () => {
    expect(src).toMatch(/function press\(a: InboxAction\) \{\n {2}if \(props\.resting\) return\n/)
    expect(src).toMatch(/function confirm\(\) \{\n {2}if \(props\.resting\) return\n/)
    expect(src).toMatch(/function sendLine\(\) \{\n {2}const a = line\.value\n {2}if \(props\.resting \|\| /)
  })

  it('leaves its field open to typing, and the ways out of it', () => {
    for (const t of [...tags('UInput'), ...tags('UButton').filter((x) => /data-inbox-terminal|data-inbox-scopes-toggle/.test(x))]) expect(t).not.toContain('resting')
  })

  it("drops a held key's repeats before any answer sees them", () => {
    expect(tags('section')[0]).toContain('@keydown.capture="dropRepeat"')
  })
})
