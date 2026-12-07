import { effectScope, reactive, watch } from 'vue'
import { PendingLines } from '~/utils/pendingLine'

let shared: PendingLines | undefined

/**
 * The app's one store of sessions' first lines (utils/pendingLine.ts), beside the box drafts (useBoxDrafts): the Launch dialog's task of
 * a session that opens in Chat, or a line written while its agent starts. Made in a scope of the app's own, so that a line outlives the
 * chat view that drew it while the terminal is shown, and the page that launched it; nothing outlives the page, so a reload drops it.
 * What its sessions no longer listed held is dropped.
 */
export function usePendingLines(): PendingLines {
  if (!shared) {
    shared = effectScope(true).run(() => {
      const attention = useAttention()
      const lines = reactive(new PendingLines()) as PendingLines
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
