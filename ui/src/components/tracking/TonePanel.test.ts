import { render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { testRadio } from '../../lib/testing';
import type { Satellite, TrackingStatus, Transponder } from '../../lib/types';
import TonePanel from './TonePanel.svelte';

const fm = (t: Partial<Transponder>): Transponder => ({
  id: 5, name: 'FM', type: 'fm', uplink_low_hz: 145_850_000, downlink_low_hz: 436_795_000, uplink_mode: 'FM',
  downlink_mode: 'FM', uplink_band: 'Sub', ...t,
});
const sat = (tp: Transponder): Satellite => ({ id: 2, name: 'SO-50', norad_id: 27607, status: 'active', transponders: [tp] });

describe('TonePanel', () => {
  it('shows a tone read from SatNOGS with its source text', () => {
    const { radio } = testRadio();
    const tp = fm({ tone_hz: 67, tone_source: 'satnogs', notes: 'Mode V/U FM Voice CTCSS 67.0 Hz' });
    render(TonePanel, { radio, sat: sat(tp), tp, live: null, onsaved: vi.fn() });
    expect(screen.getByTestId('tone-value')).toHaveTextContent('CTCSS 67.0 Hz');
    expect(screen.getByTestId('tone-source')).toHaveTextContent('SatNOGS DB: “Mode V/U FM Voice CTCSS 67.0 Hz”');
  });

  it('warns when an FM satellite has no known tone', () => {
    const { radio } = testRadio();
    const tp = fm({});
    render(TonePanel, { radio, sat: sat(tp), tp, live: null, onsaved: vi.fn() });
    expect(screen.getByTestId('tone-panel')).toHaveTextContent('⚠ Unknown');
    expect(screen.getByTestId('tone-source')).toHaveTextContent(/Neither SatNOGS nor your catalog/);
  });

  it('says so when SatNOGS states no tone is needed', () => {
    const { radio } = testRadio();
    const tp = fm({ tone_source: 'satnogs', notes: 'Mode U/V FM Voice (no CTCSS any longer)' });
    render(TonePanel, { radio, sat: sat(tp), tp, live: null, onsaved: vi.fn() });
    expect(screen.getByTestId('tone-panel')).toHaveTextContent('No tone');
    expect(screen.getByTestId('tone-source')).toHaveTextContent('no CTCSS any longer');
  });

  it('checks the radio while tracking', () => {
    const { radio } = testRadio();
    radio.state!.bands.Sub = { ...radio.state!.bands.Sub, tone_on: false, tone_hz: 88.5 };
    const tp = fm({ tone_hz: 67, tone_source: 'manual' });
    const live = { state: 'tracking', simulate: false, transponder_id: 5 } as TrackingStatus;
    render(TonePanel, { radio, sat: sat(tp), tp, live, onsaved: vi.fn() });
    expect(screen.getByTestId('tone-radio')).toHaveTextContent('⚠ Radio Sub: tone off — expected 67.0 Hz');
  });

  it('sets a tone by hand and re-applies it to a running session', async () => {
    const { radio, api } = testRadio();
    const tp = fm({});
    const updated = sat({ ...tp, tone_hz: 67, tone_source: 'manual' });
    vi.mocked(api.updateTransponder).mockResolvedValue(updated);
    const onsaved = vi.fn();
    const live = { state: 'tracking', simulate: false, transponder_id: 5, downlink_sat_hz: 436_795_000, stop_at_los: true } as TrackingStatus;
    render(TonePanel, { radio, sat: sat(tp), tp, live, onsaved });
    const user = userEvent.setup();
    await user.click(screen.getByTestId('tone-edit'));
    await user.selectOptions(screen.getByTestId('tone-select'), '67');
    await user.click(screen.getByTestId('tone-save'));
    expect(api.updateTransponder).toHaveBeenCalledWith(2, 5, expect.objectContaining({ tone_hz: 67, tone_source: 'manual' }));
    expect(onsaved).toHaveBeenCalledWith(updated);
    expect(api.startTracking).toHaveBeenCalledWith(expect.objectContaining({ satellite_id: 2, transponder_id: 5, downlink_hz: 436_795_000 }));
    expect(await screen.findByRole('status')).toHaveTextContent('Tone 67.0 Hz set on the radio.');
  });
});
