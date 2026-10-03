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
    | 'repeater' | 'tone' | 'memory' | 'satellite' | 'preset' | 'catalog' | 'state'
    | 'band_squelch' | 'tx'
    | 'tnc.frame' | 'tnc.state' | 'tnc.session' | 'aprs.station' | 'aprs.message';
  vfo?: string;
  hz?: number;
  mode?: string;
  width?: number;
  name?: string;
  value?: number;
  on?: boolean;
  text?: string;
  source?: 'cat' | 'radio' | 'arbiter' | 'software' | 'ftdi';
  /** TNC/APRS payload (frame, station, message, session, status). */
  data?: unknown;
}

/** One meter reading (audio.Level). */
export interface AudioLevel {
  rms_dbfs: number;
  peak_dbfs: number;
  clip: boolean;
}

/** One receiver in the audio hub status. */
export interface AudioBand {
  band: 'main' | 'sub';
  squelch_open: boolean;
  gate_open: boolean;
  override: 'auto' | 'open';
  level: AudioLevel;
  hiss_dbfs?: number;
  mode?: string;
}

/** GET /api/v1/audio .status, and the ~10 Hz "audio" WebSocket push. */
export interface AudioStatus {
  running: boolean;
  error?: string;
  backend: string;
  capture: string;
  playback?: string;
  tx_audio: boolean;
  squelch_source: 'software' | 'ftdi' | 'off';
  sat_mode: boolean;
  bands: [AudioBand, AudioBand];
  tx: { source?: string; level: AudioLevel; running: boolean; error?: string };
  blocks: number;
  restarts: number;
}

export interface AudioState {
  enabled: boolean;
  webrtc?: boolean;
  status?: AudioStatus;
}

/** GET /api/v1/tx: the TX arbiter. */
export interface TXState {
  available: boolean;
  allow_transmit: boolean;
  enabled?: boolean;
  tnc_enabled?: boolean;
  callsign?: string;
  tx_audio?: boolean;
  lease?: { owner: string; kind: 'voice' | 'tnc'; since: string; expires: string };
  ready?: boolean;
  blocked?: string;
  last_denial?: string;
  voice_tot_s?: number;
  data_tot_s?: number;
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

// --- TNC / APRS (ADR-0001) ---------------------------------------------------

export interface TNCChannel {
  enabled: boolean;
  modem: number;
}

export interface TNCProfile {
  name: string;
  description: string;
  channels: [TNCChannel, TNCChannel];
  path: string[] | null;
  txdelay: number;
  txtail: number;
  satellite?: boolean;
  default: TNCFrequencies;
}

export interface TNCFrequencies {
  main_hz: number;
  sub_hz: number;
}

export interface TNCLevel {
  level: number;
  mark?: number;
  space?: number;
  from?: string;
  updated?: string;
}

/** GET /api/v1/tnc */
export interface TNCStatus {
  available: boolean;
  enabled: boolean;
  state: 'stopped' | 'starting' | 'running' | 'restarting' | 'failed';
  message?: string;
  pid?: number;
  starts: number;
  profile: string;
  callsign?: string;
  agw: boolean;
  version?: string;
  levels: [TNCLevel, TNCLevel];
  tx_audio: string;
  tx_blocked?: string;
  heard: number;
  sent: number;
  profiles: TNCProfile[];
  frequencies: TNCFrequencies;
  profile_frequencies: Record<string, TNCFrequencies>;
  /** What is wrong with the radio for the running profile (empty = ready). */
  radio?: string[];
}

export interface APRSPacket {
  src: string;
  dst: string;
  path?: string[];
  raw: string;
  type: string;
  position?: { lat: number; lon: number; ambiguity?: number };
  symbol_table?: string;
  symbol_code?: string;
  comment?: string;
  status?: string;
  object?: string;
  message?: { addressee: string; kind: string; text?: string; id?: string };
  error?: string;
}

/** One monitor frame (tnc.frame events). */
export interface TNCFrame {
  id: number;
  t: string;
  channel: number;
  dir: 'rx' | 'tx';
  kind: string;
  text: string;
  aprs?: APRSPacket;
  error?: string;
}

export interface APRSStation {
  call: string;
  last_heard: string;
  first_heard: string;
  packets: number;
  channel: number;
  via?: string;
  path?: string;
  type: string;
  lat?: number;
  lon?: number;
  symbol?: string;
  course?: number;
  speed_kmh?: number;
  altitude_m?: number;
  comment?: string;
  status?: string;
  weather?: Record<string, number>;
  owner?: string;
  killed?: boolean;
  last_raw?: string;
}

export interface APRSPosition {
  t: string;
  lat: number;
  lon: number;
}

export interface APRSMessage {
  id: number;
  t: string;
  direction: 'in' | 'out';
  src: string;
  dst: string;
  text: string;
  msgid?: string;
  kind: string;
  state: 'queued' | 'sent' | 'acked' | 'rejected' | 'failed' | 'received';
  tries: number;
  reason?: string;
  channel: number;
}

export interface SessionLine {
  t: string;
  dir: 'in' | 'out' | 'sys';
  text: string;
}

export interface TNCSession {
  remote: string;
  via?: string[];
  state: 'connecting' | 'connected' | 'disconnected';
  incoming: boolean;
  since: string;
  lines?: SessionLine[];
}
