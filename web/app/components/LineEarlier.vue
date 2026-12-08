<script setup lang="ts">
import type { LineAction, LineEntry } from '~/utils/line'
import { clockTime } from '~/utils/crewWords'
import { earlierActions, evidenceParts } from '~/utils/line'

/**
 * Earlier's list (docs/design/system.md, Saying what happened, #1270): everything said in this window since it was opened, the oldest
 * at the top and the newest nearest the line, each with its mark, its title, its time, its words whole and its buttons. A failure
 * not yet dismissed is amber, with Dismiss; one dismissed is muted. Drawn in the panel above the row's end, or in the sheet on a phone.
 */
const props = defineProps<{
  entries: LineEntry[]
  /** A touch screen: every button 44 px tall. */
  coarse?: boolean
}>()
const emit = defineEmits<{ press: [key: number, action: LineAction, e: Event]; dismiss: [key: number] }>()

/** Its time: 24-hour, the day's short name before it when it was not today. */
function when(at: number): string {
  const d = new Date(at)
  const today = new Date()
  const sameDay = d.getFullYear() === today.getFullYear() && d.getMonth() === today.getMonth() && d.getDate() === today.getDate()
  const time = clockTime(at)
  return sameDay ? time : `${new Intl.DateTimeFormat(undefined, { weekday: 'short' }).format(d)} ${time}`
}

const waiting = (e: LineEntry) => e.kind === 'failure' && !e.dismissed
function mark(e: LineEntry): string | undefined {
  return e.kind === 'failure' ? 'i-lucide-triangle-alert' : e.icon
}
function markClass(e: LineEntry): string {
  if (waiting(e)) return 'text-warning'
  if (e.kind !== 'failure' && e.color === 'success') return 'text-success'
  return 'text-muted'
}

const list = useTemplateRef<HTMLOListElement>('list')
/** Scrolled to its end, the focus on the newest entry's first button, or on that entry when it has none (rule 7.10). */
function focusNewest() {
  const el = list.value
  if (!el) return
  el.scrollTop = el.scrollHeight
  const last = el.querySelector<HTMLElement>('li:last-child')
  const target = last?.querySelector<HTMLElement>('button, a[href]') ?? last
  target?.focus({ preventScroll: true })
}
defineExpose({ focusNewest })
void props
</script>

<template>
  <ol ref="list" class="flex max-h-[min(480px,60vh)] flex-col overflow-y-auto text-xs" aria-label="Earlier" data-line-earlier-list>
    <li
      v-for="e in entries"
      :key="e.key"
      tabindex="-1"
      class="flex flex-col gap-[3px] border-default px-3 py-[9px] outline-none not-first:border-t focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-primary"
      :class="waiting(e) ? 'bg-warning/10' : ''"
      :data-line-entry="e.kind"
      :data-line-waiting="waiting(e) ? '' : undefined"
    >
      <div class="flex items-center gap-2">
        <UIcon v-if="mark(e)" :name="mark(e)!" class="size-3.5 flex-none" :class="markClass(e)" aria-hidden="true" />
        <span v-else class="size-3.5 flex-none" aria-hidden="true" />
        <span class="min-w-0 flex-1 font-semibold [overflow-wrap:anywhere]" :class="e.kind === 'failure' && e.dismissed ? 'text-muted' : 'text-highlighted'">{{ e.title }}</span>
        <time class="flex-none text-[11.5px] tabular-nums" :class="waiting(e) ? 'text-default' : 'text-muted'" :datetime="new Date(e.at).toISOString()">{{ when(e.at) }}</time>
      </div>
      <p v-if="e.description" class="ps-[22px] whitespace-pre-line [overflow-wrap:anywhere]" :class="waiting(e) ? 'text-default' : 'text-muted'">
        <template v-for="(p, i) in evidenceParts(e.description)" :key="i"><span v-if="p.mono" class="font-mono text-[11.5px]" data-mono="path">{{ p.text }}</span><template v-else>{{ p.text }}</template></template>
      </p>
      <div v-if="earlierActions(e).length || waiting(e)" class="flex flex-wrap gap-1.5 ps-[22px] pt-0.5">
        <UButton
          v-for="(a, i) in earlierActions(e)"
          :key="i"
          :label="a.label"
          :icon="a.icon"
          :to="a.to"
          color="neutral"
          variant="outline"
          size="xs"
          :class="coarse ? 'min-h-11 text-[13px]' : 'py-0.5'"
          data-line-action
          @click="(ev: Event) => emit('press', e.key, a, ev)"
        />
        <UButton
          v-if="waiting(e)"
          label="Dismiss"
          color="neutral"
          variant="outline"
          size="xs"
          class="bg-transparent text-default ring-warning/60!"
          :class="coarse ? 'min-h-11 text-[13px]' : 'py-0.5'"
          data-line-dismiss
          @click="emit('dismiss', e.key)"
        />
      </div>
    </li>
  </ol>
</template>
