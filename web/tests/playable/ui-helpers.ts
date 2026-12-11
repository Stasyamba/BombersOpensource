import { expect, type Page } from '@playwright/test'

export async function expectLoggedIn(page: Page, nickname: string) {
  const profile = page.getByRole('button', { name: 'Открыть профиль', exact: true })
  await expect(profile.locator('.profile-name')).toHaveText(nickname)
}

export async function submitNickname(page: Page, nickname: string) {
  await page.getByLabel('Имя игрока', { exact: true }).fill(nickname)
  const [response] = await Promise.all([
    page.waitForResponse(value => value.url().endsWith('/api/login') && value.request().method() === 'POST'),
    page.getByRole('button', { name: 'Войти', exact: true }).click(),
  ])
  return response.status()
}

export async function login(page: Page, nickname: string) {
  await page.goto('/')
  expect(await submitNickname(page, nickname)).toBe(200)
  await expectLoggedIn(page, nickname)
}
