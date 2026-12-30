<script setup lang="ts">
import type { ReplyTaken } from '~/utils/reply'
import { sessionMeta } from '~/utils/sessions'
import { howLong, rowHere, rowWord, sessionOpen, stateSince, type SessionRow } from '~/utils/sidebar'
import { sessionStatus } from '~/utils/status'
import { sessionTarget } from '~/utils/actions'
import { sessionResumeOffered } from '~/utils/runs'
import { rowMenuItems, rowPrompt, sessionLive, stopQuestion } from '~/utils/sidebarActions'
import { isPinned, pinSession, unpinSession } from '~/utils/pins'

/**
 * One session in the list, in two lines (#1400): its name, who wrote in it last (ChatUnreadFace), its status mark (StatusMark of
 * sessionStatus) and, at the far right, how long it has been in that state; then what it does (the state's word, cut only once the
 * rest is), its agent (the initials as a small chip, and its name), its machine with a laptop when that is another one, "2 here"
 * while others look at it, and Yolo's mark. What it asks stands between the two, whole (#187): wrapped over its lines, never cut.
 * The path is the row's tooltip. An exited row says how it ended,
 * with Resume beside the link (a link holds no button). Hovering offers Share, Stop and More in place of the mark and the time; Stop
 * asks first, in the row; a right-click or a long press opens the same menu as More. A prompt is answered in the row, below the
 * link: its choices as numbered buttons, or a reply field. The list drives the keys: `focused` marks the row they act on,
 * `confirming` (a model: the hover Stop sets it too) shows the question.
 */
const props = withDefaults(defineProps<{ row: SessionRow; now: number; needsDot?: boolean; busy?: boolean; focused?: boolean; big?: boolean; narrow?: boolean; panelOpen?: boolean }>(), { needsDot: true, busy: false, focused: false, big: false, narrow: false, panelOpen: false })
const emit = defineEmits<{ answerOpen: [row: SessionRow]; share: [row: SessionRow]; stop: [row: SessionRow]; yard: [row: SessionRow]; openRun: [row: SessionRow]; answer: [row: SessionRow, index: number, question: string | undefined]; reply: [row: SessionRow, text: string, question: string | undefined, taken: ReplyTaken]; sheet: [row: SessionRow] }>()

// A touch long press (500 ms, design 3e) opens the row's sheet; the context menu is the mouse's and a coarse pointer's own is off.
const coarse = useMedia('(pointer: coarse)')
let press: number | undefined
function pressStart(e: PointerEvent) {
  if (e.pointerType !== 'touch') return
  window.clearTimeout(press)
  press = window.setTimeout(() => emit('sheet', props.row), 500)
}
function pressEnd() {
  window.clearTimeout(press)
}
const route = useRoute()
const router = useRouter()
// A link to a session opens its place; the member already open is the page's own address (UX3 R72).
const placeOf = useSessionPlace()

const s = computed(() => props.row.session)
const status = computed(() => sessionStatus(s.value, props.now))
const current = computed(() => sessionOpen(route.path, s.value.id, route.query))
const word = computed(() => rowWord(props.row))
const here = computed(() => rowHere(s.value, current.value))
const since = computed(() => stateSince(s.value))
const live = computed(() => sessionLive(s.value.status))
const confirming = defineModel<boolean>('confirming', { default: false })
const question = computed(() => stopQuestion({ kind: 'session', name: s.value.name }))
const prompt = computed(() => rowPrompt(props.row))
/** In a narrow sidebar the question is two lines here and whole, with its controls, in the panel beside the row (SidebarRowPanel). */
const clamped = computed(() => props.narrow && !!props.row.prompt)

const target = computed(() => sessionTarget(s.value, live.value))
// Rename… opens the one dialog (#318), on the session as the row shows it; Clone… and Clone with options… theirs (#434).
const renameModal = useRenameModal()
const cloneModal = useCloneModal()
// An exited server session's row ends with Resume, outside the link; the hover actions stop short of it (#257).
const attention = useAttention()
const resumable = computed(() => props.row.state === 'exited' && s.value.kind === 'server' && sessionResumeOffered(s.value, attention.runOf))
// The Share tooltip, shown on hover or focus, would stay up once the share dialog closed and gave the focus back to the button:
// a click mutes it until the pointer leaves the button (#137).
const shareTip = ref(false)
const shareTipMuted = ref(false)
// More's menu is open while the list says so: a row drawn anew in another section (its turn ended, it asks) keeps it open.
const menuOpen = useRowMenu(() => `s:${s.value.id}`)
// Pin to top and Unpin (utils/pins.ts): the pinned sessions are the list's first group.
const ui = useUiState()
const pinned = computed(() => isPinned(ui.pins.value, s.value.id))
const menu = computed(() =>
  rowMenuItems({ ...target.value, pinned: pinned.value }, {
    pin: () => ui.setPins(pinSession(ui.pins.value, s.value)),
    unpin: () => ui.setPins(unpinSession(ui.pins.value, s.value.id)),
    open: () => router.push(placeOf(s.value.id, {}, s.value)),
    openRun: () => emit('openRun', props.row),
    share: () => emit('share', props.row),
    yard: () => emit('yard', props.row),
    rename: () => renameModal.show(s.value),
    clone: () => cloneModal.show(s.value),
    cloneWithOptions: () => void cloneModal.withOptions(s.value),
    stop: () => {
      // The question unmounts the dropdown before it can tell the list it closed.
      menuOpen.value = false
      askedByMenu = lastInputWasKey()
      confirming.value = true
    },
  }),
)

// The row's own Stop button: its click says whether a key (or an assistive press) made it.
const stopAsk = useStopAsk()
function askFromButton(e: MouseEvent) {
  stopAsk.note(e.detail === 0)
  confirming.value = true
}

// The question goes, by Cancel or by Stop: the focus is left on the row when the question took it, or when the button was pressed
// with a key. A pointer's press on a pointer's question moves nothing. A Stop that fails leaves the person on the row.
async function leave(e: MouseEvent) {
  const row = (e.currentTarget as HTMLElement).closest('[data-sidebar-row]')
  confirming.value = false
  if (!stopAsk.took() && e.detail) return
  await nextTick()
  row?.querySelector<HTMLElement>('a[href]')?.focus()
}

// The context menu holds the focus until it has closed, and then gives it back to where it was: a question asked from it takes it
// here, one chosen with a key. A menu that asked nothing, dismissed over a question already showing, gives it back as it does by itself (to Cancel, say).
let askedByMenu = false
function onContextOpen(open: boolean) {
  if (open) askedByMenu = false
}
const rowRoot = useTemplateRef<HTMLElement>('rowRoot')
function keepQuestion(e: Event) {
  if (!askedByMenu || !confirming.value) return
  askedByMenu = false
  e.preventDefault()
  stopAsk.take(rowRoot.value?.querySelector<HTMLElement>('[data-confirm-stop]'))
}

function confirmStop(e: MouseEvent) {
  void leave(e)
  emit('stop', props.row)
}
</script>

<template>
  <UContextMenu :content="{ onCloseAutoFocus: keepQuestion }" @update:open="onContextOpen" :items="menu" :disabled="coarse">
    <!-- The open session's box is the row's, so that a prompt answered below the link sits inside it. -->
    <li ref="rowRoot"
      class="group relative flex flex-col rounded-md [-webkit-touch-callout:none]"
      :class="[current && 'bg-default border border-default shadow-xs', focused && 'ring-2 ring-primary/40']"
      :data-sidebar-row="`s:${s.id}`"
      data-row-kind="session"
      :data-row-state="row.state"
      :data-row-focused="focused ? '' : undefined"
      @pointerdown="pressStart"
      @pointerup="pressEnd"
      @pointercancel="pressEnd"
      @pointermove="pressEnd"
      @contextmenu="(e: Event) => coarse && e.preventDefault()"
    >
      <div class="flex items-center gap-1">
      <NuxtLink
        :to="placeOf(s.id, {}, s)"
        class="flex min-w-0 flex-1 flex-col justify-center gap-0.5 rounded-md px-2.5 py-1 transition-colors"
        :class="[!current && 'hover:bg-canvas-hover', big ? 'min-h-14.5' : 'min-h-12.25']"
        :aria-current="current ? 'page' : undefined"
        :title="sessionMeta(s, now)"
      >
          <span class="flex min-w-0 items-center gap-1.5">
            <!-- An exited row is drawn whole, its name muted: never faded (the UX review's P16). -->
            <span class="truncate" :class="[big ? 'text-base' : 'text-sm', row.state === 'needs' ? 'font-semibold' : 'font-medium', row.state === 'exited' && !current && 'text-muted']" data-row-name>{{ s.name }}</span>
            <EventMarkBadge :session-id="s.id" :finished="status.key === 'finished'" />
            <slot name="pill" />
            <ChatUnreadFace :session-id="s.id" />
            <!-- The mark and the time give way to the actions on hover; the mark's word is its label and its title. The time's box
                 holds "47 min", so that the marks line up down the list. -->
            <span class="ml-auto flex flex-none items-center gap-1.5 group-hover:opacity-0">
              <StatusMark :status="status" :quiet="!needsDot" />
              <time class="text-right text-muted tabular-nums" :class="big ? 'min-w-11 text-sm' : 'min-w-9 text-[11px]'" :datetime="since" :title="`Since ${new Date(since).toLocaleString()}`" data-row-time>{{ howLong(since, now) }}</time>
            </span>
          </span>
          <template v-if="confirming">
            <span class="text-xs font-medium text-highlighted" data-row-stop-confirm>{{ question.title }}</span>
            <span class="text-[11px] leading-snug text-muted">{{ question.detail }}</span>
          </template>
          <template v-else>
            <!-- The question wrapped over its lines, a long token (a command, a URL) breaking rather than overflowing (#187). In a
                 sidebar 280 px wide and wider it is whole here, its controls below; narrower, a question at the server's bound (500
                 bytes, session.MaxAttentionMessage) would be two dozen lines, so it is two here and whole in the panel beside the row,
                 which focus opens and the Answer button below opens with the focus in it (owner decision 7): never a clamp without
                 the panel, so the tail is one press away for the keyboard and a touch screen alike. -->
            <span v-if="row.prompt" class="break-words text-xs" :class="clamped && 'line-clamp-2'" :data-row-clamped="clamped ? '' : undefined" data-row-prompt>{{ row.prompt.message }}</span>
            <!-- The second line. The agent and its machine take only the room the rest leaves (their basis 0), so they are cut first and
                 the word only once they have none; the chip names the agent all the same. -->
            <span class="flex min-w-0 items-center gap-1.5 text-muted" :class="big ? 'text-[13px]' : 'text-[11px]'" data-row-meta-line>
              <span v-if="row.state === 'exited'" class="min-w-0 truncate" data-row-exit-line>{{ word }}</span>
              <span v-else class="min-w-0 truncate" :title="status.word" data-status-word>{{ word }}</span>
              <SidebarInitials :agent-id="s.agentId" :exited="row.state === 'exited'" />
              <span class="flex min-w-0 flex-1 basis-0 items-center overflow-hidden whitespace-pre font-mono" data-row-meta>
                <span class="min-w-0 truncate" :title="s.agentId">{{ s.agentId }}</span>
                <template v-if="row.machine"> · <span class="inline-flex min-w-0 items-center gap-1" :data-row-machine="row.machine">
                  <UIcon name="i-lucide-laptop" class="size-3 flex-none" :aria-label="`Hosted on ${row.machine}`" /><span class="min-w-0 truncate" :title="row.machine">{{ row.machine }}</span>
                </span></template>
              </span>
              <span v-if="here" class="flex-none tabular-nums" data-row-here>{{ here }}</span>
              <YoloBadge v-if="s.yolo" lit />
            </span>
          </template>
      </NuxtLink>
      <!-- On a touch screen a 44 px target, as the kept rows' Resume beside it in Exited (#1213). -->
      <ResumeButton v-if="resumable" :session="s" icon-only size="xs" class="relative z-10 mr-1.5 pointer-coarse:mr-0 pointer-coarse:size-11 pointer-coarse:justify-center" />
      </div>
      <!-- The confirm's buttons sit below the link, after its words, never over them; the hover actions beside the link: a link holds no button. -->
      <span v-if="confirming" class="flex items-center justify-end gap-1 px-1.5 pb-1.5" data-row-stop-buttons>
        <UButton :label="question.keep" size="xs" color="neutral" variant="ghost" data-keep-stop @click="leave" />
        <UButton :label="question.confirm" icon="i-lucide-square" size="xs" color="error" :loading="busy" data-confirm-stop @click="confirmStop" />
      </span>
      <!-- On a resumable row the bar is centred vertically, as the arrow beside the link is, so the … and the arrow share one centre
           and sit side by side at the edge (#331), 6 px apart: on a touch screen beside the 44 px arrow (#1213); a running row's bar
           sits at the top beside its first line. Not shown, it takes no press: a tap there opens the row (#1425). -->
      <span
        v-else
        class="absolute flex items-center gap-0.5 rounded-md bg-default/95 p-0.5 pointer-events-none opacity-0 shadow-xs ring ring-default transition-opacity focus-within:pointer-events-auto focus-within:opacity-100 group-hover:pointer-events-auto group-hover:opacity-100"
        :class="resumable ? 'right-9 top-1/2 -translate-y-1/2 pointer-coarse:right-12.5' : 'right-1.5 top-1.5'"
        data-row-actions
      >
        <UTooltip v-if="live" text="Share" :open="shareTip && !shareTipMuted" @update:open="(o: boolean) => (shareTip = o)">
          <UButton icon="i-lucide-share-2" size="xs" color="neutral" variant="ghost" :aria-label="`Share ${s.name}`" data-row-share @click="shareTipMuted = true; emit('share', row)" @pointerleave="shareTipMuted = false" />
        </UTooltip>
        <UTooltip v-if="live" text="Stop">
          <UButton icon="i-lucide-square" size="xs" color="neutral" variant="ghost" :aria-label="`Stop ${s.name}`" data-row-stop @click="askFromButton" />
        </UTooltip>
        <UDropdownMenu v-model:open="menuOpen" :items="menu" :content="{ align: 'end' }">
          <IconButton icon="i-lucide-ellipsis" size="xs" color="neutral" variant="ghost" :label="`More for ${s.name}`" data-row-more />
        </UDropdownMenu>
      </span>
      <div v-if="prompt && !confirming && clamped" class="px-2.5 pb-1.5">
        <UButton
          label="Answer"
          icon="i-lucide-message-square-reply"
          size="xs"
          color="neutral"
          variant="outline"
          :aria-expanded="panelOpen"
          aria-haspopup="dialog"
          :aria-label="`Answer ${s.name}'s question`"
          data-row-answer-open
          @click="emit('answerOpen', row)"
        />
      </div>
      <SidebarPrompt :draft-key="row.session.id" v-else-if="prompt && !confirming" :prompt="prompt" :busy="busy" :big="big" @answer="(i, q) => emit('answer', row, i, q)" @reply="(text, q, taken) => emit('reply', row, text, q, taken)" />
    </li>
  </UContextMenu>
</template>
