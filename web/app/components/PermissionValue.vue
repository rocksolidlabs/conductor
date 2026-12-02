<script setup lang="ts">
import type { MarkedValue } from '~/utils/permissionInput'

/**
 * A value inside a permission request's input, drawn so that it can be read (PermissionQuestion.vue, utils/permissionInput.ts
 * shownValue): an object as its members' rows in a bordered box (those on one line first, then the boxes, then the text of several
 * lines), each member's name outside its value; an array as its items in
 * order, each in a bordered box under its place, which the page draws ("1 of 2"); a string, and a value past a bound as its canonical
 * line, as text with its line breaks in an inset block of its own; a number, true, false and null as their JSON. A name and a place
 * are never inside a block that holds text, so no text can pass for a name, a place or another item.
 */
defineProps<{ value: MarkedValue }>()
</script>

<template>
  <dl v-if="value.kind === 'object'" class="flex min-w-0 flex-col gap-1.5 rounded-md border border-default px-2 py-1.5" data-permission-object>
    <div v-for="(m, i) in value.members" :key="i" class="flex min-w-0 flex-col gap-0.5" data-permission-member>
      <dt class="break-all whitespace-break-spaces [overflow-wrap:anywhere] text-muted"><MarkedText :pieces="m.key" /></dt>
      <dd class="min-w-0"><PermissionValue :value="m.value" /></dd>
    </div>
  </dl>
  <ol v-else-if="value.kind === 'array'" class="flex min-w-0 flex-col gap-1.5" data-permission-array>
    <li v-for="(x, i) in value.items" :key="i" class="flex min-w-0 flex-col gap-1 rounded-md border border-default px-2 py-1.5" data-permission-item>
      <span class="font-sans text-muted" data-permission-place>{{ i + 1 }} of {{ value.items.length }}</span>
      <PermissionValue :value="x" />
    </li>
  </ol>
  <span v-else-if="value.kind === 'json'" class="break-all [overflow-wrap:anywhere]" data-permission-json><MarkedText :pieces="value.pieces" /></span>
  <div v-else class="rounded-sm bg-elevated px-1.5 py-1 break-all whitespace-break-spaces [overflow-wrap:anywhere]" :data-permission-text="value.kind"><MarkedText :pieces="value.pieces" /></div>
</template>
