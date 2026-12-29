import type { Browser, Page, Route } from '@playwright/test'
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

const spaceFields = ['upstream_id', 'slug', 'name', 'description', 'icon', 'color', 'task_prefix', 'enabled', 'participation', 'allow_proposals', 'inquiry_access', 'instructions', 'knowledge', 'notifications']

/** An administrator changes a space. It returns how to change it back. */
async function changeSpace(admin: Page, slug: string, change: object) {
  const url = `/spaces/${await spaceID(admin, slug)}`
  const put = async (patch: object) => {
    const res = await admin.context().request.get(`/api/v1${url}`)
    const space = (await res.json()) as Record<string, unknown>
    const input = Object.fromEntries(spaceFields.map((f) => [f, space[f]]))
    await send(admin, 'PUT', url, { ...input, ...patch }, res.headers()['etag'])
    return input
  }
  const before = await put(change)
  return async () => void (await put(before))
}

const comment = (page: Page, t: Task, body: string) => send(page, 'POST', `/tasks/${t.id}/comments`, { body })

/** From here on, loading this again fails. */
const failReads = (page: Page, url: RegExp) =>
  page.route(url, (route) =>
    route.request().method() === 'GET' ? route.fulfill({ status: 400, contentType: 'application/problem+json', body: JSON.stringify({ status: 400, detail: 'No answer this time.' }) }) : route.continue(),
  )

/** Keeps the next requests of this kind back until the returned function is called. */
async function hold(page: Page, method: 'GET' | 'POST' | 'PUT' | 'DELETE', url: RegExp) {
  let release = () => {}
  const held = new Promise<void>((resolve) => (release = resolve))
  await page.route(url, async (route) => {
    if (route.request().method() === method) await held
    await route.continue()
  })
  return release
}

const answered = (page: Page, method: string, url: RegExp) => page.waitForResponse((r) => r.request().method() === method && url.test(r.url()))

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
  await expect(dialog.getByText('Copy what you typed')).toBeVisible()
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
  const restore = await changeSpace(admin, 'harbor', { name: 'Wharf' })

  await expect(choice.locator('option', { hasText: 'Wharf' })).toBeAttached()
  await expect(choice.locator('option:checked')).toHaveText('Wharf')
  await restore()
})

test('a new conversation stays with its space when the address of the space changes', async ({ page, browser, server }) => {
  await signIn(page, demo('tomas'))
  await page.goto('/conversations?draft=true')
  const choice = page.getByLabel('Space')
  await choice.selectOption({ label: 'Orbit' })
  await page.getByLabel('Message').fill('Who reviews proposals?')

  const admin = await another(browser, server, 'admin')
  // The name changes too, so that the page shows when it has the new list.
  const restore = await changeSpace(admin, 'orbit', { slug: 'orbit-two', name: 'Orbit Two' })

  await expect(choice.locator('option', { hasText: 'Orbit Two' })).toBeAttached()
  await expect(choice.locator('option:checked')).toHaveText('Orbit Two')
  await expect(page.getByRole('button', { name: 'Send' })).toBeEnabled()
  await restore()
})

test('a new conversation asks for a space when the chosen one is switched off', async ({ page, browser, server }) => {
  await signIn(page, demo('tomas'))
  await page.goto('/conversations?draft=true')
  const choice = page.getByLabel('Space')
  await choice.selectOption({ label: 'Orbit' })
  await page.getByLabel('Message').fill('What is planned?')

  const admin = await another(browser, server, 'admin')
  const restore = await changeSpace(admin, 'orbit', { enabled: false })

  await expect(page.getByText('The space of this conversation is not available')).toBeVisible()
  await expect(choice.locator('option:checked')).toHaveText('Choose a space')
  await expect(page.getByRole('button', { name: 'Send' })).toBeDisabled()
  await expect(page.getByLabel('Message')).toHaveValue('What is planned?')
  await choice.selectOption({ label: 'Harbor' })
  await expect(page.getByRole('button', { name: 'Send' })).toBeEnabled()
  await restore()
})

test('a moved task opened under its old address shows its newest wording', async ({ page, browser, server }) => {
  await signIn(page, demo('tomas'))
  const task = await propose(page, 'Archive old lists')
  const old = `/spaces/orbit/tasks/${task.key}`
  await page.goto(old)
  await expect(page.getByRole('heading', { level: 1, name: task.title })).toBeVisible()

  const admin = await another(browser, server, 'admin')
  await send(admin, 'POST', `/tasks/${task.id}/move`, { revision: task.revision, version: task.version, space_id: await spaceID(admin, 'harbor') })
  await expect(page).toHaveURL(/\/spaces\/harbor\/tasks\/HBR-\d+$/)
  await page.getByRole('link', { name: 'Home', exact: true }).first().click()
  await expect(page.getByRole('heading', { level: 1, name: 'Home' })).toBeVisible()
  // The page has heard of the change once it asks for its own again.
  const told = answered(page, 'GET', /\/api\/v1\/overview$/)
  await reword(page, await get<Task>(page, `/tasks/${task.id}`), 'Archive finished lists')
  await told
  // Without leaving the application.
  await page.evaluate((to) => history.pushState({}, '', to), old)

  await expect(page.getByRole('heading', { level: 1, name: 'Archive finished lists' })).toBeVisible()
  const dialog = await openEdit(page, (await get<Task>(page, `/tasks/${task.id}`)).key)
  await expect(dialog.getByLabel('Title')).toHaveValue('Archive finished lists')
})

test('an open edit dialog stays when loading its task again fails', async ({ page, browser, server }) => {
  await signIn(page, demo('tomas'))
  const task = await propose(page, 'Name a list')
  await page.goto(`/spaces/orbit/tasks/${task.key}`)
  const dialog = await openEdit(page, task.key)
  await dialog.getByLabel('Title').fill('Name and rename a list')

  await failReads(page, new RegExp(`/api/v1/tasks/${task.key}$`))
  await comment(await another(browser, server, 'mara'), task, 'For every list?')

  await expect(page.getByText('The task could not be loaded again')).toBeAttached()
  await expect(dialog.getByLabel('Title')).toHaveValue('Name and rename a list')
})

test('a comment being written beside the board stays when loading the task again fails', async ({ page, browser, server }) => {
  await signIn(page, demo('tomas'))
  const task = await propose(page, 'Empty the bin')
  await page.goto('/spaces/orbit')
  await page.getByRole('link', { name: task.title }).click()
  const drawer = page.getByRole('dialog', { name: `${task.key} ${task.title}` })
  await drawer.getByLabel('Comment').fill('Once a week would do.')

  await failReads(page, new RegExp(`/api/v1/tasks/${task.key}$`))
  await comment(await another(browser, server, 'mara'), task, 'How often?')

  await expect(drawer.getByText('The task could not be loaded again')).toBeVisible()
  await expect(drawer.getByLabel('Comment')).toHaveValue('Once a week would do.')
})

test('a decision dialog on the board stays when loading the board again fails', async ({ page, browser, server }) => {
  const tomas = await another(browser, server, 'tomas')
  const task = await propose(tomas, 'Count the items')
  await signIn(page, demo('mara'))
  await page.goto('/spaces/orbit')
  await page.getByRole('button', { name: `Move ${task.key} ${task.title}, Proposed to…` }).click()
  await page.getByRole('menuitem', { name: 'Needs information' }).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByLabel('What do you need to know?').fill('Which items?')

  await failReads(page, /\/api\/v1\/tasks\?/)
  await propose(tomas, 'Sum the items')

  await expect(page.getByText('The board could not be loaded again')).toBeAttached()
  await expect(dialog.getByLabel('What do you need to know?')).toHaveValue('Which items?')
})

/** A conversation of Tomas, and Tomas in a second window who goes on with it. */
async function converse(page: Page, browser: Browser, server: Server) {
  await signIn(page, demo('tomas'))
  const { id } = (await (await send(page, 'POST', '/conversations', { space_id: await spaceID(page, 'orbit'), text: 'What is new?' })).json()) as { id: string }
  await page.goto(`/conversations/${id}`)
  const second = await another(browser, server, 'tomas')
  return { id, goOn: (text: string) => send(second, 'POST', `/conversations/${id}/messages`, { text }) }
}

test('a message being written stays when loading the conversation again fails', async ({ page, browser, server }) => {
  const { id, goOn } = await converse(page, browser, server)
  await page.getByLabel('Message').fill('And what comes next?')

  await failReads(page, new RegExp(`/api/v1/conversations/${id}$`))
  await goOn('Anything else?')

  await expect(page.getByText('The conversation could not be loaded again')).toBeVisible()
  await expect(page.getByLabel('Message')).toHaveValue('And what comes next?')
})

test('the reason for opening somebody else\'s conversation stays while it is loaded again', async ({ page, browser, server }) => {
  const tomas = await another(browser, server, 'tomas')
  const his = (await (await send(tomas, 'POST', '/conversations', { space_id: await spaceID(tomas, 'orbit'), text: 'Is this only mine?' })).json()) as { id: string }
  await signIn(page, demo('admin'))
  await page.goto(`/conversations/${his.id}`)
  const reason = page.getByLabel('Reason')
  await reason.fill('The answer was wrong')

  const url = new RegExp(`/api/v1/conversations/${his.id}$`)
  const release = await hold(page, 'GET', url)
  const again = page.waitForRequest(url)
  // A conversation of her own, so that the page hears of one and asks again.
  await send(page, 'POST', '/conversations', { space_id: await spaceID(page, 'orbit'), text: 'And this is mine.' })
  await again
  await page.evaluate(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done))))
  await expect(reason).toHaveValue('The answer was wrong', { timeout: 1_000 })
  const back = answered(page, 'GET', url)
  release()
  await back
  await expect(reason).toHaveValue('The answer was wrong')
  await page.getByRole('button', { name: 'Open', exact: true }).click()
  await expect(page.getByRole('log')).toContainText('Is this only mine?')
})

test('the list of tasks is not dimmed while it is loaded again behind the scenes', async ({ page, browser, server }) => {
  await signIn(page, demo('tomas'))
  await page.goto('/spaces/orbit?view=list')
  const list = page.getByRole('table', { name: 'Tasks' })
  await expect(list.getByRole('row').nth(1)).toBeVisible()
  await expect(page.locator('[aria-busy="true"]')).toHaveCount(0)

  const url = /\/api\/v1\/tasks\?/
  const release = await hold(page, 'GET', url)
  const again = page.waitForRequest(url)
  await propose(await another(browser, server, 'mara'), 'Sort the list again')
  await again
  await page.evaluate(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done))))
  await expect(list).not.toHaveAttribute('aria-busy', 'true', { timeout: 1_000 })
  release()
  await expect(list.getByText('Sort the list again')).toBeVisible()
})

const listed = (page: Page, id: string) => page.locator(`a[href="/conversations/${id}"]`)

async function deleteShown(page: Page) {
  await page.getByRole('button', { name: 'Delete the conversation' }).click()
  await page.getByRole('button', { name: 'Delete', exact: true }).click()
}

test('a deleted conversation is closed, and going back does not show it', async ({ page, browser, server }) => {
  const { id } = await converse(page, browser, server)
  // To the list and back into it, so that there is a page to go back to.
  await page.getByRole('link', { name: 'Home', exact: true }).first().click()
  await page.getByRole('link', { name: 'Conversations', exact: true }).first().click()
  await listed(page, id).click()
  await deleteShown(page)

  await expect(page).toHaveURL(/\/conversations$/)
  await expect(listed(page, id)).toHaveCount(0)
  await page.goBack()
  await expect(page).not.toHaveURL(new RegExp(id))
  await expect(page.getByRole('button', { name: 'Delete the conversation' })).toHaveCount(0)
})

test('no notice about the conversation while its own deletion is answered late', async ({ page, browser, server }) => {
  const { id } = await converse(page, browser, server)
  const url = new RegExp(`/api/v1/conversations/${id}$`)
  let release = () => {}
  const held = new Promise<void>((resolve) => (release = resolve))
  // The server deletes at once; only its answer is late.
  await page.route(url, async (route) => {
    if (route.request().method() !== 'DELETE') return route.continue()
    const response = await route.fetch()
    await held
    await route.fulfill({ response })
  })
  const gone = page.waitForResponse((r) => r.request().method() === 'GET' && url.test(r.url()) && r.status() === 404)
  await deleteShown(page)
  // The page has heard of it: it read the conversation and the list again.
  await (await gone).finished()
  await expect(listed(page, id)).toHaveCount(0)
  await page.evaluate(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done))))

  await expect(page.getByText('The conversation could not be loaded again')).toHaveCount(0)
  release()
  await expect(page).toHaveURL(/\/conversations$/)
})

test('a late answer to deleting a conversation leaves the other one open', async ({ page, browser, server }) => {
  const { id } = await converse(page, browser, server)
  const other = (await (await send(page, 'POST', '/conversations', { space_id: await spaceID(page, 'orbit'), text: 'What is next?' })).json()) as { id: string }
  const url = new RegExp(`/api/v1/conversations/${id}$`)
  const release = await hold(page, 'DELETE', url)
  await deleteShown(page)
  await listed(page, other.id).click()
  await page.getByLabel('Message').fill('And after that?')
  release()

  await expect(page.getByText('The conversation was deleted.')).toBeVisible()
  await expect(page).toHaveURL(new RegExp(other.id))
  await expect(page.getByLabel('Message')).toHaveValue('And after that?')
})

test('a conversation deleted elsewhere says so', async ({ page, browser, server }) => {
  const { id } = await converse(page, browser, server)
  await page.getByLabel('Message').fill('Are you still there?')
  const second = await another(browser, server, 'tomas')
  const res = await second.context().request.delete(`/api/v1/conversations/${id}`, { headers: await csrf(second) })
  expect(res.ok(), await res.text()).toBe(true)

  await expect(page.getByText('It was deleted, or you may no longer see it. Copy what you typed if you want to keep it.')).toBeVisible()
  await expect(page.getByLabel('Message')).toHaveValue('Are you still there?')
})

test('a task that could not be loaded again can be tried again', async ({ page, browser, server }) => {
  await signIn(page, demo('tomas'))
  const task = await propose(page, 'Fold a list')
  // The test is the live update: there is one, and no other can load the task
  // and take the button away. The real stream would, also with the proposal
  // above, which it replays when it opens.
  const streams: Route[] = []
  await page.route('**/api/v1/changes*', (route) => void streams.push(route))
  await page.goto(`/spaces/orbit/tasks/${task.key}`)
  await expect(page.getByRole('heading', { level: 1, name: task.title })).toBeVisible()

  const url = new RegExp(`/api/v1/tasks/${task.key}$`)
  await failReads(page, url)
  await comment(await another(browser, server, 'mara'), task, 'Fold it how?')
  await expect.poll(() => streams.length).toBe(1)
  const change = { seq: 1, type: 'task', id: task.id, action: 'update' }
  await streams[0]!.fulfill({ contentType: 'text/event-stream', body: `event: change\ndata: ${JSON.stringify(change)}\n\n` })
  await expect(page.getByText('No answer this time. What you see is what was loaded before.')).toBeVisible()

  await page.unroute(url)
  await page.getByRole('button', { name: 'Try again' }).click()
  await expect(page.getByText('The task could not be loaded again')).toHaveCount(0)
  await expect(page.getByText('Fold it how?')).toBeVisible()
})

test('what is written while a message is sent stays', async ({ page, browser, server }) => {
  const { id } = await converse(page, browser, server)
  const url = new RegExp(`/api/v1/conversations/${id}/messages$`)
  const release = await hold(page, 'POST', url)
  const box = page.getByLabel('Message')
  await box.fill('And last week?')
  await box.press('Enter')
  await box.fill('And the week before?')
  const sent = answered(page, 'POST', url)
  release()
  await sent

  await expect(page.getByRole('button', { name: 'Send' })).toBeEnabled()
  await expect(box).toHaveValue('And the week before?')
})

test('what is written while a comment is sent stays', async ({ page }) => {
  await signIn(page, demo('mara'))
  const task = await propose(page, 'Number the lists')
  const url = new RegExp(`/api/v1/tasks/${task.id}/comments$`)
  await page.goto(`/spaces/orbit/tasks/${task.key}`)
  const release = await hold(page, 'POST', url)
  const box = page.getByLabel('Comment', { exact: true })
  await box.fill('Start at one.')
  await page.getByRole('button', { name: 'Comment', exact: true }).click()
  await box.fill('Or at zero?')
  const sent = answered(page, 'POST', url)
  release()
  await sent

  await expect(page.getByText('Your comment was added.')).toBeVisible()
  await expect(box).toHaveValue('Or at zero?')
})

test('a new task dialog is left behind with its board', async ({ page }) => {
  await signIn(page, demo('mara'))
  const toSpace = async (name: string) => {
    await page.getByRole('link', { name: 'Spaces', exact: true }).first().click()
    await page.getByRole('main').getByRole('link', { name: new RegExp(name) }).first().click()
    await expect(page.getByRole('heading', { level: 1, name })).toBeVisible()
  }
  await page.goto('/spaces/harbor')
  await toSpace('Orbit')
  await page.getByRole('button', { name: 'New task' }).click()
  await page.getByRole('dialog', { name: 'New task' }).getByLabel('Title').fill('Only for this board')
  // Back to the other board, two steps at once.
  await page.evaluate(() => history.go(-2))
  await page.getByRole('button', { name: 'Leave' }).click()

  await expect(page.getByRole('heading', { level: 1, name: 'Harbor' })).toBeVisible()
  await expect(page.getByRole('dialog')).toHaveCount(0)
})

test('a new edit dialog keeps what is typed in it', async ({ page }) => {
  await signIn(page, demo('tomas'))
  const task = await propose(page, 'Group the lists')
  const url = new RegExp(`/api/v1/tasks/${task.id}$`)
  await page.goto(`/spaces/orbit/tasks/${task.key}`)
  const release = await hold(page, 'PUT', url)
  const first = await openEdit(page, task.key)
  await first.getByLabel('Title').fill('Group the lists by colour')
  await first.getByRole('button', { name: 'Save' }).click()
  await first.getByRole('button', { name: 'Cancel' }).click()
  const second = await openEdit(page, task.key)
  await second.getByLabel('Title').fill('Group the lists by owner')
  const saved = answered(page, 'PUT', url)
  release()
  await saved

  await expect(page.getByText(`${task.key} was saved.`)).toBeVisible()
  await expect(second.getByLabel('Title')).toHaveValue('Group the lists by owner')
})

for (const sent of ['answered', 'left'] as const) {
  test(`what is written on while a first message is ${sent === 'left' ? 'sent from a page that is left stays nowhere else' : 'sent goes to the new conversation'}`, async ({ page }) => {
    await signIn(page, demo('tomas'))
    await page.goto('/conversations?draft=true')
    const url = /\/api\/v1\/conversations$/
    const release = await hold(page, 'POST', url)
    const box = page.getByLabel('Message')
    await box.fill('Who deployed last?')
    await box.press('Enter')
    await box.fill('Who deployed last? And when?')
    if (sent === 'left') await page.getByRole('link', { name: 'Home', exact: true }).first().click()
    const answer = answered(page, 'POST', url)
    release()
    const { id } = (await (await answer).json()) as { id: string }

    if (sent === 'answered') {
      await expect(page).toHaveURL(new RegExp(`/conversations/${id}$`))
      await expect(box).toHaveValue('And when?')
      // Once: it is not put there again.
      await page.getByRole('link', { name: 'Home', exact: true }).first().click()
      await page.getByRole('link', { name: 'Conversations', exact: true }).first().click()
      await listed(page, id).click()
      await expect(box).toHaveValue('')
    } else {
      await expect(page.getByRole('heading', { level: 1, name: 'Home' })).toBeVisible()
      await page.getByRole('link', { name: 'Conversations', exact: true }).first().click()
      await listed(page, id).click()
      await expect(page.getByRole('log')).toContainText('Who deployed last?')
      await expect(page).toHaveURL(new RegExp(`/conversations/${id}$`))
      await expect(box).toHaveValue('')
    }
  })
}

test('a new task dialog stays with its board when the address of the space changes', async ({ page, browser, server }) => {
  await signIn(page, demo('tomas'))
  await page.goto('/spaces/harbor')
  await page.getByRole('link', { name: 'Spaces', exact: true }).first().click()
  await page.getByRole('main').getByRole('link', { name: /Orbit/ }).first().click()
  await page.getByRole('button', { name: 'New task' }).click()
  const dialog = page.getByRole('dialog', { name: 'New task' })
  await dialog.getByLabel('Title').fill('Kept over a new address')

  const admin = await another(browser, server, 'admin')
  const steps = await page.evaluate(() => history.length)
  const restore = await changeSpace(admin, 'orbit', { slug: 'orbit-new' })

  await expect(page).toHaveURL(/\/spaces\/orbit-new$/)
  await expect(dialog.getByLabel('Title')).toHaveValue('Kept over a new address')
  // The new address took the place of the old one in the history.
  expect(await page.evaluate(() => history.length)).toBe(steps)
  await dialog.getByRole('button', { name: 'Propose' }).click()
  await expect(page.getByText(/ORB-\d+ waits for review/)).toBeVisible()
  await restore()
})

test('a board and its drawer stay with their space when another one takes its address', async ({ page, browser, server }) => {
  await signIn(page, demo('tomas'))
  const task = await propose(page, 'Keep the drawer open')
  await page.goto('/spaces/orbit')
  await page.getByRole('link', { name: task.title }).click()
  const drawer = page.getByRole('dialog', { name: `${task.key} ${task.title}` })
  await drawer.getByLabel('Comment').fill('Still being written.')

  const admin = await another(browser, server, 'admin')
  const orbit = await changeSpace(admin, 'orbit', { slug: 'orbit-moved' })
  await expect(page).toHaveURL(/\/spaces\/orbit-moved\?/)
  const harbor = await changeSpace(admin, 'harbor', { slug: 'orbit' })

  await expect(drawer.getByLabel('Comment')).toHaveValue('Still being written.')
  // The earlier address is another space's now. The new one still means this
  // space when the drawer is closed.
  await drawer.getByRole('button', { name: 'Close' }).click()
  await expect(page.getByRole('heading', { level: 1, name: 'Orbit' })).toBeVisible()
  await expect(page.getByRole('link', { name: task.title })).toBeVisible()
  await expect(page).toHaveURL(/\/spaces\/orbit-moved$/)
  await harbor()
  await orbit()
})

test('the address from before a change leads Back to the same board', async ({ page, browser, server }) => {
  await signIn(page, demo('tomas'))
  const task = await propose(page, 'Go back after a new address')
  await page.goto('/spaces/orbit')
  await page.getByRole('link', { name: task.title }).click()
  await expect(page.getByRole('dialog').getByLabel('Comment')).toBeVisible()

  const restore = await changeSpace(await another(browser, server, 'admin'), 'orbit', { slug: 'orbit-later' })
  await expect(page).toHaveURL(/\/spaces\/orbit-later\?/)
  // The tasks are read again too: their links name the address of their space.
  await expect(page.locator(`a[href="/spaces/orbit-later/tasks/${task.key}"]`, { hasText: task.title })).toBeAttached()
  await page.goBack()

  await expect(page).toHaveURL(/\/spaces\/orbit-later$/)
  await expect(page.getByRole('heading', { level: 1, name: 'Orbit' })).toBeVisible()
  await expect(page.getByRole('dialog')).toHaveCount(0)
  await restore()
})

test('what was typed stays when the space of the board is not visible any more', async ({ page, browser, server }) => {
  await signIn(page, demo('tomas'))
  await page.goto('/spaces/orbit')
  await page.getByRole('button', { name: 'New task' }).click()
  const dialog = page.getByRole('dialog', { name: 'New task' })
  await dialog.getByLabel('Title').fill('Typed before the space went')

  const admin = await another(browser, server, 'admin')
  const url = `/spaces/${await spaceID(admin, 'orbit')}/members`
  const member = (await get<{ items: { user_id: string; name: string; role: string }[] }>(admin, url)).items.find((m) => m.name === 'Tomas Berg')!
  await admin.context().request.delete(`/api/v1${url}/${member.user_id}`, { headers: await csrf(admin) })

  await expect(page.getByText('There is no such space')).toBeAttached()
  await expect(dialog.getByLabel('Title')).toHaveValue('Typed before the space went')
  await send(admin, 'PUT', `${url}/${member.user_id}`, { role: member.role })
})

/** Takes somebody out of a space. It returns how to put them back. */
async function remove(admin: Page, slug: string, name: string) {
  const url = `/spaces/${await spaceID(admin, slug)}/members`
  const member = (await get<{ items: { user_id: string; name: string; role: string }[] }>(admin, url)).items.find((m) => m.name === name)!
  const res = await admin.context().request.delete(`/api/v1${url}/${member.user_id}`, { headers: await csrf(admin) })
  expect(res.ok(), await res.text()).toBe(true)
  return async () => void (await send(admin, 'PUT', `${url}/${member.user_id}`, { role: member.role }))
}

test('a board follows when two spaces change their address before the page hears of either', async ({ page, browser, server }) => {
  await signIn(page, demo('tomas'))
  await page.goto('/spaces/orbit')
  await page.getByRole('button', { name: 'New task' }).click()
  const dialog = page.getByRole('dialog', { name: 'New task' })
  await dialog.getByLabel('Title').fill('Kept over two new addresses')

  const url = /\/api\/v1\/spaces$/
  let release = () => {}
  const held = new Promise<void>((resolve) => (release = resolve))
  await page.route(url, async (route) => {
    await held
    await route.continue().catch(() => {}) // A newer read took its place.
  })
  const admin = await another(browser, server, 'admin')
  const asked = page.waitForRequest(url)
  const orbit = await changeSpace(admin, 'orbit', { slug: 'orbit-gone-on' })
  await asked
  const harbor = await changeSpace(admin, 'harbor', { slug: 'orbit' })
  release()

  await expect(page).toHaveURL(/\/spaces\/orbit-gone-on$/)
  await expect(dialog.getByLabel('Title')).toHaveValue('Kept over two new addresses')
  await harbor()
  await orbit()
})

test('no drawer shows a task of a space that went when another one takes its address', async ({ page, browser, server }) => {
  await signIn(page, demo('tomas'))
  const first = await propose(page, 'Close an early drawer')
  const last = await propose(page, 'Close the last drawer')
  await page.goto('/spaces/orbit')
  const drawer = (t: Task) => page.getByRole('dialog', { name: `${t.key} ${t.title}` })
  await page.getByRole('link', { name: first.title }).click()
  await expect(drawer(first).getByLabel('Comment')).toBeVisible()
  await drawer(first).getByRole('button', { name: 'Close' }).click()
  await page.getByRole('link', { name: last.title }).click()
  await drawer(last).getByLabel('Comment').fill('Typed before the space went.')

  const admin = await another(browser, server, 'admin')
  const member = await remove(admin, 'orbit', 'Tomas Berg')
  await expect(page.getByText('There is no such space')).toBeAttached()
  await expect(drawer(last).getByLabel('Comment')).toHaveValue('Typed before the space went.')
  await drawer(last).getByRole('button', { name: 'Close' }).click()
  await expect(page.getByRole('dialog')).toHaveCount(0)
  const orbit = await changeSpace(admin, 'orbit', { slug: 'orbit-closed' })
  const harbor = await changeSpace(admin, 'harbor', { slug: 'orbit' })
  await expect(page.getByRole('heading', { level: 1, name: 'Harbor' })).toBeVisible()

  // Back to each drawer: nothing that was loaded before is shown.
  for (const [steps, t] of [[1, last], [2, first]] as const) {
    for (let i = 0; i < steps; i++) await page.goBack()
    await expect(page).toHaveURL(new RegExp(`task=${t.key}$`))
    await expect(page.getByRole('dialog', { name: t.key }).getByText('The task could not be loaded')).toBeVisible()
    await expect(page.getByText(t.title)).toHaveCount(0)
  }
  await harbor()
  await orbit()
  await member()
})

test('a space that went leaves its address to the one that takes it', async ({ page, browser, server }) => {
  await signIn(page, demo('tomas'))
  await page.goto('/spaces/orbit')
  await expect(page.getByRole('heading', { level: 1, name: 'Orbit' })).toBeVisible()

  const admin = await another(browser, server, 'admin')
  const member = await remove(admin, 'orbit', 'Tomas Berg')
  await expect(page.getByText('There is no such space')).toBeVisible()
  const orbit = await changeSpace(admin, 'orbit', { slug: 'orbit-closed' })
  const harbor = await changeSpace(admin, 'harbor', { slug: 'orbit' })

  await expect(page.getByRole('heading', { level: 1, name: 'Harbor' })).toBeVisible()
  await harbor()
  await orbit()
  await member()
})

const newConversation = /\/api\/v1\/conversations$/

test('typing on without a pause while a first message is sent loses no key', async ({ page }) => {
  await signIn(page, demo('tomas'))
  await page.goto('/conversations?draft=true')
  // The next conversation takes a while to load.
  await page.route(/\/api\/v1\/conversations\/[^/]+$/, async (route) => {
    await new Promise((done) => setTimeout(done, 500))
    await route.continue()
  })
  const release = await hold(page, 'POST', newConversation)
  const box = page.getByLabel('Message')
  await box.fill('Who deployed last?')
  await box.press('Enter')

  // "gh" goes to Home and "?" opens a dialog, when no box has the focus.
  const more = ' Did the ghost ship? '
  let typed = ''
  for (let after = 0; after < 2; ) {
    await page.keyboard.type(more, { delay: 20 })
    typed += more
    release()
    if (/\/conversations\/[^/?]+$/.test(page.url())) after++
  }

  await expect(box).toHaveValue(typed.trimStart())
  await expect(box).toBeFocused()
  await expect(page.getByRole('dialog')).toHaveCount(0)
})

test('the box of a new conversation does not take the focus from elsewhere', async ({ page }) => {
  await signIn(page, demo('tomas'))
  await page.goto('/conversations?draft=true')
  const release = await hold(page, 'POST', newConversation)
  const box = page.getByLabel('Message')
  await box.fill('Who deployed last?')
  await box.press('Enter')
  await box.fill('Sent already? Who deployed last?')
  const home = page.getByRole('link', { name: 'Home', exact: true }).first()
  await home.focus()
  release()

  await expect(page).toHaveURL(/\/conversations\/[^/?]+$/)
  // What was written before the sent text comes along without it.
  await expect(box).toHaveValue('Sent already?')
  await expect(home).toBeFocused()
  await expect(box).not.toBeFocused()
})

for (const moved of [false, true]) {
  test(`a first message does not wait without end for its conversation${moved ? ', and leaves the focus where it went' : ''}`, async ({ page }) => {
    await page.clock.install()
    await signIn(page, demo('tomas'))
    await page.goto('/conversations?draft=true')
    const one = /\/api\/v1\/conversations\/[^/]+$/
    const answer = await hold(page, 'GET', one)
    const box = page.getByLabel('Message')
    await box.fill('Who deployed last?')
    const asked = page.waitForRequest(one)
    await box.press('Enter')
    await asked
    await box.fill('Who deployed last? And when?')
    await page.clock.fastForward(5_000)

    await expect(page).toHaveURL(/\/conversations\/[^/?]+$/)
    // The next page has no box yet. The focus may go elsewhere meanwhile.
    await expect(box).toHaveCount(0)
    const home = page.getByRole('link', { name: 'Home', exact: true }).first()
    if (moved) await home.focus()
    answer()

    await expect(box).toHaveValue('And when?')
    await expect(moved ? home : box).toBeFocused()
  })
}

test('the box of a new conversation takes no focus that the first box did not have', async ({ page }) => {
  await signIn(page, demo('tomas'))
  await page.goto('/conversations?draft=true')
  const release = await hold(page, 'POST', newConversation)
  const box = page.getByLabel('Message')
  await box.fill('Who deployed last?')
  await box.press('Enter')
  await box.fill('Who deployed last? And when?')
  // Nothing has the focus, as after a click beside the box.
  await box.blur()
  release()

  await expect(page).toHaveURL(/\/conversations\/[^/?]+$/)
  await expect(box).toHaveValue('And when?')
  await expect(box).not.toBeFocused()
})

test('the box stays, and busy, until the page of a new conversation can be shown', async ({ page }) => {
  await signIn(page, demo('tomas'))
  await page.goto('/conversations?draft=true')
  // The code of the page of a conversation.
  let release = () => {}
  const held = new Promise<void>((resolve) => (release = resolve))
  const code = /\/assets\/_app\.conversations\._id-[^/]*\.js$/
  await page.route(code, async (route) => {
    await held
    await route.continue()
  })
  let sends = 0
  page.on('request', (r) => {
    if (r.method() === 'POST' && newConversation.test(r.url())) sends++
  })
  const box = page.getByLabel('Message')
  await box.fill('Who deployed last?')
  const wanted = page.waitForRequest(code)
  const answer = answered(page, 'POST', newConversation)
  await box.press('Enter')
  await (await answer).finished()
  await wanted
  await box.fill('Who deployed last? And when?')
  await box.press('Enter')
  await expect(page).toHaveURL(/draft=true/)
  release()

  await expect(page).toHaveURL(/\/conversations\/[^/?]+$/)
  await expect(box).toHaveValue('And when?')
  expect(sends).toBe(1)
})

const pageCode = /\/assets\/.*\.js$/

/** Sends a first message, writes on, and lets the time pass that it waits for the next page. */
async function sendAndOutwait(page: Page) {
  const box = page.getByLabel('Message')
  await box.fill('Who deployed last?')
  const answer = answered(page, 'POST', newConversation)
  const code = page.waitForRequest(pageCode)
  await box.press('Enter')
  const { id } = (await (await answer).json()) as { id: string }
  await code
  await box.fill('Who deployed last? And when?')
  await page.clock.fastForward(5_000)
  await expect(page).toHaveURL(new RegExp(`/conversations/${id}$`))
  return id
}

const countSends = (page: Page) => {
  const sends: string[] = []
  page.on('request', (r) => {
    if (r.method() === 'POST' && newConversation.test(r.url())) sends.push((r.postDataJSON() as { text: string }).text)
  })
  return sends
}

test('a first message is sent once when the code of the next page is late', async ({ page }) => {
  await page.clock.install()
  await signIn(page, demo('tomas'))
  await page.goto('/conversations?draft=true')
  const box = page.getByLabel('Message')
  await expect(box).toBeVisible()
  const release = await hold(page, 'GET', pageCode)
  const sends = countSends(page)
  await sendAndOutwait(page)

  await box.press('Enter')
  await expect(page.getByRole('button', { name: 'Send' })).toBeDisabled()
  await expect(box).toHaveValue('Who deployed last? And when?')
  release()
  await expect(page.getByRole('log')).toContainText('Who deployed last?')
  await expect(box).toHaveValue('And when?')
  await expect(box).toBeFocused()
  expect(sends).toEqual(['Who deployed last?'])
})

for (const by of ['New', 'the way back'] as const) {
  test(`${by} gives an empty box while the code of the next page is late`, async ({ page }) => {
    await page.clock.install()
    await signIn(page, demo('tomas'))
    await page.goto('/conversations?draft=true')
    const box = page.getByLabel('Message')
    await expect(box).toBeVisible()
    const release = await hold(page, 'GET', pageCode)
    const sends = countSends(page)
    const first = await sendAndOutwait(page)

    if (by === 'New') await page.getByRole('link', { name: 'New', exact: true }).click()
    else await page.goBack()
    await expect(page).toHaveURL(/draft=true$/)
    await expect(box).toHaveValue('')
    await box.fill('What is next?')
    const answer = answered(page, 'POST', newConversation)
    await box.press('Enter')
    const { id } = (await (await answer).json()) as { id: string }
    release()

    await expect(page).toHaveURL(new RegExp(`/conversations/${id}$`))
    await expect(page.getByRole('log')).toContainText('What is next?')
    await expect(box).toHaveValue('')
    expect(sends).toEqual(['Who deployed last?', 'What is next?'])
    // What was written on waits in its own conversation.
    await listed(page, first).click()
    await expect(page.getByRole('log')).toContainText('Who deployed last?')
    await expect(box).toHaveValue('And when?')
  })
}

test('New gives an empty box while a first message gets no answer', async ({ page }) => {
  await signIn(page, demo('tomas'))
  await page.goto('/conversations?draft=true')
  const box = page.getByLabel('Message')
  const release = await hold(page, 'POST', newConversation)
  await box.fill('Who deployed last?')
  await box.press('Enter')
  await box.fill('Who deployed last? And when?')
  await page.getByRole('link', { name: 'New', exact: true }).click()
  await expect(box).toHaveValue('')
  await box.fill('What is next?')
  await expect(page.getByRole('button', { name: 'Send' })).toBeEnabled()

  const answer = answered(page, 'POST', newConversation)
  release()
  const { id } = (await (await answer).json()) as { id: string }
  // The first one is in the list, and nobody is taken to it.
  await expect(listed(page, id)).toBeVisible()
  await expect(page).toHaveURL(/draft=true$/)
  await expect(box).toHaveValue('What is next?')
})

for (const by of ['New', 'another page', 'nothing'] as const) {
  test(`a first message that fails after ${by} is reported once`, async ({ page }) => {
    await signIn(page, demo('tomas'))
    await page.goto('/conversations?draft=true')
    let fail = () => {}
    const held = new Promise<void>((resolve) => (fail = resolve))
    await page.route(newConversation, async (route) => {
      if (route.request().method() !== 'POST') return route.continue()
      await held
      await route.fulfill({ status: 400, contentType: 'application/problem+json', body: JSON.stringify({ status: 400, detail: 'No answer this time.' }) })
    })
    const box = page.getByLabel('Message')
    await box.fill('Who deployed last?')
    await box.press('Enter')
    if (by === 'New') {
      await page.getByRole('link', { name: 'New', exact: true }).click()
      await expect(box).toHaveValue('')
    }
    if (by === 'another page') {
      await page.getByRole('link', { name: 'Home', exact: true }).first().click()
      await expect(page.getByRole('heading', { level: 1, name: 'Home' })).toBeVisible()
    }
    fail()

    // The box says it itself while it is there.
    await expect(page.getByText('The question was not sent')).toBeVisible()
    await expect(page.getByText('No answer this time.')).toBeVisible()
    await expect(page.getByText('The question was not sent')).toHaveCount(1)
  })
}

test('text kept while the page was left does not come back once it has been taken', async ({ page }) => {
  await page.clock.install()
  await signIn(page, demo('tomas'))
  await page.goto('/conversations?draft=true')
  const box = page.getByLabel('Message')
  await expect(box).toBeVisible()
  const release = await hold(page, 'GET', pageCode)
  await sendAndOutwait(page)
  // As when the browser keeps the page to come back to: it is left and lives on.
  await page.evaluate(() => window.dispatchEvent(new PageTransitionEvent('pagehide', { persisted: true })))
  release()
  await expect(box).toHaveValue('And when?')
  await box.fill('')

  await page.reload()
  await expect(page.getByRole('log')).toContainText('Who deployed last?')
  await expect(box).toHaveValue('')
})

test('a first message does not wait for the list of conversations', async ({ page }) => {
  await signIn(page, demo('tomas'))
  const list = /\/api\/v1\/conversations(\?.*)?$/
  const loaded = answered(page, 'GET', list)
  await page.goto('/conversations?draft=true')
  await loaded
  const box = page.getByLabel('Message')
  let release = () => {}
  const held = new Promise<void>((resolve) => (release = resolve))
  await page.route(list, async (route) => {
    if (route.request().method() === 'GET') return // Never answered.
    await held
    await route.continue()
  })
  await box.fill('Who deployed last?')
  await box.press('Enter')
  await box.fill('Who deployed last? And when?')
  release()
  await expect(page).toHaveURL(/\/conversations\/[^/?]+$/)
  await expect(box).toHaveValue('And when?')
  await expect(box).toBeFocused()
})

test('what is written on outlives the reload when the code of the next page is gone', async ({ page }) => {
  await signIn(page, demo('tomas'))
  await page.goto('/conversations?draft=true')
  const box = page.getByLabel('Message')
  await expect(box).toBeVisible()
  // As after an update of the server, until the page is loaded again.
  let gone = true
  page.on('request', (r) => {
    if (r.isNavigationRequest()) gone = false
  })
  await page.route(pageCode, (route) => (gone ? route.fulfill({ status: 404 }) : route.continue()))
  const sends = countSends(page)
  const release = await hold(page, 'POST', newConversation)
  await box.fill('Who deployed last?')
  await box.press('Enter')
  await box.fill('Who deployed last? And when?')
  release()

  await expect(page.getByRole('log')).toContainText('Who deployed last?')
  expect(gone).toBe(false)
  await expect(box).toHaveValue('And when?')
  await expect(box).toBeFocused()
  expect(sends).toEqual(['Who deployed last?'])
})
