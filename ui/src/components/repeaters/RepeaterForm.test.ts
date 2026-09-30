import { render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { testRadio } from '../../lib/testing';
import RepeaterForm from './RepeaterForm.svelte';

describe('RepeaterForm quick entry', () => {
  it('fills shift/offset from the band plan and saves', async () => {
    const { radio, api } = testRadio();
    const onsaved = vi.fn();
    render(RepeaterForm, { radio, onsaved });
    const user = userEvent.setup();
    await user.type(screen.getByTestId('rpt-output'), '147.120');
    await vi.waitFor(() => expect((screen.getByTestId('rpt-offset') as HTMLInputElement).value).toBe('600'));
    expect((screen.getByTestId('rpt-shift') as HTMLSelectElement).value).toBe('+');
    expect(screen.getByText(/transmit on 147.7200 MHz/)).toBeInTheDocument();
    await user.click(screen.getByTestId('rpt-save-tune'));
    expect(api.createRepeater).toHaveBeenCalledWith(
      expect.objectContaining({ name: '147.120', output_hz: 147_120_000, shift: '+', offset_hz: 600_000, tone_mode: 'tone', tone_hz: 88.5 }),
    );
    expect(onsaved).toHaveBeenCalledWith(expect.objectContaining({ id: 7 }), true);
  });

  it('keeps a hand-picked shift', async () => {
    const { radio, api } = testRadio();
    render(RepeaterForm, { radio, onsaved: vi.fn() });
    const user = userEvent.setup();
    await user.selectOptions(screen.getByTestId('rpt-shift'), 'none');
    await user.type(screen.getByTestId('rpt-output'), '147.120');
    await new Promise((r) => setTimeout(r, 350));
    expect(api.suggestRepeater).not.toHaveBeenCalled();
  });

  it('refuses a frequency outside the bands', async () => {
    const { radio, api } = testRadio();
    render(RepeaterForm, { radio, onsaved: vi.fn() });
    const user = userEvent.setup();
    await user.type(screen.getByTestId('rpt-output'), '29.6');
    await user.click(screen.getByText('Save'));
    expect(api.createRepeater).not.toHaveBeenCalled();
    expect(screen.getByRole('alert')).toHaveTextContent(/band/);
  });
});
