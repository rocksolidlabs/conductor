import { ref } from 'vue'
import { recordWithin } from '~/utils/lastLaunch'

/** This browser's own mark that the note on Chat's terms was drawn. */
export const CHAT_TERMS_KEY = 'conductor.chatTermsNoted'

/** The chats whose driver starts the agent with the person's own tool servers, as its terminal does (Codex's app server). */
export const OWN_TOOL_SERVERS_PROTOCOLS: readonly string[] = ['codex-app-server']

/**
 * The note on the vendor's terms for Chat (docs/plans/chat-or-terminal.md, design 11), once: asked for at a person's first choice of
 * Chat (a press of Chat on a session, a crew's `Members run as: Chat`), drawn where it covers nothing, until closed. Marked shown once
 * it was drawn (`drawn`), in this browser and in the server's record of the last launch (POST /api/launch/chat-noted, which outlasts a
 * restart; in the desktop app this page's storage does not), never at the choice: a choice taken back leaves it to show at the next.
 * A browser that keeps nothing asks the server each time. `site` is the agent's site, kept only when it is https; `protocol` the
 * chat's (the agent's catalog entry's), which says whether the person's own tool servers load in it (`ownServers`).
 */
export function useChatTerms() {
  const api = useSessions()
  const note = ref<{ site?: string; ownServers?: boolean } | null>(null)
  let marked = false

  function notedHere(): boolean {
    try {
      return localStorage.getItem(CHAT_TERMS_KEY) === '1'
    } catch {
      return false
    }
  }
  function markHere() {
    try {
      localStorage.setItem(CHAT_TERMS_KEY, '1')
    } catch {
      /* kept on the server alone */
    }
  }

  /** The note asked for: drawn unless this browser or the server says it was drawn already. */
  async function ask(site?: string, protocol?: string) {
    if (notedHere() || note.value || marked) return
    const rec = await recordWithin(() => api.lastLaunch())
    if (rec?.chatNoted) return markHere()
    note.value = { site: site?.startsWith('https://') ? site : undefined, ownServers: OWN_TOOL_SERVERS_PROTOCOLS.includes(protocol ?? '') }
  }

  /** The note was drawn: marked shown, once. */
  function drawn() {
    if (marked) return
    marked = true
    markHere()
    void api.chatNoted().catch(() => {})
  }

  return { note, ask, drawn, dismiss: () => (note.value = null), marked: () => marked }
}
