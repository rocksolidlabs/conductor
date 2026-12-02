import type { SessionWay } from './protocol'

/**
 * A notice a session's view shows over its pane (the badge: a refusal the owner sent, a line of the page's own), with the way the
 * session ran when it was told: what was told for one way says nothing of the other (a chat's refusal of keys over a terminal, or
 * a terminal's over a chat), so it goes as the session moves.
 */
export interface WayNotice {
  text: string
  way: SessionWay
}

/** The notice still shown once the session runs `way`: none where it was told for the other way. */
export function noticeAfterWay(notice: WayNotice | null, way: SessionWay): WayNotice | null {
  return notice && notice.way === way ? notice : null
}
