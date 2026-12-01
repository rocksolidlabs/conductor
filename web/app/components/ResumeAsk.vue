<script setup lang="ts">
import { resumeAskWords, resumedWords, resumeEach, type SessionSummary } from '~/utils/history'

/**
 * The question before a resume from a record (History's rule: a resume asks first), for the start screen and the sidebar's Exited
 * (#1213): "Resume <name>?" for one row, "Resume 2 sessions?" with the names under it for Resume all; Keep it and Resume. One row
 * resumes as the palette does (useRecordResume: "<name> resumed" and its page). Several resume in turn, opening nothing: one line,
 * "2 sessions resumed", and each one the server refused says the single Resume's words and stays listed.
 */
const asking = defineModel<SessionSummary[] | null>('asking', { default: null })

const router = useRouter()
const toast = useToast()
const { resume } = useRecordResume({ go: (to) => void router.push(to) })

const busy = ref(false)
const open = computed({
  get: () => !!asking.value?.length,
  set: (v) => !v && !busy.value && (asking.value = null),
})
const rows = computed(() => asking.value ?? [])
const title = computed(() => (rows.value.length ? resumeAskWords(rows.value) : ''))

async function yes() {
  const list = rows.value
  if (!list.length || busy.value) return
  busy.value = true
  try {
    if (list.length === 1) await resume(list[0]!.id, list[0]!.name)
    else {
      const { started } = await resumeEach(list, (r) => resume(r.id, r.name, true))
      const words = resumedWords(started)
      if (words) toast.add({ title: words, icon: 'i-lucide-history', color: 'success' })
    }
  } finally {
    busy.value = false
    asking.value = null
  }
}
</script>

<template>
  <UModal v-model:open="open" :title="title" :ui="{ footer: 'justify-end' }" data-resume-ask>
    <template v-if="rows.length > 1" #body>
      <ul class="flex flex-col gap-1 text-sm" data-resume-names>
        <li v-for="r in rows" :key="r.id" class="[overflow-wrap:anywhere]" :data-resume-name-of="r.id">{{ r.name }}</li>
      </ul>
    </template>
    <template #footer>
      <UButton label="Keep it" color="neutral" variant="outline" :disabled="busy" data-resume-keep @click="open = false" />
      <UButton label="Resume" color="primary" :loading="busy" data-resume-yes @click="yes" />
    </template>
  </UModal>
</template>
