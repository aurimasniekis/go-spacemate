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
  await expect(tip).not.toContainText(clock(at, 'UTC'))
})
