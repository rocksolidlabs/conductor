import { effectScope, nextTick, ref } from 'vue'
import { describe, expect, it } from 'vitest'
import { createRowMenu, useRowMenu, type RowMenuList } from './useRowMenu'

/** Mounts one row in its own effect scope, as a SidebarSessionRow mounts in a section of the list. */
function mountRow(list: RowMenuList, id: () => string) {
  const scope = effectScope()
  const menu = scope.run(() => list.use(id))!
  return {
    menu,
    unmount() {
      scope.stop()
    },
  }
}

describe('useRowMenu', () => {
  it('keeps one open row at a time in a list, and a closed row cannot clear another that took its place', () => {
    const list = createRowMenu()
    const a = mountRow(list, () => 's:a')
    const b = mountRow(list, () => 's:b')

    expect(a.menu.value).toBe(false)
    expect(b.menu.value).toBe(false)

    a.menu.value = true
    expect(list.open.value).toBe('s:a')
    expect(a.menu.value).toBe(true)
    expect(b.menu.value).toBe(false)

    b.menu.value = true
    expect(list.open.value).toBe('s:b')
    expect(a.menu.value).toBe(false)
    expect(b.menu.value).toBe(true)

    // A late close from the old dropdown does not close the newly opened one.
    a.menu.value = false
    expect(list.open.value).toBe('s:b')
    expect(b.menu.value).toBe(true)

    b.menu.value = false
    expect(list.open.value).toBeNull()
    expect(b.menu.value).toBe(false)

    a.unmount()
    b.unmount()
  })

  it('keeps the menu open when its row moves between drawn sections in either mount/unmount order', async () => {
    const list = createRowMenu()

    // Working -> Finished: Finished is earlier in the list, so the new row mounts before the old row unmounts.
    const working = mountRow(list, () => 's:a')
    working.menu.value = true
    const finished = mountRow(list, () => 's:a')
    expect(finished.menu.value).toBe(true)
    working.unmount()
    // Any close emitted while the old row's child dropdown tears down is ignored.
    working.menu.value = false
    await nextTick()
    expect(list.open.value).toBe('s:a')
    expect(finished.menu.value).toBe(true)

    // Finished -> Working: Finished unmounts before Working mounts in the same flush.
    finished.unmount()
    finished.menu.value = false
    const workingAgain = mountRow(list, () => 's:a')
    expect(workingAgain.menu.value).toBe(true)
    await nextTick()
    expect(list.open.value).toBe('s:a')
    expect(workingAgain.menu.value).toBe(true)

    workingAgain.unmount()
  })

  it('clears the open state once the flush settles if the row left the drawn list, so redrawing it later does not reopen the menu', async () => {
    const list = createRowMenu()
    const working = mountRow(list, () => 's:a')
    working.menu.value = true
    expect(list.open.value).toBe('s:a')

    // The session ends into folded Exited (or folds behind "and N more"): the row unmounts and nothing redraws it in this flush.
    working.unmount()
    await nextTick()
    expect(list.open.value).toBeNull()

    // Later the person unfolds Exited (or presses "and N more"): the row mounts closed, and still opens on demand.
    const exited = mountRow(list, () => 's:a')
    expect(exited.menu.value).toBe(false)
    await nextTick()
    expect(exited.menu.value).toBe(false)

    exited.menu.value = true
    await nextTick()
    expect(exited.menu.value).toBe(true)
    exited.menu.value = false
    expect(exited.menu.value).toBe(false)

    exited.unmount()
  })

  it('tracks an id change on a mounted row and clears an unmounted id on settle unless another row drew it', async () => {
    const list = createRowMenu()
    const id = ref('s:a')
    const row = mountRow(list, () => id.value)
    row.menu.value = true

    id.value = 's:b'
    expect(row.menu.value).toBe(false)
    await nextTick()
    expect(list.open.value).toBeNull()

    // Returning to s:a later does not reopen the menu.
    id.value = 's:a'
    expect(row.menu.value).toBe(false)

    // If another row draws the open id in the same flush, the menu stays open on that row.
    row.menu.value = true
    id.value = 's:b'
    const takenOver = mountRow(list, () => 's:a')
    expect(takenOver.menu.value).toBe(true)
    await nextTick()
    expect(list.open.value).toBe('s:a')
    expect(takenOver.menu.value).toBe(true)

    // Setting open directly to an undrawn row id also settles back to null.
    list.open.value = 's:ghost'
    await nextTick()
    expect(list.open.value).toBeNull()

    row.unmount()
    takenOver.unmount()
  })

  it('keeps independent state for a row drawn alone outside any list', async () => {
    const scopeA = effectScope()
    const scopeB = effectScope()
    const menuA = scopeA.run(() => useRowMenu(() => 's:a'))!
    const menuB = scopeB.run(() => useRowMenu(() => 's:a'))!

    expect(menuA.value).toBe(false)
    expect(menuB.value).toBe(false)

    menuA.value = true
    await nextTick()
    expect(menuA.value).toBe(true)
    expect(menuB.value).toBe(false)

    menuA.value = false
    expect(menuA.value).toBe(false)

    scopeA.stop()
    scopeB.stop()
  })
})
