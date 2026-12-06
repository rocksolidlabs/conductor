<script setup lang="ts">
import type { TouchedRow } from '~/utils/touched'
import { opIcon, touchedWords } from '~/utils/touched'

/**
 * The files the agent touched, one row each (design 4e; round 13, G1): what it did as an icon, the path with its folder dimmed, the
 * words of what it did; a press opens the file (`open`, its absolute path). Activity's Files filter and the Session view draw it.
 */
defineProps<{ rows: TouchedRow[] }>()
const emit = defineEmits<{ open: [path: string] }>()
</script>

<template>
  <ul class="py-1" data-files-touched>
    <li v-for="r in rows" :key="r.abs">
      <button type="button" class="flex w-full items-center gap-2 px-3 py-1 text-left text-sm hover:bg-elevated" :data-touched="r.abs" :data-touched-op="r.op" @click="emit('open', r.abs)">
        <UIcon :name="opIcon(r.op)" class="size-3.5 flex-none text-muted" />
        <span class="min-w-0 flex-1 truncate font-mono" data-mono="path"><span class="text-muted">{{ r.dir }}</span>{{ r.name }}</span>
        <span class="flex-none text-[11px] text-muted">{{ touchedWords(r) }}</span>
      </button>
    </li>
  </ul>
</template>
