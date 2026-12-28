import { csrf, demo, expect, signIn, test } from './fixtures'

test.use({ serverName: 'live', demo: true })

test('a change between the first reads of a page and its live connection shows by itself', async ({ page, browser, server }) => {
  const admin = await (await browser.newContext({ baseURL: server.url })).newPage()
  await signIn(admin, demo('admin'))
  await signIn(page, demo('tomas'))
  const spaces = (await (await page.context().request.get('/api/v1/spaces')).json()) as { items: { id: string; slug: string }[] }

  // The page reads its data, and its connection is kept from the server.
  let connect = () => {}
  const held = new Promise<void>((resolve) => (connect = resolve))
  await page.route('**/api/v1/changes*', async (route) => {
    await held
    await route.continue()
  })
  const asked = page.waitForRequest(/\/api\/v1\/changes/)
  await page.goto('/spaces/orbit')
  await asked
  await expect(page.getByRole('link', { name: 'Offline changes are lost after an update' })).toBeVisible()

  const title = 'Proposed before the page listened'
  const res = await admin.context().request.post(`/api/v1/spaces/${spaces.items.find((s) => s.slug === 'orbit')!.id}/tasks`, {
    data: { title, description: '', type: 'bug', priority: 'normal', labels: [], acceptance_criteria: [] },
    headers: await csrf(admin),
  })
  expect(res.ok(), await res.text()).toBe(true)
  await expect(page.getByRole('link', { name: title })).toHaveCount(0)
  connect()

  await expect(page.getByRole('link', { name: title })).toBeVisible()
})
