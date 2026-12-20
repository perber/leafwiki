import { expect, Page } from '@playwright/test';
import { toAppPath } from './appPath';

export default class LoginPage {
  constructor(private page: Page) {}

  async goto() {
    await this.page.goto(toAppPath('/login'));
    await this.page.locator('input[data-testid="login-identifier"]').waitFor({ state: 'visible' });
  }

  async getUsernameInput() {
    return this.page.locator('input[data-testid="login-identifier"]');
  }

  async getPasswordInput() {
    return this.page.locator('input[data-testid="login-password"]');
  }

  async getSubmitButton() {
    return this.page.locator('button[data-testid="login-submit"]');
  }

  async expectInvalidCredentialsError() {
    await expect(this.page.getByText('Invalid credentials')).toBeVisible();
  }

  // Session cookies via the API (page.request shares the browser context's
  // cookie jar), then open the app: ~1s faster than the form. Use the form
  // (goto + login) only where the login UI itself is under test.
  async loginViaApi(identifier: string, password: string) {
    const resp = await this.page.request.post(toAppPath('/api/auth/login'), {
      data: { identifier, password },
    });
    expect(resp.status(), `login as ${identifier}`).toBe(200);
    await this.page.goto(toAppPath('/'));
    // The app refreshes the session while it starts, which replaces the
    // refresh token. Navigating away before the answer arrives loses the new
    // token, and the next page shows the login form.
    await this.page.getByTestId('user-menu-avatar').waitFor({ state: 'visible' });
  }

  async login(identifier: string, password: string) {
    const identifierInput = await this.getUsernameInput();
    const passwordInput = await this.getPasswordInput();
    const submitBtn = await this.getSubmitButton();

    await identifierInput.fill(identifier);
    await passwordInput.fill(password);
    await submitBtn.click();
  }
}
