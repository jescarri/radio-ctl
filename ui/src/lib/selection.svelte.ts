// Which satellite / transponder the Tracking page shows. Shared so a "Track"
// button elsewhere (satellite console, pass list) can open the page on it;
// remembered per browser.
const KEY = 'radio-ctl.track';

interface Sel {
  norad: number;
  satId: number;
  tpId: number;
}

function load(): Sel {
  try {
    const v = JSON.parse(globalThis.localStorage?.getItem(KEY) ?? 'null');
    if (v && typeof v.norad === 'number') return { norad: v.norad, satId: v.satId ?? 0, tpId: v.tpId ?? 0 };
  } catch {
    /* no storage */
  }
  return { norad: 0, satId: 0, tpId: 0 };
}

class Selection {
  norad = $state(0);
  satId = $state(0);
  tpId = $state(0);

  constructor() {
    const v = load();
    this.norad = v.norad;
    this.satId = v.satId;
    this.tpId = v.tpId;
  }

  set(norad: number, satId = 0, tpId = 0) {
    this.norad = norad;
    this.satId = satId;
    this.tpId = tpId;
    try {
      globalThis.localStorage?.setItem(KEY, JSON.stringify({ norad, satId, tpId }));
    } catch {
      /* no storage */
    }
  }
}

export const selection = new Selection();
