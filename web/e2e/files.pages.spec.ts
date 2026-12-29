import { demo, expect, goodPage, picture, signIn, test } from './fixtures'

test.use({ serverName: 'files', demo: true })

const text = (name: string, content: string) => ({ name, mimeType: 'text/plain', buffer: Buffer.from(content) })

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
  await expect(page.getByText('A file was not uploaded. Try it again or remove it.')).toBeVisible()
  // The text and the other files stayed.
  await expect(message).toHaveValue('Here is what I see')
  // On a phone the list is as wide as the screen, and the box stays above the bar at the bottom.
  await expect(list.getByRole('button', { name: /^Remove the home page/ })).toBeInViewport({ ratio: 1 })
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
