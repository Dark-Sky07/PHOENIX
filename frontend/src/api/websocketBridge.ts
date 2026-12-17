import { useEffect } from 'react';
import { useQueryClient, type QueryClient } from '@tanstack/react-query';

import { WebSocketClient } from '@/api/websocket';
import { keys } from '@/api/queryKeys';
import { isRecentLocalInvalidate } from '@/api/invalidationTracker';
import { noteStatusPush } from '@/api/statusTransport';
import { useSession } from '@/api/queries/useSession';
import { Status } from '@/models/status';
import { StatusSchema } from '@/schemas/status';

type Handler = (payload: unknown) => void;

interface SharedClient {
  connect(): void;
  on(event: string, fn: Handler): void;
  off(event: string, fn: Handler): void;
}

let sharedClient: SharedClient | null = null;

function getSharedClient(): SharedClient {
  if (sharedClient) return sharedClient;
  const basePath = (typeof window !== 'undefined' && window.X_UI_BASE_PATH) || '';
  sharedClient = new WebSocketClient(basePath) as SharedClient;
  return sharedClient;
}

let invalidateTimer: number | null = null;

/**
 * Applies a verified status push to the same React Query entry used by REST.
 * Validation keeps a malformed proxy/WebSocket payload from replacing the last
 * known-good dashboard snapshot. The Status constructor preserves rolling
 * upgrade behaviour for newly added optional fields.
 */
export function applyStatusPush(queryClient: QueryClient, payload: unknown): boolean {
  const parsed = StatusSchema.safeParse(payload);
  if (!parsed.success) return false;
  queryClient.setQueryData(keys.server.status(), new Status(parsed.data));
  noteStatusPush();
  return true;
}

export function useWebSocketBridge() {
  const queryClient = useQueryClient();
  const { isReseller } = useSession();

  useEffect(() => {
    // The panel-wide websocket hub is admin-only; reseller sessions get 403.
    if (isReseller) return;
    const client = getSharedClient();

    const onInvalidate: Handler = (payload) => {
      const p = payload as { type?: string } | undefined;
      if (!p || (p.type !== 'inbounds' && p.type !== 'clients')) return;
      if (invalidateTimer != null) clearTimeout(invalidateTimer);
      invalidateTimer = window.setTimeout(() => {
        invalidateTimer = null;
        if (isRecentLocalInvalidate()) return;
        if (p.type === 'inbounds') {
          queryClient.invalidateQueries({ queryKey: ['inbounds'] });
        } else {
          queryClient.invalidateQueries({ queryKey: ['clients'] });
        }
        // Reseller usage (online count, traffic, quotas) changes with
        // inbounds/clients too — keep the reseller list + overview live.
        queryClient.invalidateQueries({ queryKey: ['resellers'] });
      }, 200);
    };

    const onOutbounds: Handler = (payload) => {
      queryClient.setQueryData(keys.xray.outboundsTraffic(), payload);
    };

    const onNodes: Handler = (payload) => {
      if (!Array.isArray(payload)) return;
      queryClient.setQueryData(keys.nodes.list(), payload);
    };

    const onInbounds: Handler = (payload) => {
      if (!Array.isArray(payload)) return;
      queryClient.setQueryData(keys.inbounds.slim(), payload);
    };

    const onStatus: Handler = (payload) => {
      applyStatusPush(queryClient, payload);
    };

    client.on('invalidate', onInvalidate);
    client.on('outbounds', onOutbounds);
    client.on('nodes', onNodes);
    client.on('inbounds', onInbounds);
    client.on('status', onStatus);
    client.connect();

    return () => {
      client.off('invalidate', onInvalidate);
      client.off('outbounds', onOutbounds);
      client.off('nodes', onNodes);
      client.off('inbounds', onInbounds);
      client.off('status', onStatus);
      if (invalidateTimer != null) {
        clearTimeout(invalidateTimer);
        invalidateTimer = null;
      }
    };
  }, [queryClient, isReseller]);
}
