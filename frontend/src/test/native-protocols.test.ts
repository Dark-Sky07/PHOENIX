import { describe, expect, it } from 'vitest';

import {
  createDefaultAnyTLSInboundSettings,
  createDefaultNaiveInboundSettings,
  createDefaultShadowTLSInboundSettings,
} from '@/lib/xray/inbound-defaults';
import { formValuesToWirePayload } from '@/lib/xray/inbound-form-adapter';
import { genInboundLinks, getInboundClients } from '@/lib/xray/inbound-link';
import { canEnableSniffing, canEnableStream } from '@/lib/xray/protocol-capabilities';
import { inboundFromDb } from '@/lib/xray/inbound-from-db';
import type { InboundFormValues } from '@/schemas/forms/inbound-form';
import {
  AnyTLSInboundSettingsSchema,
  NaiveInboundSettingsSchema,
  ShadowTLSInboundSettingsSchema,
} from '@/schemas/protocols/inbound/native';
import { hasShareLink } from '@/pages/inbounds/info/helpers';

const CLIENT = { email: 'alice@example.test', password: 'pa:ss@word', enable: true };
const BASE = {
  port: 443,
  listen: '0.0.0.0',
  tag: 'native-test',
  remark: 'Native edge',
  enable: true,
  expiryTime: 0,
  up: 0,
  down: 0,
  total: 0,
  sniffing: '',
};

describe('managed native inbound schemas', () => {
  it('accept only the closed certificate, protocol, and credential contract', () => {
    expect(AnyTLSInboundSettingsSchema.parse({
      certificate: { source: 'panel' },
      clients: [CLIENT],
    })).toEqual({ certificate: { source: 'panel' }, clients: [CLIENT] });
    expect(NaiveInboundSettingsSchema.parse({
      certificate: { source: 'dns_profile', dnsProfileId: 12 },
      network: 'udp',
      clients: [CLIENT],
    }).network).toBe('udp');
    expect(ShadowTLSInboundSettingsSchema.parse({
      coverCertificate: { source: 'panel' },
      version: 3,
      clients: [CLIENT],
    }).version).toBe(3);

    expect(AnyTLSInboundSettingsSchema.safeParse({
      certificate: { source: 'panel', certificateFile: '/etc/secret.pem' },
      clients: [CLIENT],
    }).success).toBe(false);
    expect(NaiveInboundSettingsSchema.safeParse({
      certificate: { source: 'panel' },
      network: 'tcp',
      clients: [{ ...CLIENT, arbitrarySidecarOption: true }],
    }).success).toBe(false);
    expect(ShadowTLSInboundSettingsSchema.safeParse({
      coverCertificate: { source: 'panel' },
      version: 2,
      clients: [CLIENT],
    }).success).toBe(false);
  });

  it('produces valid default settings with a managed credential', () => {
    const seed = { ...CLIENT, password: 'fixed-password' };
    expect(AnyTLSInboundSettingsSchema.parse(createDefaultAnyTLSInboundSettings(seed)).clients).toEqual([seed]);
    expect(NaiveInboundSettingsSchema.parse(createDefaultNaiveInboundSettings(seed)).clients).toEqual([seed]);
    expect(ShadowTLSInboundSettingsSchema.parse(createDefaultShadowTLSInboundSettings(seed)).clients).toEqual([seed]);
  });
});

describe('managed native form and share-link boundaries', () => {
  it('never serializes an Xray stream or sniffing payload for a native listener', () => {
    const values = {
      ...BASE,
      protocol: 'naive',
      trafficReset: 'never',
      lastTrafficResetTime: 0,
      nodeId: null,
      shareAddrStrategy: 'node',
      shareAddr: '',
      subSortIndex: 1,
      settings: {
        certificate: { source: 'panel' },
        network: 'tcp',
        clients: [CLIENT],
      },
      // This is deliberately present to prove the form adapter drops stale
      // Xray fields after an operator switches protocols.
      streamSettings: { network: 'ws', security: 'tls', wsSettings: { path: '/stale' } },
      sniffing: { enabled: true, destOverride: ['http'] },
    } as unknown as InboundFormValues;

    const payload = formValuesToWirePayload(values);
    expect(payload.streamSettings).toBe('');
    expect(payload.sniffing).toBe('');
    expect(JSON.parse(payload.settings)).toEqual({
      certificate: { source: 'panel' },
      network: 'tcp',
      clients: [CLIENT],
    });
    expect(canEnableStream({ protocol: 'naive' })).toBe(false);
    expect(canEnableSniffing({ protocol: 'naive' })).toBe(false);
  });

  it('generates portable AnyTLS and Naive links but intentionally no ShadowTLS URI', () => {
    const anytls = inboundFromDb({
      ...BASE,
      protocol: 'anytls',
      settings: { certificate: { source: 'panel' }, clients: [CLIENT] },
      streamSettings: '',
    });
    const naive = inboundFromDb({
      ...BASE,
      protocol: 'naive',
      settings: { certificate: { source: 'panel' }, network: 'udp', clients: [CLIENT] },
      streamSettings: '',
    });
    const shadowtls = inboundFromDb({
      ...BASE,
      protocol: 'shadowtls',
      settings: { coverCertificate: { source: 'panel' }, version: 3, clients: [CLIENT] },
      streamSettings: '',
    });

    expect(genInboundLinks({ inbound: anytls, remark: 'Native edge', fallbackHostname: 'sub.example.test' }))
      .toBe('anytls://pa%3Ass%40word@sub.example.test:443#Native%20edge');
    expect(genInboundLinks({ inbound: naive, remark: 'Native edge', fallbackHostname: 'sub.example.test' }))
      .toBe('naive+quic://alice%40example.test:pa%3Ass%40word@sub.example.test:443#Native%20edge');
    expect(getInboundClients(shadowtls)).toBeNull();
    expect(genInboundLinks({ inbound: shadowtls, remark: 'Native edge', fallbackHostname: 'sub.example.test' })).toBe('');

    expect(hasShareLink('anytls')).toBe(true);
    expect(hasShareLink('naive')).toBe(true);
    expect(hasShareLink('shadowtls')).toBe(false);
  });
});
