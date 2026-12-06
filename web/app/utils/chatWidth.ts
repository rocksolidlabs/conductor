/**
 * How wide a chat's conversation runs on a wide window: a person's choice in Settings, The app, kept in this browser as the theme is.
 * `left` (the default) stops the conversation's rows and its foot (the box and its line of keys) at one comfortable width, 72rem, at
 * the column's left; `centred` the same width in the middle of the column; `full` lets them fill the column. Below that width nothing
 * changes. A tile is never given a width.
 */
export type ChatWidth = 'left' | 'centred' | 'full'

/** The browser's key for the choice. */
export const CHAT_WIDTH_KEY = 'conductor.chatWidth'
export const CHAT_WIDTH_DEFAULT: ChatWidth = 'left'

/** The choices as Settings offers them, in order. */
export const CHAT_WIDTHS: { label: string; value: ChatWidth }[] = [
  { label: 'Left', value: 'left' },
  { label: 'Centred', value: 'centred' },
  { label: 'Full width', value: 'full' },
]

/** The choice a stored value names; nothing stored, or a value that is none of the three, is the default. */
export function chatWidthOf(stored: string | null | undefined): ChatWidth {
  return CHAT_WIDTHS.some((w) => w.value === stored) ? (stored as ChatWidth) : CHAT_WIDTH_DEFAULT
}

/**
 * The classes each choice gives: `rows` for the conversation's rows (inside the scroller's sides), `foot` for the foot, whose parts
 * keep sides of their own (1.25rem each), so that its width is 72rem and those sides: the box then lines up with the rows.
 */
export function chatWidthClasses(w: ChatWidth): { rows: string; foot: string } {
  if (w === 'full') return { rows: '', foot: '' }
  if (w === 'centred') return { rows: 'mx-auto w-full max-w-6xl', foot: 'mx-auto max-w-[74.5rem]' }
  return { rows: 'max-w-6xl', foot: 'max-w-[74.5rem]' }
}
