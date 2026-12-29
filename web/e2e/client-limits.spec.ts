import { csrf, expect, signIn, test } from './fixtures'

test.use({ serverName: 'client-limits' })

test('a limit of a token that is no whole number in reach is not sent', async ({ page }) => {
  await signIn(page)
  const res = await page.context().request.post('/api/v1/auth/tokens', { data: { name: 'script' }, headers: await csrf(page) })
  expect(res.status(), await res.text()).toBe(201)
  const sent: unknown[] = []
  page.on('request', (r) => r.method() === 'PUT' && sent.push(r.postDataJSON()))

  await page.goto('/settings/clients')
  await page.getByRole('button', { name: 'Limit' }).click()
  const dialog = page.getByRole('dialog', { name: 'Limit script' })
  const limit = dialog.getByLabel('Questions and proposals in an hour')
  // Nothing is sent that was not written.
  for (const [written, why] of [
    ['-', 'Enter 0 for no limit, or a larger number.'],
    ['1.5', 'Enter a whole number, or 0 for no limit.'],
    ['100001', 'Enter 100,000 or less.'],
  ] as const) {
    await limit.fill(written)
    await dialog.getByRole('button', { name: 'Save' }).click()
    await expect(dialog.getByText(why)).toBeVisible()
    await expect(limit).toHaveValue(written)
    await expect(limit).toBeFocused()
  }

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

  // Empty is no limit, as the hint says.
  await page.getByRole('button', { name: 'Limit' }).click()
  await expect(dialog.getByText('0 or empty: no limit')).toBeVisible()
  await limit.fill('')
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect(dialog).toBeHidden()
  expect(sent[1]).toEqual(expect.objectContaining({ requests_per_hour: 0 }))
})
