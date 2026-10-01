import { describe, expect, it } from 'vitest';
import { tune } from './transponder';
import type { Transponder } from './types';

// Same cases as store.TestTune on the server.
const ao7: Transponder = {
  name: 'Mode B', type: 'linear_inverting', uplink_low_hz: 432_125_000, uplink_high_hz: 432_175_000,
  downlink_low_hz: 145_925_000, downlink_high_hz: 145_975_000, uplink_mode: 'LSB', downlink_mode: 'USB',
};

describe('tune', () => {
  it('inverts on inverting transponders', () => {
    expect(tune(ao7, 145_925_000)).toEqual({ uplink: 432_175_000, downlink: 145_925_000 });
    expect(tune(ao7, 145_935_000)).toEqual({ uplink: 432_165_000, downlink: 145_935_000 });
    expect(tune(ao7)).toEqual({ uplink: 432_150_000, downlink: 145_950_000 });
    expect(tune(ao7, 1)).toEqual({ uplink: 432_175_000, downlink: 145_925_000 });
  });
  it('follows on non-inverting and is fixed on FM', () => {
    expect(tune({ ...ao7, type: 'linear' }, 145_935_000).uplink).toBe(432_135_000);
    expect(tune({ ...ao7, type: 'fm', uplink_high_hz: 0, downlink_high_hz: 0 }, 145_935_000)).toEqual({ uplink: 432_125_000, downlink: 145_925_000 });
  });
});

describe('doppler', () => {
  it('matches the server (orbit.Doppler / UplinkFor)', async () => {
    const { dopplerDown, dopplerUp } = await import('./transponder');
    // Approaching at 7 km/s: 435 MHz is heard ~10.157 kHz high.
    expect(dopplerDown(435e6, -7) - 435e6).toBeCloseTo(10157, -1);
    const up = dopplerUp(145.9e6, -7);
    expect(up).toBeLessThan(145.9e6);
    expect(dopplerDown(up, -7)).not.toBe(0);
    expect(up * (1 + 7 / 299_792.458)).toBeCloseTo(145.9e6, -1);
  });
});
