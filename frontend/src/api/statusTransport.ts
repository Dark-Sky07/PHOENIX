import { useSyncExternalStore } from 'react';

// The server publishes status snapshots every two seconds over the authenticated
// admin WebSocket. Keep HTTP as a compatibility fallback for an interrupted
// socket, an older server, or a proxy that does not pass WebSockets through.
const STATUS_PUSH_GRACE_MS = 7_000;

let lastStatusPushAt = 0;
let staleTimer: ReturnType<typeof setTimeout> | null = null;
const listeners = new Set<() => void>();

function emit() {
  for (const listener of listeners) listener();
}

function scheduleStaleNotification() {
  if (staleTimer !== null) clearTimeout(staleTimer);
  staleTimer = setTimeout(() => {
    staleTimer = null;
    emit();
  }, STATUS_PUSH_GRACE_MS);
}

/** Records a validated server-status WebSocket event. */
export function noteStatusPush() {
  lastStatusPushAt = Date.now();
  scheduleStaleNotification();
  emit();
}

export function hasRecentStatusPush() {
  return lastStatusPushAt > 0 && Date.now() - lastStatusPushAt < STATUS_PUSH_GRACE_MS;
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

/**
 * Changes once status pushes begin and again when they go stale. That lets the
 * status query pause redundant REST polling while retaining the configured
 * polling interval as a safe fallback.
 */
export function useRecentStatusPush() {
  return useSyncExternalStore(subscribe, hasRecentStatusPush, () => false);
}
