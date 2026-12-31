import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'
import { filesItems, inspectorItems, itemTooltip, pickItem, pillText, pollInterval, railView } from './inspector'

describe('the inspector rail', () => {
  it('lists its items in order, Session first, the people\'s chat in People', () => {
    const counts = { viewers: 2, changes: 379, commits: 9, unread: 2, chat: true }
    expect(inspectorItems(counts).map((i) => `${i.id}${i.count !== undefined ? ':' + i.count : ''}`)).toEqual(['session', 'people:2', 'explorer', 'changes:379', 'commits:9', 'activity'])
    expect(inspectorItems({ ...counts, chat: false }).map((i) => i.id)).toEqual(['session', 'people', 'explorer', 'changes', 'commits', 'activity'])
    expect(inspectorItems(counts)[0]).toMatchObject({ id: 'session', label: 'Session', icon: 'i-lucide-info' })
    expect(itemTooltip(inspectorItems(counts)[0]!)).toBe('Session')
    expect(filesItems({ changes: 1, commits: 0 }).map((i) => `${i.id}:${i.count}`)).toEqual(['explorer:undefined', 'changes:1', 'commits:0'])
  })

  it('says the Changes count whole, with a + where the list was cut (#1297)', () => {
    const pill = (changes: number, changesCut = false) => {
      const it = inspectorItems({ viewers: 0, changes, changesCut, commits: 0, unread: 0, chat: false }).find((i) => i.id === 'changes')!
      return pillText(it.count, it.whole)
    }
    expect([0, 99, 100, 250, 499, 500].map((n) => pill(n))).toEqual(['', '99', '100', '250', '499', '500'])
    expect(pill(500, true)).toBe('500+')
    // With no sub-line the tooltip says the count, and says it was cut.
    expect(itemTooltip(inspectorItems({ viewers: 0, changes: 500, changesCut: true, commits: 0, unread: 0, chat: false }).find((i) => i.id === 'changes')!)).toBe('Changes · 500+')
    // Long paths cut the list short of the server's 500 (the frame's bound): what is listed, and more.
    expect(pill(312, true)).toBe('312+')
    const [, changes] = filesItems({ changes: 500, changesCut: true, commits: 250 })
    expect(pillText(changes!.count, changes!.whole)).toBe('500+')
  })

  it('keeps the cap on the Commits and People counts', () => {
    const items = inspectorItems({ viewers: 120, changes: 3, commits: 200, unread: 0, chat: false })
    expect(items.filter((i) => i.id === 'people' || i.id === 'commits').map((i) => pillText(i.count, i.whole))).toEqual(['99+', '99+'])
  })

  it('caps a pill at 99+ and shows none for nothing', () => {
    expect(pillText(0)).toBe('')
    expect(pillText(undefined)).toBe('')
    expect(pillText(9)).toBe('9')
    expect(pillText(99)).toBe('99')
    expect(pillText(379)).toBe('99+')
  })

  it('names a tooltip by the view, its sub-line or its count', () => {
    const [, people, explorer, changes, commits, activity] = inspectorItems({ viewers: 2, changes: 379, commits: 9, unread: 2, chat: true, subs: { commits: '9 on feat/scoping-suggestions', people: '2 here now · 1 link' } })
    expect(itemTooltip(commits!)).toBe('Commits · 9 on feat/scoping-suggestions')
    expect(itemTooltip(people!)).toBe('People · 2 here now · 1 link · 2 unread')
    expect(itemTooltip(changes!)).toBe('Changes · 379')
    expect(itemTooltip(explorer!)).toBe('Explorer')
    expect(itemTooltip(activity!)).toBe('Activity')
  })

  it('polls fast for the view shown and slowly otherwise', () => {
    expect(pollInterval('changes', 'changes')).toBe(5000)
    expect(pollInterval('commits', 'commits')).toBe(10_000)
    expect(pollInterval('changes', 'commits')).toBe(30_000)
    expect(pollInterval('commits', null)).toBe(30_000)
  })

  it('collapses on the active item and opens on any other; a rail that cannot collapse re-picks', () => {
    expect(pickItem('commits', 'commits', true)).toEqual({ view: 'commits', open: false })
    expect(pickItem('commits', 'commits', false)).toEqual({ view: 'commits', open: true })
    expect(pickItem('people', 'commits', true)).toEqual({ view: 'people', open: true })
    expect(pickItem('commits', 'commits', true, false)).toEqual({ view: 'commits', open: true })
  })

  it('peopleIsOneItem: the rail lists People once, holding the chat; both tabs open it; its pill is the unread count while there is one', () => {
    const items = inspectorItems({ viewers: 3, changes: 0, commits: 0, unread: 0, chat: true })
    expect(items.filter((i) => i.label === 'People' || i.id === 'chat' || i.label === 'Chat')).toHaveLength(1)
    const people = items.find((i) => i.id === 'people')!
    expect(people).toMatchObject({ chat: true, count: 3 })
    expect(people.countOf).toBeUndefined()
    expect(itemTooltip(people)).toBe('People · 3 here')
    const unread = inspectorItems({ viewers: 3, changes: 0, commits: 0, unread: 4, chat: true }).find((i) => i.id === 'people')!
    expect(unread).toMatchObject({ count: 4, countOf: 'chat' })
    expect(itemTooltip(unread)).toBe('People · 4 unread')
    // ?tab=chat and ?tab=people, a palette's Open Chat of old: the same view, and the shown one collapses on either.
    expect(railView('chat')).toBe('people')
    expect(railView('people')).toBe('people')
    expect(pickItem('people', 'chat', true)).toEqual({ view: 'people', open: false })
    expect(pickItem('chat', 'people', true)).toEqual({ view: 'people', open: false })
  })

  it('drawsTheSessionView: its four sections in order, each code row copying its block and bringing it into view; the session page opens on it', () => {
    const panel = readFileSync(new URL('../components/SessionPanel.vue', import.meta.url), 'utf8')
    const t = panel.slice(panel.indexOf('<template>'))
    const order = ['>Session</h3>', '>Code in this chat · {{ details.codes.length }}</h3>', '>Tool calls</h3>', '>About Chat</h3>'].map((h) => t.indexOf(h))
    expect(order.every((i, n) => i > -1 && (n === 0 || i > order[n - 1]!))).toBe(true)
    for (const label of ['Agent', 'Host', 'Launched by', 'View', 'Approvals']) expect(t).toContain(`<dt class="text-muted">${label}</dt>`)
    expect(t).toContain('<section v-if="chat && details.codes.length"')
    expect(t).toContain('data-session-code-show @click="emit(\'showCode\', c.id)"')
    expect(t).toContain('<UButton v-if="c.copy !== null" label="Copy"')
    expect(t).toContain('class="flex-none pointer-coarse:min-h-11" data-session-code-copy @click="copy(c.copy)"')
    expect(t).toContain("No tool calls in this {{ chat ? 'chat' : 'session' }} yet. Files the agent reads or changes are listed here.")
    expect(t).toContain('<TouchedList v-else :rows="touched" class="-mx-4" @open="emit(\'openFile\', $event)" />')
    expect(t).toContain('<section v-if="details.about" class="mt-auto flex flex-col gap-1.5 border-t border-default pt-4 text-xs text-muted" data-session-about>')
    // The Files filter draws the same rows.
    const inspector = readFileSync(new URL('../components/SessionInspector.vue', import.meta.url), 'utf8')
    expect(inspector).toContain('<TouchedList v-else :rows="touched.rows.value" @open="emit(\'openFile\', { path: $event })" />')
    // With nothing kept, the session page opens the panel on Session; ?tab=session and the palette's row reach it, a sheet below xl.
    const page = readFileSync(new URL('../components/SessionBoard.vue', import.meta.url), 'utf8')
    expect(page).toContain("const tab = ref<InspectorView>('session')")
    // A server session's Host is the sidebar row's own word for where it runs, from the one constant.
    expect(page).toContain("host: hosted ? s.hostName || 'its host' : SERVER_WORD,")
    expect(page).toContain("session: 'session',")
    expect(page).toContain("['session', 'Open Session', 'i-lucide-info'],")
    expect(page).toContain('<USlideover v-if="!xl && sessionDetails" v-model:open="sessionSheet" side="right" title="Session"')
  })
})
