import { z } from 'zod';

// Managed native protocols are rendered by PHOENIX's sing-box sidecar, not
// Xray. These schemas intentionally mirror the closed backend contract: an
// operator may select only panel-owned certificate material and protocol
// options, never a filesystem path, PEM blob, command or arbitrary sidecar
// configuration.
export const ManagedCertificateRefSchema = z.discriminatedUnion('source', [
  z.object({
    source: z.literal('panel'),
    dnsProfileId: z.never().optional(),
  }).strict(),
  z.object({
    source: z.literal('dns_profile'),
    dnsProfileId: z.number().int().positive(),
  }).strict(),
]);
export type ManagedCertificateRef = z.infer<typeof ManagedCertificateRefSchema>;

export const NativeInboundClientSchema = z.object({
  email: z.string().trim().min(1),
  password: z.string().min(1),
  enable: z.boolean().default(true),
}).strict();
export type NativeInboundClient = z.infer<typeof NativeInboundClientSchema>;

export const AnyTLSInboundSettingsSchema = z.object({
  certificate: ManagedCertificateRefSchema,
  clients: z.array(NativeInboundClientSchema).min(1).default([]),
}).strict();
export type AnyTLSInboundSettings = z.infer<typeof AnyTLSInboundSettingsSchema>;

export const NaiveInboundSettingsSchema = z.object({
  certificate: ManagedCertificateRefSchema,
  network: z.enum(['tcp', 'udp']).default('tcp'),
  clients: z.array(NativeInboundClientSchema).min(1).default([]),
}).strict();
export type NaiveInboundSettings = z.infer<typeof NaiveInboundSettingsSchema>;

export const ShadowTLSInboundSettingsSchema = z.object({
  coverCertificate: ManagedCertificateRefSchema,
  version: z.literal(3).default(3),
  clients: z.array(NativeInboundClientSchema).min(1).default([]),
}).strict();
export type ShadowTLSInboundSettings = z.infer<typeof ShadowTLSInboundSettingsSchema>;
