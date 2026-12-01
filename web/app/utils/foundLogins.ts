/**
 * The login folders an agent's entries set that Settings, Accounts offers to add (issue 1212): `found` of an adapter in `GET
 * /api/accounts` (docs/protocol.md, Capacity), each a folder, the names of the entries that set it (at most 8) and how many more.
 * The add is the accounts' own add, with a label proposed from the first entry's name.
 */

/** A folder an entry of the adapter sets as its login folder, not an account yet. */
export interface FoundLogin {
  folder: string
  /** The names of the entries that set it, in the catalog's order: at most 8. */
  entries: string[]
  /** How many more entries set it. */
  more?: number
}

/** Under the folder, set by one entry. */
export const FOUND_BY_ONE = (name: string) => `Set by the agent ${name}`
/** Under the folder, set by two entries. */
export const FOUND_BY_TWO = (a: string, b: string) => `Set by the agents ${a} and ${b}`
/** Under the folder, set by more than two entries: the first two named, the rest counted. */
export const FOUND_BY_MANY = (a: string, b: string, more: number) => `Set by the agents ${a}, ${b} and ${more} more`
/** The row's one button: the same act as the form's Add account, so the same words; tests find it by its data attribute. */
export const FOUND_ADD = 'Add account'

/** The words under a found folder, naming the entries that set it. */
export function foundByWords(f: FoundLogin): string {
  const [a = '', b = ''] = f.entries
  const total = f.entries.length + (f.more ?? 0)
  if (total <= 1) return FOUND_BY_ONE(a)
  if (total === 2) return FOUND_BY_TWO(a, b)
  return FOUND_BY_MANY(a, b, total - 2)
}

/** An account's label at its longest, in characters, as the server counts them (capacity.MaxLabel). */
export const LABEL_MAX = 60

/**
 * The label a found folder is added under: its first entry's name, cut to the label's bound. When an account of the agent holds that
 * label already (`taken`: every account of the adapter, retired ones too), the smallest free `<label> 2`, `<label> 3`, and so on,
 * the name cut so that the number fits the bound: two logins of one label would be told apart by nothing in Launch's Account choice.
 */
export function proposedLabel(f: FoundLogin, taken: readonly string[] = []): string {
  const name = Array.from((f.entries[0] ?? '').trim())
  const cut = (n: number) => name.slice(0, n).join('').trim()
  const held = new Set(taken.map((t) => t.trim()))
  const label = cut(LABEL_MAX)
  if (!held.has(label)) return label
  for (let n = 2; ; n++) {
    const numbered = `${cut(LABEL_MAX - ` ${n}`.length)} ${n}`
    if (!held.has(numbered)) return numbered
  }
}
