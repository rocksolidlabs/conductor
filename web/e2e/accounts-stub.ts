import type { Page } from '@playwright/test'
import type { FoundLogin } from '../app/utils/foundLogins'

// GET /api/accounts as a browser stub (issue 1212): a server that owns the accounts, none added yet, and one login folder that two of
// Claude Code's entries set, offered to be added. Its keys are held to the day's server's by stubs.spec.ts.

/** The folder the stub's entries set: its name ends in a space, which is part of it, so an add that trims it sends another folder. */
export const FOUND_FOLDER = '/home/ada/logins/work '
/** The names of the entries that set it, in the catalog's order. */
export const FOUND_ENTRIES = ['Claude work', 'Claude review']
/** The rev the stub's accounts are read at first. */
export const STUB_REV = 7

/** GET /api/accounts as the stub answers it: the app's AccountsDoc (useAccounts.ts) in the parts the stub fills. */
interface StubDoc {
  owner: boolean
  rev: number
  accounts: Array<{ id: string; adapter: string; label: string; folder: string; createdAt: string }>
  adapters: Array<{ adapter: string; name: string; default: string; found?: FoundLogin[] }>
}

/** The stub's first answer. */
export function accountsStub(): StubDoc {
  return {
    owner: true,
    rev: STUB_REV,
    accounts: [],
    adapters: [
      { adapter: 'claude', name: 'Claude Code', default: 'default', found: [{ folder: FOUND_FOLDER, entries: [...FOUND_ENTRIES] }] },
      { adapter: 'codex', name: 'Codex CLI', default: 'default' },
    ],
  }
}

/**
 * Answers the page's GET and POST of /api/accounts from the stub, on top of the context's standing route: an add is kept as sent and
 * answered as the server answers one (201, the account under an id no test server mints, the next rev), and the next read holds the
 * account and no longer the folder found. Every other request goes on to the server.
 */
export async function serveAccounts(page: Page): Promise<{ adds: unknown[] }> {
  const doc = accountsStub()
  const adds: unknown[] = []
  await page.route('**/api/accounts', async (route) => {
    const r = route.request()
    if (r.method() === 'GET') return route.fulfill({ json: doc })
    if (r.method() !== 'POST') return route.fallback()
    const body = r.postDataJSON() as { adapter: string; label: string; folder: string }
    adds.push(body)
    const account = { id: 'a-stubstubstub', adapter: body.adapter, label: body.label, folder: body.folder, createdAt: '2026-11-30T09:00:00Z' }
    doc.rev++
    doc.accounts.push(account)
    for (const ad of doc.adapters) ad.found = ad.found?.filter((f) => !(ad.adapter === body.adapter && f.folder === body.folder))
    return route.fulfill({ status: 201, json: { account, rev: doc.rev } })
  })
  return { adds }
}
