import { describe, expect, it } from 'vitest';
import { parseCSV, repeatersFromCSV } from './csv';

describe('CSV', () => {
  it('handles quotes and CRLF', () => {
    expect(parseCSV('a,"b, c","say ""hi"""\r\n1,2,3\r\n')).toEqual([['a', 'b, c', 'say "hi"'], ['1', '2', '3']]);
  });
  it('maps columns to repeaters', () => {
    const r = repeatersFromCSV(
      'Name,Output_MHz,Shift,Offset_kHz,Tone_Hz,Callsign,Location\n' +
        'Club,147.120,+,600,100.0,W6ABC,Hill\nUHF,444.100,,,,,\nSimplex rpt,146.52,simplex,,,,\n',
    );
    expect(r.errors).toEqual([]);
    expect(r.repeaters[0]).toMatchObject({ name: 'Club', output_hz: 147_120_000, shift: '+', offset_hz: 600_000, tone_hz: 100, tone_mode: 'tone', callsign: 'W6ABC' });
    expect(r.repeaters[1]).toMatchObject({ output_hz: 444_100_000, shift: '', tone_mode: 'none' }); // server fills shift
    expect(r.repeaters[2].shift).toBe('none');
  });
  it('reports bad rows and headers', () => {
    expect(repeatersFromCSV('foo,bar\n1,2').errors[0]).toMatch(/header/);
    const r = repeatersFromCSV('name,output_mhz,shift\nA,,\nB,145.2,?\n');
    expect(r.errors).toEqual(['line 2: needs a name and an output frequency', 'line 3: shift must be +, - or none']);
  });
});
