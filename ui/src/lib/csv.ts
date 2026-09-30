// Repeater list import from CSV (spreadsheets, repeater-directory exports).
// Columns by header name (case-insensitive, any order):
//   name, output_mhz | output_hz, shift (+ - none), offset_khz | offset_hz,
//   tone_hz, tone_mode (none tone tsql), callsign, location, notes
// Missing shift/offset are filled by the server from the band plan.
import type { Repeater, Shift, ToneMode } from './types';

/** Splits CSV text into rows, honouring "quoted, fields" and "" escapes. */
export function parseCSV(text: string): string[][] {
  const rows: string[][] = [];
  let row: string[] = [];
  let field = '';
  let quoted = false;
  for (let i = 0; i < text.length; i++) {
    const c = text[i];
    if (quoted) {
      if (c === '"' && text[i + 1] === '"') {
        field += '"';
        i++;
      } else if (c === '"') {
        quoted = false;
      } else {
        field += c;
      }
      continue;
    }
    if (c === '"') quoted = true;
    else if (c === ',') {
      row.push(field);
      field = '';
    } else if (c === '\n' || c === '\r') {
      if (c === '\r' && text[i + 1] === '\n') i++;
      row.push(field);
      if (row.some((f) => f.trim() !== '')) rows.push(row);
      row = [];
      field = '';
    } else field += c;
  }
  row.push(field);
  if (row.some((f) => f.trim() !== '')) rows.push(row);
  return rows;
}

export interface CsvResult {
  repeaters: Repeater[];
  errors: string[];
}

export function repeatersFromCSV(text: string): CsvResult {
  const rows = parseCSV(text);
  const out: CsvResult = { repeaters: [], errors: [] };
  if (rows.length === 0) {
    out.errors.push('empty file');
    return out;
  }
  const head = rows[0].map((h) => h.trim().toLowerCase());
  const col = (row: string[], ...names: string[]) => {
    for (const n of names) {
      const i = head.indexOf(n);
      if (i >= 0 && row[i] !== undefined && row[i].trim() !== '') return row[i].trim();
    }
    return '';
  };
  if (!head.includes('name') || !(head.includes('output_mhz') || head.includes('output_hz'))) {
    out.errors.push('the header needs at least "name" and "output_mhz" (or "output_hz")');
    return out;
  }
  rows.slice(1).forEach((row, i) => {
    const line = i + 2;
    const name = col(row, 'name');
    const mhz = col(row, 'output_mhz');
    const output = mhz ? Math.round(Number(mhz) * 1e6) : Number(col(row, 'output_hz'));
    if (!name || !Number.isFinite(output) || output <= 0) {
      out.errors.push(`line ${line}: needs a name and an output frequency`);
      return;
    }
    const shiftRaw = col(row, 'shift');
    const shift = (shiftRaw === '' ? '' : shiftRaw === '0' || shiftRaw.toLowerCase() === 'simplex' ? 'none' : shiftRaw) as Shift | '';
    if (shift !== '' && shift !== '+' && shift !== '-' && shift !== 'none') {
      out.errors.push(`line ${line}: shift must be +, - or none`);
      return;
    }
    const khz = col(row, 'offset_khz');
    const offset = khz ? Math.round(Number(khz) * 1000) : Number(col(row, 'offset_hz') || 0);
    const tone = Number(col(row, 'tone_hz') || 0);
    const toneMode = (col(row, 'tone_mode').toLowerCase() || (tone ? 'tone' : 'none')) as ToneMode;
    const r: Repeater = {
      name, output_hz: output, shift: shift as Shift, offset_hz: offset, tone_mode: toneMode,
      callsign: col(row, 'callsign'), location: col(row, 'location'), notes: col(row, 'notes'),
    };
    if (tone) r.tone_hz = tone;
    out.repeaters.push(r);
  });
  return out;
}
