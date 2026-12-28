import type { Browser, Page } from '@playwright/test'
import { csrf, demo, expect, signIn, test, type Server } from './fixtures'

test.use({ serverName: 'open-forms', demo: true })
test.describe.configure({ mode: 'parallel' })

type Who = 'admin' | 'mara' | 'tomas'
type Task = { id: string; key: string; title: string; state: string; revision: number; version: number; etag: string }

async function another(browser: Browser, server: Server, who: Who): Promise<Page> {
  const page = await (await browser.newContext({ baseURL: server.url })).newPage()
  await signIn(page, demo(who))
  return page
}

const get = async <T>(page: Page, url: string) => (await (await page.context().request.get(`/api/v1${url}`)).json()) as T

async function send(page: Page, method: 'POST' | 'PUT', url: string, data: object, etag?: string) {
  const res = await page.context().request.fetch(`/api/v1${url}`, { method, data, headers: { ...(await csrf(page)), ...(etag && { 'If-Match': etag }) } })
  expect(res.ok(), await res.text()).toBe(true)
  return res
}

const spaceID = async (page: Page, slug: string) => (await get<{ items: { id: string; slug: string }[] }>(page, '/spaces')).items.find((s) => s.slug === slug)!.id

const proposal = (title: string) => ({ title, description: 'It would save time.', type: 'feature', priority: 'normal', labels: [], acceptance_criteria: [] })

async function propose(page: Page, title: string) {
  return (await (await send(page, 'POST', `/spaces/${await spaceID(page, 'orbit')}/tasks`, proposal(title))).json()) as Task
}

/** Somebody else rewords the proposal. */
const reword = (page: Page, t: Task, title: string) => send(page, 'PUT', `/tasks/${t.id}`, proposal(title), t.etag)

async function openEdit(page: Page, key: string) {
  await page.getByRole('button', { name: 'More actions' }).click()
  await page.getByRole('menuitem', { name: 'Edit the proposal' }).click()
  return page.getByRole('dialog', { name: `Edit ${key}` })
}

/** A proposal in the list of the review queue. */
const queued = (page: Page, t: Task) => page.locator(`a[href="/review?task=${t.key}"]`)

test('the edit dialog of a proposal saves nothing over a newer wording', async ({ page, browser, server }) => {
  await signIn(page, demo('tomas'))
  const task = await propose(page, 'Sort lists by hand')
  await page.goto(`/spaces/orbit/tasks/${task.key}`)
  const dialog = await openEdit(page, task.key)
  await dialog.getByLabel('Title').fill('Sort lists by dragging')

  await reword(await another(browser, server, 'mara'), task, 'Sort lists by date')
  await expect(page.getByText('Sort lists by date').first()).toBeAttached()
  await dialog.getByRole('button', { name: 'Save' }).click()

  await expect(dialog.getByText('The task changed while you were editing')).toBeVisible()
  await expect(dialog.getByText('its ETag no longer matches')).toBeVisible()
  await expect(dialog.getByLabel('Title')).toHaveValue('Sort lists by dragging')
  expect((await get<Task>(page, `/tasks/${task.id}`)).title).toBe('Sort lists by date')
})

test('a decision dialog decides nothing about a newer wording', async ({ page, browser, server }) => {
  const tomas = await another(browser, server, 'tomas')
  const task = await propose(tomas, 'Share a list by link')
  await signIn(page, demo('mara'))
  await page.goto(`/review?task=${task.key}`)
  await page.getByRole('button', { name: 'Ask', exact: true }).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByLabel('What do you need to know?').fill('With whom?')

  await reword(tomas, task, 'Share a list with everybody')
  await expect(page.getByText('Share a list with everybody').first()).toBeAttached()

  await expect(dialog.getByText('The task changed while you looked at it')).toBeVisible()
  await expect(dialog.getByRole('button', { name: 'Ask', exact: true })).toBeDisabled()
  await expect(dialog.getByLabel('What do you need to know?')).toHaveValue('With whom?')
  expect((await get<Task>(page, `/tasks/${task.id}`)).state).toBe('proposed')
})

for (const by of ['button', 'shortcut'] as const) {
  test(`a decision dialog opened by ${by} does not go along to another proposal`, async ({ page }) => {
    await signIn(page, demo('mara'))
    const first = await propose(page, `Pin a note, ${by}`)
    const second = await propose(page, `Archive a note, ${by}`)
    await page.goto(`/review?task=${first.key}`)
    await expect(page.getByRole('heading', { level: 2, name: first.title })).toBeVisible()
    await queued(page, second).click()
    await expect(page.getByRole('heading', { level: 2, name: second.title })).toBeVisible()
    if (by === 'button') await page.getByRole('button', { name: 'Reject', exact: true }).click()
    else await page.keyboard.press('x')
    await page.getByRole('dialog', { name: `Reject: ${second.key}` }).getByLabel('Why?').fill('Not this one.')

    await page.goBack()
    await expect(page).toHaveURL(new RegExp(`task=${first.key}$`))
    await expect(page.getByRole('dialog')).toHaveCount(0)
    await expect(page.getByRole('heading', { level: 2, name: first.title })).toBeVisible()
    await page.goForward()
    await expect(page.getByRole('heading', { level: 2, name: second.title })).toBeVisible()
    await expect(page.getByRole('dialog')).toHaveCount(0)
  })
}

test('a comment being written stays with its proposal', async ({ page }) => {
  await signIn(page, demo('mara'))
  const first = await propose(page, 'Colour a note')
  const second = await propose(page, 'Print a note')
  const open = async (t: Task) => {
    await queued(page, t).click()
    await expect(page.getByRole('heading', { level: 2, name: t.title })).toBeVisible()
  }
  await page.goto(`/review?task=${first.key}`)
  await open(second)
  await open(first)
  await page.getByLabel('Comment').fill('Only about colours.')
  await open(second)
  await expect(page.getByLabel('Comment')).toHaveValue('')
})

test('a comment being written on a task page stays with its task', async ({ page }) => {
  await signIn(page, demo('mara'))
  const first = await propose(page, 'Star a note')
  const second = await propose(page, 'Hide a note')
  // Without leaving the application: another task, on the same kind of page.
  const open = async (t: Task) => {
    await page.getByRole('button', { name: /^Search/ }).click()
    const palette = page.getByRole('dialog', { name: 'Command palette' })
    await palette.getByRole('combobox').fill(t.title)
    await palette.getByRole('option', { name: new RegExp(t.title) }).click()
    await expect(page.getByRole('heading', { level: 1, name: t.title })).toBeVisible()
  }
  await page.goto(`/spaces/orbit/tasks/${first.key}`)
  await open(second)
  await open(first)
  await page.getByLabel('Comment').fill('Only about stars.')
  await open(second)
  await expect(page.getByLabel('Comment')).toHaveValue('')
})

test('a comment being written beside the board stays with its task', async ({ page }) => {
  await signIn(page, demo('mara'))
  const first = await propose(page, 'Lock a note')
  const second = await propose(page, 'Merge two notes')
  const drawer = (t: Task) => page.getByRole('dialog', { name: `${t.key} ${t.title}` })
  await page.goto('/spaces/orbit')
  for (const t of [first, second]) {
    await page.getByRole('link', { name: t.title }).click()
    await expect(drawer(t).getByLabel('Comment')).toBeVisible()
    if (t === first) await drawer(t).getByRole('button', { name: 'Close' }).click()
  }
  await drawer(second).getByLabel('Comment').fill('Only about merging.')
  // Back to the first task, two steps at once.
  await page.evaluate(() => history.go(-2))
  await expect(drawer(first).getByLabel('Comment')).toHaveValue('')
})

test('what was typed stays when somebody else moves the task', async ({ page, browser, server }) => {
  await signIn(page, demo('tomas'))
  const task = await propose(page, 'Undo a deletion')
  await page.goto(`/spaces/orbit/tasks/${task.key}`)
  const dialog = await openEdit(page, task.key)
  await dialog.getByLabel('Title').fill('Undo any deletion')

  const admin = await another(browser, server, 'admin')
  await send(admin, 'POST', `/tasks/${task.id}/move`, { revision: task.revision, version: task.version, space_id: await spaceID(admin, 'harbor') })

  await expect(page).toHaveURL(/\/spaces\/harbor\/tasks\/HBR-\d+$/)
  await expect(dialog.getByText('The task changed while you were editing')).toBeVisible()
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect(dialog.getByText('its ETag no longer matches')).toBeVisible()
  await expect(dialog.getByLabel('Title')).toHaveValue('Undo any deletion')
})

test('changes to one space do not go along to another', async ({ page }) => {
  await signIn(page, demo('admin'))
  await page.goto('/settings/spaces')
  const change = async (name: string) => {
    await page.getByRole('link', { name: `Change ${name}` }).click()
    await expect(page.getByLabel('Name', { exact: true })).toHaveValue(name)
  }
  await change('Harbor')
  await page.getByRole('main').getByRole('link', { name: 'Spaces' }).first().click()
  await change('Orbit')
  await page.getByLabel('Name', { exact: true }).fill('Orbit renamed')
  // Back to the page of the other space, two steps at once.
  await page.evaluate(() => history.go(-2))
  await page.getByRole('button', { name: 'Leave' }).click()

  await expect(page).toHaveURL(new RegExp(await spaceID(page, 'harbor')))
  await expect(page.getByLabel('Name', { exact: true })).toHaveValue('Harbor')
  await expect(page.getByRole('group', { name: 'Unsaved changes' })).toHaveCount(0)
})

test('the user dialog keeps the account it was opened for', async ({ page }) => {
  await signIn(page, demo('admin'))
  await page.goto('/settings/users')
  let answer = () => {}
  const held = new Promise<void>((resolve) => (answer = resolve))
  await page.route(/\/api\/v1\/users\/[^/]+$/, async (route) => {
    await held
    await route.continue()
  })
  const asked = page.waitForRequest(/\/api\/v1\/users\/[^/]+$/)
  const table = page.getByRole('table', { name: 'Users' })
  await table.getByRole('button', { name: 'Mara', exact: false }).first().click()
  await asked
  await page.getByRole('button', { name: 'New user' }).click()
  const dialog = page.getByRole('dialog', { name: 'New user' })
  await dialog.getByLabel('Username').fill('noor')
  const answered = page.waitForResponse(/\/api\/v1\/users\/[^/]+$/)
  answer()
  await answered

  await expect(dialog.getByLabel('Username')).toHaveValue('noor')
  await expect(dialog.getByRole('button', { name: 'Create user' })).toBeVisible()
})

test('a new conversation keeps the space it showed', async ({ page, browser, server }) => {
  await signIn(page, demo('tomas'))
  await page.goto('/conversations?draft=true')
  const choice = page.getByLabel('Space')
  await expect(choice.locator('option:checked')).toHaveText('Harbor')
  await page.getByLabel('Message').fill('Who deployed last?')

  const admin = await another(browser, server, 'admin')
  const id = await spaceID(admin, 'harbor')
  const res = await admin.context().request.get(`/api/v1/spaces/${id}`)
  const space = (await res.json()) as Record<string, unknown>
  const fields = ['upstream_id', 'slug', 'name', 'description', 'icon', 'color', 'task_prefix', 'enabled', 'participation', 'allow_proposals', 'inquiry_access', 'instructions', 'knowledge', 'notifications']
  const input = Object.fromEntries(fields.map((f) => [f, space[f]]))
  await send(admin, 'PUT', `/spaces/${id}`, { ...input, name: 'Wharf' }, res.headers()['etag'])

  await expect(choice.locator('option', { hasText: 'Wharf' })).toBeAttached()
  await expect(choice.locator('option:checked')).toHaveText('Wharf')
})
