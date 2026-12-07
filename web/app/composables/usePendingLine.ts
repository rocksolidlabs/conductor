import { computed, watch } from 'vue'
import type { SessionConnection } from '~/composables/useSessionConnection'
import { messageRefusal, ownEntry, pendingStep, returnLine, sendOutcome, type PendingLines, type PendingView } from '~/utils/pendingLine'
import type { OwnLines, RowDrafts } from '~/utils/rowDrafts'
import { isEnded } from '~/utils/attention'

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
  /** The name this window's connections give in their hello (useIdentity), that the server signs this person's lines with; '' for none. */
  me?: () => string
}

/**
 * Sends the session's first line by itself, on `conn`, once (utils/pendingLine.ts): only when the connection has seen the move to the
 * chat completed (the way the chat's, no move under way) and, at that moment, may send its own line for the agent to expand (the
 * server's `expand`), and the line is the person's own; it then goes SO, as the chat's box sends such a line (`submitAcked` with
 * `expand`), never into a terminal. Where the connection may not, or the opening ended in its terminal, the line goes back to the box.
 * A refused line comes back to the box in the owner's words; a line with no word in time stays drawn as unconfirmed and is never sent
 * again. Its row is retired by the acknowledgement, or by the transcript's entry for it where the entry's text and signer say it is
 * this line's (ownEntry): a line too long to be told by its text is retired by its acknowledgement alone.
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

  function highest(): number {
    let n = 0
    for (const e of conn.transcript.list()) if (e.seq > n) n = e.seq
    return n
  }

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
        const l = d.lines.takeBack(id)
        if (l) returnLine(d.drafts, d.own, id, l)
        return
      }
      if (step !== 'send') return
      const l = d.lines.dispatch(id, highest())
      if (!l) return
      conn.submitAcked(l.text, { expand: true }).then(
        (acked) => void d.lines.settle(id, acked ? 'sent' : 'uncertain'),
        (e: unknown) => {
          const outcome = sendOutcome(e)
          const back = d.lines.settle(id, outcome, outcome === 'refused' ? messageRefusal(e) : '')
          if (back) returnLine(d.drafts, d.own, id, back)
        },
      )
    },
    { immediate: true },
  )

  // The transcript's entry of the line on its way (or unconfirmed): its row gives way to the entry.
  watch(
    () => conn.transcriptVersion.value,
    () => {
      const id = d.key()
      const l = d.lines.get(id)
      if (!l || l.state === 'pending') return
      // Its own entry, as far as its text and signer can say (ownEntry: nothing on the wire names it).
      const me = d.me?.() ?? ''
      if (conn.transcript.list().some((e) => ownEntry(e, l, me))) d.lines.retire(id)
    },
  )
}
