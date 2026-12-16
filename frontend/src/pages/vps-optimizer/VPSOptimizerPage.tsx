import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Alert,
  Button,
  Card,
  ConfigProvider,
  Descriptions,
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
  CheckCircleOutlined,
  ClearOutlined,
  CloudDownloadOutlined,
  CloudServerOutlined,
  CodeOutlined,
  DeleteOutlined,
  HddOutlined,
  ReloadOutlined,
  SafetyCertificateOutlined,
  SwapOutlined,
  ThunderboltOutlined,
  ToolOutlined,
  WarningOutlined,
} from '@ant-design/icons';

import AppSidebar from '@/layouts/AppSidebar';
import { PageHeader, StatStrip, type StatItem } from '@/components/ui';
import { useTheme } from '@/hooks/useTheme';
import { useMediaQuery } from '@/hooks/useMediaQuery';
import { keys } from '@/api/queryKeys';
import { HttpUtil, SizeFormatter } from '@/utils';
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
  swappiness: {
    available: boolean;
    current: number;
    persisted: boolean;
    minAllowed: number;
    maxAllowed: number;
  };
  managedSwap: {
    path: string;
    exists: boolean;
    active: boolean;
    persisted: boolean;
    sizeBytes: number;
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

async function fetchOptimizerStatus(): Promise<OptimizerStatus> {
  const msg = await HttpUtil.get<OptimizerStatus>('/panel/api/server/optimizer/status', undefined, { silent: true });
  if (!msg.success || !msg.obj) throw new Error(msg.msg || 'Unable to load VPS Optimizer status.');
  return msg.obj;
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
  const appliedReportedSwappiness = useRef<number | null>(null);

  useEffect(() => { setMessageInstance(messageApi); }, [messageApi]);

  const statusQuery = useQuery({
    queryKey: keys.server.optimizer(),
    queryFn: fetchOptimizerStatus,
    refetchInterval: 15_000,
    refetchIntervalInBackground: false,
  });
  const status = statusQuery.data;
  const reportedSwappiness = status?.swappiness;

  useEffect(() => {
    if (reportedSwappiness?.available && appliedReportedSwappiness.current !== reportedSwappiness.current) {
      setSwappiness(reportedSwappiness.current);
      appliedReportedSwappiness.current = reportedSwappiness.current;
    }
  }, [reportedSwappiness]);

  const actionMutation = useMutation({
    mutationFn: (request: OptimizerActionRequest) => HttpUtil.post<OptimizerActionResult>('/panel/api/server/optimizer/actions', request, JSON_OPTIONS),
  });

  const execute = useCallback(async (request: OptimizerActionRequest) => {
    const response = await actionMutation.mutateAsync(request);
    if (!response.success || !response.obj) {
      messageApi.error(response.msg || 'The VPS Optimizer action could not be completed.');
      return;
    }
    setLastResult(response.obj);
    messageApi.success(response.obj.message || 'VPS Optimizer action completed.');
    await queryClient.invalidateQueries({ queryKey: keys.server.optimizer() });
  }, [actionMutation, messageApi, queryClient]);

  const confirmAction = useCallback((request: OptimizerActionRequest, title: string, content: React.ReactNode, danger = false) => {
    modal.confirm({
      title,
      content: (
        <Space orientation="vertical" size={10} style={{ width: '100%' }}>
          <Alert type="info" showIcon message="PHOENIX captures a local pre-change recovery point before this action starts." />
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
    const memoryPercent = ratioPercent(status.memory);
    const swapPercent = ratioPercent(status.swap);
    return [
      {
        key: 'memory', icon: <CloudServerOutlined />, tone: memoryPercent >= 90 ? 'danger' : memoryPercent >= 80 ? 'warning' : 'primary',
        label: 'Memory in use', value: `${memoryPercent}%`, hint: formatCapacity(status.memory),
      },
      {
        key: 'swap', icon: <SwapOutlined />, tone: swapPercent >= 80 ? 'warning' : status.swap.total ? 'accent' : 'muted',
        label: 'Swap in use', value: status.swap.total ? `${swapPercent}%` : 'Not configured', hint: status.swap.total ? formatCapacity(status.swap) : 'No active swap capacity',
      },
      {
        key: 'swappiness', icon: <ThunderboltOutlined />, tone: status.swappiness.persisted ? 'success' : 'warning',
        label: 'Reclaim preference', value: status.swappiness.available ? String(status.swappiness.current) : 'Unavailable', hint: status.swappiness.persisted ? 'Persisted by PHOENIX' : 'Not persisted by PHOENIX',
      },
      {
        key: 'packages', icon: <HddOutlined />, tone: status.packageManager ? 'success' : 'muted',
        label: 'Package manager', value: status.packageManager || 'Unsupported', hint: status.distribution || status.platform,
      },
    ];
  }, [status]);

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
  const activeAction = actionMutation.isPending ? actionMutation.variables?.action : undefined;

  return (
    <ConfigProvider theme={antdThemeConfig}>
      {messageContextHolder}
      {modalContextHolder}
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
                    badge={<Tag color={status.privileged ? 'green' : 'warning'}>{status.privileged ? 'Linux host ready' : 'Root access unavailable'}</Tag>}
                    subtitle={(
                      <>
                        <span>{status.distribution || 'Linux'}{status.version ? ` ${status.version}` : ''}</span>
                        <span className="phoenix-sep">·</span>
                        <span>Fixed, allowlisted maintenance actions only</span>
                      </>
                    )}
                    actions={<Button icon={<ReloadOutlined />} loading={statusQuery.isFetching} onClick={() => void statusQuery.refetch()}>{t('refresh')}</Button>}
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
                      description="Run the PHOENIX service as root on this Linux host to use swap, sysctl, package maintenance, or discard trim actions."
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

                  <section className="optimizer-grid phoenix-rise phoenix-rise-3" aria-label="VPS Optimizer controls">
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
                          disabled={actionDisabled || !status.managedSwap.exists || !status.capabilities.managedSwap}
                          loading={actionMutation.isPending && activeAction === 'remove_managed_swap'}
                          onClick={() => confirmAction(
                            { action: 'remove_managed_swap' },
                            'Remove PHOENIX-managed swap?',
                            'This deactivates and deletes only the PHOENIX-managed swap file and its marked fstab entry. It does not touch any existing administrator-managed swap.',
                            true,
                          )}
                        >Remove managed swap</Button>
                      </div>
                    </Card>

                    <Card
                      className="optimizer-card"
                      title={<Space><ThunderboltOutlined />Memory reclaim preference</Space>}
                      extra={status.swappiness.persisted ? <Tag color="green">Persistent</Tag> : <Tag color="gold">Not managed</Tag>}
                    >
                      <Typography.Paragraph className="optimizer-card-intro">
                        vm.swappiness is currently <strong>{status.swappiness.available ? status.swappiness.current : 'unavailable'}</strong>. Select a safe value from 1 through 100. A value of 50 is an advisory midpoint, not a 50% RAM threshold or a 50/50 memory-balance mode.
                      </Typography.Paragraph>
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
                            'The setting applies immediately and is written to PHOENIX’s own sysctl file for future reboots. It changes reclaim preference only.',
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
