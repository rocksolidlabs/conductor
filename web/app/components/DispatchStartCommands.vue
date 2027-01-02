<script setup lang="ts">
import type { CommandEdits } from '~/utils/ticketPlan'

/**
 * What Conductor runs for a ticket's ready-made crew, each box to change (#1503): the commands, one a line, the files that git does not
 * keep and the tests left to the project's own CI. `edits` is the parent's own object, changed in place. `offered`: files in the project's
 * folder that git does not keep, each one press away; none is named unless the person names it.
 */
const props = defineProps<{ edits: CommandEdits; offered?: readonly string[]; busy: boolean }>()
const e = computed(() => props.edits)
const mono = { base: 'font-mono text-xs' }
const left = computed(() => (props.offered ?? []).filter((f) => !e.value.files.split('\n').some((l) => l.trim() === f)))
function bring(file: string) {
  e.value.files = [e.value.files.trimEnd(), file].filter(Boolean).join('\n')
}
</script>

<template>
  <div class="flex flex-col gap-3">
    <div class="grid gap-3 lg:grid-cols-3">
      <UFormField label="Setup" description="What a fresh copy needs first.">
        <UTextarea v-model="e.setup" :rows="2" autoresize :maxrows="10" class="w-full" :ui="mono" spellcheck="false" :disabled="busy" data-start-draft-setup />
      </UFormField>
      <UFormField label="Build" description="Work that does not build goes back at once.">
        <UTextarea v-model="e.builds" :rows="2" autoresize :maxrows="10" class="w-full" :ui="mono" spellcheck="false" :disabled="busy" data-start-draft-builds />
      </UFormField>
      <UFormField label="Tests" description="Run while the work is checked.">
        <UTextarea v-model="e.checks" :rows="2" autoresize :maxrows="10" class="w-full" :ui="mono" spellcheck="false" :disabled="busy" data-start-draft-checks />
      </UFormField>
    </div>
    <div class="grid gap-3 lg:grid-cols-2">
      <UFormField label="Files git doesn't keep" description="Such as .env. Each folder of the crew gets a copy, which its agents can read.">
        <UTextarea v-model="e.files" :rows="2" autoresize :maxrows="10" class="w-full" :ui="mono" spellcheck="false" :disabled="busy" data-start-draft-files />
        <div v-if="left.length" class="mt-1.5 flex flex-wrap gap-1.5">
          <UButton v-for="f in left" :key="f" :label="f" icon="i-lucide-plus" size="xs" color="neutral" variant="outline" :disabled="busy" :data-start-draft-offered="f" @click="bring(f)" />
        </div>
      </UFormField>
      <UFormField label="Left to your CI" description="Tests that do not run here. Every result says so.">
        <UTextarea v-model="e.ci" :rows="2" autoresize :maxrows="10" class="w-full" :disabled="busy" data-start-draft-ci />
      </UFormField>
    </div>
    <p class="text-xs text-muted">One a line. A command runs at most an hour; <code>cd web && npm test</code> runs one in a folder.</p>
  </div>
</template>
