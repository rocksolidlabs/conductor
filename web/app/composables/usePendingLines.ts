import { effectScope, onScopeDispose, reactive, watch } from 'vue'
import { PendingLines } from '~/utils/pendingLine'

let shared: PendingLines | undefined

/**
 * The app's one store of sessions' first lines (utils/pendingLine.ts), beside the box drafts (useBoxDrafts): the Launch dialog's task of
 * a session that opens in Chat, or a line written while its agent starts. Made in a scope of the app's own, so that a line outlives the
 * chat view that drew it while the terminal is shown, and the page that launched it; nothing outlives the page, so a reload drops it.
 * What a session the server removed held is dropped (the events stream's `removed`; a list that merely does not name a session takes
 * nothing), and all of it goes when the window's workbench token changes.
 */
export function usePendingLines(): PendingLines {
  if (!shared) {
    shared = effectScope(true).run(() => {
      const admin = useWorkbenchToken()
      const lines = reactive(new PendingLines()) as PendingLines
      // Another token (set, changed or forgotten): everything goes at once (flush sync), before the list's change it brings is read,
      // so that nothing of the person before is sent or shown for the next.
      watch(
        () => admin.changes.value,
        () => lines.forget(),
        { flush: 'sync' },
      )
      // A list that does not name a session takes nothing away (a poll answered from before the launch omits a session the stream
      // added); only the stream's `removed` does (onSessionRemoved). An end is its own view's to see (usePendingLine).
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
