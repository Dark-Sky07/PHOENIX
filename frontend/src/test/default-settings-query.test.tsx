import { afterEach, describe, expect, it, vi } from 'vitest';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { render, screen, waitFor } from '@testing-library/react';

import { useDefaultSettings } from '@/api/queries/useDefaultSettings';
import { useDatepicker } from '@/hooks/useDatepicker';
import { HttpUtil } from '@/utils';

function CalendarReader() {
  const { datepicker } = useDatepicker();
  return <output data-testid="calendar">{datepicker}</output>;
}

function AccessLogReader() {
  const { data } = useDefaultSettings();
  return <output data-testid="access-log">{String(!!data?.accessLogEnable)}</output>;
}

afterEach(() => {
  vi.restoreAllMocks();
});

describe('default settings query', () => {
  it('shares one request between calendar and dashboard consumers', async () => {
    const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue({
      success: true,
      msg: '',
      obj: { datepicker: 'jalalian', accessLogEnable: true },
    } as never);
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });

    render(
      <QueryClientProvider client={queryClient}>
        <CalendarReader />
        <AccessLogReader />
      </QueryClientProvider>,
    );

    await waitFor(() => expect(screen.getByTestId('calendar').textContent).toBe('jalalian'));
    expect(screen.getByTestId('access-log').textContent).toBe('true');
    expect(post.mock.calls.filter(([url]) => url === '/panel/api/setting/defaultSettings')).toHaveLength(1);
  });
});
