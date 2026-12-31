import { demo, expect, goodPage, picture, signIn, test } from './fixtures'

test.use({ serverName: 'question-pages', demo: true })

test('long words of a waiting question wrap', async ({ page }, info) => {
  await signIn(page, demo('tomas'))
  const long = `Why does /srv/${'exports'.repeat(10)} differ from https://example.com/${'calendar'.repeat(12)}?`
  await page.route('**/api/v1/conversations/*', async (route) => {
    const response = await route.fetch()
    const json = (await response.json()) as { question?: { question: string } }
    if (json.question) json.question.question = long
    await route.fulfill({ response, json })
  })
  await page.goto('/conversations')
  await page.getByRole('link', { name: /whether we can schedule an export/ }).click()
  const log = page.getByRole('log', { name: 'Discussion' })
  await expect(log).toContainText(long)
  expect(await log.evaluate((e) => e.scrollWidth - e.clientWidth)).toBeLessThanOrEqual(0)
  await goodPage(page)
  await picture(page, `question-${info.project.name}-long`)
  await page.unrouteAll({ behavior: 'wait' })
})

test('a waiting question is canceled from its line', async ({ page }, info) => {
  await signIn(page, demo('tomas'))
  await page.goto('/conversations')
  await page.getByRole('link', { name: /whether we can schedule an export/ }).click()
  const line = page.getByRole('listitem', { name: "Waiting for the project's space" })
  const cancel = line.getByRole('button', { name: 'Cancel the question' })
  await expect(cancel).toBeVisible()
  await goodPage(page)
  await picture(page, `question-${info.project.name}-cancel`)
  const sent: string[] = []
  const messages: string[] = []
  page.on('request', (r) => {
    const url = new URL(r.url())
    if (r.method() !== 'POST') return
    if (url.pathname.endsWith('/cancel')) sent.push(url.search)
    if (url.pathname.endsWith('/messages')) messages.push(url.pathname)
  })
  const box = page.getByRole('textbox', { name: 'Message' })
  await box.fill('Not ready to be sent')
  await cancel.focus()
  // Two presses of Enter in one go, before anything is drawn again.
  await cancel.evaluate((b: HTMLButtonElement) => {
    b.click()
    b.click()
  })
  // And one more after the server has answered, which it does at once.
  await page.waitForTimeout(150)
  await page.keyboard.press('Enter')
  await expect(line).toHaveCount(0)
  const log = page.getByRole('log', { name: 'Discussion' })
  await expect(log).toBeFocused()
  // Time for a message to leave, if that Enter had sent one.
  await page.waitForTimeout(500)
  expect(messages).toEqual([])
  await expect(box).toHaveValue('Not ready to be sent')
  // Only the question, whatever the assistant is doing by then, and only once.
  expect(sent).toEqual(['?question=true'])
  const said = log.getByText("The question to the project's space was canceled, so no answer comes from it.")
  await expect(said).toBeVisible()
  await page.reload()
  await expect(said).toBeVisible()
  await expect(line).toHaveCount(0)
  await goodPage(page)
  await picture(page, `question-${info.project.name}-canceled`)
})
