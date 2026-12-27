import type { Page } from '@playwright/test'
import { settings } from '../src/settings'
import { demo, expect, picture, signIn, test } from './fixtures'

test.use({
  serverName: 'widths',
  demo: true,
  // The browser hides scrollbars when it has no window. They take room on many
  // desktops, and that is where pages moved.
  launchOptions: [async ({ launchOptions }, use) => use({ ...launchOptions, ignoreDefaultArgs: ['--hide-scrollbars'] }), { scope: 'worker' }],
})

const sizes = [1280, 1440, 2000]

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
    // At 1280 px the pane is narrow and everything is in one column.
    if (width === 1280) expect(d.y, `at ${width} px`).toBeLessThan(t.y)
    else if (width === 2000) expect(d.x, `at ${width} px`).toBeGreaterThan(t.x + 500)
    await picture(page, `product-${info.project.name}-review-${width}`)
  }
})

for (const width of sizes)
  test(`every settings page is as wide as the others at ${width} px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 })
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
