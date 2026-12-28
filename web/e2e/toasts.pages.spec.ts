import { demo, expect, picture, signIn, test } from './fixtures'

test.use({ serverName: 'toasts', demo: true })

test('a toast is above an open dialog, and pressing it leaves the dialog alone', async ({ page }, info) => {
  await signIn(page, demo('tomas'))
  await page.goto('/spaces/orbit')

  // A proposal that is still on its way when the next one is being written.
  let send = () => {}
  const held = new Promise<void>((resolve) => (send = resolve))
  await page.route(/\/api\/v1\/spaces\/[^/]+\/tasks$/, async (route) => {
    if (route.request().method() === 'POST') await held
    await route.continue()
  })
  const open = async (title: string) => {
    await page.getByRole('button', { name: 'New task' }).click()
    const dialog = page.getByRole('dialog', { name: 'New task' })
    await dialog.getByLabel('Title').fill(title)
    return dialog
  }
  const first = await open('Sent first')
  await first.getByRole('button', { name: 'Propose' }).click()
  await first.getByRole('button', { name: 'Cancel' }).click()
  await expect(first).toBeHidden()
  const dialog = await open('Still being written')
  send()

  const toast = page.locator('[data-sonner-toast]').filter({ hasText: /ORB-\d+ waits for review/ })
  await expect(toast).toBeVisible()
  // At the top, away from the dialog's buttons, and nothing lies over it.
  await expect
    .poll(() => toast.evaluate((t) => {
      const box = t.getBoundingClientRect()
      const at = document.elementFromPoint(box.x + box.width / 2, box.y + box.height / 2)
      return t.contains(at) && box.bottom < window.innerHeight / 2
    }))
    .toBe(true)
  await picture(page, `toast-${info.project.name}-above-dialog`)
  await toast.click()
  await expect(dialog).toBeVisible()
  await expect(dialog.getByLabel('Title')).toHaveValue('Still being written')
})
