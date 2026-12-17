import { NumberFormatter } from '@/utils';
import { CounterIncidentStatusSchema, NativeSidecarInfoSchema, NodeSnapshotSafetyStatusSchema } from '@/schemas/status';

export class CurTotal {
  current: number;
  total: number;

  constructor(current: number, total: number) {
    this.current = current;
    this.total = total;
  }

  get percent(): number {
    if (this.total === 0) return 0;
    return NumberFormatter.toFixed((this.current / this.total) * 100, 2);
  }

  get color(): string {
    const p = this.percent;
    if (p < 80) return '#1677ff';
    if (p < 90) return '#faad14';
    return '#ff4d4f';
  }
}

const XRAY_STATE_COLORS: Record<string, string> = {
  running: 'green',
  stop: 'orange',
  error: 'red',
};

export interface NetIO {
  up: number;
  down: number;
}

export interface NetTraffic {
  sent: number;
  recv: number;
}

export interface PublicIP {
  ipv4: string | number;
  ipv6: string | number;
}

export interface AppStats {
  threads: number;
  mem: number;
  uptime: number;
}

export interface XrayInfo {
  state: 'running' | 'stop' | 'error' | string;
  errorMsg: string;
  version: string;
  color: string;
}

export interface DaemonInfo {
  state: 'running' | 'stop' | 'error' | string;
  errorMsg: string;
  inboundCount: number;
  onlineClients: number;
  manualStop: boolean;
  color: string;
}

/** A deliberately small, read-only view of PHOENIX-managed sing-box runtime. */
export interface NativeSidecarInfo {
  supported: boolean;
  state: 'running' | 'stop' | 'error' | string;
  errorMsg: string;
  inboundCount: number;
  clientCount: number;
  lastReconciledAt: number;
  color: string;
}

export interface CounterIncidentStatus {
  available: boolean;
  databaseCount: number;
  /** Recent in-flight polls; these are transient collection work, not cleared evidence. */
  activePollCount?: number;
  /** Local fail-closed journals, reported separately from database barriers. */
  xrayJournalCount?: number;
  tuicJournalCount?: number;
  nativeJournalCount?: number;
  fallbackPresent: boolean;
  /** The updater's fail-closed replacement barrier is still present. */
  maintenanceActive?: boolean;
  /** A dead updater hand-off will be settled after one safe Xray poll. */
  maintenanceRecoveryPending?: boolean;
  pendingInProcess: boolean;
  daemonIdentityCount?: number;
}

export interface NodeSnapshotSafetyStatus {
  available: boolean;
  nodeCount: number;
}

interface StatusInput {
  counterIncidents?: CounterIncidentStatus;
  nodeSnapshotSafety?: NodeSnapshotSafetyStatus;
  cpu?: number;
  cpuCores?: number;
  logicalPro?: number;
  cpuSpeedMhz?: number;
  disk?: { current?: number; total?: number };
  loads?: number[];
  mem?: { current?: number; total?: number };
  netIO?: NetIO;
  netTraffic?: NetTraffic;
  publicIP?: PublicIP;
  swap?: { current?: number; total?: number };
  tcpCount?: number;
  udpCount?: number;
  uptime?: number;
  appUptime?: number;
  appStats?: AppStats;
  xray?: Partial<XrayInfo>;
  nativeSidecar?: Partial<NativeSidecarInfo>;
  openvpn?: Partial<DaemonInfo>;
  l2tp?: Partial<DaemonInfo>;
  pppvpn?: Partial<DaemonInfo>;
}

export class Status {
  counterIncidents?: CounterIncidentStatus;
  nodeSnapshotSafety?: NodeSnapshotSafetyStatus;
  cpu: CurTotal = new CurTotal(0, 0);
  cpuCores = 0;
  logicalPro = 0;
  cpuSpeedMhz = 0;
  disk: CurTotal = new CurTotal(0, 0);
  loads: number[] = [0, 0, 0];
  mem: CurTotal = new CurTotal(0, 0);
  netIO: NetIO = { up: 0, down: 0 };
  netTraffic: NetTraffic = { sent: 0, recv: 0 };
  publicIP: PublicIP = { ipv4: 0, ipv6: 0 };
  swap: CurTotal = new CurTotal(0, 0);
  tcpCount = 0;
  udpCount = 0;
  uptime = 0;
  appUptime = 0;
  appStats: AppStats = { threads: 0, mem: 0, uptime: 0 };
  xray: XrayInfo = { state: 'stop', errorMsg: '', version: '', color: '' };
  // Undefined means an older or malformed status response: never infer that
  // the managed native runtime is healthy from missing data.
  nativeSidecar?: NativeSidecarInfo;
  openvpn: DaemonInfo = { state: 'stop', errorMsg: '', inboundCount: 0, onlineClients: 0, manualStop: false, color: '' };
  l2tp: DaemonInfo = { state: 'stop', errorMsg: '', inboundCount: 0, onlineClients: 0, manualStop: false, color: '' };
  pppvpn: DaemonInfo = { state: 'stop', errorMsg: '', inboundCount: 0, onlineClients: 0, manualStop: false, color: '' };

  constructor(data?: StatusInput | null) {
    if (data == null) return;
    // parseMsg deliberately returns raw data on schema failure. Validate this
    // safety signal independently so malformed or older responses are unknown,
    // never silently interpreted as a clean incident status.
    const incidents = CounterIncidentStatusSchema.safeParse(data.counterIncidents);
    this.counterIncidents = incidents.success ? incidents.data : undefined;
    const nodeSafety = NodeSnapshotSafetyStatusSchema.safeParse(data.nodeSnapshotSafety);
    this.nodeSnapshotSafety = nodeSafety.success ? nodeSafety.data : undefined;

    this.cpu = new CurTotal(data.cpu ?? 0, 100);
    this.cpuCores = data.cpuCores ?? 0;
    this.logicalPro = data.logicalPro ?? 0;
    this.cpuSpeedMhz = data.cpuSpeedMhz ?? 0;
    this.disk = new CurTotal(data.disk?.current ?? 0, data.disk?.total ?? 0);
    this.loads = (data.loads || [0, 0, 0]).map((v) => NumberFormatter.toFixed(v, 2));
    this.mem = new CurTotal(data.mem?.current ?? 0, data.mem?.total ?? 0);
    this.netIO = data.netIO ?? this.netIO;
    this.netTraffic = data.netTraffic ?? this.netTraffic;
    this.publicIP = data.publicIP ?? this.publicIP;
    this.swap = new CurTotal(data.swap?.current ?? 0, data.swap?.total ?? 0);
    this.tcpCount = data.tcpCount ?? 0;
    this.udpCount = data.udpCount ?? 0;
    this.uptime = data.uptime ?? 0;
    this.appUptime = data.appUptime ?? 0;
    this.appStats = data.appStats ?? this.appStats;
    this.xray = { ...this.xray, ...(data.xray || {}) };
    this.xray.color = XRAY_STATE_COLORS[this.xray.state] ?? 'gray';
    const nativeSidecar = NativeSidecarInfoSchema.safeParse(data.nativeSidecar);
    if (nativeSidecar.success) {
      this.nativeSidecar = {
        ...nativeSidecar.data,
        color: XRAY_STATE_COLORS[nativeSidecar.data.state] ?? 'gray',
      };
    }
    this.openvpn = { ...this.openvpn, ...(data.openvpn || {}) };
    this.openvpn.color = XRAY_STATE_COLORS[this.openvpn.state] ?? 'gray';
    this.l2tp = { ...this.l2tp, ...(data.l2tp || {}) };
    this.l2tp.color = XRAY_STATE_COLORS[this.l2tp.state] ?? 'gray';
    this.pppvpn = { ...this.pppvpn, ...(data.pppvpn || {}) };
    this.pppvpn.color = XRAY_STATE_COLORS[this.pppvpn.state] ?? 'gray';
  }
}
