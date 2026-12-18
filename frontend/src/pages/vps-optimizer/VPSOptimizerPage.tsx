import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Alert,
  Button,
  Card,
  ConfigProvider,
  Descriptions,
  Input,
  InputNumber,
  Layout,
  Modal,
  Progress,
  Result,
  Select,
  Space,
  Spin,
  Tag,
  Tooltip,
  Typography,
  message,
} from 'antd';
import {
  ApiOutlined,
  AreaChartOutlined,
  CheckCircleOutlined,
  ClearOutlined,
  CloudDownloadOutlined,
  CloudServerOutlined,
  CodeOutlined,
  DashboardOutlined,
  DatabaseOutlined,
  DeleteOutlined,
  GlobalOutlined,
  HddOutlined,
  LineChartOutlined,
  ReloadOutlined,
  SafetyCertificateOutlined,
  SwapOutlined,
  ThunderboltOutlined,
  ToolOutlined,
  WarningOutlined,
} from '@ant-design/icons';

import AppSidebar from '@/layouts/AppSidebar';
import { PageHeader, StatStrip, type StatItem } from '@/components/ui';
import { Sparkline } from '@/components/viz';
import { useTheme } from '@/hooks/useTheme';
import { useMediaQuery } from '@/hooks/useMediaQuery';
import { keys } from '@/api/queryKeys';
import { HttpUtil, SizeFormatter, TimeFormatter } from '@/utils';
import { setMessageInstance } from '@/utils/messageBus';
import './VPSOptimizerPage.css';

interface OptimizerCapacity {
  current: number;
  total: number;
}

interface OptimizerStatus {
  supported: boolean;
  privileged: boolean;
  platform: string;
  distribution: string;
  version: string;
  packageManager: string;
  memory: OptimizerCapacity;
  swap: OptimizerCapacity;
  memoryPressure?: {
    available: number;
    availablePercent: number;
    level: 'normal' | 'elevated' | 'critical' | 'unknown' | string;
    psiAvailable: boolean;
    someAvg10: number;
    fullAvg10: number;
  };
  databasePool?: {
    available: boolean;
    backend: string;
    openConnections: number;
    inUseConnections: number;
    idleConnections: number;
    maxOpenConnections: number;
  };
  swappiness: {
    available: boolean;
    current: number;
    persisted: boolean;
    persistedValue: number;
    liveMatchesPersisted: boolean;
    minAllowed: number;
    maxAllowed: number;
  };
  managedSwap: {
    path: string;
    exists: boolean;
    active: boolean;
    persisted: boolean;
    sizeBytes: number;
    legacyRecoveryCopy: boolean;
    legacyRecoverySizeBytes: number;
  };
  recovery: {
    available: boolean;
    action?: string;
    createdAt?: number;
    rollbackAvailable: boolean;
    rollbackReason?: string;
    packageManifest: boolean;
  };
  capabilities: {
    packageUpdates: boolean;
    operationalTools: boolean;
    packageCacheCleanup: boolean;
    filesystemTrim: boolean;
    managedSwap: boolean;
    swappiness: boolean;
    panelMemoryRelease?: boolean;
  };
  warnings?: string[];
}

interface OptimizerActionResult {
  action: string;
  message: string;
  output?: string;
}

interface OptimizerActionRequest {
  action: string;
  swappiness?: number;
  swapSizeGiB?: number;
}

interface HostCapacity {
  current: number;
  total: number;
}

interface ManagedServiceSnapshot {
  state: string;
  inboundCount?: number;
  onlineClients?: number;
  supported?: boolean;
  clientCount?: number;
}

interface HostMetricSnapshot {
  cpu: number;
  cpuCores: number;
  logicalPro: number;
  cpuSpeedMhz: number;
  mem: HostCapacity;
  swap: HostCapacity;
  disk: HostCapacity;
  diskIO: { read: number; write: number };
  loads: number[];
  netIO: { up: number; down: number; pktUp: number; pktDown: number };
  netTraffic: { sent: number; recv: number; pktSent: number; pktRecv: number };
  uptime: number;
  tcpCount: number;
  udpCount: number;
  publicIP: { ipv4: string | number; ipv6: string | number };
  appStats: { threads: number; mem: number; uptime: number };
  xray: { state: string; version: string; errorMsg?: string };
  nativeSidecar?: ManagedServiceSnapshot;
  openvpn?: ManagedServiceSnapshot;
  l2tp?: ManagedServiceSnapshot;
  pppvpn?: ManagedServiceSnapshot;
  amneziawg?: { configured: boolean; running: boolean };
}

interface MetricSample {
  t: number;
  v: number;
}

const HISTORY_METRICS = [
  'cpu', 'mem', 'swap', 'netUp', 'netDown', 'diskRead', 'diskWrite', 'diskUsage', 'load1', 'load5', 'load15', 'tcpCount', 'udpCount',
] as const;
type HistoryMetric = typeof HISTORY_METRICS[number];
type MetricHistory = Record<HistoryMetric, MetricSample[]>;

const JSON_OPTIONS = { silent: true, headers: { 'Content-Type': 'application/json' } } as const;
const SWAPPINESS_PRESETS = [10, 30, 50, 60, 80];

function ratioPercent(capacity: OptimizerCapacity): number {
  if (!capacity.total) return 0;
  return Math.max(0, Math.min(100, Math.round((capacity.current / capacity.total) * 100)));
}

function formatCapacity(capacity: OptimizerCapacity): string {
  return `${SizeFormatter.sizeFormat(capacity.current)} / ${SizeFormatter.sizeFormat(capacity.total)}`;
}

function formatRecoveryTime(value?: number): string {
  if (!value) return '—';
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? '—' : date.toLocaleString();
}

function safeNumber(value: unknown): number {
  const numberValue = typeof value === 'number' ? value : Number(value);
  return Number.isFinite(numberValue) ? numberValue : 0;
}

function requiresRecentReauthentication(messageText: string): boolean {
  return messageText.toLowerCase().includes('recent reauthentication required');
}

function formatRate(value: number): string {
  return `${SizeFormatter.sizeFormat(Math.max(0, safeNumber(value)))}/s`;
}

function formatTimestamp(seconds: number): string {
  const date = new Date(seconds * 1000);
  if (Number.isNaN(date.getTime())) return '—';
  return date.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' });
}

function capacityPercent(capacity?: HostCapacity): number {
  if (!capacity?.total) return 0;
  return Math.max(0, Math.min(100, (capacity.current / capacity.total) * 100));
}

function emptyMetricHistory(): MetricHistory {
  const history = {} as MetricHistory;
  for (const metric of HISTORY_METRICS) history[metric] = [];
  return history;
}

function buildHistoryChart(history: MetricHistory, ...metrics: HistoryMetric[]): { values: number[][]; labels: string[] } {
  const timestamps = Array.from(new Set(metrics.flatMap((metric) => history[metric].map((point) => point.t)))).sort((left, right) => left - right).slice(-60);
  const values = metrics.map((metric) => {
    const points = new Map(history[metric].map((point) => [point.t, point.v]));
    return timestamps.map((timestamp) => safeNumber(points.get(timestamp)));
  });
  return { values, labels: timestamps.map(formatTimestamp) };
}

function mergeMetricHistory(base: MetricHistory, live: MetricHistory): MetricHistory {
  return Object.fromEntries(HISTORY_METRICS.map((metric) => {
    const merged = new Map<number, number>();
    for (const point of base[metric]) merged.set(point.t, point.v);
    for (const point of live[metric]) merged.set(point.t, point.v);
    return [metric, Array.from(merged, ([t, v]) => ({ t, v })).sort((left, right) => left.t - right.t).slice(-60)];
  })) as MetricHistory;
}

function hostSampleMetrics(snapshot: HostMetricSnapshot): Record<HistoryMetric, number> {
  return {
    cpu: safeNumber(snapshot.cpu),
    mem: capacityPercent(snapshot.mem),
    swap: capacityPercent(snapshot.swap),
    netUp: safeNumber(snapshot.netIO?.up),
    netDown: safeNumber(snapshot.netIO?.down),
    diskRead: safeNumber(snapshot.diskIO?.read),
    diskWrite: safeNumber(snapshot.diskIO?.write),
    diskUsage: capacityPercent(snapshot.disk),
    load1: safeNumber(snapshot.loads?.[0]),
    load5: safeNumber(snapshot.loads?.[1]),
    load15: safeNumber(snapshot.loads?.[2]),
    tcpCount: safeNumber(snapshot.tcpCount),
    udpCount: safeNumber(snapshot.udpCount),
  };
}

function healthTone(snapshot?: HostMetricSnapshot): { label: string; color: string; pressure: number } {
  if (!snapshot) return { label: 'Waiting for live host data', color: 'default', pressure: 0 };
  const pressure = Math.max(safeNumber(snapshot.cpu), capacityPercent(snapshot.mem), capacityPercent(snapshot.disk), capacityPercent(snapshot.swap));
  if (pressure >= 90) return { label: 'Critical pressure', color: 'error', pressure };
  if (pressure >= 80) return { label: 'Elevated pressure', color: 'warning', pressure };
  return { label: 'Healthy capacity', color: 'success', pressure };
}

function memoryPressurePresentation(level?: string): { label: string; color: string } {
  switch (level) {
    case 'critical': return { label: 'Critical RAM pressure', color: 'error' };
    case 'elevated': return { label: 'Elevated RAM pressure', color: 'warning' };
    case 'normal': return { label: 'RAM headroom available', color: 'success' };
    default: return { label: 'RAM pressure unavailable', color: 'default' };
  }
}

function serviceTagColor(state?: string): string {
  if (state === 'running') return 'green';
  if (state === 'error') return 'red';
  if (state === 'stop') return 'default';
  return 'blue';
}

async function fetchOptimizerStatus(): Promise<OptimizerStatus> {
  const msg = await HttpUtil.get<OptimizerStatus>('/panel/api/server/optimizer/status', undefined, { silent: true });
  if (!msg.success || !msg.obj) throw new Error(msg.msg || 'Unable to load VPS Optimizer status.');
  return msg.obj;
}

async function fetchHostSnapshot(): Promise<HostMetricSnapshot> {
  const msg = await HttpUtil.get<HostMetricSnapshot>('/panel/api/server/status', undefined, { silent: true });
  if (!msg.success || !msg.obj) throw new Error(msg.msg || 'Unable to load live host telemetry.');
  return msg.obj;
}

async function fetchMetricHistory(): Promise<MetricHistory> {
  const results = await Promise.all(HISTORY_METRICS.map(async (metric) => {
    try {
      const msg = await HttpUtil.get<MetricSample[]>(`/panel/api/server/history/${metric}/2`, undefined, { silent: true });
      if (!msg.success || !Array.isArray(msg.obj)) return [metric, []] as const;
      const samples = msg.obj
        .map((point) => ({ t: safeNumber(point?.t), v: safeNumber(point?.v) }))
        .filter((point) => point.t > 0)
        .slice(-60);
      return [metric, samples] as const;
    } catch {
      return [metric, []] as const;
    }
  }));
  return Object.fromEntries(results) as MetricHistory;
}

interface TelemetryChartProps {
  title: string;
  icon: React.ReactNode;
  data: { values: number[][]; labels: string[] };
  stroke: string;
  stroke2?: string;
  stroke3?: string;
  name1?: string;
  name2?: string;
  name3?: string;
  formatter: (value: number) => string;
  valueMax?: number | null;
}

function TelemetryChartCard({
  title, icon, data, stroke, stroke2, stroke3, name1, name2, name3, formatter, valueMax = null,
}: TelemetryChartProps) {
  const [primary = [], secondary = [], tertiary = []] = data.values;
  const hasData = primary.length > 0;
  return (
    <Card className="optimizer-telemetry-chart" title={<Space size={8}>{icon}<span>{title}</span></Space>}>
      {hasData ? (
        <Sparkline
          data={primary}
          data2={secondary}
          data3={tertiary}
          labels={data.labels}
          height={196}
          stroke={stroke}
          stroke2={stroke2}
          stroke3={stroke3}
          name1={name1}
          name2={name2}
          name3={name3}
          showAxes
          showTooltip
          showGrid
          maxPoints={60}
          tickCountX={4}
          valueMin={0}
          valueMax={valueMax}
          yFormatter={formatter}
          tooltipFormatter={formatter}
          tooltipLabelFormatter={(label) => label}
        />
      ) : <div className="optimizer-chart-empty">Collecting the first live samples…</div>}
    </Card>
  );
}

export default function VPSOptimizerPage() {
  const { t } = useTranslation();
  const { isDark, isUltra, antdThemeConfig } = useTheme();
  const { isMobile } = useMediaQuery();
  const [messageApi, messageContextHolder] = message.useMessage();
  const [modal, modalContextHolder] = Modal.useModal();
  const queryClient = useQueryClient();
  const [swapSizeGiB, setSwapSizeGiB] = useState(2);
  const [swappiness, setSwappiness] = useState(50);
  const [lastResult, setLastResult] = useState<OptimizerActionResult | null>(null);
  const [liveHistory, setLiveHistory] = useState<MetricHistory>(emptyMetricHistory);
  const [reauthOpen, setReauthOpen] = useState(false);
  const [reauthPassword, setReauthPassword] = useState('');
  const [reauthCode, setReauthCode] = useState('');
  const [reauthing, setReauthing] = useState(false);
  const [pendingReauthAction, setPendingReauthAction] = useState<OptimizerActionRequest | null>(null);
  const appliedReportedSwappiness = useRef<number | null>(null);

  useEffect(() => { setMessageInstance(messageApi); }, [messageApi]);

  const statusQuery = useQuery({
    queryKey: keys.server.optimizer(),
    queryFn: fetchOptimizerStatus,
    refetchInterval: 5_000,
    refetchIntervalInBackground: false,
  });
  const status = statusQuery.data;
  const hostStatusQuery = useQuery({
    queryKey: ['server', 'optimizer', 'telemetry'],
    queryFn: fetchHostSnapshot,
    enabled: !!status?.supported,
    refetchInterval: 3_000,
    refetchIntervalInBackground: false,
    staleTime: 0,
  });
  const historyQuery = useQuery({
    queryKey: ['server', 'optimizer', 'history', 2],
    queryFn: fetchMetricHistory,
    enabled: !!status?.supported,
    staleTime: Infinity,
    refetchOnWindowFocus: false,
  });
  const host = hostStatusQuery.data;
  const reportedSwappiness = status?.swappiness;

  useEffect(() => {
    if (!host || !hostStatusQuery.dataUpdatedAt) return;
    const timestamp = Math.floor(hostStatusQuery.dataUpdatedAt / 1000);
    const sample = hostSampleMetrics(host);
    setLiveHistory((previous) => Object.fromEntries(HISTORY_METRICS.map((metric) => {
      const points = previous[metric];
      const next = [...points, { t: timestamp, v: sample[metric] }];
      return [metric, next.slice(-60)];
    })) as MetricHistory);
  }, [host, hostStatusQuery.dataUpdatedAt]);

  useEffect(() => {
    if (reportedSwappiness?.available && appliedReportedSwappiness.current !== reportedSwappiness.current) {
      setSwappiness(reportedSwappiness.current);
      appliedReportedSwappiness.current = reportedSwappiness.current;
    }
  }, [reportedSwappiness]);

  const telemetryHistory = useMemo(
    () => mergeMetricHistory(historyQuery.data ?? emptyMetricHistory(), liveHistory),
    [historyQuery.data, liveHistory],
  );
  const cpuChart = useMemo(() => buildHistoryChart(telemetryHistory, 'cpu'), [telemetryHistory]);
  const memoryChart = useMemo(() => buildHistoryChart(telemetryHistory, 'mem', 'swap'), [telemetryHistory]);
  const networkChart = useMemo(() => buildHistoryChart(telemetryHistory, 'netUp', 'netDown'), [telemetryHistory]);
  const diskChart = useMemo(() => buildHistoryChart(telemetryHistory, 'diskRead', 'diskWrite'), [telemetryHistory]);
  const loadChart = useMemo(() => buildHistoryChart(telemetryHistory, 'load1', 'load5', 'load15'), [telemetryHistory]);
  const connectionChart = useMemo(() => buildHistoryChart(telemetryHistory, 'tcpCount', 'udpCount'), [telemetryHistory]);
  const currentHealth = useMemo(() => healthTone(host), [host]);

  const refreshAll = useCallback(async () => {
    await Promise.all([statusQuery.refetch(), hostStatusQuery.refetch(), historyQuery.refetch()]);
  }, [historyQuery, hostStatusQuery, statusQuery]);

  const actionMutation = useMutation({
    mutationFn: (request: OptimizerActionRequest) => HttpUtil.post<OptimizerActionResult>('/panel/api/server/optimizer/actions', request, JSON_OPTIONS),
  });

  const execute = useCallback(async (request: OptimizerActionRequest) => {
    const response = await actionMutation.mutateAsync(request);
    if (!response.success || !response.obj) {
      const errorMessage = response.msg || 'The VPS Optimizer action could not be completed.';
      if (requiresRecentReauthentication(errorMessage)) {
        // A valid panel session can expire its short proof-of-presence window.
        // Keep the selected action and ask in place rather than losing the
        // optimizer route through the generic unauthenticated-session handler.
        setPendingReauthAction(request);
        setReauthOpen(true);
        return;
      }
      messageApi.error(errorMessage);
      return;
    }
    setLastResult(response.obj);
    messageApi.success(response.obj.message || 'VPS Optimizer action completed.');
    await Promise.all([
      queryClient.invalidateQueries({ queryKey: keys.server.optimizer() }),
      queryClient.invalidateQueries({ queryKey: ['server', 'optimizer', 'telemetry'] }),
      queryClient.invalidateQueries({ queryKey: ['server', 'optimizer', 'history'] }),
    ]);
  }, [actionMutation, messageApi, queryClient]);

  const confirmRecentAuthentication = useCallback(async () => {
    if (!reauthPassword) {
      messageApi.error('Password is required.');
      return;
    }
    setReauthing(true);
    try {
      const response = await HttpUtil.post('/reauth', {
        password: reauthPassword,
        twoFactorCode: reauthCode,
      }, JSON_OPTIONS);
      if (!response.success) {
        messageApi.error(response.msg || 'Could not confirm this sensitive action.');
        return;
      }
      const actionToResume = pendingReauthAction;
      setReauthPassword('');
      setReauthCode('');
      setReauthOpen(false);
      setPendingReauthAction(null);
      messageApi.success('Sensitive actions are confirmed for the next 10 minutes.');
      if (actionToResume) await execute(actionToResume);
    } finally {
      setReauthing(false);
    }
  }, [execute, messageApi, pendingReauthAction, reauthCode, reauthPassword]);

  const cancelRecentAuthentication = useCallback(() => {
    setReauthOpen(false);
    setReauthPassword('');
    setReauthCode('');
    setPendingReauthAction(null);
  }, []);

  const confirmAction = useCallback((request: OptimizerActionRequest, title: string, content: React.ReactNode, danger = false, destructive = false, recordsRecovery = true) => {
    modal.confirm({
      title,
      content: (
        <Space orientation="vertical" size={10} style={{ width: '100%' }}>
          <Alert
            type={destructive ? 'warning' : 'info'}
            showIcon
            message={destructive
              ? 'Swap removal is destructive. PHOENIX records the pre-change configuration, but does not retain the multi-GiB swap file and cannot restore it automatically.'
              : recordsRecovery
                ? 'PHOENIX captures a local pre-change recovery point before this action starts.'
                : 'This action changes no host configuration and does not create a recovery point.'}
          />
          <div>{content}</div>
        </Space>
      ),
      okText: danger ? 'Continue and remove' : 'Continue',
      okType: danger ? 'danger' : 'primary',
      cancelText: t('cancel'),
      onOk: () => execute(request),
    });
  }, [execute, modal, t]);

  const stats = useMemo<StatItem[]>(() => {
    if (!status) return [];
    const swap = host?.swap ?? status.swap;
    const memoryPressure = status.memoryPressure;
    const memoryAvailable = memoryPressure?.available ?? Math.max(0, safeNumber(status.memory.total) - safeNumber(status.memory.current));
    const memoryAvailablePercent = memoryPressure?.availablePercent ?? Math.max(0, 100 - ratioPercent(status.memory));
    const memoryPressureView = memoryPressurePresentation(memoryPressure?.level);
    const diskPercent = host ? Math.round(capacityPercent(host.disk)) : 0;
    const cpuPercent = Math.round(safeNumber(host?.cpu));
    const swapPercent = host ? Math.round(capacityPercent(swap)) : ratioPercent(swap);
    return [
      {
        key: 'cpu', icon: <DashboardOutlined />, tone: cpuPercent >= 90 ? 'danger' : cpuPercent >= 80 ? 'warning' : host ? 'primary' : 'muted',
        label: 'CPU now', value: host ? `${cpuPercent}%` : 'Waiting', hint: host ? `${host.logicalPro || host.cpuCores || '?'} logical processors` : 'Live host telemetry loading',
      },
      {
        key: 'memory', icon: <CloudServerOutlined />, tone: memoryPressure?.level === 'critical' ? 'danger' : memoryPressure?.level === 'elevated' ? 'warning' : 'primary',
        label: 'RAM available', value: SizeFormatter.sizeFormat(memoryAvailable), hint: `${memoryAvailablePercent.toFixed(1)}% headroom · ${memoryPressureView.label}`,
      },
      {
        key: 'disk', icon: <HddOutlined />, tone: diskPercent >= 90 ? 'danger' : diskPercent >= 80 ? 'warning' : host ? 'accent' : 'muted',
        label: 'Root storage', value: host ? `${diskPercent}%` : 'Waiting', hint: host ? formatCapacity(host.disk) : 'Live host telemetry loading',
      },
      {
        key: 'network', icon: <GlobalOutlined />, tone: host && (host.netIO.up || host.netIO.down) ? 'success' : 'muted',
        label: 'Network now', value: host ? `↑ ${formatRate(host.netIO.up)}` : 'Waiting', hint: host ? `↓ ${formatRate(host.netIO.down)} · Swap ${swapPercent}%` : 'Live host telemetry loading',
      },
    ];
  }, [host, status]);

  const swappinessOptions = useMemo(() => {
    const values = new Set(SWAPPINESS_PRESETS);
    if (reportedSwappiness?.available) values.add(reportedSwappiness.current);
    return Array.from(values).sort((left, right) => left - right).map((value) => ({
      value,
      label: SWAPPINESS_PRESETS.includes(value) ? `${value} ${value === 50 ? '— advisory balanced preference' : ''}` : String(value),
    }));
  }, [reportedSwappiness]);

  const pageClass = useMemo(() => {
    const classes = ['vps-optimizer-page'];
    if (isDark) classes.push('is-dark');
    if (isUltra) classes.push('is-ultra');
    return classes.join(' ');
  }, [isDark, isUltra]);

  const actionDisabled = actionMutation.isPending || !status?.privileged;
  const panelMemoryReleaseDisabled = actionMutation.isPending || !status?.capabilities.panelMemoryRelease;
  const activeAction = actionMutation.isPending ? actionMutation.variables?.action : undefined;
  const memoryPressureView = memoryPressurePresentation(status?.memoryPressure?.level);

  return (
    <ConfigProvider theme={antdThemeConfig}>
      {messageContextHolder}
      {modalContextHolder}
      <Modal
        open={reauthOpen}
        title="Confirm sensitive VPS actions"
        okText="Confirm and continue"
        confirmLoading={reauthing}
        onOk={() => void confirmRecentAuthentication()}
        onCancel={cancelRecentAuthentication}
      >
        <Typography.Paragraph>
          Confirm your password to continue the selected VPS Optimizer action. This verification is valid for 10 minutes and does not log you out or leave this page.
        </Typography.Paragraph>
        <Input.Password
          autoFocus
          aria-label="Current password"
          placeholder="Current password"
          autoComplete="current-password"
          value={reauthPassword}
          onChange={(event) => setReauthPassword(event.target.value)}
          onPressEnter={() => void confirmRecentAuthentication()}
        />
        <Input
          aria-label="Two-factor or recovery code"
          placeholder="Two-factor or recovery code, if enabled"
          autoComplete="one-time-code"
          inputMode="numeric"
          style={{ marginTop: 12 }}
          value={reauthCode}
          onChange={(event) => setReauthCode(event.target.value)}
          onPressEnter={() => void confirmRecentAuthentication()}
        />
      </Modal>
      <Layout className={pageClass}>
        <AppSidebar />
        <Layout className="content-shell">
          <Layout.Content id="content-layout" className="content-area">
            <Spin spinning={!statusQuery.data && statusQuery.isFetching} delay={200} size="large">
              {!statusQuery.data && statusQuery.isFetching ? <div className="loading-spacer" /> : statusQuery.error ? (
                <Result
                  status="error"
                  title={t('somethingWentWrong')}
                  subTitle={(statusQuery.error as Error).message}
                  extra={<Button type="primary" onClick={() => void statusQuery.refetch()}>{t('refresh')}</Button>}
                />
              ) : !status?.supported ? (
                <Result
                  status="warning"
                  title="VPS Optimizer requires Linux"
                  subTitle="This host does not expose the Linux swap, sysctl, and package-manager interfaces required for safe panel-managed maintenance."
                  extra={<Button icon={<ReloadOutlined />} onClick={() => void statusQuery.refetch()}>{t('refresh')}</Button>}
                />
              ) : (
                <>
                  <PageHeader
                    eyebrow="HOST MAINTENANCE"
                    title={t('menu.vpsOptimizer', 'VPS Optimizer')}
                    badge={(
                      <Space size={6} wrap>
                        <Tag color={status.privileged ? 'green' : 'warning'}>{status.privileged ? 'Linux host ready' : 'Root access unavailable'}</Tag>
                        <Tag color={memoryPressureView.color} icon={<DatabaseOutlined />}>{memoryPressureView.label}</Tag>
                        <Tag color={host ? currentHealth.color : 'default'} icon={<AreaChartOutlined />}>{host ? 'Live telemetry' : 'Telemetry loading'}</Tag>
                      </Space>
                    )}
                    subtitle={(
                      <>
                        <span>{status.distribution || 'Linux'}{status.version ? ` ${status.version}` : ''}</span>
                        <span className="phoenix-sep">·</span>
                        <span>Fixed, allowlisted maintenance actions only</span>
                      </>
                    )}
                    actions={<Button icon={<ReloadOutlined />} loading={statusQuery.isFetching || hostStatusQuery.isFetching} onClick={() => void refreshAll()}>{t('refresh')}</Button>}
                  />

                  <Alert
                    className="phoenix-rise phoenix-rise-2 optimizer-kernel-notice"
                    type="info"
                    showIcon
                    icon={<SafetyCertificateOutlined />}
                    title="Swap policy is a kernel preference, not a 50% RAM trigger"
                    description="Linux does not provide a supported control that begins swapping at exactly 50% RAM or keeps RAM and swap at a 50/50 balance. vm.swappiness changes reclaim preference only; actual use depends on memory pressure, workloads, cgroups, and the kernel."
                  />
                  {!status.privileged && (
                    <Alert
                      className="phoenix-rise phoenix-rise-2 optimizer-privilege-notice"
                      type="warning"
                      showIcon
                      icon={<WarningOutlined />}
                      title="Host mutations are unavailable"
                      description="Run the PHOENIX service as root on this Linux host to use swap, sysctl, package maintenance, or discard trim actions. Releasing unused panel memory remains available because it affects only the current Go runtime."
                    />
                  )}
                  {status.warnings?.map((warning) => (
                    <Alert key={warning} className="optimizer-warning" type="warning" showIcon message={warning} />
                  ))}
                  <Alert
                    className="phoenix-rise phoenix-rise-2 optimizer-reauth-notice"
                    type="warning"
                    showIcon
                    icon={<SafetyCertificateOutlined />}
                    title="Sensitive host actions require recent confirmation"
                    description="Every mutation requires an interactive superadmin browser session reauthenticated in the last 10 minutes. API tokens, package names, shell commands, URLs, repositories, scripts and custom command arguments are never accepted."
                    action={<Button size="small" onClick={() => setReauthOpen(true)}>Confirm identity</Button>}
                  />
                  {status.recovery.available ? (
                    <Alert
                      className="phoenix-rise phoenix-rise-2 optimizer-recovery-notice"
                      type={status.recovery.rollbackAvailable ? 'success' : 'info'}
                      showIcon
                      icon={status.recovery.rollbackAvailable ? <CheckCircleOutlined /> : <SafetyCertificateOutlined />}
                      title={status.recovery.rollbackAvailable ? 'Latest recovery point is ready' : 'Latest pre-change record is retained'}
                      description={status.recovery.rollbackAvailable
                        ? `Captured before ${status.recovery.action?.replaceAll('_', ' ') || 'the latest action'} at ${formatRecoveryTime(status.recovery.createdAt)}. Restoring it returns PHOENIX-managed swap, fstab, and sysctl state to that point.`
                        : `${status.recovery.rollbackReason || 'This action cannot be safely rolled back automatically.'}${status.recovery.packageManifest ? ' A package-version manifest was retained for operator review.' : ''}`}
                      action={status.recovery.rollbackAvailable ? (
                        <Button
                          size="small"
                          disabled={actionDisabled}
                          loading={activeAction === 'rollback_latest'}
                          onClick={() => confirmAction(
                            { action: 'rollback_latest' },
                            'Restore the latest VPS Optimizer recovery point?',
                            'The current optimizer state is backed up first. PHOENIX will then restore only the managed swap, fstab, and PHOENIX sysctl state recorded before the latest reversible action.',
                            true,
                          )}
                        >Restore latest</Button>
                      ) : undefined}
                    />
                  ) : (
                    <Alert
                      className="phoenix-rise phoenix-rise-2 optimizer-recovery-notice"
                      type="info"
                      showIcon
                      icon={<SafetyCertificateOutlined />}
                      title="Pre-change recovery is enabled"
                      description="Before every VPS Optimizer mutation, PHOENIX creates a local recovery point. Reversible swap and swappiness changes can be restored from the latest point; package updates still need a provider or VM snapshot for a true package rollback."
                    />
                  )}

                  <StatStrip size={isMobile ? 'compact' : 'default'} items={stats} />

                  <section className="optimizer-live-section phoenix-rise phoenix-rise-3" aria-label="Live server telemetry">
                    <Card
                      className="optimizer-live-card"
                      title={<Space size={8}><AreaChartOutlined />Live server observability</Space>}
                      extra={(
                        <Space size={8} wrap>
                          <span className="optimizer-live-updated">{host ? `Updated ${formatTimestamp(Math.floor(hostStatusQuery.dataUpdatedAt / 1000))}` : 'Connecting…'}</span>
                          <Tag color={host ? currentHealth.color : 'default'}>{currentHealth.label}</Tag>
                        </Space>
                      )}
                    >
                      <div className="optimizer-live-intro">
                        <span className="optimizer-live-pulse" aria-hidden="true" />
                        <span>Automatic host telemetry refreshes every 3 seconds. Charts combine retained server samples with live readings from this session.</span>
                      </div>
                      {hostStatusQuery.error ? (
                        <Alert
                          className="optimizer-telemetry-error"
                          type="warning"
                          showIcon
                          message="Live host telemetry is temporarily unavailable"
                          description={(hostStatusQuery.error as Error).message}
                        />
                      ) : !host ? (
                        <div className="optimizer-telemetry-loading"><Spin size="small" /> Connecting to the host metrics stream…</div>
                      ) : (
                        <>
                          <div className="optimizer-live-resource-grid">
                            <div className="optimizer-live-resource is-cpu">
                              <span className="optimizer-live-resource-icon"><DashboardOutlined /></span>
                              <span className="optimizer-live-resource-copy"><small>CPU pressure</small><strong>{safeNumber(host.cpu).toFixed(1)}%</strong><em>{host.cpuCores || host.logicalPro || '?'} physical · {host.logicalPro || '?'} logical</em></span>
                              <Progress type="circle" percent={Math.round(safeNumber(host.cpu))} size={58} showInfo={false} strokeColor="#1677ff" />
                            </div>
                            <div className="optimizer-live-resource is-memory">
                              <span className="optimizer-live-resource-icon"><DatabaseOutlined /></span>
                              <span className="optimizer-live-resource-copy"><small>Memory</small><strong>{Math.round(capacityPercent(host.mem))}%</strong><em>{formatCapacity(host.mem)}</em></span>
                              <Progress type="circle" percent={Math.round(capacityPercent(host.mem))} size={58} showInfo={false} strokeColor="#7c4dff" />
                            </div>
                            <div className="optimizer-live-resource is-storage">
                              <span className="optimizer-live-resource-icon"><HddOutlined /></span>
                              <span className="optimizer-live-resource-copy"><small>Root storage</small><strong>{Math.round(capacityPercent(host.disk))}%</strong><em>{formatCapacity(host.disk)}</em></span>
                              <Progress type="circle" percent={Math.round(capacityPercent(host.disk))} size={58} showInfo={false} strokeColor="#13c2c2" />
                            </div>
                            <div className="optimizer-live-resource is-network">
                              <span className="optimizer-live-resource-icon"><GlobalOutlined /></span>
                              <span className="optimizer-live-resource-copy"><small>Network throughput</small><strong>↑ {formatRate(host.netIO.up)}</strong><em>↓ {formatRate(host.netIO.down)}</em></span>
                              <span className="optimizer-network-direction"><span>↑</span><span>↓</span></span>
                            </div>
                          </div>

                          <div className="optimizer-telemetry-charts">
                            <TelemetryChartCard title="CPU utilization" icon={<DashboardOutlined />} data={cpuChart} stroke="#1677ff" name1="CPU" formatter={(value) => `${value.toFixed(1)}%`} valueMax={100} />
                            <TelemetryChartCard title="Memory and swap" icon={<DatabaseOutlined />} data={memoryChart} stroke="#7c4dff" stroke2="#fa8c16" name1="RAM" name2="Swap" formatter={(value) => `${value.toFixed(1)}%`} valueMax={100} />
                            <TelemetryChartCard title="Network throughput" icon={<GlobalOutlined />} data={networkChart} stroke="#1677ff" stroke2="#13c2c2" name1="Upload" name2="Download" formatter={formatRate} />
                            <TelemetryChartCard title="Disk I/O" icon={<HddOutlined />} data={diskChart} stroke="#eb2f96" stroke2="#722ed1" name1="Read" name2="Write" formatter={formatRate} />
                            <TelemetryChartCard title="System load" icon={<LineChartOutlined />} data={loadChart} stroke="#fa8c16" stroke2="#f5222d" stroke3="#a0d911" name1="1 min" name2="5 min" name3="15 min" formatter={(value) => value.toFixed(2)} />
                            <TelemetryChartCard title="Open connections" icon={<ApiOutlined />} data={connectionChart} stroke="#597ef7" stroke2="#73d13d" name1="TCP" name2="UDP" formatter={(value) => Math.round(value).toLocaleString()} />
                          </div>

                          <Descriptions className="optimizer-host-details" size="small" column={isMobile ? 1 : 2} title="Host and service details">
                            <Descriptions.Item label="CPU topology">{host.cpuCores || '—'} physical · {host.logicalPro || '—'} logical{host.cpuSpeedMhz ? ` · ${host.cpuSpeedMhz > 1000 ? `${(host.cpuSpeedMhz / 1000).toFixed(2)} GHz` : `${host.cpuSpeedMhz.toFixed(0)} MHz`}` : ''}</Descriptions.Item>
                            <Descriptions.Item label="Load averages">{host.loads.length ? host.loads.map((value) => safeNumber(value).toFixed(2)).join(' / ') : 'Unavailable'}</Descriptions.Item>
                            <Descriptions.Item label="Host uptime">{TimeFormatter.formatSecond(safeNumber(host.uptime))}</Descriptions.Item>
                            <Descriptions.Item label="Panel uptime">{TimeFormatter.formatSecond(safeNumber(host.appStats.uptime))}</Descriptions.Item>
                            <Descriptions.Item label="Disk throughput">R {formatRate(host.diskIO.read)} · W {formatRate(host.diskIO.write)}</Descriptions.Item>
                            <Descriptions.Item label="Packet rate">↑ {Math.round(safeNumber(host.netIO.pktUp)).toLocaleString()}/s · ↓ {Math.round(safeNumber(host.netIO.pktDown)).toLocaleString()}/s</Descriptions.Item>
                            <Descriptions.Item label="TCP / UDP connections">{Math.round(safeNumber(host.tcpCount)).toLocaleString()} / {Math.round(safeNumber(host.udpCount)).toLocaleString()}</Descriptions.Item>
                            <Descriptions.Item label="Process footprint">{Math.round(safeNumber(host.appStats.threads)).toLocaleString()} goroutines · {SizeFormatter.sizeFormat(host.appStats.mem)}</Descriptions.Item>
                            <Descriptions.Item label="Total network traffic">↑ {SizeFormatter.sizeFormat(host.netTraffic.sent)} · ↓ {SizeFormatter.sizeFormat(host.netTraffic.recv)}</Descriptions.Item>
                            <Descriptions.Item label="Xray runtime"><Tag color={serviceTagColor(host.xray.state)}>{host.xray.state || 'unknown'}</Tag>{host.xray.version ? ` ${host.xray.version}` : ''}</Descriptions.Item>
                            <Descriptions.Item label="Managed services" span={isMobile ? 1 : 2}>
                              <Space size={[5, 5]} wrap>
                                <Tag color={serviceTagColor(host.xray.state)}>Xray: {host.xray.state || 'unknown'}</Tag>
                                {host.nativeSidecar?.supported && <Tag color={serviceTagColor(host.nativeSidecar.state)}>Native: {host.nativeSidecar.state}</Tag>}
                                {host.openvpn && <Tag color={serviceTagColor(host.openvpn.state)}>OpenVPN: {host.openvpn.state}</Tag>}
                                {host.l2tp && <Tag color={serviceTagColor(host.l2tp.state)}>L2TP: {host.l2tp.state}</Tag>}
                                {host.pppvpn && <Tag color={serviceTagColor(host.pppvpn.state)}>SSTP/PPTP: {host.pppvpn.state}</Tag>}
                                {host.amneziawg?.configured && <Tag color={host.amneziawg.running ? 'green' : 'default'}>AmneziaWG: {host.amneziawg.running ? 'running' : 'stopped'}</Tag>}
                              </Space>
                            </Descriptions.Item>
                            <Descriptions.Item label="Public IPv4">{host.publicIP.ipv4 || 'Unavailable'}</Descriptions.Item>
                            <Descriptions.Item label="Public IPv6">{host.publicIP.ipv6 || 'Unavailable'}</Descriptions.Item>
                          </Descriptions>
                        </>
                      )}
                    </Card>
                  </section>

                  <section className="optimizer-grid phoenix-rise phoenix-rise-4" aria-label="VPS Optimizer controls">
                    <Card
                      className="optimizer-card"
                      title={<Space><DatabaseOutlined />Memory pressure and panel reclaim</Space>}
                      extra={<Tag color={memoryPressureView.color}>{memoryPressureView.label}</Tag>}
                    >
                      <Typography.Paragraph className="optimizer-card-intro">
                        Linux reports <strong>MemAvailable</strong> as the memory it can supply to new work without swapping. This is more useful than a generic used-RAM meter because reclaimable filesystem cache is not treated as an outage. The level is advisory and never stops, restarts, or limits another process.
                      </Typography.Paragraph>
                      <div className="optimizer-meter">
                        <div className="optimizer-meter-copy">
                          <Typography.Text strong>Memory available to new work</Typography.Text>
                          <Typography.Text type="secondary">{status.memory.total ? `${SizeFormatter.sizeFormat(status.memoryPressure?.available ?? Math.max(0, status.memory.total - status.memory.current))} of ${SizeFormatter.sizeFormat(status.memory.total)}` : 'Unavailable'}</Typography.Text>
                        </div>
                        <Progress
                          percent={Math.round(Math.max(0, Math.min(100, 100 - (status.memoryPressure?.availablePercent ?? Math.max(0, 100 - ratioPercent(status.memory))))))}
                          showInfo
                          format={(percent) => `${percent ?? 0}% pressure`}
                          strokeColor={status.memoryPressure?.level === 'critical' ? '#f5222d' : status.memoryPressure?.level === 'elevated' ? '#faad14' : undefined}
                        />
                      </div>
                      <Descriptions size="small" column={1} className="optimizer-descriptions">
                        <Descriptions.Item label="Kernel memory PSI">{status.memoryPressure?.psiAvailable ? `some ${safeNumber(status.memoryPressure.someAvg10).toFixed(2)}% · full ${safeNumber(status.memoryPressure.fullAvg10).toFixed(2)}% over 10s` : 'Unavailable on this kernel or container'}</Descriptions.Item>
                        <Descriptions.Item label="Panel database pool">{status.databasePool?.available ? `${status.databasePool.backend || 'database'} · ${status.databasePool.inUseConnections} in use · ${status.databasePool.idleConnections} idle · ${status.databasePool.openConnections}/${status.databasePool.maxOpenConnections} open` : 'Unavailable'}</Descriptions.Item>
                        <Descriptions.Item label="Protected scope">The reclaim button affects unused memory held by this panel’s Go runtime only. It does not restart, stop, reconfigure, or target Xray, kariz, or any other process.</Descriptions.Item>
                      </Descriptions>
                      {status.memoryPressure?.level === 'critical' || status.memoryPressure?.level === 'elevated' ? (
                        <Alert
                          className="optimizer-warning"
                          type={status.memoryPressure.level === 'critical' ? 'error' : 'warning'}
                          showIcon
                          message={status.memoryPressure.level === 'critical' ? 'Memory headroom is critically low' : 'Memory headroom is elevated'}
                          description="Releasing unused panel heap may help only if the panel has retained reclaimable Go pages. It cannot reclaim live Xray, database, tunnel, or kernel memory. Keep swap available and plan additional RAM if pressure persists."
                        />
                      ) : null}
                      <div className="optimizer-action-row">
                        <Button
                          type="primary"
                          icon={<ClearOutlined />}
                          disabled={panelMemoryReleaseDisabled}
                          loading={actionMutation.isPending && activeAction === 'release_panel_memory'}
                          onClick={() => confirmAction(
                            { action: 'release_panel_memory' },
                            'Release unused panel memory?',
                            'PHOENIX will run Go garbage collection and ask the Go runtime to return only unused pages from the panel process to the operating system. It does not restart the panel and does not directly manage Xray, kariz, or any other process.',
                            false,
                            false,
                            false,
                          )}
                        >Release unused panel memory</Button>
                      </div>
                    </Card>

                    <Card
                      className="optimizer-card"
                      title={<Space><SwapOutlined />Swap visibility and managed capacity</Space>}
                      extra={status.managedSwap.active ? <Tag color="green">Active</Tag> : <Tag>Inactive</Tag>}
                    >
                      <div className="optimizer-meter">
                        <div className="optimizer-meter-copy">
                          <Typography.Text strong>Current swap use</Typography.Text>
                          <Typography.Text type="secondary">{formatCapacity(status.swap)}</Typography.Text>
                        </div>
                        <Progress percent={ratioPercent(status.swap)} showInfo format={(percent) => `${percent ?? 0}%`} strokeColor={status.swap.total ? undefined : '#8c8c8c'} />
                      </div>
                      <Descriptions size="small" column={1} className="optimizer-descriptions">
                        <Descriptions.Item label="PHOENIX-managed file">{status.managedSwap.exists ? SizeFormatter.sizeFormat(status.managedSwap.sizeBytes) : 'Not created'}</Descriptions.Item>
                        <Descriptions.Item label="Boot persistence">{status.managedSwap.persisted ? <Tag color="green">Configured</Tag> : <Tag>Not configured</Tag>}</Descriptions.Item>
                        <Descriptions.Item label="Scope">PHOENIX only changes its own managed swap file; existing swap devices are left untouched.</Descriptions.Item>
                      </Descriptions>
                      {status.managedSwap.legacyRecoveryCopy && (
                        <Alert
                          className="optimizer-warning"
                          type="warning"
                          showIcon
                          message="A legacy PHOENIX recovery copy is still using disk space"
                          description={`${SizeFormatter.sizeFormat(status.managedSwap.legacyRecoverySizeBytes)} remains only because an older release renamed a removed managed swap into recovery. Use Remove managed swap to permanently delete this PHOENIX-owned legacy copy.`}
                        />
                      )}
                      <div className="optimizer-action-row">
                        <Select
                          aria-label="Managed swap size"
                          value={swapSizeGiB}
                          onChange={setSwapSizeGiB}
                          options={[1, 2, 4, 8].map((value) => ({ value, label: `${value} GiB` }))}
                          disabled={!status.capabilities.managedSwap || actionMutation.isPending || status.managedSwap.exists}
                        />
                        <Tooltip title={status.managedSwap.exists ? 'Remove the existing PHOENIX-managed swap file before choosing a new size.' : undefined}>
                          <Button
                            type="primary"
                            icon={<SwapOutlined />}
                            disabled={actionDisabled || status.managedSwap.exists || !status.capabilities.managedSwap}
                            loading={actionMutation.isPending && activeAction === 'create_managed_swap'}
                            onClick={() => confirmAction(
                              { action: 'create_managed_swap', swapSizeGiB },
                              `Create ${swapSizeGiB} GiB managed swap?`,
                              'PHOENIX will create a new panel-managed swap file, activate it now, and add only its own fstab entry. Existing swap files and fstab entries will not be changed.',
                            )}
                          >Create managed swap</Button>
                        </Tooltip>
                        <Button
                          danger
                          icon={<DeleteOutlined />}
                          disabled={actionDisabled || (!status.managedSwap.exists && !status.managedSwap.legacyRecoveryCopy) || !status.capabilities.managedSwap}
                          loading={actionMutation.isPending && activeAction === 'remove_managed_swap'}
                          onClick={() => confirmAction(
                            { action: 'remove_managed_swap' },
                            'Remove PHOENIX-managed swap?',
                            status.managedSwap.legacyRecoveryCopy
                              ? `This deactivates and deletes only the PHOENIX-managed swap file and its marked fstab entry. It also permanently deletes the ${SizeFormatter.sizeFormat(status.managedSwap.legacyRecoverySizeBytes)} legacy PHOENIX recovery copy left by an older removal, reclaiming that disk space. It does not touch any administrator-managed swap.`
                              : 'This deactivates and permanently deletes only the PHOENIX-managed swap file and its marked fstab entry, reclaiming its disk space. It does not touch any existing administrator-managed swap.',
                            true,
                            true,
                          )}
                        >{status.managedSwap.exists ? 'Remove managed swap' : 'Remove legacy swap copy'}</Button>
                      </div>
                    </Card>

                    <Card
                      className="optimizer-card"
                      title={<Space><ThunderboltOutlined />Memory reclaim preference</Space>}
                      extra={status.swappiness.persisted
                        ? status.swappiness.liveMatchesPersisted
                          ? <Tag color="green">Verified</Tag>
                          : <Tag color="gold">Live value unverified</Tag>
                        : <Tag color="gold">Not managed</Tag>}
                    >
                      <Typography.Paragraph className="optimizer-card-intro">
                        vm.swappiness is currently <strong>{status.swappiness.available ? status.swappiness.current : 'unavailable'}</strong>. {status.swappiness.persisted
                          ? <>PHOENIX saved <strong>{status.swappiness.persistedValue}</strong> for reboot persistence{status.swappiness.liveMatchesPersisted ? ' and verified that the live kernel matches it.' : ', but the effective kernel value does not currently match it.'} </>
                          : 'PHOENIX is not managing a saved value for reboot persistence. '}
                        Select a safe value from 1 through 100. A value of 50 is an advisory midpoint, not a 50% RAM threshold or a 50/50 memory-balance mode.
                      </Typography.Paragraph>
                      {status.swappiness.persisted && !status.swappiness.liveMatchesPersisted && (
                        <Alert
                          className="optimizer-warning"
                          type="warning"
                          showIcon
                          message="The saved preference is not effective right now"
                          description={`PHOENIX saved vm.swappiness = ${status.swappiness.persistedValue}, but the kernel currently reports ${status.swappiness.available ? status.swappiness.current : 'an unavailable value'}. Apply the preference again only after resolving any host policy that blocks sysctl changes.`}
                        />
                      )}
                      <div className="optimizer-swatch-row" aria-label="Swappiness presets">
                        {SWAPPINESS_PRESETS.map((preset) => (
                          <Button key={preset} size="small" type={swappiness === preset ? 'primary' : 'default'} onClick={() => setSwappiness(preset)} disabled={!status.capabilities.swappiness || actionMutation.isPending}>{preset}</Button>
                        ))}
                      </div>
                      <div className="optimizer-action-row optimizer-swappiness-controls">
                        <InputNumber
                          aria-label="Custom swappiness"
                          min={status.swappiness.minAllowed || 1}
                          max={status.swappiness.maxAllowed || 100}
                          precision={0}
                          value={swappiness}
                          onChange={(value) => setSwappiness(typeof value === 'number' ? value : 50)}
                          disabled={!status.capabilities.swappiness || actionMutation.isPending}
                        />
                        <Select
                          aria-label="Swappiness value"
                          value={swappiness}
                          options={swappinessOptions}
                          onChange={setSwappiness}
                          disabled={!status.capabilities.swappiness || actionMutation.isPending}
                        />
                        <Button
                          type="primary"
                          icon={<CheckCircleOutlined />}
                          disabled={actionDisabled || !status.capabilities.swappiness || swappiness < 1 || swappiness > 100}
                          loading={actionMutation.isPending && activeAction === 'set_swappiness'}
                          onClick={() => confirmAction(
                            { action: 'set_swappiness', swappiness },
                            `Set vm.swappiness to ${swappiness}?`,
                            'PHOENIX writes only its own sysctl file, applies the setting immediately, then reads the effective kernel value back before reporting success. It changes reclaim preference only.',
                          )}
                        >Apply preference</Button>
                      </div>
                    </Card>

                    <Card className="optimizer-card optimizer-maintenance-card" title={<Space><ToolOutlined />Safe maintenance</Space>}>
                      <Typography.Paragraph className="optimizer-card-intro">
                        These operations call the detected system package manager or fstrim with fixed arguments. They never execute browser-provided shell text or install browser-selected packages.
                      </Typography.Paragraph>
                      <div className="optimizer-maintenance-list">
                        <div className="optimizer-maintenance-action">
                          <span className="optimizer-action-icon"><CloudDownloadOutlined /></span>
                          <span className="optimizer-action-copy"><strong>Update system packages</strong><small>Refresh configured package metadata where required, then update installed OS packages.</small></span>
                          <Button disabled={actionDisabled || !status.capabilities.packageUpdates} loading={actionMutation.isPending && activeAction === 'update_system'} onClick={() => confirmAction({ action: 'update_system' }, 'Update installed system packages?', 'This runs the fixed update command for the detected package manager. Review your provider maintenance window before continuing.')}>Update packages</Button>
                        </div>
                        <div className="optimizer-maintenance-action">
                          <span className="optimizer-action-icon"><ToolOutlined /></span>
                          <span className="optimizer-action-copy"><strong>Install operational tools</strong><small>Install the fixed bundle: curl, CA certificates, jq, htop, tmux, and lsof.</small></span>
                          <Button disabled={actionDisabled || !status.capabilities.operationalTools} loading={actionMutation.isPending && activeAction === 'install_operational_tools'} onClick={() => confirmAction({ action: 'install_operational_tools' }, 'Install the fixed operational tools bundle?', 'Only the documented fixed tool bundle will be requested from the host’s configured system repositories.')}>Install tools</Button>
                        </div>
                        <div className="optimizer-maintenance-action">
                          <span className="optimizer-action-icon"><ClearOutlined /></span>
                          <span className="optimizer-action-copy"><strong>Clean package cache</strong><small>Remove cached package metadata and archives using the package manager’s fixed cache-clean operation.</small></span>
                          <Button disabled={actionDisabled || !status.capabilities.packageCacheCleanup} loading={actionMutation.isPending && activeAction === 'clean_package_cache'} onClick={() => confirmAction({ action: 'clean_package_cache' }, 'Clean package cache?', 'This removes only package-manager cache data. It does not remove installed packages or configuration.')}>Clean cache</Button>
                        </div>
                        <div className="optimizer-maintenance-action">
                          <span className="optimizer-action-icon"><HddOutlined /></span>
                          <span className="optimizer-action-copy"><strong>Trim SSD filesystems</strong><small>Run fstrim across mounted filesystems that advertise discard support. Unsupported mounts are reported by the host.</small></span>
                          <Button disabled={actionDisabled || !status.capabilities.filesystemTrim} loading={actionMutation.isPending && activeAction === 'trim_filesystems'} onClick={() => confirmAction({ action: 'trim_filesystems' }, 'Trim mounted filesystems?', 'This runs fstrim with fixed all-filesystem and verbose flags. It does not format or delete filesystems.')}>Run trim</Button>
                        </div>
                      </div>
                    </Card>
                  </section>

                  {lastResult && (
                    <Card className="optimizer-result phoenix-rise phoenix-rise-4" title={<Space><CodeOutlined />Last fixed action output</Space>} extra={<Tag>{lastResult.action}</Tag>}>
                      <Typography.Text strong>{lastResult.message}</Typography.Text>
                      {lastResult.output ? <pre>{lastResult.output}</pre> : <Typography.Paragraph type="secondary" style={{ marginBottom: 0 }}>The host did not return command output.</Typography.Paragraph>}
                    </Card>
                  )}
                </>
              )}
            </Spin>
          </Layout.Content>
        </Layout>
      </Layout>
    </ConfigProvider>
  );
}
