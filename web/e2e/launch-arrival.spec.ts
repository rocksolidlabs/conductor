import { spawn, type ChildProcess } from 'node:child_process'
import { randomUUID } from 'node:crypto'
import { closeSync, openSync } from 'node:fs'
import { join } from 'node:path'
import { endHosted, expect, hostedName, hostedSession, openLaunchDialog, openMore, test } from './fixtures'
import { serverBinary } from './server'

// The launch dialog's On this computer waits for the session the person starts in their own terminal: once a hosted session of the
// name given arrives, the dialog closes and the page is that session's (#1435). As launch-plain.spec.ts does, Chromium is told that
// `conductor.test` is this computer, so that the workbench is seen from another machine and the dialog asks where the agent runs.
test.use({ launchOptions: { args: ['--no-sandbox', '--host-resolver-rules=MAP conductor.test 127.0.0.1'] } })

let host: ChildProcess | null = null
/** The hosted session's name, this run's own: the teardown ends whatever is listed under it. */
let hostName = ''

// With the test that started them, so that a repetition leaves nothing running.
test.afterEach(async ({ api }) => {
  await endHosted(api, hostName, host)
  host = null
  hostName = ''
})

test("New work's box: On this computer, behind the last button of Where, is the dialog on that choice with what was written", async ({ page, state }) => {
  await page.goto(`http://conductor.test:${state.port}/`)
  await page.getByRole('button', { name: 'New work' }).first().click()
  const box = page.getByRole('dialog', { name: "What's next?" })
  await box.locator('textarea[data-new-work-words]').fill('kept words')
  await box.locator('input[data-new-work-name]').fill('kept name')
  await box.getByRole('button', { name: 'Another folder or machine' }).click()
  await box.getByRole('button', { name: 'On this computer' }).click()
  await expect(box).toHaveCount(0)
  const dialog = page.getByRole('dialog', { name: 'Launch agent' })
  await expect(dialog.getByRole('textbox', { name: 'Name', exact: true })).toHaveValue('kept name')
  await expect(dialog).toContainText('conductor host')
  // Opened again, the box starts work on this server, its words as they were.
  await page.keyboard.press('Escape')
  await page.getByRole('button', { name: 'New work' }).first().click()
  await expect(box.locator('textarea[data-new-work-words]')).toHaveValue('kept words')
})

test('On this computer: the session started there arrives, the dialog closes and the page is its own', async ({ page, api, state }) => {
  hostName = hostedName('arrival')
  await page.goto(`http://conductor.test:${state.port}/`)
  const dialog = await openLaunchDialog(page)
  await openMore(dialog)
  await dialog.getByRole('button', { name: 'On this computer' }).click()
  await dialog.getByRole('textbox', { name: 'Name', exact: true }).fill(hostName)
  await expect(dialog.getByText('Waiting for your machine…', { exact: true })).toBeVisible()

  // This run's own log: the session is found by the id on the line the host prints once registered.
  const logFile = join(state.root, `arrival-${randomUUID()}.log`)
  const log = openSync(logFile, 'a')
  host = spawn(serverBinary(), ['host', '--server', state.baseURL, '--token', state.hostToken, '--host-name', 'e2e-laptop', '--name', hostName, '--cwd', state.home, '--relay-only', '--no-local', '--', '/bin/cat'], {
    env: { PATH: process.env.PATH ?? '/usr/bin:/bin', LANG: 'C.UTF-8', HOME: state.home },
    stdio: ['ignore', log, log],
  })
  // The host has its own copy of it.
  closeSync(log)
  const { id } = await hostedSession(api, logFile, hostName)

  await expect(page).toHaveURL(new RegExp(`/sessions/${id}$`))
  await expect(dialog).toHaveCount(0)
})
