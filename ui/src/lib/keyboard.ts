// Keyboard operation of the front panel, as a pure mapping from a key event
// to an action so it can be unit-tested and documented in one place.

export type KeyAction =
  | { type: 'digit'; ch: string }
  | { type: 'commit' }
  | { type: 'cancel' }
  | { type: 'backspace' }
  | { type: 'tune'; dir: 1 | -1; fast: boolean }
  | { type: 'band'; dir: 1 | -1 }
  | { type: 'switchBand' }
  | { type: 'cycleMode' }
  | { type: 'narrow' }
  | { type: 'sat' }
  | { type: 'tone' }
  | { type: 'dup' }
  | { type: 'exchange' }
  | { type: 'help' };

export interface KeyLike {
  key: string;
  shiftKey?: boolean;
  ctrlKey?: boolean;
  altKey?: boolean;
  metaKey?: boolean;
}

/** Shortcut reference shown in the help overlay. */
export const SHORTCUTS: [string, string][] = [
  ['0-9 . ,', 'type a frequency (145.5, 1455, 146940, 4351)'],
  ['Enter / Esc', 'set the typed frequency / cancel'],
  ['↑ ↓', 'tune by the tuning step (Shift: ×10)'],
  ['PgUp PgDn', 'next / previous band'],
  ['Tab', 'switch MAIN / SUB'],
  ['M', 'next mode (LSB USB CW FM)'],
  ['N', 'narrow filter on/off'],
  ['D', 'duplex: simplex → − → +'],
  ['T', 'tone: off → tone → tone squelch'],
  ['S', 'satellite mode on/off'],
  ['X', 'exchange MAIN and SUB'],
  ['[ ]', 'Tracking: previous / next satellite channel'],
  ['Space (hold)', 'push-to-talk (audio bar, with the microphone connected)'],
  ['?', 'this help'],
];

/** Maps a key to an action; null means "not ours" (let the browser have it). */
export function keyAction(e: KeyLike, entering: boolean): KeyAction | null {
  if (e.ctrlKey || e.altKey || e.metaKey) return null;
  const k = e.key;
  if (/^[0-9]$/.test(k) || k === '.' || k === ',') return { type: 'digit', ch: k };
  switch (k) {
    case 'Enter':
      return entering ? { type: 'commit' } : null;
    case 'Escape':
      return entering ? { type: 'cancel' } : null;
    case 'Backspace':
      return entering ? { type: 'backspace' } : null;
    case 'ArrowUp':
      return { type: 'tune', dir: 1, fast: !!e.shiftKey };
    case 'ArrowDown':
      return { type: 'tune', dir: -1, fast: !!e.shiftKey };
    case 'PageUp':
      return { type: 'band', dir: 1 };
    case 'PageDown':
      return { type: 'band', dir: -1 };
    case 'Tab':
      return entering ? null : { type: 'switchBand' };
    case '?':
      return { type: 'help' };
  }
  if (entering) return null;
  switch (k.toLowerCase()) {
    case 'm':
      return { type: 'cycleMode' };
    case 'n':
      return { type: 'narrow' };
    case 's':
      return { type: 'sat' };
    case 't':
      return { type: 'tone' };
    case 'd':
      return { type: 'dup' };
    case 'x':
      return { type: 'exchange' };
  }
  return null;
}

/** True when keys typed into a form field must not drive the radio. */
export function isEditable(target: EventTarget | null): boolean {
  const el = target as HTMLElement | null;
  if (!el || !el.tagName) return false;
  const tag = el.tagName.toLowerCase();
  return tag === 'input' || tag === 'textarea' || tag === 'select' || !!el.isContentEditable;
}
