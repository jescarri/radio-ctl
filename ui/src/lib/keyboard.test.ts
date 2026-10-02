import { describe, expect, it } from 'vitest';
import { isEditable, keyAction } from './keyboard';

describe('keyAction', () => {
  it('digits start and extend an entry', () => {
    expect(keyAction({ key: '1' }, false)).toEqual({ type: 'digit', ch: '1' });
    expect(keyAction({ key: '.' }, true)).toEqual({ type: 'digit', ch: '.' });
  });
  it('Enter/Esc/Backspace only act while typing', () => {
    expect(keyAction({ key: 'Enter' }, true)).toEqual({ type: 'commit' });
    expect(keyAction({ key: 'Enter' }, false)).toBeNull();
    expect(keyAction({ key: 'Escape' }, true)).toEqual({ type: 'cancel' });
    expect(keyAction({ key: 'Backspace' }, false)).toBeNull();
  });
  it('arrows tune, shift is fast', () => {
    expect(keyAction({ key: 'ArrowUp', shiftKey: true }, false)).toEqual({ type: 'tune', dir: 1, fast: true });
    expect(keyAction({ key: 'ArrowDown' }, false)).toEqual({ type: 'tune', dir: -1, fast: false });
  });
  it('letters are shortcuts, but not while typing a frequency', () => {
    expect(keyAction({ key: 'm' }, false)).toEqual({ type: 'cycleMode' });
    expect(keyAction({ key: 'S' }, false)).toEqual({ type: 'sat' });
    expect(keyAction({ key: 'm' }, true)).toBeNull();
  });
  it('leaves browser shortcuts alone', () => {
    expect(keyAction({ key: 'r', ctrlKey: true }, false)).toBeNull();
    expect(keyAction({ key: 'Tab' }, true)).toBeNull();
  });
  it('recognises form fields', () => {
    expect(isEditable(document.createElement('input'))).toBe(true);
    expect(isEditable(document.createElement('div'))).toBe(false);
  });
});
