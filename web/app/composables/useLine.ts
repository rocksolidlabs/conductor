import { effectScope, getCurrentScope, onScopeDispose, reactive, ref, watch, type Ref } from 'vue'
import { LineStore, type LineAction, type LineMessage, type LinePause } from '~/utils/line'

/**
 * The window's visibility, read through a seam so that a test can hide the window without the browser's help: a word's time does
 * not run while it is hidden (rule 6.1).
 */
export const lineSeam = {
  hidden: (): boolean => typeof document !== 'undefined' && document.visibilityState === 'hidden',
  /** Calls `f` at each change of the window's visibility; returns what stops it. */
  onVisibility: (f: () => void): (() => void) => {
    if (typeof document === 'undefined') return () => {}
    document.addEventListener('visibilitychange', f)
    return () => document.removeEventListener('visibilitychange', f)
  },
}

interface LineShared {
  store: LineStore
  /** Which row's Earlier is open: 'page', a dialog's row by its host's id, or none. */
  open: Ref<string | null>
  /** Asked by the `\` key: Earlier opens with the focus on the newest entry's first button. */
  focusNewest: Ref<number>
  /** Sets the word's timer after a change. */
  settle: () => void
  /** The pages that end in a framed pane standing on the row (a terminal, a chat): the row draws no hairline under them (rule 3.3). */
  panes: Ref<ReadonlySet<symbol>>
  /**
   * Counts the times the window passed from one holder to another: its token changed from one to another or to none, or it entered,
   * left or changed a share link's page. A caller made before the last one may be answering the holder before (useLine's add).
   */
  handoffs: Ref<number>
}

let shared: LineShared | undefined

function lineShared(): LineShared {
  if (!shared) {
    shared = effectScope(true).run(() => {
      const store = reactive(new LineStore()) as LineStore
      let timer: ReturnType<typeof setTimeout> | undefined
      function settle() {
        if (timer !== undefined) clearTimeout(timer)
        timer = undefined
        const d = store.deadline()
        if (d === null) return
        timer = setTimeout(
          () => {
            timer = undefined
            store.expire(Date.now())
            settle()
          },
          Math.max(0, d - Date.now()),
        )
      }
      function onVisibility() {
        store.pause('hidden', lineSeam.hidden(), Date.now())
        settle()
      }
      store.pause('hidden', lineSeam.hidden(), Date.now())
      onScopeDispose(lineSeam.onVisibility(onVisibility))
      onScopeDispose(() => timer !== undefined && clearTimeout(timer))
      const open = ref<string | null>(null)
      const handoffs = ref(0)
      function emptied() {
        store.clear()
        open.value = null
        settle()
      }
      // The window's credentials changed (the workbench token changed, forgotten, or set again after one was held): another person
      // may hold the window now, and what was said to the one before (its words, addresses and buttons) is not kept for the next.
      // Emptied at once. A handoff is from one holder's token to another's or to none. The first token this window ever holds,
      // over none, is neither: nobody held the window, and what was said before it is the window's own (the desktop app hands its
      // page the token after the first paint, and a notice of its first run may be up by then).
      const admin = useWorkbenchToken()
      let held = !!admin.token.value
      watch(
        () => admin.token.value,
        (now, before) => {
          const first = !held && !before && !!now
          if (now) held = true
          if (before && now !== before) handoffs.value++
          if (!first) emptied()
        },
        { flush: 'sync' },
      )
      // A share link's page is a holder of its own, by its link: entering one, leaving one or changing to another is a handoff too.
      const router = useRouter()
      watch(
        () => {
          const r = router.currentRoute.value
          // As the page keys itself (pages/join/[token].vue): the link, and the server it is joined on.
          return r.path.startsWith('/join/') ? `${String(r.params.token ?? '')}|${String(r.query.server ?? '')}` : ''
        },
        () => {
          handoffs.value++
          emptied()
        },
        { flush: 'sync' },
      )
      return { store, open, focusNewest: ref(0), settle, panes: ref<ReadonlySet<symbol>>(new Set()), handoffs }
    })!
  }
  return shared
}

/** Drops the app's line, for a test's next one. */
export function lineForTest(): void {
  shared = undefined
}

/**
 * Says what happened on the line at the foot of the page (utils/line.ts), in place of a toast: `add` takes what `toast.add` took,
 * field for field, and `remove` takes a message off the line by its id (it stays behind Earlier). A button marked `page` belongs to
 * the page that called this: when that page goes, the button goes from its messages (rule 6.4).
 */
export function useLine() {
  const s = lineShared()
  const mine: number[] = []
  /** The handoffs this caller was made after. */
  const born = s.handoffs.value
  let gone = false
  if (getCurrentScope()) {
    onScopeDispose(() => {
      gone = true
      if (mine.length) s.store.pageLeft(mine)
    })
  }
  return {
    add(m: LineMessage): { id: number } {
      let said = m
      // A page that is gone still says what it has to say, without the buttons that act on it (rule 6.4, at the saying).
      if (gone && said.actions?.some((a) => a.page)) said = { ...said, actions: said.actions.filter((a) => !a.page) }
      // Made before the window passed to another holder: this may be an answer to the holder before. It is said as a toast was,
      // shown and never kept behind Earlier, until the part of the page that says it is made anew.
      if (born !== s.handoffs.value) said = { ...said, earlier: false }
      const key = s.store.add(said, Date.now())
      if (said.actions?.some((a) => a.page)) mine.push(key)
      s.settle()
      return { id: key }
    },
    remove(id: string): void {
      s.store.remove(id)
      s.settle()
    },
  }
}

/**
 * A page that ends in a framed pane standing on the row (rule 3.3: the session's terminal or chat, the Yard's focused session, a
 * guest's session, /paste), while `on` holds: the row draws no hairline there, the pane's frame being the edge.
 */
export function useLineOnPane(on: () => boolean) {
  const s = lineShared()
  const me = Symbol('pane')
  const set = (v: boolean) => {
    const next = new Set(s.panes.value)
    if (v) next.add(me)
    else next.delete(me)
    s.panes.value = next
  }
  watch(on, set, { immediate: true })
  onScopeDispose(() => set(false))
}

/** The row's own hold on the line: what it draws and what its presses do. */
export function useLineRow() {
  const s = lineShared()
  function dismiss(key: number) {
    s.store.dismiss(key)
    s.settle()
  }
  /** One of a message's own buttons: the message leaves the row, then the button does what it does. */
  function press(key: number, a: LineAction, e?: Event) {
    s.store.pressed(key)
    s.settle()
    void a.onClick?.(e)
  }
  function pause(reason: LinePause, on: boolean) {
    s.store.pause(reason, on, Date.now())
    s.settle()
  }
  return { store: s.store, open: s.open, focusNewest: s.focusNewest, panes: s.panes, dismiss, press, pause }
}
