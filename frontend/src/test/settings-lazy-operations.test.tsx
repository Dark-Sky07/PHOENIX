import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, waitFor } from '@testing-library/react';

import GeneralTab from '@/pages/settings/GeneralTab';
import { AllSetting } from '@/models/setting';
import { HttpUtil } from '@/utils';

const deferredEndpoints = [
  '/panel/api/setting/cert/status',
  '/panel/api/inbounds/options',
  '/panel/api/xray/watchdog/status',
  '/panel/api/setting/auditLogs',
  '/panel/api/xray/',
];

function renderTab(onlySubTab?: string) {
  return render(
    <GeneralTab
      allSetting={new AllSetting()}
      updateSetting={() => {}}
      defaultSubTab="2"
      onlySubTab={onlySubTab}
    />,
  );
}

function operationUrls(...spies: { mock: { calls: unknown[][] } }[]): string[] {
  return spies.flatMap(({ mock }) => mock.calls.map(([url]) => String(url)));
}

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe('GeneralTab operational requests', () => {
  it.each([
    ['notifications', undefined],
    ['cloud backup', '7'],
    ['payments', '11'],
  ])('does not fetch hidden operational data for the %s settings tab', async (_name, onlySubTab) => {
    const get = vi.spyOn(HttpUtil, 'get').mockResolvedValue({ success: true, obj: [] } as never);
    const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue({ success: true, obj: '' } as never);

    renderTab(onlySubTab);

    // Let effects scheduled by the rendered settings tab run before checking.
    await new Promise((resolve) => setTimeout(resolve, 0));
    const urls = operationUrls(get, post);
    for (const url of deferredEndpoints) expect(urls).not.toContain(url);
  });

  it.each([
    ['certificate', '3', ['/panel/api/setting/cert/status']],
    ['LDAP', '6', ['/panel/api/inbounds/options']],
    ['outbound watchdog', '8', ['/panel/api/xray/', '/panel/api/xray/watchdog/status']],
    ['audit log', '9', ['/panel/api/setting/auditLogs']],
    ['Check-Host', '10', ['/panel/api/inbounds/options']],
  ])('loads only the %s data when its tab is opened', async (_name, onlySubTab, expectedUrls) => {
    const get = vi.spyOn(HttpUtil, 'get').mockResolvedValue({ success: true, obj: [] } as never);
    const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue({ success: true, obj: '' } as never);

    renderTab(onlySubTab);

    await waitFor(() => {
      expect(operationUrls(get, post)).toEqual(expect.arrayContaining(expectedUrls));
    });
    const urls = operationUrls(get, post);
    for (const url of deferredEndpoints) {
      if (!expectedUrls.includes(url)) expect(urls).not.toContain(url);
    }
  });
});
