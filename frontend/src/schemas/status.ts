import { z } from 'zod';

export const CurTotalInputSchema = z.object({
  current: z.number().optional(),
  total: z.number().optional(),
});

export const NetIOSchema = z.object({
  up: z.number(),
  down: z.number(),
});

export const NetTrafficSchema = z.object({
  sent: z.number(),
  recv: z.number(),
});

export const PublicIPSchema = z.object({
  ipv4: z.union([z.string(), z.number()]),
  ipv6: z.union([z.string(), z.number()]),
});

export const AppStatsSchema = z.object({
  threads: z.number(),
  mem: z.number(),
  uptime: z.number(),
});

export const XrayInfoSchema = z.object({
  state: z.string(),
  errorMsg: z.string(),
  version: z.string(),
  color: z.string(),
}).partial();

export const DaemonInfoSchema = z.object({
  state: z.string(),
  errorMsg: z.string(),
  inboundCount: z.number(),
  onlineClients: z.number(),
  manualStop: z.boolean(),
}).partial();

export const NativeSidecarInfoSchema = z.object({
  supported: z.boolean(),
  state: z.string(),
  errorMsg: z.string(),
  inboundCount: z.number().int().nonnegative(),
  clientCount: z.number().int().nonnegative(),
  lastReconciledAt: z.number().int().nonnegative(),
});

export const CounterIncidentStatusSchema = z.object({
  available: z.boolean(),
  databaseCount: z.number().int().nonnegative(),
  // Optional for a rolling upgrade: an older panel's status response has no
  // transient-poll classification and must remain conservatively reviewable.
  activePollCount: z.number().int().nonnegative().optional(),
  // Added after the initial safety summary. Missing counts from an older
  // backend remain unknown rather than being interpreted as zero evidence.
  xrayJournalCount: z.number().int().nonnegative().optional(),
  tuicJournalCount: z.number().int().nonnegative().optional(),
  nativeJournalCount: z.number().int().nonnegative().optional(),
  fallbackPresent: z.boolean(),
  maintenanceActive: z.boolean().optional(),
  maintenanceRecoveryPending: z.boolean().optional(),
  pendingInProcess: z.boolean(),
  daemonIdentityCount: z.number().int().nonnegative().optional(),
});

export const NodeSnapshotSafetyStatusSchema = z.object({
  available: z.boolean(),
  nodeCount: z.number().int().nonnegative(),
});

export const StatusSchema = z.object({
  counterIncidents: CounterIncidentStatusSchema.optional(),
  nodeSnapshotSafety: NodeSnapshotSafetyStatusSchema.optional(),
  cpu: z.number().optional(),
  cpuCores: z.number().optional(),
  logicalPro: z.number().optional(),
  cpuSpeedMhz: z.number().optional(),
  disk: CurTotalInputSchema.optional(),
  loads: z.array(z.number()).optional(),
  mem: CurTotalInputSchema.optional(),
  netIO: NetIOSchema.optional(),
  netTraffic: NetTrafficSchema.optional(),
  publicIP: PublicIPSchema.optional(),
  swap: CurTotalInputSchema.optional(),
  tcpCount: z.number().optional(),
  udpCount: z.number().optional(),
  uptime: z.number().optional(),
  appUptime: z.number().optional(),
  appStats: AppStatsSchema.optional(),
  xray: XrayInfoSchema.optional(),
  nativeSidecar: NativeSidecarInfoSchema.optional(),
  openvpn: DaemonInfoSchema.optional(),
  l2tp: DaemonInfoSchema.optional(),
  pppvpn: DaemonInfoSchema.optional(),
});

export type StatusInput = z.infer<typeof StatusSchema>;
