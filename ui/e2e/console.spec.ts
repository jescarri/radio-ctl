import { expect, test, type Page } from '@playwright/test';
import net from 'node:net';

async function open(page: Page, tab = 'radio') {
  await page.goto(`/#${tab}`);
  await expect(page.getByTestId('connection')).toHaveText(/connected/);
}

async function apiFreq(page: Page, vfo: string) {
  const r = await page.request.get(`/api/v1/freq?vfo=${vfo}`);
  return (await r.json()).hz as number;
}

/** Sends one line to the daemon's rigctld port (another client). */
function rigctld(line: string): Promise<string> {
  return new Promise((resolve, reject) => {
    const c = net.connect(14532, '127.0.0.1', () => c.end(line + '\n'));
    let out = '';
    c.on('data', (d) => (out += d));
    c.on('end', () => resolve(out));
    c.on('error', reject);
  });
}

test('keyboard frequency entry and tuning', async ({ page }) => {
  await open(page);
  await page.getByTestId('band-MAIN').click();
  await page.keyboard.type('145.5');
  await expect(page.getByTestId('entry-MAIN')).toContainText('145.5');
  await page.keyboard.press('Enter');
  await expect(page.getByRole('img', { name: 'MAIN 145.50000 MHz' })).toBeVisible();
  expect(await apiFreq(page, 'Main')).toBe(145_500_000);

  await page.keyboard.press('ArrowUp');
  await expect(page.getByRole('img', { name: 'MAIN 145.50500 MHz' })).toBeVisible();
  await page.getByRole('button', { name: 'USB' }).click();
  await expect(page.getByTestId('band-MAIN')).toContainText('USB');
});

test('changes from another client appear live', async ({ page }) => {
  await open(page);
  expect(await rigctld('F 146520000')).toBe('RPRT 0\n');
  await expect(page.getByRole('img', { name: /MAIN 146.52000 MHz/ })).toBeVisible();
});

test('theme toggle is remembered', async ({ page }) => {
  await open(page);
  await page.getByTestId('theme-toggle').click(); // system -> dark
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
  await page.getByTestId('theme-toggle').click(); // dark -> light
  await page.reload();
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'light');
  await page.getByTestId('theme-toggle').click(); // back to system
  await expect(page.locator('html')).not.toHaveAttribute('data-theme', /./);
});

test('add a repeater with quick entry and tune it', async ({ page }) => {
  await open(page, 'repeaters');
  await page.getByTestId('rpt-output').fill('147.120');
  await expect(page.getByTestId('rpt-offset')).toHaveValue('600');
  await page.getByTestId('rpt-name').fill('E2E club');
  await page.getByTestId('rpt-tone').selectOption('100');
  await page.getByTestId('rpt-save-tune').click();
  await expect(page.getByTestId('repeater-list')).toContainText('E2E club');
  await expect(page.getByRole('status')).toContainText('Radio set to E2E club');

  await open(page, 'radio');
  await expect(page.getByRole('img', { name: 'MAIN 147.12000 MHz' })).toBeVisible();
  await expect(page.getByTestId('band-MAIN')).toContainText('DUP+');
  await expect(page.getByTestId('band-MAIN')).toContainText('T');

  await open(page, 'repeaters');
  const row = page.getByRole('row', { name: /E2E club/ });
  await row.getByRole('button', { name: 'Delete E2E club' }).click();
  await row.getByRole('button', { name: 'Delete?' }).click();
  await expect(page.getByTestId('repeater-list')).not.toContainText('E2E club');
});

test('satellite console: add, set up, tune the passband', async ({ page }) => {
  await open(page, 'satellites');
  await page.getByTestId('add-satellite').click();
  const form = page.getByTestId('satellite-form');
  await form.getByTestId('sat-name').fill('E2E-SAT');
  await form.getByTestId('tp-name-0').fill('Linear');
  await form.getByTestId('tp-type-0').selectOption('linear_inverting');
  await form.getByTestId('tp-up-0').fill('435.210');
  await form.getByLabel('Uplink high').fill('435.230');
  await form.getByTestId('tp-down-0').fill('145.915');
  await form.getByLabel('Downlink high').fill('145.935');
  await form.getByTestId('sat-save').click();
  await expect(page.getByTestId('satellite-list')).toContainText('E2E-SAT');

  await page.getByTestId('setup-Linear').click();
  await expect(page.getByRole('status')).toContainText('satellite mode on');
  const tuner = page.getByTestId('passband-Linear');
  await tuner.getByRole('button', { name: '+1 kHz' }).click();
  await expect(tuner).toContainText('145.92600');
  await expect(tuner).toContainText('435.21900'); // inverting
  await expect.poll(() => apiFreq(page, 'Sub')).toBe(435_219_000);

  await open(page, 'radio');
  await expect(page.getByTestId('band-MAIN')).toContainText('SAT');

  await open(page, 'satellites');
  await page.getByRole('button', { name: /^E2E-SAT/ }).click();
  await page.getByRole('button', { name: 'Delete', exact: true }).click();
  await page.getByRole('button', { name: 'Delete E2E-SAT?' }).click();
  await expect(page.getByTestId('satellite-list')).not.toContainText('E2E-SAT');
});

test('export downloads YAML', async ({ page }) => {
  await open(page, 'settings');
  const download = page.waitForEvent('download');
  await page.getByTestId('export').click();
  const file = await (await download).path();
  const text = await (await import('node:fs/promises')).readFile(file, 'utf8');
  expect(text).toContain('satellites:');
  expect(text).toContain('name: SO-50');
});

// UI constraint: the radio panel is on the tabs where the radio is operated
// (Radio, Tracking, TNC) and works the same on each; configuration tabs
// (Repeaters, Satellites, Settings) have none.
test('the front panel is on the operating tabs only, and works the same there', async ({ page }) => {
  for (const tab of ['repeaters', 'satellites', 'settings']) {
    await open(page, tab);
    await expect(page.getByRole('region', { name: 'IC-910 front panel' })).toHaveCount(0);
    await expect(page.getByTestId('ptt')).toHaveCount(0);
    await expect(page.getByTestId('audio-bar')).toHaveCount(1);
  }
  for (const tab of ['radio', 'tnc', 'tracking']) {
    await open(page, tab);
    await expect(page.getByRole('region', { name: 'IC-910 front panel' })).toHaveCount(1);
    await expect(page.getByTestId('lcd')).toBeVisible();
    await expect(page.getByTestId('ptt')).toHaveCount(1);
  }
  // On the Tracking page: keypad entry, a mode key and the arrow keys.
  await page.getByTestId('band-MAIN').click();
  await page.keyboard.type('145.55');
  await page.keyboard.press('Enter');
  await expect.poll(() => apiFreq(page, 'Main')).toBe(145_550_000);
  await page.keyboard.press('ArrowUp');
  await expect.poll(() => apiFreq(page, 'Main')).toBeGreaterThan(145_550_000);
  await page.getByRole('region', { name: 'IC-910 front panel' }).getByRole('button', { name: 'FM' }).click();
  await expect(page.getByTestId('band-MAIN')).toContainText('FM');
});
