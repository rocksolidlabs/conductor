import { effectScope, reactive, watch } from 'vue'
import { PendingLines } from '~/utils/pendingLine'
import { isEnded } from '~/utils/attention'

let shared: PendingLines | undefined

/**
 * The app's one store of sessions' first lines (utils/pendingLine.ts), beside the box drafts (useBoxDrafts): the Launch dialog's task of
 * a session that opens in Chat, or a line written while its agent starts. Made in a scope of the app's own, so that a line outlives the
 * chat view that drew it while the terminal is shown, and the page that launched it; nothing outlives the page, so a reload drops it.
 * What its sessions no longer listed held is dropped; a task never sent of a session the list says has ended is kept for the Launch
 * dialog; and all of it goes when the window's workbench token changes.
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
        () => (attention.loaded.value ? attention.sessions.value.map((s) => [s.id, s.status] as const) : undefined),
        (listed) => {
          if (!listed) return
          // A session the list says has ended leaves its task never sent for the Launch dialog, its page open or not.
          lines.ended(listed.filter(([, status]) => isEnded(status)).map(([id]) => id))
          lines.keep(listed.map(([id]) => id))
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
