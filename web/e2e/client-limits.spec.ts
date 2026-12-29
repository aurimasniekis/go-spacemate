import { csrf, expect, signIn, test } from './fixtures'

test.use({ serverName: 'client-limits' })

test('a half-typed limit of a token is not sent', async ({ page }) => {
  await signIn(page)
  const res = await page.context().request.post('/api/v1/auth/tokens', { data: { name: 'script' }, headers: await csrf(page) })
  expect(res.status(), await res.text()).toBe(201)
  const sent: unknown[] = []
  page.on('request', (r) => r.method() === 'PUT' && sent.push(r.postDataJSON()))

  await page.goto('/settings/clients')
  await page.getByRole('button', { name: 'Limit' }).click()
  const dialog = page.getByRole('dialog', { name: 'Limit script' })
  const limit = dialog.getByLabel('Questions and proposals in an hour')
  await limit.fill('-')
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect(dialog.getByText('Complete the number, or clear it')).toBeVisible()
  await expect(limit).toBeFocused()

  // A minus is not turned into 0, which would mean "no limit".
  await limit.fill('-5')
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect(dialog.getByText('Enter 0 for no limit, or a larger number.')).toBeVisible()
  await expect(limit).toHaveValue('-5')
  await expect(limit).toBeFocused()

  await limit.fill('60')
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect(dialog).toBeHidden()
  expect(sent).toEqual([expect.objectContaining({ requests_per_hour: 60 })])
})
