import { QueryClient } from '@tanstack/react-query';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { keys } from '@/api/queryKeys';
import { getSharedWebSocketClient } from '@/api/websocket';
import { applyStatusPush } from '@/api/websocketBridge';
import { hasRecentStatusPush } from '@/api/statusTransport';
import { Status } from '@/models/status';

afterEach(() => {
  vi.useRealTimers();
});

describe('server status WebSocket transport', () => {
  it('shares one panel-wide client between independent subscribers', () => {
    expect(getSharedWebSocketClient()).toBe(getSharedWebSocketClient());
  });

  it('updates the REST query cache only for a valid status snapshot and becomes stale safely', () => {
    vi.useFakeTimers();
    const queryClient = new QueryClient();

    expect(applyStatusPush(queryClient, { cpu: 'not-a-number' })).toBe(false);
    expect(queryClient.getQueryData(keys.server.status())).toBeUndefined();

    expect(applyStatusPush(queryClient, {
      cpu: 42,
      mem: { current: 512, total: 1024 },
      xray: { state: 'running' },
    })).toBe(true);

    const status = queryClient.getQueryData<Status>(keys.server.status());
    expect(status).toBeInstanceOf(Status);
    expect(status?.cpu.current).toBe(42);
    expect(status?.mem.total).toBe(1024);
    expect(status?.xray.state).toBe('running');
    expect(hasRecentStatusPush()).toBe(true);

    vi.advanceTimersByTime(7_000);
    expect(hasRecentStatusPush()).toBe(false);
  });
});
