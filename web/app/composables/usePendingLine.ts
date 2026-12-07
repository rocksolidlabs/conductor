import { computed, onScopeDispose, watch } from 'vue'
import type { SessionConnection } from '~/composables/useSessionConnection'
import { messageRefusal, pendingStep, returnLine, sendOutcome, type PendingLines, type PendingView } from '~/utils/pendingLine'
import type { OwnLines, RowDrafts } from '~/utils/rowDrafts'
import { isEnded } from '~/utils/attention'
import { ANSWER_TIMEOUT_MS } from '~/utils/transport/base'

/** Where a session's first line goes back to, and whether this window may write to the session at all. */
export interface PendingLineDeps {
  lines: PendingLines
  /** The session whose line it is (the box's draft key). */
  key: () => string
  /** This window's connection is a controller's that may write (not read-only, the session not ended). */
  mayWrite: () => boolean
  /**
   * The session has ended, as its status told this window (the server says an end with no way message). The welcome's own status is
   * read here too, at once: the view marks an end its welcome told only after the terminal's replay.
   */
  ended?: () => boolean
  drafts: RowDrafts
  own: OwnLines
}

/**
 * Sends the session's first line by itself, on `conn`, once (utils/pendingLine.ts): only when the connection has seen the move to the
 * chat completed (the way the chat's, no move under way) and, at that moment, may send its own line for the agent to expand (the
 * server's `expand`), and the line is the person's own; it then goes SO, as the chat's box sends such a line (`submitAcked` with
 * `expand`), never into a terminal. Where the connection may not, or the opening ended in its terminal, the line goes back to the box.
 * A refused line comes back to the box in the owner's words; a line with no word within ANSWER_TIMEOUT_MS, the connection's end, or an
 * error that does not guarantee nothing was delivered is drawn as unconfirmed and never sent again, and a word that comes later on the
 * same connection still settles it. Its record leaves only by its own connection's word (acknowledged, or refused with nothing delivered), never by a transcript
 * entry; the entry the owner names as the line's own (`submit_entry`) only stands in for its row (shownLine, in the chat).
 */
export function usePendingLine(conn: SessionConnection, d: PendingLineDeps): void {
  const view = computed<PendingView>(() => ({
    welcomed: !!conn.welcome.value,
    way: conn.way.value,
    moving: conn.moving.value,
    opens: conn.opens.value,
    mayExpand: d.mayWrite() && conn.expand.value,
    // A session whose welcome says it has ended takes no line from that welcome on, before its replay is read.
    ended: (d.ended?.() ?? false) || isEnded(conn.welcome.value?.status ?? ''),
  }))

  /** The dispatch whose word is awaited (each dispatch its own), and the timer that draws it unconfirmed, cleared at its word. */
  let sends = 0
  let wait: number | undefined
  function clearWait() {
    if (wait !== undefined) window.clearTimeout(wait)
    wait = undefined
  }
  onScopeDispose(clearWait)

  function highest(): number {
    let n = 0
    for (const e of conn.transcript.list()) if (e.seq > n) n = e.seq
    return n
  }

  // The entry the owner named for the line is on the page: remembered on the record, so that its row stays gone after the entry
  // leaves the page's window or the view comes back (shownLine hides it in the redraw that draws the entry, before this runs).
  watch(
    [() => conn.transcriptVersion.value, () => d.lines.get(d.key())?.entry],
    () => {
      const id = d.key()
      const seq = d.lines.get(id)?.entry
      if (seq !== undefined && conn.transcript.list().some((e) => e.seq === seq)) d.lines.entryShown(id)
    },
    { immediate: true },
  )

  // A connection that sees the session open in Chat marks it so, for the chat drawn starting through the move that follows.
  watch(
    () => conn.opens.value,
    (opens) => {
      if (opens) d.lines.open(d.key())
    },
    { immediate: true },
  )

  watch(
    [() => d.lines.get(d.key()), view],
    ([line, v]) => {
      const id = d.key()
      // The opening is over here once a welcomed connection shows no opening and no move under way, or the session's end.
      if (v.welcomed && (v.ended || (!v.moving && !v.opens))) d.lines.close(id)
      const step = pendingStep(line, v)
      if (step === 'back') {
        // A session that ended while it opened leaves its task for the Launch dialog's next opening here, besides its box.
        const l = v.ended ? d.lines.leave(id) : d.lines.takeBack(id)
        if (l) returnLine(d.drafts, d.own, id, l)
        return
      }
      if (step !== 'send') return
      const l = d.lines.dispatch(id, highest())
      if (!l) return
      const mine = ++sends
      clearWait()
      // The words for an unconfirmed message are the drawing's: no word within ANSWER_TIMEOUT_MS of the dispatch. The wait for the
      // word goes on as long as the connection lives (untilClosed): the server says submit_ok at the agent's acknowledgement, up to
      // its AcceptWait (30 s) after the write, and a refusal of a line already counted unconfirmed still returns its text.
      wait = window.setTimeout(() => {
        wait = undefined
        if (sends === mine) d.lines.settle(id, 'uncertain')
      }, ANSWER_TIMEOUT_MS)
      // Where the owner's welcome says submitEntry, it names the entry the line made (submit_entry), to this connection alone and
      // before the entry's own frame: its row gives way to that entry once it is drawn, and to nothing else; the record stays until
      // the line's own word.
      const entry = (seq: number) => {
        if (sends === mine) d.lines.sawEntry(id, seq)
      }
      conn.submitAcked(l.text, { expand: true, untilClosed: true, entry }).then(
        (acked) => {
          if (sends !== mine) return
          clearWait()
          d.lines.settle(id, acked ? 'sent' : 'uncertain')
        },
        (e: unknown) => {
          if (sends !== mine) return
          clearWait()
          const outcome = sendOutcome(e)
          const back = d.lines.settle(id, outcome, outcome === 'refused' ? messageRefusal(e) : '')
          if (back) returnLine(d.drafts, d.own, id, back)
        },
      )
    },
    { immediate: true },
  )
}
