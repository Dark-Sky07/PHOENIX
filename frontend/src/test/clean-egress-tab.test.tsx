import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, screen, waitFor } from '@testing-library/react';

import { HttpUtil } from '@/utils';
import { CleanEgressTab } from '@/pages/xray/clean-egress';

import { renderWithProviders } from './test-utils';

vi.mock('@/utils', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/utils')>();
  return {
    ...actual,
    HttpUtil: {
      ...actual.HttpUtil,
      get: vi.fn(),
      post: vi.fn(),
    },
  };
});

const sampleResponse = {
  success: true,
  msg: '',
  obj: {
    config: {
      enabled: true,
      domainStrategy: 'UseIPv4',
      alignDnsQueryStrategy: true,
      targetOutboundTag: 'warp',
      categories: ['google', 'cloudflare'],
      customDomains: ['example.com'],
      probeIntervalMin: 240,
      notifyTelegram: true,
      cooldownMin: 60,
    },
    state: {
      overallStatus: 'captcha',
      ipv4Status: 'clean',
      ipv6Status: 'captcha',
      lastCheckedAt: 1700000000000,
      lastNotifiedAt: 0,
      consecutiveFlagged: 1,
      nextCheckAfter: 0,
      recommendation: 'IPv6 egress appears flagged while IPv4 is clean. Consider setting Domain Strategy to UseIPv4.',
      results: [
        { target: 'google', stack: 'ipv4', status: 'clean', statusCode: 204, latencyMs: 42 },
        { target: 'google', stack: 'ipv6', status: 'captcha', statusCode: 302, latencyMs: 55 },
      ],
    },
    outboundTags: ['direct', 'warp'],
    telegramReady: true,
  },
};

describe('CleanEgressTab', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(HttpUtil.get).mockResolvedValue(sampleResponse);
    vi.mocked(HttpUtil.post).mockResolvedValue(sampleResponse);
  });

  it('loads and renders status badges, recommendation, and scope hint', async () => {
    renderWithProviders(<CleanEgressTab />);

    expect(await screen.findByText(/Anti-CAPTCHA \/ Clean Egress mitigates IP-reputation CAPTCHAs/i)).toBeTruthy();
    expect(await screen.findByText(/IPv6 egress appears flagged while IPv4 is clean/i)).toBeTruthy();
    expect(screen.getByText('IPV4')).toBeTruthy();
    expect(screen.getByText('IPV6')).toBeTruthy();
    expect(HttpUtil.get).toHaveBeenCalledWith('/panel/api/xray/clean-egress');
  });

  it('triggers on-demand reputation probe when Test Reputation is clicked', async () => {
    renderWithProviders(<CleanEgressTab />);

    const probeBtn = await screen.findByRole('button', { name: /Test Reputation/i });
    fireEvent.click(probeBtn);

    await waitFor(() => {
      expect(HttpUtil.post).toHaveBeenCalledWith('/panel/api/xray/clean-egress/probe', {});
    });
  });

  it('saves updated clean egress config when Save is clicked', async () => {
    renderWithProviders(<CleanEgressTab />);

    const saveBtn = await screen.findByRole('button', { name: /Save/i });
    fireEvent.click(saveBtn);

    await waitFor(() => {
      expect(HttpUtil.post).toHaveBeenCalledWith(
        '/panel/api/xray/clean-egress',
        expect.objectContaining({
          enabled: true,
          domainStrategy: 'UseIPv4',
          targetOutboundTag: 'warp',
          customDomains: ['example.com'],
        }),
        expect.anything(),
      );
    });
  });
});
