import { useQuery } from '@tanstack/react-query';
import { useMemo } from 'react';

import { HttpUtil } from '@/utils';
import { parseMsg } from '@/utils/zodValidate';
import { Status } from '@/models/status';
import { StatusSchema } from '@/schemas/status';
import { keys } from '@/api/queryKeys';
import { useRecentStatusPush } from '@/api/statusTransport';

const POLL_INTERVAL_MS = 2000;

async function fetchStatus(): Promise<Status> {
  const msg = await HttpUtil.get('/panel/api/server/status', undefined, { silent: true });
  if (!msg?.success) throw new Error(msg?.msg || 'Failed to fetch status');
  const validated = parseMsg(msg, StatusSchema, 'server/status');
  return new Status(validated.obj);
}

export function useStatusQuery(refreshSeconds = 2) {
  const hasRecentStatusPush = useRecentStatusPush();
  const pollInterval = Math.max(2, Math.min(60, refreshSeconds)) * 1000 || POLL_INTERVAL_MS;
  const query = useQuery({
    queryKey: keys.server.status(),
    queryFn: fetchStatus,
    // The admin WebSocket already carries the same full snapshot every two
    // seconds. Do not duplicate it with an HTTP request while that transport
    // is healthy; the transport store re-enables this configured interval if
    // pushes stop for more than the grace period.
    refetchInterval: hasRecentStatusPush ? false : pollInterval,
    refetchIntervalInBackground: false,
    refetchOnWindowFocus: !hasRecentStatusPush,
    staleTime: 0,
  });

  const status = useMemo(() => query.data ?? new Status(), [query.data]);
  const refresh = async () => { await query.refetch(); };

  return {
    status,
    fetched: query.data !== undefined || query.isError,
    fetchError: query.error ? (query.error as Error).message : '',
    refresh,
  };
}
