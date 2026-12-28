import type { Page } from '@playwright/test'
import { settings } from '../src/settings'
import { csrf, demo, expect, picture, signIn, test } from './fixtures'

test.use({
  serverName: 'widths',
  demo: true,
  // The browser hides scrollbars when it has no window. They take room on many
  // desktops, and that is where pages moved.
  launchOptions: [async ({ launchOptions }, use) => use({ ...launchOptions, ignoreDefaultArgs: ['--hide-scrollbars'] }), { scope: 'worker' }],
})

const sizes = [1280, 1440, 2000]
const phone = { width: 390, height: 844 }

/** Where the content of a settings page begins, and how wide it is. */
async function box(page: Page, title: string) {
  const h1 = page.getByRole('main').getByRole('heading', { level: 1, name: title, exact: true })
  await expect(h1).toBeVisible()
  await expect(page.locator('[aria-busy="true"]')).toHaveCount(0)
  return h1.evaluate((e) => {
    const r = e.closest('[data-part=content]')!.getBoundingClientRect()
    return { left: r.left, width: r.width }
  })
}

/** Waits for this many frames to be drawn. */
const frames = (page: Page, count: number) =>
  page.evaluate(
    (n) =>
      new Promise<void>((done) => {
        const next = () => (n-- > 0 ? requestAnimationFrame(next) : done())
        next()
      }),
    count,
  )

/**
 * Notes in every frame where the elements are, by selector, as what is behind a
 * dialog is hidden from roles. The returned function stops, and gives each
 * different answer once.
 */
async function record(page: Page, selectors: string[]) {
  const seen = await page.evaluateHandle((selectors) => {
    const state = { places: new Set<string>(), on: true }
    const note = () => {
      if (!state.on) return
      const boxes = selectors.map((s) => document.querySelector(s)!.getBoundingClientRect())
      state.places.add(JSON.stringify(boxes.map((b) => [b.left, b.width])))
      requestAnimationFrame(note)
    }
    note()
    return state
  }, selectors)
  return () =>
    seen.evaluate((state) => {
      state.on = false
      return [...state.places]
    })
}

/** How far the page is wider than its window. Zero or less means no sideways scrolling. */
const sideways = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)

/** The fields of a task that the tests change. */
type Fields = { title: string; description: string; type: string; priority: string; labels: string[] | null; acceptance_criteria: string[] | null }

/**
 * Changes ORB-8 and returns what puts it back. The tests of a file share one
 * server, so each one restores what it changed: none depends on another, or on
 * the order they run in.
 */
async function changeOrb8(page: Page, change: Partial<Fields>): Promise<() => Promise<void>> {
  const api = page.context().request
  const headers = await csrf(page)
  const read = async () => (await (await api.get('/api/v1/tasks/ORB-8')).json()) as Fields & { id: string; etag: string }
  const save = async (f: Fields) => {
    const now = await read()
    const changed = await api.put(`/api/v1/tasks/${now.id}`, {
      headers: { ...headers, 'If-Match': now.etag },
      data: { title: f.title, description: f.description, type: f.type, priority: f.priority, labels: f.labels ?? [], acceptance_criteria: f.acceptance_criteria ?? [] },
    })
    expect(changed.ok()).toBeTruthy()
  }
  const { title, description, type, priority, labels, acceptance_criteria } = await read()
  const original = { title, description, type, priority, labels, acceptance_criteria }
  await save({ ...original, ...change })
  return () => save(original)
}

/** Runs body with ORB-8 changed, and puts it back afterwards even when the body fails. */
async function withOrb8(page: Page, change: Partial<Fields>, body: () => Promise<void>) {
  const restore = await changeOrb8(page, change)
  try {
    await body()
  } finally {
    await restore()
  }
}

test('the activity is as wide as its header', async ({ page }, info) => {
  await signIn(page, demo('admin'))
  await page.goto('/activity')
  const entry = page.getByRole('main').getByRole('listitem').first()
  await expect(entry).toBeVisible()
  for (const width of sizes) {
    await page.setViewportSize({ width, height: 1000 })
    const right = (e: Element) => e.getBoundingClientRect().right
    expect(await entry.evaluate(right), `at ${width} px`).toBeCloseTo(await page.getByRole('main').locator('header').evaluate(right), 0)
    await picture(page, `product-${info.project.name}-activity-${width}`)
  }
})

test('the review queue puts the details beside the text when there is room', async ({ page }, info) => {
  await signIn(page, demo('admin'))
  await page.goto('/review?task=ORB-8')
  const details = page.getByRole('heading', { name: 'Details' })
  const discussion = page.getByRole('heading', { name: 'Discussion and history' })
  await expect(discussion).toBeVisible()
  for (const width of sizes) {
    await page.setViewportSize({ width, height: 1000 })
    const [d, t] = [(await details.boundingBox())!, (await discussion.boundingBox())!]
    // Up to 1440 px the detail pane is too narrow for two columns.
    if (width < 2000) expect(d.y, `at ${width} px`).toBeLessThan(t.y)
    else expect(d.x, `at ${width} px`).toBeGreaterThan(t.x + 500)
    await picture(page, `product-${info.project.name}-review-${width}`)
  }
})

// A long word must not push the details: they keep their place beside the text.
test('a long word in a comment stays clear of the details, and nothing scrolls sideways on a phone', async ({ page }, info) => {
  await signIn(page, demo('admin'))
  await page.setViewportSize({ width: 2000, height: 1000 })
  await page.goto('/review?task=ORB-8')
  const word = 'Unbroken'.repeat(24)
  await page.getByRole('textbox', { name: 'Comment' }).fill(word)
  await page.getByRole('button', { name: 'Comment', exact: true }).click()
  const text = page.getByRole('main').getByText(word).first()
  await expect(text).toBeVisible()
  // The details do not grow with the text, so the text must end before they begin.
  const [t, d] = [(await text.boundingBox())!, (await page.getByRole('heading', { name: 'Details' }).boundingBox())!]
  expect(t.x + t.width, 'past the details').toBeLessThanOrEqual(d.x)
  await picture(page, `product-${info.project.name}-review-long-word`)
  await page.setViewportSize(phone)
  await expect(text).toBeVisible()
  expect(await sideways(page), 'sideways overflow on a phone').toBeLessThanOrEqual(0)
})

// The same for the description, which is the rest of the task body.
test('a long word in the description stays clear of the details', async ({ page }) => {
  await signIn(page, demo('admin'))
  const word = 'Unbroken'.repeat(24)
  await withOrb8(page, { description: word }, async () => {
    await page.setViewportSize({ width: 2000, height: 1000 })
    await page.goto('/review?task=ORB-8')
    const text = page.getByRole('main').getByText(word).first()
    await expect(text).toBeVisible()
    const [t, d] = [(await text.boundingBox())!, (await page.getByRole('heading', { name: 'Details' }).boundingBox())!]
    expect(t.x + t.width, 'past the details').toBeLessThanOrEqual(d.x)
  })
})

for (const width of sizes)
  test(`every settings page is as wide as the others at ${width} px`, async ({ page }) => {
    // A window in which most admin pages end above its bottom and Appearance
    // does not: a scrollbar that only long pages had would move the centred
    // content. ts-x-ui gives every page one, so they stay where they are.
    await page.setViewportSize({ width, height: 1400 })
    await signIn(page, demo('admin'))
    await page.goto('/settings/account')
    const first = await box(page, 'Account')
    const menu = page.getByRole('navigation', { name: 'Settings' })
    // Through the menu, as people switch. Appearance is long, most are short.
    for (const p of settings.pages) {
      await menu.getByRole('link', { name: p.label, exact: true }).click()
      await expect(page).toHaveURL(new RegExp(`${p.to}$`))
      expect.soft(await box(page, p.label), p.id).toEqual(first)
    }
    await menu.getByRole('link', { name: 'Spaces', exact: true }).click()
    await page.getByRole('link', { name: 'Change Orbit' }).click()
    expect.soft(await box(page, 'Orbit'), 'a space').toEqual(first)
  })

// Opening a dialog locks scrolling, which must not take the scrollbar's room away.
for (const width of sizes)
  test(`nothing moves when a dialog opens over the settings at ${width} px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 1400 })
    await signIn(page, demo('admin'))
    await page.goto('/settings/users')
    await box(page, 'Users')
    // Every frame counts: a jump that is over a moment later is still seen.
    const stop = await record(page, ['nav[aria-label="Settings"]', 'main h1'])
    await page.getByRole('button', { name: 'New user' }).click()
    const dialog = page.getByRole('dialog')
    await expect(dialog).toBeVisible()
    await frames(page, 10)
    await dialog.getByRole('button', { name: 'Cancel' }).click()
    await expect(dialog).toBeHidden()
    await frames(page, 10)
    expect(await stop(), 'places the page was in').toHaveLength(1)
  })

// Phone: a long word in the title of the review page must wrap inside the phone.
test('a long title without spaces stays on the phone, on the review page', async ({ page }) => {
  await signIn(page, demo('admin'))
  const title = 'Supercalifragilisticexpialidocious'.repeat(5)
  await withOrb8(page, { title }, async () => {
    await page.setViewportSize(phone)
    await page.goto('/review?task=ORB-8')
    const heading = page.getByRole('heading', { level: 2, name: title, exact: true })
    await expect(heading).toBeVisible()
    expect(await sideways(page), 'sideways overflow').toBeLessThanOrEqual(0)
    expect(await heading.evaluate((e) => e.getBoundingClientRect().right), 'inside the phone').toBeLessThanOrEqual(phone.width)
  })
})

// Phone: the title of the task page wraps too, and is not cut off.
test('a long title without spaces is shown in full on the task page, on a phone', async ({ page }) => {
  await signIn(page, demo('admin'))
  const title = 'Supercalifragilisticexpialidocious'.repeat(5)
  await withOrb8(page, { title }, async () => {
    await page.setViewportSize(phone)
    await page.goto('/spaces/orbit/tasks/ORB-8')
    const heading = page.locator('span.whitespace-normal', { hasText: title }).first()
    await expect(heading).toBeVisible()
    expect(await sideways(page), 'sideways overflow').toBeLessThanOrEqual(0)
    expect(await heading.evaluate((e) => e.getBoundingClientRect().right), 'inside the phone').toBeLessThanOrEqual(phone.width)
  })
})

// Phone: a long word in "Done when" wraps on both pages that show it.
test('a long word in "Done when" stays inside the phone, on both task pages', async ({ page }) => {
  await signIn(page, demo('admin'))
  const criterion = 'Unbroken'.repeat(24)
  await withOrb8(page, { acceptance_criteria: [criterion] }, async () => {
    await page.setViewportSize(phone)
    for (const url of ['/review?task=ORB-8', '/spaces/orbit/tasks/ORB-8']) {
      await page.goto(url)
      const item = page.locator('li', { hasText: criterion }).first()
      await expect(item).toBeVisible()
      expect(await sideways(page), `sideways overflow of ${url}`).toBeLessThanOrEqual(0)
      expect(await item.evaluate((e) => e.getBoundingClientRect().right), `inside the phone on ${url}`).toBeLessThanOrEqual(phone.width)
    }
  })
})

// Phone: the list of similar tasks cuts its titles off and does not widen the page.
test('long titles of similar tasks are cut off inside the phone, on both task pages', async ({ page }) => {
  await signIn(page, demo('admin'))
  const api = page.context().request
  const headers = await csrf(page)
  const title = 'Show the delivery state of every exported report on the dashboard so that reviewers can see which files are still waiting'
  await withOrb8(page, { title }, async () => {
    const { space_id } = (await (await api.get('/api/v1/tasks/ORB-8')).json()) as { space_id: string }
    const added = await api.post(`/api/v1/spaces/${space_id}/tasks`, { headers, data: { title: `${title} again`, description: '', type: 'feature', priority: 'normal', labels: [], acceptance_criteria: [] } })
    expect(added.ok()).toBeTruthy()
    const other = (await added.json()) as { id: string; key: string }
    try {
      await page.setViewportSize(phone)
      for (const url of ['/review?task=ORB-8', '/spaces/orbit/tasks/ORB-8']) {
        await page.goto(url)
        const link = page.getByRole('main').getByRole('listitem').getByRole('link', { name: new RegExp(`^${other.key} ${title}`) })
        await expect(link).toBeVisible()
        expect(await sideways(page), `sideways overflow of ${url}`).toBeLessThanOrEqual(0)
        expect(await link.evaluate((e) => e.getBoundingClientRect().right), `inside the phone on ${url}`).toBeLessThanOrEqual(phone.width)
      }
    } finally {
      // Withdrawn tasks are not offered as similar, so later tests do not see it.
      expect((await api.post(`/api/v1/tasks/${other.id}/withdraw`, { headers })).ok()).toBeTruthy()
    }
  })
})

// Phone: the approval dialog shows the title as SpaceMan gets it, and wraps it.
test('a long title without spaces does not widen the approval dialog on a phone', async ({ page }) => {
  await signIn(page, demo('admin'))
  const title = 'Supercalifragilisticexpialidocious'.repeat(5)
  await withOrb8(page, { title }, async () => {
    await page.setViewportSize(phone)
    await page.goto('/review?task=ORB-8')
    await page.getByRole('button', { name: 'Approve and send' }).click()
    const dialog = page.getByRole('dialog')
    await expect(dialog.getByRole('region', { name: 'What SpaceMan gets' }).getByText(title, { exact: true })).toBeVisible()
    // The dialog scrolls inside, so look at it and at every box in it.
    const wider = await dialog.evaluate((d) =>
      [d, ...d.querySelectorAll('*')].filter((e) => ['auto', 'scroll'].includes(getComputedStyle(e).overflowX) || e === d).map((e) => e.scrollWidth - e.clientWidth),
    )
    expect(Math.max(...wider), 'sideways overflow of the dialog').toBeLessThanOrEqual(0)
  })
})

// Phone: the other decisions show the title under their own, and wrap it too.
test('a long title without spaces is shown in full in the reject dialog, on a phone', async ({ page }) => {
  await signIn(page, demo('admin'))
  const title = 'Supercalifragilisticexpialidocious'.repeat(5)
  await withOrb8(page, { title }, async () => {
    await page.setViewportSize(phone)
    await page.goto('/review?task=ORB-8')
    await page.getByRole('button', { name: 'Reject', exact: true }).click()
    const dialog = page.getByRole('dialog')
    const text = dialog.getByText(title, { exact: true })
    await expect(text).toBeVisible()
    const [t, d] = [(await text.boundingBox())!, (await dialog.boundingBox())!]
    expect(t.x + t.width, 'inside the dialog').toBeLessThanOrEqual(d.x + d.width)
    expect(await text.evaluate((e) => e.scrollWidth - e.clientWidth), 'cut off').toBeLessThanOrEqual(0)
  })
})

test('a long title without spaces stays inside the activity on a phone', async ({ page }, info) => {
  await signIn(page, demo('admin'))
  const api = page.context().request
  const headers = await csrf(page)
  const title = 'Supercalifragilisticexpialidocious'.repeat(5)
  await withOrb8(page, { title }, async () => {
    expect((await api.post(`/api/v1/tasks/${(await (await api.get('/api/v1/tasks/ORB-8')).json()).id}/comments`, { headers, data: { body: 'Noted.' } })).ok()).toBeTruthy()
    await page.setViewportSize(phone)
    await page.goto('/activity')
    const link = page.getByRole('main').getByRole('link', { name: new RegExp(title) }).first()
    await expect(link).toBeVisible()
    expect(await sideways(page), 'sideways overflow').toBeLessThanOrEqual(0)
    expect(await link.evaluate((e) => e.getBoundingClientRect().right), 'inside the phone').toBeLessThanOrEqual(phone.width)
    await picture(page, `product-${info.project.name}-activity-phone`)
  })
})
