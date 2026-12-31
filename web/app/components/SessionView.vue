<script setup lang="ts">
import type { SessionInfo } from '~/composables/useSessions'
import type { SessionBoardHandle } from '~/components/SessionBoard.vue'
import { SESSION_SHORTCUTS, useShortcutsModal } from '~/composables/useShortcuts'
import { overlayShown } from '~/composables/useOverlaid'
import { READ_SAID, stripRunOf } from '~/utils/memberStrip'

/**
 * A session's page (UX3 R72), its own or a crew's member's in its run's place: one board (SessionBoard) and what belongs to the window,
 * the address, the tab's title, the page's keys, its groups in the shortcuts list and the command menu, the way back. `sessionId` is
 * the session it shows. `leave`, given the session as first read, before anything of it is drawn and before its terminal connects,
 * names an address to go to instead (by replace): a crew's member read on its old address lands inside its crew; a session that is not
 * the run's, asked for on a run's page, goes to its own. `strayTo`: where a session whose read fails (gone, or refused) is drawn
 * instead of here (a crew's page sends it to its own page).
 */
const props = defineProps<{ sessionId: string; leave?: (s: SessionInfo) => string | undefined; strayTo?: (id: string) => string }>()
/** The board's functions, read when called: empty until it is mounted and after it has gone. */
const board = useTemplateRef<SessionBoardHandle>('board')

const router = useRouter()
/**
 * Goes to `to` in this address's place, marked as the session's read's own word (READ_SAID): the page it lands on waits for its own
 * read rather than the live list, so a list and a read that disagree move the page once, not back and forth.
 */
function goAway(to: string) {
  const r = router.resolve(to)
  void router.replace({ path: r.path, query: r.query, state: { [READ_SAID]: props.sessionId } })
}
/** The board's first read asks whether the session is drawn elsewhere (`null`: the read failed): true, and the page is moving there. */
function elsewhere(s: SessionInfo | null): boolean {
  const to = s ? props.leave?.(s) : props.strayTo?.(props.sessionId)
  if (to) goAway(to)
  return !!to
}
// The address's words, as strings: the board opens on them, and follows them as they change. Never written back.
const route = useRoute()
const word = (q: unknown) => (typeof q === 'string' ? q : undefined)

// The name as the board tells it, from its setup on: a rename, here or anywhere, shows at once.
const name = ref('Session')
useHead({ title: name })

// A crew member carries its crew (UX3 R12): the strip in the board's head, from the moment the session says it is a member, until the
// run turns out gone (no longer held by the server, or a Brakeman turn's).
const stripGone = ref('')
function memberRun(s: SessionInfo | null): string {
  const r = stripRunOf(s)
  return r && r !== stripGone.value ? r : ''
}

useShortcutsModal().registerPage(SESSION_SHORTCUTS)
useFoldKeys(() => board.value?.fold())
// S shares and X asks to stop the session this page is on (#303): X opens the palette on the page's Stop row, asking.
// The S that completes the layout's G S chord is the chord's, not this page's (each defineShortcuts hears the key on its own).
const lastChord = useState<number>('lastChordAt', () => 0)
const askStop = () => board.value?.askStop()
defineShortcuts({
  s: () => Date.now() - lastChord.value > 150 && board.value?.share(),
  x: askStop,
  alt_x: { usingInput: true, handler: askStop },
})
/** Ctrl+` (by the key's place, as VS Code reads it): the Shell, the cursor in it; from the shell, back to the agent. Nothing where no Shell is. */
function onShellKey(e: KeyboardEvent) {
  if (e.code !== 'Backquote' || !e.ctrlKey || e.altKey || e.metaKey || e.shiftKey || e.isComposing) return
  // A dialog, a menu or a list of choices open (the page's keys' own rule, useOverlaid): its keys are its own, this one too. One
  // kept in the page hidden, as an editor keeps its closed list of suggestions, is not open (overlayShown).
  if (!board.value?.hasShell() || overlayShown()) return
  e.preventDefault()
  e.stopPropagation()
  if (e.repeat) return
  board.value.shellKey()
}
// Added once the board is mounted, after its held key's listener, which drops a held key's repeats before this one hears them.
onMounted(() => window.addEventListener('keydown', onShellKey, true))
onBeforeUnmount(() => window.removeEventListener('keydown', onShellKey, true))

// This page's group in the command palette (#302), which the board builds. Read when the palette opens, never before.
const palette = usePalette()
palette.registerPage(() => board.value?.commands() ?? null)

// A move allowed is the person's: from then on nothing the board asked for acts, though the next page may still be loading (UX3 R72).
function going(): boolean {
  const ok = board.value?.mayLeave() ?? true
  if (ok) board.value?.leaving()
  return ok
}
onBeforeRouteLeave(() => going())
onBeforeRouteUpdate((to, from) => (to.params.id === from.params.id && to.query.session === from.query.session) || going())
</script>

<template>
  <SessionBoard ref="board" :session-id="sessionId" :elsewhere="elsewhere" :show-tab="word(route.query.tab)" :open-path="word(route.query.open)" :open-line="word(route.query.line)" @name="name = $event" @ask-stop="palette.askRow('page:stop')">
    <!-- A member's way back is its strip's: above (UX3 R12), or in the bar on a very wide header (UX3 R12b). -->
    <template #above="{ session, gone, inline }">
      <MemberStrip v-if="memberRun(session) && !gone && !inline" :run-id="memberRun(session)" :session-id="sessionId" @gone="stripGone = memberRun(session)" />
    </template>
    <template #leading="{ session, gone, inline, room }">
      <MemberStrip v-if="memberRun(session) && !gone && inline" inline :room="room" :run-id="memberRun(session)" :session-id="sessionId" @gone="stripGone = memberRun(session)" />
      <IconButton v-if="!memberRun(session)" icon="i-lucide-arrow-left" color="neutral" variant="ghost" label="Back to the list" class="lg:hidden" to="/sessions" data-back-to-list />
    </template>
  </SessionBoard>
</template>
