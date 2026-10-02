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

/** beacon: receive only (beacon, telemetry) — one downlink, no uplink.
 *  simplex: half duplex on one band (APRS digipeater) — one receiver, the
 *  uplink through the duplex offset. */
export type TransponderType = 'fm' | 'simplex' | 'linear' | 'linear_inverting' | 'beacon';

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
  /** satnogs (read from the SatNOGS description; with no tone_hz: SatNOGS says
   * none is needed), manual, or absent (unknown). */
  tone_source?: 'satnogs' | 'manual';
  uplink_band?: BandKey;
  notes?: string;
  satnogs_uuid?: string;
}

export interface Satellite {
  id?: number;
  name: string;
  norad_id?: number;
  status: 'active' | 'inactive' | 'unknown';
  notes?: string;
  favorite?: boolean;
  /** manual, satnogs (kept up to date by catalog syncs) or edited. */
  source?: 'manual' | 'satnogs' | 'edited';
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
  tles?: number;
}

// --- satellite tracking ------------------------------------------------------

/** The operator's QTH (store.Station). */
export interface Station {
  name?: string;
  lat: number;
  lon: number;
  alt_m: number;
  grid?: string;
  min_el: number;
  source?: 'manual' | 'grid' | 'browser' | 'map';
}

export interface CatalogTransmitter {
  uuid: string;
  norad_id: number;
  description: string;
  type: 'Transmitter' | 'Transceiver' | 'Transponder' | string;
  alive: boolean;
  status: string;
  uplink_low?: number;
  uplink_high?: number;
  downlink_low?: number;
  downlink_high?: number;
  downlink_drift?: number;
  mode?: string;
  uplink_mode?: string;
  invert?: boolean;
  baud?: number;
  service?: string;
  ic910?: 'duplex' | 'simplex' | 'rx' | '';
  match: boolean;
}

/** A SatNOGS catalog satellite (satdb.Entry). */
export interface CatalogEntry {
  norad_id: number;
  name: string;
  names?: string;
  status: string;
  operator?: string;
  countries?: string;
  website?: string;
  launched?: string;
  updated?: string;
  designation?: string;
  ic910?: 'duplex' | 'simplex' | 'rx' | '';
  has_tle: boolean;
  tle_epoch?: string;
  my_id?: number;
  transmitters: CatalogTransmitter[];
}

export interface CatalogFilter {
  q?: string;
  ic910?: boolean;
  rx?: boolean;
  alive?: boolean;
  status?: string;
  type?: string;
  mode?: string;
  band?: string;
  has_tle?: boolean;
  mine?: boolean;
  limit?: number;
  offset?: number;
}

export interface SyncStatus {
  what: string;
  synced_at?: string;
  attempted?: string;
  ok: boolean;
  message?: string;
  count: number;
}

export interface CatalogStatus {
  offline: boolean;
  catalog: SyncStatus;
  tle: SyncStatus;
  satellites: number;
  transmitters: number;
  tles: number;
  running?: string[];
  sources: Record<string, string>;
}

export interface TLE {
  norad_id: number;
  name?: string;
  line1: string;
  line2: string;
  epoch: string;
  source: string;
  fetched_at: string;
}

/** The satellite seen from the station at one instant (orbit.Look). */
export interface Look {
  time: string;
  az: number;
  el: number;
  range_km: number;
  range_rate_kms: number;
  lat: number;
  lon: number;
  alt_km: number;
}

export interface Pass {
  norad_id: number;
  name?: string;
  aos: string;
  tca: string;
  los: string;
  aos_az: number;
  tca_az: number;
  los_az: number;
  max_el: number;
  duration_s: number;
  in_progress?: boolean;
}

export interface PassEntry extends Pass {
  satellite_id?: number;
  satellite: string;
  favorite?: boolean;
}

export interface PassesResponse {
  station: Station;
  now: string;
  hours: number;
  min_el: number;
  passes: PassEntry[];
  unavailable: Record<string, string>;
}

export interface Position {
  norad_id: number;
  satellite_id?: number;
  name: string;
  favorite?: boolean;
  look: Look;
  footprint_deg: number;
}

export interface TrackResponse {
  norad_id: number;
  from: string;
  to: string;
  step_s: number;
  points: Look[];
  pass?: Pass;
  has_station: boolean;
}

export interface DopplerInfo {
  transponder_id: number;
  transponder: string;
  downlink_hz: number;
  uplink_hz: number;
  downlink_shift_hz: number;
  uplink_shift_hz: number;
}

export interface OrbitInfo {
  norad_id: number;
  name: string;
  look: Look;
  footprint_deg: number;
  period_min: number;
  tle_epoch: string;
  has_station: boolean;
  next_pass?: Pass;
  /** Look angles at the next AOS, while the satellite is below the horizon. */
  aos_look?: Look;
  satellite_id?: number;
  satellite?: string;
  doppler?: DopplerInfo[];
}

export type TrackingState = 'idle' | 'waiting' | 'tracking' | 'paused' | 'ended';

/** The Doppler tracker (tracker.Status), pushed over /ws every second. */
export interface TrackingStatus {
  state: TrackingState;
  reason?: string;
  simulate: boolean;
  satellite_id?: number;
  transponder_id?: number;
  satellite?: string;
  transponder?: string;
  norad_id?: number;
  type?: TransponderType;
  uplink_mode?: string;
  downlink_mode?: string;
  tone_hz?: number;
  tone_source?: 'satnogs' | 'manual';
  stop_at_los: boolean;
  look?: Look;
  pass?: Pass;
  downlink_sat_hz?: number;
  uplink_sat_hz?: number;
  downlink_hz?: number;
  uplink_hz?: number;
  downlink_shift_hz: number;
  uplink_shift_hz: number;
  downlink_band?: BandKey;
  uplink_band?: BandKey;
  fm_offset_hz?: number;
  updates: number;
  last_error?: string;
  started?: string;
  updated?: string;
}
