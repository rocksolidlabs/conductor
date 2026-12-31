import { existsSync, readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'

// The page and the board on it (#1432), read as text: what the board may not reach for, and what its page holds.
const read = (path: string) => readFileSync(new URL(path, import.meta.url), 'utf8')
const board = read('./SessionBoard.vue')
const page = existsSync(new URL('./SessionView.vue', import.meta.url)) ? read('./SessionView.vue') : ''

describe("a session's board", () => {
  it('looks for its own elements in itself, never in the whole page', () => {
    expect(board).not.toContain('document.querySelector')
    expect(read('./EditorArea.vue')).not.toContain('document.querySelector')
  })
  it("calls nothing that is the window's: no address, no title, no page's keys, no command menu", () => {
    for (const call of ['useRoute', 'useRouter', 'onBeforeRouteLeave', 'onBeforeRouteUpdate', 'navigateTo', 'useHead', 'defineShortcuts', 'useFoldKeys', 'usePalette', 'useShortcutsModal']) {
      expect(board, call).not.toMatch(new RegExp(`\\b${call}\\(`))
    }
    expect(board).toContain('useEditorTabs({ keys: false })')
  })

  it('draws no way back: its page fills `above` and `leading`', () => {
    expect(board).not.toContain('<MemberStrip')
    expect(board).not.toContain('to="/sessions"')
    expect(board).toContain('<slot name="above"')
    expect(board).toContain('<slot name="leading"')
  })
})

describe("a session's page", () => {
  it("owns what is the window's: the address, both guards, the title, the keys, the shortcuts list, the command menu", () => {
    for (const call of ['useRoute()', 'useRouter()', 'onBeforeRouteLeave(', 'onBeforeRouteUpdate(', 'useHead(', 'usePalette()', 'useFoldKeys(', 'registerPage(SESSION_SHORTCUTS)']) expect(page, call).toContain(call)
    expect(page).toContain('Date.now() - lastChord.value > 150')
    // Added when mounted, after the board's own listener on the window, which drops a held key's repeats before it.
    expect(page).toContain("onMounted(() => window.addEventListener('keydown', onShellKey, true))")
  })

  it('draws one board, at once and as it is: no condition, no key, no terminal of its own', () => {
    const tags = page.match(/<SessionBoard\b[^>]*>/g) ?? []
    expect(tags).toHaveLength(1)
    expect(tags[0]).not.toMatch(/\sv-if=|\s:key=/)
    expect(page).not.toContain('<LazySessionBoard')
    expect(page).not.toContain('<TerminalView')
  })

  it("is drawn by the session's own address and by its run's, each keyed by the session", () => {
    expect(read('../pages/sessions/[id].vue')).toContain('<SessionView v-if="!leaving" :key="id" :session-id="id" :leave="placeOf" />')
    expect(read('../pages/runs/[run].vue')).toContain('<SessionView v-if="openId && !leaving" :key="openId" :session-id="openId" :leave="notThisRun" :stray-to="ownPage" />')
  })
})
