// Dark / light theme. "system" follows the OS; an explicit choice is saved in
// the browser (applied before first paint by index.html) and in the daemon's
// settings so it follows you between devices.
export type ThemeChoice = 'system' | 'dark' | 'light';

const KEY = 'radio-ctl.theme';

function stored(): ThemeChoice {
  try {
    const t = localStorage.getItem(KEY);
    if (t === 'dark' || t === 'light') return t;
  } catch {
    /* private mode */
  }
  return 'system';
}

class Theme {
  choice = $state<ThemeChoice>(stored());

  /** The theme actually shown. */
  get effective(): 'dark' | 'light' {
    if (this.choice !== 'system') return this.choice;
    return globalThis.matchMedia?.('(prefers-color-scheme: light)').matches ? 'light' : 'dark';
  }

  set(choice: ThemeChoice) {
    this.choice = choice;
    try {
      if (choice === 'system') localStorage.removeItem(KEY);
      else localStorage.setItem(KEY, choice);
    } catch {
      /* ignore */
    }
    apply(choice);
  }

  cycle() {
    this.set(this.choice === 'system' ? 'dark' : this.choice === 'dark' ? 'light' : 'system');
  }
}

function apply(choice: ThemeChoice) {
  const root = globalThis.document?.documentElement;
  if (!root) return;
  if (choice === 'system') delete root.dataset.theme;
  else root.dataset.theme = choice;
}

export const theme = new Theme();
