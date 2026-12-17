import { describe, expect, it } from 'vitest';

import { isOnlineOnInbound, onlineEmailKey, toGuidOnlineMap } from '@/pages/inbounds/useInbounds';

describe('inbound online presence', () => {
  it('matches Xray online email identities without case or whitespace drift', () => {
    const online = toGuidOnlineMap({ 'panel-guid': [' Alice@Example.test '] });
    expect(online.get('panel-guid')?.has(onlineEmailKey('alice@example.test'))).toBe(true);
    expect(isOnlineOnInbound('alice@example.test', online.get('panel-guid'), undefined, true)).toBe(true);
  });

  it('keeps a live-only Xray connection visible when another inbound is active', () => {
    const online = new Set(['idle@example.test', 'moving@example.test']);
    const liveOnly = new Set(['idle@example.test']);

    // The tag carried no bytes, but the connection API confirms this account
    // is still connected and cannot provide a per-inbound attribution.
    expect(isOnlineOnInbound('idle@example.test', online, liveOnly, false)).toBe(true);
    // A delta-backed user stays scoped to an inbound with observed activity.
    expect(isOnlineOnInbound('moving@example.test', online, liveOnly, false)).toBe(false);
    expect(isOnlineOnInbound('moving@example.test', online, liveOnly, true)).toBe(true);
  });
});
