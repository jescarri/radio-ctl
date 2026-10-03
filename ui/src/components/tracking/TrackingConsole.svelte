<script lang="ts">
  import { onMount, untrack, type Snippet } from 'svelte';
  import { clock, compass } from '../../lib/geo';
  import type { Radio } from '../../lib/radio.svelte';
  import { isEditable } from '../../lib/keyboard';
  import { footprintDeg, lookAt } from '../../lib/replay';
  import { selection } from '../../lib/selection.svelte';
  import { downlinkRange, isBeacon, isLinear, isSimplex, isSingle, tune } from '../../lib/transponder';
  import type { Look, OrbitInfo, Pass, PassEntry, Position, Satellite, Station, Transponder } from '../../lib/types';
  import Modal from '../common/Modal.svelte';
  import SyncTLEButton from '../common/SyncTLEButton.svelte';
  import FreqPanel from './FreqPanel.svelte';
  import PassList from './PassList.svelte';
  import PassTNC from './PassTNC.svelte';
  import PassReplay from './PassReplay.svelte';
  import AzElDisplay from './AzElDisplay.svelte';
  import ChannelPicker from './ChannelPicker.svelte';
  import SkyPlot from './SkyPlot.svelte';
  import StationForm from './StationForm.svelte';
  import TonePanel from './TonePanel.svelte';
  import WorldMap from './WorldMap.svelte';

  // radioPanel is the shell's shared front panel (docs/DESIGN.md, UI
  // constraints); this page places it after satellite, channel and tone.
  let { radio, radioPanel }: { radio: Radio; radioPanel?: Snippet } = $props();

  let station = $state<Station | null>(null);
  let stationChecked = $state(false);
  let sats = $state<Satellite[]>([]);
  let positions = $state<Position[]>([]);
  let passes = $state<PassEntry[]>([]);
  let unavailable = $state<Record<string, string>>({});
  let groundTrack = $state<Look[]>([]);
  let sky = $state<{ points: Look[]; pass: Pass | null }>({ points: [], pass: null });
  let orbit = $state<OrbitInfo | null>(null);
  let now = $state(new Date());
  let hours = $state(24);
  let favoritesOnly = $state(false);
  let stopAtLOS = $state(true);
  let position = $state(0); // passband position (satellite frame) for the preview / tracker
  let editingStation = $state(false);
  let picking = $state(false);
  let picked = $state<{ lat: number; lon: number } | null>(null);
  let message = $state('');

  const tracking = $derived(radio.tracking);
  const running = $derived(!!tracking && ['waiting', 'tracking', 'paused'].includes(tracking.state));
  const tracked = $derived(sats.filter((s) => s.norad_id && s.transponders.length));
  const selSat = $derived(sats.find((s) => s.norad_id === selection.norad) ?? null);
  const selTp = $derived(selSat?.transponders.find((t) => t.id === selection.tpId) ?? selSat?.transponders[0] ?? null);
  const live = $derived(
    running && tracking && selSat && selTp && tracking.satellite_id === selSat.id && tracking.transponder_id === selTp.id
      ? tracking
      : null,
  );
  const liveTpId = $derived(
    running && tracking && selSat && tracking.satellite_id === selSat.id ? (tracking.transponder_id ?? null) : null,
  );
  const selPos = $derived(positions.find((p) => p.norad_id === selection.norad) ?? null);
  // While the tracker runs it pushes the look every second; paused or not
  // tracking, the orbit endpoint (2 s) and the map positions (1 s) supply it.
  const liveLook = $derived(live && live.state !== 'paused' ? (live.look ?? null) : null);
  const look = $derived(liveLook ?? newest(orbit?.look, selPos?.look));
  const pass = $derived(live?.pass ?? sky.pass ?? orbit?.next_pass ?? null);
  const selName = $derived(selSat?.name ?? selPos?.name ?? '');

  // Pass prediction: the map, sky plot and antenna display show the selected
  // satellite at replay.t instead of now, stepped or played by PassReplay.
  // Samples cover AOS−20 min … LOS+20 min (the map's track); the slider
  // AOS−5 min … LOS+5 min. rate: 0 paused, else replay ms per real ms.
  interface Replay {
    norad: number;
    pass: Pass;
    points: Look[];
    from: number;
    to: number;
    t: number;
    rate: number;
  }
  let replay = $state<Replay | null>(null);
  let speed = $state(10);
  let predicting = $state(false);
  const simLook = $derived(replay ? lookAt(replay.points, replay.t) : null);
  const viewNow = $derived(replay ? new Date(replay.t) : now);
  const viewLook = $derived(replay ? simLook : look);
  const viewPass = $derived(replay ? replay.pass : pass);
  const mapPositions = $derived(
    replay && simLook
      ? [{ norad_id: replay.norad, name: selName, look: simLook, footprint_deg: footprintDeg(simLook.alt_km) }]
      : positions,
  );

  function newest(a?: Look, b?: Look): Look | null {
    if (!a) return b ?? null;
    if (!b) return a;
    return Date.parse(b.time) > Date.parse(a.time) ? b : a;
  }

  // --- loading ------------------------------------------------------------------

  async function loadStation() {
    try {
      station = await radio.api.station();
    } catch {
      station = null;
    }
    stationChecked = true;
  }
  async function loadSats() {
    const list = await radio.run('load satellites', () => radio.api.satellites());
    if (list) sats = list;
  }
  async function loadPasses() {
    if (!station) return;
    try {
      const r = await radio.api.passes({ hours, favorites: favoritesOnly });
      passes = r.passes;
      unavailable = r.unavailable ?? {};
      if (!selection.norad && passes.length) pickPass(passes[0]);
    } catch (e) {
      message = (e as Error).message;
    }
  }
  let posBusy = false;
  async function loadPositions() {
    if (posBusy || document.hidden) return;
    posBusy = true;
    try {
      positions = (await radio.api.positions()).positions;
    } catch {
      /* keep the last positions */
    } finally {
      posBusy = false;
    }
  }
  async function loadOrbit() {
    const n = selection.norad;
    if (!n || (live && live.state !== 'paused') || document.hidden) return;
    try {
      orbit = await radio.api.orbit(n);
    } catch {
      orbit = null;
    }
  }
  async function loadGroundTrack() {
    const n = selection.norad;
    if (!n) return;
    try {
      groundTrack = (await radio.api.track(n)).points;
    } catch {
      groundTrack = [];
    }
  }
  async function loadSky() {
    const n = selection.norad;
    if (!n || !station) return;
    try {
      const r = await radio.api.track(n, true);
      sky = { points: r.points, pass: r.pass ?? null };
    } catch {
      sky = { points: [], pass: null };
    }
  }

  onMount(() => {
    loadStation().then(loadPasses);
    loadSats();
    loadPositions();
    const tick = setInterval(() => {
      now = new Date();
      loadPositions();
    }, 1000);
    const slow = setInterval(() => loadOrbit(), 2000);
    const track = setInterval(() => loadGroundTrack(), 60_000);
    const pass = setInterval(() => loadPasses(), 300_000);
    return () => [tick, slow, track, pass].forEach(clearInterval);
  });

  // Reload on catalog / station / element changes pushed by the daemon.
  $effect(() => {
    void radio.catalogVersion;
    untrack(loadSats);
  });
  $effect(() => {
    void radio.orbitVersion;
    untrack(() => {
      loadStation().then(() => {
        loadPasses();
        loadSky();
      });
      loadPositions();
      loadGroundTrack();
    });
  });

  // New selection: fresh tracks and orbit, passband centred.
  $effect(() => {
    const n = selection.norad;
    untrack(() => {
      if (replay && replay.norad !== n) replay = null;
      orbit = null;
      sky = { points: [], pass: null };
      loadOrbit();
      loadGroundTrack();
      loadSky();
    });
  });
  $effect(() => {
    const tp = selTp;
    untrack(() => {
      if (live?.downlink_sat_hz) position = live.downlink_sat_hz;
      else if (tp) position = isSingle(tp) ? tp.downlink_low_hz : tune(tp).downlink;
    });
  });
  // A pass ended or a new one began: the sky plot follows.
  let skyFor = '';
  $effect(() => {
    const aos = orbit?.next_pass?.aos ?? live?.pass?.aos ?? '';
    if (aos && aos !== skyFor) {
      skyFor = aos;
      untrack(loadSky);
    }
  });
  // Follow the tracker (the operator may tune on the radio), except while
  // the slider is being moved here.
  let movedAt = 0;
  $effect(() => {
    const hz = live?.downlink_sat_hz;
    if (hz && Date.now() - movedAt > 1500) untrack(() => (position = hz));
  });
  // Show what the tracker is working on when the page opens.
  $effect(() => {
    if (running && tracking?.norad_id && !selection.norad) {
      untrack(() => selection.set(tracking.norad_id!, tracking.satellite_id, tracking.transponder_id));
    }
  });

  // Replay clock: advance while playing, stop at either end.
  $effect(() => {
    const r = replay;
    if (!r || !r.rate) return;
    let last = performance.now();
    const id = setInterval(() => {
      const n = performance.now();
      const t = Math.max(r.from, Math.min(r.to, r.t + (n - last) * r.rate));
      last = n;
      r.t = t;
      if (t === r.from || t === r.to) r.rate = 0;
    }, 100);
    return () => clearInterval(id);
  });

  // --- actions ------------------------------------------------------------------

  async function predict(p: Pass, norad = p.norad_id || selection.norad) {
    if (norad !== selection.norad) selectNorad(norad);
    const aos = Date.parse(p.aos);
    const los = Date.parse(p.los);
    predicting = true;
    const r = await radio.run('predict the pass', () =>
      radio.api.trackRange(norad, new Date(aos - 20 * 60_000), new Date(los + 20 * 60_000), 5),
    );
    predicting = false;
    if (!r || selection.norad !== norad) return;
    const from = aos - 5 * 60_000;
    const to = los + 5 * 60_000;
    const t = Date.now() > aos && Date.now() < los ? Date.now() : aos - 60_000;
    replay = { norad, pass: p, points: r.points, from, to, t: Math.max(from, t), rate: speed };
  }
  function setSpeed(v: number) {
    speed = v;
    if (replay?.rate) replay.rate = Math.sign(replay.rate) * v;
  }

  function selectNorad(norad: number) {
    const s = sats.find((x) => x.norad_id === norad);
    selection.set(norad, s?.id ?? 0, s?.transponders[0]?.id ?? 0);
  }
  function pickPass(p: PassEntry) {
    selectNorad(p.norad_id);
  }
  function selectSat(e: Event) {
    selectNorad(Number((e.currentTarget as HTMLSelectElement).value));
  }
  // Switch channel (transponder, beacon, telemetry). While tracking this
  // satellite the radio is hot-swapped to the new channel at once. The test
  // is against the channel the tracker runs, not the one shown: a card that
  // is selected but not live still switches the radio when clicked.
  let switching = $state(false);
  async function pickChannel(tp: Transponder) {
    if (!selSat || switching) return;
    const t = tracking;
    const swap = running && !!t && t.satellite_id === selSat.id && t.transponder_id !== tp.id;
    if (tp.id === selTp?.id && !swap) return;
    selection.set(selSat.norad_id!, selSat.id!, tp.id!);
    if (!swap) return;
    switching = true;
    message = '';
    const st = await radio.run(`switch to ${tp.name}`, () =>
      radio.api.startTracking({ satellite_id: selSat.id!, transponder_id: tp.id!, stop_at_los: t!.stop_at_los }),
    );
    switching = false;
    if (st) {
      radio.tracking = st;
      position = st.downlink_sat_hz ?? position;
      message = isBeacon(tp)
        ? `Listening to ${tp.name} on ${st.downlink_band} — receive only.`
        : isSimplex(tp)
          ? `Switched to ${tp.name}: ${st.downlink_band}, half duplex through the duplex offset.`
          : `Switched to ${tp.name}: downlink ${st.downlink_band}, uplink ${st.uplink_band}.`;
    }
  }
  // Satellites entered or edited by hand don't follow SatNOGS: offer the
  // channels SatNOGS knows that this one lacks (beacons, APRS, telemetry…).
  let more = $state<Transponder[]>([]);
  let importing = $state(false);
  $effect(() => {
    const s = selSat;
    void radio.catalogVersion;
    more = [];
    if (!s?.norad_id || s.source === 'satnogs') return;
    const id = s.id;
    radio.api.catalogChannels(s.norad_id).then(
      (r) => {
        if (selSat?.id !== id) return;
        const have = new Set(s.transponders.map((t) => `${t.downlink_low_hz}/${t.downlink_mode}`));
        more = r.transponders.filter((t) => !have.has(`${t.downlink_low_hz}/${t.downlink_mode}`));
      },
      () => (more = []),
    );
  });
  async function importMore() {
    if (!selSat?.norad_id) return;
    importing = true;
    const r = await radio.run(`import ${selSat.name} from SatNOGS`, () => radio.api.addFromCatalog(selSat!.norad_id!, true));
    importing = false;
    if (r) {
      sats = sats.map((x) => (x.id === r.satellite.id ? r.satellite : x));
      more = [];
      message = `${r.satellite.name} now has ${r.satellite.transponders.length} channels from SatNOGS and follows its updates.`;
    }
  }

  // [ and ] step through the channels. Digits belong to the front panel
  // (frequency entry), which works the same on every tab; 1–9 pick a channel
  // only while the channel cards have focus (ChannelPicker).
  function onKey(e: KeyboardEvent) {
    if (e.ctrlKey || e.altKey || e.metaKey || isEditable(e.target) || !selSat || document.querySelector('dialog[open]')) return;
    if (e.key !== '[' && e.key !== ']') return;
    const list = selSat.transponders;
    const i = list.findIndex((t) => t.id === selTp?.id);
    const next = list[(i + (e.key === ']' ? 1 : -1) + list.length) % list.length];
    if (!next) return;
    e.preventDefault();
    pickChannel(next);
  }

  let pending: ReturnType<typeof setTimeout> | undefined;
  function setPosition(hz: number) {
    position = Math.round(hz);
    movedAt = Date.now();
    if (!live) return;
    clearTimeout(pending);
    pending = setTimeout(() => radio.run('tune', () => radio.api.tuneTracking(position)), 120);
  }

  async function start() {
    if (!selSat || !selTp) return;
    message = '';
    const linear = isLinear(selTp);
    const [lo, hi] = downlinkRange(selTp);
    const hz = linear ? Math.min(hi, Math.max(lo, position)) : position !== selTp.downlink_low_hz ? position : undefined;
    const st = await radio.run(`track ${selSat.name}`, () =>
      radio.api.startTracking({ satellite_id: selSat.id!, transponder_id: selTp.id!, downlink_hz: hz, stop_at_los: stopAtLOS }),
    );
    if (st) radio.tracking = st;
  }
  async function stop() {
    const st = await radio.run('stop tracking', () => radio.api.stopTracking());
    if (st) radio.tracking = st;
  }
  async function resume() {
    const st = await radio.run('resume tracking', () => radio.api.resumeTracking());
    if (st) radio.tracking = st;
  }
  let syncing = $state(false);
  async function sync() {
    clearTimeout(pending);
    movedAt = 0;
    syncing = true;
    const st = await radio.run('sync', () => radio.api.syncTracking());
    syncing = false;
    if (st) {
      radio.tracking = st;
      if (st.downlink_sat_hz) position = st.downlink_sat_hz;
    }
  }

  function stationSaved(s: Station) {
    station = s;
    editingStation = false;
    picking = false;
    picked = null;
    message = `Station set to ${s.grid}`;
    loadPasses();
    loadSky();
  }
  function startPick() {
    editingStation = false;
    picking = true;
  }
  function onPick(lat: number, lon: number) {
    picked = { lat, lon };
    picking = false;
    editingStation = true;
  }

  const fmtTime = new Intl.DateTimeFormat(undefined, { hour: '2-digit', minute: '2-digit', second: '2-digit' });
  const stateText: Record<string, string> = {
    idle: 'Not tracking', waiting: 'Waiting for AOS', tracking: 'Tracking', paused: 'Paused', ended: 'Pass ended',
  };
</script>

<svelte:window onkeydown={onKey} />

<div class="tracking">
  <section class="card controls">
    <label class="field">Satellite
      <select value={String(selection.norad)} onchange={selectSat} data-testid="track-satellite">
        {#if !selSat}<option value={String(selection.norad)}>{selName || '— choose —'}</option>{/if}
        {#each tracked as s (s.id)}
          <option value={String(s.norad_id)}>{s.favorite ? '★ ' : ''}{s.name}</option>
        {/each}
      </select>
    </label>

    <div class="state" data-testid="tracking-state">
      <span class="dot {tracking?.state ?? 'idle'}"></span>
      {#if running && tracking}
        {stateText[tracking.state]} {tracking.satellite}
        {#if tracking.simulate}<span class="badge warn" title="The daemon is read-only: frequencies are computed, not sent">simulation</span>{/if}
      {:else}
        {stateText[tracking?.state ?? 'idle']}
      {/if}
    </div>

    <span class="spacer"></span>
    <span class="tlesync"><SyncTLEButton {radio} /></span>
    <label class="check"><input type="checkbox" bind:checked={stopAtLOS} disabled={running} /> stop at LOS</label>
    {#if running}
      {#if tracking?.state === 'paused'}
        <button class="btn primary" onclick={resume} data-testid="track-resume">Resume</button>
      {/if}
      <button class="btn" onclick={sync} disabled={syncing} data-testid="track-sync-top"
        title="Re-centre: middle of the passband (FM: nominal frequency), re-send both frequencies, resume if paused">⟲ Sync</button>
      <button class="btn danger" onclick={stop} data-testid="track-stop">■ Stop</button>
    {:else}
      <button class="btn primary" onclick={start} disabled={!selSat || !selTp || !station} data-testid="track-start"
        title={!station ? 'Set your station first' : 'Set up the radio and follow Doppler'}>▶ Track</button>
    {/if}
    <button class="btn station" onclick={() => (editingStation = true)} data-testid="station-button"
      title={station ? `${station.lat.toFixed(4)}, ${station.lon.toFixed(4)}, ${station.alt_m} m` : 'Set your location'}>
      ⌂ {station ? station.grid : 'Set station'}
    </button>
  </section>

  {#if tracking?.state === 'paused' && tracking.reason}
    <p class="banner warn" role="alert">{tracking.reason}</p>
  {/if}
  {#if stationChecked && !station && !editingStation}
    <p class="banner" data-testid="no-station">
      Set your station location to predict passes and correct Doppler —
      <button class="btn primary" onclick={() => (editingStation = true)}>Set station</button>
    </p>
  {/if}
  {#if picking}<p class="banner">Click your location on the map. <button class="btn" onclick={() => (picking = false)}>Cancel</button></p>{/if}
  {#if message}<p class="msg" role="status">{message}</p>{/if}

  {#if selSat && selSat.transponders.length}
    <section class="card chancard">
      <div class="chanhead">
        <h3>{selSat.name} channels</h3>
        <span class="muted small">
          {selSat.transponders.length} channel{selSat.transponders.length === 1 ? '' : 's'}{selSat.transponders.length > 1
            ? ` · click, or [ / ] (1–${Math.min(9, selSat.transponders.length)} with the cards focused)` : ''}{running && tracking?.satellite_id === selSat.id ? ' — the radio switches immediately' : ''}
        </span>
      </div>
      {#if more.length}
        <div class="more" data-testid="more-channels">
          <div>
            <strong>SatNOGS lists {more.length} more channel{more.length === 1 ? '' : 's'} for {selSat.name}:</strong>
            {more.slice(0, 5).map((t) => `${t.name} (${(t.downlink_low_hz / 1e6).toFixed(3)} ${t.downlink_mode})`).join(' · ')}{more.length > 5 ? ` · +${more.length - 5} more` : ''}
            <div class="muted small">
              This satellite was entered or edited by hand, so catalog syncs don't change it. Importing replaces its channels
              with SatNOGS's — keeping its name, favourite and the tones you set — and it follows SatNOGS from then on.
            </div>
          </div>
          <button class="btn primary" onclick={importMore} disabled={importing} data-testid="import-channels">
            {importing ? 'Importing…' : `Import ${more.length} from SatNOGS`}
          </button>
        </div>
      {/if}
      <ChannelPicker sat={selSat} selected={selTp?.id ?? null} liveId={liveTpId}
        busy={switching} onpick={pickChannel} />
    </section>
  {/if}

  {#if selSat && selTp && !isBeacon(selTp)}
    <section aria-label="Uplink tone">
      {#key selTp.id}
        <TonePanel {radio} sat={selSat} tp={selTp} {live} onsaved={(s) => (sats = sats.map((x) => (x.id === s.id ? s : x)))} />
      {/key}
    </section>
  {/if}

  {@render radioPanel?.()}

  <section class="card">
    <h3>Doppler {live ? '— tracking' : '— preview'}</h3>
    <FreqPanel tp={selTp} {look} aosLook={orbit?.aos_look ?? null} {pass} {now} live={live} {position} onposition={setPosition}
      onsync={sync} {syncing} />
    {#if !live && selTp}
      <p class="muted small hint">
        Preview: what the radio would be set to now (below the horizon it waits on the AOS Doppler). ▶ Track sets up the radio (satellite mode, modes, tone) and keeps both
        frequencies on Doppler; tune here or with either dial on the radio and the other side follows. Switching channel while tracking hot-swaps the radio.
      </p>
    {:else if live}
      <p class="muted small hint">{live.updates} frequency updates sent{live.simulate ? ' (simulated — daemon is read-only)' : ''}.
        The tracker never keys the transmitter.</p>
    {/if}
  </section>

  <PassTNC {radio} tp={selTp} />

  <div class="views">
    {#if replay}
      <PassReplay name={selName} pass={replay.pass} from={replay.from} to={replay.to} t={replay.t} rate={replay.rate} {speed}
        onseek={(t) => (replay!.t = t)} onrate={(r) => (replay!.rate = r)} onspeed={setSpeed} onclose={() => (replay = null)} />
    {/if}
    <section class="card mapcard">
      <div class="mapbox">
        <WorldMap positions={mapPositions} selected={selection.norad} track={replay ? replay.points : groundTrack} {station}
          now={viewNow} {picking} onselect={selectNorad} onpick={onPick} />
      </div>
      <div class="legend muted small">
        <span><i class="sw sel"></i>{selName || 'selected'}</span>
        <span><i class="sw vis"></i>in view</span>
        <span><i class="sw sat"></i>below horizon</span>
        <span>▭ footprint · — past · - - next orbit · shaded: night</span>
      </div>
    </section>
    <section class="card skycard">
      <div class="skyhead">
        <h3>{selName || 'Sky'}{replay ? ' — prediction' : pass ? (Date.parse(pass.aos) <= now.getTime() ? ' — in view' : ' — next pass') : ''}</h3>
        {#if pass && !replay}
          <button class="btn small" onclick={() => predict(pass!, selection.norad)} disabled={predicting}
            title="Step or play this pass on the map and sky plot" data-testid="predict-current">▶ Predict</button>
        {/if}
      </div>
      <AzElDisplay look={viewLook} pass={viewPass} now={viewNow} live={!!liveLook && !replay} predict={!!replay} />
      <SkyPlot points={replay ? replay.points : sky.points} pass={replay ? replay.pass : (sky.pass ?? pass)} look={viewLook} />
      {#if viewPass}
        <dl class="passinfo">
          <dt>AOS</dt><dd>{fmtTime.format(new Date(viewPass.aos))} · {compass(viewPass.aos_az)}</dd>
          <dt>Max</dt><dd>{viewPass.max_el.toFixed(0)}° at {fmtTime.format(new Date(viewPass.tca))}</dd>
          <dt>LOS</dt><dd>{fmtTime.format(new Date(viewPass.los))} · {compass(viewPass.los_az)}</dd>
          <dt>Length</dt><dd>{clock(viewPass.duration_s)}</dd>
        </dl>
      {:else if selection.norad && station}
        <p class="muted small">No pass in the next 48 hours{orbit ? '' : ' (no orbital elements?)'}.</p>
      {/if}
    </section>
  </div>


  <section class="card">
    <div class="head">
      <h3>Upcoming passes</h3>
      <label class="field inline">Window
        <select bind:value={hours} onchange={loadPasses}>
          {#each [6, 12, 24, 48, 72] as h (h)}<option value={h}>{h} h</option>{/each}
        </select>
      </label>
      <label class="check"><input type="checkbox" bind:checked={favoritesOnly} onchange={loadPasses} /> favourites only</label>
      {#if station}<span class="muted small">min elevation {station.min_el}° · {station.grid}</span>{/if}
    </div>
    <PassList {passes} {now} selected={selection.norad} onselect={pickPass} onpredict={(p) => predict(p)} />
    {#if Object.keys(unavailable).length}
      <p class="muted small">No prediction for: {Object.entries(unavailable).map(([n, e]) => `${n} (${e})`).join('; ')}</p>
    {/if}
  </section>
</div>

<Modal title="Station location" open={editingStation} onclose={() => (editingStation = false)}>
  {#if editingStation}
    <StationForm {radio} initial={station} {picked} onsaved={stationSaved} onpick={startPick} oncancel={() => (editingStation = false)} />
  {/if}
</Modal>

<style>
  .tracking {
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .controls {
    display: flex;
    gap: 12px;
    align-items: flex-end;
    flex-wrap: wrap;
  }
  .tlesync {
    padding-bottom: 2px;
  }
  .chancard {
    padding-bottom: 8px;
  }
  .chanhead {
    display: flex;
    gap: 12px;
    align-items: baseline;
    flex-wrap: wrap;
    margin-bottom: 6px;
  }
  .more {
    display: flex;
    gap: 12px;
    align-items: center;
    justify-content: space-between;
    border: 1px dashed var(--accent);
    border-radius: 8px;
    padding: 8px 12px;
    margin-bottom: 8px;
    font-size: 13px;
  }
  .chanhead h3 {
    margin: 0;
  }
  .spacer {
    flex: 1;
  }
  .state {
    display: flex;
    gap: 8px;
    align-items: center;
    font-weight: 600;
    padding-bottom: 6px;
  }
  .dot {
    width: 10px;
    height: 10px;
    border-radius: 50%;
    background: var(--dim);
  }
  .dot.tracking {
    background: var(--ok);
    box-shadow: 0 0 6px var(--ok);
  }
  .dot.waiting {
    background: var(--accent);
  }
  .dot.paused {
    background: var(--warn);
  }
  .badge {
    font-size: 11px;
    border: 1px solid currentColor;
    border-radius: 10px;
    padding: 0 8px;
  }
  .badge.warn {
    color: var(--warn);
  }
  .check {
    display: flex;
    gap: 6px;
    align-items: center;
    padding-bottom: 6px;
  }
  .banner {
    margin: 0;
    padding: 8px 12px;
    border: 1px solid var(--line);
    border-radius: 8px;
    background: var(--surface);
    display: flex;
    gap: 10px;
    align-items: center;
  }
  .banner.warn {
    border-color: var(--warn);
    color: var(--warn);
  }
  .msg {
    margin: 0;
    color: var(--ok);
  }
  .views {
    display: grid;
    grid-template-columns: minmax(0, 2.3fr) minmax(260px, 1fr);
    gap: 12px;
  }
  /* The map takes the height of the sky card beside it (cropping the far
     side of the world, centred on the station), not its own 2:1 height. */
  .mapcard {
    display: flex;
    flex-direction: column;
  }
  .mapbox {
    position: relative;
    flex: 1;
    min-height: 260px;
  }
  .mapbox :global(.map) {
    position: absolute;
    inset: 0;
  }
  .skyhead {
    display: flex;
    gap: 8px;
    align-items: baseline;
    justify-content: space-between;
  }
  .skyhead .btn {
    font-size: 12px;
    padding: 2px 8px;
  }
  .legend {
    display: flex;
    gap: 14px;
    flex-wrap: wrap;
    margin-top: 6px;
  }
  .sw {
    display: inline-block;
    width: 9px;
    height: 9px;
    border-radius: 50%;
    margin-right: 4px;
  }
  .sw.sel {
    background: var(--map-sel);
  }
  .sw.vis {
    background: var(--ok);
  }
  .sw.sat {
    background: var(--map-sat);
  }
  h3 {
    margin: 0 0 8px;
    font-size: 15px;
  }
  .passinfo {
    display: grid;
    grid-template-columns: auto 1fr;
    gap: 2px 12px;
    margin: 10px 0 0;
    font-size: 13px;
  }
  .passinfo dt {
    color: var(--dim);
  }
  .passinfo dd {
    margin: 0;
    font-variant-numeric: tabular-nums;
  }
  .head {
    display: flex;
    gap: 14px;
    align-items: center;
    flex-wrap: wrap;
    margin-bottom: 8px;
  }
  .head h3 {
    margin: 0;
  }
  .inline {
    flex-direction: row;
    align-items: center;
    gap: 6px;
  }
  .small {
    font-size: 12px;
  }
  .hint {
    margin: 8px 0 0;
  }
  @media (max-width: 900px) {
    .views {
      grid-template-columns: 1fr;
    }
    .mapbox {
      flex: none;
      min-height: 0;
      aspect-ratio: 2 / 1;
    }
  }
</style>
