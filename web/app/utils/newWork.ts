// The New work box ("What's next?"): the pure parts of it.

type Pressed = Pick<KeyboardEvent, 'key' | 'ctrlKey' | 'metaKey' | 'altKey'>

/**
 * Whether a key pressed in the box, outside its text fields, is kept from the page behind it: a plain letter, digit or sign, which there
 * opens a page, shares or stops a session, or answers an agent's question. Escape, Tab, Enter, the arrows and every chord pass.
 */
export function restsPageKeys(e: Pressed, inText: boolean): boolean {
  return !inText && !e.ctrlKey && !e.metaKey && !e.altKey && [...e.key].length === 1
}

/** What Enter does in the box: starts, or keeps the words as a ticket in Dispatch. */
export type Place = 'start' | 'keep'
/** The switch at the top of the box, each choice with the digit that Alt takes to it. */
export const PLACES: Array<{ id: Place; label: string; digit: string }> = [
  { id: 'start', label: 'Start', digit: '1' },
  { id: 'keep', label: 'Keep in Dispatch', digit: '2' },
]

/** The choice a key moves the switch to: Alt alone with its digit, by the key's place on the board, since with Alt it may type a sign. */
export function placeKey(e: Pressed & Pick<KeyboardEvent, 'code' | 'shiftKey'>): Place | undefined {
  if (!e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return undefined
  return PLACES.find((p) => e.code === `Digit${p.digit}`)?.id
}

/** The last name of a folder's path: what a chip and the line beside Enter call it (`/` for the disk itself). */
export function folderName(path: string): string {
  return path.replace(/\/+$/, '').split('/').pop() || path
}

/**
 * The line under Who: what this start will use of the agent's model, its effort, the account with what is left of it and the
 * arguments typed. Each is absent where the agent has none to choose; the model and the effort are '' for the agent's own.
 */
export function whoLine(o: { model?: string; effort?: string; account?: string; usage: string[]; args: boolean }): string {
  const parts = [
    o.model?.trim() || (o.model !== undefined ? 'Its own model' : ''),
    o.effort ? `${o.effort} effort` : '',
    o.account ? `on ${o.account}` : '',
    ...o.usage,
    o.args ? 'with your arguments' : '',
  ].filter(Boolean)
  const line = parts.join(', ') || 'As it comes'
  return line === parts[0] && !o.model?.trim() ? line[0]!.toUpperCase() + line.slice(1) : line
}

/** What the server read of the folder a start would use (GET /api/roots/check), for the folder `asked` ('' for the server's default). */
export interface FolderRead {
  asked: string
  path: string
  /** Where it leads, as the server names it. */
  real?: string
  /** '' where the read failed. */
  state: string
  branch?: string
  /** In a repository, with a branch checked out or none. */
  git?: boolean
}

/** What the server read of a folder typed, as the quiet line under the field says it; '' for a folder that cannot be used, whose own line says why. */
export function readLine(r: FolderRead | null): string {
  if (r?.state !== 'allowed') return ''
  return r.git ? `git, ${r.branch ?? 'no branch checked out'}` : 'not in git'
}

/** A folder as a chip under Where; `label` its name, after the folder above it where another chip has the same name. */
export interface FolderChip {
  path: string
  label: string
  branch?: string
}

/**
 * The chips under Where: the folders used last (`used`, the last first; a phone shows three), in the order of their names, so that no
 * chip changes place with a press or a start; then the folder chosen that is not among them.
 */
export function folderChips(used: Array<{ path: string; branch?: string }>, end: { path: string; branch?: string } | null, phone: boolean): FolderChip[] {
  const shown = used.slice(0, phone ? 3 : 5).sort((a, b) => folderName(a.path).localeCompare(folderName(b.path)) || a.path.localeCompare(b.path))
  if (end && !shown.some((f) => f.path === end.path)) shown.push(end)
  const twice = (path: string) => shown.filter((f) => folderName(f.path) === folderName(path)).length > 1
  return shown.map(({ path, branch }) => ({ path, branch, label: twice(path) ? path.split('/').filter(Boolean).slice(-2).join('/') || path : folderName(path) }))
}

/** The letters of a project's key as they are typed: capitals and digits, six at most. */
export function keyLetters(typed: string): string {
  return typed.toUpperCase().replace(/[^A-Z0-9]/g, '').slice(0, 6)
}

/** What is wrong with the letters of a project's key; '' for nothing. */
export function lettersProblem(letters: string): string {
  return /^[A-Z][A-Z0-9]{1,5}$/.test(letters) ? '' : 'Two to six letters or digits, a letter first.'
}

/** The line beside Enter while the switch is on Keep in Dispatch. */
export function keepLine(s: { keeping: boolean; blocked: boolean; words: boolean; lettersWrong: boolean; folder: string; phone: boolean }): LinePart[] {
  const say = (text: string) => [{ text }]
  if (s.keeping) return say('It is being kept.')
  if (s.blocked) return say('Nothing is kept for this folder.')
  if (!s.words) return say(s.phone ? 'No words yet: nothing is kept.' : 'No words yet: Enter does nothing.')
  if (s.lettersWrong) return say('The letters are not a key yet: nothing is kept.')
  const line: LinePart[] = [{ text: s.phone ? 'Keeps it as a ticket' : 'Enter only keeps it, as a ticket' }]
  if (s.folder) line.push({ text: ' in ' }, { text: folderName(s.folder), kind: 'folder', title: s.folder })
  line.push({ text: '. Nothing starts. It waits in Dispatch.' })
  return line
}

/** What the line beside Enter is made from: the box's state as it stands. */
export interface EnterState {
  /** A start is on its way. */
  starting: boolean
  /** The folder cannot be used: its own line says why. */
  blocked: boolean
  tooLong: boolean
  /** A typed argument that wants a value has none. */
  argWants: boolean
  words: boolean
  takesWords: boolean
  /** A shell: with no words Enter opens it. */
  shell: boolean
  agent: string
  /** The folder the start would use, its path; '' while it is not known. */
  folder: string
  branch?: string
  /** The way the agent runs, where it can run as a chat; absent for one with its terminal alone. */
  way?: 'terminal' | 'protocol'
  /** `none`: the agent has no Yolo recipe, or its own command holds it: nothing is said of asking. */
  yolo: 'on' | 'off' | 'none'
  /** Arguments are typed: what they do is theirs, so nothing is said of asking. */
  args: boolean
  phone: boolean
}

/** One part of the line: words, the agent's strong name, the folder with its whole path, or the way, a button that changes it. */
export interface LinePart {
  text: string
  kind?: 'strong' | 'folder' | 'way'
  title?: string
}

/**
 * The line beside Enter: what Enter will do now, and where it will not start anything, why. It begins `Enter starts` only when Enter
 * would, says nothing of a branch where there is none, and says that the agent asks first only where that is Conductor's to know.
 */
export function enterLine(s: EnterState): LinePart[] {
  const say = (text: string) => [{ text }]
  if (s.starting) return say('A start is on its way.')
  if (!s.agent) return []
  if (s.blocked) return say('Nothing starts in this folder.')
  if (s.takesWords && s.tooLong) return say('The words are too long: nothing starts.')
  if (s.argWants) return say('An argument has no value yet: nothing starts.')
  const opens = s.shell && !s.words
  if (!s.words && !opens) return say(s.phone ? 'No words yet: Start opens it and waits.' : 'No words yet: Enter does nothing, Start opens it and waits.')
  if (!s.takesWords && !opens) return say(`${s.phone ? '' : 'Enter does nothing: '}${s.shell ? (s.phone ? 'A shell' : 'a shell') : s.agent} takes no first words. Start opens it, and your words stay here.`)
  const line: LinePart[] = opens
    ? [{ text: s.phone ? 'Opens ' : 'Enter opens ' }, { text: 'a shell', kind: 'strong' }]
    : [{ text: s.phone ? 'Starts ' : 'Enter starts ' }, { text: s.agent, kind: 'strong' }]
  if (s.folder) line.push({ text: ' in ' }, { text: folderName(s.folder), kind: 'folder', title: s.folder })
  if (s.branch) line.push({ text: `, on ${s.branch}` })
  if (s.way) line.push({ text: ', ' }, { text: s.way === 'protocol' ? 'in Chat' : 'in its terminal', kind: 'way' })
  if (s.args) line.push({ text: ', with your arguments.' })
  else if (s.yolo === 'on') line.push({ text: ', with Yolo: it runs without asking.' })
  else line.push({ text: s.yolo === 'off' ? '. It asks first.' : '.' })
  return line
}
