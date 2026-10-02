import { render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { testRadio } from '../../lib/testing';
import type { CatalogStatus } from '../../lib/types';
import SyncTLEButton from './SyncTLEButton.svelte';

const status = (o: Partial<CatalogStatus> = {}): CatalogStatus => ({
  offline: false, satellites: 7, transmitters: 20, tles: 95, sources: {},
  catalog: { what: 'satnogs', ok: true, count: 7 },
  tle: { what: 'celestrak', ok: true, count: 95, synced_at: new Date(Date.now() - 3 * 3600_000).toISOString() },
  ...o,
});

describe('SyncTLEButton', () => {
  it('shows how fresh the elements are and syncs only the TLEs', async () => {
    const { radio, api } = testRadio();
    vi.mocked(api.catalogStatus).mockResolvedValue(status());
    vi.mocked(api.syncCatalog).mockResolvedValue({ status: status({ tle: { what: 'celestrak', ok: true, count: 96, synced_at: new Date().toISOString() } }) });
    render(SyncTLEButton, { radio });
    expect(await screen.findByText('95 sets, synced 3 h ago')).toBeInTheDocument();
    await userEvent.setup().click(screen.getByTestId('sync-tle'));
    expect(api.syncCatalog).toHaveBeenCalledWith('tle');
    expect(await screen.findByText('96 element sets fetched')).toBeInTheDocument();
  });

  it('reports a failed sync', async () => {
    const { radio, api } = testRadio();
    vi.mocked(api.catalogStatus).mockResolvedValue(status());
    vi.mocked(api.syncCatalog).mockRejectedValue(new Error('CelesTrak amateur group: 503 Service Unavailable'));
    render(SyncTLEButton, { radio });
    await userEvent.setup().click(screen.getByTestId('sync-tle'));
    const msg = await screen.findByText(/503/);
    expect(msg).toHaveClass('bad');
  });

  it('is disabled when the daemon is offline', async () => {
    const { radio, api } = testRadio();
    vi.mocked(api.catalogStatus).mockResolvedValue(status({ offline: true }));
    render(SyncTLEButton, { radio });
    await vi.waitFor(() => expect(screen.getByTestId('sync-tle')).toBeDisabled());
    expect(screen.getByTestId('sync-tle-status')).toHaveTextContent('offline');
  });
});
