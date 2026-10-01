import { fireEvent, render, screen } from '@testing-library/svelte';
import { describe, expect, it, vi } from 'vitest';
import type { Look, TrackingStatus, Transponder } from '../../lib/types';
import FreqPanel from './FreqPanel.svelte';

const rs44: Transponder = {
  id: 3, name: 'Linear', type: 'linear_inverting', uplink_low_hz: 145_935_000, uplink_high_hz: 145_995_000,
  downlink_low_hz: 435_610_000, downlink_high_hz: 435_670_000, uplink_mode: 'LSB', downlink_mode: 'USB', uplink_band: 'Sub',
};
const look = (el: number, rr: number): Look => ({
  time: '2026-09-30T12:00:00Z', az: 90, el, range_km: 2000, range_rate_kms: rr, lat: 20, lon: -99, alt_km: 1500,
});

describe('FreqPanel', () => {
  it('previews Doppler-corrected frequencies for the passband position', () => {
    render(FreqPanel, {
      tp: rs44, look: look(30, -5), pass: null, now: new Date(), live: null, position: 435_640_000, onposition: vi.fn(),
    });
    // Approaching at 5 km/s: 435.640 MHz heard +7.266 kHz; the 2 m uplink −2.434 kHz.
    expect(screen.getByTestId('downlink-freq')).toHaveAccessibleName('Downlink 435.64727 MHz');
    expect(screen.getByTestId('uplink-freq')).toHaveAccessibleName('Uplink 145.96257 MHz');
    expect(screen.getByText('Doppler +7.266 kHz')).toBeInTheDocument();
    expect(screen.getByText('INV')).toBeInTheDocument();
  });

  it('parks on the AOS Doppler below the horizon, like the tracker', () => {
    render(FreqPanel, {
      tp: rs44, look: look(-20, 3), aosLook: look(0, -6), now: new Date('2026-09-30T11:50:00Z'),
      pass: { norad_id: 44909, aos: '2026-09-30T12:00:00Z', tca: '2026-09-30T12:08:00Z', los: '2026-09-30T12:16:00Z',
        aos_az: 150, tca_az: 90, los_az: 20, max_el: 40, duration_s: 960 },
      live: null, position: 435_640_000, onposition: vi.fn(),
    });
    expect(screen.getByText(/Doppler \+8\.71\d kHz/)).toBeInTheDocument();
    expect(screen.getByTestId('pass-clock')).toHaveTextContent('AOS Doppler · AOS in 10:00');
  });

  it('shows the tracker when it runs', () => {
    const live = {
      state: 'tracking', simulate: false, stop_at_los: true, updates: 4, downlink_sat_hz: 435_650_000, uplink_sat_hz: 145_955_000,
      downlink_hz: 435_655_000, uplink_hz: 145_953_000, downlink_shift_hz: 5000, uplink_shift_hz: -2000,
    } as TrackingStatus;
    render(FreqPanel, { tp: rs44, look: look(30, -5), pass: null, now: new Date(), live, position: 0, onposition: vi.fn() });
    expect(screen.getByTestId('downlink-freq')).toHaveAccessibleName('Downlink 435.65500 MHz');
    expect(screen.getByText('Doppler +5.000 kHz')).toBeInTheDocument();
  });

  it('moves within the passband and clamps at its edges', async () => {
    const onposition = vi.fn();
    render(FreqPanel, { tp: rs44, look: null, pass: null, now: new Date(), live: null, position: 435_669_500, onposition });
    await fireEvent.click(screen.getByText('+1 kHz'));
    expect(onposition).toHaveBeenLastCalledWith(435_670_000);
    await fireEvent.click(screen.getByText('−100 Hz'));
    expect(onposition).toHaveBeenLastCalledWith(435_669_400);
  });
});

describe('FreqPanel with a beacon', () => {
  it('shows the downlink only and says receive only', () => {
    const beacon: Transponder = { id: 11, name: 'Mode U - Beacon', type: 'beacon', uplink_low_hz: 0, downlink_low_hz: 435_605_000, uplink_mode: '', downlink_mode: 'CW' };
    render(FreqPanel, { tp: beacon, look: look(30, -5), pass: null, now: new Date(), live: null, position: 435_605_000, onposition: vi.fn() });
    expect(screen.getByTestId('downlink-freq')).toHaveAccessibleName('Downlink 435.61226 MHz');
    expect(screen.queryByTestId('uplink-freq')).toBeNull();
    expect(screen.getByTestId('rx-only')).toHaveTextContent('RX ONLY');
  });
});
