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
  // The answer waits, so that a second Enter comes while the request is on its way.
  const sent: string[] = []
  let answer = () => {}
  const held = new Promise<void>((done) => (answer = done))
  await page.route('**/api/v1/conversations/*/cancel*', async (route) => {
    sent.push(new URL(route.request().url()).search)
    await held
    await route.continue()
  })
  const box = page.getByRole('textbox', { name: 'Message' })
  // Two presses of Enter in one go, before anything is drawn again, and one
  // more while the button is busy.
  await cancel.focus()
  await cancel.evaluate((b: HTMLButtonElement) => {
    b.click()
    b.click()
  })
  await expect.poll(() => sent.length).toBe(1)
  await page.keyboard.press('Enter')
  answer()
  await expect(line).toHaveCount(0)
  await expect(box).toBeFocused()
  // Only the question, whatever the assistant is doing by then, and only once.
  expect(sent).toEqual(['?question=true'])
  const log = page.getByRole('log', { name: 'Discussion' })
  const said = log.getByText("The question to the project's space was canceled, so no answer comes from it.")
  await expect(said).toBeVisible()
  await page.reload()
  await expect(said).toBeVisible()
  await expect(line).toHaveCount(0)
  await goodPage(page)
  await picture(page, `question-${info.project.name}-canceled`)
})
