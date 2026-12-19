import { execSync } from 'node:child_process'
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { firstDraw } from './decisions-helpers'
import { inside, MEASURE_WAIT_MS, uncut } from './layout'
import { budget, expect, showView, test, type Session } from './fixtures'

// The Changes section (design 4d): git status of the working directory with
// each file's lines, refreshed as the agent works; a change opens as a diff
// in the Monaco diff editor, side by side or inline, with Open file beside
// it; the Explorer marks changed files; a directory with no repository says
// so.
function git(dir: string, args: string) {
  execSync(`git -c user.name=e2e -c user.email=e2e@conductor.invalid -c commit.gpgsign=false ${args}`, { cwd: dir, stdio: 'ignore' })
}

test('Changes lists the status with lines, opens a diff, marks the Explorer; no repository says so', async ({ page, api, state }) => {
  // Folders of this start's own: a repeat meets no repository an earlier one committed.
  const cwd = mkdtempSync(join(state.root, 'files-changes-'))
  mkdirSync(join(cwd, 'internal', 'api'), { recursive: true })
  writeFileSync(join(cwd, 'README.md'), '# changes\n\none\ntwo\n')
  writeFileSync(join(cwd, 'internal', 'api', 'users.go'), 'package api\n')
  writeFileSync(join(cwd, 'old.txt'), 'gone\n')
  git(cwd, 'init -q')
  git(cwd, 'add -A')
  git(cwd, 'commit -q -m init')
  writeFileSync(join(cwd, 'README.md'), '# changes\n\none\nthree\nfour\n')
  writeFileSync(join(cwd, 'internal', 'api', 'users_test.go'), 'package api\n\nimport "testing"\n\nfunc TestA(t *testing.T) {}\n')
  rmSync(join(cwd, 'old.txt'))
  const s = await api.ok<Session>('POST', '/api/sessions', { agentId: 'claude', name: 'changes', cwd })
  try {
    await page.goto(`/sessions/${s.id}`)
    await showView(page, 'explorer')
    const pane = page.locator('[data-files-mode]')
    await expect(pane.locator('[data-files-tree] [data-file-node]').first()).toBeVisible({ timeout: 30_000 })
    // The Explorer marks the modified file once the status is read; the section's count says three.
    await expect(pane.locator(`[data-file-node="${cwd}/README.md"] [data-file-mark]`)).toHaveText('M', { timeout: 15_000 })
    await expect(page.locator('[data-inspector] [data-rail-count="changes"]')).toHaveText('3')
    await page.locator('[data-inspector] [data-rail-item="changes"]').click()
    const rows = pane.locator('[data-files-changes] [data-change]')
    await expect(rows).toHaveCount(3)
    const readme = pane.locator(`[data-change="${cwd}/README.md"]`)
    await expect(readme).toHaveAttribute('data-change-status', 'M')
    await expect(readme).toContainText('+2')
    await expect(readme).toContainText('−1')
    await expect(pane.locator(`[data-change="${cwd}/internal/api/users_test.go"]`)).toHaveAttribute('data-change-status', '?')
    await expect(pane.locator(`[data-change="${cwd}/old.txt"]`)).toHaveAttribute('data-change-status', 'D')
    await expect(pane.locator('[data-files-changes-foot]')).toContainText('Refreshed as the agent works')
    await expect(pane.locator('[data-files-changes-foot]')).toContainText('+7')
    // The modified file opens as a diff: both sides in Monaco's diff editor, inline on request, the file itself one click away.
    await readme.click()
    const area = page.locator('[data-editor-area]')
    await expect(area.locator('[data-editor-state]')).toHaveAttribute('data-editor-state', 'diff', { timeout: 30_000 })
    await expect(area.locator('[data-editor-against]')).toHaveText('working directory vs HEAD')
    await expect(area.locator('[data-diff-editor] .monaco-diff-editor')).toBeVisible({ timeout: 30_000 })
    await expect(area.locator('[data-diff-editor]')).toContainText('three', { timeout: 30_000 })
    await area.locator('[data-editor-inline]').click()
    await expect(area.locator('[data-diff-editor] .monaco-diff-editor')).toBeVisible()
    await area.locator('[data-editor-open-file]').click()
    await expect(area.locator('[data-editor-tab]')).toHaveCount(2)
    await expect(area.locator('[data-editor-state]')).toHaveAttribute('data-editor-state', 'text', { timeout: 30_000 })
    // The agent works on: a new change shows within the refresh.
    writeFileSync(join(cwd, 'internal', 'api', 'users.go'), 'package api\n\nfunc B() {}\n')
    await expect(rows).toHaveCount(4, { timeout: 15_000 })
  } finally {
    await api.stopSession(s.id)
  }
  // No repository.
  const plain = mkdtempSync(join(state.root, 'files-plain-'))
  writeFileSync(join(plain, 'notes.txt'), 'hi\n')
  const p = await api.ok<Session>('POST', '/api/sessions', { agentId: 'claude', name: 'plain', cwd: plain })
  try {
    await page.goto(`/sessions/${p.id}`)
    // The panel was left open on Explorer, and is kept so across the load (P11): Explorer shown, not clicked closed.
    await showView(page, 'explorer')
    const pane = page.locator('[data-files-mode]')
    await expect(pane.locator('[data-files-tree] [data-file-node]').first()).toBeVisible({ timeout: 30_000 })
    await page.locator('[data-inspector] [data-rail-item="changes"]').click()
    await expect(pane.locator('[data-files-not-repo]')).toContainText('Not a git repository', { timeout: 15_000 })
  } finally {
    await api.stopSession(p.id)
  }
})

// The rail's Changes count is the real number past 99 (#1297), and `500+`
// where the server cut its list at 500; whole in view, over no other item.
test('the Changes count says the number past 99, and 500+ for a cut list', async ({ page, api, state }) => {
  const cwd = join(state.root, `files-count-${Date.now()}`)
  mkdirSync(cwd, { recursive: true })
  git(cwd, 'init -q')
  const write = (from: number, to: number) => {
    for (let i = from; i < to; i++) writeFileSync(join(cwd, `f${i}.txt`), 'x\n')
  }
  write(0, 250)
  const s = await api.ok<Session>('POST', '/api/sessions', { agentId: 'claude', name: 'changes count', cwd })
  try {
    await page.goto(`/sessions/${s.id}`)
    const inspector = page.locator('[data-inspector]')
    const rail = inspector.locator('[data-inspector-rail]')
    const count = rail.locator('[data-rail-count="changes"]')
    // A status asked before the terminal's welcome is refused, and a closed panel asks again only 30 s later: wait for the welcome, then
    // show Changes, which reads at once and every 5 s from then.
    await firstDraw(page.locator('[data-welcomed]'))
    // The four waits below: two counts at 30 s, the label and the heading at the config's 15 s.
    budget(90_000)
    await rail.locator('[data-rail-item="changes"]').click()
    await expect(count).toHaveText('250', { timeout: 30_000 })
    write(250, 501)
    await expect(count).toHaveText('500+', { timeout: 30_000 })
    await expect(rail.locator('[data-rail-item="changes"]')).toHaveAttribute('aria-label', 'Changes · 500+ files')
    await expect(inspector.locator('[data-files-changes-head]')).toContainText('500+ files')
    // uncut waits once, inside twice (the rail, then the pill).
    budget(3 * MEASURE_WAIT_MS)
    await uncut(count)
    await inside(count, rail)
    const covered = await count.evaluate((pill) => {
      const box = pill.getBoundingClientRect()
      const rail = pill.closest('[data-inspector-rail]')!
      const own = pill.closest('[data-rail-item]')!
      return Array.from(rail.querySelectorAll('[data-rail-item]')).filter((other) => {
        const o = other.getBoundingClientRect()
        return other !== own && box.left < o.right && box.right > o.left && box.top < o.bottom && box.bottom > o.top
      }).length
    })
    expect(covered).toBe(0)
    await page.screenshot({ path: test.info().outputPath('changes-count.png') })
  } finally {
    await api.stopSession(s.id)
  }
})
