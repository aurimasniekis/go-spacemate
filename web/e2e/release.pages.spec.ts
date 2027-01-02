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
  // Nothing is ticked before somebody did it. Both are chosen with the keyboard.
  const files = dialog.getByRole('list', { name: 'Files to send with it' })
  for (const name of [/labels in the sheet\.png/, /how to try it\.txt/]) {
    const box = files.getByRole('checkbox', { name })
    await expect(box).not.toBeChecked()
    await box.focus()
    await page.keyboard.press('Space')
    await expect(box).toBeChecked()
  }
  await expect(files.getByText('Steps to try it on your phone')).toBeVisible()
  await expect(files.getByText('Not checked for passwords or tokens.').first()).toBeVisible()
  await expect(files.getByRole('img', { name: 'labels in the sheet.png' })).toHaveJSProperty('complete', true)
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
  // The files came with it: a picture, and one to download.
  await expect(requester.getByRole('img', { name: 'labels in the sheet.png' })).toHaveJSProperty('complete', true)
  const download = requester.waitForEvent('download')
  await requester.getByRole('link', { name: 'how to try it.txt' }).click()
  expect((await download).suggestedFilename()).toBe('how to try it.txt')
  await expect(requester.getByText('Files from SpaceMan')).toHaveCount(0)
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

/** The picture in the light theme as well: the application starts dark. */
async function lightToo(page: Page, name: string) {
  const mode = (to: string) => page.evaluate((t) => document.documentElement.setAttribute('data-theme', t), to)
  await mode('light')
  await goodPage(page)
  await picture(page, name)
  await mode('dark')
}

test('a refusal keeps what was written and chosen, and offers to go without the file', async ({ page }, info) => {
  await signIn(page, demo('mara'))
  const { items } = (await (await page.request.get('/api/v1/tasks?q=ORB-1')).json()) as { items: { id: string; key: string }[] }
  const { id } = items.find((t) => t.key === 'ORB-1')!
  const task = (await (await page.request.get(`/api/v1/tasks/${id}`)).json()) as { handed_files: { file: { id: string; name: string } }[] }
  const fileOf = (name: string) => task.handed_files.find((h) => h.file.name === name)!.file.id
  const [shot, steps] = [fileOf('labels in the sheet.png'), fileOf('how to try it.txt')]
  let reason = ''
  const sent: { text: string; files: { id: string }[] }[] = []
  await page.route(`**/api/v1/tasks/${id}/releases`, async (route) => {
    if (route.request().method() === 'GET')
      return route.fulfill({ json: { id: 'thread', where: 'The thread in #orbit-dev in Slack. Everybody there can read it.', reason: '', files: [{ id: shot, reason: '' }, { id: steps, reason }] } })
    const body = route.request().postDataJSON() as (typeof sent)[number]
    sent.push(body)
    const at = body.files.findIndex((f) => f.id === steps)
    if (sent.length > 1) return route.fulfill({ json: {} })
    return route.fulfill({
      status: 409,
      contentType: 'application/problem+json',
      body: JSON.stringify({ title: 'Conflict', status: 409, code: 'conflict', detail: 'nothing was released: SpaceMan does not hand over “how to try it.txt” any more. Release without it', errors: [{ field: `body.files[${at}]`, message: 'taken_back' }] }),
    })
  })
  await page.goto('/spaces/orbit/tasks/ORB-1')
  const open = page.getByRole('button', { name: /^Tell the requester( more)?$/ })
  await open.click()
  const dialog = page.getByRole('dialog', { name: 'Tell the requester of ORB-1' })
  await expect(dialog.getByText('The thread in #orbit-dev in Slack.')).toBeVisible()
  await dialog.getByLabel('What the requester reads').fill('It works now.')
  const boxes = dialog.getByRole('checkbox', { checked: true })
  await dialog.getByRole('checkbox', { name: /labels in the sheet/ }).check()
  await dialog.getByRole('checkbox', { name: /how to try it/ }).check()
  await dialog.getByRole('button', { name: 'Release', exact: true }).click()
  await expect(dialog.getByText('SpaceMan does not hand over “how to try it.txt” any more.')).toBeVisible()
  await expect(dialog.getByLabel('What the requester reads')).toHaveValue('It works now.')
  await expect(boxes).toHaveCount(2)
  await goodPage(page)
  await picture(page, `release-refused-${info.project.name}`)
  await lightToo(page, `release-refused-light-${info.project.name}`)
  await dialog.getByRole('button', { name: 'Release without it' }).click()
  await expect(dialog).toBeHidden()
  expect(sent.map((s) => s.files.map((f) => f.id).sort())).toEqual([[shot, steps].sort(), [shot]])

  // What the place cannot take is said before, and cannot be ticked.
  reason = 'Slack takes no empty file.'
  await page.reload()
  await open.click()
  await expect(dialog.getByText('Cannot go there. Slack takes no empty file.')).toBeVisible()
  await expect(dialog.getByRole('checkbox', { name: /how to try it/ })).toBeDisabled()
  await expect(dialog.getByRole('checkbox', { name: /labels in the sheet/ })).toBeEnabled()
  await dialog.getByRole('checkbox', { name: /labels in the sheet/ }).check()
  await dialog.getByRole('list', { name: 'Files to send with it' }).scrollIntoViewIfNeeded()
  await goodPage(page)
  await picture(page, `release-files-${info.project.name}`)
  await lightToo(page, `release-files-light-${info.project.name}`)
})

test('what became of each file is said to reviewers', async ({ page }, info) => {
  await signIn(page, demo('mara'))
  const file = (name: string) => ({ id: `fil_${name}`, name, size: 1200, type: 'text/plain', kind: 'file', state: 'stored', checked: true, secrets_removed: 0, sha256: '0'.repeat(64), width: 0, height: 0 })
  const release = {
    id: 'rel_1', text: 'Offline changes survive an update.', released_by: 'Mara Lind', created_at: '2026-01-01T00:00:00Z', state: 'posted', reason: '', can_post: true,
    files: [
      { file: file('summary.txt'), state: 'posted', reason: '' },
      { file: file('trace.log'), state: 'unclear', reason: 'Slack did not answer.' },
      { file: file('draft.txt'), state: 'failed', reason: 'Slack did not take it.' },
      { file: file('old.txt'), state: 'withheld', reason: 'It was taken back in SpaceMan before it was sent.' },
    ],
  }
  const id = await change(page, 'ORB-2', (t) => ({ ...t, releases: [release] }))
  await page.route(`**/api/v1/tasks/${id}/releases`, (route) => route.fulfill({ json: { id: 'thread', where: 'The thread in #orbit-dev in Slack.', reason: '', files: [] } }))
  await page.goto('/spaces/orbit/tasks/ORB-2')
  await expect(page.getByText('It may have been posted', { exact: true })).toBeVisible()
  const list = page.getByRole('list', { name: 'Files of this release' })
  await expect(list).toContainText('“trace.log” may have been posted. Slack did not answer.')
  await expect(list).toContainText('“draft.txt” was not posted. Slack did not take it.')
  await expect(list).toContainText('“old.txt” was taken back before it was sent.')
  // A file that was withheld is not offered for download with the others.
  await expect(page.getByRole('link', { name: 'old.txt' })).toHaveCount(0)
  await expect(page.getByRole('button', { name: 'It is there', exact: true })).toBeVisible()
  await expect(page.getByRole('button', { name: 'It is not there, post it' })).toBeEnabled()
  await list.scrollIntoViewIfNeeded()
  await goodPage(page)
  await picture(page, `release-states-${info.project.name}`)
})

test('after a refusal, what is ticked goes, without the refused file', async ({ page }, info) => {
  await signIn(page, demo('mara'))
  const { items } = (await (await page.request.get('/api/v1/tasks?q=ORB-1')).json()) as { items: { id: string; key: string }[] }
  const { id } = items.find((t) => t.key === 'ORB-1')!
  const task = (await (await page.request.get(`/api/v1/tasks/${id}`)).json()) as { handed_files: { file: { id: string; name: string } }[] }
  const fileOf = (name: string) => task.handed_files.find((h) => h.file.name === name)!.file.id
  const steps = fileOf('how to try it.txt')
  const sent: { files: { id: string }[] }[] = []
  await page.route(`**/api/v1/tasks/${id}/releases`, async (route) => {
    if (route.request().method() === 'GET') return route.fulfill({ json: { id: 'thread', where: 'The thread in #orbit-dev in Slack.', reason: '', files: [] } })
    const body = route.request().postDataJSON() as (typeof sent)[number]
    sent.push(body)
    if (sent.length > 1) return route.fulfill({ json: {} })
    return route.fulfill({
      status: 409,
      contentType: 'application/problem+json',
      body: JSON.stringify({ title: 'Conflict', status: 409, code: 'conflict', detail: 'nothing was released: SpaceMan does not hand over “how to try it.txt” any more. Release without it', errors: [{ field: `body.files[${body.files.findIndex((f) => f.id === steps)}]`, message: 'taken_back' }] }),
    })
  })
  await page.goto('/spaces/orbit/tasks/ORB-1')
  await page.getByRole('button', { name: /^Tell the requester( more)?$/ }).click()
  const dialog = page.getByRole('dialog', { name: 'Tell the requester of ORB-1' })
  await expect(dialog.getByText('The thread in #orbit-dev in Slack.')).toBeVisible()
  await dialog.getByLabel('What the requester reads').fill('It works now.')
  const shot = dialog.getByRole('checkbox', { name: /labels in the sheet/ })
  await shot.check()
  await dialog.getByRole('checkbox', { name: /how to try it/ }).check()
  await dialog.getByRole('checkbox', { name: /one page summary/ }).scrollIntoViewIfNeeded()
  await dialog.getByRole('button', { name: 'Release', exact: true }).click()
  // The refusal is brought into sight, and has the focus.
  await expect(dialog.locator(':focus')).toContainText('It was not released')
  await expect(dialog.getByText('It was not released')).toBeInViewport()
  await goodPage(page)
  await picture(page, `release-refusal-focus-${info.project.name}`)
  await shot.uncheck()
  await dialog.getByRole('checkbox', { name: /one page summary/ }).check()
  await dialog.getByRole('button', { name: 'Release without it' }).click()
  await expect(dialog).toBeHidden()
  expect(sent[1]!.files.map((f) => f.id)).toEqual([fileOf('one page summary.pdf')])
})

test('a release for a task asked for in the web chat shows its files there', async ({ page, browser, baseURL }, info) => {
  const other = await browser.newContext({ baseURL, reducedMotion: 'reduce', viewport: page.viewportSize() })
  const requester = await other.newPage()
  await signIn(requester, demo('tomas'))
  await requester.goto('/conversations')
  await requester.getByText(/I want to print a list/).first().click()
  const talk = requester.getByRole('log', { name: 'Discussion' })
  await expect(talk.getByText('A task was proposed here')).toBeVisible()
  await expect(talk.getByRole('link', { name: 'how to print.txt' })).toHaveCount(0)

  await signIn(page, demo('mara'))
  await page.goto('/spaces/orbit/tasks/ORB-10')
  await page.getByRole('button', { name: 'Tell the requester' }).click()
  const dialog = page.getByRole('dialog', { name: 'Tell the requester of ORB-10' })
  await dialog.getByRole('checkbox', { name: /printed list/ }).check()
  await dialog.getByRole('checkbox', { name: /how to print/ }).check()
  await dialog.getByRole('button', { name: 'Release', exact: true }).click()
  await expect(dialog).toBeHidden()

  // The conversation is open all the while: it is not loaded again.
  const picked = talk.getByRole('img', { name: 'printed list.png' })
  await expect(picked).toHaveJSProperty('complete', true)
  await expect(talk.getByRole('link', { name: 'how to print.txt' })).toBeVisible()
  const download = requester.waitForEvent('download')
  await talk.getByRole('link', { name: 'how to print.txt' }).click()
  expect((await download).suggestedFilename()).toBe('how to print.txt')
  await talk.getByRole('link', { name: 'how to print.txt' }).scrollIntoViewIfNeeded()
  await goodPage(requester)
  await picture(requester, `release-webchat-${info.project.name}`)
  await lightToo(requester, `release-webchat-light-${info.project.name}`)
  await other.close()
})
