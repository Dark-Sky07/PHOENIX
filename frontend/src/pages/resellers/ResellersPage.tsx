import { useCallback, useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Alert,
  Button,
  Card,
  Checkbox,
  Col,
  ConfigProvider,
  Descriptions,
  Drawer,
  Empty,
  Form,
  Input,
  InputNumber,
  Layout,
  Modal,
  Popconfirm,
  Progress,
  Row,
  Select,
  Segmented,
  Space,
  Spin,
  Statistic,
  Switch,
  Table,
  Tag,
  Tooltip,
  Typography,
  message,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import {
  AccountBookOutlined, WalletOutlined,
  CustomerServiceOutlined,
  DeleteOutlined,
  DownloadOutlined,
  EditOutlined,
  ExportOutlined,
  GiftOutlined,
  KeyOutlined,
  PlusOutlined,
  UploadOutlined,
  ReloadOutlined,
  ShopOutlined,
} from '@ant-design/icons';

import AppSidebar from '@/layouts/AppSidebar';
import { FileManager, HttpUtil, SizeFormatter, formatMoney } from '@/utils';
import { setMessageInstance } from '@/utils/messageBus';
import { keys } from '@/api/queryKeys';
import { useMediaQuery } from '@/hooks/useMediaQuery';
import { useTheme } from '@/hooks/useTheme';
import { useAllSettings } from '@/api/queries/useAllSettings';
import { currencyFractionDigits } from '@/constants/currencies';
import type { ResellerReport, ResellerStat } from '@/api/queries/useSession';
import { PageHeader } from '@/components/ui';
import ResellersOverview from './ResellersOverview';
import ResellerWalletChart from './ResellerWalletChart';
import ResellerSalesSection from './ResellerSalesSection';
import ResellerTrafficArchives from './ResellerTrafficArchives';
import SupportTicketsModal from './SupportTicketsModal';
import VouchersModal from './VouchersModal';
import ResellerTransferModal from './ResellerTransferModal';
import './ResellersPage.css';

const GB = 1024 * 1024 * 1024;
const JSON_HEADERS = { headers: { 'Content-Type': 'application/json' } } as const;

interface ResellerFormValues {
  username: string;
  password?: string;
  name?: string;
  comment?: string;
  enable: boolean;
  trafficLimitGb?: number | null;
  clientLimit?: number | null;
  pricePerGb?: number | null;
  inboundIds?: number[];
}

interface InboundRow {
  id: number;
  remark: string;
  port: number;
  protocol: string;
  enable: boolean;
}

function quotaText(used: number, limit: number, t: (key: string) => string): string {
  if (!limit) return `${used} / ${t('resellers.unlimited')}`;
  return `${used} / ${limit}`;
}

export default function ResellersPage() {
  const { t } = useTranslation();
  const { isDark, isUltra, antdThemeConfig } = useTheme();
  const { isMobile } = useMediaQuery();
  const queryClient = useQueryClient();
  const { allSetting } = useAllSettings();
  const currency = allSetting.checkoutCurrency || 'USD';
  const currencyDigits = currencyFractionDigits(currency);
  const currencyStep = 10 ** -currencyDigits;
  const [messageApi, messageContextHolder] = message.useMessage();

  useEffect(() => {
    setMessageInstance(messageApi);
  }, [messageApi]);

  const [formOpen, setFormOpen] = useState(false);
  const [transferOpen, setTransferOpen] = useState(false);
  const [ticketsOpen, setTicketsOpen] = useState(false);
  const [vouchersOpen, setVouchersOpen] = useState(false);
  const [view, setView] = useState<'manage' | 'overview'>('manage');
  const [editing, setEditing] = useState<ResellerStat | null>(null);
  const [passwordFor, setPasswordFor] = useState<ResellerStat | null>(null);
  const [balanceFor, setBalanceFor] = useState<ResellerStat | null>(null);
  const [reportFor, setReportFor] = useState<ResellerStat | null>(null);
  const [clientFor, setClientFor] = useState<ResellerStat | null>(null);
  const [submitting, setSubmitting] = useState(false);
  const [exportingList, setExportingList] = useState(false);
  const [exportingTransferId, setExportingTransferId] = useState<number | null>(null);
  const [exportingReport, setExportingReport] = useState(false);
  const [form] = Form.useForm<ResellerFormValues>();
  const [passwordForm] = Form.useForm<{ password: string }>();
  const [balanceForm] = Form.useForm<{ amount: number | null; comment?: string }>();
  const [clientForm] = Form.useForm<{ emails: string[]; resellerId: number }>();

  const pageClass = useMemo(() => {
    const classes = ['resellers-page'];
    if (isDark) classes.push('is-dark');
    if (isUltra) classes.push('is-ultra');
    return classes.join(' ');
  }, [isDark, isUltra]);

  const listQuery = useQuery({
    queryKey: keys.resellers.list(),
    queryFn: async (): Promise<ResellerStat[]> => {
      const msg = await HttpUtil.get<ResellerStat[]>('/panel/api/resellers/list', undefined, { silent: true });
      if (!msg.success) throw new Error(msg.msg || 'failed');
      return msg.obj || [];
    },
    // The overview view should feel live: refresh on a gentle timer in
    // addition to websocket invalidation (the hub is admin-only, and a
    // dropped connection would otherwise leave the numbers stale).
    refetchInterval: 60_000,
  });

  const inboundsQuery = useQuery({
    queryKey: [...keys.inbounds.slim(), 'all'],
    queryFn: async (): Promise<InboundRow[]> => {
      const msg = await HttpUtil.get<InboundRow[]>('/panel/api/inbounds/list/slim');
      if (!msg.success) throw new Error(msg.msg || 'failed');
      return msg.obj || [];
    },
    enabled: formOpen,
  });

  const assignmentsQuery = useQuery({
    queryKey: keys.resellers.assignments(),
    queryFn: async (): Promise<{ resellerId: number; inboundIds: number[]; emails: string[] }[]> => {
      const msg = await HttpUtil.get<{ resellerId: number; inboundIds: number[]; emails: string[] }[]>(
        '/panel/api/resellers/assignments',
      );
      if (!msg.success) throw new Error(msg.msg || 'failed');
      return msg.obj || [];
    },
    enabled: formOpen || clientFor !== null,
  });

  const clientsQuery = useQuery({
    queryKey: [...keys.clients.all(), 'assignable'],
    queryFn: async (): Promise<{ email: string; totalGB: number }[]> => {
      const msg = await HttpUtil.get<{ email: string; totalGB: number }[]>('/panel/api/clients/list');
      if (!msg.success) throw new Error(msg.msg || 'failed');
      return msg.obj || [];
    },
    enabled: clientFor !== null,
  });

  const reportQuery = useQuery({
    queryKey: keys.resellers.report(reportFor?.reseller.id || 0),
    queryFn: async (): Promise<ResellerReport> => {
      const msg = await HttpUtil.get<ResellerReport>(`/panel/api/resellers/report/${reportFor?.reseller.id}`);
      if (!msg.success) throw new Error(msg.msg || 'failed');
      return msg.obj as ResellerReport;
    },
    enabled: reportFor !== null,
  });

  const refreshAll = useCallback(() => {
    queryClient.invalidateQueries({ queryKey: keys.resellers.root() });
    queryClient.invalidateQueries({ queryKey: keys.inbounds.root() });
  }, [queryClient]);

  const reconciliationWarnings = useMemo(() => {
    const seen = new Set<string>();
    for (const stat of listQuery.data || []) {
      for (const warning of stat.warnings || []) seen.add(warning);
    }
    return Array.from(seen);
  }, [listQuery.data]);

  const exportListCsv = useCallback(async () => {
    setExportingList(true);
    try {
      const stamp = new Date().toISOString().slice(0, 10).replace(/-/g, '');
      const ok = await HttpUtil.downloadFile('/panel/api/resellers/export', `phoenix-resellers-${stamp}.csv`);
      if (!ok) {
        messageApi.error(t('somethingWentWrong'));
      }
    } finally {
      setExportingList(false);
    }
  }, [messageApi, t]);

  const exportResellerTransfer = useCallback(async (stat: ResellerStat) => {
    setExportingTransferId(stat.reseller.id);
    try {
      const msg = await HttpUtil.get<unknown>(`/panel/api/resellers/transfer/${stat.reseller.id}`, undefined, { silent: true });
      if (!msg.success || !msg.obj) {
        messageApi.error(msg.msg || t('somethingWentWrong'));
        return;
      }
      const stamp = new Date().toISOString().slice(0, 10).replace(/-/g, '');
      const username = stat.reseller.username.replace(/[^a-zA-Z0-9._-]/g, '-') || 'reseller';
      FileManager.downloadTextFile(
        JSON.stringify(msg.obj, null, 2),
        `phoenix-reseller-${username}-${stamp}.json`,
        { type: 'application/json' },
      );
      messageApi.success('Reseller transfer exported. Store the file securely.');
    } finally {
      setExportingTransferId(null);
    }
  }, [messageApi, t]);

  const exportReportCsv = useCallback(async () => {
    if (!reportFor) return;
    setExportingReport(true);
    try {
      const stamp = new Date().toISOString().slice(0, 10).replace(/-/g, '');
      const username = reportFor.reseller.username.replace(/[^a-zA-Z0-9._-]/g, '-') || 'reseller';
      const ok = await HttpUtil.downloadFile(
        `/panel/api/resellers/report/${reportFor.reseller.id}/export`,
        `phoenix-report-${username}-${stamp}.csv`,
      );
      if (!ok) {
        messageApi.error(t('somethingWentWrong'));
      }
    } finally {
      setExportingReport(false);
    }
  }, [messageApi, reportFor, t]);

  const openCreate = useCallback(() => {
    setEditing(null);
    form.resetFields();
    form.setFieldsValue({ enable: true, inboundIds: [], pricePerGb: 0 });
    setFormOpen(true);
  }, [form]);

  const openEdit = useCallback(
    (stat: ResellerStat) => {
      setEditing(stat);
      form.setFieldsValue({
        username: stat.reseller.username,
        password: '',
        name: stat.reseller.name,
        comment: stat.reseller.comment,
        enable: stat.reseller.enable,
        trafficLimitGb: stat.reseller.trafficLimit ? stat.reseller.trafficLimit / GB : 0,
        clientLimit: stat.reseller.clientLimit,
        pricePerGb: stat.reseller.pricePerGb || 0,
        // The assignment query is enabled by the modal. Start empty and let
        // the effect below replace this once the authoritative map arrives.
        inboundIds: [],
      });
      setFormOpen(true);
    },
    [form],
  );

  const submitForm = useCallback(async () => {
    let values: ResellerFormValues;
    try {
      values = await form.validateFields();
    } catch {
      return;
    }
    setSubmitting(true);
    try {
      const body = {
        username: values.username,
        password: values.password || '',
        name: values.name || values.username,
        comment: values.comment || '',
        enable: values.enable ?? true,
        trafficLimit: Math.round((values.trafficLimitGb || 0) * GB),
        clientLimit: values.clientLimit || 0,
        pricePerGb: values.pricePerGb || 0,
      };
      const msg = editing
        ? await HttpUtil.post(`/panel/api/resellers/update/${editing.reseller.id}`, body, {
            ...JSON_HEADERS,
            silent: true,
          } as never)
        : await HttpUtil.post('/panel/api/resellers/add', body, {
            ...JSON_HEADERS,
            silent: true,
          } as never);

      if (!msg.success) {
        messageApi.error(msg.msg || t('somethingWentWrong'));
        return;
      }

      // Apply the complete multi-select in one transactional request. This
      // prevents a failed individual assignment from leaving a reseller with
      // only part of the form's desired inbound set.
      const selected: number[] = values.inboundIds || [];
      const targetId = editing ? editing.reseller.id : (msg.obj as { id: number } | null)?.id;
      if (targetId) {
        const assignmentMsg = await HttpUtil.post(
          '/panel/api/resellers/setInbounds',
          { resellerId: targetId, inboundIds: selected },
          { ...JSON_HEADERS, silent: true } as never,
        );
        if (!assignmentMsg.success) {
          throw new Error(assignmentMsg.msg || t('somethingWentWrong'));
        }
      }
      messageApi.success(t(editing ? 'resellers.toasts.updated' : 'resellers.toasts.created'));
      setFormOpen(false);
      refreshAll();
      queryClient.invalidateQueries({ queryKey: keys.resellers.assignments() });
    } catch (err) {
      const m = err instanceof Error ? err.message : String(err);
      messageApi.error(m || t('somethingWentWrong'));
    } finally {
      setSubmitting(false);
    }
  }, [editing, form, messageApi, refreshAll, t, queryClient]);

  const toggleEnable = useCallback(
    async (stat: ResellerStat, enable: boolean) => {
      const msg = await HttpUtil.post(`/panel/api/resellers/setEnable/${stat.reseller.id}`, { enable }, {
        ...JSON_HEADERS,
        silent: true,
      } as never);
      if (msg.success) {
        messageApi.success(t('resellers.toasts.updated'));
        refreshAll();
      } else {
        messageApi.error(msg.msg || t('somethingWentWrong'));
      }
    },
    [messageApi, refreshAll, t],
  );

  const removeReseller = useCallback(
    async (stat: ResellerStat) => {
      const msg = await HttpUtil.post(`/panel/api/resellers/del/${stat.reseller.id}`, undefined, {
        ...JSON_HEADERS,
        silent: true,
      } as never);
      if (msg.success) {
        messageApi.success(t('resellers.toasts.deleted'));
        refreshAll();
      } else {
        messageApi.error(msg.msg || t('somethingWentWrong'));
      }
    },
    [messageApi, refreshAll, t],
  );

  const submitPassword = useCallback(async () => {
    const values = await passwordForm.validateFields().catch(() => null);
    if (!values) return;
    const msg = await HttpUtil.post(
      `/panel/api/resellers/resetPassword/${passwordFor?.reseller.id}`,
      {
        password: values.password,
      },
      { ...JSON_HEADERS, silent: true } as never,
    );
    if (msg.success) {
      messageApi.success(t('resellers.toasts.passwordReset'));
      setPasswordFor(null);
      passwordForm.resetFields();
    } else {
      messageApi.error(msg.msg || t('somethingWentWrong'));
    }
  }, [messageApi, passwordFor, passwordForm, t]);

  const submitBalance = useCallback(async () => {
    const values = await balanceForm.validateFields().catch(() => null);
    if (!values || !values.amount || !balanceFor) return;
    const msg = await HttpUtil.post(
      '/panel/api/resellers/balance',
      {
        resellerId: balanceFor.reseller.id,
        amount: values.amount,
        comment: values.comment || '',
      },
      { ...JSON_HEADERS, silent: true } as never,
    );
    if (msg.success) {
      messageApi.success(t('resellers.toasts.updated'));
      setBalanceFor(null);
      balanceForm.resetFields();
      refreshAll();
    } else {
      messageApi.error(msg.msg || t('somethingWentWrong'));
    }
  }, [balanceForm, balanceFor, messageApi, refreshAll, t]);

  const submitAssignClient = useCallback(async () => {
    const values = await clientForm.validateFields().catch(() => null);
    if (!values || !values.emails?.length || !clientFor) return;
    const msg = await HttpUtil.post(
      '/panel/api/resellers/assignClients',
      {
        resellerId: clientFor.reseller.id,
        emails: values.emails,
      },
      { ...JSON_HEADERS, silent: true } as never,
    );
    if (msg.success) {
      messageApi.success(t('resellers.toasts.clientsAssigned'));
      clientForm.resetFields();
      queryClient.invalidateQueries({ queryKey: keys.resellers.assignments() });
      refreshAll();
    } else {
      messageApi.error(msg.msg || t('somethingWentWrong'));
    }
  }, [clientFor, clientForm, messageApi, queryClient, refreshAll, t]);

  const unassignClient = useCallback(
    async (email: string) => {
      const msg = await HttpUtil.post(
        '/panel/api/resellers/unassignClient',
        {
          resellerId: clientFor?.reseller.id,
          email,
        },
        { ...JSON_HEADERS, silent: true } as never,
      );
      if (msg.success) {
        messageApi.success(t('resellers.toasts.clientUnassigned'));
        queryClient.invalidateQueries({ queryKey: keys.resellers.assignments() });
        refreshAll();
      } else {
        messageApi.error(msg.msg || t('somethingWentWrong'));
      }
    },
    [clientFor, messageApi, queryClient, refreshAll, t],
  );

  const rows = listQuery.data || [];
  const assignments = useMemo(() => assignmentsQuery.data || [], [assignmentsQuery.data]);
  const ownersByInbound = useMemo(() => {
    const map = new Map<number, number[]>();
    assignments.forEach((entry) =>
      entry.inboundIds.forEach((id) => {
        const list = map.get(id) || [];
        if (!list.includes(entry.resellerId)) {
          list.push(entry.resellerId);
        }
        map.set(id, list);
      }),
    );
    return map;
  }, [assignments]);
  const explicitEmails = useMemo(
    () => assignments.find((entry) => entry.resellerId === clientFor?.reseller.id)?.emails || [],
    [assignments, clientFor],
  );
  const assignableClientOptions = useMemo(() => {
    const assigned = new Set(
      assignments.flatMap((entry) => entry.emails || []).map((email) => email.trim().toLowerCase()),
    );
    return (clientsQuery.data || [])
      .filter((client) => !assigned.has(client.email.trim().toLowerCase()))
      .map((client) => ({ value: client.email, label: client.email }));
  }, [clientsQuery.data, assignments]);

  // The assignment map loads lazily when the form opens, so on the first edit
  // it is usually still empty when openEdit runs. Re-apply the owned set once
  // it arrives so the checkboxes always reflect the stored ownership.
  useEffect(() => {
    if (!formOpen || !editing) return;
    const owned = assignments.find((entry) => entry.resellerId === editing.reseller.id)?.inboundIds || [];
    form.setFieldsValue({ inboundIds: owned });
  }, [formOpen, editing, assignments, form]);

  const columns: ColumnsType<ResellerStat> = [
    {
      title: t('resellers.table.reseller'),
      key: 'reseller',
      render: (_value, stat) => (
        <Space orientation="vertical" size={0}>
          <Space>
            <ShopOutlined />
            <b>{stat.reseller.name || stat.reseller.username}</b>
            {!stat.reseller.enable && <Tag color="red">{t('disabled')}</Tag>}
            {stat.expired && <Tag color="orange">{t('resellers.expired')}</Tag>}
            {stat.overQuota && !stat.expired && <Tag color="orange">{t('resellers.overQuota')}</Tag>}
          </Space>
          <Typography.Text type="secondary">{stat.reseller.username}</Typography.Text>
        </Space>
      ),
    },
    {
      title: t('resellers.table.enable'),
      key: 'enable',
      width: 90,
      render: (_value, stat) => (
        <Switch
          checked={stat.reseller.enable}
          onChange={(checked) => toggleEnable(stat, checked)}
          size="small"
        />
      ),
    },
    {
      title: t('resellers.table.inbounds'),
      key: 'inbounds',
      width: 120,
      render: (_value, stat) => <span>{stat.inboundCount}</span>,
    },
    {
      title: t('resellers.table.clients'),
      key: 'clients',
      width: 120,
      render: (_value, stat) => <span>{quotaText(stat.clientCount, stat.reseller.clientLimit, t)}</span>,
    },
    {
      title: t('resellers.table.traffic'),
      key: 'traffic',
      width: 260,
      render: (_value, stat) => {
        const percent = stat.reseller.trafficLimit
          ? Math.min(100, Math.round((stat.allocatedTraffic / stat.reseller.trafficLimit) * 100))
          : 0;
        return (
          <Space orientation="vertical" size={2} style={{ width: '100%' }}>
            <Typography.Text>
              {SizeFormatter.sizeFormat(stat.allocatedTraffic)}
              {stat.reseller.trafficLimit
                ? ` / ${SizeFormatter.sizeFormat(stat.reseller.trafficLimit)}`
                : ` / ${t('resellers.unlimited')}`}
            </Typography.Text>
            <Progress
              percent={percent}
              size="small"
              showInfo={false}
              status={stat.overQuota ? 'exception' : 'normal'}
            />
            <Typography.Text type="secondary">
              {t('resellers.table.used')}: {SizeFormatter.sizeFormat(stat.usedTraffic)}
            </Typography.Text>
          </Space>
        );
      },
    },
    {
      title: t('resellers.table.balance'),
      key: 'balance',
      width: 150,
      render: (_value, stat) => (
        <Space orientation="vertical" size={0}>
          <Typography.Text type={(stat.balance || 0) < 0 ? 'danger' : undefined}>
            {formatMoney(stat.balance || 0, stat.currency)}
          </Typography.Text>
          <Typography.Text type="secondary">
            {t('resellers.table.cost')}: {formatMoney(stat.cost || 0, stat.currency)}
            {stat.reseller.pricePerGb ? ` · ${formatMoney(stat.reseller.pricePerGb, stat.currency)}/GB` : ''}
          </Typography.Text>
        </Space>
      ),
    },
    {
      title: t('resellers.table.actions'),
      key: 'actions',
      width: isMobile ? 90 : 285,
      render: (_value, stat) => (
        <Space size={1} wrap>
          <Tooltip title={t('resellers.report')}>
            <Button size="small" aria-label={t('resellers.report')} icon={<AccountBookOutlined />} onClick={() => setReportFor(stat)} />
          </Tooltip>
          <Tooltip title="Export reseller transfer">
            <Button
              size="small"
              aria-label="Export reseller transfer"
              icon={<DownloadOutlined />}
              loading={exportingTransferId === stat.reseller.id}
              onClick={() => exportResellerTransfer(stat)}
            />
          </Tooltip>
          <Tooltip title={t('resellers.assignClient')}>
            <Button
              size="small"
              aria-label={t('resellers.assignClient')}
              icon={<ExportOutlined />}
              onClick={() => {
                setClientFor(stat);
                clientForm.resetFields();
                clientForm.setFieldsValue({ resellerId: stat.reseller.id });
                assignmentsQuery.refetch();
              }}
            />
          </Tooltip>
          <Tooltip title={t('resellers.resetPassword')}>
            <Button
              size="small"
              icon={<KeyOutlined />}
              onClick={() => {
                setPasswordFor(stat);
                passwordForm.resetFields();
              }}
            />
          </Tooltip>
          <Tooltip title={t('resellers.adjustBalance')}>
            <Button
              size="small"
              icon={<WalletOutlined />}
              onClick={() => {
                setBalanceFor(stat);
                balanceForm.resetFields();
              }}
            />
          </Tooltip>
          <Tooltip title={t('edit')}>
            <Button size="small" icon={<EditOutlined />} onClick={() => openEdit(stat)} />
          </Tooltip>
          <Popconfirm
            title={t('resellers.deleteConfirm')}
            onConfirm={() => removeReseller(stat)}
            okText={t('confirm')}
            cancelText={t('cancel')}
          >
            <Button size="small" danger icon={<DeleteOutlined />} />
          </Popconfirm>
        </Space>
      ),
    },
  ];

  return (
    <ConfigProvider theme={antdThemeConfig}>
      {messageContextHolder}
      <Layout className={pageClass}>
        <AppSidebar />
        <Layout className="content-shell">
          <Layout.Content id="content-layout" className="content-area">
            <PageHeader
              eyebrow={t('menu.groupManage', 'Manage')}
              title={t('menu.resellers', 'Resellers')}
              subtitle={<span><strong>{rows.length}</strong> {t('resellers.total')}</span>}
              actions={(
                <>
                  <Segmented
                    value={view}
                    onChange={(value) => setView(value as 'manage' | 'overview')}
                    options={[
                      { label: t('resellers.manage'), value: 'manage' },
                      { label: t('resellers.overview'), value: 'overview' },
                    ]}
                  />
                  <Button icon={<CustomerServiceOutlined />} onClick={() => setTicketsOpen(true)}>
                    {!isMobile && (t('resellers.supportTickets') || 'Support Tickets')}
                  </Button>
                  <Button icon={<GiftOutlined />} onClick={() => setVouchersOpen(true)}>
                    {!isMobile && (t('resellers.vouchersTitle', 'Vouchers'))}
                  </Button>
                  <Button icon={<ReloadOutlined />} onClick={() => refreshAll()} loading={listQuery.isFetching}>
                    {!isMobile && t('refresh')}
                  </Button>
                  <Button icon={<ExportOutlined />} onClick={exportListCsv} loading={exportingList}>
                    {!isMobile && t('resellers.exportListCsv', 'Export list (CSV)')}
                  </Button>
                  <Button icon={<UploadOutlined />} onClick={() => setTransferOpen(true)}>
                    {!isMobile && 'Import reseller transfer'}
                  </Button>
                  <Button type="primary" icon={<PlusOutlined />} onClick={openCreate}>
                    {t('resellers.add')}
                  </Button>
                </>
              )}
            />

            {listQuery.isError && (
              <Alert type="error" showIcon message={t('somethingWentWrong')} style={{ marginBottom: 12 }} />
            )}
            {reconciliationWarnings.length > 0 && (
              <Alert
                type="warning"
                showIcon
                style={{ marginBottom: 12 }}
                message={t('resellers.reconciliationBanner', 'Traffic accounting needs administrator review')}
                description={
                  <Space direction="vertical" size={2}>
                    {reconciliationWarnings.map((warning) => (
                      <span key={warning}>{warning}</span>
                    ))}
                    <Button type="link" size="small" onClick={() => { const base = window.location.pathname.replace(/\/resellers\/?$/, ''); window.location.assign(`${base}/resellers/reconciliation`); }}>
                      {t('resellers.openReconciliation', 'Open reconciliation page')}
                    </Button>
                  </Space>
                }
              />
            )}
            {view === 'overview' ? (
              <div className="phoenix-rise phoenix-rise-2">
                <ResellersOverview stats={rows} loading={listQuery.isLoading} />
              </div>
            ) : (
              <Card className="phoenix-table-card phoenix-rise phoenix-rise-2">
                <Table<ResellerStat>
                  rowKey={(stat) => String(stat.reseller.id)}
                  size="middle"
                  loading={listQuery.isLoading}
                  columns={columns}
                  dataSource={rows}
                  pagination={rows.length > 20 ? { pageSize: 20 } : false}
                  scroll={{ x: 'max-content' }}
                  locale={{ emptyText: <Empty description={t('resellers.empty')} /> }}
                />
              </Card>
            )}

            <SupportTicketsModal
              open={ticketsOpen}
              mode="admin"
              onOpenChange={setTicketsOpen}
            />

            <VouchersModal
              open={vouchersOpen}
              onOpenChange={setVouchersOpen}
            />

            <ResellerTransferModal
              open={transferOpen}
              onOpenChange={setTransferOpen}
              onImported={refreshAll}
            />

            <Modal
              open={formOpen}
              title={editing ? t('resellers.edit') : t('resellers.add')}
              onCancel={() => setFormOpen(false)}
              onOk={submitForm}
              confirmLoading={submitting}
              okText={t('save')}
              cancelText={t('close')}
              destroyOnHidden
            >
              <Form form={form} layout="vertical">
                <Form.Item
                  name="username"
                  label={t('username')}
                  rules={[{ required: true, message: t('resellers.validation.username') }]}
                >
                  <Input autoComplete="off" />
                </Form.Item>
                <Form.Item
                  name="password"
                  label={t('password')}
                  rules={editing ? [] : [{ required: true, message: t('resellers.validation.password') }]}
                  extra={editing ? t('resellers.passwordKeepHint') : undefined}
                >
                  <Input.Password autoComplete="new-password" />
                </Form.Item>
                <Form.Item name="name" label={t('resellers.name')}>
                  <Input />
                </Form.Item>
                <Form.Item name="comment" label={t('resellers.comment')}>
                  <Input.TextArea rows={2} />
                </Form.Item>
                <Form.Item name="enable" label={t('resellers.table.enable')} valuePropName="checked">
                  <Switch />
                </Form.Item>
                <Row gutter={8}>
                  <Col xs={24} sm={12}>
                    <Form.Item name="trafficLimitGb" label={t('resellers.trafficLimit')} extra={t('resellers.zeroUnlimited')}>
                      <InputNumber min={0} step={10} style={{ width: '100%' }} addonAfter="GB" />
                    </Form.Item>
                  </Col>
                  <Col xs={24} sm={12}>
                    <Form.Item name="clientLimit" label={t('resellers.clientLimit')} extra={t('resellers.zeroUnlimited')}>
                      <InputNumber min={0} style={{ width: '100%' }} />
                    </Form.Item>
                  </Col>
                  <Col xs={24} sm={12}>
                    <Form.Item name="pricePerGb" label={`${t('resellers.pricePerGb')} (${currency}/GB)`} extra={t('resellers.pricePerGbHint')}>
                      <InputNumber min={0} step={currencyStep} precision={currencyDigits} style={{ width: '100%' }} />
                    </Form.Item>
                  </Col>
                </Row>
                <Form.Item name="inboundIds" label={t('resellers.inbounds')} extra={t('resellers.inboundsHint')}>
                  {inboundsQuery.isLoading ? (
                    <Spin size="small" />
                  ) : (
                    <Checkbox.Group style={{ width: '100%' }}>
                      <Space orientation="vertical" style={{ width: '100%' }}>
                        {(inboundsQuery.data || []).map((row) => {
                          const owners = ownersByInbound.get(row.id) || [];
                          return (
                            <Checkbox key={row.id} value={row.id}>
                              <Space size={4} wrap>
                                <span>{row.remark || `#${row.id}`}</span>
                                <Tag>{row.protocol}</Tag>
                                <Tag>:{row.port}</Tag>
                                {owners.map((owner) => {
                                  const ownerName = rows.find((r) => r.reseller.id === owner)?.reseller.name || `#${owner}`;
                                  return (
                                    <Tag key={owner} color={editing && owner === editing.reseller.id ? 'green' : 'blue'}>
                                      {ownerName}
                                    </Tag>
                                  );
                                })}
                              </Space>
                            </Checkbox>
                          );
                        })}
                        {(!inboundsQuery.data || inboundsQuery.data.length === 0) && (
                          <Typography.Text type="secondary">{t('resellers.emptyInbounds') || 'No inbounds'}</Typography.Text>
                        )}
                      </Space>
                    </Checkbox.Group>
                  )}
                </Form.Item>
              </Form>
            </Modal>

            <Modal
              open={clientFor !== null}
              title={`${t('resellers.assignClient')} — ${clientFor?.reseller.name || ''}`}
              onCancel={() => setClientFor(null)}
              onOk={submitAssignClient}
              okText={t('resellers.assign')}
              cancelText={t('close')}
            >
              <Form form={clientForm} layout="vertical">
                <Form.Item
                  name="emails"
                  label={t('pages.clients.email')}
                  rules={[{ required: true, type: 'array', min: 1, message: t('resellers.validation.email') }]}
                >
                  <Select
                    mode="multiple"
                    showSearch
                    allowClear
                    maxTagCount="responsive"
                    optionFilterProp="label"
                    loading={clientsQuery.isLoading}
                    options={assignableClientOptions}
                    placeholder={t('resellers.selectClients')}
                  />
                </Form.Item>
              </Form>
              <Typography.Paragraph type="secondary">{t('resellers.assignClientHint')}</Typography.Paragraph>
              <Table<{ email: string }>
                rowKey="email"
                size="small"
                dataSource={explicitEmails.map((email) => ({ email }))}
                pagination={false}
                locale={{ emptyText: <Empty description={t('resellers.noAssignedClients')} /> }}
                columns={[
                  { title: t('pages.clients.email'), dataIndex: 'email', key: 'email' },
                  {
                    title: '',
                    key: 'actions',
                    width: 90,
                    render: (_value, row) => (
                      <Button size="small" danger onClick={() => unassignClient(row.email)}>
                        {t('resellers.unassign')}
                      </Button>
                    ),
                  },
                ]}
              />
            </Modal>

            <Modal
              open={passwordFor !== null}
              title={`${t('resellers.resetPassword')} — ${passwordFor?.reseller.name || ''}`}
              onCancel={() => setPasswordFor(null)}
              onOk={submitPassword}
              okText={t('save')}
              cancelText={t('close')}
            >
              <Form form={passwordForm} layout="vertical">
                <Form.Item
                  name="password"
                  label={t('password')}
                  rules={[{ required: true, message: t('resellers.validation.password') }]}
                >
                  <Input.Password autoComplete="new-password" />
                </Form.Item>
              </Form>
            </Modal>

            <Modal
              open={balanceFor !== null}
              title={`${t('resellers.adjustBalance')} — ${balanceFor?.reseller.name || ''}`}
              onCancel={() => setBalanceFor(null)}
              onOk={submitBalance}
              okText={t('save')}
              cancelText={t('close')}
              destroyOnHidden
            >
              <Typography.Paragraph type="secondary">
                {t('resellers.adjustBalanceHint')}
              </Typography.Paragraph>
              <Typography.Paragraph>
                {t('resellers.balance')}: <b>{formatMoney(balanceFor?.reseller.deposit || 0, balanceFor?.currency)}</b>
              </Typography.Paragraph>
              <Form form={balanceForm} layout="vertical">
                <Form.Item
                  name="amount"
                  label={`${t('resellers.amount')} (${balanceFor?.currency || currency})`}
                  rules={[{ required: true, message: t('resellers.validation.amount') }]}
                >
                  <InputNumber style={{ width: '100%' }} step={currencyStep} precision={currencyDigits} />
                </Form.Item>
                <Form.Item name="comment" label={t('comment')}>
                  <Input />
                </Form.Item>
              </Form>
            </Modal>

            <Drawer
              open={reportFor !== null}
              onClose={() => setReportFor(null)}
              width={isMobile ? '100%' : 860}
              title={`${t('resellers.report')} — ${reportFor?.reseller.name || ''}`}
              extra={(
                <Button size="small" icon={<DownloadOutlined />} loading={exportingReport} onClick={exportReportCsv}>
                  {t('resellers.exportCsv', 'Export CSV')}
                </Button>
              )}
            >
              {reportQuery.isLoading ? null : reportQuery.data ? (
                <Space orientation="vertical" size={16} style={{ width: '100%' }}>
                  <Row gutter={[8, 8]}>
                    <Col xs={12} md={6}>
                      <Statistic
                        title={t('resellers.usedTraffic')}
                        value={SizeFormatter.sizeFormat(reportQuery.data.stat.usedTraffic)}
                      />
                    </Col>
                    <Col xs={12} md={6}>
                      <Statistic
                        title={t('resellers.allocatedTraffic')}
                        value={SizeFormatter.sizeFormat(reportQuery.data.stat.allocatedTraffic)}
                      />
                    </Col>
                    <Col xs={12} md={6}>
                      <Statistic title={t('resellers.table.inbounds')} value={reportQuery.data.stat.inboundCount} />
                    </Col>
                    <Col xs={12} md={6}>
                      <Statistic title={t('resellers.online')} value={reportQuery.data.stat.onlineCount} />
                    </Col>
                    <Col xs={12} md={6}>
                      <Statistic
                        title={t('resellers.table.cost')}
                        value={formatMoney(reportQuery.data.stat.cost || 0, reportQuery.data.stat.currency)}
                      />
                    </Col>
                    <Col xs={12} md={6}>
                      <Statistic
                        title={t('resellers.balance')}
                        value={formatMoney(reportQuery.data.stat.balance || 0, reportQuery.data.stat.currency)}
                        valueStyle={(reportQuery.data.stat.balance || 0) < 0 ? { color: '#cf1322' } : undefined}
                      />
                    </Col>
                  </Row>
                  {(reportQuery.data.stat.processingRenewals ?? 0) > 0 && (
                    <Alert type="warning" showIcon message={t('resellers.processingRenewalTitle', 'Client renewal is processing or needs reconciliation')}
                      description={<Space orientation="vertical"><span>{t('resellers.processingRenewalAdmin', 'A renewal may still be running. If interrupted, verify payment and client state before taking action; do not retry blindly.')}</span>{(reportQuery.data.renewalIssues ?? []).map((issue) => <span key={issue.orderId}>{issue.orderId} · {issue.targetRef} · {new Date(issue.createdAt).toLocaleString()}</span>)}</Space>} />
                  )}
                  {reportQuery.data.stat.hasUnlimitedClient && reportQuery.data.stat.reseller.trafficLimit > 0 && (
                    <Alert type="warning" showIcon message={t('resellers.unlimitedClientWarning', 'A client has unlimited traffic under a limited reseller. New allocations and renewals are blocked until an administrator resolves this.')} />
                  )}
                  {(reportQuery.data.stat.pendingCreations ?? 0) > 0 && (
                    <Alert
                      type="warning"
                      showIcon
                      message={t('resellers.pendingCreationTitle', 'Client operations need reconciliation')}
                      description={(
                        <Space orientation="vertical">
                          <span>{t('resellers.pendingCreationAdmin', 'Client operations are blocked until an administrator investigates. Do not blindly retry or remove the records.')}</span>
                          {(reportQuery.data.creationIssues ?? []).map((issue) => (
                            <span key={issue.id}>{issue.operation || 'single_create'} · {issue.email} · {new Date(issue.createdAt).toLocaleString()} · {issue.id}</span>
                          ))}
                        </Space>
                      )}
                    />
                  )}
                  <ResellerSalesSection resellerId={reportQuery.data.stat.reseller.id} />
                  <ResellerTrafficArchives rows={reportQuery.data.trafficArchives ?? []} />
                  <Descriptions size="small" bordered column={isMobile ? 1 : 2}>
                    <Descriptions.Item label={t('resellers.clientLimit')}>
                      {reportQuery.data.stat.clientCount} / {reportQuery.data.stat.reseller.clientLimit || t('resellers.unlimited')}
                    </Descriptions.Item>
                    <Descriptions.Item label={t('resellers.table.inbounds')}>
                      {reportQuery.data.stat.inboundCount}
                    </Descriptions.Item>
                    <Descriptions.Item label={t('resellers.online')}>{reportQuery.data.stat.onlineCount}</Descriptions.Item>
                    <Descriptions.Item label={t('resellers.expiry')}>
                      {reportQuery.data.stat.reseller.expiryTime
                        ? new Date(reportQuery.data.stat.reseller.expiryTime).toLocaleString()
                        : t('resellers.never')}
                    </Descriptions.Item>
                  </Descriptions>
                  <ResellerWalletChart transactions={reportQuery.data.transactions || []} currency={reportQuery.data.stat.currency || 'USD'} />
                  <Card size="small" title={t('resellers.clientsTitle')}>
                    <Table
                      rowKey="email"
                      size="small"
                      dataSource={reportQuery.data.clients}
                      pagination={{ pageSize: 10 }}
                      scroll={{ x: 'max-content' }}
                      columns={[
                        { title: t('pages.clients.email'), dataIndex: 'email', key: 'email' },
                        {
                          title: t('resellers.table.quota'),
                          key: 'quota',
                          render: (_v, row) => (row.totalBytes ? SizeFormatter.sizeFormat(row.totalBytes) : t('resellers.unlimited')),
                        },
                        {
                          title: t('resellers.table.used'),
                          key: 'used',
                          render: (_v, row) => SizeFormatter.sizeFormat(row.used),
                        },
                        {
                          title: t('resellers.owner'),
                          key: 'inbounds',
                          render: (_v, row) => row.inboundIds.map((id) => <Tag key={id}>#{id}</Tag>),
                        },
                      ]}
                    />
                  </Card>
                  <Card size="small" title={t('resellers.ledger')}>
                    <Table
                      rowKey="id"
                      size="small"
                      dataSource={reportQuery.data.transactions || []}
                      pagination={{ pageSize: 10 }}
                      locale={{ emptyText: <Empty description={t('resellers.noTransactions')} /> }}
                      columns={[
                        {
                          title: t('resellers.table.date'),
                          dataIndex: 'createdAt',
                          key: 'createdAt',
                          render: (v: number) => new Date(v).toLocaleString(),
                        },
                        {
                          title: t('resellers.txType'),
                          dataIndex: 'type',
                          key: 'type',
                          render: (v: string) => (
                            <Tag color={v === 'deposit' ? 'green' : 'orange'}>
                              {t(v === 'deposit' ? 'resellers.deposit' : 'resellers.withdraw')}
                            </Tag>
                          ),
                        },
                        {
                          title: t('resellers.amount'),
                          dataIndex: 'amount',
                          key: 'amount',
                          render: (v: number) => (
                            <Typography.Text type={v < 0 ? 'danger' : undefined}>{formatMoney(v, reportQuery.data?.stat.currency)}</Typography.Text>
                          ),
                        },
                        {
                          title: t('resellers.balance'),
                          dataIndex: 'balance',
                          key: 'balance',
                          render: (v: number) => formatMoney(v, reportQuery.data?.stat.currency),
                        },
                        { title: t('comment'), dataIndex: 'comment', key: 'comment' },
                      ]}
                    />
                  </Card>
                </Space>
              ) : null}
            </Drawer>
          </Layout.Content>
        </Layout>
      </Layout>
    </ConfigProvider>
  );
}
