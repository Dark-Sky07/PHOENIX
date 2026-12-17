import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';

import SecurityTab from '@/pages/settings/SecurityTab';
import { AllSetting } from '@/models/setting';
import { HttpUtil } from '@/utils';

const collectionEndpoints = [
  '/panel/api/setting/apiTokens',
  '/panel/api/setting/admins',
  '/panel/api/setting/sessions',
  '/panel/api/setting/webhooks',
  '/panel/api/setting/cert/dns-profiles',
  '/panel/api/setting/oidc',
];

function renderTab() {
  return render(<SecurityTab allSetting={new AllSetting()} updateSetting={() => {}} />);
}

function requestedUrls(get: { mock: { calls: unknown[][] } }): string[] {
  return get.mock.calls.map(([url]) => String(url));
}

function openTab(key: number) {
  fireEvent.click(screen.getAllByRole('tab')[key - 1]);
}

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe('SecurityTab collection requests', () => {
  it('does not load hidden security collections with account settings', async () => {
    const get = vi.spyOn(HttpUtil, 'get').mockResolvedValue({ success: true, obj: [] } as never);

    renderTab();

    await new Promise((resolve) => setTimeout(resolve, 0));
    for (const url of collectionEndpoints) expect(requestedUrls(get)).not.toContain(url);
  });

  it.each([
    ['API tokens', 3, '/panel/api/setting/apiTokens'],
    ['administrators', 4, '/panel/api/setting/admins'],
    ['sessions', 5, '/panel/api/setting/sessions'],
    ['webhooks', 6, '/panel/api/setting/webhooks'],
    ['DNS certificates', 7, '/panel/api/setting/cert/dns-profiles'],
    ['OIDC', 8, '/panel/api/setting/oidc'],
  ])('loads only the %s collection when its tab is opened', async (_name, tabKey, expectedUrl) => {
    const get = vi.spyOn(HttpUtil, 'get').mockResolvedValue({ success: true, obj: [] } as never);

    renderTab();
    openTab(tabKey);

    await waitFor(() => expect(requestedUrls(get)).toContain(expectedUrl));
    const urls = requestedUrls(get);
    for (const url of collectionEndpoints) {
      if (url !== expectedUrl) expect(urls).not.toContain(url);
    }
  });

  it('keeps collection data for the remainder of the settings visit', async () => {
    const get = vi.spyOn(HttpUtil, 'get').mockResolvedValue({ success: true, obj: [] } as never);

    renderTab();
    openTab(3);
    await waitFor(() => expect(requestedUrls(get)).toContain('/panel/api/setting/apiTokens'));

    openTab(1);
    openTab(3);
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(requestedUrls(get).filter((url) => url === '/panel/api/setting/apiTokens')).toHaveLength(1);
  });
});
