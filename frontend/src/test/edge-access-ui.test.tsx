import { afterEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';

import { EdgeAccessTab } from '@/pages/xray/edge-access/EdgeAccessTab';
import { HttpUtil } from '@/utils';

function renderTab() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={queryClient}>
      <EdgeAccessTab />
    </QueryClientProvider>,
  );
}

afterEach(() => {
  vi.restoreAllMocks();
});

describe('Cloudflare Edge Access staging feedback', () => {
  it('shows the status request failure instead of leaving an inert staging control', async () => {
    vi.spyOn(HttpUtil, 'get').mockResolvedValue({ success: false, msg: 'inbound settings are invalid', obj: null } as never);

    renderTab();

    expect(await screen.findByText('inbound settings are invalid')).toBeTruthy();
    expect((screen.getByRole('button', { name: /Stage Cloudflare hostname/ }) as HTMLButtonElement).disabled).toBe(true);
  });

  it('sends Stage as JSON and keeps the returned failure visible in the open modal', async () => {
    vi.spyOn(HttpUtil, 'get').mockResolvedValue({
      success: true,
      obj: {
        eligibleInbounds: 1,
        stagedProfiles: 0,
        inbounds: [{
          inboundId: 41,
          inboundTag: 'vless-edge',
          remark: 'Cloudflare-ready inbound',
          protocol: 'vless',
          port: 443,
          network: 'ws',
          security: 'tls',
          enabled: true,
          local: true,
          eligible: true,
          originCertificateConfigured: true,
          directFallback: false,
          profiles: [],
          manualExternalProxyCount: 0,
        }],
      },
    } as never);
    const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue({
      success: false,
      msg: 'invalid Cloudflare edge profile (unexpected end of JSON input)',
      obj: null,
    } as never);

    renderTab();
    // Wait for the async status response: before it resolves the Stage button
    // is intentionally disabled.
    await screen.findByText('Cloudflare-ready inbound');
    fireEvent.click(screen.getByRole('button', { name: /Stage Cloudflare hostname/ }));

    const modalTitle = await screen.findByText('Stage a Cloudflare endpoint');
    const modal = modalTitle.closest('.ant-modal') as HTMLElement | null;
    if (!modal) throw new Error('Stage modal was not rendered');

    fireEvent.mouseDown(within(modal).getByRole('combobox'));
    const inboundOption = (await screen.findAllByText(/Cloudflare-ready inbound/))
      .find((element) => element.classList.contains('ant-select-item-option-content'));
    if (!inboundOption) throw new Error('Eligible inbound option was not rendered');
    fireEvent.click(inboundOption);
    fireEvent.change(within(modal).getByPlaceholderText('edge.example.com'), { target: { value: 'edge.example.test' } });
    fireEvent.click(within(modal).getByRole('button', { name: /Stage Cloudflare hostname/ }));

    await waitFor(() => expect(post).toHaveBeenCalledWith(
      '/panel/api/xray/edge-access/profiles',
      { inboundId: 41, hostname: 'edge.example.test' },
      { silent: true, headers: { 'Content-Type': 'application/json' } },
    ));
    expect(await within(modal).findByText(/invalid Cloudflare edge profile/)).toBeTruthy();
  });
});
