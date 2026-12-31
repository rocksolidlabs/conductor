// The New work box ("What's next?"): the pure parts of it.

type Pressed = Pick<KeyboardEvent, 'key' | 'ctrlKey' | 'metaKey' | 'altKey'>

/**
 * Whether a key pressed in the box, outside its text fields, is kept from the page behind it: a plain letter, digit or sign, which there
 * opens a page, shares or stops a session, or answers an agent's question. Escape, Tab, Enter, the arrows and every chord pass.
 */
export function restsPageKeys(e: Pressed, inText: boolean): boolean {
  return !inText && !e.ctrlKey && !e.metaKey && !e.altKey && [...e.key].length === 1
}

/** The last name of a folder's path: what a chip and the line beside Enter call it (`/` for the disk itself). */
export function folderName(path: string): string {
  return path.replace(/\/+$/, '').split('/').pop() || path
}

/** What the server read of the folder a start would use (GET /api/roots/check), for the folder `asked` ('' for the server's default). */
export interface FolderRead {
  asked: string
  path: string
  state: string
  branch?: string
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
  if (!s.words) return say(s.phone ? 'No words yet: Start opens it and waits.' : 'No words yet: Enter does nothing, Start opens it and waits.')
  if (!s.takesWords) return say(`${s.phone ? '' : 'Enter does nothing: '}${s.agent} takes no first words. Start opens it, and your words stay here.`)
  const line: LinePart[] = [{ text: s.phone ? 'Starts ' : 'Enter starts ' }, { text: s.agent, kind: 'strong' }]
  if (s.folder) line.push({ text: ' in ' }, { text: folderName(s.folder), kind: 'folder', title: s.folder })
  if (s.branch) line.push({ text: `, on ${s.branch}` })
  if (s.way) line.push({ text: ', ' }, { text: s.way === 'protocol' ? 'in Chat' : 'in its terminal', kind: 'way' })
  if (s.args) line.push({ text: ', with your arguments.' })
  else if (s.yolo === 'on') line.push({ text: ', with Yolo: it runs without asking.' })
  else line.push({ text: s.yolo === 'off' ? '. It asks first.' : '.' })
  return line
}
