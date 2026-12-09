<script setup lang="ts">
import type { LineAction, LineEntry } from '~/utils/line'
import { lineRowHeight, NARROW_ROW_PX, oneLine } from '~/utils/line'

/**
 * One line at the foot of the page (docs/design/system.md, Saying what happened, #1270): a row of its own whose height is kept all
 * day, so that nothing on the page moves when something is said. At its left what stands (a failure in amber until it is dismissed,
 * else a message with a button), at its end the passing word, then Earlier. The page's row (MessageLine) and a dialog's own row
 * draw the one store (useLineRow) alike.
 */
const props = defineProps<{
  /** Whose row: 'page', or a dialog's by its host's id. */
  where: string
  /** Inside a dialog, a slideover or a sheet, as its last row. */
  dialog?: boolean
  /** The dialog draws its own divider above its last row: this row lies over it, one line, not two. */
  divided?: boolean
}>()

const row = useLineRow()
const store = row.store
const coarse = useMedia('(pointer: coarse)')
const wide = useMedia('(min-width: 40rem)')
const height = computed(() => lineRowHeight(coarse.value))

const root = useTemplateRef<HTMLElement>('root')
/** A row narrower than 640 px (a dialog, a phone) is the narrow form (rule 8.5). */
const narrow = ref(false)
let resize: ResizeObserver | undefined
onMounted(() => {
  const el = root.value
  if (!el) return
  narrow.value = el.getBoundingClientRect().width < NARROW_ROW_PX
  resize = new ResizeObserver(() => (narrow.value = el.getBoundingClientRect().width < NARROW_ROW_PX))
  resize.observe(el)
})
onBeforeUnmount(() => resize?.disconnect())

const left = computed(() => store.left)
const failure = computed(() => left.value?.kind === 'failure')
const word = computed(() => store.word)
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
  if (narrow.value) return failure.value ? [] : e.actions.slice(0, 1)
  return e.actions.slice(0, 2)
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

// Earlier: the panel above the row's end, a sheet on a phone. Open while the shared state names this row.
const open = computed({
  get: () => row.open.value === props.where,
  set: (v: boolean) => (row.open.value = v ? props.where : row.open.value === props.where ? null : row.open.value),
})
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
const panelContent = computed(() => ({ side: 'top' as const, align: 'end' as const, sideOffset: 8, collisionPadding: 16, onOpenAutoFocus: onOpenFocus, onCloseAutoFocus: onCloseFocus }))
const sheetContent = computed(() => ({ onOpenAutoFocus: onOpenFocus, onCloseAutoFocus: onCloseFocus }))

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
    <div v-if="left" class="flex min-w-0 items-center gap-2.5 ps-4 pe-3 sm:ps-6" :class="failure && 'bg-warning/10'" :data-line-left="left.kind">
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

    <span class="min-w-0 flex-1" />

    <!-- A word comes at once and is replaced in place; when its time ends it leaves by its opacity alone (0 ms under reduced motion). -->
    <!-- Beside what stands it keeps its width, and the standing message's description is cut first; on a narrow row (a phone, a
         dialog) it gives way too, never under 80 px: its mark and a short word ("Copied") whole, a longer one cut at its end. -->
    <Transition leave-active-class="transition-opacity duration-200 motion-reduce:duration-0" leave-to-class="opacity-0">
      <span
        v-if="word"
        class="flex items-center gap-1.5 px-2.5"
        :class="left ? (narrow ? 'max-w-[480px] min-w-20' : 'max-w-[480px] flex-none') : 'min-w-0'"
        data-line-word
        @pointerenter="hover(true)"
        @pointerleave="hover(false)"
      >
        <UIcon v-if="mark(word)" :name="mark(word)!" class="size-3.5 flex-none" :class="markClass(word)" aria-hidden="true" />
        <span class="min-w-0 truncate text-default" :title="whole(word)"><LineWords v-if="word.title" :text="word.title" /><span v-if="word.description" class="text-muted" :class="word.title && 'ms-1.5'"><LineWords :text="oneLine(word.description)" /></span></span>
      </span>
    </Transition>

    <template v-if="earlier.length">
      <UPopover v-if="wide" v-model:open="open" :portal="!dialog" :content="panelContent" :ui="{ content: 'w-[420px] max-w-[calc(100vw-2rem)] overflow-hidden rounded-lg data-[state=open]:animate-none data-[state=closed]:animate-none' }">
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
  </div>
</template>
