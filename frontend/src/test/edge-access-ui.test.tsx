import { afterEach, describe, expect, it, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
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
});
