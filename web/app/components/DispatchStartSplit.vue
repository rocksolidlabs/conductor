<script setup lang="ts">
import { ticketPath } from '~/utils/dispatch'
import type { SplitPart } from '~/utils/ticketPlan'

/**
 * How a very big ticket could be split, as its plan's draft proposes it: the pieces in the order to build them, and the choice. Nothing is
 * made before the press; then each piece is a ticket of its own under this one, and the next to build is started from here. Kept whole, the
 * ticket's own plan is shown in its place (DispatchStart).
 */
const props = defineProps<{ parts: readonly SplitPart[]; next: string; busy: boolean }>()
defineEmits<{ split: []; whole: []; start: [key: string] }>()
const left = computed(() => props.parts.filter((p) => !p.key).length)
</script>

<template>
  <div class="flex flex-col gap-3 border-t border-default pt-3" data-start-split>
    <p class="text-sm">{{ left ? `This is a big ticket. It could be ${parts.length} smaller ones, each built and checked by itself:` : `Split into ${parts.length} tickets, each built and checked by itself:` }}</p>
    <ol class="flex list-decimal flex-col gap-2 ps-5 text-sm marker:text-muted">
      <li v-for="p in parts" :key="p.index" class="[overflow-wrap:anywhere]" :data-start-part="p.key ?? ''">
        <NuxtLink v-if="p.key" :to="ticketPath(p.key)" class="hover:underline"><span class="font-mono text-xs text-muted" data-mono="id">{{ p.key }}</span> {{ p.item.title }}</NuxtLink>
        <span v-else class="font-medium">{{ p.item.title }}</span>
        <MarkdownPreview v-if="p.item.description" :text="p.item.description" dir="" :relative-links="false" class="px-0! py-0! text-sm *:my-0.5!" />
      </li>
    </ol>
    <div class="flex flex-wrap items-center gap-2">
      <UButton v-if="left" :label="left < parts.length ? 'Make the rest' : `Split it into ${parts.length} tickets`" icon="i-lucide-split" :loading="busy" data-start-split-press @click="$emit('split')" />
      <UButton v-else-if="next" :label="`Start ${next}`" icon="i-lucide-play" data-start-next @click="$emit('start', next)" />
      <UButton :label="left ? 'Keep it whole' : 'Start it whole instead'" color="neutral" variant="outline" :disabled="busy" data-start-whole @click="$emit('whole')" />
    </div>
  </div>
</template>
