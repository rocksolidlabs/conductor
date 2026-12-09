<script setup lang="ts">
import { evidenceParts } from '~/utils/line'

/** Words the line says, a run that starts like an address or a path (http://, https://, ~/, /) in the code font (rule 5.9). */
defineProps<{ text: string }>()
</script>

<template>
  <template v-for="(p, i) in evidenceParts(text)" :key="i"><span v-if="p.mono" class="font-mono text-[11.5px]" data-mono="path">{{ p.text }}</span><template v-else>{{ p.text }}</template></template>
</template>
