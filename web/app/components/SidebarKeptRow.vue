<script setup lang="ts">
import { endedWords, endNotSeen, type SessionSummary } from '~/utils/history'
import { shortCwd } from '~/utils/sessions'
import { statusOfKey } from '~/utils/status'
import type { KeptRow } from '~/utils/sidebar'

/**
 * A row of Exited from the start screen's list (#1213): an ended session the server no longer lists, drawn as Exited's other rows
 * are: its name, the exited mark, the agent's initials in the dashed chip and "ended 2h ago" (the start screen's words), its folder
 * as its tooltip. It opens its record. Resume beside the link is the start screen's (`resume`: the list asks first); for an end not
 * seen it is Resume… and opens the record, which asks there. No hover actions, no menu, no long-press sheet: there is nothing running
 * to share or stop.
 */
const props = withDefaults(defineProps<{ row: KeptRow; now: number; focused?: boolean }>(), { focused: false })
const emit = defineEmits<{ resume: [record: SessionSummary] }>()

const route = useRoute()
const r = computed(() => props.row.record)
const to = computed(() => `/history/sessions/${encodeURIComponent(r.value.id)}`)
const current = computed(() => route.path === to.value)
const lost = computed(() => endNotSeen(r.value))
const exited = statusOfKey('exited')
</script>

<template>
  <li
    class="group relative flex flex-col rounded-md"
    :class="[current && 'bg-default border border-default shadow-xs', focused && 'ring-2 ring-primary/40']"
    :data-sidebar-row="row.id"
    data-row-kind="kept"
    data-row-state="exited"
    :data-row-focused="focused ? '' : undefined"
  >
    <div class="flex items-center gap-1">
      <NuxtLink
        :to="to"
        class="flex min-w-0 flex-1 flex-col gap-0.5 rounded-md px-2.5 py-1.5 transition-colors"
        :class="!current && 'hover:bg-canvas-hover'"
        :aria-current="current ? 'page' : undefined"
        :title="shortCwd(r.cwd)"
      >
        <span class="flex min-w-0 items-center gap-1.5">
          <span class="truncate text-sm font-medium" :class="!current && 'text-muted'" data-row-name>{{ r.name }}</span>
          <StatusMark :status="exited" class="ml-auto" />
        </span>
        <span class="flex min-w-0 items-center gap-1.5 text-[11px] text-muted" data-row-meta-line>
          <SidebarInitials :agent-id="r.agent.id" exited />
          <span class="min-w-0 truncate tabular-nums" data-row-exit-line>{{ endedWords(r, now) }}</span>
        </span>
      </NuxtLink>
      <IconButton
        :label="lost ? 'Resume…' : 'Resume'"
        icon="i-lucide-history"
        size="xs"
        color="neutral"
        variant="outline"
        class="relative z-10 mr-1.5 flex-none pointer-coarse:size-11 pointer-coarse:mr-0 pointer-coarse:justify-center"
        data-kept-resume
        @click.stop.prevent="emit('resume', r)"
      />
    </div>
  </li>
</template>
