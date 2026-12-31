import type { Locator, Page, Route } from '@playwright/test'
import { mkdirSync, mkdtempSync, realpathSync, rmSync, writeFileSync } from 'node:fs'
import { randomBytes } from 'node:crypto'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { DAILY, atRest, dayPage, expect, openLaunchDialog, openMore, test } from './fixtures'
import { noSideways, probeColour, tapTarget } from './layout'
import { ownServer, type OwnServer } from './own-server'

// The Launch agent dialog (the six screens' Launch agent, UX3 R26 and R26b): its face holds the agents as chips, Folder, the account
// with its usage in one line, `What should it do?` with the cursor in it, More options folded, and Yolo beside Launch. Enter in the
// task launches, once; Ctrl+Enter launches from any field; what is wrong is said where it is wrong. On a server of its own, with
// copies of the Claude Code and Codex stubs whose prompt the server knows, so that the dialog offers them a task. Launches are held by
// a route, or refused by the server, so no session is made.

let own: OwnServer

test.describe.configure({ mode: 'serial' })

/** The stub's own prompt, "> " and what is typed after it as the last row: what the server recognises before it types a first message. */
const STUB_PROMPT = String.raw`(?m)^> ?[^\n]*\s*\z`
const PROMPTED = 'Claude Code'
const PROMPTED_CODEX = 'Codex CLI'
const PLAIN = 'Plain (e2e stub)'
const CHAT_ONLY = 'Chat only'
/** The ids of the agents above: a chip is found by its agent's id, never by its name (see chip). */
const IDS: Record<string, string> = { [PROMPTED]: 'prompted', [PROMPTED_CODEX]: 'prompted-codex', [PLAIN]: 'plain', [CHAT_ONLY]: 'chat-only' }
/**
 * The agent's chip in the open dialog, by its id. By name there can be two: a built-in agent whose program is still being looked up is
 * listed as available (lookupCache.installed), so the built-in Claude Code stands beside this spec's for as long as that takes (#281).
 */
const chip = (within: Locator, name: string) => within.locator(`[data-launch-agent="${IDS[name]}"]`)

test.beforeAll(async () => {
  test.setTimeout(120_000)
  // The few agents a person has, named as a person's catalog names them (the e2e catalog's sixteen, each named twice as long,
  // would make any dialog scroll): Claude Code and Codex CLI, both taking a task, Plain, which takes none, and the built-in shell.
  own = await ownServer('launch-dialog', {
    agents: [
      { id: 'prompted', from: 'claude', env: { STUB_TUI: '1' }, promptShape: STUB_PROMPT, name: PROMPTED },
      { id: 'prompted-codex', from: 'codex', env: { STUB_TUI: '1' }, promptShape: STUB_PROMPT, name: PROMPTED_CODEX },
      // An agent that runs as a chat and takes no model and no arguments: its More options holds nothing (#1227).
      { id: 'chat-only', from: 'plain', env: {}, protocol: { name: 'claude-stream-json' }, allowArgs: false, name: CHAT_ONLY },
    ],
    keep: ['plain'],
  })
})

/** Sessions a test launched for real: ended before the server goes. */
const made: string[] = []

test.afterAll(async () => {
  for (const id of made) await own.api.stopSession(id).catch(() => {})
  await own.stop()
})

/** The Launch dialog opened from the page's Launch agent button, once its Launch button is drawn. */
async function openLaunch(page: Page): Promise<Locator> {
  const dialog = await openLaunchDialog(page)
  await expect(dialog.getByRole('button', { name: 'Launch', exact: true })).toBeVisible()
  return dialog
}

/** Picks the agent named in the open dialog. */
async function pick(dialog: Locator, name: string) {
  const radio = chip(dialog, name)
  await radio.click()
  await expect(radio).toHaveAttribute('aria-checked', 'true')
}

/**
 * The dialog opened on the prompted stub as a person meets it every day: picked once, the dialog closed, and opened again, so that
 * the agent of the last opening is the one picked and nothing the test did has moved the focus. Returns it at rest.
 */
async function openOnPrompted(page: Page): Promise<Locator> {
  let dialog = await openLaunch(page)
  await pick(dialog, PROMPTED)
  await dialog.getByRole('button', { name: 'Cancel' }).click()
  await expect(dialog).toHaveCount(0)
  dialog = await openLaunch(page)
  await expect(chip(dialog, PROMPTED)).toHaveAttribute('aria-checked', 'true')
  await expect(dialog.locator('[data-launch-message-input]')).toBeVisible()
  await atRest(dialog)
  return dialog
}

/** Holds every launch the page sends (POST /api/sessions) until `refuse`, which aborts them all: no session is made. */
async function holdLaunches(page: Page): Promise<{ held: Route[]; refuse: () => Promise<void> }> {
  const held: Route[] = []
  const match = (url: URL) => url.pathname === '/api/sessions'
  await page.route(match, (route) => (route.request().method() === 'POST' ? void held.push(route) : route.fallback()))
  return {
    held,
    refuse: async () => {
      for (const r of held) await r.abort().catch(() => {})
      await page.unroute(match)
    },
  }
}

test('the cursor is in What should it do? as the dialog opens, Shift+Enter is a new line, and Enter launches once', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started })
  const dialog = await openOnPrompted(page)
  const task = dialog.locator('[data-launch-message-input]')
  await expect(task).toBeFocused()

  const launches = await holdLaunches(page)
  // Every launch the page sends from now on, held or not.
  let posts = 0
  page.on('request', (r) => {
    if (r.method() === 'POST' && new URL(r.url()).pathname === '/api/sessions') posts++
  })
  await page.keyboard.type('say hello')
  await page.keyboard.press('Shift+Enter')
  await page.keyboard.type('twice')
  await expect(task).toHaveValue('say hello\ntwice')
  expect(launches.held, 'Shift+Enter sent nothing').toHaveLength(0)

  await page.keyboard.press('Enter')
  await expect.poll(() => launches.held.length, { message: 'Enter sent the launch' }).toBe(1)
  expect(launches.held[0]!.request().postDataJSON()).toMatchObject({ agentId: 'prompted', message: 'say hello\ntwice' })
  // Pressed again while the launch is out: nothing more is sent. The held launch is then refused with the hold still on, so that a
  // second launch would be held and counted, and judged once the refusal is drawn.
  await page.keyboard.press('Enter')
  await launches.held[0]!.abort()
  await expect(dialog.locator('[data-launch-error]')).toBeVisible()
  expect(posts, 'the second Enter sent nothing').toBe(1)
  expect(launches.held, 'the second Enter sent nothing').toHaveLength(1)
  await launches.refuse()
  // The dialog stays, with what was typed.
  await expect(task).toHaveValue('say hello\ntwice')
})

test('Ctrl+Enter launches from the folder field', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started })
  const dialog = await openOnPrompted(page)
  const launches = await holdLaunches(page)
  const folder = dialog.locator('[data-dir-input] input[role="combobox"]')
  await folder.focus()
  await expect(folder).toBeFocused()
  await page.keyboard.press('ControlOrMeta+Enter')
  await expect.poll(() => launches.held.length, { message: 'Ctrl+Enter sent the launch' }).toBe(1)
  await launches.refuse()
  await expect(dialog.locator('[data-launch-error]')).toBeVisible()
})

/**
 * Holds every folder check the page asks from now on (GET /api/roots/check), in the order asked. The page waits for them as long as the
 * test may run: its own 5 s would abort a check held longer on a loaded machine, and `release` then waits for a request that never ends.
 */
async function holdChecks(page: Page): Promise<{ held: Route[]; release: (r: Route) => Promise<void>; releaseAll: () => Promise<void> }> {
  await page.evaluate((ms) => void ((window as Window & { conductorFolderCheckMs?: number }).conductorFolderCheckMs = ms), test.info().timeout)
  const held: Route[] = []
  const match = (u: URL) => u.pathname === '/api/roots/check'
  await page.route(match, (r) => void held.push(r))
  /** Lets one held check go on and waits until its answer has reached the page. */
  const release = async (r: Route) => {
    const done = page.waitForEvent('requestfinished', (q) => q === r.request())
    await r.continue()
    await done
  }
  return {
    held,
    release,
    releaseAll: async () => {
      await page.unroute(match)
      for (const r of held.splice(0)) await r.continue().catch(() => {})
    },
  }
}

test('a launch pressed and cancelled while its folder is checked sends nothing when the check answers, and the next opening keeps its own fields', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started })
  let dialog = await openOnPrompted(page)
  const launches = await holdLaunches(page)
  let posts = 0
  page.on('request', (r) => {
    if (r.method() === 'POST' && new URL(r.url()).pathname === '/api/sessions') posts++
  })
  const task = () => dialog.locator('[data-launch-message-input]')
  const folder = () => dialog.getByLabel('Folder', { exact: true })
  await folder().fill(own.repo)
  await task().click()
  await task().fill('the first task')
  const checks = await holdChecks(page)
  await dialog.locator('[data-launch-submit]').click()
  await expect.poll(() => checks.held.length, { message: "Launch asked the folder's check" }).toBe(1)
  const pressed = checks.held[0]!
  await expect(dialog.locator('[data-launch-submit]')).toBeDisabled()
  await dialog.getByRole('button', { name: 'Cancel' }).click()
  await expect(dialog).toHaveCount(0)
  // Opened again: another agent picked, another task typed, and another folder, whose line is drawn only once its own check answers.
  dialog = await openLaunch(page)
  await pick(dialog, PROMPTED_CODEX)
  await task().fill('another task')
  const missing = join(own.root, 'no-such-folder')
  await folder().fill(missing)
  await task().click()
  // The press's check answers first, and reaches the page before any check of this opening.
  await checks.release(pressed)
  await checks.releaseAll()
  await expect(dialog.locator('[data-launch-folder-line]')).toHaveText('There is no folder at this path.')
  expect(posts, 'the first opening sent nothing once its check answered').toBe(0)
  expect(launches.held).toHaveLength(0)
  // This opening holds what was typed in it, and Launch sends nothing under way.
  await expect(chip(dialog, PROMPTED_CODEX)).toHaveAttribute('aria-checked', 'true')
  await expect(task()).toHaveValue('another task')
  await expect(folder()).toHaveValue(missing)
  await expect(dialog.locator('[data-launch-submit]')).toBeEnabled()
  await expect(dialog.locator('[data-launch-error]')).toHaveCount(0)
  await launches.refuse()
})

test('from the press until its answer nothing in the dialog takes input, and what is sent is what was there at the press', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started })
  const dialog = await openOnPrompted(page)
  const launches = await holdLaunches(page)
  const task = dialog.locator('[data-launch-message-input]')
  await dialog.getByLabel('Folder', { exact: true }).fill(own.repo)
  await task.click()
  await task.fill('the task as pressed')
  const checks = await holdChecks(page)
  await dialog.locator('[data-launch-submit]').click()
  await expect.poll(() => checks.held.length, { message: "Launch asked the folder's check" }).toBe(1)
  // While the check is out the task takes neither the focus nor keys.
  await task.focus()
  await expect(task).not.toBeFocused()
  await page.keyboard.type('typed while it was checked')
  await expect(task).toHaveValue('the task as pressed')
  await expect(dialog.locator('form')).toHaveAttribute('aria-busy', 'true')
  await checks.releaseAll()
  await expect.poll(() => launches.held.length, { message: 'the launch was sent once its check answered' }).toBe(1)
  expect(launches.held[0]!.request().postDataJSON()).toMatchObject({ agentId: 'prompted', cwd: own.repo, message: 'the task as pressed' })
  await launches.refuse()
  await expect(dialog.locator('[data-launch-error]')).toBeVisible()
  // Refused, the fields take input again.
  await expect(dialog.locator('form')).not.toHaveAttribute('aria-busy')
  await task.fill('the task again')
  await expect(task).toHaveValue('the task again')
})

test('while its folder is checked Escape and Cancel still close the dialog, and a refusal puts the focus back where it was', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started })
  let dialog = await openOnPrompted(page)
  const task = () => dialog.locator('[data-launch-message-input]')
  // The press under way: the form busy, and the focus on the dialog itself, where the keys go while its fields take none.
  const busy = async () => {
    await expect(dialog.locator('form')).toHaveAttribute('aria-busy', 'true')
    await expect(page.getByRole('dialog')).toBeFocused()
  }
  // No launch of this test reaches the server, whatever the dialog does: one that did would be the next test's last launch, its
  // folder already in Folder (CI, 2026-11-28: a check the line gave up on after its 5 s let a launch go, and test 399 met its record).
  const launches = await holdLaunches(page)
  // Folder's list, closed as the task takes the focus, is gone before the press: through its closing animation it is the top layer,
  // and an Escape then is its own (CI, 2026-11-28: one pressed then closed nothing). Its animations run slowly across the step, so a
  // press made before it is gone fails every run, not only on a quick machine.
  const cdp = await page.context().newCDPSession(page)
  await cdp.send('Animation.enable')
  await cdp.send('Animation.setPlaybackRate', { playbackRate: 0.1 })
  await dialog.getByLabel('Folder', { exact: true }).fill(own.repo)
  await task().click()
  await task().fill('say hello')
  await expect(page.getByRole('listbox', { includeHidden: true })).toHaveCount(0)
  await cdp.send('Animation.setPlaybackRate', { playbackRate: 1 })
  const checks = await holdChecks(page)
  // Enter in the task launches; with its check out, Escape closes the dialog, and nothing is sent.
  await page.keyboard.press('Enter')
  await busy()
  await page.keyboard.press('Escape')
  await expect(dialog).toHaveCount(0)
  // Opened again and launched again: Cancel, reached from the keyboard, closes it too.
  dialog = await openLaunch(page)
  await expect(task()).toBeFocused()
  await page.keyboard.press('Enter')
  await busy()
  await dialog.getByRole('button', { name: 'Cancel' }).focus()
  await page.keyboard.press('Enter')
  await expect(dialog).toHaveCount(0)
  // The held checks answered and handled (a request made after their answers is answered after the page has handled them): neither
  // closed dialog sent its launch.
  const released = checks.held.map((r) => r.request())
  await checks.releaseAll()
  await Promise.all(released.map((q) => q.response()))
  expect(await page.evaluate(() => fetch('/api/health').then((r) => r.status))).toBe(200)
  expect(launches.held, 'neither closed dialog sent its launch').toHaveLength(0)
  await launches.refuse()
  // A launch the server refuses: the focus is back in the task, where Enter was pressed.
  const match = (url: URL) => url.pathname === '/api/sessions'
  await page.route(match, (route) =>
    route.request().method() === 'POST' ? route.fulfill({ status: 500, contentType: 'application/json', body: JSON.stringify({ error: { code: 'spawn_failed', message: 'could not start the agent process' } }) }) : route.fallback(),
  )
  dialog = await openLaunch(page)
  await expect(task()).toBeFocused()
  await page.keyboard.press('Enter')
  await expect(dialog.locator('[data-launch-error]')).toHaveText('Not started: could not start the agent process.')
  await expect(task()).toBeFocused()
  await page.unroute(match)
})

test('Yolo sits beside Launch, reads the same on and off, is in no warning colour, and is off and disabled for an agent that cannot skip its prompts', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started })
  const dialog = await openOnPrompted(page)
  const footer = dialog.locator('[data-slot="footer"]')
  const yolo = footer.locator('[data-yolo-switch]')
  const words = footer.locator('[data-yolo-words]')
  await expect(yolo).toBeVisible()
  await expect(words).toHaveText('skips permission prompts')
  // Never inside the fold.
  await expect(dialog.locator('[data-more] [data-yolo-switch]')).toHaveCount(0)

  const was = await yolo.getAttribute('aria-checked')
  await yolo.click()
  await expect(yolo).not.toHaveAttribute('aria-checked', was!)
  await expect(words).toHaveText('skips permission prompts')
  if ((await yolo.getAttribute('aria-checked')) !== 'true') {
    await yolo.click()
    await expect(yolo).toHaveAttribute('aria-checked', 'true')
  }
  await expect(words).toHaveText('skips permission prompts')
  await atRest(yolo)
  const on = await yolo.evaluate((el) => getComputedStyle(el).backgroundColor)
  expect(await probeColour(page, on), 'Yolo on is not drawn in the warning colour').not.toBe(await probeColour(page, 'var(--ui-warning)'))
  expect(await probeColour(page, await words.evaluate((el) => getComputedStyle(el).color))).not.toBe(await probeColour(page, 'var(--ui-warning-text)'))

  // An agent with no recipe: the switch off and disabled, saying why in place of the words.
  await pick(dialog, PLAIN)
  await expect(yolo).toBeDisabled()
  await expect(yolo).toHaveAttribute('aria-checked', 'false')
  await expect(words).toHaveText(`${PLAIN} cannot skip its prompts`)
  await expect(dialog.locator('[data-yolo-missing]')).toHaveCount(0)
})

test('a model and arguments set inside More options are named on its closed row, whole, and nothing is named when all is as it comes', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started })
  const dialog = await openOnPrompted(page)
  const button = dialog.locator('[data-more-options]')
  await expect(button).toHaveAttribute('aria-expanded', 'false')
  await expect(dialog.locator('[data-more-line]')).toHaveCount(0)
  const more = await openMore(dialog)
  await more.locator('[data-launch-model-input]').fill('opus')
  await more.locator('[data-launch-args]').fill('--add-dir ../shared "two words"')
  await button.click()
  await expect(button).toHaveAttribute('aria-expanded', 'false')
  const line = dialog.locator('[data-more-line]')
  await expect(line).toHaveText('opus · --add-dir ../shared "two words"')
  await expect(line).toBeVisible()
  // Cleared again, the row names nothing.
  await openMore(dialog)
  await more.locator('[data-launch-model-input]').fill('')
  await more.locator('[data-launch-args]').fill('')
  await button.click()
  await expect(dialog.locator('[data-more-line]')).toHaveCount(0)
})

for (const size of [DAILY, { width: 1440, height: 810 }]) {
  test(`at ${size.width} x ${size.height} the usage is in view beside the account with More options closed, and Launch with it`, async ({ browser }) => {
    const page = await dayPage(browser, { server: own.started, ...size })
    const dialog = await openOnPrompted(page)
    await expect(dialog.locator('[data-more-options]')).toHaveAttribute('aria-expanded', 'false')
    const usage = dialog.locator('[data-launch-usage]')
    await expect(usage).toBeInViewport()
    await expect(dialog.locator('[data-launch-account]')).toBeInViewport()
    await expect(dialog.getByRole('button', { name: 'Launch', exact: true })).toBeInViewport()
  })
}

test('on a phone the footer wraps, Yolo above the buttons, and nothing scrolls sideways', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started, path: '/sessions', width: 390, height: 844, touch: true })
  const dialog = await openOnPrompted(page)
  const footer = dialog.locator('[data-slot="footer"]')
  const yolo = footer.locator('[data-launch-yolo]')
  const launch = footer.getByRole('button', { name: 'Launch', exact: true })
  await expect(yolo).toBeVisible()
  await expect(launch).toBeVisible()
  const y = (await yolo.boundingBox())!
  const l = (await launch.boundingBox())!
  expect(y.y + y.height, 'Yolo sits above the buttons').toBeLessThanOrEqual(l.y + 0.5)
  await noSideways(page, { root: dialog })
})

test('the dialog says what it is for, its agents are chips with one Tab stop, and a chip pressed hands the cursor back to the task', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started })
  const dialog = await openOnPrompted(page)
  await expect(dialog.locator('[data-slot="description"]')).toHaveText('Start an agent in a folder.')
  const row = dialog.getByRole('radiogroup', { name: 'Agent' })
  const chips = row.getByRole('radio')
  // One Tab stop: the picked chip alone is in the tab order.
  await expect(row.locator('[role="radio"][tabindex="0"]')).toHaveCount(1)
  await expect(chip(row, PROMPTED)).toHaveAttribute('tabindex', '0')
  const task = dialog.locator('[data-launch-message-input]')
  await expect(task).toBeFocused()
  await page.keyboard.type('say hello')
  // A chip pressed with the pointer: picked, and the cursor back in the task with its text.
  const codex = chip(row, PROMPTED_CODEX)
  await codex.click()
  await expect(codex).toHaveAttribute('aria-checked', 'true')
  await expect(task).toBeFocused()
  await expect(task).toHaveValue('say hello')
  // The arrows move the choice within the row, and the focus with it; it never leaves the row.
  await codex.focus()
  const ids = await chips.evaluateAll((els) => els.map((e) => e.getAttribute('data-launch-agent')))
  const next = ids[(ids.indexOf('prompted-codex') + 1) % ids.length]!
  await page.keyboard.press('ArrowRight')
  const moved = row.locator(`[data-launch-agent="${next}"]`)
  await expect(moved).toHaveAttribute('aria-checked', 'true')
  await expect(moved).toBeFocused()
  await expect(moved).toHaveAttribute('tabindex', '0')
  await page.keyboard.press('ArrowLeft')
  await expect(codex).toBeFocused()
  await expect(codex).toHaveAttribute('aria-checked', 'true')
  // The old card's description line under the row is gone: it is each chip's tooltip now.
  await expect(dialog.locator('form > p.text-xs')).toHaveCount(0)
})

test('an agent that takes no task says it starts at its prompt, and the dialog opened on it has the focus on Launch', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started })
  let dialog = await openLaunch(page)
  await pick(dialog, PLAIN)
  await expect(dialog.locator('[data-launch-message]')).toHaveCount(0)
  await expect(dialog.locator('[data-launch-no-message]')).toHaveText(`${PLAIN} starts at its prompt. Type your task in its terminal.`)
  await expect(dialog).not.toContainText('Conductor types a first message')
  await dialog.getByRole('button', { name: 'Cancel' }).click()
  await expect(dialog).toHaveCount(0)
  dialog = await openLaunch(page)
  await atRest(dialog)
  await expect(dialog.locator('[data-launch-submit]')).toBeFocused()
  const launches = await holdLaunches(page)
  await page.keyboard.press('Enter')
  await expect.poll(() => launches.held.length, { message: 'Enter on Launch sent the launch' }).toBe(1)
  expect(launches.held[0]!.request().postDataJSON()).toMatchObject({ agentId: 'plain' })
  await launches.refuse()
})

test("Folder is named so, shows the folder a launch runs in, and reads a leading ~/ as the server's home", async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started })
  const dialog = await openOnPrompted(page)
  await expect(dialog).not.toContainText('Working directory')
  await expect(dialog).not.toContainText('must be under an allowed root')
  const folder = dialog.getByLabel('Folder', { exact: true })
  await expect(folder).toHaveAttribute('placeholder', own.repo)
  await folder.click()
  await page.keyboard.type('~/')
  await expect(folder).toHaveValue(`${own.home}/`)
})

test('a folder agents cannot use is said under Folder before the press, and Launch sends nothing until it changes', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started })
  const dialog = await openOnPrompted(page)
  const folder = dialog.getByLabel('Folder', { exact: true })
  const line = dialog.locator('[data-launch-folder-line]')
  const launch = dialog.locator('[data-launch-submit]')
  let posts = 0
  page.on('request', (r) => {
    if (r.method() === 'POST' && new URL(r.url()).pathname === '/api/sessions') posts++
  })
  const file = join(own.root, 'a-file.txt')
  writeFileSync(file, 'not a folder\n')
  // A folder of the spec's own, outside the folder agents may use.
  const outsideFolder = realpathSync(mkdtempSync(join(tmpdir(), 'conductor-e2e-outside-')))
  // This spec's server is no desktop app's: its folders are its configuration's, and no press is offered (launch-folder.spec.ts has it).
  const cases = [
    { path: '/', words: "Agents can't use the whole disk. Pick a folder inside it." },
    { path: outsideFolder, words: "Agents can't use this folder. Add it to this server's folders agents can use, or pick another." },
    { path: join(own.root, 'no-such-folder'), words: 'There is no folder at this path.' },
    { path: file, words: 'This is a file, not a folder.' },
  ]
  for (const c of cases) {
    await folder.fill(c.path)
    // The folder's list closed: the task takes the focus, then Launch is pressed.
    await dialog.locator('[data-launch-message-input]').click()
    await expect(line, c.path).toHaveText(c.words)
    await expect(folder).toHaveAttribute('aria-invalid', 'true')
    await expect(dialog.locator('[data-launch-allow]')).toHaveCount(0)
    await launch.click()
    await expect(folder).toBeFocused()
    expect(posts, c.path).toBe(0)
  }
  rmSync(outsideFolder, { recursive: true, force: true })
  // Changed, the line goes.
  await folder.fill(own.repo)
  await dialog.locator('[data-launch-message-input]').click()
  await expect(line).toHaveCount(0)
  await expect(folder).not.toHaveAttribute('aria-invalid', 'true')
})

test("a server that cannot check a folder (an older one) still says its refusal of the launch under Folder, in plain words", async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started })
  const dialog = await openOnPrompted(page)
  await page.route((u) => u.pathname === '/api/roots/check', (r) => r.fulfill({ status: 404, contentType: 'application/json', body: JSON.stringify({ error: { code: 'not_found', message: 'not found' } }) }))
  const folder = dialog.getByLabel('Folder', { exact: true })
  await folder.fill(join(own.root, 'no-such-folder'))
  await dialog.locator('[data-launch-message-input]').click()
  const answered = page.waitForResponse((r) => r.request().method() === 'POST' && new URL(r.url()).pathname === '/api/sessions')
  await dialog.locator('[data-launch-submit]').click()
  expect((await answered).status()).toBe(400)
  await expect(dialog.locator('[data-launch-folder-refused]')).toHaveText('There is no folder at this path.')
  await expect(dialog.locator('[data-launch-folder-line]')).toHaveCount(0)
  await expect(folder).toHaveAttribute('aria-invalid', 'true')
  await expect(folder).toBeFocused()
  // A folder outside the folders agents may use, in a plain tab: the line's words for the way on there is, with no "yet".
  const away = realpathSync(mkdtempSync(join(tmpdir(), 'conductor-e2e-away-')))
  try {
    await folder.fill(away)
    await dialog.locator('[data-launch-message-input]').click()
    const again = page.waitForResponse((r) => r.request().method() === 'POST' && new URL(r.url()).pathname === '/api/sessions')
    await dialog.locator('[data-launch-submit]').click()
    expect((await again).status()).toBe(400)
    const refused = dialog.locator('[data-launch-folder-refused]')
    await expect(refused).toContainText("Agents can't use this folder.")
    await expect(refused).not.toContainText('yet')
    await expect(refused).not.toContainText('allowed roots')
  } finally {
    rmSync(away, { recursive: true, force: true })
  }
  await page.unroute((u) => u.pathname === '/api/roots/check')
})

test("another refusal is said on top as Not started, in the server's words with no code, and the fields are kept", async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started })
  const dialog = await openOnPrompted(page)
  const match = (url: URL) => url.pathname === '/api/sessions'
  await page.route(match, (route) =>
    route.request().method() === 'POST' ? route.fulfill({ status: 500, contentType: 'application/json', body: JSON.stringify({ error: { code: 'spawn_failed', message: 'could not start the agent process' } }) }) : route.fallback(),
  )
  await dialog.locator('[data-launch-message-input]').fill('say hello')
  await dialog.locator('[data-launch-submit]').click()
  const alert = dialog.locator('[data-launch-error]')
  await expect(alert).toHaveText('Not started: could not start the agent process.')
  await expect(alert).toHaveAttribute('data-launch-error-code', 'spawn_failed')
  await expect(alert).not.toContainText('spawn_failed')
  await expect(dialog.locator('[data-launch-message-input]')).toHaveValue('say hello')
  await page.unroute(match)
})

for (const size of [DAILY, { width: 1440, height: 810 }]) {
  test(`at ${size.width} x ${size.height} the closed dialog's body does not scroll`, async ({ browser }) => {
    const page = await dayPage(browser, { server: own.started, ...size })
    const dialog = await openOnPrompted(page)
    await expect(dialog.locator('[data-more-options]')).toHaveAttribute('aria-expanded', 'false')
    await expect(dialog.locator('[data-launch-usage]')).toBeVisible()
    const body = dialog.locator('[data-slot="body"]')
    const overflow = await body.evaluate((el) => el.scrollHeight - el.clientHeight)
    expect(overflow, "the closed dialog's body does not scroll").toBeLessThanOrEqual(0.5)
  })
}

// Name is used at most launches, so it is on the face under the agents, above Folder, with More options closed (#1227).
for (const size of [{ ...DAILY, touch: false }, { width: 1440, height: 810, touch: false }, { width: 390, height: 844, touch: true }]) {
  test(`at ${size.width} x ${size.height} Name is on the face with More options closed, above Folder, and the session started has the name typed`, async ({ browser }) => {
    const page = await dayPage(browser, { server: own.started, ...size, ...(size.touch ? { path: '/sessions' } : {}) })
    const dialog = await openOnPrompted(page)
    await expect(dialog.locator('[data-more-options]')).toHaveAttribute('aria-expanded', 'false')
    // The tallest face: the account and its usage drawn, and the task.
    await expect(dialog.locator('[data-launch-account]')).toBeVisible()
    await expect(dialog.locator('[data-launch-usage]')).toBeVisible()
    const name = dialog.getByRole('textbox', { name: 'Name', exact: true })
    await expect(name).toBeVisible()
    await expect(dialog.locator('[data-more]').getByRole('textbox', { name: 'Name', exact: true })).toHaveCount(0)
    await expect(name).toHaveAttribute('placeholder', 'Made from the task')
    await expect(name).not.toHaveAttribute('data-clone-name')
    await atRest(dialog)
    const agents = (await dialog.getByRole('radiogroup', { name: 'Agent' }).boundingBox())!
    const at = (await name.boundingBox())!
    const folder = (await dialog.locator('[data-launch-folder]').boundingBox())!
    expect(at.y, 'Name is under the agents').toBeGreaterThanOrEqual(agents.y + agents.height)
    expect(folder.y, 'Folder is under Name').toBeGreaterThanOrEqual(at.y + at.height)
    if (!size.touch) {
      // In a wide, low window and at 1440 the face does not scroll: Launch and Yolo are in view.
      await expect(dialog.getByRole('button', { name: 'Launch', exact: true })).toBeInViewport({ ratio: 1 })
      await expect(dialog.locator('[data-launch-yolo]')).toBeInViewport({ ratio: 1 })
      const body = dialog.locator('[data-slot="body"]')
      expect(await body.evaluate((el) => el.scrollHeight - el.clientHeight), "the closed dialog's body does not scroll").toBeLessThanOrEqual(0.5)
    }
    const typed = `named on the face ${size.width} ${randomBytes(3).toString('hex')}`
    await name.fill(typed)
    await expect(name).toHaveValue(typed)
    // The closed line never names it.
    await expect(dialog.locator('[data-more-line]')).toHaveCount(0)
    const answered = page.waitForResponse((r) => r.request().method() === 'POST' && new URL(r.url()).pathname === '/api/sessions')
    await dialog.getByRole('button', { name: 'Launch', exact: true }).click()
    const answer = await answered
    if (answer.status() === 201) made.push(((await answer.json()) as { id: string }).id)
    expect(answer.status(), 'the launch made a session').toBe(201)
    expect(answer.request().postDataJSON()).toMatchObject({ agentId: 'prompted', name: typed })
    const id = ((await answer.json()) as { id: string }).id
    expect((await own.api.session(id)).name).toBe(typed)
  })
}

test('an agent that runs as a chat with nothing to fold has no More options, and Run as keeps its place at the right end of a row', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started, width: 1440, height: 810 })
  const dialog = await openOnPrompted(page)
  // Picked, the agent that runs as a chat with no model and no arguments: no fold drawn, and its Run as.
  await pick(dialog, CHAT_ONLY)
  await expect(dialog.locator('[data-more-options]')).toHaveCount(0)
  await expect(dialog.locator('[data-launch-more]')).toHaveCount(0)
  const runAs = dialog.locator('[data-launch-run-as]')
  await expect(runAs).toBeVisible()
  await expect(runAs.getByRole('radiogroup', { name: 'Run as' })).toBeVisible()
  await atRest(dialog)
  const box = (await runAs.boundingBox())!
  const name = (await dialog.getByRole('textbox', { name: 'Name', exact: true }).boundingBox())!
  expect(Math.abs(box.x + box.width - (name.x + name.width)), 'Run as ends at the right edge of the form').toBeLessThanOrEqual(1)
  // Its side is still sent with the launch: Chat picked, the launch held, says its way.
  await runAs.locator('[data-run-as-side="protocol"]').click()
  await expect(runAs.locator('[data-run-as-side="protocol"]')).toHaveAttribute('aria-checked', 'true')
  const launches = await holdLaunches(page)
  await dialog.locator('[data-launch-submit]').click()
  await expect.poll(() => launches.held.length, { message: 'Launch sent the launch' }).toBe(1)
  expect(launches.held[0]!.request().postDataJSON()).toMatchObject({ agentId: 'chat-only', way: 'protocol' })
  await launches.refuse()
})

test('Tab from the agents reaches Name before Folder', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started })
  const dialog = await openOnPrompted(page)
  const picked = chip(dialog, PROMPTED)
  await picked.focus()
  await expect(picked).toBeFocused()
  await page.keyboard.press('Tab')
  await expect(dialog.getByRole('textbox', { name: 'Name', exact: true })).toBeFocused()
  await page.keyboard.press('Tab')
  await expect(dialog.locator('[data-dir-input] input[role="combobox"]')).toBeFocused()
})

test("a clone's Name is as before: on the face under the agents, required, its own words, and the cursor in it", async ({ browser }) => {
  const s = await own.api.ok<{ id: string; name: string }>('POST', '/api/sessions', { agentId: 'plain', name: `clone source ${randomBytes(3).toString('hex')}` })
  made.push(s.id)
  const page = await dayPage(browser, { server: own.started })
  const row = page.locator(`[data-session-list] [data-sidebar-row="s:${s.id}"]`).first()
  await expect(row).toBeVisible()
  await row.hover()
  await row.locator('[data-row-more]').click()
  await page.getByRole('menuitem', { name: /^Clone with options…/ }).click()
  const dialog = page.getByRole('dialog')
  await expect(dialog.locator(`[data-launch-clone="${s.id}"]`)).toBeVisible()
  await expect(chip(dialog, PLAIN)).toHaveAttribute('aria-checked', 'true')
  const name = dialog.locator('input[data-clone-name]')
  await expect(name).toHaveCount(1)
  await expect(name).toBeFocused()
  await expect(name).toHaveAttribute('placeholder', "no session's already")
  await expect(dialog.getByText('required', { exact: true })).toBeVisible()
  await expect(dialog.getByText('Give the clone a name no session has', { exact: true })).toBeVisible()
  await atRest(dialog)
  const agents = (await dialog.getByRole('radiogroup', { name: 'Agent' }).boundingBox())!
  const at = (await name.boundingBox())!
  const folder = (await dialog.locator('[data-launch-folder]').boundingBox())!
  expect(at.y, 'Name is under the agents').toBeGreaterThanOrEqual(agents.y + agents.height)
  expect(folder.y, 'Folder is under Name').toBeGreaterThanOrEqual(at.y + at.height)
  await name.fill(s.name)
  await expect(dialog.getByText(`A session is named ${s.name} already`, { exact: true })).toBeVisible()
  await expect(dialog.locator('[data-launch-clone-submit]')).toBeDisabled()
  // One Name field, never a second in the fold.
  await expect(dialog.getByRole('textbox', { name: 'Name', exact: true })).toHaveCount(1)
  await dialog.getByRole('button', { name: 'Cancel' }).click()
})

test("on a phone every control of the footer is a touch target", async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started, path: '/sessions', width: 390, height: 844, touch: true })
  const dialog = await openOnPrompted(page)
  const footer = dialog.locator('[data-slot="footer"]')
  for (const l of [footer.locator('[data-launch-yolo]'), footer.getByRole('button', { name: 'Cancel' }), footer.getByRole('button', { name: 'Launch', exact: true })]) await tapTarget(l)
})


test('each agent keeps its own model and arguments while the dialog is open, and the closed row names what the picked one holds', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started })
  const dialog = await openOnPrompted(page)
  const more = await openMore(dialog)
  const model = more.locator('[data-launch-model-input]')
  const args = more.locator('[data-launch-args]')
  await model.fill('opus')
  await args.fill('--add-dir ../shared')
  // Under the arguments: what it runs, and the model in words.
  const runs = more.locator('[data-launch-runs]')
  await expect(runs).toContainText('--add-dir ../shared')
  await expect(runs).toContainText('· model opus')
  await expect(runs.locator('[data-mono="command"]')).not.toContainText('model opus')
  // Where each argument begins and ends: one argument of two words is quoted, and a quote inside a word shows as the word it is.
  await args.fill('--append-system-prompt "be brief"')
  await expect(runs.locator('[data-mono="command"]')).toContainText("--append-system-prompt 'be brief'")
  await args.fill('--append-system-prompt="be brief"')
  await expect(runs.locator('[data-mono="command"]')).toContainText(`'--append-system-prompt="be' 'brief"'`)
  await args.fill('--add-dir ../shared')
  // Another agent: its own fields, empty; back, the first's again.
  await pick(dialog, PROMPTED_CODEX)
  await expect(model).toHaveValue('')
  await expect(args).toHaveValue('')
  await args.fill('--search')
  await pick(dialog, PROMPTED)
  await expect(model).toHaveValue('opus')
  await expect(args).toHaveValue('--add-dir ../shared')
  // Closed, the row names what the picked agent holds, whole.
  await dialog.locator('[data-more-options]').click()
  await expect(dialog.locator('[data-more-line]')).toHaveText('opus · --add-dir ../shared')
  await pick(dialog, PROMPTED_CODEX)
  await expect(dialog.locator('[data-more-line]')).toHaveText('--search')
})

test("an agent that takes no arguments shows none, and Name's placeholder says what the session will be called", async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started })
  const dialog = await openOnPrompted(page)
  // Name on the face, with More options closed (#1227).
  const name = dialog.getByRole('textbox', { name: 'Name', exact: true })
  await expect(name).toHaveAttribute('placeholder', 'Made from the task')
  await dialog.locator('[data-launch-message-input]').fill('fix the build')
  await expect(name).toHaveAttribute('placeholder', 'fix the build')
  const more = await openMore(dialog)
  // The arguments field's own words (R48's): its flags offered when the agent's help was read, else how to type them.
  await expect(more.locator('[data-launch-args]')).toHaveAttribute('placeholder', /^(Type -- to see its flags|Flags, as you would type them in a terminal)$/)
  await expect(more.locator('[data-launch-model-input]')).toHaveAttribute('placeholder', "The agent's choice")
  await pick(dialog, PLAIN)
  await expect(name).toHaveAttribute('placeholder', `${PLAIN} and a number`)
  // The built-in shell: no Model, no Extra arguments.
  const shell = dialog.getByRole('radiogroup', { name: 'Agent' }).getByRole('radio', { name: /Shell$/ })
  if (await shell.count()) {
    await shell.click()
    await expect(shell).toHaveAttribute('aria-checked', 'true')
    await expect(more.locator('[data-launch-args]')).toHaveCount(0)
    await expect(more.locator('[data-launch-model]')).toHaveCount(0)
  }
})

test('a model set twice, and Yolo typed by hand, are said before the press, and Launch stays enabled', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started })
  const dialog = await openOnPrompted(page)
  const more = await openMore(dialog)
  const field = more.locator('[data-launch-args-field]')
  await more.locator('[data-launch-model-input]').fill('opus')
  for (const typed of ['--model sonnet', '--model=sonnet', '-m sonnet']) {
    await more.locator('[data-launch-args]').fill(typed)
    await expect(field, typed).toContainText('The model is set here and in Model. Keep one of them.')
  }
  await expect(dialog.locator('[data-launch-submit]')).toBeEnabled()
  await more.locator('[data-launch-model-input]').fill('')
  await expect(field).not.toContainText('The model is set here')
  const recipe = (await own.api.call<{ agents: Array<{ id: string; yolo?: { args?: string[] } }> }>('GET', '/api/catalog')).body?.agents.find((a) => a.id === 'prompted')?.yolo?.args ?? []
  expect(recipe.length, "the prompted stub's yolo recipe").toBeGreaterThan(0)
  await more.locator('[data-launch-args]').fill(recipe.join(' '))
  await expect(field).toContainText('Use the Yolo switch for this.')
  await expect(dialog.locator('[data-launch-submit]')).toBeEnabled()
})

// More options open, Model filled and the Runs line shown: at 810 high the body may scroll, whichever way the pixels fall; what a person
// needs there holds either way. At 900 high the open dialog does not scroll, so that a form made taller later is caught.
for (const size of [DAILY, { width: 1440, height: 810 }, { width: 1440, height: 900 }]) {
  test(`at ${size.width} x ${size.height} with More options open the footer stays put, the chips are in view at the top, and every field can be scrolled to`, async ({ browser }) => {
    const page = await dayPage(browser, { server: own.started, ...size })
    const dialog = await openOnPrompted(page)
    const more = await openMore(dialog)
    await more.locator('[data-launch-model-input]').fill('opus')
    const runs = more.locator('[data-launch-runs]')
    await expect(runs).toBeVisible()
    await atRest(dialog)
    const body = dialog.locator('[data-slot="body"]')
    /** Scrolls the body to `top` at once (never smoothly) and waits for it to be there. */
    const scrollTo = async (top: 'start' | 'end') => {
      const want = await body.evaluate((el, at) => {
        el.scrollTo({ top: at === 'start' ? 0 : el.scrollHeight, behavior: 'instant' })
        return at === 'start' ? 0 : el.scrollHeight - el.clientHeight
      }, top)
      await expect.poll(() => body.evaluate((el) => el.scrollTop)).toBeCloseTo(want, 0)
    }
    const footer = [dialog.getByRole('button', { name: 'Launch', exact: true }), dialog.getByRole('button', { name: 'Cancel' }), dialog.locator('[data-yolo-switch]')]
    await scrollTo('start')
    await expect(dialog.getByRole('radiogroup', { name: 'Agent' })).toBeInViewport({ ratio: 1 })
    const before = []
    for (const l of footer) {
      await expect(l).toBeInViewport({ ratio: 1 })
      before.push((await l.boundingBox())!)
    }
    // The fold's last line, scrolled to; the footer has not moved.
    await scrollTo('end')
    await expect(runs).toBeInViewport({ ratio: 1 })
    for (const [i, l] of footer.entries()) {
      await expect(l).toBeInViewport({ ratio: 1 })
      const b = (await l.boundingBox())!
      expect(Math.abs(b.y - before[i]!.y), 'the footer does not scroll').toBeLessThanOrEqual(0.5)
    }
    // And back to the face's first field.
    await scrollTo('start')
    await expect(dialog.getByRole('textbox', { name: 'Name', exact: true })).toBeInViewport({ ratio: 1 })
    if (size.height >= 900) expect(await body.evaluate((el) => el.scrollHeight - el.clientHeight), "the open dialog's body does not scroll at 900 high").toBeLessThanOrEqual(0.5)
  })
}

/** An account of Claude Code's adapter on the spec's server, its folder holding the stub's usage state `line`. */
async function account(label: string, line: string): Promise<string> {
  const dir = mkdtempSync(join(own.home, 'e2e-account-'))
  writeFileSync(join(dir, 'stub-usage'), `${line}\n`)
  const { rev } = await own.api.ok<{ rev: number }>('GET', '/api/accounts')
  return (await own.api.ok<{ account: { id: string } }>('POST', '/api/accounts', { adapter: 'claude', label, folder: dir, expectedRev: rev })).account.id
}

/** Picks an account in the dialog's Account menu, then waits for its menu to be gone. */
async function pickAccount(page: Page, dialog: Locator, name: string) {
  await dialog.locator('[data-account-select]').click()
  await page.getByRole('option', { name, exact: true }).click()
  await expect(page.getByRole('listbox')).toHaveCount(0)
  await expect(dialog.locator('[data-account-select]')).toContainText(name)
}

test('the usage sits beside the account as its figures, opens the full panel in place, and a login near its limit says so in one line', async ({ browser }) => {
  await account('Plenty', 'ok')
  await account('Busy', 'warning')
  const page = await dayPage(browser, { server: own.started })
  const dialog = await openOnPrompted(page)
  const usage = dialog.locator('[data-launch-usage]')
  const note = dialog.locator('[data-launch-note]')
  const panel = dialog.locator('[data-launch-usage-panel]')

  await pickAccount(page, dialog, 'Plenty')
  await expect(usage).toHaveText('5-hour 33% · Weekly, all models 40%', { timeout: 30_000 })
  await expect(note).toHaveCount(0)
  // Pressed, the full panel shows in place under the row, every window with its reset.
  await expect(usage).toHaveAttribute('aria-expanded', 'false')
  await expect(panel).toBeHidden()
  await usage.click()
  await expect(usage).toHaveAttribute('aria-expanded', 'true')
  await expect(panel).toBeVisible()
  await expect(panel.locator('[data-capacity-window]')).toHaveCount(2)
  await expect(panel.locator('[data-capacity-window="weekly_all"]')).toContainText('Weekly, all models: 40% used, resets')
  await usage.click()
  await expect(panel).toBeHidden()

  // Near a limit: the figure in the warning colour, one line under the row, announced, and Launch still enabled.
  await pickAccount(page, dialog, 'Busy')
  await expect(usage).toContainText('Weekly, all models 92%', { timeout: 30_000 })
  await expect(note).toHaveText(/^Busy is near a limit: Weekly, all models 92% used, resets \w{3} \d{1,2} \w{3} \d\d:\d\d\. The agent may stop before then\.$/)
  await expect(note).toHaveAttribute('role', 'status')
  await expect(note).toHaveAttribute('data-launch-note-tone', 'warning')
  const hot = usage.locator('span.text-warning')
  await expect(hot).toHaveText('Weekly, all models 92%')
  await expect(dialog.locator('[data-launch-submit]')).toBeEnabled()

  // An agent no reader knows shows no usage.
  await pick(dialog, PLAIN)
  await expect(usage).toHaveCount(0)
  await expect(note).toHaveCount(0)
})

test('after a launch the dialog remembers the agent, the folder, its model and the fold, across a reload, and never the rest', async ({ browser }) => {
  const page = await dayPage(browser, { server: own.started })
  const work = join(own.root, 'remembered')
  mkdirSync(work, { recursive: true })
  let dialog = await openLaunch(page)
  await pick(dialog, PROMPTED)
  await dialog.getByLabel('Folder', { exact: true }).fill(work)
  await dialog.getByRole('textbox', { name: 'Name', exact: true }).fill('remembered launch')
  const more = await openMore(dialog)
  await more.locator('[data-launch-model-input]').fill('claude-e2e-model')
  // Effort stands beside Model.
  await more.locator('[data-launch-effort-select]').click()
  await page.getByRole('option', { name: 'high', exact: true }).click()
  await more.locator('[data-launch-args]').fill('--add-dir ../secret-key')
  await dialog.locator('[data-launch-message-input]').fill('say hello')
  const answered = page.waitForResponse((r) => r.request().method() === 'POST' && new URL(r.url()).pathname === '/api/sessions')
  await dialog.locator('[data-launch-submit]').click()
  const answer = await answered
  if (answer.status() === 201) made.push(((await answer.json()) as { id: string }).id)
  expect(answer.status(), 'the launch made a session').toBe(201)
  await expect(page).toHaveURL(/\/sessions\//)
  // Kept once the server took it: read after the page moved, through a poll.
  const kept = () => page.evaluate(() => localStorage.getItem('conductor.launch.last') ?? '')
  await expect.poll(kept).toContain('claude-e2e-model')
  const raw = await kept()
  for (const never of ['secret-key', 'say hello', 'remembered launch', 'yolo', 'account']) expect(raw, never).not.toContain(never)

  await page.reload()
  await expect(page.locator('#dashboard-sidebar-main')).toBeVisible()
  dialog = await openLaunch(page)
  await expect(chip(dialog, PROMPTED)).toHaveAttribute('aria-checked', 'true')
  await expect(dialog.getByLabel('Folder', { exact: true })).toHaveValue(work)
  // The fold was left open: it opens so; its model is back, and the names typed are offered.
  await expect(dialog.locator('[data-more-options]')).toHaveAttribute('aria-expanded', 'true')
  await expect(dialog.locator('[data-launch-model-input]')).toHaveValue('claude-e2e-model')
  await expect(dialog.locator('[data-launch-model-names] option')).toHaveAttribute('value', 'claude-e2e-model')
  await expect(dialog.locator('[data-launch-effort-select]')).toHaveText('high')
  await expect(dialog.locator('[data-launch-args]')).toHaveValue('')
  await dialog.locator('[data-more-options]').click()
  await expect(dialog.locator('[data-more-line]')).toHaveText('claude-e2e-model · high effort')
  await dialog.getByRole('button', { name: 'Cancel' }).click()
  await expect(dialog).toHaveCount(0)

  // A remembered folder the server refuses is said under Folder, never changed quietly: here one gone since its launch, its session
  // ended first.
  for (const id of made.splice(0)) {
    await own.api.stopSession(id)
    await expect.poll(async () => (await own.api.call<{ session?: { status?: string } }>('GET', `/api/sessions/${id}`)).body?.session?.status ?? 'gone', { timeout: 15_000 }).toMatch(/exited|stopped|gone/)
  }
  rmSync(work, { recursive: true, force: true })
  await page.reload()
  await expect(page.locator('#dashboard-sidebar-main')).toBeVisible()
  dialog = await openLaunch(page)
  const folder = dialog.getByLabel('Folder', { exact: true })
  await expect(folder).toHaveValue(work)
  await dialog.locator('[data-launch-submit]').click()
  await expect(dialog.locator('[data-launch-folder-line]')).toHaveText('There is no folder at this path.')
  await expect(folder).toHaveValue(work)
})

test('after a restart of the server the dialog still starts from the last launch, which the server kept', async ({ browser }) => {
  // The last test's launch, as the server recorded it.
  const rec = await own.api.ok<{ agent?: string; folder?: string; models: Record<string, { model: string; names: string[] }> }>('GET', '/api/launch/last')
  expect(rec).toMatchObject({ agent: 'prompted', folder: join(own.root, 'remembered'), models: { prompted: { model: 'claude-e2e-model', names: ['claude-e2e-model'], effort: 'high' } } })
  // Its session ended first, then the server restarted on the same data directory: a fresh port, so the page keeps nothing of before.
  for (const id of made.splice(0)) {
    await own.api.stopSession(id)
    await expect.poll(async () => (await own.api.call<{ session?: { status?: string } }>('GET', `/api/sessions/${id}`)).body?.session?.status ?? 'gone', { timeout: 15_000 }).toMatch(/exited|stopped|gone/)
  }
  await own.restart()
  const page = await dayPage(browser, { server: own.started })
  // The page waits for the server's record as long as this test may run: only a hang bounds the read (the product's 3 s is not the test's).
  await page.addInitScript((ms) => ((window as Window & { conductorLastLaunchMs?: number }).conductorLastLaunchMs = ms), test.info().timeout)
  await page.reload()
  await expect(page.locator('#dashboard-sidebar-main')).toBeVisible()
  expect(await page.evaluate(() => localStorage.getItem('conductor.launch.last'))).toBeNull()
  const dialog = await openLaunch(page)
  await expect(chip(dialog, PROMPTED)).toHaveAttribute('aria-checked', 'true')
  await expect(dialog.getByLabel('Folder', { exact: true })).toHaveValue(join(own.root, 'remembered'))
  const more = await openMore(dialog)
  await expect(more.locator('[data-launch-model-input]')).toHaveValue('claude-e2e-model')
  await expect(more.locator('[data-launch-model-names] option')).toHaveAttribute('value', 'claude-e2e-model')
})

test('arguments typed for one agent never come back for another: an opening for another agent that gives none has none', async ({ browser }) => {
  const s = await own.api.ok<{ id: string }>('POST', '/api/sessions', { agentId: 'plain', name: 'args stay with their agent' })
  made.push(s.id)
  const page = await dayPage(browser, { server: own.started, path: `/sessions/${s.id}` })
  let dialog = await openOnPrompted(page)
  let more = await openMore(dialog)
  await more.locator('[data-launch-args]').fill('--add-dir ../mine')
  await dialog.getByRole('button', { name: 'Cancel' }).click()
  await expect(dialog).toHaveCount(0)
  // Launch <the other agent> here, from the palette: an opening that names another agent and gives no arguments.
  await page.keyboard.press('Alt+/')
  const palette = page.locator('[data-palette]')
  await expect(palette).toBeVisible()
  await palette.locator('input[data-palette-input]').fill(`Launch ${PROMPTED_CODEX} here`)
  const here = palette.locator('[data-palette-row="action:launch-here:prompted-codex"]')
  await expect(here).toBeVisible()
  await here.click()
  dialog = page.getByRole('dialog')
  await expect(chip(dialog, PROMPTED_CODEX)).toHaveAttribute('aria-checked', 'true')
  more = await openMore(dialog)
  await expect(more.locator('[data-launch-args]')).toHaveValue('')
  await dialog.getByRole('button', { name: 'Cancel' }).click()
})
