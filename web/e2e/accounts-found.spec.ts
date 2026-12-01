import { spawnSync } from 'node:child_process'
import { existsSync, mkdirSync, mkdtempSync, readFileSync, realpathSync, rmSync, symlinkSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { FOUND_ADD, FOUND_BY_ONE, FOUND_BY_TWO, proposedLabel } from '../app/utils/foundLogins'
import { FOUND_ENTRIES, FOUND_FOLDER, STUB_REV, serveAccounts } from './accounts-stub'
import { firstDraw } from './decisions-helpers'
import { dayPage, expect, test } from './fixtures'
import { ownServer, type OwnServer } from './own-server'
import { serverBinary } from './server'

// Settings, Accounts (issue 1212): a login folder an agent's entries set, not an account yet, shown under the agent with the entries
// that set it, and added in one press through the accounts' own add, under the first entry's name. The accounts are the stub's
// (accounts-stub.ts), routed on top of the context's standing route from before the settings page loads.

for (const size of [
  { width: 2000, height: 810 },
  { width: 1440, height: 900 },
  { width: 390, height: 844, touch: true },
]) {
  test(`Accounts shows a login folder its entries set and adds it in one press, at ${size.width} x ${size.height}`, async ({ day, browser }) => {
    void day
    const page = await dayPage(browser, { path: '/', ...size })
    const served = await serveAccounts(page)
    await page.goto('/settings')
    const row = page.locator(`[data-accounts-adapter="claude"] [data-account-found="${FOUND_FOLDER}"]`)
    await firstDraw(row)
    await row.scrollIntoViewIfNeeded()
    const folder = row.locator('[data-account-found-folder]')
    expect(await folder.textContent()).toBe(FOUND_FOLDER)
    await expect(row.locator('[data-account-found-by]')).toHaveText(FOUND_BY_TWO(FOUND_ENTRIES[0]!, FOUND_ENTRIES[1]!))
    const add = row.locator('[data-account-found-add]')
    await expect(add).toHaveText(FOUND_ADD)
    // The folder whole in the window, and its button beside it, neither cut nor out of reach.
    for (const [what, l] of [['the folder', folder], ['the button', add]] as const) {
      const box = await l.boundingBox()
      expect(box, what).not.toBeNull()
      expect(box!.x, what).toBeGreaterThanOrEqual(0)
      expect(box!.x + box!.width, what).toBeLessThanOrEqual(size.width)
    }
    expect(await folder.evaluate((e) => e.scrollWidth <= e.clientWidth)).toBe(true)
    const label = proposedLabel({ folder: FOUND_FOLDER, entries: FOUND_ENTRIES })
    await add.click()
    await expect.poll(() => served.adds).toEqual([{ adapter: 'claude', label, folder: FOUND_FOLDER, expectedRev: STUB_REV }])
    // The accounts read again: the row is gone, the login stands among the logins, and the add says so as any add does.
    await expect(row).toHaveCount(0)
    await expect(page.locator(`[data-accounts-adapter="claude"] [data-account-label="${label}"]`)).toBeVisible()
    await expect(page.locator('[data-accounts-notice]')).toHaveText(`${label} added`)
  })
}

// The same walk against a real server of the test's own, whose one added entry, Claude work, sets Claude Code's login folder to a
// folder the test made: the row is drawn from the server's own reply (its `found`, every key of it), one press adds it, the row is
// gone and the login stands among the logins under the entry's name, and the launch dialog's Account choice for the plain Claude
// Code entry offers it; launched on it, the agent's process gets the folder; a link to the folder, typed into the form or sent by
// the command line, is refused while the account is active and once it is retired. Each run starts its own server and folder (a
// repeat meets nothing of the last), and ends the server before its folders go.
test("against a server of its own, Accounts shows the folder an entry sets from the server's reply, adds it in one press, and Launch offers it", async ({ browser }) => {
  test.setTimeout(test.info().timeout + 120_000)
  const root = realpathSync(mkdtempSync(join(tmpdir(), 'conductor-e2e-found-login-')))
  let own: OwnServer | undefined
  try {
    const login = join(root, 'claude-work')
    mkdirSync(login, { mode: 0o700 })
    own = await ownServer('found-login', { keep: ['claude'], agents: [{ id: 'claude-work', from: 'claude', name: 'Claude work', env: { CLAUDE_CONFIG_DIR: login } }] })
    const api = own.api
    const before = await api.ok<{ adapters: Array<{ adapter: string; found?: unknown }> }>('GET', '/api/accounts')
    expect(before.adapters.find((a) => a.adapter === 'claude')?.found).toEqual([{ folder: login, entries: ['Claude work'] }])
    const page = await dayPage(browser, { server: own.started, path: '/settings' })
    const row = page.locator(`[data-accounts-adapter="claude"] [data-account-found="${login}"]`)
    await firstDraw(row)
    await row.scrollIntoViewIfNeeded()
    await expect(row.locator('[data-account-found-folder]')).toHaveText(login)
    await expect(row.locator('[data-account-found-by]')).toHaveText(FOUND_BY_ONE('Claude work'))
    await row.locator('[data-account-found-add]').click()
    await expect(row).toHaveCount(0)
    const added = page.locator('[data-accounts-adapter="claude"] [data-account-label="Claude work"]')
    await expect(added).toBeVisible()
    await expect(added.locator('[data-account-folder]')).toHaveText(login)
    const after = await api.ok<{ accounts: Array<{ label: string; folder: string; adapter: string }>; adapters: Array<{ adapter: string; found?: unknown }> }>('GET', '/api/accounts')
    expect(after.accounts.map((a) => [a.adapter, a.label, a.folder])).toEqual([['claude', 'Claude work', login]])
    expect(after.adapters.find((a) => a.adapter === 'claude')?.found).toBeUndefined()
    // Launch: the plain Claude Code entry's Account choice offers the login just added.
    await page.getByRole('button', { name: 'Launch agent' }).first().click()
    const dialog = page.getByRole('dialog')
    const agent = dialog.getByRole('radiogroup', { name: 'Agent' }).getByRole('radio', { name: 'Claude Code (e2e stub)' })
    await agent.click()
    await expect(agent).toHaveAttribute('aria-checked', 'true')
    await dialog.locator('[data-account-select]').click()
    await page.getByRole('option', { name: 'Claude work', exact: true }).click()
    await expect(page.getByRole('listbox')).toHaveCount(0)
    await expect(dialog.locator('[data-account-select]')).toContainText('Claude work')
    // Launched on it, the agent's process gets that folder as its login folder: the stub notes its environment's in its transcript.
    const answered = page.waitForResponse((r) => r.request().method() === 'POST' && new URL(r.url()).pathname === '/api/sessions')
    await dialog.getByRole('button', { name: 'Launch', exact: true }).click()
    const answer = await answered
    expect(answer.status(), 'the launch made a session').toBe(201)
    const session = (await answer.json()) as { command?: string[] }
    const at = session.command?.indexOf('--session-id') ?? -1
    const thread = at >= 0 ? (session.command?.[at + 1] ?? '') : ''
    expect(thread, "the agent's own session id").not.toBe('')
    const transcript = join(own.home, '.stub-sessions', `${thread}.txt`)
    await expect.poll(() => (existsSync(transcript) ? readFileSync(transcript, 'utf8') : ''), { timeout: 15_000 }).toContain(`env: CLAUDE_CONFIG_DIR=${login}\n`)
    // The same directory by another name, a link to it, is refused by the add, whoever sends it: typed into the form and sent by the
    // command line, while the account is active and once it is retired.
    const alias = join(root, 'alias')
    symlinkSync(login, alias)
    const held = 'the account "Claude work" of claude has this folder already'
    const id = (await api.ok<{ accounts: Array<{ id: string }> }>('GET', '/api/accounts')).accounts[0]!.id
    for (const state of ['active', 'retired'] as const) {
      if (state === 'retired') {
        const { rev } = await api.ok<{ rev: number }>('GET', '/api/accounts')
        await api.ok('POST', `/api/accounts/${id}/retire`, { expectedRev: rev })
      }
      await page.goto('/settings')
      const form = page.locator('[data-account-add]')
      await firstDraw(form)
      await form.scrollIntoViewIfNeeded()
      await form.locator('[data-account-add-label]').fill('Alias')
      const folderInput = form.locator('[data-account-add-folder] input[role="combobox"]')
      await folderInput.fill(alias)
      await folderInput.press('Escape')
      await expect(folderInput).toHaveValue(alias)
      await form.locator('[data-account-add-submit]').click()
      await expect(page.locator('[data-accounts-error]'), `the form, the account ${state}`).toHaveText(held)
      const cli = spawnSync(serverBinary(), ['accounts', 'add', '--server', own.started.baseURL, '--agent', 'claude', '--label', 'Alias', '--folder', alias], {
        encoding: 'utf8',
        env: { ...process.env, CONDUCTOR_WORKBENCH_TOKEN: own.started.token },
        timeout: 30_000,
      })
      expect(cli.status, `the command line, the account ${state}: ${cli.stderr}`).not.toBe(0)
      expect(cli.stderr, `the command line, the account ${state}`).toContain(held)
    }
    expect((await api.ok<{ accounts: unknown[] }>('GET', '/api/accounts')).accounts).toHaveLength(1)
    // The page closes before its server stops, so that it calls no later server on that port (AGENTS.md).
    await page.context().close()
  } finally {
    await own?.stop()
    rmSync(root, { recursive: true, force: true })
  }
})
