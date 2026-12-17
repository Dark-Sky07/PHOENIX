import { afterEach, describe, expect, it, vi } from 'vitest';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { renderHook, waitFor } from '@testing-library/react';
import type { ReactNode } from 'react';

import { useXraySetting } from '@/hooks/useXraySetting';
import { HttpUtil } from '@/utils';

const configPayload = {
  xraySetting: { inbounds: [], outbounds: [] },
  inboundTags: [],
  clientReverseTags: [],
  subscriptionOutbounds: [],
  subscriptionOutboundTags: [],
};

function createWrapper() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return function QueryWrapper({ children }: { children: ReactNode }) {
    return <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>;
  };
}

function installHttpMocks() {
  const post = vi.spyOn(HttpUtil, 'post').mockImplementation(async (url: string) => {
    if (url === '/panel/api/xray/') {
      return { success: true, obj: JSON.stringify(configPayload) } as never;
    }
    return { success: true, obj: null } as never;
  });
  const get = vi.spyOn(HttpUtil, 'get').mockResolvedValue({ success: true, obj: [] } as never);
  return { get, post };
}

afterEach(() => {
  vi.restoreAllMocks();
});

describe('Xray outbound traffic query', () => {
  it('waits to fetch outbound traffic until a consumer enables it', async () => {
    const { get, post } = installHttpMocks();
    const { rerender } = renderHook(
      ({ loadOutboundsTraffic }) => useXraySetting({ loadOutboundsTraffic }),
      { initialProps: { loadOutboundsTraffic: false }, wrapper: createWrapper() },
    );

    await waitFor(() => expect(post).toHaveBeenCalledWith('/panel/api/xray/', undefined, { silent: true }));
    expect(get).not.toHaveBeenCalledWith('/panel/api/xray/getOutboundsTraffic', undefined, { silent: true });

    rerender({ loadOutboundsTraffic: true });
    await waitFor(() => expect(get).toHaveBeenCalledWith('/panel/api/xray/getOutboundsTraffic', undefined, { silent: true }));
  });

  it('keeps outbound traffic eager for callers that omit the option', async () => {
    const { get } = installHttpMocks();

    renderHook(() => useXraySetting(), { wrapper: createWrapper() });

    await waitFor(() => expect(get).toHaveBeenCalledWith('/panel/api/xray/getOutboundsTraffic', undefined, { silent: true }));
  });
});
