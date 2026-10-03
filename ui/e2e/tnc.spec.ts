import { execSync } from 'node:child_process';
import { expect, test, type Page } from '@playwright/test';

// TNC tab against the fake-rig daemon (no --allow-transmit: receive only).

const hasDirewolf = (() => {
  try {
    execSync('command -v direwolf', { stdio: 'ignore' });
    return true;
  } catch {
    return false;
  }
})();

async function open(page: Page) {
  await page.goto('/#tnc');
  await expect(page.getByTestId('connection')).toHaveText(/connected/);
}

test('TNC tab: profiles, views, and the front panel above it', async ({ page }) => {
  await open(page);
  await expect(page.getByRole('region', { name: 'IC-910 front panel' })).toHaveCount(1);
  await expect(page.getByTestId('tnc-profile').locator('option')).toHaveText(['aprs-1200', 'packet-1200', 'sat-1200']);
  for (const v of ['messages', 'monitor', 'terminal', 'log', 'map']) {
    await page.getByTestId(`tnc-view-${v}`).click();
  }
  await expect(page.getByTestId('aprs-map')).toBeVisible();
});

test('start Direwolf, stay receive-only, stop', async ({ page }) => {
  test.skip(!hasDirewolf, 'direwolf not installed');
  await open(page);
  await page.request.put('/api/v1/tx', { data: { callsign: 'XE1ABC' } });
  await page.getByTestId('tnc-start').click();
  await expect(page.getByTestId('tnc-state')).toContainText('running', { timeout: 20_000 });
  // Starting aprs-1200 set the radio up: MAIN 144.390 FM, simplex, no tone.
  await expect.poll(async () => (await (await page.request.get('/api/v1/freq?vfo=Main')).json()).hz).toBe(144_390_000);
  await expect(page.getByTestId('tnc-radio-ready')).toBeVisible();
  // Tuning away is flagged; Tune radio puts it back.
  await page.request.put('/api/v1/freq', { data: { vfo: 'Main', hz: 146_520_000 } });
  await expect(page.getByTestId('tnc-radio-checks')).toContainText('MAIN is on 146.5200 MHz', { timeout: 5_000 });
  await page.getByTestId('tnc-tune').click();
  await expect(page.getByTestId('tnc-radio-ready')).toBeVisible({ timeout: 5_000 });
  // SUB must be on another band.
  await page.getByTestId('tnc-sub-mhz').fill('145.825');
  await page.getByTestId('tnc-save-freqs').click();
  await expect(page.getByTestId('tnc-radio-error')).toContainText('different bands');
  await page.getByTestId('tnc-sub-mhz').fill('');
  await page.getByTestId('tnc-save-freqs').click();
  await expect(page.getByTestId('tnc-tx-blocked')).toContainText('--allow-transmit');
  // A message is queued, not sent: the TNC may not transmit here.
  await page.getByTestId('tnc-view-messages').click();
  await page.getByTestId('msg-to').fill('W1AW');
  await page.getByTestId('msg-text').fill('hello');
  await page.getByTestId('msg-send').click();
  await expect(page.getByTestId('aprs-messages')).toContainText('queued');
  await expect(page.getByTestId('aprs-messages')).toContainText('waiting', { timeout: 5_000 });
  const tx = await (await page.request.get('/api/v1/tnc')).json();
  expect(tx.sent).toBe(0);
  await page.getByTestId('tnc-view-log').click();
  await expect(page.getByTestId('tnc-log')).toContainText('PTT not configured for channel 0');
  await page.getByTestId('tnc-stop').click();
  await expect(page.getByTestId('tnc-state')).toContainText('stopped');
});
