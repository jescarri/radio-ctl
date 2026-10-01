import { render, screen } from '@testing-library/svelte';
import { describe, expect, it } from 'vitest';
import type { Look, Pass } from '../../lib/types';
import AzElDisplay from './AzElDisplay.svelte';

const look = (t: string, az: number, el: number): Look => ({
  time: t, az, el, range_km: 1500, range_rate_kms: -3.2, lat: 0, lon: 0, alt_km: 500,
});
const pass: Pass = {
  norad_id: 1, aos: '2026-09-30T12:10:00Z', tca: '2026-09-30T12:15:00Z', los: '2026-09-30T12:20:00Z',
  aos_az: 141.7, tca_az: 90, los_az: 20, max_el: 42, duration_s: 600,
};

describe('AzElDisplay', () => {
  it('shows live azimuth and elevation and follows updates with a trend', async () => {
    const { rerender } = render(AzElDisplay, {
      look: look('2026-09-30T12:12:00Z', 123.44, 20.04), pass, now: new Date('2026-09-30T12:12:00Z'), live: true,
    });
    expect(screen.getByTestId('az-value')).toHaveAttribute('aria-label', 'Azimuth 123.4 degrees');
    expect(screen.getByTestId('el-value')).toHaveAttribute('aria-label', 'Elevation 20.0 degrees');
    expect(screen.getByTestId('azel-live')).toBeInTheDocument();
    expect(screen.getByTestId('azel')).toHaveTextContent('SE');
    expect(screen.getByTestId('azel')).toHaveTextContent('approaching');

    await rerender({ look: look('2026-09-30T12:12:01Z', 123.9, 20.6), pass, now: new Date('2026-09-30T12:12:01Z'), live: true });
    expect(screen.getByTestId('az-value')).toHaveAttribute('aria-label', 'Azimuth 123.9 degrees');
    expect(screen.getByTestId('el-trend')).toHaveTextContent('▲ rising');

    await rerender({ look: look('2026-09-30T12:12:02Z', 124.3, 20.1), pass, now: new Date('2026-09-30T12:12:02Z'), live: true });
    expect(screen.getByTestId('el-trend')).toHaveTextContent('▼ setting');
  });

  it('below the horizon says where the satellite will rise', () => {
    render(AzElDisplay, { look: look('2026-09-30T12:00:00Z', 300, -25), pass, now: new Date('2026-09-30T12:00:00Z'), live: false });
    expect(screen.getByTestId('azel-aos')).toHaveTextContent('Point to 142° SE — rises in 10:00, max 42°');
    expect(screen.queryByTestId('azel-live')).toBeNull();
  });
});
