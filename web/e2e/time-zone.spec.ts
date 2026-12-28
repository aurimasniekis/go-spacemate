import { csrf, demo, expect, signIn, test } from './fixtures'

// The browser is in UTC (see playwright.config.ts), the installation is not.
test.use({ serverName: 'time-zone', demo: true })

/** The hour and minute of a moment in a time zone. */
const clock = (iso: string, timeZone: string) => new Intl.DateTimeFormat('en-GB', { timeZone, hour: '2-digit', minute: '2-digit', hourCycle: 'h23' }).format(new Date(iso))

test('times follow the time zone of the general settings, not the browser', async ({ page }) => {
  await signIn(page, demo('admin'))
  const api = page.context().request
  const url = '/api/v1/settings/general'
  const current = await api.get(url)
  const saved = await api.put(url, { headers: { ...(await csrf(page)), 'If-Match': current.headers().etag! }, data: { instance_name: 'Demo', timezone: 'Asia/Tokyo' } })
  expect(saved.status()).toBe(200)

  // Activity says how long ago, and the exact time on hover.
  await page.goto('/activity')
  const time = page.getByRole('main').locator('time').first()
  const at = (await time.getAttribute('datetime'))!
  await time.hover()
  const tip = page.getByRole('tooltip')
  await expect(tip).toContainText(clock(at, 'Asia/Tokyo'))
  // With the comma before the time: minutes and seconds alone could match too.
  await expect(tip).not.toContainText(`, ${clock(at, 'UTC')}`)
})

// Some zones were renamed, and browsers differ in which name they list.
test('a time zone saved under an earlier name is kept and shown as chosen', async ({ page }) => {
  await signIn(page, demo('admin'))
  const api = page.context().request
  const url = '/api/v1/settings/general'
  const current = await api.get(url)
  const saved = await api.put(url, { headers: { ...(await csrf(page)), 'If-Match': current.headers().etag! }, data: { instance_name: 'Demo', timezone: 'Asia/Calcutta' } })
  expect(saved.status()).toBe(200)

  await page.goto('/settings/general')
  const zone = page.getByRole('combobox', { name: 'Time zone' })
  await expect(zone).toHaveValue(/Kolkata/)
  await zone.click()
  await expect(page.getByRole('option', { selected: true })).toContainText('Kolkata')
  // Looking does not change what is stored.
  expect(await (await api.get(url)).json()).toMatchObject({ timezone: 'Asia/Calcutta' })
})
