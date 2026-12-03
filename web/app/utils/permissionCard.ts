import { markHidden, markWhole, type MarkedPiece } from './hiddenMarks'
import { markValue, SERVER_ROWS, summaryLine, type MarkedValue, type ShownInput } from './permissionInput'
import type { TranscriptEntry } from './protocol'

// What a chat's permission card draws of the session's text (docs/plans/chat-or-terminal.md, design 11), and what a copy of the
// card yields of it, line by line. PermissionQuestion.vue draws its tool, its line, its folder, a tool server's name and the rows of
// the whole input from cardText's pieces and nothing else, and copiedLines reads the same pieces as a copy takes them, so that the
// two cannot part. The session keeps the strings the card draws, as they are and as drawn (internal/session shownOf), and a fixture of
// generated inputs with the lines copiedLines yields (internal/api/testdata/card-lines.json, permissionCard.test.ts) is read by a Go
// test that shows each line of sixteen bytes or more is among what the session keeps for its entry; it shows nothing of runs of
// shorter lines.

/** Text as the card marks it, and whether any character in it is one a person cannot see. */
export interface Marked {
  pieces: MarkedPiece[]
  hidden: boolean
}

/** One row of the whole input: its name, and its value either as text (`value`) or member by member (`tree`, PermissionValue.vue). */
export interface CardRow {
  key: Marked
  value: Marked
  tree: MarkedValue | null
}

/** Everything of the session's text a card can draw, each piece marked as drawn. */
export interface CardText {
  /** The tool that runs a call, beside its plain words. */
  tool: Marked
  /** The one line: the input's command or path (or its canonical JSON), else, before the input is read, read out of the summary. */
  line: Marked
  /** A tool server's name, as its input holds it (the entry's before the input is read), in the card's head. */
  server: Marked
  /** The folder the request names, unless its input's own `cwd` holds exactly it (the folder said once). */
  cwd: Marked | null
  /** The whole input's rows, a server's in the card's order (SERVER_ROWS), its server's name drawn in the head instead. */
  rows: CardRow[]
  /** Some piece holds a character a person cannot see. */
  hidden: boolean
}

/** The page's own words around a tool server's name in its card's head: a copy of the head takes them and the name in one line. */
export const SERVER_HEAD = { before: 'Tool server ', after: ' asks' } as const

/** The card's text from its entry and its input (null before it is read). */
export function cardText(entry: Pick<TranscriptEntry, 'tool' | 'plain' | 'summary' | 'cwd' | 'server' | 'permissionKind'>, input: ShownInput | null): CardText {
  const serverKind = entry.permissionKind === 'server'
  const tool = markHidden(entry.tool ?? '')
  // Before its input is read (an answered question, a link's view), the line is read out of the entry's summary, in the same form;
  // never the summary's raw JSON.
  const line = markHidden(input ? input.line : summaryLine(entry))
  const all = input?.rows ?? []
  const shown = serverKind ? SERVER_ROWS.flatMap((k) => all.filter((r) => r.key === k)) : all
  // An object or an array is drawn member by member (PermissionValue), every string in it marked; any other value as its text.
  const rows = shown.map((r) => {
    const tree = r.value.kind === 'object' || r.value.kind === 'array' ? markValue(r.value) : null
    return { key: markHidden(r.key), value: tree ? { pieces: [], hidden: tree.hidden } : markWhole(r.text), tree: tree?.value ?? null }
  })
  const server = markHidden(input?.rows.find((r) => r.key === 'server')?.text ?? entry.server ?? '')
  const cwdSaid = !!entry.cwd && all.some((r) => r.key === 'cwd' && r.text === entry.cwd)
  const cwd = entry.cwd && !cwdSaid ? markWhole(entry.cwd) : null
  const hidden = tool.hidden || line.hidden || rows.some((r) => r.key.hidden || r.value.hidden) || !!cwd?.hidden || server.hidden
  return { tool, line, server, cwd, rows, hidden }
}

/** Which of the card's pieces are drawn: the server's head (with a name), the tool, the one line, the whole input. */
export interface CardShows {
  server: boolean
  tool: boolean
  line: boolean
  whole: boolean
}

/**
 * Pieces as MarkedText draws them and a copy takes them: words as typed, a mark as its text, a line break a line's end (`breaks`; else
 * the "⏎ " it is drawn as in one line), a line's end mark nothing (it cannot be selected), trailing spaces a "·" each.
 */
export function copied(pieces: MarkedPiece[], breaks: boolean): string {
  return pieces.map((p) => ('text' in p ? p.text : 'mark' in p ? p.mark : 'br' in p ? (breaks ? '\n' : '⏎ ') : 'eol' in p ? '' : '·'.repeat(p.spaces))).join('')
}

/**
 * What a copy of the whole card yields of the session's text, line by line, in the order drawn: the server's name in its head (with
 * the page's words around it, on its line), the tool, the one line, the folder, and every row's name and value, member by member and
 * item by item. Lines that are the page's own words alone (the plain words, "folder", "It says:", an item's place "1 of 2", the
 * buttons and the lines under them) are not what was captured and are left out; so is an empty line.
 */
export function copiedLines(card: CardText, shows: CardShows): string[] {
  const out: string[] = []
  const add = (text: string) => out.push(...text.split('\n'))
  if (shows.server && card.server.pieces.length) add(SERVER_HEAD.before + copied(card.server.pieces, true) + SERVER_HEAD.after)
  if (shows.tool) add(copied(card.tool.pieces, true))
  if (shows.line) add(copied(card.line.pieces, false))
  if (shows.whole) {
    if (card.cwd) add(copied(card.cwd.pieces, true))
    for (const r of card.rows) {
      add(copied(r.key.pieces, true))
      if (r.tree) addValue(r.tree, add)
      else add(copied(r.value.pieces, true))
    }
  }
  return out.filter((l) => l !== '')
}

function addValue(v: MarkedValue, add: (text: string) => void) {
  if (v.kind === 'object') {
    for (const m of v.members) {
      add(copied(m.key, true))
      addValue(m.value, add)
    }
  } else if (v.kind === 'array') {
    for (const x of v.items) addValue(x, add)
  } else add(copied(v.pieces, true))
}
