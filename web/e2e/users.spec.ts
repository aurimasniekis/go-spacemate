import { csrf, expect, signIn, test } from './fixtures'

test.use({ serverName: 'users' })

test('an open user dialog keeps the user it was opened for', async ({ page }) => {
  await signIn(page)
  const api = page.context().request
  const headers = await csrf(page)
  const add = async (username: string, name: string) => {
    const added = await api.post('/api/v1/users', { headers, data: { username, display_name: name, email: `${username}@example.com`, roles: ['viewer'], disabled: false, password: 'e2e-user-password' } })
    expect(added.status()).toBe(201)
    return ((await added.json()) as { id: string }).id
  }
  const first = await add('first', 'First Person')
  const second = await add('second', 'Second Person')
  const read = async (id: string) => (await (await api.get(`/api/v1/users/${id}`)).json()) as { display_name: string; email: string }

  await page.goto('/settings/users')
  let release = () => {}
  const held = new Promise<void>((done) => (release = done))
  await page.route(`**/api/v1/users/${first}`, async (route) => {
    await held
    await route.continue()
  })
  const change = async (name: string) => {
    await page.getByRole('row', { name }).getByRole('button', { name: /actions/i }).click()
    await page.getByRole('menuitem', { name: 'Change' }).click()
  }
  await change('First Person')
  await change('Second Person')
  const dialog = page.getByRole('dialog', { name: 'Change second' })
  await expect(dialog).toBeVisible()

  const answered = page.waitForResponse((r) => r.url().endsWith(`/users/${first}`))
  release()
  await (await answered).finished()
  await page.waitForTimeout(500)
  await expect(dialog).toBeVisible()
  await expect(dialog.getByLabel('E-mail address')).toHaveValue('second@example.com')
  await dialog.getByLabel('Name', { exact: true }).fill('Second Renamed')
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect(page.getByRole('dialog')).toBeHidden()

  expect(await read(second)).toMatchObject({ display_name: 'Second Renamed', email: 'second@example.com' })
  expect(await read(first)).toMatchObject({ display_name: 'First Person', email: 'first@example.com' })
})
