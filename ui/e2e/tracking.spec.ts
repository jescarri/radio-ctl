import { expect, test, type Page } from '@playwright/test';

// Satellite catalog, station, pass prediction and Doppler tracking against
// the e2e daemon (emulated IC-910; SatNOGS / CelesTrak served from fixtures).

async function open(page: Page, tab: string) {
  await page.goto(`/#${tab}`);
  await expect(page.getByTestId('connection')).toHaveText(/connected/);
}

async function ready(page: Page) {
  // Catalog and orbital elements synced, station set (idempotent).
  const r = await page.request.post('/api/v1/catalog/sync');
  expect(r.ok()).toBeTruthy();
  await page.request.put('/api/v1/station', { data: { lat: 19.4326, lon: -99.1332, alt_m: 2240, min_el: 0 } });
}

test('catalog: sync, IC-910 filter, add to my satellites', async ({ page }) => {
  await open(page, 'satellites');
  await page.getByTestId('view-catalog').click();
  await page.getByTestId('catalog-sync').click();
  await expect(page.getByTestId('catalog-status')).toContainText('7 satellites');
  const list = page.getByTestId('catalog-list');
  // IC-910 quick filter is on: XW-2H (inactive FM transponder) is listed
  // for its same-band APRS digipeater, worked simplex on one receiver.
  await expect(list).toContainText('AO-91');
  await expect(list.getByRole('row').filter({ hasText: 'CAS-3H' })).toContainText('simplex');
  await page.getByTestId('filter-ic910').click();
  await expect(list).toContainText('CAS-3H');
  await page.getByTestId('filter-ic910').click();

  await page.getByTestId('catalog-search').fill('ao-91');
  await page.getByTestId('add-43017').click();
  // Back on my satellites with AO-91 selected and its orbital elements known.
  await expect(page.getByTestId('satellite-list')).toContainText('AO-91');
  await expect(page.getByRole('heading', { name: 'AO-91' })).toBeVisible();
  await expect(page.getByTestId('tle-status')).toContainText('Orbital elements: epoch');
  await expect(page.getByText('SatNOGS', { exact: true })).toBeVisible();
});

test('station from a grid square, then passes', async ({ page }) => {
  await page.request.post('/api/v1/catalog/sync');
  await page.request.put('/api/v1/settings', { data: { station: null } });
  await open(page, 'tracking');
  await expect(page.getByTestId('no-station')).toBeVisible();
  await page.getByTestId('no-station').getByRole('button', { name: 'Set station' }).click();
  await page.getByTestId('station-grid').fill('EK09kk');
  await page.getByTestId('station-save').click();
  await expect(page.getByTestId('station-button')).toContainText('EK09kk');
  await expect(page.getByTestId('pass-list').locator('tbody tr').first()).not.toContainText('No passes');
  // Each pass has a countdown and its AOS date and time.
  await expect(page.getByTestId('pass-countdown').first()).toContainText(/^in /);
  await expect(page.getByTestId('pass-aos').first()).toContainText(/\d{1,2}:\d{2}:\d{2}/);
  const st = await (await page.request.get('/api/v1/station')).json();
  expect(st.grid).toBe('EK09kk');
  expect(st.lat).toBeCloseTo(19.44, 1);
});

test('pick the station on the map', async ({ page }) => {
  await ready(page);
  await open(page, 'tracking');
  await page.getByTestId('station-button').click();
  await page.getByTestId('pick-on-map').click();
  const map = page.getByTestId('world-map');
  // The map is cropped and centred on the station (and resizes with the sky
  // card beside it): place lon 0 / lat +51.5 (map units x = 180, y = 38.5)
  // through the SVG's own transform and click there in one step.
  await map.evaluate((svg: SVGSVGElement) => {
    const p = new DOMPoint(180, 90 - 51.5).matrixTransform(svg.getScreenCTM()!);
    svg.dispatchEvent(new MouseEvent('click', { bubbles: true, clientX: p.x, clientY: p.y }));
  });
  await expect(page.getByTestId('station-grid')).toHaveValue(/^(IO91|JO01)/);
  await page.getByTestId('station-save').click();
  await expect(page.getByTestId('station-button')).toContainText(/IO91|JO01/);
  await page.request.put('/api/v1/station', { data: { lat: 19.4326, lon: -99.1332, alt_m: 2240, min_el: 0 } });
});

test('track RS-44: radio follows Doppler, passband tuning, stop', async ({ page }) => {
  await ready(page);
  await open(page, 'tracking');
  await page.getByTestId('track-satellite').selectOption({ label: 'RS-44' });
  await expect(page.getByTestId('freq-panel')).toContainText('DOWNLINK');
  await expect(page.getByTestId('map-sat-44909')).toBeVisible();
  await expect(page.getByTestId('sky-plot')).toBeVisible();

  await page.getByTestId('track-start').click();
  await expect(page.getByTestId('tracking-state')).toContainText(/Waiting for AOS RS-44|Tracking RS-44/);
  // The emulated radio's receivers carry exactly what the panel shows.
  await expect.poll(async () => {
    const t = await (await page.request.get('/api/v1/tracking')).json();
    const main = await (await page.request.get('/api/v1/freq?vfo=Main')).json();
    const sub = await (await page.request.get('/api/v1/freq?vfo=Sub')).json();
    return main.hz === t.downlink_hz && sub.hz === t.uplink_hz && t.downlink_hz > 435_600_000;
  }).toBe(true);
  const label = await page.getByTestId('downlink-freq').getAttribute('aria-label');
  const t0 = await (await page.request.get('/api/v1/tracking')).json();
  expect(label).toBe(`Downlink ${(t0.downlink_hz / 1e6).toFixed(5)} MHz`);

  // +1 kHz in the passband: the inverting uplink moves 1 kHz down.
  await page.getByRole('button', { name: '+1 kHz' }).click();
  await expect.poll(async () => (await (await page.request.get('/api/v1/tracking')).json()).downlink_sat_hz)
    .toBe(t0.downlink_sat_hz + 1000);
  const t1 = await (await page.request.get('/api/v1/tracking')).json();
  expect(t1.uplink_sat_hz).toBe(t0.uplink_sat_hz - 1000);

  // Tuning the downlink on the radio side moves the passband position too.
  await page.request.put('/api/v1/freq', { data: { vfo: 'Main', hz: t1.downlink_hz + 2000 } });
  await expect.poll(async () => (await (await page.request.get('/api/v1/tracking')).json()).downlink_sat_hz, { timeout: 5000 })
    .toBeGreaterThan(t1.downlink_sat_hz + 1900);

  await page.getByTestId('track-stop').click();
  await expect(page.getByTestId('tracking-state')).toContainText('Not tracking');
  const info = await (await page.request.get('/api/v1/state')).json();
  expect(info.ptt).toBe(false);
});

test('pass prediction: step and play a pass on the map and sky plot', async ({ page }) => {
  await ready(page);
  await open(page, 'tracking');
  await page.getByTestId('track-satellite').selectOption({ label: 'RS-44' });
  await expect(page.getByTestId('pass-list').locator('tbody tr').first()).not.toContainText('No passes');
  await page.getByTestId('predict-pass').first().click();
  const bar = page.getByTestId('pass-replay');
  await expect(bar).toBeVisible();
  await expect(page.getByTestId('azel-predict')).toBeVisible();

  // Jump to AOS, then forward 10 s: the clock moves and the satellite is up.
  await bar.getByRole('button', { name: 'Pause' }).click();
  await bar.getByRole('button', { name: 'Jump to AOS' }).click();
  const t0 = await page.getByTestId('replay-time').textContent();
  await page.getByTestId('replay-step').click();
  await expect(page.getByTestId('replay-time')).not.toHaveText(t0!);
  await expect(page.getByTestId('sky-now')).toBeVisible();
  // Only the predicted satellite is on the map.
  await expect(page.locator('[data-testid^="map-sat-"]')).toHaveCount(1);

  // Playing advances the clock; Live returns to real time.
  await page.getByTestId('replay-play').click();
  const t1 = await page.getByTestId('replay-time').textContent();
  await expect(page.getByTestId('replay-time')).not.toHaveText(t1!);
  await page.getByTestId('replay-close').click();
  await expect(bar).toBeHidden();
  await expect(page.getByTestId('azel-predict')).toBeHidden();
});

test('uplink tone is shown with its source and checked on the radio', async ({ page }) => {
  await ready(page);
  await open(page, 'tracking');
  await page.getByTestId('track-satellite').selectOption({ label: 'SO-50' });
  const panel = page.getByTestId('tone-panel');
  await expect(page.getByTestId('tone-value')).toHaveText('CTCSS 67.0 Hz');
  await expect(page.getByTestId('tone-tag')).toHaveText('TONE 67.0');
  await expect(page.getByTestId('tone-source')).toContainText(/entered by hand|SatNOGS DB/);

  await page.getByTestId('track-start').click();
  await expect(page.getByTestId('tone-radio')).toContainText('✓ Radio Sub: TONE on, 67.0 Hz');

  // Change it on the spot: the running session re-applies it to the radio.
  await page.getByTestId('tone-edit').click();
  await page.getByTestId('tone-select').selectOption('71.9');
  await page.getByTestId('tone-save').click();
  await expect(panel.getByRole('status')).toContainText('Tone 71.9 Hz set on the radio.');
  await expect(page.getByTestId('tone-radio')).toContainText('✓ Radio Sub: TONE on, 71.9 Hz');
  await expect(page.getByTestId('tone-source')).toContainText('entered by hand');
  await page.getByTestId('track-stop').click();

  // AO-91 (added from SatNOGS earlier): SatNOGS says no tone any longer.
  await page.getByTestId('track-satellite').selectOption({ label: 'AO-91' });
  await expect(panel).toContainText('No tone');
  await expect(page.getByTestId('tone-source')).toContainText('no CTCSS any longer');
});

test('sync TLEs from the tracking page', async ({ page }) => {
  await ready(page);
  await open(page, 'tracking');
  await expect(page.getByTestId('sync-tle-status')).toContainText(/sets, synced/);
  await page.getByTestId('sync-tle').click();
  await expect(page.getByTestId('sync-tle-status')).toHaveText('6 element sets fetched');
  const st = await (await page.request.get('/api/v1/catalog/status')).json();
  expect(st.tle.ok).toBe(true);
});

test('az / el counters update live while tracking', async ({ page }) => {
  await ready(page);
  await open(page, 'tracking');
  await page.getByTestId('track-satellite').selectOption({ label: 'RS-44' });
  await page.getByTestId('track-start').click();
  await expect(page.getByTestId('azel-live')).toBeVisible();
  const az = page.getByTestId('az-value');
  const el = page.getByTestId('el-value');
  const first = [await az.getAttribute('aria-label'), await el.getAttribute('aria-label')];
  // The tracker pushes every second: within a few seconds the counters move,
  // and they match what the daemon reports.
  await expect.poll(async () => [await az.getAttribute('aria-label'), await el.getAttribute('aria-label')].join(), { timeout: 8000 })
    .not.toBe(first.join());
  const t = await (await page.request.get('/api/v1/tracking')).json();
  const shown = Number((await el.getAttribute('aria-label'))!.match(/-?\d+\.\d/)![0]);
  expect(Math.abs(shown - t.look.el)).toBeLessThan(0.5);
  await page.getByTestId('track-stop').click();
  await expect(page.getByTestId('azel-live')).toHaveCount(0);
});

test('RS-44 channels: switch from the SSB transponder to the CW beacon while tracking', async ({ page }) => {
  await ready(page);
  // Re-import RS-44 from SatNOGS: transponder + beacon + telemetry.
  expect((await page.request.post('/api/v1/catalog/44909/add?replace=1')).ok()).toBeTruthy();
  await open(page, 'tracking');
  await page.getByTestId('track-satellite').selectOption({ label: 'RS-44' });
  const channels = page.getByTestId('channels');
  await expect(channels.getByRole('radio')).toHaveCount(4);
  await expect(page.getByTestId('channel-1')).toHaveAttribute('aria-checked', 'true');
  await expect(page.getByTestId('channel-2')).toContainText('Mode U - Beacon');

  await page.getByTestId('track-start').click();
  await expect(page.getByTestId('channel-1')).toContainText('● LIVE');
  const before = await (await page.request.get('/api/v1/tracking')).json();
  const sub = (await (await page.request.get('/api/v1/freq?vfo=Sub')).json()).hz;
  expect(before.uplink_hz).toBe(sub);

  // "]": the next channel, the CW beacon. The radio's downlink receiver
  // follows at once; the uplink receiver is left alone and nothing is
  // transmitted. (Digits belong to the front panel's frequency entry.)
  await page.keyboard.press(']');
  await expect(page.getByTestId('channel-2')).toContainText('● LIVE');
  await expect(page.getByRole('status').filter({ hasText: 'Listening to Mode U - Beacon' })).toBeVisible();
  await expect(page.getByTestId('rx-only')).toBeVisible();
  await expect(page.getByTestId('tone-panel')).toHaveCount(0);
  const t = await (await page.request.get('/api/v1/tracking')).json();
  expect(t.type).toBe('beacon');
  expect(t.downlink_sat_hz).toBe(435_605_000);
  await expect.poll(async () => (await (await page.request.get('/api/v1/freq?vfo=Main')).json()).hz).toBe(t.downlink_hz);
  expect((await (await page.request.get('/api/v1/freq?vfo=Sub')).json()).hz).toBe(sub);

  // And back to the transponder by clicking.
  await page.getByTestId('channel-1').click();
  await expect(page.getByTestId('channel-1')).toContainText('● LIVE');
  expect((await (await page.request.get('/api/v1/tracking')).json()).type).toBe('linear_inverting');

  // The tuning dial moves the passband; SYNC brings it back to the centre.
  const dial = page.getByTestId('track-dial').getByRole('slider');
  await page.getByTestId('track-dial').getByRole('radio', { name: '500' }).click();
  for (let i = 0; i < 4; i++) await dial.dispatchEvent('wheel', { deltaY: -1 });
  await expect.poll(async () => (await (await page.request.get('/api/v1/tracking')).json()).downlink_sat_hz).toBe(435_642_000);
  await page.getByTestId('track-sync').click();
  await expect.poll(async () => (await (await page.request.get('/api/v1/tracking')).json()).downlink_sat_hz).toBe(435_640_000);
  await page.getByTestId('track-stop').click();
});

test('ISS shows its APRS and crew channels', async ({ page }) => {
  await ready(page); // the catalog sync re-derives the starter satellites
  await open(page, 'tracking');
  await page.getByTestId('track-satellite').selectOption({ label: 'ISS' });
  const channels = page.getByTestId('channels');
  await expect(channels).toContainText('Mode V-U FM - Voice Repeater CTCSS 67.0 Hz');
  await expect(channels).toContainText('Mode V APRS');
  await expect(channels).toContainText('145.825');
  await expect(channels).toContainText('crew R2+3');
  await expect(channels).toContainText('Mode U APRS test');
  // 145.800 FM: the two crew channels (different uplinks), SSTV adds no
  // listen-only duplicate.
  await expect(channels.getByRole('radio').filter({ hasText: '↓ 145.800' })).toHaveCount(2);
  // The APRS digipeater is a repeater, not receive only: simplex on 145.825.
  const aprs = channels.getByRole('radio').filter({ hasText: 'Mode V APRS' });
  await expect(aprs).toContainText('TX + RX');
  await expect(aprs).toContainText('↑ 145.825');
  const sats = await (await page.request.get('/api/v1/satellites')).json();
  const iss = sats.find((s: { name: string }) => s.name === 'ISS');
  const tp = iss.transponders.find((t: { name: string }) => t.name === 'Mode V APRS');
  expect(tp.type).toBe('simplex');
});

test('a hand-edited satellite is offered the channels SatNOGS has', async ({ page }) => {
  await ready(page);
  const sats = await (await page.request.get('/api/v1/satellites')).json();
  const rs = sats.find((s: { name: string }) => s.name === 'RS-44');
  // Edit by hand down to the transponder only: it stops following SatNOGS.
  const edited = await page.request.put(`/api/v1/satellites/${rs.id}`, { data: { ...rs, transponders: [rs.transponders[0]] } });
  expect((await edited.json()).source).toBe('edited');

  await open(page, 'tracking');
  await page.getByTestId('track-satellite').selectOption({ label: 'RS-44' });
  await expect(page.getByTestId('channels').getByRole('radio')).toHaveCount(1);
  const offer = page.getByTestId('more-channels');
  await expect(offer).toContainText('SatNOGS lists 3 more channels for RS-44');
  await expect(offer).toContainText('Mode U - Beacon (435.605 CW)');
  await page.getByTestId('import-channels').click();
  await expect(page.getByTestId('channels').getByRole('radio')).toHaveCount(4);
  await expect(offer).toHaveCount(0);
  const after = await (await page.request.get(`/api/v1/satellites/${rs.id}`)).json();
  expect(after.source).toBe('satnogs');
});

// Tracking page order: satellite, channels, tone, the shared radio panel
// (once — no second radio display), then the tracker's Doppler card and the rest.
test('tracking page order: satellite, channels, tone, radio, the rest', async ({ page }) => {
  await ready(page);
  await open(page, 'tracking');
  await page.getByTestId('track-satellite').selectOption({ label: 'SO-50' });
  await expect(page.getByRole('region', { name: 'IC-910 front panel' })).toHaveCount(1);
  await expect(page.getByTestId('lcd')).toHaveCount(1);
  const y = async (l: ReturnType<typeof page.getByTestId>) => (await l.boundingBox())!.y;
  const order = [
    await y(page.getByTestId('track-satellite')),
    await y(page.getByTestId('channels')),
    await y(page.getByTestId('tone-panel')),
    await y(page.getByTestId('lcd')),
    await y(page.getByTestId('freq-panel')),
    await y(page.getByTestId('pass-list')),
  ];
  expect([...order].sort((a, b) => a - b)).toEqual(order);
});
