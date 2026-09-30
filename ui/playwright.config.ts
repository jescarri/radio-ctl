import { defineConfig } from '@playwright/test';

// End-to-end tests run the real daemon (with the built-in IC-910 emulator and
// the UI embedded from web/dist) — run `npm run build` first (make ui-test does).
const port = 18080;

export default defineConfig({
  testDir: 'e2e',
  timeout: 30_000,
  fullyParallel: false,
  workers: 1,
  use: { baseURL: `http://127.0.0.1:${port}`, viewport: { width: 1400, height: 950 } },
  webServer: {
    command:
      `cd .. && go build -o bin/radio-ctl-e2e ./cmd/radio-ctl && ` +
      `rm -f /tmp/radio-ctl-e2e.db* && ./bin/radio-ctl-e2e --fake-rig --api-addr 127.0.0.1:${port} ` +
      `--rigctld-addr 127.0.0.1:14532 --db /tmp/radio-ctl-e2e.db --presets /tmp/radio-ctl-e2e-none.json --meter-poll 500ms --log-level warn`,
    url: `http://127.0.0.1:${port}/healthz`,
    timeout: 120_000,
    reuseExistingServer: false,
  },
});
