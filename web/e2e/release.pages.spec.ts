import type { Page } from '@playwright/test'
import { demo, expect, goodPage, picture, signIn, test } from './fixtures'

test.use({ serverName: 'release', demo: true })

type Json = Record<string, unknown>

/** Changes what the page gets of a task: nothing in the demo goes wrong on its own. */
async function change(page: Page, key: string, by: (task: Json) => Json) {
  const { items } = (await (await page.request.get(`/api/v1/tasks?q=${key}`)).json()) as { items: { id: string; key: string }[] }
  const { id } = items.find((t) => t.key === key)!
  await page.route((url) => url.pathname === `/api/v1/tasks/${id}` || url.pathname === `/api/v1/tasks/${key}`, async (route) => {
    if (route.request().method() !== 'GET') return route.continue()
    const res = await route.fetch()
    return route.fulfill({ response: res, json: by((await res.json()) as Json) })
  })
  return id
}

test('a reviewer releases a result, and only then the requester reads of it', async ({ page, browser, baseURL }, info) => {
  const other = await browser.newContext({ baseURL, reducedMotion: 'reduce', viewport: page.viewportSize() })
  const requester = await other.newPage()
  await signIn(requester, demo('tomas'))
  await requester.goto('/spaces/orbit/tasks/ORB-1')
  await expect(requester.getByText('Discussion and history')).toBeVisible()
  await expect(requester.getByText('capture.recent_labels')).toHaveCount(0)
  await expect(requester.getByText('Result from SpaceMan')).toHaveCount(0)
  await expect(requester.getByText('Files from SpaceMan')).toHaveCount(0)

  await signIn(page, demo('mara'))
  await page.goto('/spaces/orbit/tasks/ORB-1')
  const result = page.getByRole('region', { name: 'Result from SpaceMan' })
  await expect(result).toContainText('capture.recent_labels')
  await result.scrollIntoViewIfNeeded()
  await goodPage(page)
  await picture(page, `release-result-${info.project.name}`)
  // What the agents handed over is there for reviewers, with its caption.
  const handed = page.getByRole('list', { name: 'Files from SpaceMan' })
  await expect(handed.getByText('The capture sheet with the last labels offered')).toBeVisible()
  await handed.scrollIntoViewIfNeeded()
  await expect(handed.getByRole('img', { name: 'labels in the sheet.png' })).toHaveJSProperty('complete', true)
  await goodPage(page)
  await picture(page, `release-handed-${info.project.name}`)
  await page.getByRole('button', { name: 'Tell the requester' }).click()
  const dialog = page.getByRole('dialog', { name: 'Tell the requester of ORB-1' })
  await expect(dialog.getByText('The task was not asked for in a chat.')).toBeVisible()
  const text = dialog.getByLabel('What the requester reads')
  await expect(text).toHaveValue(/last five labels/)
  await text.fill('The capture sheet offers the **last five labels** now.')
  await goodPage(page)
  await picture(page, `release-dialog-${info.project.name}`)
  await dialog.getByRole('button', { name: 'Release', exact: true }).click()
  await expect(dialog).toBeHidden()
  await expect(page.getByText('It was not posted')).toBeVisible()
  await expect(page.getByRole('button', { name: 'Try again' })).toHaveCount(0) // not asked for in a chat
  await expect(page.getByRole('button', { name: 'Tell the requester more' })).toBeVisible()
  await page.getByText('What came of it').first().scrollIntoViewIfNeeded()
  await goodPage(page)
  await picture(page, `release-released-${info.project.name}`)

  await expect(requester.getByText('last five labels')).toBeVisible()
  await expect(requester.getByText('It was not posted')).toHaveCount(0)
  await expect(requester.getByText('capture.recent_labels')).toHaveCount(0)
  await goodPage(requester)
  await picture(requester, `release-requester-${info.project.name}`)
  await other.close()
})

test('the dialog says where it goes, and an unclear posting asks for a decision', async ({ page }, info) => {
  await signIn(page, demo('mara'))
  const release = { id: 'rel_1', text: 'Offline changes survive an update.', released_by: 'Mara Lind', created_at: '2026-01-01T00:00:00Z', state: 'unclear', reason: 'The server stopped while it was posting this.', can_post: true }
  const id = await change(page, 'ORB-2', (t) => ({ ...t, result: { text: 'Fixed.', secrets_removed: true, received_at: '2026-01-01T00:00:00Z' }, releases: [release] }))
  await page.route(`**/api/v1/tasks/${id}/releases`, (route) => route.fulfill({ json: { id: 'thread', where: 'The thread in #orbit-dev in Slack. Everybody there can read it.', reason: '' } }))
  let decided: unknown
  await page.route(`**/api/v1/tasks/${id}/releases/rel_1`, async (route) => {
    decided = route.request().postDataJSON()
    await route.fulfill({ status: 409, contentType: 'application/problem+json', body: JSON.stringify({ title: 'Conflict', status: 409, code: 'conflict', detail: 'there is nothing to decide about this release' }) })
  })
  await page.goto('/spaces/orbit/tasks/ORB-2')
  await expect(page.getByText('It may have been posted')).toBeVisible()
  await expect(page.getByText('Something that looked like a password or a token was removed.')).toBeVisible()
  await page.getByText('It may have been posted').scrollIntoViewIfNeeded()
  await goodPage(page)
  await picture(page, `release-unclear-${info.project.name}`)
  await expect(page.getByText('Posting it now goes here: The thread in #orbit-dev in Slack. Everybody there can read it.')).toBeVisible()
  await page.getByRole('button', { name: 'It is there', exact: true }).click()
  await expect.poll(() => decided).toEqual({ action: 'posted', place: 'thread' })
  await page.getByRole('button', { name: 'It is not there, post it' }).click()
  await expect.poll(() => decided).toEqual({ action: 'post_again', place: 'thread' })
  await page.getByRole('button', { name: 'Tell the requester more' }).click()
  await expect(page.getByRole('dialog').getByText('The thread in #orbit-dev in Slack. Everybody there can read it.')).toBeVisible()
  await goodPage(page)
  await picture(page, `release-place-${info.project.name}`)
})

test('a posting whose place cannot be loaded says why it cannot be tried again', async ({ page }) => {
  await signIn(page, demo('mara'))
  const release = { id: 'rel_1', text: 'Offline changes survive an update.', released_by: 'Mara Lind', created_at: '2026-01-01T00:00:00Z', state: 'failed', reason: 'Slack did not answer.', can_post: true }
  const id = await change(page, 'ORB-2', (t) => ({ ...t, releases: [release] }))
  await page.route(`**/api/v1/tasks/${id}/releases`, (route) => route.fulfill({ status: 400, contentType: 'application/problem+json', body: JSON.stringify({ status: 400, detail: 'No answer this time.' }) }))
  await page.goto('/spaces/orbit/tasks/ORB-2')
  await expect(page.getByText('Where it would be posted could not be loaded: No answer this time. Reload the page to try again.')).toBeVisible()
  await expect(page.getByRole('button', { name: 'Try again' })).toBeDisabled()
  await goodPage(page)
})

test('a file that SpaceMan does not take is named, and the task can go without it', async ({ page }, info) => {
  await signIn(page, demo('mara'))
  const id = await change(page, 'ORB-2', (t) => {
    const d = t.submitted as { files: Json[] }
    return { ...t, state: 'accepted', delivery: 'failed', submitted: { ...d, state: 'failed', last_error: 'SpaceMan did not take “sync.log”: too large', files: d.files.map((f, i) => ({ ...f, uploaded: !i })) } }
  })
  let decided: unknown
  await page.route(`**/api/v1/tasks/${id}/delivery`, async (route) => {
    decided = route.request().postDataJSON()
    await route.fulfill({ status: 409, contentType: 'application/problem+json', body: JSON.stringify({ title: 'Conflict', status: 409, code: 'conflict', detail: 'the delivery goes on by itself' }) })
  })
  await page.goto('/spaces/orbit/tasks/ORB-2')
  await expect(page.getByText('SpaceMan did not take it')).toBeVisible()
  await expect(page.getByText('1 of 2 uploaded')).toBeVisible()
  await page.getByRole('button', { name: 'Send without files' }).scrollIntoViewIfNeeded()
  await goodPage(page)
  await picture(page, `delivery-refused-${info.project.name}`)
  await page.getByRole('button', { name: 'Send without files' }).click()
  const sure = page.getByRole('alertdialog').or(page.getByRole('dialog'))
  await expect(sure).toContainText('after the update.png, sync.log')
  await sure.getByRole('button', { name: 'Send without files' }).click()
  await expect.poll(() => decided).toEqual({ action: 'without_files' })
})
