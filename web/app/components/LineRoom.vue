<script setup lang="ts">
import type { Room } from '~/utils/protocol'
import { diskAndMemory, sizeWords } from '~/utils/room'

/**
 * What this machine has left, and what the crews take of it, in the bar at the foot (docs/design/system.md, The bar at the foot): a
 * quiet button, amber while it is low and the next crew waits. A press opens which crew takes what.
 */
const props = defineProps<{
  room: Room
  /** There is room for what the crews take too (ROOM_CREWS_PX). */
  crews?: boolean
  /** A touch screen: a whole tap target. */
  coarse?: boolean
}>()

const live = useAttention()
const nameOf = (run: string) => live.runNames.value[run] || run
const free = computed(() => diskAndMemory(props.room.diskFreeBytes, props.room.memoryAvailableBytes))
/** Nothing for a machine no crew has worked on. */
const taken = computed(() => diskAndMemory(props.room.diskBytes || null, props.room.memoryBytes || null))
const rows = computed(() => [
  ...props.room.crews.map((c) => ({ key: c.run, name: nameOf(c.run), to: `/runs/${encodeURIComponent(c.run)}`, disk: c.diskBytes, memory: c.memoryBytes as number | null })),
  ...(props.room.leftBytes ? [{ key: 'left', name: 'Ended crews, not merged', to: undefined, disk: props.room.leftBytes, memory: null }] : []),
  ...(props.room.packagesBytes ? [{ key: 'packages', name: 'Packages they share', to: undefined, disk: props.room.packagesBytes, memory: null }] : []),
])
const open = ref(false)
</script>

<template>
  <UPopover v-if="free" v-model:open="open" :content="{ side: 'top', align: 'end', sideOffset: 8, collisionPadding: 16 }" :ui="{ content: 'w-96 max-w-[calc(100vw-2rem)] rounded-lg p-3 data-[state=open]:animate-none data-[state=closed]:animate-none' }">
    <UButton color="neutral" variant="ghost" size="xs" class="flex-none gap-3 font-normal tabular-nums" :class="[coarse ? 'min-h-11' : 'h-7', room.low ? 'bg-warning/10 text-default' : 'text-muted']" data-line-room :data-line-room-low="room.low ? '' : undefined">
      <span class="flex items-center gap-1.5"><UIcon v-if="room.low" name="i-lucide-triangle-alert" class="size-3.5 text-warning" aria-hidden="true" />Free: {{ free }}</span>
      <span v-if="crews && taken">Crews: {{ taken }}</span>
    </UButton>
    <template #content>
      <div class="flex max-h-[min(480px,60vh)] flex-col gap-2 overflow-y-auto text-xs" data-line-room-panel>
        <p v-if="room.low" class="rounded-md bg-warning/10 px-2.5 py-2 text-default" data-line-room-why>The next crew waits: {{ room.low }}. It starts by itself.</p>
        <table class="w-full tabular-nums">
          <thead class="text-muted">
            <tr>
              <th class="pb-1 text-start font-normal">On this machine</th>
              <th class="w-20 pb-1 text-end font-normal">Disk</th>
              <th class="w-20 pb-1 text-end font-normal">RAM</th>
            </tr>
          </thead>
          <tbody>
            <tr class="font-medium text-highlighted">
              <td class="py-1">Free</td>
              <td class="text-end">{{ room.diskFreeBytes === null ? '' : sizeWords(room.diskFreeBytes) }}</td>
              <td class="text-end">{{ room.memoryAvailableBytes === null ? '' : sizeWords(room.memoryAvailableBytes) }}</td>
            </tr>
            <tr class="border-t border-default font-medium text-highlighted">
              <td class="py-1">Crews</td>
              <td class="text-end">{{ sizeWords(room.diskBytes) }}</td>
              <td class="text-end">{{ sizeWords(room.memoryBytes) }}</td>
            </tr>
            <tr v-for="r in rows" :key="r.key" :data-line-room-row="r.key">
              <td class="max-w-0 truncate py-1 ps-3">
                <NuxtLink v-if="r.to" :to="r.to" class="hover:underline" :title="r.name" @click="open = false">{{ r.name }}</NuxtLink>
                <template v-else>{{ r.name }}</template>
              </td>
              <td class="text-end">{{ sizeWords(r.disk) }}</td>
              <td class="text-end">{{ r.memory === null ? '' : sizeWords(r.memory) }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </template>
  </UPopover>
</template>
