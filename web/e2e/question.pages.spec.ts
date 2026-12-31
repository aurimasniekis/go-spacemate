import { demo, expect, goodPage, picture, signIn, test } from './fixtures'

test.use({ serverName: 'question-pages', demo: true })

test('a waiting question is canceled from its line', async ({ page }, info) => {
  await signIn(page, demo('tomas'))
  await page.goto('/conversations')
  await page.getByRole('link', { name: /whether we can schedule an export/ }).click()
  const line = page.getByRole('listitem', { name: "Waiting for the project's space" })
  const cancel = line.getByRole('button', { name: 'Cancel the question' })
  await expect(cancel).toBeVisible()
  await goodPage(page)
  await picture(page, `question-${info.project.name}-cancel`)
  const sent = page.waitForRequest((r) => r.method() === 'POST' && r.url().includes('/cancel'))
  await cancel.click()
  // Only the question, whatever the assistant is doing by then.
  expect(new URL((await sent).url()).search).toBe('?question=true')
  await expect(line).toHaveCount(0)
})
