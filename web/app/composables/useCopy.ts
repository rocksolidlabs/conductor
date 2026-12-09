/**
 * Copies text to the clipboard and says so on the line. A page served over
 * plain HTTP has no clipboard API: the failure says to copy by hand, and
 * every block offering Copy keeps its text selectable. It reports whether the
 * text was copied, for words that say so only when it was. A Copy with no
 * description is not kept for Earlier; `quiet` says nothing when it worked,
 * for a place that says so itself (the Share dialog's line).
 */
export function useCopy() {
  const msg = useLine()
  return async function copy(text: string, title = 'Copied', description?: string, o: { quiet?: boolean } = {}): Promise<boolean> {
    try {
      await navigator.clipboard.writeText(text)
      if (!o.quiet) msg.add({ title, description, icon: 'i-lucide-clipboard-check', color: 'success', earlier: description ? undefined : false })
      return true
    } catch {
      msg.add({ title: 'Copy failed', description: 'Select the text and copy it by hand.', icon: 'i-lucide-clipboard-x', color: 'warning' })
      return false
    }
  }
}
