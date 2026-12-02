import type { SessionWay } from './protocol'

/**
 * A notice a session's view shows over its pane (the badge: a refusal the owner sent, a line of the page's own), with the way the
 * session ran when it was told: what was told for one way says nothing of the other (a chat's refusal of keys over a terminal, or
 * a terminal's over a chat), so it goes as the session moves.
 */
export interface WayNotice {
  text: string
  way: SessionWay
  /** Told by the move under way (a refusal of what a window sent as it began): it goes as the move ends. */
  move?: boolean
}

/** The notice still shown once the session runs `way`: none where it was told for the other way. */
export function noticeAfterWay(notice: WayNotice | null, way: SessionWay): WayNotice | null {
  return notice && notice.way === way ? notice : null
}

/** The notice still shown once a move has ended: none that the move's own refusal told. */
export function noticeAfterMove(notice: WayNotice | null): WayNotice | null {
  return notice?.move ? null : notice
}
