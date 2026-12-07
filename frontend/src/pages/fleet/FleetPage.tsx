import { useCallback, useEffect, useMemo, useState, type Key } from 'react';
import { useTranslation } from 'react-i18next';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Alert,
  Button,
  Card,
  ConfigProvider,
  Form,
  Input,
  Layout,
  Modal,
  Result,
  Space,
  Spin,
  Table,
  Tag,
  Tooltip,
  Typography,
  message,
} from 'antd';
import type { TableColumnsType } from 'antd';
import {
  CheckCircleOutlined,
  CloudDownloadOutlined,
  CloudServerOutlined,
  CodeOutlined,
  CopyOutlined,
  PlusOutlined,
  PoweroffOutlined,
  ReloadOutlined,
  SafetyCertificateOutlined,
  SyncOutlined,
} from '@ant-design/icons';

import AppSidebar from '@/layouts/AppSidebar';
import { PageHeader, StatStrip, type StatItem } from '@/components/ui';
import { useTheme } from '@/hooks/useTheme';
import { useMediaQuery } from '@/hooks/useMediaQuery';
import { keys } from '@/api/queryKeys';
import { HttpUtil } from '@/utils';
import { setMessageInstance } from '@/utils/messageBus';

type FleetUpdateStatus = 'pending' | 'accepted' | 'restart_pending' | 'verified' | 'failed' | 'recovery_pending' | 'recovery_accepted' | 'recovery_restart_pending' | 'recovered' | 'recovery_failed' | 'installed' | 'cancelled' | string;

interface FleetAgentUpdate {
  requestedAt: number;
  deadlineAt?: number;
  status: FleetUpdateStatus;
  releaseTag?: string;
  previousVersion?: string;
  architecture?: string;
  archiveSha256?: string;
  error?: string;
  attemptedAt?: number;
  appliedAt?: number;
  lastReportAt?: number;
  verifiedAt?: number;
  reviewedAt?: number;
  recoveryRequestedAt?: number;
  recoveryAttemptedAt?: number;
  recoveredAt?: number;
  cohortId?: string;
  canaryEnrollmentId?: number;
}

interface FleetUpdateCohortResult {
  cohortId: string;
  canaryEnrollmentId: number;
  releaseTag: string;
  architecture: string;
  enrollmentIds: number[];
  updates: FleetAgentUpdate[];
}

interface FleetEnrollment {
  id: number;
  name: string;
  agentId?: string;
  enabled: boolean;
  status: string;
  version?: string;
  capabilities?: unknown;
  bootstrapUsedAt?: number;
  lastCheckInAt?: number;
  lastError?: string;
  update?: FleetAgentUpdate;
}

interface FleetCreateResult {
  enrollment: FleetEnrollment;
  bootstrapToken?: string;
}

interface FleetInstallerResult {
  enrollment: FleetEnrollment;
  bootstrapExpiresAt: number;
  script: string;
}

const JSON_OPTIONS = { silent: true, headers: { 'Content-Type': 'application/json' } } as const;
const EMPTY_ENROLLMENTS: FleetEnrollment[] = [];

function asRecord(value: unknown): Record<string, unknown> {
  return value !== null && typeof value === 'object' && !Array.isArray(value) ? value as Record<string, unknown> : {};
}

function agentOfficialUpdateArchitecture(row: FleetEnrollment): string | undefined {
  const capabilities = asRecord(row.capabilities);
  const architecture = capabilities.updateArch;
  return capabilities.updates === 'official-v1' && typeof architecture === 'string' ? architecture : undefined;
}

function agentSupportsOfficialUpdate(row: FleetEnrollment): boolean {
  return agentOfficialUpdateArchitecture(row) !== undefined;
}

function updateColor(status?: FleetUpdateStatus): 'default' | 'processing' | 'success' | 'error' | 'warning' {
  switch (status) {
    case 'verified':
    case 'recovered': return 'success';
    case 'failed':
    case 'recovery_failed': return 'error';
    case 'installed': return 'warning';
    case 'cancelled': return 'default';
    case 'pending':
    case 'accepted':
    case 'restart_pending':
    case 'recovery_pending':
    case 'recovery_accepted':
    case 'recovery_restart_pending': return 'processing';
    default: return 'warning';
  }
}

function updateIsActive(status?: FleetUpdateStatus): boolean {
  return status === 'pending' || status === 'accepted' || status === 'restart_pending'
    || status === 'recovery_pending' || status === 'recovery_accepted' || status === 'recovery_restart_pending';
}

function updateNeedsReview(update?: FleetAgentUpdate): boolean {
  return (update?.status === 'verified' || update?.status === 'recovered') && !update.reviewedAt;
}

function formatTime(value?: number): string {
  if (!value) return '—';
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? '—' : date.toLocaleString();
}

function defaultPanelURL(): string {
  const base = (window.X_UI_BASE_PATH || '').replace(/\/+$/, '');
  return `${window.location.origin}${base}`;
}

function isInstallerPanelURL(value: string): boolean {
  try {
    const parsed = new URL(value);
    return parsed.protocol === 'https:' && parsed.host !== '' && parsed.username === '' && parsed.password === '' && parsed.search === '' && parsed.hash === '';
  } catch {
    return false;
  }
}

async function fetchEnrollments(): Promise<FleetEnrollment[]> {
  const msg = await HttpUtil.get<FleetEnrollment[]>('/panel/api/fleet/enrollments', undefined, { silent: true });
  if (!msg?.success) throw new Error(msg?.msg || 'Failed to load Fleet agents');
  return Array.isArray(msg.obj) ? msg.obj : [];
}

export default function FleetPage() {
  const { t } = useTranslation();
  const { isDark, isUltra, antdThemeConfig } = useTheme();
  const { isMobile } = useMediaQuery();
  const [messageApi, messageContextHolder] = message.useMessage();
  const [modal, modalContextHolder] = Modal.useModal();
  const queryClient = useQueryClient();

  useEffect(() => { setMessageInstance(messageApi); }, [messageApi]);

  const enrollmentQuery = useQuery({
    queryKey: keys.fleet.enrollments(),
    queryFn: fetchEnrollments,
    refetchInterval: 15_000,
  });
  const enrollments = enrollmentQuery.data ?? EMPTY_ENROLLMENTS;
  const fetched = enrollmentQuery.data !== undefined || enrollmentQuery.isError;
  const fetchError = enrollmentQuery.error ? (enrollmentQuery.error as Error).message : '';

  const invalidate = useCallback(() => {
    queryClient.invalidateQueries({ queryKey: keys.fleet.root() });
  }, [queryClient]);

  const createMutation = useMutation({
    mutationFn: (name: string) => HttpUtil.post<FleetCreateResult>('/panel/api/fleet/enrollments', { name }, JSON_OPTIONS),
    onSuccess: (msg) => { if (msg?.success) invalidate(); },
  });
  const installerMutation = useMutation({
    mutationFn: ({ id, panelUrl, certSha256 }: { id: number; panelUrl: string; certSha256: string }) => HttpUtil.post<FleetInstallerResult>(
      `/panel/api/fleet/enrollments/${id}/installer`,
      { panelUrl, ...(certSha256.trim() ? { certSha256: certSha256.trim() } : {}) },
      JSON_OPTIONS,
    ),
    onSuccess: (msg) => { if (msg?.success) invalidate(); },
  });
  const updateMutation = useMutation({
    mutationFn: (id: number) => HttpUtil.post<FleetAgentUpdate>(`/panel/api/fleet/enrollments/${id}/update`, undefined, { silent: true }),
    onSuccess: (msg) => { if (msg?.success) invalidate(); },
  });
  const updateCohortMutation = useMutation({
    mutationFn: (enrollmentIds: number[]) => HttpUtil.post<FleetUpdateCohortResult>(
      '/panel/api/fleet/enrollments/update/cohort',
      { enrollmentIds },
      JSON_OPTIONS,
    ),
    onSuccess: (msg) => { if (msg?.success) invalidate(); },
  });
  const updateRecoveryMutation = useMutation({
    mutationFn: (id: number) => HttpUtil.post<FleetAgentUpdate>(`/panel/api/fleet/enrollments/${id}/update/recover`, undefined, { silent: true }),
    onSuccess: (msg) => { if (msg?.success) invalidate(); },
  });
  const updateReviewMutation = useMutation({
    mutationFn: (id: number) => HttpUtil.post<FleetAgentUpdate>(`/panel/api/fleet/enrollments/${id}/update/review`, undefined, { silent: true }),
    onSuccess: (msg) => { if (msg?.success) invalidate(); },
  });
  const enrollmentStateMutation = useMutation({
    mutationFn: ({ id, enabled }: { id: number; enabled: boolean }) => HttpUtil.post<FleetEnrollment>(
      `/panel/api/fleet/enrollments/${id}/disable`,
      { enabled },
      JSON_OPTIONS,
    ),
    onSuccess: (msg) => { if (msg?.success) invalidate(); },
  });

  const [createOpen, setCreateOpen] = useState(false);
  const [name, setName] = useState('');
  const [installerTarget, setInstallerTarget] = useState<FleetEnrollment | null>(null);
  const [panelUrl, setPanelUrl] = useState(defaultPanelURL);
  const [certSha256, setCertSha256] = useState('');
  const [scriptResult, setScriptResult] = useState<FleetInstallerResult | null>(null);
  const [selectedCohortIDs, setSelectedCohortIDs] = useState<number[]>([]);

  const reviewedCanary = useMemo(() => enrollments
    .filter((row) => {
      const update = row.update;
      return !!update && (update.status === 'verified' || update.status === 'recovered') && !!update.reviewedAt
        && (!update.canaryEnrollmentId || update.canaryEnrollmentId === row.id);
    })
    .sort((left, right) => (right.update?.reviewedAt || 0) - (left.update?.reviewedAt || 0) || right.id - left.id)[0], [enrollments]);
  const cohortSelectableIDs = useMemo(() => {
    const sourceArchitecture = reviewedCanary?.update?.architecture;
    if (!sourceArchitecture) return new Set<number>();
    return new Set(enrollments
      .filter((row) => row.id !== reviewedCanary.id && row.enabled && !!row.agentId
        && agentOfficialUpdateArchitecture(row) === sourceArchitecture && !updateIsActive(row.update?.status)
        && row.update?.status !== 'verified' && row.update?.status !== 'recovered')
      .map((row) => row.id));
  }, [enrollments, reviewedCanary]);

  const openCreate = useCallback(() => {
    setName('');
    setCreateOpen(true);
  }, []);

  const createEnrollment = useCallback(async () => {
    const trimmed = name.trim();
    if (!trimmed) {
      messageApi.warning('Enter an enrollment name.');
      return;
    }
    const msg = await createMutation.mutateAsync(trimmed);
    if (!msg?.success || !msg.obj) {
      messageApi.error(msg?.msg || 'Could not create the Fleet enrollment.');
      return;
    }
    setCreateOpen(false);
    messageApi.success('Enrollment created. Generate the local installer from its row.');
  }, [createMutation, messageApi, name]);

  const openInstaller = useCallback((row: FleetEnrollment) => {
    setInstallerTarget(row);
    setPanelUrl(defaultPanelURL());
    setCertSha256('');
  }, []);

  const createInstaller = useCallback(async () => {
    if (!installerTarget) return;
    const normalizedPanelURL = panelUrl.trim();
    if (!isInstallerPanelURL(normalizedPanelURL)) {
      messageApi.error('Enter an HTTPS panel URL without credentials, a query, or a fragment.');
      return;
    }
    const msg = await installerMutation.mutateAsync({ id: installerTarget.id, panelUrl: normalizedPanelURL, certSha256 });
    if (!msg?.success || !msg.obj?.script) {
      messageApi.error(msg?.msg || 'Could not generate the local installer.');
      return;
    }
    setInstallerTarget(null);
    setScriptResult(msg.obj);
    messageApi.success('One-time installer generated. Copy it only to the target node.');
  }, [certSha256, installerMutation, installerTarget, messageApi, panelUrl]);

  const copyInstaller = useCallback(async () => {
    if (!scriptResult?.script) return;
    try {
      await navigator.clipboard.writeText(scriptResult.script);
      messageApi.success('Installer copied. It is valid for one local enrollment only.');
    } catch {
      messageApi.warning('Copy was blocked by the browser. Select and copy the script manually.');
    }
  }, [messageApi, scriptResult]);

  const requestOfficialUpdate = useCallback((row: FleetEnrollment) => {
    modal.confirm({
      title: `Queue official update for ${row.name}?`,
      content: (
        <Space orientation="vertical" size={4}>
          <Typography.Text>This queues one Fleet agent as a canary.</Typography.Text>
          <Typography.Text type="secondary">The panel pins an official release tag and matching SHA-256. No custom URL, command, binary, argument, environment, or upload is sent to the node.</Typography.Text>
        </Space>
      ),
      okText: 'Queue official update',
      cancelText: t('cancel'),
      onOk: async () => {
        const msg = await updateMutation.mutateAsync(row.id);
        if (!msg?.success) {
          const error = msg?.msg || 'Could not queue the update.';
          messageApi.error(error);
          throw new Error(error);
        }
        messageApi.success(`Official update queued for ${row.name}.`);
      },
    });
  }, [messageApi, modal, t, updateMutation]);

  const requestOfficialUpdateCohort = useCallback(() => {
    const ids = selectedCohortIDs.filter((id) => cohortSelectableIDs.has(id));
    if (!reviewedCanary?.update || ids.length < 1 || ids.length > 5) {
      messageApi.warning('Review one healthy initial canary, then select one to five eligible agents for this cohort.');
      return;
    }
    modal.confirm({
      title: `Queue selected cohort of ${ids.length}?`,
      content: (
        <Space orientation="vertical" size={4}>
          <Typography.Text>This is an explicit selection of {ids.length} agents after reviewed canary {reviewedCanary.name}.</Typography.Text>
          <Typography.Text type="secondary">Every selected agent receives the canary’s same pinned {reviewedCanary.update.releaseTag} release and architecture-specific SHA-256. The panel does not resolve a newer release or send a URL, binary, command, argument, environment, upload, path, or script.</Typography.Text>
          <Typography.Text type="secondary">Each agent must independently restart, attest the pinned version, and be reviewed before any later cohort.</Typography.Text>
        </Space>
      ),
      okText: `Queue ${ids.length}-agent cohort`,
      cancelText: t('cancel'),
      onOk: async () => {
        const msg = await updateCohortMutation.mutateAsync(ids);
        if (!msg?.success || !msg.obj) {
          const error = msg?.msg || 'Could not queue the selected cohort.';
          messageApi.error(error);
          throw new Error(error);
        }
        setSelectedCohortIDs([]);
        messageApi.success(`Selected cohort queued from reviewed canary ${reviewedCanary.name}.`);
      },
    });
  }, [cohortSelectableIDs, messageApi, modal, reviewedCanary, selectedCohortIDs, t, updateCohortMutation]);

  const requestLocalRecovery = useCallback((row: FleetEnrollment) => {
    modal.confirm({
      title: `Recover ${row.name} from its local backup?`,
      content: (
        <Space orientation="vertical" size={4}>
          <Typography.Text>This is an explicit recovery for this one reachable agent.</Typography.Text>
          <Typography.Text type="secondary">The agent restores only the checksum-bound protected backup it created locally before this update. The panel sends no binary, URL, artifact, path, command, argument, environment, or script.</Typography.Text>
          <Typography.Text type="secondary">If the updated agent cannot boot or check in, recover it locally on the node instead.</Typography.Text>
        </Space>
      ),
      okText: 'Request local recovery',
      okType: 'danger',
      cancelText: t('cancel'),
      onOk: async () => {
        const msg = await updateRecoveryMutation.mutateAsync(row.id);
        if (!msg?.success) {
          const error = msg?.msg || 'Could not request local recovery.';
          messageApi.error(error);
          throw new Error(error);
        }
        messageApi.success(`Local-backup recovery requested for ${row.name}.`);
      },
    });
  }, [messageApi, modal, t, updateRecoveryMutation]);

  const reviewVerifiedUpdate = useCallback((row: FleetEnrollment) => {
    modal.confirm({
      title: `Review healthy canary ${row.name}?`,
      content: 'This records your review of the authenticated post-restart version check-in. It does not update any other node; you must explicitly select the next canary after this review.',
      okText: 'Mark health reviewed',
      cancelText: t('cancel'),
      onOk: async () => {
        const msg = await updateReviewMutation.mutateAsync(row.id);
        if (!msg?.success) {
          const error = msg?.msg || 'Could not record the canary review.';
          messageApi.error(error);
          throw new Error(error);
        }
        messageApi.success(`Healthy canary review recorded for ${row.name}.`);
      },
    });
  }, [messageApi, modal, t, updateReviewMutation]);

  const requestEnrollmentStateChange = useCallback((row: FleetEnrollment, enabled: boolean) => {
    const action = enabled ? 'Enable' : 'Disable';
    modal.confirm({
      title: `${action} ${row.name}?`,
      content: enabled
        ? 'The Fleet agent can resume check-ins and controlled desired-state delivery.'
        : 'A reachable Fleet agent receives a terminal response at its next check-in, stops managed connectors, and receives no desired state. An in-progress update is cancelled.',
      okText: action,
      okType: enabled ? 'primary' : 'danger',
      cancelText: t('cancel'),
      onOk: async () => {
        const msg = await enrollmentStateMutation.mutateAsync({ id: row.id, enabled });
        if (!msg?.success) {
          const error = msg?.msg || `Could not ${action.toLowerCase()} this enrollment.`;
          messageApi.error(error);
          throw new Error(error);
        }
        messageApi.success(`${row.name} ${enabled ? 'enabled' : 'disabled'}.`);
      },
    });
  }, [enrollmentStateMutation, messageApi, modal, t]);

  const columns = useMemo<TableColumnsType<FleetEnrollment>>(() => [
    {
      title: 'Agent',
      dataIndex: 'name',
      width: 220,
      render: (value: string, row) => (
        <Space orientation="vertical" size={1}>
          <Typography.Text strong>{value}</Typography.Text>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>{row.agentId || 'Pending local installation'}</Typography.Text>
          {row.version && <Typography.Text type="secondary" style={{ fontSize: 12 }}>Version {row.version}</Typography.Text>}
        </Space>
      ),
    },
    {
      title: 'Health',
      width: 138,
      render: (_value, row) => (
        <Space orientation="vertical" size={2}>
          <Tag color={row.status === 'online' ? 'success' : row.status === 'disabled' ? 'default' : 'warning'} style={{ width: 'fit-content', margin: 0 }}>{row.status || 'pending'}</Tag>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>{row.lastCheckInAt ? `Seen ${formatTime(row.lastCheckInAt)}` : 'No check-in yet'}</Typography.Text>
          {row.lastError && <Typography.Text type="danger" style={{ fontSize: 12 }}>{row.lastError}</Typography.Text>}
        </Space>
      ),
    },
    {
      title: 'Official update',
      width: 270,
      render: (_value, row) => {
        const update = row.update;
        if (!update) return <Typography.Text type="secondary">No update requested</Typography.Text>;
        return (
          <Space orientation="vertical" size={2}>
            <Tag color={updateColor(update.status)} icon={updateIsActive(update.status) ? <SyncOutlined spin /> : undefined} style={{ width: 'fit-content', margin: 0 }}>{update.status}</Tag>
            {update.releaseTag && <Typography.Text code style={{ fontSize: 12 }}>{update.releaseTag} · {update.architecture}</Typography.Text>}
            {update.cohortId && <Typography.Text type="secondary" style={{ fontSize: 12 }}>Explicit cohort · initial canary #{update.canaryEnrollmentId || row.id}</Typography.Text>}
            {update.previousVersion && <Typography.Text type="secondary" style={{ fontSize: 12 }}>Local backup version {update.previousVersion}</Typography.Text>}
            {update.error && <Typography.Text type="danger" style={{ fontSize: 12 }}>{update.error}</Typography.Text>}
            {update.deadlineAt && updateIsActive(update.status) && !update.status.startsWith('recovery_') && <Typography.Text type="secondary" style={{ fontSize: 12 }}>Attestation deadline {formatTime(update.deadlineAt)}</Typography.Text>}
            {update.verifiedAt && <Typography.Text type="success" style={{ fontSize: 12 }}>Verified after restart {formatTime(update.verifiedAt)}</Typography.Text>}
            {update.recoveredAt && <Typography.Text type="success" style={{ fontSize: 12 }}>Local backup recovered {formatTime(update.recoveredAt)}</Typography.Text>}
            {updateNeedsReview(update) && <Typography.Text type="warning" style={{ fontSize: 12 }}>Operator review required before another canary</Typography.Text>}
            {update.reviewedAt && <Typography.Text type="secondary" style={{ fontSize: 12 }}>Reviewed {formatTime(update.reviewedAt)}</Typography.Text>}
          </Space>
        );
      },
    },
    {
      title: 'Actions',
      align: 'right',
      width: 430,
      render: (_value, row) => {
        const pendingInstallation = !row.agentId && row.enabled && row.status === 'pending';
        const updateInProgress = updateIsActive(row.update?.status);
        const updateNeedsOperatorReview = updateNeedsReview(row.update);
        const canRecover = row.update?.status === 'restart_pending' || row.update?.status === 'verified' || row.update?.status === 'failed' || row.update?.status === 'recovery_failed';
        const supportsUpdate = agentSupportsOfficialUpdate(row);
        return (
          <Space wrap>
            <Tooltip title={pendingInstallation ? 'Generate a reviewed script to run locally as root on the target node.' : 'Installer is available only while an enrollment is pending.'}>
              <Button size="small" icon={<CodeOutlined />} disabled={!pendingInstallation} onClick={() => openInstaller(row)}>Install</Button>
            </Tooltip>
            <Tooltip title={supportsUpdate ? 'Queue this single enrolled agent for a pinned official-release update. A healthy canary must be reviewed before selecting another agent.' : 'This agent has not reported official-update capability. Install or update its Fleet agent first.'}>
              <Button size="small" type="primary" icon={<CloudDownloadOutlined />} disabled={!row.enabled || !row.agentId || !supportsUpdate || updateInProgress || updateNeedsOperatorReview} loading={updateMutation.isPending} onClick={() => requestOfficialUpdate(row)}>Update</Button>
            </Tooltip>
            {updateNeedsOperatorReview && <Tooltip title="Record the operator review of this healthy post-restart attestation before selecting the next canary.">
              <Button size="small" icon={<SafetyCertificateOutlined />} loading={updateReviewMutation.isPending} onClick={() => reviewVerifiedUpdate(row)}>Review health</Button>
            </Tooltip>}
            {canRecover && <Tooltip title="Explicitly restore only the agent's protected local pre-update backup. This requires a reachable agent; a node that cannot boot needs local recovery.">
              <Button size="small" danger loading={updateRecoveryMutation.isPending} onClick={() => requestLocalRecovery(row)}>Recover local backup</Button>
            </Tooltip>}
            <Tooltip title={row.enabled ? 'Disable this enrollment. The next reachable agent check-in receives a terminal response.' : 'Re-enable this enrollment so its agent may check in again.'}>
              <Button size="small" danger={row.enabled} icon={<PoweroffOutlined />} loading={enrollmentStateMutation.isPending} onClick={() => requestEnrollmentStateChange(row, !row.enabled)}>{row.enabled ? 'Disable' : 'Enable'}</Button>
            </Tooltip>
          </Space>
        );
      },
    },
  ], [enrollmentStateMutation.isPending, openInstaller, requestEnrollmentStateChange, requestLocalRecovery, requestOfficialUpdate, reviewVerifiedUpdate, updateMutation.isPending, updateRecoveryMutation.isPending, updateReviewMutation.isPending]);

  const cohortRowSelection = useMemo(() => ({
    selectedRowKeys: selectedCohortIDs,
    preserveSelectedRowKeys: false,
    onChange: (keys: Key[]) => {
      const selected = keys.map(Number).filter((id) => cohortSelectableIDs.has(id)).slice(0, 5);
      setSelectedCohortIDs(selected);
    },
    getCheckboxProps: (row: FleetEnrollment) => ({
      disabled: !cohortSelectableIDs.has(row.id) || (!selectedCohortIDs.includes(row.id) && selectedCohortIDs.length >= 5),
    }),
  }), [cohortSelectableIDs, selectedCohortIDs]);

  const stats = useMemo<StatItem[]>(() => {
    const online = enrollments.filter((row) => row.status === 'online').length;
    const pendingInstall = enrollments.filter((row) => !row.agentId && row.status === 'pending').length;
    const activeUpdates = enrollments.filter((row) => updateIsActive(row.update?.status)).length;
    return [
      { key: 'agents', icon: <CloudServerOutlined />, tone: 'primary', label: 'Fleet enrollments', value: String(enrollments.length) },
      { key: 'online', icon: <CheckCircleOutlined />, tone: 'success', label: 'Online agents', value: String(online) },
      { key: 'install', icon: <CodeOutlined />, tone: pendingInstall ? 'warning' : 'muted', label: 'Awaiting install', value: String(pendingInstall) },
      { key: 'updates', icon: <CloudDownloadOutlined />, tone: activeUpdates ? 'accent' : 'muted', label: 'Updates in progress', value: String(activeUpdates) },
    ];
  }, [enrollments]);

  const pageClass = useMemo(() => {
    const classes = ['fleet-page'];
    if (isDark) classes.push('is-dark');
    if (isUltra) classes.push('is-ultra');
    return classes.join(' ');
  }, [isDark, isUltra]);

  return (
    <ConfigProvider theme={antdThemeConfig}>
      {messageContextHolder}
      {modalContextHolder}
      <Layout className={pageClass}>
        <AppSidebar />
        <Layout className="content-shell">
          <Layout.Content id="content-layout" className="content-area">
            <Spin spinning={!fetched} delay={200} size="large">
              {!fetched ? <div className="loading-spacer" /> : fetchError ? (
                <Result status="error" title={t('somethingWentWrong')} subTitle={fetchError} extra={<Button type="primary" onClick={() => enrollmentQuery.refetch()}>{t('refresh')}</Button>} />
              ) : (
                <>
                  <PageHeader
                    eyebrow="NODE CONTROL PLANE"
                    title={t('menu.fleet', 'Fleet')}
                    subtitle="Stage one official-release canary through restart attestation and explicit health review, then manually select later cohorts of at most five agents."
                    actions={<Space><Button icon={<ReloadOutlined />} loading={enrollmentQuery.isFetching} onClick={() => enrollmentQuery.refetch()}>{t('refresh')}</Button><Button type="primary" icon={<PlusOutlined />} onClick={openCreate}>New enrollment</Button></Space>}
                  />
                  <Alert
                    className="phoenix-rise phoenix-rise-2"
                    type="info"
                    showIcon
                    icon={<SafetyCertificateOutlined />}
                    title="Fleet never connects to a node over SSH. Installation is a reviewed local script; updates are official-release-only and require a recent superadmin authentication."
                    style={{ marginBottom: 16 }}
                  />
                  <Card size="small" className="phoenix-rise phoenix-rise-2" style={{ marginBottom: 16 }}>
                    {reviewedCanary?.update ? (
                      <Space wrap style={{ width: '100%', justifyContent: 'space-between' }}>
                        <Space orientation="vertical" size={1}>
                          <Typography.Text strong>Later update cohort</Typography.Text>
                          <Typography.Text type="secondary">Initial canary {reviewedCanary.name} was reviewed for {reviewedCanary.update.releaseTag}. Select one to five eligible {reviewedCanary.update.architecture} agents with the table checkboxes; nothing is selected automatically.</Typography.Text>
                        </Space>
                        <Button type="primary" icon={<CloudDownloadOutlined />} disabled={selectedCohortIDs.filter((id) => cohortSelectableIDs.has(id)).length < 1} loading={updateCohortMutation.isPending} onClick={requestOfficialUpdateCohort}>Queue selected cohort ({selectedCohortIDs.filter((id) => cohortSelectableIDs.has(id)).length}/5)</Button>
                      </Space>
                    ) : (
                      <Space orientation="vertical" size={1}>
                        <Typography.Text strong>Later update cohort locked</Typography.Text>
                        <Typography.Text type="secondary">Queue one canary, wait for the authenticated post-restart verification, and record the operator review before a later cohort can be selected.</Typography.Text>
                      </Space>
                    )}
                  </Card>
                  <StatStrip size={isMobile ? 'compact' : 'default'} items={stats} />
                  <Card className="phoenix-table-card phoenix-rise phoenix-rise-3" style={{ marginTop: 16 }}>
                    <Table<FleetEnrollment>
                      dataSource={enrollments}
                      columns={columns}
                      rowKey="id"
                      rowSelection={cohortRowSelection}
                      loading={enrollmentQuery.isFetching}
                      pagination={false}
                      scroll={{ x: 1040 }}
                      locale={{ emptyText: 'No Fleet enrollments yet. Create one to generate a local installer.' }}
                    />
                  </Card>
                </>
              )}
            </Spin>
          </Layout.Content>
        </Layout>

        <Modal
          open={createOpen}
          title="Create Fleet enrollment"
          okText="Create enrollment"
          cancelText={t('cancel')}
          confirmLoading={createMutation.isPending}
          onCancel={() => setCreateOpen(false)}
          onOk={createEnrollment}
          destroyOnHidden
        >
          <Form layout="vertical">
            <Form.Item label="Agent name" extra="Use a stable operator-facing name, such as fra-edge-1.">
              <Input value={name} onChange={(event) => setName(event.target.value)} onPressEnter={createEnrollment} autoFocus placeholder="fra-edge-1" maxLength={64} />
            </Form.Item>
          </Form>
        </Modal>

        <Modal
          open={installerTarget !== null}
          title={installerTarget ? `Local installer — ${installerTarget.name}` : 'Local installer'}
          okText="Generate one-time installer"
          cancelText={t('cancel')}
          confirmLoading={installerMutation.isPending}
          onCancel={() => setInstallerTarget(null)}
          onOk={createInstaller}
          destroyOnHidden
        >
          <Alert type="warning" showIcon title="The script is for local root execution on the target node. Generating a replacement invalidates any earlier unused installer; the panel will not dial the node or retain SSH credentials." style={{ marginBottom: 16 }} />
          <Form layout="vertical">
            <Form.Item label="Central panel HTTPS URL" extra="Use the exact public panel URL and base path the node can reach.">
              <Input value={panelUrl} onChange={(event) => setPanelUrl(event.target.value)} placeholder="https://panel.example.com/panel-base" />
            </Form.Item>
            <Form.Item label="Certificate SHA-256 pin (optional)" extra="Required only when the central panel uses a self-signed certificate. Use base64 SHA-256.">
              <Input value={certSha256} onChange={(event) => setCertSha256(event.target.value)} placeholder="Optional base64 certificate pin" />
            </Form.Item>
          </Form>
        </Modal>

        <Modal
          open={scriptResult !== null}
          title={scriptResult ? `One-time installer — ${scriptResult.enrollment.name}` : 'One-time installer'}
          width={820}
          footer={<Space><Button onClick={() => setScriptResult(null)}>{t('close')}</Button><Button type="primary" icon={<CopyOutlined />} onClick={copyInstaller}>Copy installer</Button></Space>}
          onCancel={() => setScriptResult(null)}
          destroyOnHidden
        >
          <Alert type="warning" showIcon title={`Treat this as a credential. Review it, run it locally as root on the selected node, and do not save it in shell history or chat. It expires ${formatTime(scriptResult?.bootstrapExpiresAt)}.`} style={{ marginBottom: 16 }} />
          <Input.TextArea readOnly value={scriptResult?.script || ''} autoSize={{ minRows: 16, maxRows: 28 }} style={{ fontFamily: 'var(--font-mono, monospace)', fontSize: 12 }} />
        </Modal>
      </Layout>
    </ConfigProvider>
  );
}
