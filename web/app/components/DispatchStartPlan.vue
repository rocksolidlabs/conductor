<script setup lang="ts">
import type { TicketDraft } from '~/composables/useTicketDraft'
import { yoloWords } from '~/utils/dispatchPlans'
import { sameCommands } from '~/utils/ticketPlan'
import { beforeWords, type TicketStart } from '~/utils/ticketStart'

/**
 * The plan of a ticket's Start as it was drafted, every part of it to change (#1333): the done lines, the person's own word for word before
 * the drafted ones, what is left out, the approach, the open questions with room to answer, and the commands, one a line, with the files
 * that git does not keep and the tests left to the project's CI. Those are shown once in a project: after an approved plan they are a
 * line that names its ticket, which opens them again (#1503). The edits are
 * the draft's own object (useTicketDraft), so they outlast this view. Nothing is written or run from here: "Approve and start" is the
 * parent's (DispatchStart). `split`: the draft also says how to split the ticket, which the person passed by and may go back to.
 */
const props = defineProps<{ draft: TicketDraft; start: TicketStart | null; busy: boolean; asking: boolean; problem: string; blocked: boolean; split: boolean }>()
defineEmits<{ approve: []; again: []; split: [] }>()

const e = computed(() => props.draft.edits)
/** Whether the run's agents work without their prompts: the ready-made crew takes the server's own setting. Unknown until read. */
const yolo = ref<ReturnType<typeof yoloWords> | null>(null)
const api = useSessions()
onMounted(async () => {
  try {
    yolo.value = yoloWords(!!(await api.catalogInfo()).yoloDefault)
  } catch {
    // Said on the run and on the plan once it is made; the approval does not wait for it.
  }
})
function dropQuestion(i: number) {
  e.value.questions.splice(i, 1)
  e.value.answers.splice(i, 1)
}

const before = computed(() => props.start?.before)
const open = ref(false)
/** The commands stand as the plan before had them, and nobody asked to change them. */
const settled = computed(() => !open.value && !!before.value && sameCommands(e.value, before.value))
</script>

<template>
  <div class="flex flex-col gap-3 border-t border-default pt-3" data-start-draft>
    <p class="text-sm">The plan, to change or approve. Nothing is built and no command is run before you approve it.</p>
    <UFormField label="Done lines" description="What must hold for the ticket to be done. Saved as its acceptance criteria.">
      <UTextarea v-model="e.acceptance" :rows="3" autoresize :maxrows="16" class="w-full" :disabled="busy" data-start-draft-acceptance />
    </UFormField>
    <div class="grid gap-3 lg:grid-cols-2">
      <UFormField label="Approach">
        <UTextarea v-model="e.approach" :rows="3" autoresize :maxrows="14" class="w-full" :disabled="busy" data-start-draft-approach />
      </UFormField>
      <UFormField label="Left out">
        <UTextarea v-model="e.leftOut" :rows="3" autoresize :maxrows="14" class="w-full" :disabled="busy" data-start-draft-left-out />
      </UFormField>
    </div>
    <fieldset v-if="e.questions.length" class="flex flex-col gap-2" data-start-draft-questions>
      <legend class="mb-1 text-sm font-medium">Open questions</legend>
      <UFormField v-for="(q, i) in e.questions" :key="i" :label="q" :ui="{ label: 'font-normal [overflow-wrap:anywhere]' }">
        <div class="flex items-center gap-1">
          <UInput v-model="e.answers[i]" class="min-w-0 flex-1" placeholder="Your answer, or leave it to the builder" :disabled="busy" :data-start-draft-answer="i" />
          <IconButton icon="i-lucide-x" color="neutral" variant="ghost" size="sm" label="Remove the question" :disabled="busy" @click="dropQuestion(i)" />
        </div>
      </UFormField>
    </fieldset>
    <div v-if="settled" class="flex flex-wrap items-center gap-2" data-start-draft-before>
      <p class="min-w-0 text-sm [overflow-wrap:anywhere]">{{ beforeWords(before!) }}</p>
      <UButton label="Change" size="xs" color="neutral" variant="outline" :disabled="busy" data-start-draft-change @click="open = true" />
    </div>
    <DispatchStartCommands v-else :edits="e" :offered="start?.offered" :busy="busy" />
    <p v-if="start?.manifest" class="text-xs text-muted" data-start-draft-manifest>Where the project's <span class="font-mono" data-mono="path">conductor.manifest.json</span> names setup or tests, those are run instead.</p>
    <p v-if="start?.firstCommit" class="text-sm" data-start-draft-first-commit>This folder has no commit yet. Approving makes its first one, of every file that git doesn't ignore but those you name above.</p>
    <p v-if="yolo" class="text-xs" :class="yolo.tone === 'warning' ? 'text-warning' : 'text-muted'" data-start-draft-yolo>{{ yolo.label }}: {{ yolo.words }}</p>
    <p v-if="problem" class="text-sm text-error [overflow-wrap:anywhere]" data-start-draft-problem>{{ problem }}</p>
    <div class="flex flex-wrap items-center gap-2">
      <UButton label="Approve and start" icon="i-lucide-play" :loading="busy" :disabled="!!problem || blocked || asking" data-start-approve @click="$emit('approve')" />
      <UButton label="Plan again" icon="i-lucide-rotate-cw" color="neutral" variant="ghost" :loading="asking" :disabled="busy" data-start-again @click="$emit('again')" />
      <UButton v-if="split" label="Split it instead" icon="i-lucide-split" color="neutral" variant="ghost" :disabled="busy || asking" data-start-split-instead @click="$emit('split')" />
    </div>
  </div>
</template>
