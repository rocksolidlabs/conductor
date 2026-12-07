import { effectScope, onScopeDispose, reactive, watch } from 'vue'
import { PendingLines } from '~/utils/pendingLine'
import { isEnded } from '~/utils/attention'

let shared: PendingLines | undefined

/**
 * The app's one store of sessions' first lines (utils/pendingLine.ts), beside the box drafts (useBoxDrafts): the Launch dialog's task of
 * a session that opens in Chat, or a line written while its agent starts. Made in a scope of the app's own, so that a line outlives the
 * chat view that drew it while the terminal is shown, and the page that launched it; nothing outlives the page, so a reload drops it.
 * What a session the server removed held is dropped; a task never sent of a session the list says has ended, or that the server
 * removed, is kept for the Launch dialog; and all of it goes when the window's workbench token changes.
 */
export function usePendingLines(): PendingLines {
  if (!shared) {
    shared = effectScope(true).run(() => {
      const attention = useAttention()
      const admin = useWorkbenchToken()
      const lines = reactive(new PendingLines()) as PendingLines
      // Another token (set, changed or forgotten): everything goes at once (flush sync), before the list's change it brings is read,
      // so that a list emptied by the change never makes a task the person before left recoverable.
      watch(
        () => admin.changes.value,
        () => lines.forget(),
        { flush: 'sync' },
      )
      // A session the list says has ended leaves its task never sent for the Launch dialog, its page open or not: an end is final, so
      // no list read before it can say otherwise. A list that does not name a session takes nothing away (a poll answered from before
      // the launch omits a session the stream added); only the stream's `removed` does (onSessionRemoved).
      watch(
        () => attention.sessions.value.filter((s) => isEnded(s.status)).map((s) => s.id),
        (ended) => lines.ended(ended),
      )
      onScopeDispose(onSessionRemoved((id) => lines.removed(id)))
      return lines
    })!
  }
  return shared
}

/** Drops the app's store, for a test's next one. */
export function pendingLinesForTest(): void {
  shared = undefined
}
