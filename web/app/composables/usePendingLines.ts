import { effectScope, reactive, watch } from 'vue'
import { PendingLines } from '~/utils/pendingLine'

let shared: PendingLines | undefined

/**
 * The app's one store of sessions' first lines (utils/pendingLine.ts), beside the box drafts (useBoxDrafts): the Launch dialog's task of
 * a session that opens in Chat, or a line written while its agent starts. Made in a scope of the app's own, so that a line outlives the
 * chat view that drew it while the terminal is shown, and the page that launched it; nothing outlives the page, so a reload drops it.
 * What its sessions no longer listed held is dropped, and all of it goes when the window's workbench token changes.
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
      watch(
        () => (attention.loaded.value ? attention.sessions.value.map((s) => s.id) : undefined),
        (ids) => {
          if (ids) lines.keep(ids)
        },
      )
      return lines
    })!
  }
  return shared
}

/** Drops the app's store, for a test's next one. */
export function pendingLinesForTest(): void {
  shared = undefined
}
