<script setup lang="ts">
import { avatarTone } from '~/utils/avatar'
import { initials } from '~/utils/sessions'
import { UNCONFIRMED_LINE } from '~/utils/transcript'

/**
 * A line of this window's own as the person's row (design 11's message row): their picture and name, then the text. The chat draws a
 * session's first line so while it waits (ChatView); the session's page draws the task the same way under the line that says the move
 * to come while the agent's own program asks first (SessionBoard), cut to two lines there (`clamp`): the whole text stays in the row,
 * read whole by a screen reader, and its title shows it on hover. The row is text alone: it takes no focus and no key.
 */
const props = defineProps<{
  text: string
  /** The line's state: an `uncertain` one says so, in the words of an unconfirmed message. */
  state?: string
  /** At most two lines of the text show, the rest cut with an ellipsis. */
  clamp?: boolean
  /** The row's marks for tests and styles: `data-<mark>` on the row, `-name` and `-text` on its name and text. */
  mark: string
}>()
const you = useIdentity().name
const marks = computed(() => ({ row: { [`data-${props.mark}`]: '' }, name: { [`data-${props.mark}-name`]: '' }, text: { [`data-${props.mark}-text`]: '' } }))
</script>

<template>
  <article class="relative flex gap-3 rounded-lg bg-elevated/50 px-2.5 py-3" v-bind="marks.row">
    <span v-if="you" class="grid size-6 flex-none place-items-center rounded-full text-[10px] font-semibold select-none max-sm:absolute max-sm:top-3 max-sm:left-2.5" :class="avatarTone(you)" aria-hidden="true">{{ initials(you) }}</span>
    <span v-else class="grid size-6 flex-none place-items-center rounded-full bg-accented text-muted max-sm:absolute max-sm:top-3 max-sm:left-2.5" aria-hidden="true"><UIcon name="i-lucide-user" class="size-3.5" /></span>
    <div class="flex min-w-0 flex-1 flex-col gap-0.5">
      <span v-if="you" class="flex items-center gap-1 text-xs font-semibold text-muted max-sm:min-h-6 max-sm:pl-8"><bdi class="min-w-0 truncate" v-bind="marks.name">{{ you }}</bdi></span>
      <span v-else class="min-h-6 sm:hidden" aria-hidden="true" />
      <p class="max-w-[76ch] text-sm whitespace-pre-wrap break-words text-highlighted" :class="clamp && 'line-clamp-2'" :title="clamp ? text : undefined" v-bind="marks.text">{{ text }}</p>
      <span v-if="state === 'uncertain'" class="text-[11px] text-muted" data-chat-prompt-line>{{ UNCONFIRMED_LINE }}</span>
    </div>
  </article>
</template>
