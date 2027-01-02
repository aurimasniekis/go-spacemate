import { expect, goodPage, picture, signIn, test } from './fixtures'

test.use({ serverName: 'discord-pages' })

const application = '100000000000000001'

// There is no Discord here, so the answer about the connection is made up.
const connection = (change: object) => ({ json: { items: [{ platform: 'discord', state: 'connected', name: '@spacemate', installation: application, error: '', missing: [], since: '2026-01-05T10:00:00Z', ...change }] } })

test('the page about Discord', async ({ page }, info) => {
  await signIn(page)
  await page.goto('/settings/discord')
  await expect(page.getByText('Once it is connected, the link that invites the bot')).toBeVisible()

  await page.route('**/api/v1/chat-connections', (route) => route.fulfill(connection({})))
  await page.goto('/settings/discord')
  await expect(page.getByRole('link', { name: 'Invite the bot to a server' })).toHaveAttribute('href', `https://discord.com/oauth2/authorize?client_id=${application}&scope=bot&permissions=309237746688`)
  await expect(page.getByText(application)).toBeVisible()
  await goodPage(page)
  await picture(page, `discord-${info.project.name}-connected`)

  await page.unroute('**/api/v1/chat-connections')
  await page.route('**/api/v1/chat-connections', (route) => route.fulfill(connection({ missing: ['Message Content Intent'] })))
  await page.goto('/settings/discord')
  await expect(page.getByText('Turn on Message Content Intent under Bot')).toBeVisible()
  await goodPage(page)
  await picture(page, `discord-${info.project.name}-missing`)
})

test('a token that is none is refused', async ({ page }) => {
  await signIn(page)
  await page.goto('/settings/discord')
  await page.getByLabel('Bot token').fill('nonsense')
  await page.getByRole('button', { name: 'Save' }).click()
  await expect(page.getByText(/is not a bot token/)).toBeVisible()
})

test('a Discord channel added by hand is for members at first', async ({ page }, info) => {
  await signIn(page)
  await page.goto('/settings/channels')
  await page.getByRole('button', { name: 'Add a channel' }).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByLabel('Platform').selectOption('telegram')
  await expect(dialog.getByLabel('Topic')).toBeVisible()
  await expect(dialog.getByRole('switch', { name: 'Only members of the space may ask' })).toHaveCount(0)
  await dialog.getByLabel('Platform').selectOption('discord')
  await expect(dialog.getByLabel('Topic')).toHaveCount(0)
  await expect(dialog.getByText('Answer people of other organizations')).toHaveCount(0)
  await expect(dialog.getByRole('switch', { name: 'A reply to SpaceMate counts as a mention' })).not.toBeChecked()
  const members = dialog.getByRole('switch', { name: 'Only members of the space may ask' })
  await expect(members).toBeChecked()
  await dialog.getByLabel('Application ID').fill(application)
  await dialog.getByLabel('Channel ID').fill('200000000000000001')
  await dialog.getByLabel('Name', { exact: true }).fill('#orbit-dev (Acme)')
  await goodPage(page)
  await picture(page, `discord-${info.project.name}-channel`)
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect(dialog).toHaveCount(0)

  // Opened to everybody there, it stays open.
  const change = page.getByRole('button', { name: /#orbit-dev \(Acme\)/ })
  await change.click()
  await expect(members).toBeChecked()
  await members.click()
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect(dialog).toHaveCount(0)
  await change.click()
  await expect(members).not.toBeChecked()
})
