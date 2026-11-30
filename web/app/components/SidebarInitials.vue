<script setup lang="ts">
import { agentInitials } from '~/utils/sessions'

/** The agent's initials as a row's small chip (design 3b): dashed for a session that ended, its agent's id its title. */
defineProps<{ agentId: string; exited?: boolean }>()
</script>

<template>
  <span
    class="flex-none rounded px-1 font-mono text-[10px] leading-4 font-semibold select-none"
    :class="exited ? 'border border-dashed border-accented' : 'bg-default text-toned'"
    :title="agentId"
    data-row-initials
  >{{ agentInitials(agentId) }}</span>
</template>
