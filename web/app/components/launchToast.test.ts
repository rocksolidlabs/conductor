import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'

// A launch that takes the person to the new session's page shows no "Session started" toast (#1255): the page says it, and the toast
// covered the box's Send for its five seconds. Both launches that make a session go to its page: the Launch dialog's (the layout's
// `launched` goes to it) and the catalog form's Test launch. A launch refused still says so, in the dialog or the form.
const modal = readFileSync(new URL('./LaunchSessionModal.vue', import.meta.url), 'utf8')
const work = readFileSync(new URL('../composables/useNewWork.ts', import.meta.url), 'utf8')
const form = readFileSync(new URL('./AddAgentSlideover.vue', import.meta.url), 'utf8')
const layout = readFileSync(new URL('../layouts/default.vue', import.meta.url), 'utf8')

describe('a launch that opens the session raises no toast', () => {
  it('the Launch dialog: no toast says it started; the layout takes the person to the session', () => {
    expect(modal).not.toContain('Session started')
    expect(work).not.toContain('Session started')
    const launched = work.slice(work.indexOf('const session = await api.create(body)'), work.indexOf("emit('launched', session)", work.indexOf('const session = await api.create(body)')))
    expect(launched).not.toContain('msg.add')
    expect(layout).toContain('<LaunchSessionModal v-model:open="launch.open.value" @launched="(s) => navigateTo(`/sessions/${s.id}`)" />')
    // A refusal is said in the dialog, as before.
    expect(work).toContain('error.value = r.words')
  })
  it("the catalog form's Test launch: no toast, the session's page; a launch refused says so in the form", () => {
    expect(form).not.toContain('Session started')
    const test = form.slice(form.indexOf('async function testLaunch()'), form.indexOf('</script>'))
    expect(test).not.toContain('msg.add')
    expect(test).toContain('await navigateTo(`/sessions/${session.id}`)')
    expect(test).toContain("error.value = `Saved to the catalog, but it did not start: ${why}`")
  })
})
