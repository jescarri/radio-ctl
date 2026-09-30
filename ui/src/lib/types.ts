// Wire types of the radio-ctl API (internal/api, internal/rig, internal/store).

export type BandKey = 'Main' | 'Sub';

/** What one IC-910 receiver's display shows (rig.Display). */
export interface BandDisplay {
  freq_hz: number;
  mode: string; // LSB USB CW FM, '' = unknown
  width_hz: number;
  narrow: boolean;
  shift?: string; // 'None' (simplex), '+', '-'; absent = unknown
  offset_hz?: number;
  tone_hz?: number;
  tsql_hz?: number;
  tone_on: boolean;
  tsql_on: boolean;
}

/** GET /api/v1/state (rig.State). */
export interface RadioState {
  current_vfo: string;
  band: string; // 'Main' | 'Sub' | 'currVFO' (unknown, e.g. --read-only)
  bands: Record<string, BandDisplay>;
  split: boolean;
  tx_vfo: string;
  sat_mode: boolean;
  bandscope: boolean;
  ptt: boolean;
  squelch_open: boolean;
  smeter_raw: number;
  smeter_db: number;
  levels: Record<string, number>;
  funcs: Record<string, boolean>;
  tuning_step_hz?: number;
  mem_channel?: number;
  rit_select?: number;
  agc?: number;
  transmit_enabled: boolean;
  updated: string;
}

export interface Info {
  model: string;
  version: string;
  device: string;
  baud: number;
  read_only: boolean;
  transmit_enabled: boolean;
}

/** One bus event pushed over /ws (rig.Event). */
export interface RadioEvent {
  kind:
    | 'freq' | 'mode' | 'vfo' | 'ptt' | 'squelch' | 'meter' | 'level' | 'func' | 'split'
    | 'repeater' | 'tone' | 'memory' | 'satellite' | 'preset' | 'catalog' | 'state';
  vfo?: string;
  hz?: number;
  mode?: string;
  width?: number;
  name?: string;
  value?: number;
  on?: boolean;
  text?: string;
  source?: 'cat' | 'radio';
}

export type TransponderType = 'fm' | 'linear' | 'linear_inverting';

export interface Transponder {
  id?: number;
  name: string;
  type: TransponderType;
  uplink_low_hz: number;
  uplink_high_hz?: number;
  downlink_low_hz: number;
  downlink_high_hz?: number;
  uplink_mode: string;
  downlink_mode: string;
  tone_hz?: number;
  uplink_band?: BandKey;
  notes?: string;
}

export interface Satellite {
  id?: number;
  name: string;
  norad_id?: number;
  status: 'active' | 'inactive' | 'unknown';
  notes?: string;
  transponders: Transponder[];
}

export type ToneMode = 'none' | 'tone' | 'tsql';
export type Shift = '+' | '-' | 'none';

export interface Repeater {
  id?: number;
  name: string;
  callsign?: string;
  output_hz: number;
  shift: Shift;
  offset_hz: number;
  tone_mode: ToneMode;
  tone_hz?: number;
  band?: '' | BandKey;
  narrow?: boolean;
  memory?: number;
  location?: string;
  notes?: string;
}

export interface Simplex {
  id?: number;
  name: string;
  freq_hz: number;
  mode: string;
  band?: '' | BandKey;
  memory?: number;
  notes?: string;
}

export interface ApplyResult {
  applied: string;
  steps: string[];
  state: RadioState;
}

export interface ImportResult {
  mode: 'merge' | 'replace';
  satellites: { created: number; updated: number };
  repeaters: { created: number; updated: number };
  simplex: { created: number; updated: number };
  settings: number;
}
