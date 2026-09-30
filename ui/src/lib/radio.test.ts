import { describe, expect, it } from 'vitest';
import { testRadio } from './testing';

describe('Radio event handling', () => {
  it('applies band-keyed events', () => {
    const { radio } = testRadio();
    radio.apply({ kind: 'freq', vfo: 'Sub', hz: 435_310_000, source: 'radio' });
    radio.apply({ kind: 'mode', vfo: 'Main', mode: 'CW', width: 600 });
    radio.apply({ kind: 'repeater', vfo: 'Main', name: 'shift', text: '-' });
    radio.apply({ kind: 'tone', vfo: 'Main', name: 'ctcss_sql', value: 100 });
    radio.apply({ kind: 'func', vfo: 'Main', name: 'TSQL', on: true });
    radio.apply({ kind: 'vfo', vfo: 'Sub', text: 'Sub' });
    radio.apply({ kind: 'meter', name: 'STRENGTH', value: 10 });
    radio.apply({ kind: 'satellite', name: 'SATMODE', on: true });
    const s = radio.state!;
    expect(s.bands.Sub.freq_hz).toBe(435_310_000);
    expect(s.bands.Main).toMatchObject({ mode: 'CW', narrow: true, shift: '-', tsql_hz: 100, tsql_on: true });
    expect(radio.band).toBe('Sub');
    expect(s.smeter_db).toBe(10);
    expect(s.sat_mode).toBe(true);
    expect(radio.log[0].text).toBe('satellite mode on');
  });

  it('shows the unknown current VFO in the MAIN slot (read-only)', () => {
    const { radio } = testRadio();
    radio.state!.bands = { currVFO: { ...radio.state!.bands.Main, freq_hz: 145_000_000 } };
    radio.state!.band = 'currVFO';
    expect(radio.band).toBe('Main');
    expect(radio.display('Main').freq_hz).toBe(145_000_000);
    expect(radio.display('Sub').freq_hz).toBe(0);
  });

  it('bumps the catalog version and refreshes after presets', async () => {
    const { radio, api } = testRadio();
    radio.apply({ kind: 'catalog', name: 'satellite', text: 'created' });
    expect(radio.catalogVersion).toBe(1);
    radio.apply({ kind: 'preset', name: 'SO-50' });
    expect(api.state).toHaveBeenCalled();
  });

  it('records failures for the status line', async () => {
    const { radio } = testRadio();
    const r = await radio.run('tune', () => Promise.reject(new Error('Command rejected by the rig')));
    expect(r).toBeUndefined();
    expect(radio.lastError).toBe('tune: Command rejected by the rig');
  });
});
