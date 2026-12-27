import type { Page } from '@playwright/test'
import { settings } from '../src/settings'
import { csrf, demo, expect, picture, signIn, test } from './fixtures'

test.use({
  serverName: 'widths',
  demo: true,
  // The browser hides scrollbars when it has no window. They take room on many
  // desktops, and that is where pages moved.
  launchOptions: [async ({ launchOptions }, use) => use({ ...launchOptions, ignoreDefaultArgs: ['--hide-scrollbars'] }), { scope: 'worker' }],
})

const sizes = [1280, 1440, 2000]
const phone = { width: 390, height: 844 }

/** Where the content of a settings page begins, and how wide it is. */
async function box(page: Page, title: string) {
  const h1 = page.getByRole('main').getByRole('heading', { level: 1, name: title, exact: true })
  await expect(h1).toBeVisible()
  await expect(page.locator('[aria-busy="true"]')).toHaveCount(0)
  return h1.evaluate((e) => {
    const r = e.closest('[data-part=content]')!.getBoundingClientRect()
    return { left: r.left, width: r.width }
  })
}

/** How far the page is wider than its window. Zero or less means no sideways scrolling. */
const sideways = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)

test('the activity is as wide as its header', async ({ page }, info) => {
  await signIn(page, demo('admin'))
  await page.goto('/activity')
  const entry = page.getByRole('main').getByRole('listitem').first()
  await expect(entry).toBeVisible()
  for (const width of sizes) {
    await page.setViewportSize({ width, height: 1000 })
    const right = (e: Element) => e.getBoundingClientRect().right
    expect(await entry.evaluate(right), `at ${width} px`).toBeCloseTo(await page.getByRole('main').locator('header').evaluate(right), 0)
    await picture(page, `product-${info.project.name}-activity-${width}`)
  }
})

test('the review queue puts the details beside the text when there is room', async ({ page }, info) => {
  await signIn(page, demo('admin'))
  await page.goto('/review?task=ORB-8')
  const details = page.getByRole('heading', { name: 'Details' })
  const discussion = page.getByRole('heading', { name: 'Discussion and history' })
  await expect(discussion).toBeVisible()
  for (const width of sizes) {
    await page.setViewportSize({ width, height: 1000 })
    const [d, t] = [(await details.boundingBox())!, (await discussion.boundingBox())!]
    // Up to 1440 px the detail pane is too narrow for two columns.
    if (width < 2000) expect(d.y, `at ${width} px`).toBeLessThan(t.y)
    else expect(d.x, `at ${width} px`).toBeGreaterThan(t.x + 500)
    await picture(page, `product-${info.project.name}-review-${width}`)
  }
})

test('a long word in a comment stays in its column, and nothing scrolls sideways on a phone', async ({ page }, info) => {
  await signIn(page, demo('admin'))
  await page.setViewportSize({ width: 1600, height: 1000 })
  await page.goto('/review?task=ORB-8')
  const word = 'Unbroken'.repeat(24)
  await page.getByRole('textbox', { name: 'Comment' }).fill(word)
  await page.getByRole('button', { name: 'Comment', exact: true }).click()
  const text = page.getByRole('main').getByText(word).first()
  await expect(text).toBeVisible()
  // The column is the section of the discussion; the text must not run past it.
  const column = page.getByRole('heading', { name: 'Discussion and history' }).locator('xpath=..')
  const [t, c] = [(await text.boundingBox())!, (await column.boundingBox())!]
  expect(t.x + t.width, 'past its column').toBeLessThanOrEqual(c.x + c.width + 0.5)
  await picture(page, `product-${info.project.name}-review-long-word`)
  await page.setViewportSize(phone)
  await expect(text).toBeVisible()
  expect(await sideways(page), 'sideways overflow on a phone').toBeLessThanOrEqual(0)
})

for (const width of sizes)
  test(`every settings page is as wide as the others at ${width} px`, async ({ page }) => {
    // A short window: the admin pages are shorter than it, so none of them
    // scrolls, and a scrollbar that appears on one of them moves the centred
    // content. The layout keeps them all scrolling, so they stay where they are.
    await page.setViewportSize({ width, height: 1400 })
    await signIn(page, demo('admin'))
    await page.goto('/settings/account')
    const first = await box(page, 'Account')
    const menu = page.getByRole('navigation', { name: 'Settings' })
    // Through the menu, as people switch. Appearance is long, most are short.
    for (const p of settings.pages) {
      await menu.getByRole('link', { name: p.label, exact: true }).click()
      await expect(page).toHaveURL(new RegExp(`${p.to}$`))
      expect.soft(await box(page, p.label), p.id).toEqual(first)
    }
    await menu.getByRole('link', { name: 'Spaces', exact: true }).click()
    await page.getByRole('link', { name: 'Change Orbit' }).click()
    expect.soft(await box(page, 'Orbit'), 'a space').toEqual(first)
  })

// Last: it renames ORB-8, which the tests above read.
test('a long title without spaces stays inside the activity on a phone', async ({ page }, info) => {
  await signIn(page, demo('admin'))
  const api = page.context().request
  const headers = await csrf(page)
  const seen = (await (await api.get('/api/v1/tasks/ORB-8')).json()) as { id: string; etag: string; description: string; type: string; priority: string; labels: string[] | null; acceptance_criteria: string[] | null }
  const title = 'Supercalifragilisticexpialidocious'.repeat(5)
  const changed = await api.put(`/api/v1/tasks/${seen.id}`, {
    headers: { ...headers, 'If-Match': seen.etag },
    data: { title, description: seen.description, type: seen.type, priority: seen.priority, labels: seen.labels ?? [], acceptance_criteria: seen.acceptance_criteria ?? [] },
  })
  expect(changed.ok()).toBeTruthy()
  expect((await api.post(`/api/v1/tasks/${seen.id}/comments`, { headers, data: { body: 'Noted.' } })).ok()).toBeTruthy()
  await page.setViewportSize(phone)
  await page.goto('/activity')
  const link = page.getByRole('main').getByRole('link', { name: new RegExp(title) }).first()
  await expect(link).toBeVisible()
  expect(await sideways(page), 'sideways overflow').toBeLessThanOrEqual(0)
  expect(await link.evaluate((e) => e.getBoundingClientRect().right), 'inside the phone').toBeLessThanOrEqual(phone.width)
  await picture(page, `product-${info.project.name}-activity-phone`)
})
