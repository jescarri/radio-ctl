import { test } from '@playwright/test';

// Not an assertion test: captures screenshots for review (SCREENSHOTS=1).
test.skip(!process.env.SCREENSHOTS, 'set SCREENSHOTS=1 to capture');

for (const scheme of ['dark', 'light'] as const) {
  test(`screens ${scheme}`, async ({ page }) => {
    await page.emulateMedia({ colorScheme: scheme });
    const dir = process.env.SCREENSHOTS!;
    await page.goto('/#radio');
    await page.getByTestId('connection').getByText('connected').waitFor();
    await page.waitForTimeout(800);
    await page.screenshot({ path: `${dir}/radio-${scheme}.png`, fullPage: true });
    await page.goto('/#repeaters');
    await page.waitForTimeout(500);
    await page.screenshot({ path: `${dir}/repeaters-${scheme}.png`, fullPage: true });
    await page.goto('/#satellites');
    await page.getByText('Set up radio').first().click();
    await page.waitForTimeout(400);
    await page.screenshot({ path: `${dir}/satellites-${scheme}.png`, fullPage: true });
  });
}
