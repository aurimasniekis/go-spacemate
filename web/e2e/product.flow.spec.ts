import type { Browser, Page } from '@playwright/test'
import { csrf, demo, expect, goodPage, picture, signIn, test, type Server } from './fixtures'

test.use({ serverName: 'product-flow', demo: true })
test.describe.configure({ mode: 'parallel' })

async function another(browser: Browser, server: Server, who: 'mara' | 'tomas' | 'admin'): Promise<Page> {
  const page = await (await browser.newContext({ baseURL: server.url })).newPage()
  await signIn(page, demo(who))
  return page
}

async function propose(page: Page, title: string) {
  await page.goto('/spaces/orbit')
  await page.getByRole('button', { name: 'New task' }).click()
  const dialog = page.getByRole('dialog', { name: 'New task' })
  await dialog.getByLabel('Title').fill(title)
  await dialog.getByLabel('Description').fill('It would save time every day.')
  await dialog.getByRole('button', { name: 'Propose' }).click()
  await expect(dialog).toBeHidden()
  // The new task opens beside the board.
  await expect(page.getByRole('dialog', { name: new RegExp(title) })).toBeVisible()
  return /task=(ORB-\d+)/.exec(page.url())![1]!
}

test('a proposal is questioned, answered, approved and reaches SpaceMan', async ({ page, browser, server }) => {
  await signIn(page, demo('tomas'))
  const key = await propose(page, 'Colours for labels')
  await expect(page.getByRole('button', { name: 'Approve and send' })).toHaveCount(0)

  const mara = await another(browser, server, 'mara')
  await mara.goto(`/review?task=${key}`)
  await mara.getByRole('button', { name: 'Ask', exact: true }).click()
  await mara.getByRole('dialog').getByLabel('What do you need to know?').fill('How many colours?')
  await goodPage(mara)
  await mara.getByRole('dialog').getByRole('button', { name: 'Ask', exact: true }).click()
  await expect(mara.getByRole('dialog')).toBeHidden()

  await page.goto(`/spaces/orbit/tasks/${key}`)
  await expect(page.getByText('The reviewer has a question')).toBeVisible()
  await page.getByLabel('Comment').fill('Eight are enough.')
  await page.getByRole('button', { name: 'Comment', exact: true }).click()
  await expect(page.getByText('The reviewer has a question')).toHaveCount(0)

  // The reviewer's page follows by itself.
  await expect(mara.getByText('Eight are enough.')).toBeVisible()
  await mara.keyboard.press('a')
  const approve = mara.getByRole('dialog', { name: `Approve ${key}?` })
  await expect(approve.getByLabel('What SpaceMan gets')).toContainText('Colours for labels')
  await goodPage(mara)
  await picture(mara, 'product-approve')
  await approve.getByRole('button', { name: 'Approve and send' }).click()
  await expect(approve).toBeHidden()

  await expect(page.getByText('In SpaceMan', { exact: true }).first()).toBeVisible({ timeout: 10_000 })
  await expect(page.getByText('Received')).toBeVisible()
})

test('dropping a card on Accepted asks first, and Cancel puts it back', async ({ page, browser, server }) => {
  const tomas = await another(browser, server, 'tomas')
  const key = await propose(tomas, 'Swipe to finish an item')
  await signIn(page, demo('mara'))
  await page.goto('/spaces/orbit?q=Swipe')
  const title = page.getByRole('link', { name: 'Swipe to finish an item' }).first()
  await expect(title).toBeVisible()
  const from = (await title.boundingBox())!
  const to = (await page.getByText('Accepted', { exact: true }).first().boundingBox())!
  await page.mouse.move(from.x + 10, from.y + 30)
  await page.mouse.down()
  await page.mouse.move(from.x + 60, from.y + 40, { steps: 5 })
  await page.mouse.move(to.x + 40, to.y + 80, { steps: 15 })
  await page.mouse.up()
  const dialog = page.getByRole('dialog', { name: `Approve ${key}?` })
  await expect(dialog).toBeVisible()
  await dialog.getByRole('button', { name: 'Cancel' }).click()
  const { state } = (await (await page.context().request.get(`/api/v1/tasks/${key}`)).json()) as { state: string }
  expect(state).toBe('proposed')
  await picture(page, 'product-put-back')
})

test('nobody approves what changed meanwhile, and a token approves nothing', async ({ page, browser, server, playwright }) => {
  const tomas = await another(browser, server, 'tomas')
  const key = await propose(tomas, 'Print a list')
  await signIn(page, demo('mara'))
  const seen = (await (await page.context().request.get(`/api/v1/tasks/${key}`)).json()) as { id: string; revision: number; version: number; etag: string }
  await page.goto(`/review?task=${key}`)
  await page.getByRole('button', { name: 'Approve and send' }).click()
  const dialog = page.getByRole('dialog')
  await expect(dialog.getByLabel('What SpaceMan gets')).toContainText('Print a list')
  const changed = await tomas.context().request.put(`/api/v1/tasks/${seen.id}`, {
    headers: { ...(await csrf(tomas)), 'If-Match': seen.etag }, data: { title: 'Print a list and burn it', description: '', type: 'feature', priority: 'normal', labels: [], acceptance_criteria: [] },
  })
  expect(changed.status()).toBe(200)
  await expect(dialog.getByText('The task changed while you looked at it')).toBeVisible()
  await expect(dialog.getByRole('button', { name: 'Approve and send' })).toBeDisabled()
  const body = { revision: seen.revision, version: seen.version, priority: 'normal' }
  const stale = await page.context().request.post(`/api/v1/tasks/${seen.id}/approval`, { headers: await csrf(page), data: body })
  expect([409, 412]).toContain(stale.status())

  const issued = await page.context().request.post('/api/v1/auth/tokens', { headers: await csrf(page), data: { name: 'script', permissions: [], expires_in: 3600 } })
  const { token } = (await issued.json()) as { token: string }
  const script = await playwright.request.newContext({ baseURL: server.url, extraHTTPHeaders: { Authorization: `Bearer ${token}` } })
  expect((await script.post(`/api/v1/tasks/${seen.id}/approval`, { data: body })).status()).toBe(403)
  await script.dispose()
})

/** Answers the dialog that opens over the page when the session has ended. */
async function signInAgain(page: Page, who: 'mara' | 'tomas') {
  const again = page.getByRole('dialog', { name: 'Your session has ended' })
  await again.getByLabel('Username').fill(who)
  await again.getByLabel('Password', { exact: true }).fill(demo(who).password)
  await again.getByRole('button', { name: 'Sign in', exact: true }).click()
  await expect(again).toBeHidden()
}

// The dialog over the page asks to sign in again. Once that is done, the
// decision must not still say that it failed.
for (const [button, field, send] of [
  ['Reject', 'Why?', 'Reject'],
  ['Approve and send', 'Note', 'Approve and send'],
] as const) {
  test(`"${button}" after the session ended says nothing failed once signed in again`, async ({ page, browser, server }) => {
    const tomas = await another(browser, server, 'tomas')
    const key = await propose(tomas, `Archive old lists, ${button}`)
    await signIn(page, demo('mara'))
    await page.goto(`/review?task=${key}`)
    await page.getByRole('button', { name: button, exact: true }).click()
    const dialog = page.getByRole('dialog', { name: new RegExp(key) })
    await dialog.getByLabel(field).fill('Not now.')
    const submit = dialog.getByRole('button', { name: send, exact: true })
    await expect(submit).toBeEnabled()
    // Ends the session with this request, not with one in the background: that
    // would lay the sign-in over the button before it is pressed.
    await page.route(/\/api\/v1\/tasks\/[^/]+\/(approval|reject)$/, async (route) => {
      if (route.request().method() === 'POST') await page.context().clearCookies()
      await route.continue()
    })
    await submit.click()

    await signInAgain(page, 'mara')
    await expect(dialog.getByLabel(field)).toHaveValue('Not now.')
    await expect(dialog.getByText(/That did not work|Nothing was sent/)).toHaveCount(0)

    // Sending it again works.
    await page.unrouteAll({ behavior: 'wait' })
    await submit.click()
    await expect(dialog).toBeHidden()
  })
}

test('a new task sent after the session ended keeps what was typed and shows no error', async ({ page }) => {
  await signIn(page, demo('tomas'))
  await page.goto('/spaces/orbit')
  await page.getByRole('button', { name: 'New task' }).click()
  const dialog = page.getByRole('dialog', { name: 'New task' })
  await dialog.getByLabel('Title').fill('Sort lists by hand')
  await dialog.getByLabel('Description').fill('The order matters to me.')
  // Ends the session with this request, not with one in the background.
  await page.route('**/api/v1/spaces/*/tasks', async (route) => {
    await page.context().clearCookies()
    await route.continue()
  }, { times: 1 })
  await dialog.getByRole('button', { name: 'Propose' }).click()

  await signInAgain(page, 'tomas')
  // The form is ready again, so whatever it has to say is on it.
  await expect(dialog.getByRole('button', { name: 'Propose' })).toBeEnabled()
  await expect(dialog.getByText(/sign in/i)).toHaveCount(0)
  await expect(dialog.getByLabel('Title')).toHaveValue('Sort lists by hand')
  await expect(dialog.getByLabel('Description')).toHaveValue('The order matters to me.')
  await expect(page.getByText('Your last action may not have been carried out')).toBeVisible()
  await picture(page, 'product-signed-in-again')

  // Nothing was sent by itself. Sending it again works.
  await dialog.getByRole('button', { name: 'Propose' }).click()
  await expect(dialog).toBeHidden()
  await expect(page.getByRole('dialog', { name: /Sort lists by hand/ })).toBeVisible()
})

test('a question on the web is answered and becomes a proposal', async ({ page }) => {
  await signIn(page, demo('tomas'))
  await page.goto('/conversations?draft=true')
  await page.getByLabel('Space').selectOption({ label: 'Orbit' })
  await page.getByLabel('Message').fill('How does offline sync work?')
  await page.keyboard.press('Enter')
  await expect(page).toHaveURL(/\/conversations\/.+/)
  await expect(page.getByText(/Items are synced every 30 seconds/)).toBeVisible({ timeout: 10_000 })
  await page.getByLabel('Message').fill('Please propose a CSV export')
  await page.getByRole('button', { name: 'Send' }).click()
  await expect(page.getByText('A task was proposed here')).toBeVisible({ timeout: 10_000 })
  await goodPage(page)
  await picture(page, 'product-chat')
  await page.getByRole('link', { name: /^ORB-\d+$/ }).last().click()
  await expect(page.getByRole('heading', { level: 1, name: 'Export items as CSV' })).toBeVisible()
})

test('a private conversation stays private, and opening it leaves a trace', async ({ page, browser, server }) => {
  const tomas = await another(browser, server, 'tomas')
  const list = (await (await tomas.context().request.get('/api/v1/conversations')).json()) as { items: { id: string; private: boolean }[] }
  const id = list.items.find((c) => c.private)!.id
  const mara = await another(browser, server, 'mara')
  await mara.goto(`/conversations/${id}`)
  await expect(mara.getByText('You cannot see this conversation')).toBeVisible()
  await expect(mara.getByLabel('Reason')).toHaveCount(0)

  await signIn(page, demo('admin'))
  await page.goto(`/conversations/${id}`)
  await page.getByLabel('Reason').fill('The answer was wrong')
  await page.getByRole('button', { name: 'Open', exact: true }).click()
  await expect(page.getByRole('log')).toBeVisible()
  await page.goto('/settings/audit')
  await expect(page.getByRole('row', { name: /inspect/ }).first()).toBeVisible()
})

test('a role change does not add somebody who was removed meanwhile', async ({ page }) => {
  // Without live updates the list stays as it was when it was opened.
  await page.route('**/api/v1/changes*', (route) => route.fulfill({ status: 204 }))
  await signIn(page, demo('admin'))
  // Harbor, so that no other test loses its people in Orbit.
  const spaces = (await (await page.context().request.get('/api/v1/spaces')).json()) as { items: { id: string; slug: string }[] }
  const members = `/api/v1/spaces/${spaces.items.find((s) => s.slug === 'harbor')!.id}/members`
  await page.goto(`/settings/spaces/${members.split('/')[4]}`)
  const role = page.getByRole('combobox', { name: /^Role of Mara/ })
  await expect(role).toBeVisible()
  const list = async () => ((await (await page.context().request.get(members)).json()) as { items: { user_id: string; name: string }[] }).items
  const mara = (await list()).find((m) => m.name.startsWith('Mara'))!
  expect((await page.context().request.delete(`${members}/${mara.user_id}`, { headers: await csrf(page) })).status()).toBe(204)

  await role.selectOption('manager')
  await expect(page.getByText('This person is not a member of the space. Add them to give them a role.')).toBeVisible()
  await expect(role).toHaveCount(0)
  expect((await list()).map((m) => m.user_id)).not.toContain(mara.user_id)
  await picture(page, 'product-role-removed')

  // Adding them on purpose still works, and so does changing the role then.
  await page.getByRole('combobox', { name: 'Person' }).selectOption(mara.user_id)
  await page.getByRole('button', { name: 'Add', exact: true }).click()
  await expect(role).toHaveValue('contributor')
  await role.selectOption('viewer')
  await expect(role).toHaveValue('viewer')
})

test('keys and words find tasks, and spaces of others do not show', async ({ page }) => {
  await signIn(page, demo('mara'))
  await page.getByRole('button', { name: /^Search/ }).click()
  const palette = page.getByRole('dialog', { name: 'Command palette' })
  await palette.getByRole('combobox').fill('ORB-2')
  await palette.getByRole('option', { name: /ORB-2 Offline/ }).click()
  await expect(page).toHaveURL(/\/spaces\/orbit\/tasks\/ORB-2$/)
  await page.goto('/settings/spaces')
  await expect(page.getByRole('link', { name: 'Change Orbit' })).toHaveCount(0)
})
