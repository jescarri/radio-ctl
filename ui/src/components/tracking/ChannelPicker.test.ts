import { fireEvent, render, screen } from '@testing-library/svelte';
import { describe, expect, it, vi } from 'vitest';
import type { Satellite } from '../../lib/types';
import ChannelPicker from './ChannelPicker.svelte';

const rs44: Satellite = {
  id: 3, name: 'RS-44', norad_id: 44909, status: 'active', transponders: [
    { id: 10, name: 'Mode V-U - Transponder', type: 'linear_inverting', uplink_low_hz: 145_935_000, uplink_high_hz: 145_995_000,
      downlink_low_hz: 435_610_000, downlink_high_hz: 435_670_000, uplink_mode: 'LSB', downlink_mode: 'USB' },
    { id: 11, name: 'Mode U - Beacon', type: 'beacon', uplink_low_hz: 0, downlink_low_hz: 435_605_000, uplink_mode: '', downlink_mode: 'CW' },
    { id: 12, name: 'Mode U Audio', type: 'beacon', uplink_low_hz: 0, downlink_low_hz: 435_660_000, uplink_mode: '', downlink_mode: 'USB',
      notes: 'Mode U Audio (data: BPSK 19200 Bd)' },
  ],
};

describe('ChannelPicker', () => {
  it('lists every channel with what it is', () => {
    render(ChannelPicker, { sat: rs44, selected: 10, liveId: 10, onpick: vi.fn() });
    const cards = screen.getAllByRole('radio');
    expect(cards).toHaveLength(3);
    expect(cards[0]).toHaveAttribute('aria-checked', 'true');
    expect(cards[0]).toHaveTextContent('SSB ⇅');
    expect(cards[0]).toHaveTextContent('Linear transponder, inverting');
    expect(cards[0]).toHaveTextContent('↑ 145.935–145.995 LSB');
    expect(cards[0]).toHaveTextContent('● LIVE');
    expect(cards[1]).toHaveTextContent('Beacon (listen)');
    expect(cards[1]).toHaveTextContent('RX only');
    expect(cards[1]).not.toHaveTextContent('↑');
    expect(cards[2]).toHaveTextContent('DATA');
    expect(cards[2]).toHaveTextContent('Telemetry (listen)');
  });

  it('switches by click and arrow keys', async () => {
    const onpick = vi.fn();
    render(ChannelPicker, { sat: rs44, selected: 10, onpick });
    await fireEvent.click(screen.getByTestId('channel-2'));
    expect(onpick).toHaveBeenLastCalledWith(expect.objectContaining({ id: 11 }));
    await fireEvent.keyDown(screen.getByTestId('channel-1'), { key: 'ArrowLeft' });
    expect(onpick).toHaveBeenLastCalledWith(expect.objectContaining({ id: 12 }));
  });
});

describe('channel labels', () => {
  it('names what each listen-only channel carries', async () => {
    const { channelKind } = await import('../../lib/transponder');
    const b = (name: string, mode: string, notes = '') =>
      channelKind({ name, type: 'beacon', uplink_low_hz: 0, downlink_low_hz: 145_800_000, uplink_mode: '', downlink_mode: mode, notes });
    expect(b('Mode V-V FM (crew R2+3)', 'FM').label).toBe('Voice downlink (listen)');
    expect(b('Mode V APRS', 'FM', 'Mode V APRS (data: AFSK 1200 Bd)').chip).toBe('APRS');
    expect(b('Mode U - SSTV - Robot-36', 'FM', '(data: SSTV)').chip).toBe('SSTV');
    expect(b('Mode U - Beacon', 'CW').label).toBe('Beacon (listen)');
    expect(b('Mode U Audio', 'USB', 'Mode U Audio (data: BPSK 19200 Bd)').label).toBe('Telemetry (listen)');
  });
});
