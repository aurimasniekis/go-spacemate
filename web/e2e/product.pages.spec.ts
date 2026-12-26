import { demo, expect, goodPage, picture, signIn, test } from './fixtures'

test.use({ serverName: 'product-pages', demo: true })

const pages: [name: string, path: string, heading: string | RegExp][] = [
  ['home', '/', 'Home'],
  ['spaces', '/spaces', 'Spaces'],
  ['board', '/spaces/orbit', 'Orbit'],
  ['list', '/spaces/orbit?view=list', 'Orbit'],
  ['drawer', '/spaces/orbit?task=ORB-2', /Offline changes/],
  ['task', '/spaces/orbit/tasks/ORB-2', 'Offline changes are lost after an update'],
  ['task-retrying', '/spaces/orbit/tasks/ORB-4', 'Describe the webhook payloads'],
  ['task-question', '/spaces/orbit/tasks/ORB-6', 'Search finds nothing with umlauts'],
  ['review', '/review', 'Review queue'],
  ['review-open', '/review?task=ORB-8', /Review queue|Share a list/],
  ['conversations', '/conversations', 'Conversations'],
  ['new-conversation', '/conversations?draft=true', /Conversations|What do you want/],
  ['activity', '/activity', 'Activity'],
  ['settings-spaces', '/settings/spaces', 'Spaces'],
  ['settings-channels', '/settings/channels', 'Channels'],
  ['settings-spaceman', '/settings/spaceman', 'SpaceMan'],
  ['settings-assistant', '/settings/assistant', 'Assistant'],
  ['settings-slack', '/settings/slack', 'Slack'],
  ['settings-clients', '/settings/clients', 'Client access'],
]

for (const part of [0, 1, 2])
  test(`the pages with data in them, part ${part + 1}`, async ({ page }, info) => {
    await signIn(page, demo('admin'))
    for (const [name, path, heading] of pages.filter((_, i) => i % 3 === part)) {
      await page.goto(path)
      await expect(page.getByRole('heading', { name: heading }).first()).toBeAttached()
      await expect(page.getByText(/could not be|Something went wrong|There is no such/)).toHaveCount(0)
      await goodPage(page)
      await picture(page, `product-${info.project.name}-${name}`)
    }
  })

test('a thread, a channel and the settings of a space', async ({ page }, info) => {
  await signIn(page, demo('admin'))
  await page.goto('/conversations')
  await page.getByRole('link', { name: /#orbit-dev/ }).first().click()
  await expect(page.getByText('Careful with the separator')).toBeVisible()
  await expect(page.getByText('Read along').first()).toBeVisible()
  await expect(page.getByText('A task was proposed here')).toBeVisible()
  await goodPage(page)
  await picture(page, `product-${info.project.name}-thread`)
  await page.goto('/settings/channels')
  await page.getByRole('button', { name: 'Change #orbit-dev' }).click()
  await goodPage(page)
  await picture(page, `product-${info.project.name}-channel`)
  await page.goto('/settings/spaces')
  await page.getByRole('link', { name: 'Change Orbit' }).click()
  await expect(page.getByRole('heading', { name: 'Members' })).toBeVisible()
  await goodPage(page)
  await picture(page, `product-${info.project.name}-space-settings`)
})
