import { fireEvent, render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { testRadio } from '../../lib/testing';
import FrontPanel from './FrontPanel.svelte';

function setup() {
  const t = testRadio();
  render(FrontPanel, { radio: t.radio });
  return { ...t, user: userEvent.setup() };
}

describe('FrontPanel', () => {
  it('shows both receivers like the LCD', () => {
    setup();
    expect(screen.getByRole('img', { name: 'MAIN 146.94000 MHz' })).toBeInTheDocument();
    expect(screen.getByRole('img', { name: 'SUB 435.30000 MHz' })).toBeInTheDocument();
    expect(screen.getByTestId('band-SUB')).toHaveTextContent('USB');
    expect(screen.getByText('TX DISABLED')).toBeInTheDocument();
  });

  it('keypad entry sets the selected band', async () => {
    const { api, user } = setup();
    await user.keyboard('1455');
    expect(screen.getByTestId('entry-MAIN')).toHaveTextContent('1455');
    await user.keyboard('{Enter}');
    expect(api.setFreq).toHaveBeenCalledWith('Main', 145_500_000);
  });

  it('rejects entries outside the bands without calling the radio', async () => {
    const { api, radio, user } = setup();
    await user.keyboard('28.4{Enter}');
    expect(api.setFreq).not.toHaveBeenCalled();
    expect(radio.lastError).toMatch(/not a frequency/);
  });

  it('Esc cancels, Backspace edits', async () => {
    const { api, user } = setup();
    await user.keyboard('1467{Backspace}6{Escape}');
    expect(screen.queryByTestId('entry-MAIN')).toBeNull();
    expect(api.setFreq).not.toHaveBeenCalled();
  });

  it('arrow keys tune by the step and shortcuts drive the radio', async () => {
    const { api, user } = setup();
    await user.keyboard('{ArrowUp}');
    expect(api.setFreq).toHaveBeenLastCalledWith('Main', 146_945_000);
    await user.keyboard('m');
    expect(api.setMode).toHaveBeenCalledWith('Main', 'LSB', false); // FM -> next is LSB
    await user.keyboard('s');
    expect(api.setFunc).toHaveBeenCalledWith('SATMODE', true);
    await user.keyboard('t');
    expect(api.setRepeater).toHaveBeenCalledWith('Main', { tone_mode: 'tone', tone_hz: 88.5 });
    await user.keyboard('x');
    expect(api.vfoOp).toHaveBeenCalledWith('XCHG');
  });

  it('Tab and clicks select the receiver, keys follow it', async () => {
    const { api, radio, user } = setup();
    await user.keyboard('{Tab}');
    expect(api.setVFO).toHaveBeenCalledWith('Sub');
    expect(radio.band).toBe('Sub');
    await user.keyboard('4351{Enter}');
    expect(api.setFreq).toHaveBeenLastCalledWith('Sub', 435_100_000);
    await user.click(screen.getByTestId('band-MAIN'));
    expect(api.setVFO).toHaveBeenLastCalledWith('Main');
  });

  it('mouse wheel over a digit tunes that digit', async () => {
    const { api } = setup();
    const digit = screen.getByTestId('freq-MAIN').querySelector('[data-place="1000"]')!;
    await fireEvent.wheel(digit, { deltaY: -100 });
    expect(api.setFreq).toHaveBeenCalledWith('Main', 146_941_000);
  });

  it('reverts the optimistic display when the radio refuses', async () => {
    const { api, radio, user } = setup();
    vi.mocked(api.setFreq).mockRejectedValueOnce(new Error('Command rejected by the rig'));
    await user.keyboard('{ArrowUp}');
    await Promise.resolve();
    await new Promise((r) => setTimeout(r));
    expect(radio.state!.bands.Main.freq_hz).toBe(146_940_000);
    expect(await screen.findByRole('alert')).toHaveTextContent('rejected');
  });

  it('keys do nothing while typing in a form field', async () => {
    const { api, user } = setup();
    await user.click(screen.getByRole('spinbutton'));
    await user.keyboard('5');
    expect(api.setFreq).not.toHaveBeenCalled();
    expect(screen.queryByTestId('entry-MAIN')).toBeNull();
  });

  it('opens the shortcut help', async () => {
    const { user } = setup();
    await user.keyboard('?');
    expect(screen.getByRole('dialog', { name: 'Keyboard shortcuts' })).toBeInTheDocument();
  });
});
