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

const readyStatus = {
  install: { supported: true, installed: true, managedPath: '/usr/local/x-ui/bin/cloudflared-linux-amd64' },
  connectors: [],
  eligibleInbounds: 1,
  strictRoutes: 0,
  inbounds: [{
    inboundId: 41,
    inboundTag: 'vless-tunnel',
    remark: 'Tunnel-ready inbound',
    protocol: 'vless',
    port: 8443,
    network: 'ws',
    security: 'tls',
    enabled: true,
    local: true,
    eligible: true,
    originCertificateConfigured: true,
    listen: '',
    loopbackBound: false,
    strictTunnelRouteCount: 0,
  }],
};

afterEach(() => {
  vi.restoreAllMocks();
});

describe('Cloudflare Tunnel strict management', () => {
  it('shows a status failure instead of offering an unsafe strict-route action', async () => {
    vi.spyOn(HttpUtil, 'get').mockResolvedValue({ success: false, msg: 'inbound settings are invalid', obj: null } as never);

    renderTab();

    expect(await screen.findByText('inbound settings are invalid')).toBeTruthy();
    expect((screen.getByRole('button', { name: /Add strict hostname route/ }) as HTMLButtonElement).disabled).toBe(true);
  });

  it('updates a connector without reading or resubmitting its write-only credentials', async () => {
    vi.spyOn(HttpUtil, 'get').mockResolvedValue({ success: true, obj: {
      ...readyStatus,
      connectors: [{
        id: 5,
        name: 'primary',
        tunnelId: '12345678-1234-4234-8234-123456789abc',
        hasCredentials: true,
        enabled: true,
        status: 'healthy',
        pid: 123,
        routes: [],
      }],
    } } as never);
    const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue({ success: true, obj: { id: 5 } } as never);

    renderTab();
    await screen.findByText('primary');
    const editIcon = screen.getByRole('img', { name: 'edit' });
    const editButton = editIcon.closest('button');
    if (!editButton) throw new Error('Connector edit button was not rendered');
    fireEvent.click(editButton);

    const modal = await screen.findByRole('dialog');
    if (!modal) throw new Error('Connector edit modal was not rendered');
    expect((within(modal).getByLabelText('Named-tunnel credentials JSON') as HTMLTextAreaElement).value).toBe('');
    fireEvent.change(within(modal).getByLabelText('Connector name'), { target: { value: 'primary-renamed' } });
    fireEvent.click(within(modal).getByRole('button', { name: /Update connector/ }));

    await waitFor(() => expect(post).toHaveBeenCalledWith(
      '/panel/api/xray/tunnel-access/connectors/5',
      {
        name: 'primary-renamed',
        tunnelId: '12345678-1234-4234-8234-123456789abc',
        enabled: true,
      },
      { silent: true, headers: { 'Content-Type': 'application/json' } },
    ));
  });

  it('sends named-tunnel credentials as JSON and never asks the API to stage a direct fallback', async () => {
    vi.spyOn(HttpUtil, 'get').mockResolvedValue({ success: true, obj: readyStatus } as never);
    const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue({
      success: false,
      msg: 'Cloudflare named-tunnel credentials do not match the supplied tunnel ID',
      obj: null,
    } as never);

    renderTab();
    await screen.findByText('Tunnel-ready inbound');
    fireEvent.click(screen.getByRole('button', { name: /Add connector/ }));

    const title = await screen.findByText('Add Cloudflare named-tunnel connector');
    const modal = title.closest('.ant-modal') as HTMLElement | null;
    if (!modal) throw new Error('Connector modal was not rendered');

    fireEvent.change(within(modal).getByLabelText('Connector name'), { target: { value: 'primary' } });
    fireEvent.change(within(modal).getByLabelText('Cloudflare tunnel UUID'), { target: { value: '12345678-1234-4234-8234-123456789abc' } });
    fireEvent.change(within(modal).getByLabelText('Named-tunnel credentials JSON'), { target: { value: '{"TunnelID":"different"}' } });
    fireEvent.click(within(modal).getByRole('button', { name: /Save connector/ }));

    await waitFor(() => expect(post).toHaveBeenCalledWith(
      '/panel/api/xray/tunnel-access/connectors',
      {
        name: 'primary',
        tunnelId: '12345678-1234-4234-8234-123456789abc',
        credentials: '{"TunnelID":"different"}',
        enabled: true,
      },
      { silent: true, headers: { 'Content-Type': 'application/json' } },
    ));
    expect(await screen.findByText(/credentials do not match/)).toBeTruthy();
    expect(post.mock.calls.some(([path]) => String(path).includes('edge-access/profiles'))).toBe(false);
  });
});
