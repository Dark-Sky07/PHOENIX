import { lazy, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useNavigate } from 'react-router-dom';
import {
  Alert,
  Button,
  Card,
  Checkbox,
  ConfigProvider,
  Layout,
  message,
  Modal,
  Result,
  Spin,
  InputNumber,
  Tooltip,
} from 'antd';
import {
  BarsOutlined,
  ControlOutlined,
  CloudServerOutlined,
  CloudDownloadOutlined,
  AreaChartOutlined,
  ArrowDownOutlined,
  ArrowUpOutlined,
  GlobalOutlined,
  EyeOutlined,
  EyeInvisibleOutlined,
  ThunderboltOutlined,
  DesktopOutlined,
  DatabaseOutlined,
  ForkOutlined,
  CopyOutlined,
  GithubOutlined,
  HddOutlined,
  ReloadOutlined,
  RocketOutlined,
  SearchOutlined,
  SettingOutlined,
  SwapOutlined,
} from '@ant-design/icons';

import { HttpUtil, SizeFormatter, TimeFormatter, ClipboardManager, FileManager, CPUFormatter } from '@/utils';
import { useTheme } from '@/hooks/useTheme';
import { useStatusQuery } from '@/api/queries/useStatusQuery';
import { useMediaQuery } from '@/hooks/useMediaQuery';
import AppSidebar from '@/layouts/AppSidebar';
import ISPHealthCard from '@/components/ISPHealthCard';
import { openCommandPalette } from '@/components/CommandPalette';
import { LazyMount } from '@/components/utility';
import { Sparkline } from '@/components/viz';
import { setMessageInstance } from '@/utils/messageBus';
import { usePanelUpdateInfo } from '@/api/queries/usePanelUpdateInfo';
import { useDefaultSettings } from '@/api/queries/useDefaultSettings';
import AccountingSafetyPanel from './AccountingSafetyPanel';
import ResourceTile from './ResourceTile';
import ServicePanel from './ServicePanel';
import NativeProtocolsPanel from './NativeProtocolsPanel';
import NetworkPanel from './NetworkPanel';
const JsonEditor = lazy(() => import('@/components/form/JsonEditor'));
const PanelUpdateModal = lazy(() => import('./PanelUpdateModal'));
const LogModal = lazy(() => import('./LogModal'));
const BackupModal = lazy(() => import('./BackupModal'));
const SystemHistoryModal = lazy(() => import('./SystemHistoryModal'));
const XrayMetricsModal = lazy(() => import('./XrayMetricsModal'));
const XrayLogModal = lazy(() => import('./XrayLogModal'));
const AmneziaWGLogModal = lazy(() => import('./AmneziaWGLogModal'));
const VersionModal = lazy(() => import('./VersionModal'));
import './IndexPage.css';

const NET_HISTORY_POINTS = 60;

type StateKind = 'running' | 'stop' | 'error' | 'unknown';
function stateKind(state: string): StateKind {
  return state === 'running' || state === 'stop' || state === 'error' ? state : 'unknown';
}

/** Small key/value tile used in the overview's bottom row. */
function InfoTile({
  icon,
  label,
  value,
  hint,
  onClick,
  className = '',
}: {
  icon: React.ReactNode;
  label: React.ReactNode;
  value: React.ReactNode;
  hint?: React.ReactNode;
  onClick?: () => void;
  className?: string;
}) {
  const content = (
    <>
      <span className="info-tile-icon">{icon}</span>
      <span className="info-tile-copy">
        <span className="info-tile-label">{label}</span>
        <span className="info-tile-value">{value}</span>
        {hint && <span className="info-tile-hint">{hint}</span>}
      </span>
    </>
  );
  const cls = `info-tile ${onClick ? 'is-clickable' : ''} ${className}`.trim();
  if (onClick) {
    return (
      <button type="button" className={cls} onClick={onClick}>
        {content}
      </button>
    );
  }
  return <div className={cls}>{content}</div>;
}

interface DashboardPreference {
  layout: string[];
  hiddenWidgets: string[];
  refreshSeconds: number;
}

const DASHBOARD_WIDGETS = [
  { id: 'safety', labelKey: 'pages.index.dashboardWidgetSafety' },
  { id: 'resources', labelKey: 'pages.index.dashboardWidgetResources' },
  { id: 'native', labelKey: 'pages.index.dashboardWidgetNative' },
  { id: 'services', labelKey: 'pages.index.dashboardWidgetServices' },
  { id: 'network', labelKey: 'pages.index.dashboardWidgetNetwork' },
  { id: 'info', labelKey: 'pages.index.dashboardWidgetInfo' },
] as const;

const DEFAULT_DASHBOARD_PREFERENCE: DashboardPreference = {
  layout: DASHBOARD_WIDGETS.map((widget) => widget.id),
  hiddenWidgets: [],
  refreshSeconds: 2,
};

export default function IndexPage() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const { isDark, isUltra, antdThemeConfig } = useTheme();
  const [dashboardPreference, setDashboardPreference] = useState<DashboardPreference>(DEFAULT_DASHBOARD_PREFERENCE);
  const [dashboardCustomizeOpen, setDashboardCustomizeOpen] = useState(false);
  const [dashboardSaving, setDashboardSaving] = useState(false);
  const { status, fetched, fetchError, refresh } = useStatusQuery(dashboardPreference.refreshSeconds);
  const { isMobile } = useMediaQuery();
  const [messageApi, messageContextHolder] = message.useMessage();
  useEffect(() => { setMessageInstance(messageApi); }, [messageApi]);

  useEffect(() => {
    let cancelled = false;
    HttpUtil.get('/panel/api/dashboard/preference', undefined, { silent: true }).then((msg) => {
      if (cancelled || !msg?.success || !msg.obj) return;
      const next = msg.obj as Partial<DashboardPreference>;
      setDashboardPreference({
        layout: Array.isArray(next.layout) ? next.layout : DEFAULT_DASHBOARD_PREFERENCE.layout,
        hiddenWidgets: Array.isArray(next.hiddenWidgets) ? next.hiddenWidgets : [],
        refreshSeconds: typeof next.refreshSeconds === 'number' ? next.refreshSeconds : 2,
      });
    });
    return () => { cancelled = true; };
  }, []);

  const { data: defaultSettings } = useDefaultSettings();
  const accessLogEnable = !!defaultSettings?.accessLogEnable;
  const {
    info: panelUpdateInfo,
    checkFailed: panelUpdateCheckFailed,
    refreshing: panelUpdateRefreshing,
    refresh: refreshPanelUpdateInfo,
  } = usePanelUpdateInfo();

  const basePath = window.X_UI_BASE_PATH || '';

  const [showIp, setShowIp] = useState(false);
  const [logsOpen, setLogsOpen] = useState(false);
  const [backupOpen, setBackupOpen] = useState(false);
  const [panelUpdateOpen, setPanelUpdateOpen] = useState(false);
  const [sysHistoryOpen, setSysHistoryOpen] = useState(false);
  const [xrayMetricsOpen, setXrayMetricsOpen] = useState(false);
  const [xrayLogsOpen, setXrayLogsOpen] = useState(false);
  const [amneziaWGLogsOpen, setAmneziaWGLogsOpen] = useState(false);
  const [versionOpen, setVersionOpen] = useState(false);
  const [configTextOpen, setConfigTextOpen] = useState(false);
  const [configText, setConfigText] = useState('');
  const [loading, setLoading] = useState(false);
  const [loadingTip, setLoadingTip] = useState(t('loading'));

  const displayVersion = useMemo(
    () => panelUpdateInfo.currentVersion || window.X_UI_CUR_VER || '?',
    [panelUpdateInfo.currentVersion],
  );

  const setBusy = useCallback(
    ({ busy, tip }: { busy: boolean; tip?: string }) => {
      setLoading(busy);
      if (tip) setLoadingTip(tip);
    },
    [],
  );

  const widgetHidden = useCallback((widget: string) => dashboardPreference.hiddenWidgets.includes(widget), [dashboardPreference.hiddenWidgets]);
  const widgetOrder = useCallback((widget: string) => {
    const configured = dashboardPreference.layout.indexOf(widget);
    return configured >= 0 ? configured : DEFAULT_DASHBOARD_PREFERENCE.layout.indexOf(widget);
  }, [dashboardPreference.layout]);
  const moveDashboardWidget = useCallback((widget: string, delta: -1 | 1) => {
    setDashboardPreference((previous) => {
      const layout = [...previous.layout];
      const index = layout.indexOf(widget);
      const nextIndex = index + delta;
      if (index < 0 || nextIndex < 0 || nextIndex >= layout.length) return previous;
      [layout[index], layout[nextIndex]] = [layout[nextIndex], layout[index]];
      return { ...previous, layout };
    });
  }, []);

  const saveDashboardPreference = useCallback(async () => {
    setDashboardSaving(true);
    try {
      const msg = await HttpUtil.post('/panel/api/dashboard/preference', dashboardPreference) as { success?: boolean; obj?: DashboardPreference };
      if (msg?.success && msg.obj) {
        setDashboardPreference(msg.obj);
        setDashboardCustomizeOpen(false);
      }
    } finally {
      setDashboardSaving(false);
    }
  }, [dashboardPreference]);

  const stopXray = useCallback(async () => {
    await HttpUtil.post('/panel/api/server/stopXrayService');
    await refresh();
  }, [refresh]);

  const restartXray = useCallback(async () => {
    await HttpUtil.post('/panel/api/server/restartXrayService');
    await refresh();
  }, [refresh]);

  const stopOpenVPN = useCallback(async () => {
    await HttpUtil.post('/panel/api/server/stopOpenVPNService');
    await refresh();
  }, [refresh]);

  const startOpenVPN = useCallback(async () => {
    await HttpUtil.post('/panel/api/server/startOpenVPNService');
    await refresh();
  }, [refresh]);

  const restartOpenVPN = useCallback(async () => {
    await HttpUtil.post('/panel/api/server/restartOpenVPNService');
    await refresh();
  }, [refresh]);

  const updateOpenVPN = useCallback(async () => {
    await HttpUtil.post('/panel/api/server/updateOpenVPNService');
    await refresh();
  }, [refresh]);

  const stopL2TP = useCallback(async () => {
    await HttpUtil.post('/panel/api/server/stopL2TPService');
    await refresh();
  }, [refresh]);

  const startL2TP = useCallback(async () => {
    await HttpUtil.post('/panel/api/server/startL2TPService');
    await refresh();
  }, [refresh]);

  const restartL2TP = useCallback(async () => {
    await HttpUtil.post('/panel/api/server/restartL2TPService');
    await refresh();
  }, [refresh]);

  const updateL2TP = useCallback(async () => {
    await HttpUtil.post('/panel/api/server/updateL2TPService');
    await refresh();
  }, [refresh]);

  const stopPPPVPN = useCallback(async () => {
    await HttpUtil.post('/panel/api/server/stopPPPVPNService');
    await refresh();
  }, [refresh]);

  const startPPPVPN = useCallback(async () => {
    await HttpUtil.post('/panel/api/server/startPPPVPNService');
    await refresh();
  }, [refresh]);

  const restartPPPVPN = useCallback(async () => {
    await HttpUtil.post('/panel/api/server/restartPPPVPNService');
    await refresh();
  }, [refresh]);

  const updatePPPVPN = useCallback(async () => {
    await HttpUtil.post('/panel/api/server/updatePPPVPNService');
    await refresh();
  }, [refresh]);

  function openPanelVersion() {
    setPanelUpdateOpen(true);
  }

  function openGithub() {
    window.open('https://github.com/Dark-Sky07', '_blank', 'noopener,noreferrer');
  }

  async function openConfig() {
    setLoading(true);
    try {
      const msg = await HttpUtil.get('/panel/api/server/getConfigJson');
      if (!msg?.success) return;
      setConfigText(JSON.stringify(msg.obj, null, 2));
      setConfigTextOpen(true);
    } finally {
      setLoading(false);
    }
  }

  async function copyConfig() {
    const ok = await ClipboardManager.copyText(configText || '');
    if (ok) messageApi.success('Copied');
  }

  function downloadConfig() {
    FileManager.downloadTextFile(configText, 'config.json');
  }

  const pageClass = `index-page ${isDark ? 'is-dark' : ''} ${isUltra ? 'is-ultra' : ''}`.trim();

  // Rolling throughput history for the network sparkline (one sample per poll).
  const [netHistory, setNetHistory] = useState<{ up: number[]; down: number[] }>({ up: [], down: [] });
  const lastSampleRef = useRef<{ up: number; down: number } | null>(null);
  useEffect(() => {
    if (!fetched || fetchError) return;
    const sample = { up: status.netIO.up, down: status.netIO.down };
    const prev = lastSampleRef.current;
    if (prev && prev.up === sample.up && prev.down === sample.down) return;
    lastSampleRef.current = sample;
    setNetHistory((h) => ({
      up: [...h.up, sample.up].slice(-NET_HISTORY_POINTS),
      down: [...h.down, sample.down].slice(-NET_HISTORY_POINTS),
    }));
  }, [status.netIO.up, status.netIO.down, fetched, fetchError]);

  const openvpnHandlers = useMemo(() => ({
    onStart: startOpenVPN, onStop: stopOpenVPN, onRestart: restartOpenVPN, onUpdate: updateOpenVPN,
  }), [startOpenVPN, stopOpenVPN, restartOpenVPN, updateOpenVPN]);
  const l2tpHandlers = useMemo(() => ({
    onStart: startL2TP, onStop: stopL2TP, onRestart: restartL2TP, onUpdate: updateL2TP,
  }), [startL2TP, stopL2TP, restartL2TP, updateL2TP]);
  const pppvpnHandlers = useMemo(() => ({
    onStart: startPPPVPN, onStop: stopPPPVPN, onRestart: restartPPPVPN, onUpdate: updatePPPVPN,
  }), [startPPPVPN, stopPPPVPN, restartPPPVPN, updatePPPVPN]);

  const xrayVersionLabel = status.xray.version && status.xray.version !== 'Unknown' ? `v${status.xray.version}` : '';
  // A normal traffic poll creates a short-lived durable marker before it
  // advances Xray's baseline. Do not label that bounded collection window as
  // an administrator incident. Older panel responses omit activePollCount, so
  // they remain conservatively reviewable until the backend is upgraded too.
  const activePollCount = status.counterIncidents?.activePollCount ?? 0;
  // A recognized updater hand-off is still fail-closed until the first
  // journaled replacement-core poll, but it is not evidence that traffic was
  // lost. Keep its short recovery window visibly distinct from an incident so
  // a completed update with zero barriers does not show an admin-review error.
  const maintenanceRecoveryPending = status.counterIncidents?.maintenanceRecoveryPending === true;
  const accountingNeedsReview = !status.counterIncidents?.available
    || status.counterIncidents.databaseCount > activePollCount
    || status.counterIncidents.fallbackPresent
    || (status.counterIncidents.pendingInProcess && !maintenanceRecoveryPending);
  const accountingPollInProgress = status.counterIncidents?.available
    && activePollCount > 0
    && !accountingNeedsReview;
  // The database marker count alone cannot describe restored local journals:
  // after a committed TUIC poll finishes, only its durable journal may remain.
  // Name that evidence beside the database total so operators have an
  // actionable explanation instead of a misleading "zero incidents" alert.
  const accountingJournalSummary = [
    status.counterIncidents?.xrayJournalCount ? t('pages.index.accountingSafetyXrayJournals', 'Xray journals: {count}', { count: status.counterIncidents.xrayJournalCount }) : '',
    status.counterIncidents?.tuicJournalCount ? t('pages.index.accountingSafetyTuicJournals', 'TUIC journals: {count}', { count: status.counterIncidents.tuicJournalCount }) : '',
    status.counterIncidents?.nativeJournalCount ? t('pages.index.accountingSafetyNativeJournals', 'Native journals: {count}', { count: status.counterIncidents.nativeJournalCount }) : '',
  ].filter(Boolean).join('; ');
  const services: { key: string; name: string; state: string }[] = [
    { key: 'xray', name: 'Xray', state: status.xray.state },
    { key: 'openvpn', name: 'OpenVPN', state: status.openvpn.state },
    { key: 'l2tp', name: 'L2TP', state: status.l2tp.state },
    { key: 'pppvpn', name: 'SSTP / PPTP', state: status.pppvpn.state },
  ];

  const cpuDetails = (
    <>
      <div><b>{t('pages.index.logicalProcessors')}:</b> {status.logicalPro}</div>
      <div><b>{t('pages.index.frequency')}:</b> <span className="phoenix-ltr" dir="ltr">{CPUFormatter.cpuSpeedFormat(status.cpuSpeedMhz)}</span></div>
      <div><b>Load:</b> <span className="phoenix-ltr" dir="ltr">{status.loads.join(' / ')}</span></div>
    </>
  );

  return (
    <ConfigProvider theme={antdThemeConfig}>
      {messageContextHolder}
      <Layout className={pageClass}>
        <AppSidebar />

        <Layout className="content-shell">
          <Layout.Content className="content-area">
            <Spin
              spinning={loading || !fetched}
              delay={200}
              description={loading ? loadingTip : t('loading')}
              size="large"
            >
              {!fetched ? (
                <div className="loading-spacer" />
              ) : fetchError ? (
                <Result
                  status="error"
                  title={t('somethingWentWrong')}
                  subTitle={fetchError}
                  extra={<Button type="primary" onClick={refresh}>{t('refresh')}</Button>}
                />
              ) : (
                <div className="dash">
                  <div className="dash-topbar phoenix-rise" role="region" aria-label="PHOENIX">
                    <div className="dash-topbar-brand">
                      <span className="dash-topbar-title">PHOENIX</span>
                      <span className={`phoenix-pill is-${stateKind(status.xray.state)} dash-topbar-status`}>
                        <span className="phoenix-dot" />
                        {status.xray.state === 'running' ? t('pages.index.heroPulse', 'Operational') : status.xray.state}
                      </span>
                    </div>
                    <button
                      type="button"
                      className="dash-topbar-search"
                      onClick={openCommandPalette}
                      aria-label={t('commandPalette.triggerPlaceholder', 'Search or Ctrl+K...')}
                    >
                      <SearchOutlined className="dash-topbar-search-icon" />
                      <span className="dash-topbar-search-label">{t('commandPalette.triggerPlaceholder', 'Search or Ctrl+K...')}</span>
                      <kbd className="dash-topbar-kbd phoenix-ltr" dir="ltr">⌘K</kbd>
                    </button>
                    <div className="dash-topbar-meta">
                      {xrayVersionLabel && (
                        <span className="dash-topbar-chip phoenix-ltr" dir="ltr">Xray {xrayVersionLabel}</span>
                      )}
                      {displayVersion && (
                        <span className="dash-topbar-chip is-muted phoenix-ltr" dir="ltr">v{displayVersion}</span>
                      )}
                    </div>
                  </div>
                  <header className="dash-hero dash-hero-bento phoenix-rise">
                    <div className="dash-hero-main">
                      <div className="dash-hero-copy">
                        <span className="phoenix-eyebrow">
                          <span className="phoenix-kicker">PHOENIX</span>
                          {displayVersion && <span className="dash-hero-version phoenix-ltr" dir="ltr">v{displayVersion}</span>}
                          <span className="dash-hero-pulse-label">{t('pages.index.heroPulse', 'Ember Telemetry')}</span>
                        </span>
                        <h1 className="phoenix-page-title">{t('pages.index.title')}</h1>
                        <p className="phoenix-page-subtitle">{t('pages.index.heroSubtitle', 'Live health of this server and every tunnel it runs.')}</p>
                        <div className="dash-hero-pills">
                          {services.map((svc) => (
                            <span key={svc.key} className={`phoenix-pill is-${stateKind(svc.state)}`}>
                              <span className="phoenix-dot" />
                              {svc.name}
                              {svc.key === 'xray' && xrayVersionLabel && <em className="phoenix-ltr" dir="ltr">{xrayVersionLabel}</em>}
                            </span>
                          ))}
                        </div>
                      </div>
                      <div className="dash-hero-actions">
                        {panelUpdateInfo.updateAvailable && (
                          <Button type="primary" icon={<RocketOutlined />} onClick={openPanelVersion} className="dash-update-btn">
                            {t('update')} {panelUpdateInfo.latestVersion}
                          </Button>
                        )}
                        <Tooltip title={t('pages.index.restartXray')}>
                          <Button icon={<ReloadOutlined />} onClick={restartXray}>{isMobile ? null : t('pages.index.restartXray')}</Button>
                        </Tooltip>
                        <Tooltip title={t('pages.index.logs')}>
                          <Button icon={<BarsOutlined />} onClick={() => setLogsOpen(true)}>{isMobile ? null : t('pages.index.logs')}</Button>
                        </Tooltip>
                        <Tooltip title={t('pages.index.config')}>
                          <Button icon={<ControlOutlined />} onClick={openConfig}>{isMobile ? null : t('pages.index.config')}</Button>
                        </Tooltip>
                        <Tooltip title={t('pages.index.backupTitle')}>
                          <Button icon={<CloudServerOutlined />} onClick={() => setBackupOpen(true)}>{isMobile ? null : t('pages.index.backupTitle')}</Button>
                        </Tooltip>
                        <Tooltip title={t('pages.index.dashboardCustomize')}>
                          <Button icon={<SettingOutlined />} onClick={() => setDashboardCustomizeOpen(true)}>{isMobile ? null : t('pages.index.dashboardCustomize')}</Button>
                        </Tooltip>
                      </div>
                    </div>

                    <div className="dash-hero-telemetry">
                      <div className="dash-hero-wave" aria-hidden="true">
                        <div className="dash-hero-wave-head">
                          <span className="dash-hero-wave-label">{t('pages.index.heroThroughput', 'BANDWIDTH THROUGHPUT')}</span>
                          <span className="dash-hero-wave-rate phoenix-tabular-mono" dir="ltr">
                            ↑ {SizeFormatter.sizeFormat(status.netIO.up)}/s · ↓ {SizeFormatter.sizeFormat(status.netIO.down)}/s
                          </span>
                        </div>
                        <Sparkline
                          data={netHistory.up}
                          data2={netHistory.down}
                          stroke="#fb923c"
                          stroke2="#ff6a1a"
                          height={156}
                          strokeWidth={2.5}
                          showGrid={false}
                          showMarker
                          markerRadius={4}
                          fillOpacity={0.28}
                          valueMin={0}
                          valueMax={null}
                          maxPoints={60}
                          yFormatter={(v) => `${SizeFormatter.sizeFormat(v)}/s`}
                          showTooltip
                          tooltipFormatter={(v) => `${SizeFormatter.sizeFormat(v)}/s`}
                        />
                      </div>
                      <div className="dash-hero-rows">
                        <div className="dash-hero-row">
                          <span className="dash-hero-row-label"><ThunderboltOutlined /> {t('pages.index.cpu')}</span>
                          <div className="dash-hero-row-right">
                            <span className="dash-hero-row-value phoenix-tabular-mono" dir="ltr">{Math.round(status.cpu.percent)}%</span>
                            <span className="dash-cpu-segments" dir="ltr" aria-hidden="true">
                              {Array.from({ length: 20 }, (_, i) => (
                                <i
                                  key={i}
                                  className={i < Math.round((status.cpu.percent / 100) * 20) ? 'is-active' : ''}
                                />
                              ))}
                            </span>
                          </div>
                        </div>
                        <div className="dash-hero-row">
                          <span className="dash-hero-row-label"><DatabaseOutlined /> {t('pages.index.memory')}</span>
                          <span className="dash-hero-row-value phoenix-tabular-mono" dir="ltr">
                            {SizeFormatter.sizeFormat(status.mem.current)} / {SizeFormatter.sizeFormat(status.mem.total)} ({Math.round(status.mem.percent)}%)
                          </span>
                        </div>
                        <div className="dash-hero-row">
                          <span className="dash-hero-row-label"><ArrowUpOutlined /> {t('pages.index.upload')}</span>
                          <span className="dash-hero-row-value phoenix-tabular-mono" dir="ltr">{SizeFormatter.sizeFormat(status.netIO.up)}/s</span>
                        </div>
                        <div className="dash-hero-row">
                          <span className="dash-hero-row-label"><ArrowDownOutlined /> {t('pages.index.download')}</span>
                          <span className="dash-hero-row-value phoenix-tabular-mono" dir="ltr">{SizeFormatter.sizeFormat(status.netIO.down)}/s</span>
                        </div>
                        <div className="dash-hero-row">
                          <span className="dash-hero-row-label"><SwapOutlined /> TCP / UDP</span>
                          <span className="dash-hero-row-value phoenix-tabular-mono" dir="ltr">{status.tcpCount} / {status.udpCount}</span>
                        </div>
                        <div className="dash-hero-row">
                          <span className="dash-hero-row-label"><DesktopOutlined /> {t('pages.index.operationHours')}</span>
                          <span className="dash-hero-row-value phoenix-tabular-mono" dir="ltr">{TimeFormatter.formatSecond(status.appStats.uptime)}</span>
                        </div>
                      </div>
                    </div>
                  </header>

                  {!widgetHidden('safety') && (
                    <div className="dash-widget-safety" style={{ order: widgetOrder('safety') }}>
                      <AccountingSafetyPanel
                        status={status.counterIncidents}
                        nodeSafety={status.nodeSnapshotSafety}
                        onOpenReconciliation={() => navigate('/resellers/reconciliation')}
                      />

                  {accountingNeedsReview && (
                    <Alert
                      className="reseller-traffic-warning"
                      type="error"
                      showIcon
                      title={t('pages.index.counterIncidentTitle')}
                      description={status.counterIncidents?.available
                        ? `${t('pages.index.counterIncidentDescription', { count: status.counterIncidents.databaseCount })}${accountingJournalSummary ? ` ${t('pages.index.accountingSafetyJournalEvidence', 'Local journal evidence: {journals}.', { journals: accountingJournalSummary })}` : ''}`
                        : t('pages.index.counterIncidentUnavailable')}
                    />
                  )}
                  {accountingPollInProgress && (
                    <Alert
                      className="reseller-traffic-polling"
                      type="info"
                      showIcon
                      title={t('pages.index.counterPollInProgressTitle')}
                      description={t('pages.index.counterPollInProgressDescription', { count: activePollCount })}
                    />
                  )}

                  {status.openvpn.inboundCount > 0 && (
                    <Alert
                      className="openvpn-credential-warning"
                      type="warning"
                      showIcon
                      title={t('pages.index.openvpnCredentialWarningTitle')}
                      description={t('pages.index.openvpnCredentialWarningDescription')}
                    />
                  )}

                  {status.counterIncidents?.available && (status.counterIncidents.daemonIdentityCount === undefined || status.counterIncidents.daemonIdentityCount > 0) && (
                    <Alert
                      className="daemon-identity-warning"
                      type="warning"
                      showIcon
                      title={t('pages.index.daemonIdentityTitle')}
                      description={status.counterIncidents.daemonIdentityCount === undefined
                        ? t('pages.index.daemonIdentityUnavailable')
                        : t('pages.index.daemonIdentityDescription', { count: status.counterIncidents.daemonIdentityCount })}
                    />
                  )}

                  {(!status.nodeSnapshotSafety?.available || status.nodeSnapshotSafety.nodeCount > 0) && (
                    <Alert
                      className="node-traffic-safety-warning"
                      type="warning"
                      showIcon
                      title={t('pages.index.nodeSnapshotSafetyTitle')}
                      description={status.nodeSnapshotSafety?.available
                        ? t('pages.index.nodeSnapshotSafetyDescription', { count: status.nodeSnapshotSafety.nodeCount })
                        : t('pages.index.nodeSnapshotSafetyUnavailable')}
                    />
                  )}
                    </div>
                  )}

                  {!widgetHidden('resources') && <section className="dash-resources phoenix-rise phoenix-rise-1" style={{ order: widgetOrder('resources') }} aria-label={t('pages.index.resources', 'Resources')}>
                    <ResourceTile
                      label={t('pages.index.cpu')}
                      icon={<ThunderboltOutlined />}
                      percent={status.cpu.percent}
                      value={CPUFormatter.cpuCoreFormat(status.cpuCores)}
                      caption={<>{t('pages.index.frequency')}: <span className="phoenix-ltr" dir="ltr">{CPUFormatter.cpuSpeedFormat(status.cpuSpeedMhz)}</span></> }
                      details={cpuDetails}
                      size={isMobile ? 'compact' : 'default'}
                    />
                    <ResourceTile
                      label={t('pages.index.memory')}
                      icon={<DatabaseOutlined />}
                      percent={status.mem.percent}
                      value={SizeFormatter.sizeFormat(status.mem.current)}
                      caption={<span className="phoenix-ltr" dir="ltr">/ {SizeFormatter.sizeFormat(status.mem.total)}</span>}
                      size={isMobile ? 'compact' : 'default'}
                    />
                    <ResourceTile
                      label={t('pages.index.swap')}
                      icon={<SwapOutlined />}
                      percent={status.swap.percent}
                      value={SizeFormatter.sizeFormat(status.swap.current)}
                      caption={<span className="phoenix-ltr" dir="ltr">/ {SizeFormatter.sizeFormat(status.swap.total)}</span>}
                      size={isMobile ? 'compact' : 'default'}
                    />
                    <ResourceTile
                      label={t('pages.index.storage')}
                      icon={<HddOutlined />}
                      percent={status.disk.percent}
                      value={SizeFormatter.sizeFormat(status.disk.current)}
                      caption={<span className="phoenix-ltr" dir="ltr">/ {SizeFormatter.sizeFormat(status.disk.total)}</span>}
                      size={isMobile ? 'compact' : 'default'}
                    />
                  </section>}

                  {!widgetHidden('native') && <section className="dash-native phoenix-rise phoenix-rise-2" style={{ order: widgetOrder('native') }} aria-label={t('pages.index.nativeProtocolsTitle')}>
                    <NativeProtocolsPanel
                      status={status.nativeSidecar}
                      onOpenInbounds={() => navigate('/inbounds')}
                    />
                  </section>}

                  {(!widgetHidden('services') || !widgetHidden('network')) && <section className="dash-main phoenix-rise phoenix-rise-2" style={{ order: Math.min(widgetOrder('services'), widgetOrder('network')) }}>
                    {!widgetHidden('services') && <ServicePanel
                      status={status}
                      accessLogEnable={accessLogEnable}
                      onStopXray={stopXray}
                      onRestartXray={restartXray}
                      onOpenXrayLogs={() => setXrayLogsOpen(true)}
                      onOpenAmneziaWGLogs={() => setAmneziaWGLogsOpen(true)}
                      onOpenVersionSwitch={() => setVersionOpen(true)}
                      onOpenLogs={() => setLogsOpen(true)}
                      openvpn={openvpnHandlers}
                      l2tp={l2tpHandlers}
                      pppvpn={pppvpnHandlers}
                    />}
                    {!widgetHidden('network') && <NetworkPanel
                      status={status}
                      upHistory={netHistory.up}
                      downHistory={netHistory.down}
                      onOpenHistory={() => setSysHistoryOpen(true)}
                    />}
                  </section>}

                  {!widgetHidden('info') && <section className="dash-info phoenix-rise phoenix-rise-3" style={{ order: widgetOrder('info') }}>
                    <Card className="info-card" title={<span className="phoenix-eyebrow">{t('pages.index.operationHours')}</span>}>
                      <div className="info-grid">
                        <InfoTile icon={<ThunderboltOutlined />} label="Xray" value={TimeFormatter.formatSecond(status.appStats.uptime)} />
                        <InfoTile icon={<DesktopOutlined />} label="OS" value={TimeFormatter.formatSecond(status.uptime)} />
                      </div>
                    </Card>

                    <Card className="info-card" title={<span className="phoenix-eyebrow">{t('pages.index.panelProcess', 'Panel process')}</span>}>
                      <div className="info-grid">
                        <InfoTile icon={<DatabaseOutlined />} label={t('pages.index.memory')} value={<span className="phoenix-ltr" dir="ltr">{SizeFormatter.sizeFormat(status.appStats.mem)}</span>} />
                        <InfoTile icon={<ForkOutlined />} label={t('pages.index.threads')} value={status.appStats.threads} />
                      </div>
                    </Card>

                    <Card
                      className="info-card"
                      title={<span className="phoenix-eyebrow">{t('pages.index.ipAddresses')}</span>}
                      extra={(
                        <Tooltip title={t('pages.index.toggleIpVisibility')} placement={isMobile ? 'topRight' : 'top'}>
                          <button
                            type="button"
                            className="phoenix-icon-btn ip-toggle-btn"
                            aria-label={t('pages.index.toggleIpVisibility')}
                            aria-pressed={showIp}
                            onClick={() => setShowIp((v) => !v)}
                          >
                            {showIp ? <EyeOutlined className="ip-toggle-icon" /> : <EyeInvisibleOutlined className="ip-toggle-icon" />}
                          </button>
                        </Tooltip>
                      )}
                    >
                      <div className={`info-grid ${showIp ? 'ip-visible' : 'ip-hidden'}`}>
                        <InfoTile icon={<GlobalOutlined />} label="IPv4" value={<span className="ip-value phoenix-ltr" dir="ltr">{status.publicIP.ipv4 || '—'}</span>} />
                        <InfoTile icon={<GlobalOutlined />} label="IPv6" value={<span className="ip-value phoenix-ltr" dir="ltr">{status.publicIP.ipv6 || '—'}</span>} />
                      </div>
                    </Card>

                    <Card className="info-card" title={<span className="phoenix-eyebrow">{t('pages.index.charts')}</span>}>
                      <div className="info-grid">
                        <InfoTile icon={<AreaChartOutlined />} label={t('pages.index.charts')} value={t('pages.index.systemHistoryTitle')} onClick={() => setSysHistoryOpen(true)} />
                        <InfoTile icon={<AreaChartOutlined />} label="Xray" value={t('pages.index.xrayMetricsTitle')} onClick={() => setXrayMetricsOpen(true)} />
                      </div>
                    </Card>

                    <Card className="info-card" title={<span className="phoenix-eyebrow">PHOENIX</span>}>
                      <div className="info-grid">
                        <InfoTile
                          icon={<CloudDownloadOutlined />}
                          label={panelUpdateInfo.updateAvailable ? t('update') : t('pages.index.upToDate')}
                          value={<span className="phoenix-ltr" dir="ltr">{panelUpdateInfo.updateAvailable ? `v${panelUpdateInfo.latestVersion}` : `v${displayVersion}`}</span>}
                          onClick={openPanelVersion}
                          className={panelUpdateInfo.updateAvailable ? 'is-update' : ''}
                        />
                        <InfoTile icon={<GithubOutlined />} label="GitHub" value={<span className="phoenix-ltr" dir="ltr">Dark-Sky07</span>} onClick={openGithub} />
                      </div>
                    </Card>
                  </section>}
                </div>
              )}
            </Spin>
            <ISPHealthCard />
          </Layout.Content>
        </Layout>

        <LazyMount when={panelUpdateOpen}>
          <PanelUpdateModal
            open={panelUpdateOpen}
            info={panelUpdateInfo}
            checkFailed={panelUpdateCheckFailed}
            refreshing={panelUpdateRefreshing}
            onRefresh={refreshPanelUpdateInfo}
            onClose={() => setPanelUpdateOpen(false)}
            onBusy={setBusy}
          />
        </LazyMount>
        <LazyMount when={logsOpen}>
          <LogModal open={logsOpen} onClose={() => setLogsOpen(false)} />
        </LazyMount>
        <LazyMount when={backupOpen}>
          <BackupModal
            open={backupOpen}
            basePath={basePath}
            onClose={() => setBackupOpen(false)}
            onBusy={setBusy}
          />
        </LazyMount>
        <LazyMount when={sysHistoryOpen}>
          <SystemHistoryModal
            open={sysHistoryOpen}
            status={status}
            onClose={() => setSysHistoryOpen(false)}
          />
        </LazyMount>
        <LazyMount when={xrayMetricsOpen}>
          <XrayMetricsModal open={xrayMetricsOpen} onClose={() => setXrayMetricsOpen(false)} />
        </LazyMount>
        <LazyMount when={xrayLogsOpen}>
          <XrayLogModal open={xrayLogsOpen} onClose={() => setXrayLogsOpen(false)} />
        </LazyMount>
        <LazyMount when={amneziaWGLogsOpen}>
          <AmneziaWGLogModal
            open={amneziaWGLogsOpen}
            onClose={() => setAmneziaWGLogsOpen(false)}
          />
        </LazyMount>
        <LazyMount when={versionOpen}>
          <VersionModal
            open={versionOpen}
            status={status}
            onClose={() => setVersionOpen(false)}
            onBusy={setBusy}
          />
        </LazyMount>

        <Modal
          open={dashboardCustomizeOpen}
          title={t('pages.index.dashboardCustomize')}
          okText={t('pages.index.dashboardSaveLayout')}
          confirmLoading={dashboardSaving}
          onOk={saveDashboardPreference}
          onCancel={() => setDashboardCustomizeOpen(false)}
        >
          <p>{t('pages.index.dashboardCustomizeDescription')}</p>
          <Checkbox.Group
            value={DASHBOARD_WIDGETS.map((widget) => widget.id).filter((widget) => !dashboardPreference.hiddenWidgets.includes(widget))}
            onChange={(visible) => setDashboardPreference((previous) => ({
              ...previous,
              hiddenWidgets: DASHBOARD_WIDGETS.map((widget) => widget.id).filter((widget) => !visible.includes(widget)),
            }))}
            options={DASHBOARD_WIDGETS.map((widget) => ({ label: t(widget.labelKey), value: widget.id }))}
          />
          <div style={{ marginTop: 20 }}>
            <b>{t('pages.index.dashboardWidgetOrder')}</b>
            {dashboardPreference.layout.map((widget, index) => {
              const detail = DASHBOARD_WIDGETS.find((candidate) => candidate.id === widget);
              if (!detail) return null;
              const label = t(detail.labelKey);
              return <div key={widget} style={{ display: 'flex', alignItems: 'center', gap: 8, marginTop: 8 }}>
                <span style={{ flex: 1 }}>{label}</span>
                <Button size="small" aria-label={t('pages.index.dashboardMoveUp', { label })} icon={<ArrowUpOutlined />} disabled={index === 0} onClick={() => moveDashboardWidget(widget, -1)} />
                <Button size="small" aria-label={t('pages.index.dashboardMoveDown', { label })} icon={<ArrowDownOutlined />} disabled={index === dashboardPreference.layout.length - 1} onClick={() => moveDashboardWidget(widget, 1)} />
              </div>;
            })}
            <small>{t('pages.index.dashboardOrderHint')}</small>
          </div>
          <div style={{ marginTop: 20 }}>
            <span>{t('pages.index.dashboardRefreshPrefix')}</span>
            <InputNumber
              min={2}
              max={60}
              value={dashboardPreference.refreshSeconds}
              onChange={(value) => setDashboardPreference((previous) => ({ ...previous, refreshSeconds: typeof value === 'number' ? value : 2 }))}
            />
            <span>{t('pages.index.dashboardRefreshSuffix')}</span>
          </div>
        </Modal>

        <LazyMount when={configTextOpen}>
          <Modal
            open={configTextOpen}
            title={t('pages.index.config')}
            width={isMobile ? '100%' : 900}
            style={isMobile
              ? { top: 20, maxWidth: 'calc(100vw - 16px)' }
              : { top: 20 }}
            onCancel={() => setConfigTextOpen(false)}
            footer={[
              <Button
                key="download"
                onClick={downloadConfig}
                size={isMobile ? 'small' : 'middle'}
                icon={<CloudDownloadOutlined />}
              >
                {isMobile ? 'Download' : 'config.json'}
              </Button>,
              <Button
                key="copy"
                type="primary"
                onClick={copyConfig}
                size={isMobile ? 'small' : 'middle'}
                icon={<CopyOutlined />}
              >
                Copy
              </Button>,
            ]}
          >
            <JsonEditor
              value={configText}
              onChange={setConfigText}
              minHeight={isMobile ? '300px' : 'calc(100vh - 220px)'}
              maxHeight={isMobile ? '70vh' : 'calc(100vh - 220px)'}
              readOnly
            />
          </Modal>
        </LazyMount>
      </Layout>
    </ConfigProvider>
  );
}
