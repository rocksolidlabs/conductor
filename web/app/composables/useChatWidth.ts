import { CHAT_WIDTH_KEY, chatWidthOf, type ChatWidth } from '~/utils/chatWidth'

function readStored(): string | null {
  try {
    return localStorage.getItem(CHAT_WIDTH_KEY)
  } catch {
    return null
  }
}

/**
 * How wide a chat's conversation runs (utils/chatWidth.ts): one value for the app, read from this browser's storage, written there when
 * the person chooses in Settings. Every chat drawn reads it, so a choice applies at once.
 */
export function useChatWidth() {
  const width = useState<ChatWidth>('chatWidth', () => chatWidthOf(import.meta.client ? readStored() : null))
  return computed<ChatWidth>({
    get: () => width.value,
    set: (v) => {
      width.value = chatWidthOf(v)
      try {
        localStorage.setItem(CHAT_WIDTH_KEY, width.value)
      } catch {
        // The browser may refuse storage: the choice holds for this visit alone.
      }
    },
  })
}
