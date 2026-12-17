import { afterEach, describe, expect, it, vi } from 'vitest';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { render, waitFor } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';

import CommandPalette, { openCommandPalette } from '@/components/CommandPalette';
import { HttpUtil } from '@/utils';

vi.mock('@/api/queries/useSession', () => ({
  useSession: () => ({ isReseller: false, loading: false }),
}));

vi.mock('@/hooks/useTheme', () => ({
  useTheme: () => ({ isDark: false, toggleTheme: () => {} }),
}));

function renderPalette() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter>
        <CommandPalette />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

afterEach(() => {
  vi.restoreAllMocks();
});

describe('command palette inbound options', () => {
  it('fetches inbound shortcuts only after the palette is opened', async () => {
    const get = vi.spyOn(HttpUtil, 'get').mockResolvedValue({ success: true, obj: [] } as never);

    renderPalette();

    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(get).not.toHaveBeenCalledWith('/panel/api/inbounds/options', undefined, { silent: true });

    openCommandPalette();
    await waitFor(() => {
      expect(get).toHaveBeenCalledWith('/panel/api/inbounds/options', undefined, { silent: true });
    });
  });
});
