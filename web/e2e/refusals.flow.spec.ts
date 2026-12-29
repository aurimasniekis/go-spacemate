import { createHmac } from 'node:crypto'
import type { Page } from '@playwright/test'
import { csrf, demo, expect, signIn, test } from './fixtures'

test.use({ serverName: 'refusals', demo: true })

const problem = (status: number, body: object) => ({ status, contentType: 'application/problem+json', body: JSON.stringify({ status, ...body }) })
const proposals = /\/api\/v1\/spaces\/[^/]+\/tasks$/

/** Answers each proposal with what is asked for. `release` lets the held ones go. */
async function refuseProposals(page: Page, answer: () => object, held = false) {
  const sent: unknown[] = []
  let release = () => {}
  const wait = new Promise<void>((resolve) => (release = resolve))
  await page.route(proposals, async (route) => {
    if (route.request().method() !== 'POST') return route.continue()
    sent.push(route.request().postDataJSON())
    if (held) await wait
    await route.fulfill(answer() as Parameters<typeof route.fulfill>[0])
  })
  return { sent, release: () => release() }
}

async function newTask(page: Page, title: string) {
  await page.goto('/spaces/orbit')
  await page.getByRole('button', { name: 'New task' }).click()
  const dialog = page.getByRole('dialog', { name: 'New task' })
  await dialog.getByLabel('Title').fill(title)
  return dialog
}

test('a failed reload of the list is said once, above the rows that stay', async ({ page }) => {
  await signIn(page, demo('tomas'))
  await page.goto('/spaces/orbit?view=list')
  const rows = page.getByRole('table', { name: 'Tasks' }).getByRole('row')
  await expect(rows.nth(1)).toBeVisible()
  const list = /\/api\/v1\/tasks\?/
  await page.route(list, (route) => route.fulfill(problem(400, { detail: 'No answer this time.' })))
  // The page hears of the new task and loads the list again.
  const space = ((await (await page.context().request.get('/api/v1/spaces')).json()) as { items: { id: string; slug: string }[] }).items.find((s) => s.slug === 'orbit')!
  const res = await page.context().request.post(`/api/v1/spaces/${space.id}/tasks`, { headers: await csrf(page), data: { title: 'Export a note', description: '', type: 'feature', priority: 'normal', labels: [], acceptance_criteria: [] } })
  expect(res.ok(), await res.text()).toBe(true)

  await expect(page.getByText('The tasks could not be reloaded')).toHaveCount(1)
  await expect(page.getByText('No answer this time.')).toHaveCount(1)
  await expect(rows.nth(1)).toBeVisible()
  await page.unroute(list)
  await page.getByRole('button', { name: 'Try again' }).click()
  await expect(page.getByText('The tasks could not be reloaded')).toHaveCount(0)
  await expect(page.getByRole('table', { name: 'Tasks' })).toContainText('Export a note')
})

test('a list that could not be loaded at all says so once', async ({ page }) => {
  await signIn(page, demo('tomas'))
  await page.route(/\/api\/v1\/tasks\?/, (route) => route.fulfill(problem(400, { detail: 'No answer this time.' })))
  await page.goto('/spaces/orbit?view=list')
  await expect(page.getByText('The tasks could not be loaded')).toHaveCount(1)
  await expect(page.getByText('No answer this time.')).toHaveCount(1)
})

test('a refused proposal puts the focus on the refused field, and Propose asks again', async ({ page }) => {
  await signIn(page, demo('tomas'))
  const dialog = await newTask(page, 'Sort notes')
  const { sent } = await refuseProposals(page, () => problem(422, { code: 'validation_failed', detail: 'invalid', errors: [{ field: 'body.description', message: 'Say more about it.' }] }))
  await dialog.getByLabel('Title').press('Enter')
  await expect(dialog.getByText('Say more about it.')).toBeVisible()
  await expect(dialog.getByLabel('Description')).toBeFocused()

  // Without changing the refused field.
  await dialog.getByRole('button', { name: 'Propose' }).click()
  await expect.poll(() => sent.length).toBe(2)
  await expect(dialog.getByLabel('Description')).toBeFocused()
})

test('a send with Enter that fails leaves the focus in the field that had it', async ({ page }) => {
  await signIn(page, demo('tomas'))
  const dialog = await newTask(page, 'Sort notes')
  await refuseProposals(page, () => problem(400, { detail: 'No answer this time.' }))
  await dialog.getByLabel('Title').press('Enter')
  await expect(dialog.getByText('No answer this time.')).toBeVisible()
  await expect(dialog.getByLabel('Title')).toBeFocused()
})

test('a proposal that fails after the dialog was closed is named in a toast', async ({ page }) => {
  await signIn(page, demo('tomas'))
  const dialog = await newTask(page, 'Sort notes by hand')
  const { release } = await refuseProposals(page, () => problem(400, { detail: 'No answer this time.' }), true)
  await dialog.getByLabel('Title').press('Enter')
  await expect(dialog.getByLabel('Title')).toBeDisabled()
  await page.keyboard.press('Escape')
  await expect(dialog).toBeHidden()
  release()
  await expect(page.locator('[data-sonner-toast]')).toContainText('“Sort notes by hand” was not proposed. Propose it again. No answer this time.')
})

/**
 * Signs mara in from a second tab, where this one has tomas, and lets this one
 * hear of it, as when it is looked at again.
 */
async function somebodyElseSignsIn(page: Page) {
  const other = await page.context().newPage()
  await other.context().clearCookies()
  await signIn(other, demo('mara'))
  await other.close()
  await page.evaluate(() => window.dispatchEvent(new PageTransitionEvent('pageshow', { persisted: true })))
  await expect(page.getByText('Mara Lind').first()).toBeVisible()
}

/** Lets a held request be answered, and gives a toast the time to show. */
async function answerAndWait(page: Page, url: RegExp, release: () => void) {
  const answered = page.waitForResponse((r) => url.test(r.url()) && r.request().method() === 'POST')
  release()
  await (await answered).finished()
  // Nothing to wait for: what is tested is that nothing comes.
  await page.waitForTimeout(1000)
  // Counted once: an assertion that waits would pass when a toast has gone.
  expect(await page.locator('[data-sonner-toast]').allTextContents()).toEqual([])
}

for (const [name, answer] of [
  ['fails', problem(400, { detail: 'No answer this time.' })],
  ['succeeds', { status: 201, contentType: 'application/json', body: JSON.stringify({ id: 'tsk_1', key: 'ORB-99', title: 'Sort notes by hand' }) }],
] as const) {
  test(`a proposal that ${name} after somebody else signed in says nothing to them`, async ({ page }) => {
    await signIn(page, demo('tomas'))
    const dialog = await newTask(page, 'Sort notes by hand')
    const { release } = await refuseProposals(page, () => answer, true)
    await dialog.getByLabel('Title').press('Enter')
    await expect(dialog.getByLabel('Title')).toBeDisabled()
    await page.keyboard.press('Escape')
    await expect(dialog).toBeHidden()
    await somebodyElseSignsIn(page)
    await answerAndWait(page, proposals, release)
  })
}

test('a first message that fails after somebody else signed in says nothing to them', async ({ page }) => {
  await signIn(page, demo('tomas'))
  const url = /\/api\/v1\/conversations$/
  let release = () => {}
  const wait = new Promise<void>((resolve) => (release = resolve))
  await page.route(url, async (route) => {
    if (route.request().method() !== 'POST') return route.continue()
    await wait
    await route.fulfill(problem(400, { detail: 'No answer this time.' }))
  })
  await page.goto('/conversations?draft=true')
  const box = page.getByLabel('Message')
  await box.fill('Who deployed last?')
  await box.press('Enter')
  await page.getByRole('link', { name: 'Home', exact: true }).first().click()
  await expect(page.getByRole('heading', { level: 1, name: 'Home' })).toBeVisible()
  await somebodyElseSignsIn(page)
  await answerAndWait(page, url, release)
})

const conversations = /\/api\/v1\/conversations$/

/** A save of a task form, or a first message, which is closed or left before the answer. */
const leftBehind = {
  proposal: {
    url: proposals,
    told: '“Sort notes by hand” was not proposed. Propose it again.',
    // The next page asks for something and is refused.
    async endSession(page: Page) {
      await page.context().clearCookies()
      await page.getByRole('link', { name: 'Activity', exact: true }).first().click()
    },
    async send(page: Page) {
      const dialog = await newTask(page, 'Sort notes by hand')
      await dialog.getByLabel('Title').press('Enter')
      await expect(dialog.getByLabel('Title')).toBeDisabled()
      await page.keyboard.press('Escape')
      await expect(dialog).toBeHidden()
    },
  },
  message: {
    url: conversations,
    told: 'The question was not sent.',
    // The page is looked at again, and the session is read: it names nobody.
    async endSession(page: Page) {
      await page.context().clearCookies()
      await page.evaluate(() => window.dispatchEvent(new PageTransitionEvent('pageshow', { persisted: true })))
    },
    async send(page: Page) {
      await page.goto('/conversations?draft=true')
      const box = page.getByLabel('Message')
      await box.fill('Who deployed last?')
      await box.press('Enter')
      await page.getByRole('link', { name: 'Home', exact: true }).first().click()
      await expect(page.getByRole('heading', { level: 1, name: 'Home' })).toBeVisible()
    },
  },
}

// The change stream would be the first to notice, at a time of its own.
const noStream = (page: Page) => page.route('**/api/v1/changes*', (route) => route.fulfill({ status: 204 }))

for (const [what, { url, told, send, endSession }] of Object.entries(leftBehind)) {
  for (const who of ['tomas', 'mara'] as const) {
    const same = who === 'tomas'
    test(`a ${what} that fails while nobody is signed in is ${same ? 'told to the sender once signed in again' : 'not told to somebody else'}`, async ({ page }) => {
      await signIn(page, demo('tomas'))
      await noStream(page)
      let release = () => {}
      const wait = new Promise<void>((resolve) => (release = resolve))
      await page.route(url, async (route) => {
        if (route.request().method() !== 'POST') return route.continue()
        await wait
        await route.fulfill(problem(400, { detail: 'No answer this time.' }))
      })
      await send(page)
      await endSession(page)
      const ended = page.getByRole('dialog', { name: 'Your session has ended' })
      await expect(ended).toBeVisible()
      const answered = page.waitForResponse((r) => url.test(r.url()) && r.request().method() === 'POST')
      release()
      await (await answered).finished()
      const toasts = page.locator('[data-sonner-toast]')
      // Kept, not shown to whoever sits at the page: counted once, after a while.
      await page.waitForTimeout(1000)
      expect(await toasts.filter({ hasText: told }).count()).toBe(0)
      await ended.getByLabel('Username').fill(who)
      await ended.getByLabel('Password', { exact: true }).fill(demo(who).password)
      await ended.getByRole('button', { name: 'Sign in', exact: true }).click()
      await expect(ended).toBeHidden()
      if (same) {
        await expect(toasts.filter({ hasText: told })).toContainText(`${told} No answer this time.`)
        return
      }
      await expect(page.getByText('Mara Lind').first()).toBeVisible()
      // Nothing to wait for: what is tested is that nothing comes.
      await page.waitForTimeout(1000)
      expect((await toasts.allTextContents()).filter((t) => t.includes(told) || t.includes('No answer'))).toEqual([])
    })
  }
}

test('a proposal refused because the session had ended is named once signed in again', async ({ page }) => {
  await signIn(page, demo('tomas'))
  await noStream(page)
  let release = () => {}
  const wait = new Promise<void>((resolve) => (release = resolve))
  await page.route(proposals, async (route) => {
    if (route.request().method() !== 'POST') return route.continue()
    await wait
    await route.fulfill(problem(401, { code: 'unauthenticated', detail: 'sign in first' }))
  })
  await leftBehind.proposal.send(page)
  await page.context().clearCookies()
  release()
  const ended = page.getByRole('dialog', { name: 'Your session has ended' })
  await expect(ended).toBeVisible()
  await page.waitForTimeout(1000)
  expect(await page.locator('[data-sonner-toast]').filter({ hasText: leftBehind.proposal.told }).count()).toBe(0)
  await ended.getByLabel('Username').fill('tomas')
  await ended.getByLabel('Password', { exact: true }).fill(demo('tomas').password)
  await ended.getByRole('button', { name: 'Sign in', exact: true }).click()
  await expect(ended).toBeHidden()
  const toast = page.locator('[data-sonner-toast]').filter({ hasText: leftBehind.proposal.told })
  await expect(toast).toHaveCount(1)
  await expect(toast).not.toContainText('sign in first')
})

test('a proposal sent with the button that fails gives the button the focus back', async ({ page }) => {
  await signIn(page, demo('tomas'))
  const dialog = await newTask(page, 'Sort notes')
  await refuseProposals(page, () => problem(400, { detail: 'No answer this time.' }))
  // The second click hits the button while it is busy.
  await dialog.getByRole('button', { name: 'Propose' }).dblclick()
  await expect(dialog.getByText('No answer this time.')).toBeVisible()
  await expect(dialog.getByRole('button', { name: 'Propose' })).toBeFocused()
})

test('a taken username is marked at its field and gets the focus', async ({ page }) => {
  await signIn(page, demo('admin'))
  await page.goto('/settings/users')
  await page.getByRole('button', { name: 'New user' }).click()
  const dialog = page.getByRole('dialog', { name: 'New user' })
  await dialog.getByLabel('Username').fill('mara')
  await dialog.getByRole('radio').first().check()
  await dialog.getByRole('button', { name: 'Create user' }).click()
  const username = dialog.getByLabel('Username')
  await expect(username).toHaveAttribute('aria-invalid', 'true')
  await expect(username).toBeFocused()
  await expect(dialog.getByText('a user named "mara" exists')).toHaveCount(1)
})

test('the form of another account says that its API tokens outlive a new password', async ({ page }) => {
  await signIn(page, demo('admin'))
  await page.goto('/settings/users')
  await page.getByRole('button', { name: 'Mara Lind', exact: true }).click()
  await expect(page.getByRole('dialog').getByText('A new password does not end their API tokens')).toBeVisible()
})

/** The 6 digits of an authenticator app, `ahead` steps of 30 seconds from now. */
function totp(secret: string, ahead = 0) {
  const bits = [...secret.replace(/=+$/, '')].map((c) => 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567'.indexOf(c).toString(2).padStart(5, '0')).join('')
  const key = Uint8Array.from(bits.match(/.{8}/g)!, (b) => parseInt(b, 2))
  const step = new DataView(new ArrayBuffer(8))
  step.setBigUint64(0, BigInt(Math.floor(Date.now() / 30_000) + ahead))
  const mac = createHmac('sha1', key).update(new Uint8Array(step.buffer)).digest()
  return String((mac.readUInt32BE(mac[19]! & 15) & 0x7fffffff) % 1_000_000).padStart(6, '0')
}

test('signing in again with a second factor keeps the chat and a half-written task', async ({ page, browser, server }) => {
  const who = demo('mara')
  // Turned on elsewhere, so that nothing of the page under test runs meanwhile.
  const other = await (await browser.newContext({ baseURL: server.url })).newPage()
  await signIn(other, who)
  const post = async (url: string, data?: object) => {
    const res = await other.context().request.post(`/api/v1/auth/2fa/${url}`, { data, headers: await csrf(other) })
    expect(res.ok(), await res.text()).toBe(true)
    return res
  }
  const { secret } = (await (await post('enroll')).json()) as { secret: string }
  const recovery = ((await (await post('confirm', { code: totp(secret) })).json()) as { recovery_codes: string[] }).recovery_codes
  await other.context().close()

  await page.goto('/sign-in')
  await page.getByLabel('Username').fill(who.username)
  await page.getByLabel('Password', { exact: true }).fill(who.password)
  await page.getByRole('button', { name: 'Sign in', exact: true }).click()
  await page.getByRole('button', { name: 'Use a recovery code' }).click()
  await page.getByLabel('Recovery code').fill(recovery[0]!)
  await page.getByRole('button', { name: 'Continue' }).click()
  await expect(page.getByRole('heading', { level: 1, name: 'Home' })).toBeVisible()

  const ended = page.getByRole('dialog', { name: 'Your session has ended' })
  const password = async () => {
    await ended.getByLabel('Username').fill(who.username)
    await ended.getByLabel('Password', { exact: true }).fill(who.password)
    await ended.getByRole('button', { name: 'Sign in', exact: true }).click()
  }

  // The web chat: a first message, then a second one while the session is gone.
  await page.goto('/conversations?draft=true')
  const box = page.getByLabel('Message')
  await box.fill('Who deployed last?')
  await box.press('Enter')
  await expect(page).toHaveURL(/\/conversations\/[^/?]+$/)
  await expect(page.getByRole('log')).toContainText('Who deployed last?')
  const url = page.url()
  await box.fill('And when was that?')
  await page.context().clearCookies()
  await box.press('Enter')
  await password()
  // The code of the next half minute: the current one was used to turn it on.
  await ended.getByLabel('Authentication code').fill(totp(secret, 1))
  await ended.getByRole('button', { name: 'Continue' }).click()
  await expect(ended).toBeHidden()
  expect(page.url()).toBe(url)
  await expect(box).toHaveValue('And when was that?')
  await box.press('Enter')
  await expect(box).toHaveValue('')
  await expect(page.getByRole('log')).toContainText('And when was that?')

  // A half-written task, this time with a recovery code.
  const dialog = await newTask(page, 'Archive old notes')
  await dialog.getByLabel('Description').fill('Half of what I want to say')
  await page.context().clearCookies()
  await dialog.getByRole('button', { name: 'Propose' }).click()
  await password()
  await ended.getByRole('button', { name: 'Use a recovery code' }).click()
  await ended.getByLabel('Recovery code').fill(recovery[1]!)
  await ended.getByRole('button', { name: 'Continue' }).click()
  await expect(ended).toBeHidden()
  await expect(dialog.getByLabel('Title')).toHaveValue('Archive old notes')
  await expect(dialog.getByLabel('Description')).toHaveValue('Half of what I want to say')
  await dialog.getByRole('button', { name: 'Propose' }).click()
  await expect(dialog).toBeHidden()
})
