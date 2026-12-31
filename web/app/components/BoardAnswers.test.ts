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
    for (const t of pressed) {
      expect(t).toMatch(/:disabled="[^"]*\bresting\b[^"]*"/)
      expect(t, 'a press begun on it is seen in every browser').toContain('disabled:pointer-events-none')
    }
  })

  it('sends nothing for a press that reaches it all the same: a click, Send, Enter in the field, a yes', () => {
    expect(src).toContain('const dropped = () => props.resting || pressInRest()')
    expect(src).toMatch(/function press\(a: InboxAction\) \{\n {2}if \(dropped\(\)\) return\n/)
    expect(src).toMatch(/function confirm\(\) \{\n {2}if \(dropped\(\)\) return\n/)
    expect(src).toMatch(/function sendLine\(\) \{\n {2}const a = line\.value\n {2}if \(dropped\(\) \|\| /)
  })

  it('leaves its field open to typing, and the ways out of it', () => {
    for (const t of [...tags('UInput'), ...tags('UButton').filter((x) => /data-inbox-terminal|data-inbox-scopes-toggle/.test(x))]) expect(t).not.toContain('resting')
  })

  it("drops a held key's repeats before any answer sees them", () => {
    expect(tags('section')[0]).toContain('@keydown.capture="dropRepeat"')
  })
})

describe("a board's answers", () => {
  it('draws what lasts after the field, in a group of its own that says so once, amber, and with no key', () => {
    const group = template.slice(template.indexOf('data-inbox-lasting'), template.indexOf('data-inbox-scopes-toggle'))
    expect(template.indexOf('data-inbox-lasting')).toBeGreaterThan(template.indexOf('<form v-if="line"'))
    expect(src).toContain('const answers = computed(() => choices.value.filter((a) => !a.lasts))')
    expect(src).toContain('const lasting = computed(() => choices.value.filter((a) => a.lasts))')
    expect(group.match(/\{\{ MODE_CHOICE \}\}/g)).toHaveLength(1)
    expect(group).toContain('color="warning"')
    expect(group).not.toMatch(/data-key|keyshortcuts/)
  })

  it('draws a key only with `numbers`, as a cap whose number is no text of the button', () => {
    const caps = tags('span').filter((t) => t.includes('data-key'))
    expect(caps).toHaveLength(2)
    for (const c of caps) expect(c).toMatch(/data-mono="key" :data-key="a\.key" aria-hidden="true" \/>$/)
    expect(template.match(/<template v-if="numbers && a\.key && busy !== a\.label" #leading>/g)).toHaveLength(2)
    expect(template.match(/:aria-keyshortcuts="numbers && a\.key \? String\(a\.key\) : undefined"/g)).toHaveLength(2)
  })

  it("says in one quiet line that a cut question is read whole elsewhere, and where to answer in one's own words", () => {
    expect(tags('div').filter((t) => t.includes('data-inbox-way'))).toHaveLength(1)
    expect(src).toContain('`This question is cut here. Read it whole in the ${place} before you answer.`')
    expect(src).toContain("line.value ? '' : `To answer in your own words, open the ${place}.`")
  })
})
