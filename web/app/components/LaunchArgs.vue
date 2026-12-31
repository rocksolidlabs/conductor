<script setup lang="ts">
import { joinArgv } from '~/utils/argv'

/** The arguments typed for the shared launch (useNewWork), and what the launch then runs: in the dialog and in New work's box. */
withDefaults(defineProps<{ label?: string }>(), { label: 'Extra arguments' })
const { state, selected, takesAccount, model, modelTwice, argsShown, argsProblem, recipeArgs, runsView } = useNewWork()
</script>

<template>
  <div v-if="argsShown" class="flex flex-col gap-1.5">
    <UFormField
      :label="label"
      name="args"
      :hint="selected?.allowArgs ? undefined : 'this agent takes no extra arguments now'"
      :help="selected?.allowArgs ? undefined : 'Recorded at its launch: the server refuses a clone with them; clear them to clone without'"
      :error="modelTwice || undefined"
      data-launch-args-field
    >
      <AgentArgsField v-model="state.args" :agent="selected?.allowArgs ? { id: selected.id, name: selected.name, version: selected.identity?.version } : null" :model-field="takesAccount" :yolo-args="recipeArgs" :cwd="state.cwd" above @problem="argsProblem = $event" autocapitalize="off" autocorrect="off" spellcheck="false" data-launch-args />
    </UFormField>
    <p v-if="selected?.allowArgs && runsView.argv.length" class="text-xs text-muted [overflow-wrap:anywhere]" data-launch-runs>
      Runs: <code class="font-mono" data-mono="command">{{ joinArgv(runsView.argv) }}</code><template v-if="takesAccount && model.trim()"> · model {{ model.trim() }}</template>
    </p>
  </div>
</template>
