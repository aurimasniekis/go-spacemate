import path from 'node:path'
import type { Page } from '@playwright/test'
import { demo, expect, signIn, test } from './fixtures'

// The pictures of the README and the documentation: "make screenshots".
test.skip(!process.env.SCREENSHOTS, 'only with "make screenshots"')
test.use({ serverName: 'screenshots', demo: true, viewport: { width: 1440, height: 900 }, deviceScaleFactor: 1.5 })
test.describe.configure({ mode: 'default' })

// Everything is shown in both themes: the site has two as well.
for (const theme of ['light', 'dark']) test.describe(theme, () => pictures(theme))

function pictures(theme: string) {
  const shot = async (page: Page, name: string) => {
    await expect(page.locator('[aria-busy="true"]')).toHaveCount(0)
    await page.evaluate(() => Promise.allSettled(document.getAnimations().map((a) => (a.effect?.getTiming().iterations === Infinity ? undefined : a.finished))))
    await page.screenshot({ path: path.join('../docs/public/screenshots', `${name}-${theme}.png`) })
  }
  test.beforeEach(({ page }) => page.addInitScript(([key, mode]) => localStorage.setItem(key!, JSON.stringify({ mode })), ['ts-x-ui.theme', theme]))

  test('as a reviewer', async ({ page }) => {
    await signIn(page, demo('mara'))
    await shot(page, 'home')
    await page.goto('/spaces/orbit')
    await expect(page.getByRole('link', { name: 'Export items as CSV' }).first()).toBeVisible()
    await shot(page, 'board')
    await page.goto('/spaces/orbit?task=ORB-2')
    await expect(page.getByText('Offline changes survive an update').first()).toBeVisible()
    await shot(page, 'task')
    await page.goto('/spaces/orbit/tasks/ORB-2')
    await page.getByRole('img', { name: 'after the update.png' }).scrollIntoViewIfNeeded()
    await shot(page, 'task-files')
    await page.goto('/spaces/orbit/tasks/ORB-1')
    await page.getByRole('button', { name: 'Tell the requester' }).click()
    await expect(page.getByRole('dialog').getByText('The task was not asked for in a chat.')).toBeVisible()
    await shot(page, 'release')
    await page.goto('/review?task=ORB-10')
    await expect(page.getByText('Which separator').first()).toBeVisible()
    await shot(page, 'review')
    await page.getByRole('button', { name: 'Approve and send' }).click()
    await expect(page.getByRole('dialog').getByLabel('What SpaceMan gets')).toContainText('Which separator')
    await shot(page, 'approve')
    await page.goto('/conversations')
    await page.getByRole('link', { name: /#orbit-dev/ }).first().click()
    await expect(page.getByText('Careful with the separator')).toBeVisible()
    await shot(page, 'slack-thread')
  })

  test('as a member', async ({ page }) => {
    await signIn(page, demo('tomas'))
    await page.goto('/conversations')
    await page.getByRole('link', { name: /Can I export/ }).click()
    await expect(page.getByText(/CSV is not supported/).first()).toBeVisible()
    await page.getByText('How it was answered').click()
    await shot(page, 'chat')
  })

  test('as an administrator', async ({ page }) => {
    await signIn(page, demo('admin'))
    await page.goto('/settings/spaces')
    await expect(page.getByText('Atlas').first()).toBeVisible()
    await shot(page, 'settings-spaces')
    await page.goto('/settings/assistant')
    await expect(page.getByText(/requests/).first()).toBeVisible()
    await shot(page, 'settings-assistant')
  })

  test('on a phone', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 })
    await signIn(page, demo('mara'))
    await page.goto('/review?task=ORB-8')
    await expect(page.getByText('A read-only link would do.').first()).toBeVisible()
    await shot(page, 'phone-review')
    await page.goto('/spaces/orbit')
    await expect(page.getByRole('link', { name: 'Export items as CSV' }).first()).toBeVisible()
    await shot(page, 'phone-board')
    await page.goto('/')
    await expect(page.getByRole('heading', { name: 'Home' }).first()).toBeVisible()
    await shot(page, 'phone-home')
  })
}
