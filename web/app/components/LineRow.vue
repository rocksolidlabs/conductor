<script setup lang="ts">
import type { LineAction, LineEntry } from '~/utils/line'
import { barFact, factSentence } from '~/utils/barFact'
import { updateReadyWords } from '~/utils/desktop'
import { BAR_WORDS_PX, FACT_ALONE_PX, FACT_ONE_BUTTON_PX, lineRowHeight, NARROW_ROW_PX, oneLine, ROOM_CREWS_PX, ROOM_FACT_PX, ROOM_PX } from '~/utils/line'

/**
 * One line at the foot of the page (docs/design/system.md, Saying what happened, #1270): a row of its own whose height is kept all
 * day, so that nothing on the page moves when something is said. At its left what stands (a failure in amber until it is dismissed,
 * else a message with a button), at its end the passing word, then Earlier once something was said. The page's row (MessageLine) and
 * a dialog's own row draw the one store (useLineRow) alike.
 *
 * As a page's bar (`bar`, #1385, The bar at the foot) it holds, from left to right and always in this order: Earlier, there from the
 * first moment; what stands and the passing word; room; what is wrong with the app now, else an update that is ready (#1413, #1414);
 * what the machine has left and the crews take (LineRoom); Commands and Shortcuts, each with its key. On a phone's line, and in a bar
 * with no room for both (FACT_ALONE_PX), a lost connection stands in place of what was said, which waits behind Earlier.
 */
const props = defineProps<{
  /** Whose row: 'page', or a dialog's by its host's id. */
  where: string
  /** Inside a dialog, a slideover or a sheet, as its last row. */
  dialog?: boolean
  /** The page's row but on a touch screen below the wide layout: the bar at the foot. */
  bar?: boolean
  /** The bar offers Commands and Shortcuts (a layout that mounts both). */
  menus?: boolean
  /** The layout mounts the restart dialog Update opens: the bar says an update that is ready. */
  updates?: boolean
  /** The dialog draws its own divider above its last row: this row lies over it, one line, not two. */
  divided?: boolean
}>()

const row = useLineRow()
const store = row.store
const coarse = useMedia('(pointer: coarse)')
const wide = useMedia('(min-width: 40rem)')
const height = computed(() => lineRowHeight(coarse.value, props.bar))
const palette = usePalette()
const shortcuts = useShortcutsModal()

const root = useTemplateRef<HTMLElement>('root')
const width = ref(Infinity)
/** A row narrower than 640 px (a dialog, a phone) is the narrow form (rule 8.5). */
const narrow = computed(() => width.value < NARROW_ROW_PX)
/** The bar's presses show their words: a row with the room for them (BAR_WORDS_PX). */
const words = computed(() => width.value >= BAR_WORDS_PX)
function measure(el: HTMLElement) {
  width.value = el.getBoundingClientRect().width
}
let resize: ResizeObserver | undefined
onMounted(() => {
  const el = root.value
  if (!el) return
  measure(el)
  resize = new ResizeObserver(() => measure(el))
  resize.observe(el)
})
onBeforeUnmount(() => resize?.disconnect())

// What is wrong with the app now, on the page's own row alone: a fact, for as long as it lasts, not one of the line's messages. An
// update is said in a bar only, never on a phone's line.
const attention = useAttention()
const update = useDesktopUpdate()
const now = computed(() => (props.where === 'page' ? barFact({ lost: attention.lost.value, trying: attention.trying.value, update: props.bar && props.updates ? update.ready.value : '' }) : null))
const factWords = computed(() => (now.value ? factSentence(now.value) : ''))
/** A bar with no room for a message beside the fact. */
const tight = computed(() => props.bar && width.value < FACT_ALONE_PX)
/** What stands is the message that says once that this update is ready: the fact says the same. */
const announced = computed(() => !!update.ready.value && store.left?.kind === 'button' && store.left.title === updateReadyWords(update.ready.value).title)
/**
 * The fact as drawn. Where there is no room for both, an update, which stays for days, waits while anything else is said; a lost
 * connection never does.
 */
const fact = computed(() => (tight.value && now.value?.kind === 'update' && (store.word || (store.left && !announced.value)) ? null : now.value))
/** On a phone's line the fact stands alone, without its last piece. */
const factPieces = computed(() => (props.bar ? fact.value?.words : fact.value?.words.slice(0, 2)) ?? [])
const alone = computed(() => (!props.bar || tight.value) && !!fact.value)
function pressFact() {
  if (fact.value?.kind === 'update') update.restartFor.value = update.ready.value
  else attention.tryNow()
}
/**
 * The fact goes, or another takes its place, with the focus on its button (a held key would press the next one's): the focus goes to
 * Earlier, as after a Dismiss.
 */
watch(
  () => fact.value?.kind,
  async () => {
    if (!document.activeElement?.closest('[data-line-fact]')) return
    await nextTick()
    root.value?.querySelector<HTMLElement>('[data-line-earlier]')?.focus()
  },
)

const left = computed(() => (alone.value ? undefined : store.left))
const failure = computed(() => left.value?.kind === 'failure')
const word = computed(() => (alone.value ? null : store.word))
/** What the machine has left: where there is room for it, and in a narrower bar only while it is low and nothing else stands. */
const roomWidth = computed(() => width.value - (fact.value ? ROOM_FACT_PX : 0))
const room = computed(() => {
  const r = props.bar ? attention.room.value : null
  return r && (roomWidth.value >= ROOM_PX || (r.low && !left.value && !word.value && !fact.value)) ? r : null
})
/** Under a framed pane the row draws no hairline: the pane's frame is the edge; a failure's amber edge is drawn all the same. */
const underPane = computed(() => !props.dialog && row.panes.value.size > 0)
const edge = computed(() => (store.failures.length ? 'border-warning' : underPane.value ? 'border-transparent' : 'border-default'))

/** The mark: a failure's warning triangle, whatever its icon; else the caller's, muted (success's green); none when none. */
function mark(e: { kind?: string; icon?: string }): string | undefined {
  return e.kind === 'failure' ? 'i-lucide-triangle-alert' : e.icon
}
function markClass(e: { kind?: string; color?: string }): string {
  if (e.kind === 'failure') return 'text-warning'
  return e.color === 'success' ? 'text-success' : 'text-muted'
}
/** The message's own buttons on the row: at most two; in the narrow form a failure shows its Dismiss alone, a message its first. */
const rowActions = computed<LineAction[]>(() => {
  const e = left.value
  if (!e) return []
  const few = narrow.value || (props.bar && !!fact.value && width.value < FACT_ONE_BUTTON_PX)
  if (few) return failure.value ? [] : e.actions.slice(0, 1)
  return e.actions.slice(0, 2)
})
/**
 * What stands, in a bar that is not narrow, or beside a fact: a grid, whose least width is its mark, its buttons whole (their labels on
 * one line) and 60 px of its text, less on a row under 600 px (under 660 px beside an update, whose version is never cut). It gives way first, down to that (its `shrink` far over the word's), then
 * the passing word beside it, and only then the fact.
 */
const leftColumns = computed(() => {
  const e = left.value
  if (!e || !props.bar || (narrow.value && !fact.value)) return undefined
  const buttons = rowActions.value.length + (failure.value ? 1 : 0)
  const text = Math.min(60, Math.max(0, width.value - (fact.value?.kind === 'update' ? 600 : 540)))
  return { gridTemplateColumns: [mark(e) && 'auto', `minmax(${text}px, max-content)`, ...Array<string>(buttons).fill('auto')].filter(Boolean).join(' ') }
})
const whole = (e: { title: string; description: string }) => [e.title, e.description].filter((w) => w).join(' · ')

/** The live parts: there from the start and empty; a failure's words into the alert part, anything else's into the status part. */
// A dialog's row comes with the first thing said in it: its parts are drawn empty first, then given the words a frame later, so that
// they are heard.
const live = ref(false)
onMounted(() => requestAnimationFrame(() => (live.value = true)))
const spoken = computed(() => (live.value ? store.said : null))
const alertSaid = computed(() => (spoken.value?.part === 'alert' && store.failures.length ? spoken.value : null))
const statusSaid = computed(() => (spoken.value?.part === 'status' && (store.word || store.standing !== null) ? spoken.value : null))

function press(e: LineEntry, a: LineAction, ev: Event) {
  row.press(e.key, a, ev)
  row.open.value = null
}
/** Dismiss: the focus goes to the Dismiss of the failure that takes the left, else to Earlier (rule 10.3). */
async function dismiss(key: number) {
  const had = root.value?.contains(document.activeElement) ?? false
  row.dismiss(key)
  if (!had) return
  await nextTick()
  const next = root.value?.querySelector<HTMLElement>('[data-line-dismiss]') ?? root.value?.querySelector<HTMLElement>('[data-line-earlier]')
  next?.focus()
}

// Earlier: the panel above its button, a sheet on a phone. Open while the shared state names this row.
const open = computed({
  get: () => row.open.value === props.where,
  set: (v: boolean) => (row.open.value = v ? props.where : row.open.value === props.where ? null : row.open.value),
})
// The row became the bar, or is it no more (a touch screen turned): Earlier's button is another one, and the panel that hung on the one before closes.
watch(
  () => props.bar,
  () => (open.value = false),
)
const list = useTemplateRef<{ focusNewest: () => void }>('list')
let before: HTMLElement | null = null
watch(open, (o) => {
  if (o) {
    const active = document.activeElement as HTMLElement | null
    before = active && active !== document.body ? active : null
  }
})
function onOpenFocus(e: Event) {
  e.preventDefault()
  void nextTick(() => list.value?.focusNewest())
}
/** It closes with the focus back where it was before it opened. */
function onCloseFocus(e: Event) {
  if (before && before.isConnected) {
    e.preventDefault()
    before.focus({ preventScroll: true })
  }
  before = null
}
const earlier = computed(() => store.earlier)
const panelContent = computed(() => ({ side: 'top' as const, align: props.bar ? ('start' as const) : ('end' as const), sideOffset: 8, collisionPadding: 16, onOpenAutoFocus: onOpenFocus, onCloseAutoFocus: onCloseFocus }))
const sheetContent = computed(() => ({ onOpenAutoFocus: onOpenFocus, onCloseAutoFocus: onCloseFocus }))

const PANEL_UI = { content: 'w-[420px] max-w-[calc(100vw-2rem)] overflow-hidden rounded-lg data-[state=open]:animate-none data-[state=closed]:animate-none' }

/** The palette's key, as UKbd draws it: ⌘ K on a Mac, Ctrl K elsewhere. */
const COMMANDS_KEY = ['meta', 'K']
/** A press of the bar: 28 px with a mouse, a whole tap target on a touch screen. */
const pressClass = computed(() => (coarse.value ? 'min-h-11 min-w-11 justify-center' : 'h-7'))

/** Enter and Space on a press of the bar are its own: a page that has them as plain keys (the Roundhouse) would take them from it. */
function ownKeys(e: KeyboardEvent) {
  if (e.key === 'Enter' || e.key === ' ') e.stopPropagation()
}

function hover(on: boolean) {
  row.pause('hover', on)
}
</script>

<template>
  <div
    ref="root"
    role="region"
    aria-label="Messages"
    class="relative flex flex-none items-stretch border-t text-xs leading-4"
    :class="[edge, divided && '-mt-px']"
    :style="{ height: `${height}px` }"
    :data-line="dialog ? 'dialog' : 'page'"
    :data-line-narrow="narrow ? '' : undefined"
    :data-line-pane="underPane ? '' : undefined"
  >
    <!-- The bar's first part, there from the first moment and never dimmed. -->
    <UPopover v-if="bar" v-model:open="open" :content="panelContent" :ui="PANEL_UI">
      <IconButton label="Earlier" kbd="\" icon="i-lucide-history" color="neutral" variant="ghost" size="xs" side="top" class="my-auto me-1 flex-none text-muted" :class="[pressClass, words ? 'ms-4' : 'ms-2']" data-line-earlier @keydown="ownKeys">
        <template v-if="words">Earlier<UKbd v-if="!coarse" value="\" size="sm" /></template>
      </IconButton>
      <template #content>
        <LineEarlier ref="list" :entries="earlier" :coarse="coarse" data-line-panel @press="(k, a, ev) => press(store.entry(k)!, a, ev)" @dismiss="(k) => row.dismiss(k)" />
      </template>
    </UPopover>

    <div v-if="left" class="items-center gap-2.5 whitespace-nowrap pe-3" :class="[failure && 'bg-warning/10', bar ? 'ps-3' : 'ps-4 sm:ps-6', leftColumns ? 'grid shrink-[999999]' : 'flex min-w-0']" :style="leftColumns" :data-line-left="left.kind">
      <UIcon v-if="mark(left)" :name="mark(left)!" class="size-3.5 flex-none" :class="markClass(left)" aria-hidden="true" />
      <span v-if="coarse" class="flex min-w-0 flex-col" :title="whole(left)" data-line-text>
        <span class="truncate text-highlighted" :class="failure ? 'font-semibold' : 'font-medium'"><LineWords :text="left.title" /></span>
        <span v-if="left.description" class="truncate" :class="failure ? 'text-default' : 'text-muted'"><LineWords :text="oneLine(left.description)" /></span>
      </span>
      <span v-else class="min-w-0 truncate" :title="whole(left)" data-line-text>
        <span v-if="left.title" class="text-highlighted" :class="failure ? 'font-semibold' : 'font-medium'"><LineWords :text="left.title" /></span>
        <span v-if="left.description" :class="[left.title && 'ms-2.5', failure ? 'text-default' : 'text-muted']"><LineWords :text="oneLine(left.description)" /></span>
      </span>
      <template v-for="(a, i) in rowActions" :key="i">
        <UButton v-if="coarse" :to="a.to" variant="link" color="neutral" class="-mt-px h-11 flex-none self-start px-1" :aria-label="a.label" data-line-action @click="(ev: Event) => press(left!, a, ev)">
          <span class="rounded-md px-3 py-[7px] text-[13px] font-medium text-default ring ring-accented ring-inset">{{ a.label }}</span>
        </UButton>
        <UButton v-else :label="a.label" :icon="a.icon" :to="a.to" color="neutral" variant="outline" size="xs" class="flex-none bg-transparent py-0.5" data-line-action @click="(ev: Event) => press(left!, a, ev)" />
      </template>
      <template v-if="failure">
        <UButton v-if="coarse" variant="link" color="neutral" class="-mt-px h-11 flex-none self-start px-1" aria-label="Dismiss" data-line-dismiss @click="dismiss(left.key)">
          <span class="rounded-md px-3 py-[7px] text-[13px] font-medium text-default ring ring-warning/60 ring-inset">Dismiss</span>
        </UButton>
        <UButton v-else label="Dismiss" color="neutral" variant="outline" size="xs" class="flex-none bg-transparent py-0.5 text-default ring-warning/60!" data-line-dismiss @click="dismiss(left.key)" />
      </template>
    </div>

    <span v-if="!bar && !fact" class="min-w-0 flex-1" />

    <!-- A word comes at once and is replaced in place; when its time ends it leaves by its opacity alone (0 ms under reduced motion). -->
    <!-- Beside what stands it keeps its width, and the standing message's description is cut first; on a narrow row (a phone, a
         dialog) it gives way too, never under 80 px: its mark and a short word ("Copied") whole, a longer one cut at its end. In the
         bar it leaves 590 px of the row to the bar's presses and to what stands, and gives way further where what stands has no more
         than its least width (leftColumns), never under 80 px. -->
    <Transition leave-active-class="transition-opacity duration-200 motion-reduce:duration-0" leave-to-class="opacity-0">
      <span
        v-if="word"
        class="flex items-center gap-1.5 px-2.5"
        :class="[fact && 'shrink-[999]', left ? (narrow ? ['max-w-[480px]', fact && bar ? 'min-w-0' : 'min-w-20'] : bar ? 'max-w-[min(480px,calc(100%-590px))] min-w-20' : 'max-w-[480px] flex-none') : 'min-w-0']"
        data-line-word
        @pointerenter="hover(true)"
        @pointerleave="hover(false)"
      >
        <UIcon v-if="mark(word)" :name="mark(word)!" class="size-3.5 flex-none" :class="markClass(word)" aria-hidden="true" />
        <span class="min-w-0 truncate text-default" :title="whole(word)"><LineWords v-if="word.title" :text="word.title" /><span v-if="word.description" class="text-muted" :class="word.title && 'ms-1.5'"><LineWords :text="oneLine(word.description)" /></span></span>
      </span>
    </Transition>

    <span v-if="bar" class="min-w-0 flex-1" />

    <!-- What is wrong with the app now, after the bar's room: a message beside it comes and goes and moves nothing of it. Its words give
         way last, after a message's and a word's, a whole piece at a time from the end (each piece that has no room wraps out of the
         one line that shows); its button never. -->
    <div
      v-if="fact"
      :key="fact.kind"
      class="grid items-center gap-2 whitespace-nowrap"
      :class="[fact.tone === 'warning' && 'bg-warning/10', tight ? 'px-2' : 'px-3', bar ? ['grid-cols-[auto_minmax(0,max-content)_auto]', !tight && 'me-2'] : 'min-w-0 flex-1 grid-cols-[auto_minmax(0,1fr)_auto] ps-4']"
      :data-line-fact="fact.kind"
    >
      <UIcon :name="fact.icon" class="size-3.5 flex-none" :class="fact.tone === 'warning' ? 'text-warning' : 'text-muted'" aria-hidden="true" />
      <span class="flex h-4 min-w-0 flex-wrap overflow-hidden" :title="factWords" data-line-fact-words>
        <span v-for="(w, i) in factPieces" :key="i" class="max-w-full truncate" :class="i && fact.kind === 'lost' ? 'text-default' : 'font-semibold text-highlighted'"
          ><span v-if="i" class="whitespace-pre">{{ fact.kind === 'update' ? ' ' : i === 1 ? '  ' : '; ' }}</span
          >{{ w }}</span
        >
      </span>
      <UButton v-if="coarse" variant="link" color="neutral" class="-mt-px h-11 flex-none self-start px-1" :aria-label="fact.button" data-line-fact-press @keydown="ownKeys" @click="pressFact">
        <span class="min-w-[4.75rem] rounded-md px-3 py-[7px] text-center text-[13px] font-medium text-default ring ring-inset" :class="fact.tone === 'warning' ? 'ring-warning/60' : 'ring-accented'">{{ fact.button }}</span>
      </UButton>
      <UButton v-else :label="fact.button" color="neutral" variant="outline" size="xs" class="min-w-[4.25rem] flex-none justify-center bg-transparent py-0.5 text-default" :class="fact.tone === 'warning' && 'ring-warning/60!'" data-line-fact-press @keydown="ownKeys" @click="pressFact" />
    </div>

    <span v-if="room" class="my-auto flex-none" :class="words ? 'me-2' : 'me-1'" @keydown="ownKeys"><LineRoom :room="room" :crews="roomWidth >= ROOM_CREWS_PX" :coarse="coarse" /></span>

    <!-- The bar's two presses at the right end. On a touch screen there is no keyboard: Commands
         is its word, and the list of keys is not offered. -->
    <template v-if="bar">
      <div v-if="menus" class="flex flex-none items-center gap-1" :class="words ? 'pe-4' : 'pe-2'">
        <IconButton v-if="!words && !coarse" label="Commands" :kbd="COMMANDS_KEY" color="neutral" variant="ghost" size="xs" side="top" class="text-muted" :class="pressClass" data-line-commands @keydown="ownKeys" @click="palette.show()">
          <UKbd v-for="k in COMMANDS_KEY" :key="k" :value="k" size="sm" />
        </IconButton>
        <UButton v-else aria-label="Commands" color="neutral" variant="ghost" size="xs" class="text-muted" :class="pressClass" data-line-commands @keydown="ownKeys" @click="palette.show()">
          Commands<span v-if="!coarse" class="flex items-center gap-0.5"><UKbd v-for="k in COMMANDS_KEY" :key="k" :value="k" size="sm" /></span>
        </UButton>
        <template v-if="!coarse">
          <IconButton v-if="!words" label="Shortcuts" kbd="?" color="neutral" variant="ghost" size="xs" side="top" class="text-muted" :class="pressClass" data-line-shortcuts @keydown="ownKeys" @click="shortcuts.show()">
            <UKbd value="?" size="sm" />
          </IconButton>
          <UButton v-else aria-label="Shortcuts" color="neutral" variant="ghost" size="xs" class="text-muted" :class="pressClass" data-line-shortcuts @keydown="ownKeys" @click="shortcuts.show()">
            Shortcuts<UKbd value="?" size="sm" />
          </UButton>
        </template>
      </div>
    </template>

    <template v-if="!bar && earlier.length">
      <UPopover v-if="wide" v-model:open="open" :portal="!dialog" :content="panelContent" :ui="PANEL_UI">
        <IconButton label="Earlier" kbd="\" icon="i-lucide-history" color="neutral" variant="ghost" size="xs" side="top" class="my-auto me-4 flex-none text-muted sm:me-6" :class="coarse ? 'min-h-11 min-w-11 justify-center' : 'py-0.5'" data-line-earlier>
          <span v-if="!narrow">Earlier</span>
        </IconButton>
        <template #content>
          <LineEarlier ref="list" :entries="earlier" :coarse="coarse" data-line-panel @press="(k, a, ev) => press(store.entry(k)!, a, ev)" @dismiss="(k) => row.dismiss(k)" />
        </template>
      </UPopover>
      <template v-else>
        <IconButton label="Earlier" kbd="\" icon="i-lucide-history" color="neutral" variant="ghost" size="xs" side="top" class="my-auto me-1 flex-none justify-center text-muted" :class="coarse ? 'min-h-11 min-w-11' : 'py-0.5'" data-line-earlier @click="open = !open">
          <span v-if="!narrow">Earlier</span>
        </IconButton>
        <UDrawer v-model:open="open" title="Earlier" direction="bottom" :content="sheetContent" :ui="{ content: 'line-sheet animate-none! transition-none!', container: 'p-0 gap-0', header: 'px-4 pt-4 pb-2' }" data-line-earlier-sheet>
          <template #body>
            <LineEarlier ref="list" :entries="earlier" :coarse="coarse" data-line-panel @press="(k, a, ev) => press(store.entry(k)!, a, ev)" @dismiss="(k) => row.dismiss(k)" />
          </template>
        </UDrawer>
      </template>
    </template>

    <!-- The live parts, there from the start and empty, after what the row draws: a failure's words, and anything else's. -->
    <span class="sr-only" role="alert" data-line-alert><span v-if="alertSaid" :key="alertSaid.n">{{ alertSaid.text }}</span></span>
    <span class="sr-only" role="status" data-line-status><span v-if="statusSaid" :key="statusSaid.n">{{ statusSaid.text }}</span></span>
    <!-- The fact's own part: read once as it comes, whatever is said beside it. The messages keep the row's one status role. -->
    <span class="sr-only" aria-live="polite" aria-atomic="true" data-line-fact-said>{{ live ? factWords : '' }}</span>
  </div>
</template>
