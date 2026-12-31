<script setup lang="ts">
/** The model and the effort of the shared launch (useNewWork): in Launch agent's More options, and under New work's line for Who. */
const { selected, takesAccount, model, modelError, modelNames, efforts, effort } = useNewWork()
const modelListId = useId()
// A menu holds no empty value: the agent's own choice has a word of its own.
const OWN = 'own'
const effortItems = computed(() => [{ value: OWN, label: "The agent's choice" }, ...efforts.value.map((value) => ({ value, label: value }))])
const effortPick = computed({ get: () => effort.value || OWN, set: (v: string) => (effort.value = v === OWN ? '' : v) })
</script>

<template>
  <div v-if="takesAccount || efforts.length" class="grid gap-4 sm:grid-cols-2">
    <UFormField v-if="takesAccount" label="Model" name="model" :error="modelError || undefined" data-launch-model>
      <ModelField v-model="model" :agent="selected ? { id: selected.id, name: selected.name, version: selected.identity?.version } : null" :recent="modelNames" placeholder="The agent's choice" autocapitalize="off" autocorrect="off" spellcheck="false" :list="modelNames.length ? modelListId : undefined" data-launch-model-input />
      <datalist v-if="modelNames.length" :id="modelListId" data-launch-model-names>
        <option v-for="n in modelNames" :key="n" :value="n" />
      </datalist>
    </UFormField>
    <UFormField v-if="efforts.length" label="Effort" name="effort" data-launch-effort>
      <USelect v-model="effortPick" :items="effortItems" class="w-full" aria-label="Effort" data-launch-effort-select />
    </UFormField>
  </div>
</template>
