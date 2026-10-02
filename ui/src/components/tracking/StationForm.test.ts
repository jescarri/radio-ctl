import { render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { testRadio } from '../../lib/testing';
import StationForm from './StationForm.svelte';

describe('StationForm', () => {
  it('saves a grid square', async () => {
    const { radio, api } = testRadio();
    const onsaved = vi.fn();
    render(StationForm, { radio, initial: null, onsaved, onpick: vi.fn(), oncancel: vi.fn() });
    const user = userEvent.setup();
    await user.type(screen.getByTestId('station-grid'), 'EK09kk');
    await user.click(screen.getByTestId('station-save'));
    expect(api.putStation).toHaveBeenCalledWith(expect.objectContaining({ grid: 'EK09kk', source: 'grid', lat: 0, lon: 0 }));
    expect(onsaved).toHaveBeenCalled();
  });

  it('derives the grid from typed coordinates', async () => {
    const { radio, api } = testRadio();
    render(StationForm, { radio, initial: null, onsaved: vi.fn(), onpick: vi.fn(), oncancel: vi.fn() });
    const user = userEvent.setup();
    await user.type(screen.getByTestId('station-lat'), '19.4326');
    await user.type(screen.getByTestId('station-lon'), '-99.1332');
    expect(screen.getByTestId('station-grid')).toHaveValue('EK09kk');
    await user.click(screen.getByTestId('station-save'));
    expect(api.putStation).toHaveBeenCalledWith(expect.objectContaining({ lat: 19.4326, lon: -99.1332, source: 'manual' }));
  });

  it('explains why location is unavailable on plain http and offers the map', async () => {
    const { radio } = testRadio();
    const onpick = vi.fn();
    render(StationForm, { radio, initial: null, onsaved: vi.fn(), onpick, oncancel: vi.fn() });
    expect(screen.getByTestId('use-location')).toBeDisabled();
    expect(screen.getByText(/only share location with secure pages/)).toBeInTheDocument();
    await userEvent.setup().click(screen.getByTestId('pick-on-map'));
    expect(onpick).toHaveBeenCalled();
  });

  it('fills the form from a point picked on the map', () => {
    const { radio } = testRadio();
    render(StationForm, { radio, initial: null, picked: { lat: 51.5, lon: -0.12 }, onsaved: vi.fn(), onpick: vi.fn(), oncancel: vi.fn() });
    expect(screen.getByTestId('station-grid')).toHaveValue('IO91wm');
    expect(screen.getByTestId('station-lat')).toHaveValue('51.5000');
  });
});
