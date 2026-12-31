<script setup lang="ts">
/** The account of the shared launch (useNewWork) and its usage beside it, in the Launch agent dialog and in New work's box alike. */
defineProps<{
  /** The line that says the usage should slow a launch stands elsewhere. */
  noNote?: boolean
}>()
const { accounts, adapter, account, decided, takesAccount, accountsUnread, capacityQuery, usageOpen, usageFace, note, model } = useNewWork()
const usageId = useId()
</script>

<template>
  <div class="contents">
    <p v-if="accountsUnread" class="text-xs text-muted" data-launch-accounts-unread>No Account or Model to choose: the accounts could not be read ({{ accountsUnread }}). The server picks the account as for a launch that names none.</p>
    <!-- The account and its usage beside it: on the face, never folded. -->
    <div v-if="capacityQuery" class="flex flex-col gap-2">
      <div v-if="(takesAccount && decided.offered) || usageFace.length" class="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
        <UFormField v-if="takesAccount && decided.offered" label="Account" name="account" orientation="horizontal" :ui="{ root: 'items-center justify-start gap-3', container: 'w-64 max-w-full' }" data-launch-account>
          <AccountSelect v-model="account" :doc="accounts.doc.value" :adapter="adapter" />
        </UFormField>
        <span v-else class="text-sm font-medium">Account</span>
        <UButton
          v-if="usageFace.length"
          color="neutral"
          variant="ghost"
          size="xs"
          :trailing-icon="usageOpen ? 'i-lucide-chevron-up' : 'i-lucide-chevron-down'"
          class="min-w-0 max-sm:min-h-11"
          :aria-expanded="usageOpen"
          :aria-controls="usageId"
          data-launch-usage
          @click="usageOpen = !usageOpen"
        >
          <span class="min-w-0 text-left [overflow-wrap:anywhere]">
            <template v-for="(part, i) in usageFace" :key="i"><template v-if="i"> · </template><span :class="part.tone === 'error' ? 'text-error' : part.tone === 'warning' ? 'text-warning' : 'text-muted'">{{ part.text }}</span></template>
          </span>
        </UButton>
      </div>
      <p v-if="note && !noNote" role="status" class="flex items-start gap-1.5 text-sm [overflow-wrap:anywhere]" :class="note.tone === 'error' ? 'text-error' : 'text-warning'" data-launch-note :data-launch-note-tone="note.tone">
        <UIcon name="i-lucide-triangle-alert" class="mt-0.5 size-4 flex-none" />{{ note.words }}
      </p>
      <div v-show="usageOpen" :id="usageId" data-launch-usage-panel>
        <CapacityPanel :query="capacityQuery" :model="takesAccount ? model : undefined" read-on-open />
      </div>
    </div>
  </div>
</template>
