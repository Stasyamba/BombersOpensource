import { expect, test } from '@playwright/test'

const harness = '/tests/component/f02/bootstrap-harness.html'

test('F02 browser smoke waits for Pixi readiness, canvas attachment, and page errors', async ({ page }) => {
  const pageErrors: Error[] = []
  const consoleErrors: string[] = []
  page.on('pageerror', (error) => pageErrors.push(error))
  page.on('console', (message) => {
    if (message.type() === 'error') {
      consoleErrors.push(message.text())
    }
  })

  await page.goto(harness)
  await expect(page.locator('#root')).toHaveAttribute('data-web-bootstrap', 'ready')
  await expect(page.locator('#root canvas')).toHaveCount(1)
  expect(pageErrors).toEqual([])
  expect(consoleErrors).toEqual([])
})

test('F02-K02 detects a blocked JavaScript module even when index.html returns HTTP 200', async ({ page }) => {
  const failedRequests: string[] = []
  page.on('requestfailed', (request) => failedRequests.push(request.url()))
  await page.route('**/bootstrap-harness.tsx', (route) => route.abort('failed'))

  const response = await page.goto(harness)

  expect(response?.status()).toBe(200)
  await expect(page.locator('#root')).toHaveAttribute('data-web-bootstrap', 'loading')
  await expect(page.locator('#root canvas')).toHaveCount(0)
  expect(failedRequests).toContain(new URL('bootstrap-harness.tsx', page.url()).toString())
})

test('F02 does not turn renderer initialization failure into a destroy page error', async ({ page }) => {
  const pageErrors: Error[] = []
  const consoleErrors: string[] = []
  page.on('pageerror', (error) => pageErrors.push(error))
  page.on('console', (message) => {
    if (message.type() === 'error') {
      consoleErrors.push(message.text())
    }
  })
  await page.addInitScript(() => {
    const originalGetContext = HTMLCanvasElement.prototype.getContext
    HTMLCanvasElement.prototype.getContext = function getContextWithoutRenderer(type, ...args) {
      if (type === '2d' || type === 'webgl' || type === 'webgl2' || type === 'webgpu') {
        return null
      }

      return originalGetContext.call(this, type, ...args)
    }
  })

  await page.goto(harness)

  await expect(page.locator('#root')).toHaveAttribute('data-web-bootstrap', 'error')
  await expect(page.locator('#root canvas')).toHaveCount(0)
  const diagnostics = [...pageErrors.map((error) => error.message), ...consoleErrors]
  expect(diagnostics).not.toContainEqual(expect.stringMatching(/(?:undefined|null).*destroy/i))
})
