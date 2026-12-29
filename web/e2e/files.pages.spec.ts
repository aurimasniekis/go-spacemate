import type { Locator } from '@playwright/test'
import { demo, expect, goodPage, picture, signIn, test } from './fixtures'

test.use({ serverName: 'files', demo: true })

const text = (name: string, content: string) => ({ name, mimeType: 'text/plain', buffer: Buffer.from(content) })

/** Seen: inside what scrolls and the window, and not under the bar of a phone. */
async function seen(what: Locator) {
  await expect(what).toBeInViewport({ ratio: 1 })
  await expect.poll(() => what.evaluate((e) => ((r) => e.contains(document.elementFromPoint(r.x + 2, r.y + r.height / 2)))(e.getClientRects()[0]!))).toBe(true)
}

const broken = { status: 400, contentType: 'application/problem+json', body: JSON.stringify({ title: 'Bad Request', status: 400, code: 'invalid', detail: 'the upload broke off; try again' }) }

test('why Send is off is seen, whatever the list shows', async ({ page }, info) => {
  await signIn(page, demo('tomas'))
  await page.goto('/conversations?draft=true')
  const message = page.getByRole('textbox', { name: 'Message' })
  const send = page.getByRole('button', { name: 'Send' })
  const chooser = page.locator('input[type=file][multiple]')
  const list = page.locator('form').getByRole('list', { name: 'Files' })
  await page.route('**/api/v1/files', (route) => (route.request().postData()?.includes('quarterly') ? route.fulfill(broken) : route.continue()))
  await message.fill('Here are the numbers')
  await expect(page.locator('button', { hasText: 'Add files' })).toBeVisible()
  const long = 'quarterly-' + 'numbers-of-every-office-'.repeat(6) + 'final.csv'
  await chooser.setInputFiles([text('one.txt', '1'), text('two.txt', '2'), text('three.txt', '3'), text(long, 'x')])
  const why = page.locator('form').getByRole('status').filter({ hasText: 'was not uploaded' })
  await expect(why).toContainText('“quarterly-')
  await expect(why).toContainText('final.csv”')
  await expect(list.getByText('Done')).toHaveCount(3)
  await seen(why)
  await seen(list.getByRole('alert'))
  await seen(list.getByRole('button', { name: /^Try quarterly/ }))
  await seen(message)
  await expect(send).toBeDisabled()
  await goodPage(page)
  await picture(page, `files-failed-${info.project.name}`)

  await list.getByRole('button', { name: /^Remove quarterly/ }).click()
  await chooser.setInputFiles(Array.from({ length: 8 }, (_, i) => text(`more-${i}.txt`, 'm')))
  await expect(list.getByText('Done')).toHaveCount(11)
  const most = page.getByText('A message may have at most 10 files. Remove some.')
  await seen(most)
  await seen(message)
  await expect(send).toBeDisabled()
  await picture(page, `files-too-many-${info.project.name}`)
})

test('a lost answer does not send a message twice', async ({ page }) => {
  await signIn(page, demo('tomas'))
  await page.goto('/conversations?draft=true')
  const message = page.getByRole('textbox', { name: 'Message' })
  const send = page.getByRole('button', { name: 'Send' })
  const chooser = page.locator('input[type=file]').first()
  const list = page.locator('form').getByRole('list', { name: 'Files' })
  const log = page.getByRole('log', { name: 'Discussion' })
  // The server takes the message; the browser never hears of it.
  let lose = true
  await page.route(/\/api\/v1\/conversations(\/[^/]+\/messages)?$/, async (route) => {
    if (!lose || route.request().method() !== 'POST') return route.fallback()
    await route.fetch()
    return route.fulfill(broken)
  })
  const add = async (words: string, name: string) => {
    await message.fill(words)
    await expect(page.locator('button', { hasText: 'Add files' })).toBeVisible()
    await chooser.setInputFiles([text(name, name)])
    await expect(list.getByText('Done')).toHaveCount(1)
  }
  await add('Lost on the way', 'lost.txt')
  await send.click()
  await expect(page.getByText('The question was not sent')).toBeVisible()
  // Other words are another message, and the file went with the first one.
  lose = false
  await message.fill('Lost on the way?')
  await send.click()
  await expect(page.getByText(/“lost.txt” was sent already, so your message may have arrived/)).toBeVisible()
  await message.fill('Lost on the way')
  await send.click()
  await expect(page).toHaveURL(/conversations\/cnv_/)
  await expect(log.getByRole('link', { name: 'lost.txt' })).toHaveCount(1)

  lose = true
  await add('And this one', 'again.txt')
  await send.click()
  // The conversation is loaded again, so what arrived is there to be seen.
  await expect(log.getByRole('link', { name: 'again.txt' })).toBeVisible()
  await expect(list.getByText('Done')).toHaveCount(1)
  lose = false
  // Enter, not the button: the note about the error may lie over it.
  await message.press('Enter')
  await expect(list).toHaveCount(0)
  await expect(log.getByRole('link', { name: 'again.txt' })).toHaveCount(1)

  // A file that expired is named.
  await add('Too late', 'old.txt')
  await page.route(/\/messages$/, (route) =>
    route.fulfill({ status: 422, contentType: 'application/problem+json', body: JSON.stringify({ title: 'Unprocessable Entity', status: 422, code: 'validation_failed', detail: 'a file is not there', errors: [{ field: 'body.file_ids[0]', message: 'not_there' }] }) }),
  )
  await message.press('Enter')
  await expect(page.getByText('“old.txt” is not there any more. Remove it and add it again.')).toBeVisible()
})

test('a picture that does not load is tried again, then offered as a download', async ({ page }) => {
  await signIn(page, demo('tomas'))
  const screen = await page.screenshot()
  await page.goto('/conversations?draft=true')
  await page.getByRole('textbox', { name: 'Message' }).fill('A picture')
  await expect(page.locator('button', { hasText: 'Add files' })).toBeVisible()
  await page.locator('input[type=file]').first().setInputFiles([{ name: 'screen.png', mimeType: 'image/png', buffer: screen }])
  let asked = 0
  let gone = true
  await page.route(/preview=true/, (route) => (gone ? (asked++, route.fulfill({ status: 404 })) : route.continue()))
  await page.clock.install()
  await page.getByRole('button', { name: 'Send' }).click()
  await expect(page).toHaveURL(/conversations\/cnv_/)
  const log = page.getByRole('log', { name: 'Discussion' })
  const img = log.getByRole('img', { name: 'screen.png' })
  // Each wait starts when the browser has seen the failure, which no request
  // count tells: the clock moves on until the last try is over.
  await expect.poll(() => page.clock.fastForward(10_000).then(() => log.getByText('screen.png could not be loaded.').isVisible())).toBe(true)
  await expect(log.getByRole('link', { name: 'Download' })).toBeVisible()
  expect(asked).toBe(3)
  await goodPage(page)
  gone = false
  await log.getByRole('button', { name: 'Try again' }).click()
  // Not lost with the button, where the next keys would be shortcuts.
  await expect(log.getByRole('button', { name: 'Show screen.png' })).toBeFocused()
  await expect.poll(() => img.evaluate((i: HTMLImageElement) => i.complete && i.naturalWidth > 0)).toBe(true)
  await expect(img).toHaveAttribute('loading', 'lazy')
})

test('a tiny picture keeps its place when it does not load', async ({ page }) => {
  await signIn(page, demo('tomas'))
  const dot = await page.screenshot({ clip: { x: 0, y: 0, width: 1, height: 1 }, scale: 'css' })
  await page.goto('/conversations?draft=true')
  await page.getByRole('textbox', { name: 'Message' }).fill('A dot')
  await page.locator('input[type=file][multiple]').setInputFiles([{ name: 'dot.png', mimeType: 'image/png', buffer: dot }])
  let gone = true
  await page.route(/preview=true/, (route) => (gone ? route.fulfill({ status: 404 }) : route.continue()))
  await page.clock.install()
  await page.getByRole('button', { name: 'Send' }).click()
  await expect(page).toHaveURL(/conversations\/cnv_/)
  const place = page.getByRole('list', { name: 'Pictures' }).getByRole('listitem')
  const size = async () => ((b) => [b.width, b.height])((await place.boundingBox())!)
  const img = place.getByRole('img', { name: 'dot.png' })
  await expect.poll(() => img.evaluate((i: HTMLImageElement) => i.complete)).toBe(true)
  const waiting = await size()
  await expect.poll(() => page.clock.fastForward(10_000).then(() => place.getByText('dot.png could not be loaded.').isVisible())).toBe(true)
  expect(await size()).toEqual(waiting)
  gone = false
  await place.getByRole('button', { name: 'Try again' }).click()
  await expect.poll(() => img.evaluate((i: HTMLImageElement) => i.complete && i.naturalWidth > 0)).toBe(true)
  expect(await size()).toEqual(waiting)
})

test('the newest message and the box are both seen, however long the conversation', async ({ page }, info) => {
  await signIn(page, demo('tomas'))
  await page.goto('/conversations?draft=true')
  const message = page.getByRole('textbox', { name: 'Message' })
  const log = page.getByRole('log', { name: 'Discussion' })
  // What the demo says to what it has no answer for.
  const answers = log.getByText('answers with the Claude Code of this computer')
  await message.fill(Array.from({ length: 30 }, (_, i) => `line ${i}`).join('\n\n'))
  await message.press('Enter')
  await expect(page).toHaveURL(/conversations\/cnv_/)
  await expect(answers).toHaveCount(1)
  await seen(answers.last())
  await seen(message)
  // Opened again.
  await page.reload()
  await expect(answers).toHaveCount(1)
  await seen(answers.last())
  await seen(message)
  // And after sending in it.
  await message.fill('One more')
  await message.press('Enter')
  await expect(answers).toHaveCount(2)
  await seen(answers.last())
  await seen(message)
  await picture(page, `files-long-thread-${info.project.name}`)
})

test('the box is seen in a very small window with a file that failed', async ({ page }, info) => {
  await signIn(page, demo('tomas'))
  await page.route('**/api/v1/files', (route) => route.fulfill(broken))
  await page.goto('/conversations?draft=true')
  const message = page.getByRole('textbox', { name: 'Message' })
  await message.fill('A question')
  await message.press('Enter')
  await expect(page).toHaveURL(/conversations\/cnv_/)
  const long = 'quarterly-' + 'numbers-of-every-office-'.repeat(6) + 'final.csv'
  await page.locator('input[type=file][multiple]').setInputFiles([text(long, 'x')])
  await expect(page.locator('form').getByRole('status').filter({ hasText: 'was not uploaded' })).toBeVisible()
  // The window gets low afterwards, as when a keyboard opens, and then the text
  // gets longer.
  await page.setViewportSize({ width: 320, height: 300 })
  await message.fill('Here are the numbers')
  await picture(page, `files-small-window-${info.project.name}`)
  await seen(message)
  // Off, so nothing can be asked what is in front of it: the box beside it was.
  await expect(page.getByRole('button', { name: 'Send' })).toBeInViewport({ ratio: 1 })
  await goodPage(page)
  // Lower still, as at 400% zoom: what does not fit is scrolled to.
  await page.setViewportSize({ width: 320, height: 280 })
  await message.fill('Here are the numbers\nof every office\nfor the last quarter\nand the one before')
  const send = page.getByRole('button', { name: 'Send' })
  await send.scrollIntoViewIfNeeded()
  await expect(send).toBeInViewport({ ratio: 1 })
  // It is off, so what is in front of its place is asked: nothing but its form.
  expect(await send.evaluate((e) => ((r) => !!document.elementFromPoint(r.x + r.width / 2, r.bottom - 2)?.closest('form'))(e.getBoundingClientRect()))).toBe(true)
  await goodPage(page)
})

test('a closed conversation can be opened in a very small window', async ({ page }) => {
  await signIn(page, demo('tomas'))
  const list = (await (await page.request.get('/api/v1/conversations')).json()) as { items: { id: string; private: boolean }[] }
  const { id } = list.items.find((c) => c.private)!
  await page.context().clearCookies()
  await signIn(page, demo('admin'))
  await page.setViewportSize({ width: 320, height: 280 })
  await page.goto(`/conversations/${id}`)
  await page.getByLabel('Reason').fill('The answer was wrong')
  const open = page.getByRole('button', { name: 'Open', exact: true })
  await open.scrollIntoViewIfNeeded()
  await seen(open)
  await goodPage(page)
})

test('files are added, sent and shown in the conversation', async ({ page }, info) => {
  await signIn(page, demo('tomas'))
  await page.goto('/')
  const screen = await page.screenshot()
  await page.goto('/conversations?draft=true')
  const message = page.getByRole('textbox', { name: 'Message' })
  const send = page.getByRole('button', { name: 'Send' })
  const chooser = page.locator('input[type=file]').first()
  const list = page.locator('form').getByRole('list', { name: 'Files' })

  // One of them does not arrive.
  let broken = true
  await page.route('**/api/v1/files', (route) => {
    if (broken && route.request().postData()?.includes('second.txt')) return route.fulfill({ status: 400, contentType: 'application/problem+json', body: JSON.stringify({ title: 'Bad Request', status: 400, code: 'invalid', detail: 'the upload broke off; try again' }) })
    return route.continue()
  })
  await message.fill('Here is what I see')
  await expect(page.locator('button', { hasText: 'Add files' })).toBeVisible()
  await chooser.setInputFiles([{ name: 'the home page of the board as it looks today.png', mimeType: 'image/png', buffer: screen }, text('first.txt', 'one'), text('second.txt', 'two'), text('page.html', '<script>alert(1)</script>')])
  await expect(list.getByRole('alert')).toHaveText(/the upload broke off; try again/)
  await expect(list.getByText('Done')).toHaveCount(3)
  await expect(send).toBeDisabled()
  await expect(page.getByText('“second.txt” was not uploaded. Try it again or remove it.')).toBeInViewport({ ratio: 1 })
  // The text and the other files stayed.
  await expect(message).toHaveValue('Here is what I see')
  // On a phone the list is as wide as the screen, and the box stays above the bar at the bottom.
  await expect(list.getByRole('button', { name: 'Remove second.txt' })).toBeInViewport({ ratio: 1 })
  await expect
    .poll(() => message.evaluate((b) => b.contains(document.elementFromPoint(b.getBoundingClientRect().x + b.clientWidth / 2, b.getBoundingClientRect().bottom - 2))))
    .toBe(true)
  await goodPage(page)
  await picture(page, `files-adding-${info.project.name}`)

  broken = false
  await list.getByRole('button', { name: 'Try second.txt again' }).click()
  await expect(list.getByText('Done')).toHaveCount(4)
  await send.click()
  await expect(page).toHaveURL(/conversations\/cnv_/)

  const log = page.getByRole('log', { name: 'Discussion' })
  await expect(log.getByRole('img', { name: /the home page/ })).toBeVisible()
  await expect.poll(() => log.getByRole('img', { name: /the home page/ }).evaluate((i: HTMLImageElement) => i.complete && i.naturalWidth > 0)).toBe(true)
  for (const name of ['first.txt', 'second.txt', 'page.html']) await expect(log.getByRole('link', { name })).toBeVisible()
  await expect(list).toHaveCount(0)
  await goodPage(page)
  await picture(page, `files-thread-${info.project.name}`)

  // Anything but a picture is saved, not shown.
  const saved = page.waitForEvent('download')
  await log.getByRole('link', { name: 'page.html' }).click()
  expect((await saved).suggestedFilename()).toBe('page.html')

  await log.getByRole('button', { name: /^Show the home page/ }).click()
  const dialog = page.getByRole('dialog', { name: /the home page/ })
  await expect(dialog.getByRole('link', { name: 'Download' })).toBeVisible()
  await goodPage(page)
  await picture(page, `files-picture-${info.project.name}`)
  await page.keyboard.press('Escape')
  await expect(dialog).toBeHidden()

  // In a conversation that goes on: a dropped file, and one that was copied.
  await page.locator('form').filter({ has: message }).evaluate((form) => {
    const data = new DataTransfer()
    data.items.add(new File(['dropped'], 'dropped.log', { type: 'text/plain' }))
    form.dispatchEvent(new DragEvent('drop', { dataTransfer: data, bubbles: true, cancelable: true }))
  })
  await message.evaluate((box) => {
    const data = new DataTransfer()
    data.items.add(new File(['copied'], 'copied.bin'))
    box.dispatchEvent(new ClipboardEvent('paste', { clipboardData: data, bubbles: true, cancelable: true }))
  })
  await expect(list.getByText('Done')).toHaveCount(2)
  await list.getByRole('button', { name: 'Remove copied.bin' }).click()
  await message.fill('And the log')
  await send.click()
  await expect(log.getByRole('link', { name: 'dropped.log' })).toBeVisible()
  await expect(log.getByRole('link', { name: 'copied.bin' })).toHaveCount(0)
  await expect(list).toHaveCount(0)
  await expect(message).toHaveValue('')
})
