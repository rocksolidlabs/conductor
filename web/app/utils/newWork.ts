// The New work box ("What's next?"): the pure parts of it.

type Pressed = Pick<KeyboardEvent, 'key' | 'ctrlKey' | 'metaKey' | 'altKey'>

/**
 * Whether a key pressed in the box, outside its text fields, is kept from the page behind it: a plain letter, digit or sign, which there
 * opens a page, shares or stops a session, or answers an agent's question. Escape, Tab, Enter, the arrows and every chord pass.
 */
export function restsPageKeys(e: Pressed, inText: boolean): boolean {
  return !inText && !e.ctrlKey && !e.metaKey && !e.altKey && [...e.key].length === 1
}
