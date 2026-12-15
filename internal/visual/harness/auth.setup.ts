import { test as base, errors, expect, type Page } from '@playwright/test';
import { existsSync, readFileSync } from 'fs';

const STORAGE = process.env.STORAGE_STATE || '/tmp/znf-visual-storage.json';

// Login một lần → storageState (regenerate mỗi run, không commit token). Creds đọc từ
// env E2E_* truyền vào container. Form login zenify chung cho mọi app contact-center:
// 3 field theo name (domain/email/password) — email là type=text nên KHÔNG dùng
// input[type="email"]. Nút submit là custom <Button> KHÔNG có type="submit" (render
// <button> thường) và nhãn theo i18n (Login/Đăng nhập), nên submit form bằng Enter trên
// field password: bám native <form onSubmit>, không phụ thuộc type nút lẫn ngôn ngữ.
// BASE_URL = origin app (dev-server host.docker.internal:<port>) là nơi login VÀ chụp,
// nên storageState (per-origin) áp đúng; E2E_DOMAIN = tenant slug điền field Domain
// (KHÔNG phải URL).
// A failed or timed-out login leaves error-context.md, an aria snapshot of every input
// value taken when the browser context closes. This page teardown runs before that
// close, also after a test timeout, and empties the password first: the native value
// setter plus an input event (React's state follows), in page script so a disabled or
// readonly field is emptied too and nothing waits. Scoped to this file: journeys keep
// their full snapshot.
const setup = base.extend({
  page: async ({ page }, use) => {
    await use(page);
    await page
      .locator('input[name="password"]')
      .evaluateAll((els) => {
        const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!;
        for (const el of els as HTMLInputElement[]) {
          set.call(el, '');
          el.dispatchEvent(new Event('input', { bubbles: true }));
        }
      })
      .catch(() => {});
  },
});

// Overlays the app shows once after login (a reminder modal, a tour) would cover every
// page the tests open. The repo lists in .znf/visual/visual.config.json "dismissAfterLogin" the
// selector of the element that closes each one. A selector that shows within
// DISMISS_WAIT_MS is clicked and must then hide; one that never shows is skipped. This runs
// before storageState is saved, so a dismissal the app keeps in localStorage or a cookie
// carries into every test. No file or no field = nothing to dismiss; a wrong type fails.
const DISMISS_CONFIG = '.znf/visual/visual.config.json';
const DISMISS_WAIT_MS = 5000;

function dismissAfterLogin(): string[] {
  if (!DISMISS_CONFIG || !existsSync(DISMISS_CONFIG)) return [];
  const cfg = JSON.parse(readFileSync(DISMISS_CONFIG, 'utf8'));
  if (!cfg || typeof cfg !== 'object' || !('dismissAfterLogin' in cfg)) return [];
  const v = cfg.dismissAfterLogin;
  if (!Array.isArray(v) || v.some((s) => typeof s !== 'string' || s === '')) {
    throw new Error(`${DISMISS_CONFIG}: dismissAfterLogin must be an array of selectors`);
  }
  return v;
}

async function dismissOverlays(page: Page) {
  const sels = dismissAfterLogin();
  // Each selector may wait twice (show, then hide): grow the test budget so absent ones
  // never push the login past its timeout (0 = no timeout, left as is).
  const info = setup.info();
  if (info.timeout > 0) info.setTimeout(info.timeout + sels.length * 2 * DISMISS_WAIT_MS);
  for (const sel of sels) {
    const el = page.locator(sel).first();
    // Only "never showed up" is skipped; a malformed selector or a closed page still fails.
    const shown = await el.waitFor({ state: 'visible', timeout: DISMISS_WAIT_MS }).then(
      () => true,
      (e) => {
        if (e instanceof errors.TimeoutError) return false;
        throw e;
      },
    );
    if (!shown) continue;
    await el.click();
    await el.waitFor({ state: 'hidden', timeout: DISMISS_WAIT_MS });
  }
}

setup('authenticate', async ({ page }) => {
  await page.goto(`${process.env.BASE_URL}/login`);
  await page.fill('input[name="domain"]', process.env.E2E_DOMAIN!);
  await page.fill('input[name="email"]', process.env.E2E_EMAIL!);
  // A failed fill() prints its value in the error: rethrow without it.
  await page.fill('input[name="password"]', process.env.E2E_PASSWORD!).catch(() => {
    throw new Error('could not fill input[name="password"] (value withheld)');
  });
  await page.press('input[name="password"]', 'Enter');
  await page.waitForLoadState('networkidle');
  await expect(page).not.toHaveURL(/\/login(\?|$)/);
  await dismissOverlays(page);
  await page.context().storageState({ path: STORAGE });
});
