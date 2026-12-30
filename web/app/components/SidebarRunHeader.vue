<script setup lang="ts">
import { blockSubtitle, runOpen, type RunBlock } from '~/utils/sidebar'
import { rowMenuItems, stopQuestion } from '~/utils/sidebarActions'

/**
 * The header of a run block (design 3b, 3c): the play icon (amber while a member needs you, as the amber dot is), the run's own
 * name or its crew's, and when it started with how many agents. It opens the run page. `open` marks the run of the page open now
 * (the run page, or a member's page), which the list scrolls to. Hovering offers Share run, Stop run and Open run; Stop asks
 * first, in the row; a right-click or a long press opens the same menu. The list drives the keys: `focused` marks the header
 * they act on, `confirming` (a model: the hover Stop sets it too) shows the question.
 */
const props = withDefaults(defineProps<{ block: RunBlock; needsDot?: boolean; open?: boolean; busy?: boolean; focused?: boolean }>(), { needsDot: true, open: false, busy: false, focused: false })
const emit = defineEmits<{ share: [block: RunBlock]; stop: [block: RunBlock]; sheet: [block: RunBlock] }>()

// A touch long press (500 ms, design 3e) opens the header's sheet; the context menu is the mouse's.
const coarse = useMedia('(pointer: coarse)')
let press: number | undefined
function pressStart(e: PointerEvent) {
  if (e.pointerType !== 'touch') return
  window.clearTimeout(press)
  press = window.setTimeout(() => emit('sheet', props.block), 500)
}
function pressEnd() {
  window.clearTimeout(press)
}
const route = useRoute()
const router = useRouter()
const current = computed(() => runOpen(route.path, props.block.runId, route.query))
const amber = computed(() => props.block.state === 'needs' && props.needsDot)
const live = computed(() => !props.block.stoppedAt && props.block.state !== 'exited')
const confirming = defineModel<boolean>('confirming', { default: false })
const question = computed(() => stopQuestion({ kind: 'run', name: props.block.title }))
const menu = computed(() =>
  rowMenuItems(
    { kind: 'run', name: props.block.title, live: live.value },
    { open: () => router.push(`/runs/${encodeURIComponent(props.block.runId)}`), share: () => emit('share', props.block), stop: () => { askedByMenu = lastInputWasKey(); confirming.value = true } },
  ),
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
  emit('stop', props.block)
}
</script>

<template>
  <UContextMenu :content="{ onCloseAutoFocus: keepQuestion }" @update:open="onContextOpen" :items="menu" :disabled="coarse">
    <div ref="rowRoot"
      class="group relative flex flex-col rounded-md [-webkit-touch-callout:none]"
      :class="focused && 'ring-2 ring-primary/40'"
      :data-row-focused="focused ? '' : undefined"
      @pointerdown="pressStart"
      @pointerup="pressEnd"
      @pointercancel="pressEnd"
      @pointermove="pressEnd"
      @contextmenu="(e: Event) => coarse && e.preventDefault()"
    >
      <NuxtLink
        :to="`/runs/${encodeURIComponent(block.runId)}`"
        class="flex min-w-0 flex-1 items-center gap-2 rounded-md px-2.5 py-1.5 transition-colors"
        :class="current ? 'bg-default border border-default shadow-xs' : 'hover:bg-canvas-hover'"
        :aria-current="current ? 'page' : undefined"
        :title="`${block.title} · ${blockSubtitle(block)}`"
        data-sidebar-run-group
        :data-sidebar-run-open="open || current ? '' : undefined"
      >
        <UIcon name="i-lucide-play" class="size-4 flex-none" :class="amber ? 'text-warning' : 'text-muted'" :data-run-play="amber ? 'needs' : undefined" />
        <span class="flex min-w-0 flex-1 flex-col">
          <span class="flex min-w-0 items-center gap-1.5">
            <span class="truncate text-sm font-semibold text-highlighted">{{ block.title }}</span>
            <slot name="pill" />
            <ChatUnreadPill :run-id="block.runId" />
          </span>
          <template v-if="confirming">
            <span class="text-xs font-medium text-highlighted" data-run-stop-confirm>{{ question.title }}</span>
            <span class="text-[11px] leading-snug text-muted">{{ question.detail }}</span>
          </template>
          <span v-else class="truncate text-[11px] text-muted tabular-nums" :data-sidebar-run-subtitle="block.runId">{{ blockSubtitle(block) }}</span>
        </span>
      </NuxtLink>
      <span v-if="confirming" class="flex items-center justify-end gap-1 px-1.5 pb-1.5" data-run-stop-buttons>
        <UButton :label="question.keep" size="xs" color="neutral" variant="ghost" data-keep-stop @click="leave" />
        <UButton :label="question.confirm" icon="i-lucide-square" size="xs" color="error" :loading="busy" data-confirm-stop @click="confirmStop" />
      </span>
      <!-- Not shown, the buttons take no press, as a session row's (#1425). -->
      <span
        v-else
        class="absolute right-1.5 top-1.5 flex items-center gap-0.5 rounded-md bg-default/95 p-0.5 pointer-events-none opacity-0 shadow-xs ring ring-default transition-opacity focus-within:pointer-events-auto focus-within:opacity-100 group-hover:pointer-events-auto group-hover:opacity-100"
        data-run-actions
      >
        <UTooltip v-if="live" text="Share run">
          <UButton icon="i-lucide-share-2" size="xs" color="neutral" variant="ghost" :aria-label="`Share run ${block.title}`" data-run-share @click="emit('share', block)" />
        </UTooltip>
        <UTooltip v-if="live" text="Stop run">
          <UButton icon="i-lucide-square" size="xs" color="neutral" variant="ghost" :aria-label="`Stop run ${block.title}`" data-run-stop @click="askFromButton" />
        </UTooltip>
        <UTooltip text="Open run">
          <UButton icon="i-lucide-arrow-up-right" size="xs" color="neutral" variant="ghost" :aria-label="`Open run ${block.title}`" data-run-open @click="router.push(`/runs/${encodeURIComponent(block.runId)}`)" />
        </UTooltip>
      </span>
    </div>
  </UContextMenu>
</template>
