import type { Locator, Page } from '@playwright/test'
import { csrf, demo, expect, goodPage, picture, signIn, test } from './fixtures'

test.use({ serverName: 'task-files', demo: true })

const file = (name: string, content: string, mimeType = 'text/plain') => ({ name, mimeType, buffer: Buffer.from(content) })

/** Seen: inside what scrolls and the window, and not under anything. */
async function seen(what: Locator) {
  await expect(what).toBeInViewport({ ratio: 1 })
  await expect.poll(() => what.evaluate((e) => ((r) => e.contains(document.elementFromPoint(r.x + 2, r.y + r.height / 2)))(e.getClientRects()[0]!))).toBe(true)
}

type Task = { id: string; key: string; etag: string; title: string; type: string; priority: string; revision: number; files: { id: string; name: string }[] }

async function taskCalled(page: Page, title: string) {
  const list = (await (await page.request.get(`/api/v1/tasks?q=${encodeURIComponent(title)}`)).json()) as { items: Task[] }
  return (await (await page.request.get(`/api/v1/tasks/${list.items[0]!.id}`)).json()) as Task
}

/** Adds a file to a task as the person of the page, without its interface. */
async function addFile(page: Page, task: Task, name: string) {
  const headers = await csrf(page)
  const up = await page.request.post('/api/v1/files', { headers, multipart: { file: file(name, name) } })
  const { id } = (await up.json()) as { id: string }
  const { title, type, priority } = task
  const res = await page.request.put(`/api/v1/tasks/${task.id}`, { headers: { ...headers, 'If-Match': task.etag }, data: { title, type, priority, file_ids: [...task.files.map((f) => f.id), id] } })
  expect(res.status()).toBe(200)
}

test('files go with a proposal, and the approval names those that were not checked', async ({ page, browser, baseURL }, info) => {
  await signIn(page, demo('tomas'))
  const screen = await page.screenshot()
  await page.goto('/spaces/orbit')
  await page.getByRole('button', { name: 'New task' }).click()
  const form = page.getByRole('dialog', { name: 'New task' })
  const title = `Export with a cut off table, ${info.project.name}`
  await form.getByLabel('Title').fill(title)
  let broken = true
  await page.route('**/api/v1/files', (route) =>
    broken && route.request().postData()?.includes('notes.txt')
      ? route.fulfill({ status: 400, contentType: 'application/problem+json', body: JSON.stringify({ title: 'Bad Request', status: 400, code: 'invalid', detail: 'the upload broke off; try again' }) })
      : route.continue(),
  )
  const propose = form.getByRole('button', { name: 'Propose' })
  await form.locator('input[type=file]').setInputFiles([
    { name: 'the table.png', mimeType: 'image/png', buffer: screen },
    file('notes.txt', 'The last column is missing.'),
    file('invoice 2026.pdf', '%PDF-1.7 pretended', 'application/pdf'),
    file('export.zip', 'PK\x03\x04 pretended', 'application/zip'),
  ])
  const list = form.getByRole('list', { name: 'Files' })
  await expect(list.getByText('Done')).toHaveCount(3)
  // Why the button is off is seen wherever the form is scrolled to.
  const why = form.getByRole('status').filter({ hasText: '“notes.txt” was not uploaded. Try it again or remove it.' })
  await expect(propose).toBeDisabled()
  await seen(why)
  await form.getByLabel('Title').scrollIntoViewIfNeeded()
  await seen(why)
  await list.scrollIntoViewIfNeeded()
  await goodPage(page)
  await picture(page, `task-files-form-${info.project.name}`)
  broken = false
  await list.getByRole('button', { name: 'Try notes.txt again' }).click()
  await expect(list.getByText('Done')).toHaveCount(4)
  // Dropped anywhere on the form.
  await form.evaluate((d) => {
    const data = new DataTransfer()
    data.items.add(new File(['dropped'], 'dropped.log', { type: 'text/plain' }))
    d.dispatchEvent(new DragEvent('drop', { dataTransfer: data, bubbles: true, cancelable: true }))
  })
  await expect(list.getByText('Done')).toHaveCount(5)
  // Dropped beside the form: the browser does not open it in place of the page.
  const taken = await page.evaluate(() =>
    ['dragover', 'drop'].map((type) => {
      const data = new DataTransfer()
      data.items.add(new File(['beside'], 'beside.log', { type: 'text/plain' }))
      return !document.body.dispatchEvent(new DragEvent(type, { dataTransfer: data, bubbles: true, cancelable: true }))
    }),
  )
  expect(taken).toEqual([true, true])
  await expect(list.getByText('Done')).toHaveCount(5)
  // While it is saved, nothing can be typed or added that would be left out.
  let save = () => {}
  const held = new Promise<void>((resolve) => (save = resolve))
  await page.route('**/api/v1/spaces/*/tasks', async (route) => {
    await held
    await route.continue()
  })
  await propose.click()
  await expect(form.getByLabel('Title')).toBeDisabled()
  await expect(form.getByRole('button', { name: 'Remove dropped.log' })).toBeDisabled()
  await form.evaluate((d) => {
    const data = new DataTransfer()
    data.items.add(new File(['late'], 'too late.log', { type: 'text/plain' }))
    d.dispatchEvent(new DragEvent('drop', { dataTransfer: data, bubbles: true, cancelable: true }))
  })
  await expect(list.getByRole('listitem')).toHaveCount(5)
  save()
  await expect(form).toBeHidden()
  const task = await taskCalled(page, title)

  await page.goto(`/spaces/orbit/tasks/${task.key}`)
  const img = page.getByRole('img', { name: 'the table.png' })
  await expect.poll(() => img.evaluate((i: HTMLImageElement) => i.complete && i.naturalWidth > 0)).toBe(true)
  const zip = page.getByRole('listitem').filter({ has: page.getByRole('link', { name: 'export.zip' }) })
  await expect(zip).toContainText('not checked')
  const saved = page.waitForEvent('download')
  await zip.getByRole('link').click()
  expect((await saved).suggestedFilename()).toBe('export.zip')
  await img.scrollIntoViewIfNeeded()
  await goodPage(page)
  await picture(page, `task-files-task-${info.project.name}`)

  // One is taken out by hand.
  const edit = async () => {
    await page.getByRole('button', { name: 'More actions' }).click()
    await page.getByRole('menuitem', { name: 'Edit the proposal' }).click()
  }
  await edit()
  const editing = page.getByRole('dialog', { name: `Edit ${task.key}` })
  await editing.getByRole('button', { name: 'Remove dropped.log' }).click()
  await editing.getByRole('button', { name: 'Remove notes.txt' }).click()
  await expect(editing.getByText('goes when you save')).toHaveCount(2)
  await editing.getByRole('button', { name: 'Keep notes.txt' }).click()
  await goodPage(page)
  await picture(page, `task-files-edit-${info.project.name}`)
  await editing.getByRole('button', { name: 'Save' }).click()
  await expect(editing).toBeHidden()
  await expect(page.getByRole('link', { name: 'dropped.log' })).toHaveCount(0)
  await expect(page.getByRole('link', { name: 'notes.txt' })).toBeVisible()
  await expect(page.getByText('changed the proposal to revision 2: removed 1 file')).toBeVisible()

  const other = await browser.newContext({ baseURL, reducedMotion: 'reduce', viewport: page.viewportSize() })
  const review = await other.newPage()
  await signIn(review, demo('mara'))
  await review.goto(`/review?task=${task.key}`)
  await review.getByRole('button', { name: 'Approve and send' }).click()
  const dialog = review.getByRole('dialog', { name: `Approve ${task.key}?` })
  const approve = dialog.getByRole('button', { name: 'Approve and send' })
  // Without scrolling: which files nobody checked, and that they stay here.
  await expect(dialog.getByRole('list', { name: 'Not checked' }).getByRole('listitem')).toHaveText(['invoice 2026.pdf', 'export.zip'])
  await seen(dialog.getByRole('list', { name: 'Not checked' }).getByText('export.zip'))
  await seen(dialog.getByText('Pictures and PDF files can show passwords'))
  const stays = dialog.getByText('The files stay in SpaceMate. SpaceMan does not get them.')
  await seen(stays)
  // Above the names, so that a long list does not push it out of view.
  expect((await stays.boundingBox())!.y).toBeLessThan((await dialog.getByRole('list', { name: 'Not checked' }).boundingBox())!.y)
  await expect(approve).toBeEnabled()
  await goodPage(review)
  await picture(review, `task-files-approval-${info.project.name}`)
  await dialog.getByRole('button', { name: 'Show the table.png' }).click()
  await expect(review.getByRole('dialog', { name: 'the table.png' }).getByRole('img')).toBeVisible()
  await review.keyboard.press('Escape')
  await expect(dialog).toBeVisible()

  // A file that comes while the reviewer looks.
  await addFile(page, await taskCalled(page, title), 'late.txt')
  const changed = dialog.getByRole('status').filter({ hasText: 'The task changed. Close this and read the new version.' })
  await expect(changed).toBeVisible()
  await expect(approve).toBeDisabled()
  await dialog.getByLabel('Note').scrollIntoViewIfNeeded()
  await seen(changed)
  await picture(review, `task-files-changed-${info.project.name}`)
  await dialog.getByRole('button', { name: 'Cancel' }).click()
  await review.getByRole('button', { name: 'Approve and send' }).click()
  await expect(dialog.getByRole('link', { name: 'late.txt' })).toBeVisible()
  await approve.click()
  await expect(dialog).toBeHidden()
  await other.close()

  // Decided: nobody changes the files any more.
  await page.reload()
  await expect(page.getByRole('link', { name: 'late.txt' })).toBeVisible()
  await expect(page.getByRole('button', { name: 'More actions' })).toHaveCount(0)
})

test('a file whose content was removed keeps a task from being approved', async ({ page }) => {
  await signIn(page, demo('mara'))
  let state = 'stored'
  await page.route('**/api/v1/tasks/*/approval', async (route) => {
    // The clean-up came between opening and approving.
    if (route.request().method() === 'POST') {
      state = 'removed'
      return route.fulfill({ status: 409, contentType: 'application/problem+json', body: JSON.stringify({ title: 'Conflict', status: 409, code: 'conflict', detail: 'the content of “old plan.pdf” was removed' }) })
    }
    const res = await route.fetch()
    const gone = { id: 'fil_gone', name: 'old plan.pdf', media_type: 'application/pdf', kind: 'other', size: 3, sha256: '', width: 0, height: 0, state, reason: '', checked: false, secrets_removed: 0, created_at: '2026-01-01T00:00:00Z' }
    return route.fulfill({ response: res, json: { ...((await res.json()) as object), files: [gone] } })
  })
  await page.goto('/review')
  await page.getByRole('link', { name: /Share a list with somebody outside/ }).click()
  await page.getByRole('button', { name: 'Approve and send' }).click()
  const dialog = page.getByRole('dialog', { name: /^Approve/ })
  await dialog.getByRole('button', { name: 'Approve and send' }).click()
  await expect(dialog.getByText('Nothing was sent')).toBeVisible()
  await expect(dialog.getByRole('button', { name: 'Approve and send' })).toBeDisabled()
  await dialog.getByLabel('Note').scrollIntoViewIfNeeded()
  await seen(dialog.getByRole('status').filter({ hasText: 'The content of “old plan.pdf” was removed' }))
  await goodPage(page)
})
