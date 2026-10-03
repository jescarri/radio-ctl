import { expect, test, type Page } from '@playwright/test';

// Browser audio against the fake-rig daemon's synthetic receivers (MAIN:
// tone bursts and hiss, SUB: hiss). Receive only: the e2e daemon runs
// without --allow-transmit, so every PTT path must refuse.

async function open(page: Page, tab = 'radio') {
  await page.goto(`/#${tab}`);
  await expect(page.getByTestId('connection')).toHaveText(/connected/);
}

test('the audio bar is on every tab', async ({ page }) => {
  for (const tab of ['radio', 'repeaters', 'satellites', 'tracking', 'settings']) {
    await open(page, tab);
    await expect(page.getByTestId('audio-bar')).toHaveCount(1);
  }
});

test('listen: WebRTC connects and the squelch gates follow the receivers', async ({ page }) => {
  // Record peer connections so the test can read their RTP stats.
  await page.addInitScript(() => {
    const Orig = window.RTCPeerConnection;
    const pcs: RTCPeerConnection[] = [];
    // @ts-expect-error test hook
    window.__pcs = pcs;
    window.RTCPeerConnection = class extends Orig {
      constructor(c?: RTCConfiguration) {
        super(c);
        pcs.push(this);
      }
    } as typeof RTCPeerConnection;
  });
  await open(page);
  // The software squelch judges FM only (SSB is never gated): put SUB on FM.
  await page.request.put('/api/v1/mode', { data: { vfo: 'Sub', mode: 'FM' } });
  await page.getByTestId('audio-listen').click();
  await expect(page.getByTestId('audio-state')).toHaveText(/connected/, { timeout: 10_000 });
  // SUB carries only hiss: its gate stays shut. MAIN opens on the bursts.
  await expect(page.getByTestId('audio-gate-main')).toHaveClass(/on/, { timeout: 10_000 });
  await expect(page.getByTestId('audio-gate-sub')).not.toHaveClass(/on/);
  const sessions = await (await page.request.get('/api/v1/audio')).json();
  expect(sessions.sessions).toHaveLength(1);
  // Packets really arrive in the browser.
  await expect
    .poll(
      async () =>
        page.evaluate(async () => {
          // @ts-expect-error test hook: count inbound RTP across peer connections
          const pcs: RTCPeerConnection[] = window.__pcs ?? [];
          let n = 0;
          for (const pc of pcs) (await pc.getStats()).forEach((r) => r.type === 'inbound-rtp' && (n += r.packetsReceived));
          return n;
        }),
      { timeout: 10_000 },
    )
    .toBeGreaterThan(50);
  // "Gate off" opens SUB.
  await page.getByTestId('audio-settings-toggle').click();
  await page.getByLabel('SUB gate off').check();
  await expect(page.getByTestId('audio-gate-sub')).toHaveClass(/on/);
  await page.getByLabel('SUB gate off').uncheck();
  // Back on SSB the SUB gate opens: no hiss squelch there.
  await page.request.put('/api/v1/mode', { data: { vfo: 'Sub', mode: 'USB' } });
  await expect(page.getByTestId('audio-gate-sub')).toHaveClass(/on/);
  await page.getByTestId('audio-hangup').click();
  await expect(page.getByTestId('audio-state')).toHaveText(/idle/);
  await expect.poll(async () => (await (await page.request.get('/api/v1/audio')).json()).sessions.length).toBe(0);
});

test('transmit is refused without --allow-transmit', async ({ page }) => {
  await open(page);
  await page.getByTestId('audio-settings-toggle').click();
  await expect(page.getByTestId('audio-settings')).toContainText('--allow-transmit');
  await expect(page.getByTestId('tx-blocked')).toContainText('--allow-transmit');
  await expect(page.getByTestId('ptt')).toBeDisabled();
  // The callsign is validated and stored even so.
  await page.getByTestId('callsign').fill('xe1abc');
  await page.getByRole('button', { name: 'Save' }).click();
  await expect.poll(async () => (await (await page.request.get('/api/v1/tx')).json()).callsign).toBe('XE1ABC');
});
