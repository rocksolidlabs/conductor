import type { NewPlan, NewTicket, PlanCheck } from '~/composables/useDispatch'
import { argsText, hasOpenQuote, splitArgs } from './argv'
import type { BrakemanRequest, BriefItem } from './brakeman'
import { closed } from './brakeman'
import { madeKey, utf8Bytes } from './brakemanCards'
import { closedStatus } from './dispatch'
import { PLAN_BOUNDS } from './dispatchPlans'
import type { PlanCommands, StartPair } from './ticketStart'

/**
 * The plan step of Start (#1333): a ticket with no approved plan has one drafted from the project's code (a Brakeman request of kind
 * `plan`), and the person changes any part of it before they approve it. The done lines go into the ticket's acceptance criteria, the rest
 * into a plan revision of the ready-made crew: what is left out, the approach and the questions as its constraints, which the agents are
 * given, the commands as its setup, builds and checks. Nothing here is a shell line: a command is its words.
 */
export type PlanDraft = Extract<BriefItem, { kind: 'draft_plan/1' }>
export type PlanCommand = { id: string; argv: string[] }

/** The most setup commands, and the most builds and tests together (brakeman.MaxDraftCommands, a crew's own bound). */
export const PLAN_COMMANDS = 8
/** A ticket's acceptance criteria, in bytes (dispatch.MaxAcceptance). */
const MAX_ACCEPTANCE = 16 << 10

/** The draft as the person has it: each field a text, a command a line. */
export interface PlanEdits {
  acceptance: string
  leftOut: string
  approach: string
  questions: string[]
  answers: string[]
  setup: string
  builds: string
  checks: string
  files: string
  ci: string
}

export type CommandEdits = Pick<PlanEdits, 'setup' | 'builds' | 'checks' | 'files' | 'ci'>

/** What Conductor runs, as the person has it: of `from`, the plan approved before this one in the project, else the draft. */
export function commandEdits(from: PlanCommands): CommandEdits {
  const text = (l?: readonly string[]) => (l ?? []).join('\n')
  return { setup: commandText(from.setup), builds: commandText(from.builds), checks: commandText(from.checks), files: text(from.files), ci: text(from.ci) }
}

/** Whether `e` has the commands as `from` has them. */
export const sameCommands = (e: CommandEdits, from: PlanCommands) => Object.entries(commandEdits(from)).every(([k, v]) => e[k as keyof CommandEdits] === v)

const bare = (line: string) =>
  line
    .replace(/^\s*(?:[-*+]|\d+[.)])\s+(?:\[[ xX]\]\s+)?/, '')
    .trim()
    .replace(/[.;]$/, '')
    .toLowerCase()

/** The done lines: the ticket's own, untouched, then the draft's that say something the ticket's do not. */
export function doneLines(own: string, added: string): string {
  const has = new Set(own.split('\n').map(bare).filter(Boolean))
  const more = added.split('\n').filter((l) => l.trim() && !has.has(bare(l)))
  if (!own.trim()) return more.join('\n')
  if (!more.length) return own
  return `${own}${own.endsWith('\n') ? '' : '\n'}${more.join('\n')}`
}

/** What only a shell reads in a word, wherever it stands: an operator, a redirection, what it would fill in, a quote inside the word. */
const SHELL = /[&|;<>`"']|\$[\w{(]|^~\//
/** Whether a line's words begin by going into a folder, which Conductor does itself (crew's inFolder). */
const entersFolder = (words: readonly string[]) => words.length > 3 && words[0] === 'cd' && words[2] === '&&'

/** A command as the line the person reads and changes: a word a shell would read otherwise stands in quotes, as planProblem wants it back. */
export function commandLine(c: Pick<PlanCommand, 'argv'>): string {
  const enters = entersFolder(c.argv)
  return c.argv
    .map((a, i) => {
      if (!(SHELL.test(a) || ESCAPED.test(a)) || /\s/.test(a) || (enters && i === 2) || (a.includes('"') && a.includes("'"))) return argsText([a])
      return a.includes('"') ? `'${a}'` : `"${a}"`
    })
    .join(' ')
}
export function commandText(list: readonly PlanCommand[] | undefined): string {
  return (list ?? []).map(commandLine).join('\n')
}

const linesOf = (text: string) => text.split('\n').map((l) => l.trim()).filter(Boolean)
/** A line's words as they are written, one in quotes with them: splitArgs makes one argument of each. */
const written = (line: string): string[] => line.match(/"[^"]*"\S*|'[^']*'\S*|\S+/g) ?? []
/** An operator of a shell that a command takes as a word of its own, written with a backslash as in a terminal: find's \;. */
const ESCAPED = /^\\[;()!]$/

/**
 * The commands of a text, one a line. A line the draft gave and nobody changed is the draft's own command, whatever its words hold; any
 * other is split into words at its spaces, quotes grouping. Each has an id of its own, none of `taken`.
 */
export function commandsOf(text: string, prefix: string, drafted: readonly PlanCommand[], taken: readonly string[] = []): PlanCheck[] {
  const used = new Set(taken)
  const left = [...drafted]
  const mine = linesOf(text).map((line) => {
    const i = left.findIndex((c) => commandLine(c).trim() === line)
    const c = i < 0 ? null : left.splice(i, 1)[0]!
    if (!c || used.has(c.id)) return { id: '', argv: c?.argv ?? written(line).flatMap((w) => (ESCAPED.test(w) ? w.slice(1) : splitArgs(w))) }
    used.add(c.id)
    return { id: c.id, argv: c.argv }
  })
  let n = 0
  return mine.map((c) => {
    if (c.id) return c
    do n++
    while (used.has(`${prefix}-${n}`))
    used.add(`${prefix}-${n}`)
    return { id: `${prefix}-${n}`, argv: c.argv }
  })
}

/** The draft as the person first sees it, on a ticket whose done lines are `own`, with the commands of `from`. */
export function planEdits(d: PlanDraft, own: string, from: PlanCommands = d): PlanEdits {
  return {
    acceptance: doneLines(own, d.acceptance ?? ''),
    leftOut: d.leftOut ?? '',
    approach: d.approach ?? '',
    questions: [...(d.questions ?? [])],
    answers: (d.questions ?? []).map(() => ''),
    ...commandEdits(from),
  }
}

/** What the agents are given beside the done lines, as Markdown. */
export function planConstraints(e: Pick<PlanEdits, 'leftOut' | 'approach' | 'questions' | 'answers'>): string {
  const out: string[] = []
  if (e.leftOut.trim()) out.push('### Left out', e.leftOut.trim())
  if (e.approach.trim()) out.push('### Approach', e.approach.trim())
  const asked = e.questions.map((q, i) => {
    const a = (e.answers[i] ?? '').trim().replace(/\s*\n\s*/g, ' ')
    return `- ${q.trim().replace(/\s*\n\s*/g, ' ')}\n  ${a ? `Answer: ${a}` : 'Not answered: say in the result what was chosen.'}`
  })
  if (asked.length) out.push('### Questions', asked.join('\n'))
  return out.join('\n\n')
}

/** What Conductor runs by the texts of `e`, edited from `d`: a list only where there is something in it. */
export function commandsFrom(e: CommandEdits, d: PlanCommands): PlanCommands {
  const setup = commandsOf(e.setup, 'setup', d.setup ?? [])
  const builds = commandsOf(e.builds, 'build', d.builds ?? [], setup.map((c) => c.id))
  const checks = commandsOf(e.checks, 'check', d.checks ?? [], [...setup, ...builds].map((c) => c.id))
  const files = linesOf(e.files)
  const ci = linesOf(e.ci)
  return {
    ...(setup.length ? { setup } : {}),
    ...(builds.length ? { builds } : {}),
    ...(checks.length ? { checks } : {}),
    ...(files.length ? { files } : {}),
    ...(ci.length ? { ci } : {}),
  }
}

/**
 * The plan revision the approval makes: the ready-made crew of the agents chosen, its commands edited from those of `d`. `firstCommit`:
 * the page says that the press makes the folder's first commit.
 */
export function planOf(e: PlanEdits, d: PlanCommands, pair: StartPair, firstCommit = false): NewPlan {
  const constraints = planConstraints(e)
  return { ready: { ...pair, ...commandsFrom(e, d), ...(firstCommit && { firstCommit }) }, ...(constraints ? { constraints } : {}) }
}

/** Why Conductor, which runs one program, cannot run the line as a shell would: '' where it can. */
function shellProblem(line: string): string {
  const words = written(line)
  const enters = entersFolder(words)
  if (/^[A-Za-z_]\w*=/.test(words[enters ? 3 : 0]!)) return `Write “${line}” with env before it: no shell reads it.`
  // What stands in quotes is the command's own, and what follows them, up to the next space, is not.
  const shell = (w: string, i: number) => !(enters && i === 2) && !ESCAPED.test(w) && SHELL.test(w.replace(/^("[^"]*"|'[^']*')/, ''))
  if (words.some(shell)) return `“${line}” needs a shell. Put each command on a line of its own, or in quotes after sh -c. Quotes go around a whole word, and one with & | ; < or > in it needs them.`
  return ''
}

/** Why the plan cannot be approved as it is, or ''. */
export function planProblem(e: PlanEdits, d: PlanCommands): string {
  if (!e.acceptance.trim()) return 'Say in the done lines what must hold for the ticket to be done.'
  if (utf8Bytes(e.acceptance) > MAX_ACCEPTANCE) return `The done lines are at most ${MAX_ACCEPTANCE >> 10} KiB.`
  if (utf8Bytes(planConstraints(e)) > PLAN_BOUNDS.constraints) return `What is left out, the approach and the questions are at most ${PLAN_BOUNDS.constraints >> 10} KiB together.`
  return commandsProblem(e, d)
}

/** Why Conductor cannot run what `e` says, edited from `d`, or ''. */
export function commandsProblem(e: CommandEdits, d: PlanCommands): string {
  for (const [text, what, drafted] of [
    [e.setup, 'setup commands', d.setup ?? []],
    [`${e.builds}\n${e.checks}`, 'builds and tests together', [...(d.builds ?? []), ...(d.checks ?? [])]],
  ] as const) {
    const lines = linesOf(text)
    if (lines.length > PLAN_COMMANDS) return `At most ${PLAN_COMMANDS} ${what}.`
    // A line nobody changed is the command it came from, whatever its words hold (commandsOf).
    const typed = lines.filter((l) => !drafted.some((c) => commandLine(c).trim() === l))
    const open = typed.find(hasOpenQuote)
    if (open) return `A quote is not closed in “${open}”.`
    const shell = typed.map(shellProblem).find(Boolean)
    if (shell) return shell
  }
  return ''
}

/** A piece of a very big ticket, as the draft would split it: its place in the brief, and the ticket it became once a person did. */
export interface SplitPart {
  index: number
  item: Extract<BriefItem, { kind: 'draft_ticket/1' }>
  key?: string
}

/** How the draft would split the ticket, in the order to build the pieces: none for a ticket that is one piece of work. */
export function splitParts(items: readonly BriefItem[], made: BrakemanRequest['made']): SplitPart[] {
  return items.flatMap((item, index) => (item.kind === 'draft_ticket/1' ? [{ index, item, key: madeKey(index, made) }] : []))
}

/** The piece to start next: the first that is neither done nor cancelled, by the ticket's children as they are now; '' for none. */
export function nextPart(parts: readonly SplitPart[], children: ReadonlyArray<{ key: string; status: string }>): string {
  return parts.find((p) => children.some((c) => c.key === p.key && !closedStatus(c.status)))?.key ?? ''
}

type PlanAsk = Pick<BrakemanRequest, 'state'> & Partial<Pick<BrakemanRequest, 'planner' | 'why'>>

/** Whether a person cancelled the request (the desk's words), which then says nothing; one cancelled for another reason has failed. */
export function personCancelled(r: PlanAsk): boolean {
  return r.state === 'cancelled' && (!r.why || r.why === 'a person cancelled it')
}

/** Where the ticket's plan stands, by its newest plan request: none asked, being written, written, or failed. */
export function planPhase(r: PlanAsk | null): 'none' | 'planning' | 'drafted' | 'failed' {
  if (!r || personCancelled(r)) return 'none'
  if (!closed(r.state)) return 'planning'
  return r.state === 'briefed' ? 'drafted' : 'failed'
}

export function planningWords(r: PlanAsk, agents: ReadonlyArray<{ id: string; name: string }>): string {
  const who = r.planner ? (agents.find((a) => a.id === r.planner)?.name ?? r.planner) : 'Brakeman'
  if (r.state === 'queued') return `${who} will write the plan: it waits its turn.`
  return `${who} is reading the project and writing the plan. It changes nothing.`
}

/** The ticket that has a project's rules written, its done lines ready. */
export function rulesTicket(project: string): NewTicket {
  return {
    project,
    title: "Write the project's rules",
    description: 'This project has no `AGENTS.md` or `CLAUDE.md`, so every agent that works here has to guess how. Write a short `AGENTS.md` at the top of the repository, from what the code, its scripts and its documents show.',
    acceptance: [
      '- `AGENTS.md` at the top of the repository says what the project is, where its parts are, and how to build, run and test it.',
      '- Each command it names was run in a fresh checkout and works.',
      '- It gives the rules the code already keeps, and invents none.',
      '- It fits on one page, and leaves out what the code says by itself.',
      '- `CLAUDE.md` beside it holds the one line `@AGENTS.md`, so that every agent reads the same rules.',
    ].join('\n'),
  }
}
