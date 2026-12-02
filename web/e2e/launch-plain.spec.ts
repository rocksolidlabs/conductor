import { expect, openMore, test } from './fixtures'

// A workbench opened over plain http from another machine. Chromium is told
// that `conductor.test` is this computer (a host resolver rule), so the page
// at http://conductor.test:<port> is the e2e server seen under a name that is
// not localhost or a loopback address, as a LAN address is. The `conductor
// host` command the launch dialog offers for "On this computer" then carries
// --insecure, which the host needs for such a server (it refuses one without
// it), and the dialog says why (#213). At this computer's own address the
// question is not asked at all: launch.spec.ts.
test.use({ launchOptions: { args: ['--no-sandbox', '--host-resolver-rules=MAP conductor.test 127.0.0.1'] } })

test('on a plain workbench from another machine the host command carries --insecure and the dialog says why', async ({ page, state }) => {
  const origin = `http://conductor.test:${state.port}`
  await page.goto(`${origin}/`)
  await page.getByRole('button', { name: 'Launch agent' }).first().click()
  const dialog = page.getByRole('dialog')
  // Where it runs is the first item of More options.
  await openMore(dialog)
  await expect(dialog.locator('[data-runs-on]')).toBeVisible()
  await dialog.getByRole('button', { name: 'On this computer' }).click()
  // Name as it always was on this computer: on the face under the agents, never in the fold, required to spot the session (#1227).
  const name = dialog.getByRole('textbox', { name: 'Name', exact: true })
  await expect(name).toHaveCount(1)
  await expect(dialog.locator('[data-more]').getByRole('textbox', { name: 'Name', exact: true })).toHaveCount(0)
  await expect(name).toHaveAttribute('placeholder', 'optional')
  await expect(name).not.toHaveAttribute('data-clone-name')
  await expect(dialog.getByText('required to spot it when it connects', { exact: true })).toBeVisible()
  await expect(dialog.getByText('Give the session a name first', { exact: true })).toBeVisible()
  const agents = (await dialog.getByRole('radiogroup', { name: 'Agent' }).boundingBox())!
  const more = (await dialog.locator('[data-more-options]').boundingBox())!
  const at = (await name.boundingBox())!
  expect(at.y, 'Name is under the agents').toBeGreaterThanOrEqual(agents.y + agents.height)
  expect(at.y + at.height, 'Name is above More options').toBeLessThanOrEqual(more.y)
  await dialog.getByLabel('Name', { exact: true }).fill('plain-host')
  await expect(dialog.getByText('Give the session a name first', { exact: true })).toHaveCount(0)
  const command = dialog.locator('[data-code-block] li').first()
  await expect(command).toContainText(`conductor host --server ${origin} --token `)
  await expect(command).toContainText(' --insecure --name plain-host ')
  const notice = dialog.locator('[data-insecure-notice]')
  await expect(notice).toBeVisible()
  await expect(notice).toContainText('--insecure')
  await expect(notice).toContainText('in the clear')
})
