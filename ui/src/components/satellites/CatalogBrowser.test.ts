import { render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { testRadio } from '../../lib/testing';
import type { CatalogEntry } from '../../lib/types';
import CatalogBrowser from './CatalogBrowser.svelte';

const ao91: CatalogEntry = {
  norad_id: 43017, name: 'FOX-1B', names: 'AO-91, RADFXSAT', status: 'in orbit', designation: 'AO-91', ic910: 'duplex',
  has_tle: true, transmitters: [{
    uuid: 'u1', norad_id: 43017, description: 'Mode U/V FM Voice', type: 'Transceiver', alive: true, status: 'active',
    uplink_low: 435_250_000, downlink_low: 145_960_000, mode: 'FM', ic910: 'duplex', match: true,
  }],
};

describe('CatalogBrowser', () => {
  it('starts on the IC-910 quick filter and adds a satellite', async () => {
    const { radio, api } = testRadio();
    vi.mocked(api.catalog).mockResolvedValue({ total: 1, offset: 0, satellites: [ao91] });
    vi.mocked(api.addFromCatalog).mockResolvedValue({ satellite: { id: 9, name: 'AO-91', status: 'active', transponders: [] }, created: true, tle: 'stored' });
    const onadded = vi.fn();
    render(CatalogBrowser, { radio, onadded });
    await vi.waitFor(() => expect(api.catalog).toHaveBeenCalled());
    expect(api.catalog).toHaveBeenLastCalledWith(expect.objectContaining({ ic910: true, alive: true, status: 'in orbit' }));
    expect(await screen.findByText('AO-91')).toBeInTheDocument();
    expect(screen.getByTestId('filter-ic910')).toHaveAttribute('aria-pressed', 'true');

    const user = userEvent.setup();
    await user.click(screen.getByTestId('add-43017'));
    expect(api.addFromCatalog).toHaveBeenCalledWith(43017, false);
    await vi.waitFor(() => expect(onadded).toHaveBeenCalledWith(9));
    expect(screen.getByRole('status')).toHaveTextContent('Added AO-91');
  });

  it('turns the IC-910 filter off and searches', async () => {
    const { radio, api } = testRadio();
    render(CatalogBrowser, { radio, onadded: vi.fn() });
    const user = userEvent.setup();
    await user.click(screen.getByTestId('filter-ic910'));
    await user.type(screen.getByTestId('catalog-search'), 'fox');
    await vi.waitFor(() => expect(api.catalog).toHaveBeenLastCalledWith(expect.objectContaining({ ic910: false, q: 'fox' })));
  });
});
