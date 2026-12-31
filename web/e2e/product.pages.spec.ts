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
  ['settings-discord', '/settings/discord', 'Discord'],
  ['settings-files', '/settings/files', 'Files'],
  ['settings-retention', '/settings/retention', 'Retention'],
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

test("a question to the project's space, waiting and answered", async ({ page }, info) => {
  await signIn(page, demo('tomas'))
  for (const [name, title, shows] of [
    ['space-answer', /how long offline changes are kept/, "From the project's space"],
    ['space-waiting', /whether we can schedule an export/, "Waiting for the project's space"],
  ] as const) {
    await page.goto('/conversations')
    await page.getByRole('link', { name: title }).click()
    await expect(page.getByRole('log').getByText(shows, { exact: true }).first()).toBeVisible()
    await goodPage(page)
    await picture(page, `product-${info.project.name}-${name}`)
  }
})

// The demo has no question that waits for a member or for a check in SpaceMan:
// the server's answer is changed on the way.
test("the line of a question that waits for a member, or for a check in SpaceMan", async ({ page }, info) => {
  await signIn(page, demo('tomas'))
  for (const [name, change, title, also] of [
    ['space-approval', { state: 'approval' }, 'Waiting for a member of the space to allow a question', ''],
    ['space-held', { held: true }, "Waiting for the project's space", 'Somebody checks the answer first.'],
  ] as const) {
    await page.route('**/api/v1/conversations/*', async (route) => {
      const response = await route.fetch()
      const json = (await response.json()) as { question?: object }
      if (json.question) Object.assign(json.question, change)
      await route.fulfill({ response, json })
    })
    await page.goto('/conversations')
    await page.getByRole('link', { name: /whether we can schedule an export/ }).click()
    const line = page.getByRole('listitem', { name: title })
    await expect(line.getByRole('status')).toHaveText(title)
    await expect(line).toContainText('Can an export be scheduled to run every week?')
    await expect(line).toContainText(also)
    await goodPage(page)
    await picture(page, `product-${info.project.name}-${name}`)
    await page.unrouteAll({ behavior: 'wait' })
  }
})

test("the settings say whether the token may ask a project's space", async ({ page }, info) => {
  await signIn(page, demo('admin'))
  await page.goto('/settings/spaceman')
  await expect(page.getByText('The token may ask')).toHaveCount(2)
  await expect(page.getByText(/Last question: asked, no answer yet/)).toBeVisible()
  await goodPage(page)
  await picture(page, `product-${info.project.name}-space-asking`)
  await page.getByText('Token for asking', { exact: true }).scrollIntoViewIfNeeded()
  await expect(page.getByText('1 question waits for an answer')).toBeVisible()
  await picture(page, `product-${info.project.name}-space-token`)
  await page.goto('/settings/assistant')
  await page.getByLabel('Members can allow the questions of others').scrollIntoViewIfNeeded()
  await picture(page, `product-${info.project.name}-space-limits`)
})

test('a board uses the whole screen', async ({ page, isMobile }, info) => {
  test.skip(isMobile, 'a phone shows one column at a time')
  await page.setViewportSize({ width: 1920, height: 1000 })
  await signIn(page, demo('admin'))
  await page.goto('/spaces/orbit')
  const board = page.getByRole('region', { name: 'Tasks' })
  await expect(board).toBeVisible()
  expect(await board.evaluate((e) => e.scrollWidth - e.clientWidth)).toBeLessThanOrEqual(0)
  expect(await board.evaluate((e) => window.innerWidth - e.getBoundingClientRect().right)).toBeLessThan(80)
  await picture(page, `product-${info.project.name}-board-wide`)
  // At the size of a laptop, too.
  await page.setViewportSize({ width: 1440, height: 900 })
  expect(await board.evaluate((e) => e.scrollWidth - e.clientWidth)).toBeLessThanOrEqual(0)
  // Nothing hangs out of a column.
  expect(await board.locator('section').evaluateAll((l) => l.filter((e) => [...e.querySelectorAll('*:not(.sr-only)')].some((c) => c.getBoundingClientRect().right > e.getBoundingClientRect().right + 1)).length)).toBe(0)
  await picture(page, `product-${info.project.name}-board-laptop`)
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
