import { useEffect } from 'react';

import { getSharedWebSocketClient } from '@/api/websocket';
import { useSession } from '@/api/queries/useSession';

type Handler = (payload: unknown) => void;

/**
 * Subscribes a route to the authenticated, panel-wide WebSocket connection.
 * The server permits this endpoint only for administrators, so waiting for the
 * session prevents reseller views from opening a socket that would be rejected.
 */
export function useWebSocket(handlers: Record<string, Handler>) {
  const { isAdmin } = useSession();
  const topicKey = Object.keys(handlers).sort().join('|');

  useEffect(() => {
    if (!isAdmin) return;
    const client = getSharedWebSocketClient();
    const entries = Object.entries(handlers);
    for (const [event, fn] of entries) client.on(event, fn);
    client.connect();
    return () => {
      for (const [event, fn] of entries) client.off(event, fn);
    };
    // Route callers provide stable callbacks. topicKey deliberately changes
    // only when the set of requested server topics changes (for example when
    // the Xray Outbounds section is opened), avoiding needless resubscription
    // on ordinary renders.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [isAdmin, topicKey]);
}
