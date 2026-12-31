import { diffAgainst, type ChangeRow } from '~/utils/changes'
import { commitAgainst, type CommitChangeRow } from '~/utils/commits'
import { emptyTabs, openPreview, openTab, toggleFold, type TabsState } from '~/utils/editorTabs'
import { LINK_OFFER_TOAST, linkHost, linkOfferNote, openWebLink, shownLink } from '~/utils/terminalLinks'

/** The fold's keys: T, and Alt+T while typing in a terminal. Called by the page that hears them. */
export function useFoldKeys(fold: () => void) {
  defineShortcuts({
    t: fold,
    alt_t: { usingInput: true, handler: fold },
  })
}

/**
 * The files a page has open in its editor area (design 4b): the tabs, how a
 * path the agent printed opens, what a link it printed says once opened, and the fold (T; Alt+T while
 * typing in a terminal). One per page: the session page, the Yard's
 * focused tile, a guest's join page. `keys: false` leaves the fold's keys to the caller's page (useFoldKeys).
 */
export function useEditorTabs({ keys = true }: { keys?: boolean } = {}) {
  const msg = useLine()
  const tabs = ref<TabsState>(emptyTabs())
  const editorOpen = computed(() => tabs.value.tabs.length > 0 && !tabs.value.folded)

  /** A file (a path the agent printed, one chosen in the Files pane, one typed there) opens in the editor area. */
  function openFile(loc: { path: string; line?: number; lineTo?: number }) {
    tabs.value = openTab(tabs.value, 'file', loc.path, loc.line, undefined, loc.lineTo)
  }

  /** A file shown rendered at once (Preview plan, #432): the plan an approval is about, read before answering. */
  function previewFile(loc: { path: string }) {
    tabs.value = openPreview(tabs.value, loc.path)
  }

  /**
   * A web link of the terminal's, opened already by the click (#1020): the toast says where it went and offers its preview tab in
   * the area, which opens nothing more.
   */
  function linkOpened(url: string) {
    msg.add({
      title: `Opened ${linkHost(url)}`,
      description: shownLink(url),
      icon: 'i-lucide-external-link',
      color: 'neutral',
      actions: [{ label: 'Preview in pane', icon: 'i-lucide-panel-right', page: true, onClick: () => (tabs.value = openTab(tabs.value, 'url', url)) }],
    })
  }

  /**
   * A web link of the terminal's a click did not open (the program in the terminal holds the mouse): offered in the one note, as
   * the terminal always has. Open opens the string offered, once, and the usual note then replaces the offer.
   */
  function linkOffered(url: string) {
    // Preview in pane is this page's own: it opens a tab in this page's editor (the line's rule 6.4).
    const note = linkOfferNote(
        url,
        (u) => {
          msg.remove(LINK_OFFER_TOAST)
          openWebLink(u)
          linkOpened(u)
        },
        (u) => (tabs.value = openTab(tabs.value, 'url', u)),
      )
    msg.add({ ...note, actions: note.actions.map((a) => (a.label === 'Preview in pane' ? { ...a, page: true } : a)) })
  }

  /** A change from the Changes section opens as a diff against the base (design 4d). */
  function openDiff(c: ChangeRow, against: { top: string; branch?: string; base?: string; baseId?: string }) {
    tabs.value = openTab(tabs.value, 'diff', c.abs, undefined, { status: c.status, added: c.added, removed: c.removed, base: against.base, against: diffAgainst({ branch: against.branch, base: against.baseId }, against.base) })
  }

  /** A file of a commit, as its diff against the commit's parent (design 4e); the tab is named by the commit's short id. */
  function openCommitDiff(c: CommitChangeRow, commit: { sha: string; short: string; parent: string }) {
    tabs.value = openTab(tabs.value, 'diff', c.abs, undefined, { status: c.status, added: c.added, removed: c.removed, base: commit.parent, rev: commit.sha, short: commit.short, from: c.fromAbs, against: commitAgainst(commit.short, commit.parent) })
  }

  function fold() {
    if (tabs.value.tabs.length) tabs.value = toggleFold(tabs.value)
  }

  if (keys) useFoldKeys(fold)

  return { tabs, editorOpen, openFile, previewFile, linkOpened, linkOffered, openDiff, openCommitDiff, fold }
}
