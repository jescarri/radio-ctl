<script lang="ts">
  import { untrack } from 'svelte';
  import { grid as gridOf } from '../../lib/geo';
  import type { Radio } from '../../lib/radio.svelte';
  import type { Station } from '../../lib/types';

  // Where the station is: from the browser's location service, a Maidenhead
  // grid square, typed coordinates, or a click on the map.
  interface Props {
    radio: Radio;
    initial: Station | null;
    /** A position picked on the map (fills the form). */
    picked?: { lat: number; lon: number } | null;
    onsaved: (s: Station) => void;
    onpick: () => void;
    oncancel: () => void;
  }
  let { radio, initial, picked = null, onsaved, onpick, oncancel }: Props = $props();

  const init = untrack(() => initial);
  let lat = $state(init ? String(init.lat) : '');
  let lon = $state(init ? String(init.lon) : '');
  let alt = $state(init ? String(init.alt_m) : '0');
  let gridIn = $state(init?.grid ?? '');
  let minEl = $state(String(init?.min_el ?? 10));
  let name = $state(init?.name ?? '');
  let source = $state<Station['source']>(init?.source ?? 'manual');
  let error = $state('');
  let locating = $state(false);
  let busy = $state(false);

  const secure = typeof window !== 'undefined' && window.isSecureContext && 'geolocation' in navigator;

  $effect(() => {
    if (!picked) return;
    untrack(() => {
      lat = picked.lat.toFixed(4);
      lon = picked.lon.toFixed(4);
      gridIn = gridOf(picked.lat, picked.lon);
      source = 'map';
    });
  });

  // Typing coordinates keeps the grid in step (and vice versa on save).
  function coordsChanged() {
    const la = Number(lat);
    const lo = Number(lon);
    if (lat !== '' && lon !== '' && Number.isFinite(la) && Number.isFinite(lo) && Math.abs(la) <= 90 && Math.abs(lo) <= 180) {
      gridIn = gridOf(la, lo);
    }
    source = 'manual';
  }

  function locate() {
    error = '';
    locating = true;
    navigator.geolocation.getCurrentPosition(
      (p) => {
        locating = false;
        lat = p.coords.latitude.toFixed(5);
        lon = p.coords.longitude.toFixed(5);
        if (p.coords.altitude != null) alt = String(Math.round(p.coords.altitude));
        gridIn = gridOf(p.coords.latitude, p.coords.longitude);
        source = 'browser';
      },
      (e) => {
        locating = false;
        error = `Location unavailable: ${e.message || 'permission denied'}`;
      },
      { enableHighAccuracy: false, timeout: 15000, maximumAge: 600000 },
    );
  }

  async function save() {
    error = '';
    const st: Station = { name: name.trim(), lat: 0, lon: 0, alt_m: Number(alt) || 0, min_el: Number(minEl) || 0, source };
    if (lat.trim() !== '' && lon.trim() !== '') {
      st.lat = Number(lat);
      st.lon = Number(lon);
    } else if (gridIn.trim()) {
      st.grid = gridIn.trim();
      st.source = 'grid';
    } else {
      error = 'Enter coordinates or a grid square, use your location, or pick a point on the map.';
      return;
    }
    busy = true;
    try {
      onsaved(await radio.api.putStation(st));
    } catch (e) {
      error = (e as Error).message;
    } finally {
      busy = false;
    }
  }

  function gridTyped() {
    // A new grid replaces the coordinates with the square's centre on save.
    lat = '';
    lon = '';
    source = 'grid';
  }
</script>

<form class="form" onsubmit={(e) => { e.preventDefault(); save(); }} data-testid="station-form">
  <div class="where">
    <button type="button" class="btn primary" onclick={locate} disabled={!secure || locating} data-testid="use-location">
      {locating ? 'Locating…' : '⌖ Use my location'}
    </button>
    <button type="button" class="btn" onclick={onpick} data-testid="pick-on-map">Pick on the map</button>
  </div>
  {#if !secure}
    <p class="muted small">
      Browsers only share location with secure pages (https:// or http://localhost). Open the console on this
      machine via localhost, or enter your grid square or coordinates below.
    </p>
  {/if}

  <div class="row">
    <label class="field">Grid square
      <input bind:value={gridIn} oninput={gridTyped} placeholder="e.g. EK09kk" size="8" data-testid="station-grid" />
    </label>
    <label class="field">Latitude
      <input bind:value={lat} oninput={coordsChanged} inputmode="decimal" placeholder="19.4326" size="10" data-testid="station-lat" />
    </label>
    <label class="field">Longitude
      <input bind:value={lon} oninput={coordsChanged} inputmode="decimal" placeholder="-99.1332" size="10" data-testid="station-lon" />
    </label>
    <label class="field">Altitude (m)
      <input bind:value={alt} inputmode="numeric" size="6" />
    </label>
  </div>
  <div class="row">
    <label class="field grow">Name <input bind:value={name} placeholder="optional, e.g. home" /></label>
    <label class="field">Minimum pass elevation
      <select bind:value={minEl}>
        {#each [0, 5, 10, 15, 20, 30] as v (v)}<option value={String(v)}>{v}°</option>{/each}
      </select>
    </label>
  </div>

  {#if error}<p class="err" role="alert">{error}</p>{/if}
  <div class="actions">
    <button type="button" class="btn" onclick={oncancel}>Cancel</button>
    <button type="submit" class="btn primary" disabled={busy} data-testid="station-save">Save station</button>
  </div>
</form>

<style>
  .form {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .where,
  .row,
  .actions {
    display: flex;
    gap: 10px;
    flex-wrap: wrap;
    align-items: flex-end;
  }
  .actions {
    justify-content: flex-end;
  }
  .grow {
    flex: 1;
    min-width: 140px;
  }
  .small {
    font-size: 12px;
    margin: 0;
  }
  .err {
    color: var(--bad);
    margin: 0;
  }
</style>
