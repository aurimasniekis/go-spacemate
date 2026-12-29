import type { Page } from '@playwright/test'
import { csrf, expect, goodPage, picture, signIn, test } from './fixtures'

test.use({ serverName: 'webhooks' })

const person = { password: 'e2e-user-password' }

async function add(page: Page, username: string, name: string) {
  const res = await page.context().request.post('/api/v1/users', { headers: await csrf(page), data: { username, display_name: name, roles: ['admin'], disabled: false, ...person } })
  expect(res.status(), await res.text()).toBe(201)
}

async function ask(page: Page, user: string, action: 'Disable' | 'Delete' | 'Change') {
  await page.getByRole('row', { name: user }).getByRole('button', { name: /actions/i }).click()
  await page.getByRole('menuitem', { name: action }).click()
}

test('disabling and deleting say which webhooks keep sending', async ({ page, browser, server }, info) => {
  await signIn(page)
  await add(page, 'ben', 'Ben Ode')
  await add(page, 'eve', 'Eve Ray')
  const ben = await (await browser.newContext({ baseURL: server.url })).newPage()
  await signIn(ben, { username: 'ben', ...person })
  // Seven that are on and one that is off, with secrets in their addresses.
  for (let n = 1; n <= 8; n++) {
    const res = await ben.context().request.post('/api/v1/webhooks', {
      headers: await csrf(ben),
      data: { name: `Hook ${n}`, url: `https://example.com/in/secret-path-${n}?key=secret-key`, enabled: n < 8, event_types: [] },
    })
    expect(res.status(), await res.text()).toBe(201)
  }
  await ben.context().close()

  // One from before creators were kept.
  await page.route('**/api/v1/webhooks', async (route) => {
    const answer = await route.fetch()
    const body = (await answer.json()) as { items: object[] }
    body.items.push({ ...body.items[0], id: 'whk_old', name: 'Old one', created_by: null })
    await route.fulfill({ response: answer, json: body })
  })
  await page.goto('/settings/users')
  const list = async (title: string, name: string) => {
    const dialog = page.getByRole(title === 'Change ben' ? 'dialog' : 'alertdialog', { name: title })
    const items = dialog.getByRole('list', { name: 'Their webhooks' }).getByRole('listitem')
    await expect(items).toHaveCount(5)
    await expect(items.first()).toHaveText('Hook 1 example.com')
    await expect(dialog.getByText('And 2 more.')).toBeVisible()
    await expect(dialog.getByText('Some webhooks that are on have no known creator.')).toBeVisible()
    await expect(dialog.getByRole('link', { name: 'Open Webhooks' })).toBeVisible()
    await expect(dialog).not.toContainText('secret-')
    await goodPage(page)
    await picture(page, `${name}-${info.project.name}`)
    return dialog
  }
  await ask(page, 'Ben Ode', 'Change')
  await (await list('Change ben', 'webhooks-change')).getByRole('button', { name: 'Cancel' }).click()
  await ask(page, 'Ben Ode', 'Disable')
  await (await list('Disable Ben Ode?', 'webhooks-disable')).getByRole('button', { name: 'Disable' }).click()
  await expect(page.getByText('Ben Ode was disabled and signed out.')).toBeVisible()
  await ask(page, 'Ben Ode', 'Delete')
  await (await list('Delete Ben Ode?', 'webhooks-delete')).getByRole('button', { name: 'Delete user' }).click()
  await expect(page.getByText('Ben Ode was deleted.')).toBeVisible()

  // Somebody who added none: only the sentence about the unknown one.
  await ask(page, 'Eve Ray', 'Delete')
  const eve = page.getByRole('alertdialog', { name: 'Delete Eve Ray?' })
  await expect(eve.getByText('Some webhooks that are on have no known creator.')).toBeVisible()
  await expect(eve.getByRole('list')).toHaveCount(0)
  await eve.getByRole('button', { name: 'Cancel' }).click()

  // And nothing at all when there is no unknown one either.
  await page.unroute('**/api/v1/webhooks')
  await page.reload()
  const loaded = page.waitForResponse((r) => r.url().endsWith('/api/v1/webhooks'))
  await ask(page, 'Eve Ray', 'Delete')
  await (await loaded).finished()
  await expect(eve).toBeVisible()
  await expect(eve.getByRole('link')).toHaveCount(0)
  await expect(eve).not.toContainText('webhook')
  await eve.getByRole('button', { name: 'Cancel' }).click()

  // They keep sending, and the page still says who added them.
  await page.goto('/settings/webhooks')
  const row = page.getByRole('table', { name: 'Webhooks' }).getByRole('row', { name: /Hook 1/ })
  await expect(row).toContainText('Added by Ben Ode')
  await goodPage(page)
  await picture(page, `webhooks-added-by-${info.project.name}`)
})

test('a list that cannot be loaded is said, and the account can still be disabled', async ({ page }) => {
  await signIn(page)
  await add(page, 'ida', 'Ida Moe')
  await page.route('**/api/v1/webhooks', (route) => route.fulfill({ status: 400, contentType: 'application/problem+json', body: JSON.stringify({ status: 400, detail: 'No answer this time.' }) }))
  await page.goto('/settings/users')
  await ask(page, 'Ida Moe', 'Disable')
  const dialog = page.getByRole('alertdialog', { name: 'Disable Ida Moe?' })
  await expect(dialog.getByText('The webhooks could not be loaded.')).toBeVisible()
  await goodPage(page)
  await dialog.getByRole('button', { name: 'Disable' }).click()
  await expect(page.getByText('Ida Moe was disabled and signed out.')).toBeVisible()
})
