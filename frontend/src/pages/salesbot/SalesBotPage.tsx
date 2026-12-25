import { useCallback, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  Alert,
  Button,
  Card,
  Col,
  ConfigProvider,
  Divider,
  Form,
  Input,
  InputNumber,
  Layout,
  Modal,
  Popconfirm,
  Row,
  Select,
  Space,
  Switch,
  Table,
  Tabs,
  Tag,
  Typography,
  message,
} from 'antd';
import type { TableColumnsType } from 'antd';
import {
  CheckOutlined,
  CloseOutlined,
  CopyOutlined,
  DeleteOutlined,
  PlusOutlined,
  ReloadOutlined,
  RobotOutlined,
  SaveOutlined,
} from '@ant-design/icons';

import AppSidebar from '@/layouts/AppSidebar';
import { PageHeader, StatStrip, type StatItem } from '@/components/ui';
import { useTheme } from '@/hooks/useTheme';
import { HttpUtil } from '@/utils';
import './SalesBotPage.css';

interface BotConfig {
  resellerId: number;
  enabled: boolean;
  botLanguage?: 'fa' | 'en' | 'ckb';
  botTokenSet: boolean;
  adminChatId: number;
  supportUsername: string;
  welcomeMessage: string;
  rulesMessage: string;
  footerMessage: string;
  cardPaymentInfo: string;
  cardNumber: string;
  cardHolderName: string;
  cardPaymentNote: string;
  targetInboundId: number;
  freeTrialEnabled: boolean;
  trialTrafficGb: number;
  trialDurationHours: number;
  trialDeviceLimit: number;
  referralBonusAmount: number;
  expiryWarnHours: number;
  trafficWarnPct: number;
  autoRenewEnabled: boolean;
  extraTrafficPricePerGb: number;
  extraDayPrice: number;
  forceJoinEnabled: boolean;
  forceJoinChannel: string;
  supportEnabled: boolean;
  baleEnabled: boolean;
  baleBotTokenSet: boolean;
  baleAdminChatId: number;
  paymentEnabled: boolean;
  paymentProvider: string;
  zarinpalEnabled: boolean;
  zarinpalMerchantIdSet: boolean;
  zarinpalSandbox: boolean;
  starsEnabled: boolean;
  cryptoEnabled: boolean;
  cryptoApiKeySet: boolean;
  cryptoIpnSecretSet: boolean;
}

interface SalesPlan {
  id: number;
  name: string;
  price: number;
  durationDays: number;
  trafficGb: number;
  deviceLimit: number;
  enabled: boolean;
}

interface DiscountCode {
  id: number;
  code: string;
  discountType: 'percent' | 'fixed';
  value: number;
  minOrderAmount: number;
  maxUses: number;
  usedCount: number;
  enabled: boolean;
}

interface SalesOrder {
  id: number;
  customerId: number;
  planId: number;
  type: string;
  amount: number;
  status: string;
  receiptRef: string;
  createdAt: number;
}

interface SalesCustomer {
  id: number;
  telegramUserId: number;
  username: string;
  walletBalance: number;
  trialClaimed: boolean;
  referralCode: string;
}

interface SalesBroadcast {
  id: number;
  message: string;
  status: string;
  sentCount: number;
  failedCount: number;
  totalTargets: number;
}

interface SalesTicket {
  id: number;
  customerId: number;
  subject: string;
  message: string;
  adminReply: string;
  status: string;
}

interface SalesStats {
  totalOrders: number;
  approvedOrders: number;
  approvedRevenue: number;
  activeCustomers: number;
  trialCount: number;
}

interface FinancialReport {
  dailyOrders: number;
  dailyRevenue: number;
  monthlyOrders: number;
  monthlyRevenue: number;
  totalOrders: number;
  totalRevenue: number;
}

interface WalletTx {
  id: number;
  customerId: number;
  delta: number;
  balanceAfter: number;
  reason: string;
  orderId: number;
}

function StatusTag({ ok, label }: { ok?: boolean; label?: string }) {
  const { t } = useTranslation();
  if (label) return <Tag color="gold">{label}</Tag>;
  return ok ? <Tag color="green">{t('salesbot.status.ready')}</Tag> : <Tag color="default">{t('salesbot.status.notSet')}</Tag>;
}

export default function SalesBotPage() {
  const { t } = useTranslation();
  const { antdThemeConfig, isDark, isUltra } = useTheme();
  const [messageApi, contextHolder] = message.useMessage();
  const [loading, setLoading] = useState(false);

  const [config, setConfig] = useState<BotConfig | null>(null);
  const [plans, setPlans] = useState<SalesPlan[]>([]);
  const [discounts, setDiscounts] = useState<DiscountCode[]>([]);
  const [orders, setOrders] = useState<SalesOrder[]>([]);
  const [customers, setCustomers] = useState<SalesCustomer[]>([]);
  const [broadcasts, setBroadcasts] = useState<SalesBroadcast[]>([]);
  const [tickets, setTickets] = useState<SalesTicket[]>([]);
  const [stats, setStats] = useState<SalesStats | null>(null);
  const [report, setReport] = useState<FinancialReport | null>(null);
  const [ledger, setLedger] = useState<WalletTx[]>([]);

  const [configForm] = Form.useForm();
  const [planForm] = Form.useForm();
  const [discountForm] = Form.useForm();
  const [broadcastForm] = Form.useForm();
  const [replyForm] = Form.useForm();

  const [planModalOpen, setPlanModalOpen] = useState(false);
  const [discountModalOpen, setDiscountModalOpen] = useState(false);
  const [broadcastModalOpen, setBroadcastModalOpen] = useState(false);
  const [replyTicketId, setReplyTicketId] = useState<number>(0);

  const origin = typeof window !== 'undefined' ? window.location.origin : '';
  const zarinpalWebhook = `${origin}/panel/api/salesbot/payments/webhook/zarinpal`;
  const cryptoWebhook = `${origin}/panel/api/salesbot/payments/webhook/crypto`;

  const copyText = (text: string) => {
    void navigator.clipboard?.writeText(text);
    messageApi.success(t('salesbot.toasts.linkCopied'));
  };

  const fetchAll = useCallback(async () => {
    setLoading(true);
    try {
      const [cfgRes, planRes, discRes, ordRes, custRes, bcRes, statRes, tkRes, repRes, ledRes] = await Promise.all([
        HttpUtil.get<BotConfig>('/panel/api/salesbot/config', undefined, { silent: true }),
        HttpUtil.get<SalesPlan[]>('/panel/api/salesbot/plans', undefined, { silent: true }),
        HttpUtil.get<DiscountCode[]>('/panel/api/salesbot/discounts', undefined, { silent: true }),
        HttpUtil.get<SalesOrder[]>('/panel/api/salesbot/orders', undefined, { silent: true }),
        HttpUtil.get<SalesCustomer[]>('/panel/api/salesbot/customers', undefined, { silent: true }),
        HttpUtil.get<SalesBroadcast[]>('/panel/api/salesbot/broadcasts', undefined, { silent: true }),
        HttpUtil.get<SalesStats>('/panel/api/salesbot/stats', undefined, { silent: true }),
        HttpUtil.get<SalesTicket[]>('/panel/api/salesbot/tickets', undefined, { silent: true }),
        HttpUtil.get<FinancialReport>('/panel/api/salesbot/reports/financial', undefined, { silent: true }),
        HttpUtil.get<{ items: WalletTx[] }>('/panel/api/salesbot/wallet/ledger', { page: 1, pageSize: 20 }, { silent: true }),
      ]);
      if (cfgRes.success && cfgRes.obj) {
        setConfig(cfgRes.obj);
        configForm.setFieldsValue({ botLanguage: 'fa', ...cfgRes.obj });
      }
      if (planRes.success && Array.isArray(planRes.obj)) setPlans(planRes.obj);
      if (discRes.success && Array.isArray(discRes.obj)) setDiscounts(discRes.obj);
      if (ordRes.success && Array.isArray(ordRes.obj)) setOrders(ordRes.obj);
      if (custRes.success && Array.isArray(custRes.obj)) setCustomers(custRes.obj);
      if (bcRes.success && Array.isArray(bcRes.obj)) setBroadcasts(bcRes.obj);
      if (statRes.success && statRes.obj) setStats(statRes.obj);
      if (tkRes.success && Array.isArray(tkRes.obj)) setTickets(tkRes.obj);
      if (repRes.success && repRes.obj) setReport(repRes.obj);
      if (ledRes.success && ledRes.obj && Array.isArray(ledRes.obj.items)) setLedger(ledRes.obj.items);
    } finally {
      setLoading(false);
    }
  }, [configForm]);

  useEffect(() => {
    void fetchAll();
  }, [fetchAll]);

  const handleSaveConfig = async (values: Record<string, unknown>) => {
    const res = await HttpUtil.post<BotConfig>('/panel/api/salesbot/config', values, { silent: true });
    if (res.success && res.obj) {
      setConfig(res.obj);
      configForm.setFieldsValue({
        ...res.obj,
        botToken: '',
        baleBotToken: '',
        zarinpalMerchantId: '',
        cryptoApiKey: '',
        cryptoIpnSecret: '',
      });
      messageApi.success(t('salesbot.toasts.configSaved'));
    } else {
      messageApi.error(res.msg || t('salesbot.toasts.configSaveFailed'));
    }
  };

  const handleCreatePlan = async (values: Record<string, unknown>) => {
    const res = await HttpUtil.post('/panel/api/salesbot/plans', values, { silent: true });
    if (res.success) {
      setPlanModalOpen(false);
      planForm.resetFields();
      messageApi.success(t('salesbot.toasts.planCreated'));
      void fetchAll();
    } else {
      messageApi.error(res.msg || t('salesbot.toasts.planCreateFailed'));
    }
  };

  const handleDeletePlan = async (id: number) => {
    const res = await HttpUtil.post(`/panel/api/salesbot/plans/${id}/del`, {}, { silent: true });
    if (res.success) {
      messageApi.success(t('salesbot.toasts.planDeleted'));
      void fetchAll();
    }
  };

  const handleCreateDiscount = async (values: Record<string, unknown>) => {
    const res = await HttpUtil.post('/panel/api/salesbot/discounts', values, { silent: true });
    if (res.success) {
      setDiscountModalOpen(false);
      discountForm.resetFields();
      messageApi.success(t('salesbot.toasts.discountCreated'));
      void fetchAll();
    } else {
      messageApi.error(res.msg || t('salesbot.toasts.discountCreateFailed'));
    }
  };

  const handleDeleteDiscount = async (id: number) => {
    const res = await HttpUtil.post(`/panel/api/salesbot/discounts/${id}/del`, {}, { silent: true });
    if (res.success) {
      messageApi.success(t('salesbot.toasts.discountDeleted'));
      void fetchAll();
    }
  };

  const handleOrderAction = async (id: number, action: 'approve' | 'reject') => {
    const res = await HttpUtil.post(`/panel/api/salesbot/orders/${id}/${action}`, {}, { silent: true });
    if (res.success) {
      messageApi.success(action === 'approve' ? t('salesbot.toasts.orderApproved') : t('salesbot.toasts.orderRejected'));
      void fetchAll();
    } else {
      messageApi.error(res.msg || t('salesbot.toasts.orderActionFailed'));
    }
  };

  const handleCreateBroadcast = async (values: Record<string, unknown>) => {
    const res = await HttpUtil.post('/panel/api/salesbot/broadcasts', values, { silent: true });
    if (res.success) {
      setBroadcastModalOpen(false);
      broadcastForm.resetFields();
      messageApi.success(t('salesbot.toasts.broadcastCreated'));
      void fetchAll();
    }
  };

  const handleCancelBroadcast = async (id: number) => {
    const res = await HttpUtil.post(`/panel/api/salesbot/broadcasts/${id}/cancel`, {}, { silent: true });
    if (res.success) {
      messageApi.success(t('salesbot.toasts.broadcastCancelled'));
      void fetchAll();
    }
  };

  const handleReplyTicket = async (values: { reply: string; close?: boolean }) => {
    if (!replyTicketId) return;
    const res = await HttpUtil.post(`/panel/api/salesbot/tickets/${replyTicketId}/reply`, values, { silent: true });
    if (res.success) {
      setReplyTicketId(0);
      replyForm.resetFields();
      messageApi.success(t('salesbot.toasts.ticketReplied'));
      void fetchAll();
    } else {
      messageApi.error(res.msg || t('salesbot.toasts.ticketReplyFailed'));
    }
  };

  const statItems: StatItem[] = [
    { key: 'orders', label: t('salesbot.stats.totalOrders'), value: (stats?.totalOrders ?? 0).toLocaleString() },
    { key: 'approved', label: t('salesbot.stats.approvedOrders'), value: (stats?.approvedOrders ?? 0).toLocaleString(), tone: 'success' },
    { key: 'revenue', label: t('salesbot.stats.revenue'), value: (stats?.approvedRevenue ?? 0).toLocaleString() },
    { key: 'daily', label: t('salesbot.stats.dailyRevenue'), value: (report?.dailyRevenue ?? 0).toLocaleString(), tone: 'primary' },
    { key: 'customers', label: t('salesbot.stats.customers'), value: (stats?.activeCustomers ?? 0).toLocaleString() },
    { key: 'trials', label: t('salesbot.stats.trials'), value: (stats?.trialCount ?? 0).toLocaleString() },
  ];

  const planCols: TableColumnsType<SalesPlan> = [
    { title: t('salesbot.tables.planName'), dataIndex: 'name', key: 'name' },
    { title: t('salesbot.tables.price'), dataIndex: 'price', key: 'price', render: (v: number) => v.toLocaleString() },
    { title: t('salesbot.tables.durationDays'), dataIndex: 'durationDays', key: 'durationDays' },
    { title: t('salesbot.tables.trafficGb'), dataIndex: 'trafficGb', key: 'trafficGb' },
    { title: t('salesbot.tables.deviceLimit'), dataIndex: 'deviceLimit', key: 'deviceLimit' },
    {
      title: t('salesbot.tables.status'),
      dataIndex: 'enabled',
      key: 'enabled',
      render: (v: boolean) => <Tag color={v ? 'green' : 'default'}>{v ? t('salesbot.status.active') : t('salesbot.status.inactive')}</Tag>,
    },
    {
      title: t('salesbot.tables.actions'),
      key: 'actions',
      render: (_: unknown, row: SalesPlan) => (
        <Popconfirm title={t('salesbot.confirm.deletePlan')} onConfirm={() => void handleDeletePlan(row.id)}>
          <Button size="small" danger icon={<DeleteOutlined />} />
        </Popconfirm>
      ),
    },
  ];

  const discountCols: TableColumnsType<DiscountCode> = [
    { title: t('salesbot.tables.code'), dataIndex: 'code', key: 'code' },
    { title: t('salesbot.tables.type'), dataIndex: 'discountType', key: 'discountType', render: (v: string) => (v === 'percent' ? t('salesbot.tables.percent') : t('salesbot.tables.fixed')) },
    { title: t('salesbot.tables.value'), dataIndex: 'value', key: 'value' },
    { title: t('salesbot.tables.uses'), key: 'uses', render: (_: unknown, row: DiscountCode) => `${row.usedCount}${row.maxUses > 0 ? ` / ${row.maxUses}` : ''}` },
    { title: t('salesbot.tables.status'), dataIndex: 'enabled', key: 'enabled', render: (v: boolean) => <Tag color={v ? 'green' : 'default'}>{v ? t('salesbot.status.active') : t('salesbot.status.inactive')}</Tag> },
    {
      title: t('salesbot.tables.actions'),
      key: 'actions',
      render: (_: unknown, row: DiscountCode) => (
        <Popconfirm title={t('salesbot.confirm.deleteDiscount')} onConfirm={() => void handleDeleteDiscount(row.id)}>
          <Button size="small" danger icon={<DeleteOutlined />} />
        </Popconfirm>
      ),
    },
  ];

  const orderCols: TableColumnsType<SalesOrder> = [
    { title: t('salesbot.tables.recordId'), dataIndex: 'id', key: 'id' },
    { title: t('salesbot.tables.customer'), dataIndex: 'customerId', key: 'customerId' },
    { title: t('salesbot.tables.type'), dataIndex: 'type', key: 'type' },
    { title: t('salesbot.tables.amount'), dataIndex: 'amount', key: 'amount', render: (v: number) => v.toLocaleString() },
    { title: t('salesbot.tables.status'), dataIndex: 'status', key: 'status', render: (v: string) => <Tag color={v === 'approved' ? 'green' : v === 'rejected' ? 'red' : 'gold'}>{v}</Tag> },
    { title: t('salesbot.tables.receiptRef'), dataIndex: 'receiptRef', key: 'receiptRef' },
    {
      title: t('salesbot.tables.actions'),
      key: 'actions',
      render: (_: unknown, row: SalesOrder) =>
        row.status === 'pending_payment' || row.status === 'pending_review' ? (
          <Space>
            <Button size="small" type="primary" icon={<CheckOutlined />} onClick={() => void handleOrderAction(row.id, 'approve')}>{t('salesbot.actions.approve')}</Button>
            <Button size="small" danger icon={<CloseOutlined />} onClick={() => void handleOrderAction(row.id, 'reject')}>{t('salesbot.actions.reject')}</Button>
          </Space>
        ) : null,
    },
  ];

  const customerCols: TableColumnsType<SalesCustomer> = [
    { title: t('salesbot.tables.recordId'), dataIndex: 'id', key: 'id' },
    { title: t('salesbot.tables.telegramId'), dataIndex: 'telegramUserId', key: 'telegramUserId' },
    { title: t('salesbot.tables.username'), dataIndex: 'username', key: 'username' },
    { title: t('salesbot.tables.walletBalance'), dataIndex: 'walletBalance', key: 'walletBalance', render: (v: number) => v.toLocaleString() },
    { title: t('salesbot.tables.referralCode'), dataIndex: 'referralCode', key: 'referralCode' },
    { title: t('salesbot.tables.freeTrial'), dataIndex: 'trialClaimed', key: 'trialClaimed', render: (v: boolean) => <Tag color={v ? 'blue' : 'default'}>{v ? t('salesbot.status.claimed') : t('salesbot.status.available')}</Tag> },
  ];

  const broadcastCols: TableColumnsType<SalesBroadcast> = [
    { title: t('salesbot.tables.recordId'), dataIndex: 'id', key: 'id' },
    { title: t('salesbot.tables.message'), dataIndex: 'message', key: 'message', ellipsis: true },
    { title: t('salesbot.tables.status'), dataIndex: 'status', key: 'status', render: (v: string) => <Tag>{v}</Tag> },
    { title: t('salesbot.tables.progress'), key: 'progress', render: (_: unknown, row: SalesBroadcast) => `${row.sentCount} / ${row.totalTargets} (${t('salesbot.tables.failed')}: ${row.failedCount})` },
    {
      title: t('salesbot.tables.actions'),
      key: 'actions',
      render: (_: unknown, row: SalesBroadcast) =>
        row.status === 'draft' || row.status === 'scheduled' || row.status === 'sending' ? (
          <Button size="small" danger onClick={() => void handleCancelBroadcast(row.id)}>{t('salesbot.actions.cancel')}</Button>
        ) : null,
    },
  ];

  const ticketCols: TableColumnsType<SalesTicket> = [
    { title: t('salesbot.tables.recordId'), dataIndex: 'id', key: 'id' },
    { title: t('salesbot.tables.customer'), dataIndex: 'customerId', key: 'customerId' },
    { title: t('salesbot.tables.subject'), dataIndex: 'subject', key: 'subject' },
    { title: t('salesbot.tables.userMessage'), dataIndex: 'message', key: 'message', ellipsis: true },
    { title: t('salesbot.tables.adminReply'), dataIndex: 'adminReply', key: 'adminReply', ellipsis: true },
    { title: t('salesbot.tables.status'), dataIndex: 'status', key: 'status', render: (v: string) => <Tag color={v === 'answered' ? 'green' : v === 'closed' ? 'default' : 'gold'}>{v}</Tag> },
    {
      title: t('salesbot.tables.actions'),
      key: 'actions',
      render: (_: unknown, row: SalesTicket) => (
        <Button size="small" onClick={() => { setReplyTicketId(row.id); replyForm.setFieldsValue({ reply: row.adminReply || '', close: false }); }}>
          {t('salesbot.actions.reply')}
        </Button>
      ),
    },
  ];

  const ledgerCols: TableColumnsType<WalletTx> = [
    { title: t('salesbot.tables.recordId'), dataIndex: 'id', key: 'id' },
    { title: t('salesbot.tables.customer'), dataIndex: 'customerId', key: 'customerId' },
    { title: t('salesbot.tables.delta'), dataIndex: 'delta', key: 'delta', render: (v: number) => <Tag color={v >= 0 ? 'green' : 'red'}>{v.toLocaleString()}</Tag> },
    { title: t('salesbot.tables.balanceAfter'), dataIndex: 'balanceAfter', key: 'balanceAfter', render: (v: number) => v.toLocaleString() },
    { title: t('salesbot.tables.reason'), dataIndex: 'reason', key: 'reason' },
  ];

  const emptyLocale = {
    emptyText: (
      <div className="phoenix-empty">
        <RobotOutlined />
        <div>{t('salesbot.tables.empty')}</div>
      </div>
    ),
  };

  const saveBtn = (
    <Button type="primary" htmlType="submit" icon={<SaveOutlined />} style={{ marginTop: 8 }}>
      {t('salesbot.saveBtn')}
    </Button>
  );

  return (
    <ConfigProvider theme={antdThemeConfig}>
      {contextHolder}
      <Layout className={`salesbot-page${isDark ? ' is-dark' : ''}${isUltra ? ' is-ultra' : ''}`}>
        <AppSidebar />
        <Layout className="content-shell">
          <Layout.Content id="content-layout" className="content-area">
            <PageHeader
              eyebrow={t('salesbot.eyebrow')}
              title={<Space><RobotOutlined /><span>{t('salesbot.title')}</span></Space>}
              subtitle={t('salesbot.subtitle')}
              actions={<Button icon={<ReloadOutlined />} loading={loading} onClick={() => void fetchAll()}>{t('salesbot.refresh')}</Button>}
            />
            <StatStrip items={statItems} className="salesbot-stats" />
            <Card className="salesbot-card" style={{ marginTop: 16 }}>
              <Form form={configForm} layout="vertical" onFinish={(v) => void handleSaveConfig(v)}>
                <Tabs
                  className="salesbot-tabs"
                  type="line"
                  tabBarGutter={8}
                  items={[
                    {
                      key: 'connection',
                      label: t('salesbot.tabs.connection'),
                      children: (
                        <>
                          <Alert
                            type="info"
                            showIcon
                            style={{ marginBottom: 16 }}
                            message={t('salesbot.connection.securityNote')}
                          />
                          <Row gutter={16}>
                            <Col xs={24} md={8}>
                              <Form.Item name="enabled" label={t('salesbot.connection.enableTelegram')} valuePropName="checked" extra={t('salesbot.connection.enableTelegramExtra')}>
                                <Switch />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={8}>
                              <Form.Item name="baleEnabled" label={t('salesbot.connection.enableBale')} valuePropName="checked" extra={t('salesbot.connection.enableBaleExtra')}>
                                <Switch />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={8}>
                              <Form.Item name="botLanguage" label={t('salesbot.connection.botLanguage')} extra={t('salesbot.connection.botLanguageExtra')}>
                                <Select
                                  options={[
                                    { value: 'fa', label: t('salesbot.connection.langFa') },
                                    { value: 'ckb', label: t('salesbot.connection.langCkb') },
                                    { value: 'en', label: t('salesbot.connection.langEn') },
                                  ]}
                                />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={12}>
                              <Form.Item
                                name="botToken"
                                label={<Space><span>{t('salesbot.connection.botToken')}</span><StatusTag ok={config?.botTokenSet} /></Space>}
                                extra={t('salesbot.connection.botTokenExtra')}
                              >
                                <Input.Password className="phoenix-ltr" dir="ltr" placeholder={t('salesbot.connection.botTokenPlaceholder')} />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={12}>
                              <Form.Item
                                name="baleBotToken"
                                label={<Space><span>{t('salesbot.connection.baleBotToken')}</span><StatusTag ok={config?.baleBotTokenSet} /></Space>}
                                extra={t('salesbot.connection.baleBotTokenExtra')}
                              >
                                <Input.Password dir="ltr" placeholder={t('salesbot.connection.leaveBlank')} />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={8}>
                              <Form.Item name="adminChatId" label={t('salesbot.connection.adminChatId')} extra={t('salesbot.connection.adminChatIdExtra')}>
                                <InputNumber style={{ width: '100%' }} placeholder={t('salesbot.connection.adminChatIdPlaceholder')} />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={8}>
                              <Form.Item name="baleAdminChatId" label={t('salesbot.connection.baleAdminChatId')} extra={t('salesbot.connection.baleAdminChatIdExtra')}>
                                <InputNumber style={{ width: '100%' }} placeholder={t('salesbot.connection.baleAdminChatIdPlaceholder')} />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={8}>
                              <Form.Item name="supportUsername" label={t('salesbot.connection.supportUsername')} extra={t('salesbot.connection.supportUsernameExtra')}>
                                <Input dir="ltr" className="phoenix-ltr" placeholder="@support" />
                              </Form.Item>
                            </Col>
                          </Row>
                          {saveBtn}
                        </>
                      ),
                    },
                    {
                      key: 'payments',
                      label: t('salesbot.tabs.payments'),
                      children: (
                        <>
                          <Divider titlePlacement="start">{t('salesbot.payments.zarinpalDivider')}</Divider>
                          <Row gutter={16}>
                            <Col xs={24} md={8}>
                              <Form.Item name="zarinpalEnabled" label={t('salesbot.payments.zarinpalEnabled')} valuePropName="checked" extra={t('salesbot.payments.zarinpalEnabledExtra')}>
                                <Switch />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={8}>
                              <Form.Item
                                name="zarinpalSandbox"
                                label={<Space><span>{t('salesbot.payments.zarinpalSandbox')}</span>{config?.zarinpalSandbox && <StatusTag label={t('salesbot.status.sandbox')} />}</Space>}
                                valuePropName="checked"
                                extra={t('salesbot.payments.zarinpalSandboxExtra')}
                              >
                                <Switch />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={8}>
                              <Form.Item
                                name="zarinpalMerchantId"
                                label={<Space><span>{t('salesbot.payments.zarinpalMerchantId')}</span><StatusTag ok={config?.zarinpalMerchantIdSet} /></Space>}
                                extra={t('salesbot.payments.zarinpalMerchantIdExtra')}
                              >
                                <Input.Password dir="ltr" placeholder={t('salesbot.connection.leaveBlank')} />
                              </Form.Item>
                            </Col>
                            <Col xs={24}>
                              <div className="salesbot-webhook-field">
                                <Typography.Text type="secondary">{t('salesbot.payments.zarinpalWebhook')}</Typography.Text>
                                <Input
                                  readOnly
                                  dir="ltr"
                                  className="salesbot-webhook-input phoenix-ltr"
                                  value={zarinpalWebhook}
                                  addonAfter={<CopyOutlined onClick={() => copyText(zarinpalWebhook)} />}
                                />
                              </div>
                            </Col>
                          </Row>

                          <Divider titlePlacement="start">{t('salesbot.payments.starsCryptoDivider')}</Divider>
                          <Row gutter={16}>
                            <Col xs={24} md={8}>
                              <Form.Item name="starsEnabled" label={t('salesbot.payments.starsEnabled')} valuePropName="checked" extra={t('salesbot.payments.starsEnabledExtra')}>
                                <Switch />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={8}>
                              <Form.Item name="cryptoEnabled" label={t('salesbot.payments.cryptoEnabled')} valuePropName="checked" extra={t('salesbot.payments.cryptoEnabledExtra')}>
                                <Switch />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={8}>
                              <Form.Item name="paymentEnabled" label={t('salesbot.payments.paymentEnabled')} valuePropName="checked" extra={t('salesbot.payments.paymentEnabledExtra')}>
                                <Switch />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={12}>
                              <Form.Item
                                name="cryptoApiKey"
                                label={<Space><span>{t('salesbot.payments.cryptoApiKey')}</span><StatusTag ok={config?.cryptoApiKeySet} /></Space>}
                                extra={t('salesbot.payments.cryptoApiKeyExtra')}
                              >
                                <Input.Password dir="ltr" placeholder={t('salesbot.connection.leaveBlank')} />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={12}>
                              <Form.Item
                                name="cryptoIpnSecret"
                                label={<Space><span>{t('salesbot.payments.cryptoIpnSecret')}</span><StatusTag ok={config?.cryptoIpnSecretSet} /></Space>}
                                extra={t('salesbot.payments.cryptoIpnSecretExtra')}
                              >
                                <Input.Password dir="ltr" placeholder={t('salesbot.connection.leaveBlank')} />
                              </Form.Item>
                            </Col>
                            <Col xs={24}>
                              <div className="salesbot-webhook-field">
                                <Typography.Text type="secondary">{t('salesbot.payments.cryptoWebhook')}</Typography.Text>
                                <Input
                                  readOnly
                                  dir="ltr"
                                  className="salesbot-webhook-input phoenix-ltr"
                                  value={cryptoWebhook}
                                  addonAfter={<CopyOutlined onClick={() => copyText(cryptoWebhook)} />}
                                />
                              </div>
                            </Col>
                          </Row>

                          <Divider titlePlacement="start">{t('salesbot.payments.cardDivider')}</Divider>
                          <Row gutter={16}>
                            <Col xs={24} md={8}>
                              <Form.Item name="cardNumber" label={t('salesbot.payments.cardNumber')} extra={t('salesbot.payments.cardNumberExtra')}>
                                <Input dir="ltr" className="phoenix-ltr" placeholder="6037-9971-...." />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={8}>
                              <Form.Item name="cardHolderName" label={t('salesbot.payments.cardHolderName')} extra={t('salesbot.payments.cardHolderNameExtra')}>
                                <Input placeholder={t('salesbot.payments.cardHolderPlaceholder')} />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={8}>
                              <Form.Item name="cardPaymentNote" label={t('salesbot.payments.cardPaymentNote')} extra={t('salesbot.payments.cardPaymentNoteExtra')}>
                                <Input placeholder={t('salesbot.payments.cardPaymentNotePlaceholder')} />
                              </Form.Item>
                            </Col>
                          </Row>
                          {saveBtn}
                        </>
                      ),
                    },
                    {
                      key: 'renewals',
                      label: t('salesbot.tabs.renewals'),
                      children: (
                        <>
                          <Row gutter={16}>
                            <Col xs={24} md={8}>
                              <Form.Item name="freeTrialEnabled" label={t('salesbot.renewals.freeTrialEnabled')} valuePropName="checked" extra={t('salesbot.renewals.freeTrialEnabledExtra')}>
                                <Switch />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={8}>
                              <Form.Item name="autoRenewEnabled" label={t('salesbot.renewals.autoRenewEnabled')} valuePropName="checked" extra={t('salesbot.renewals.autoRenewEnabledExtra')}>
                                <Switch />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={8}>
                              <Form.Item name="trialTrafficGb" label={t('salesbot.renewals.trialTrafficGb')} extra={t('salesbot.renewals.trialTrafficGbExtra')}>
                                <InputNumber min={1} style={{ width: '100%' }} />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={8}>
                              <Form.Item name="trialDurationHours" label={t('salesbot.renewals.trialDurationHours')} extra={t('salesbot.renewals.trialDurationHoursExtra')}>
                                <InputNumber min={1} style={{ width: '100%' }} />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={8}>
                              <Form.Item name="expiryWarnHours" label={t('salesbot.renewals.expiryWarnHours')} extra={t('salesbot.renewals.expiryWarnHoursExtra')}>
                                <InputNumber min={1} style={{ width: '100%' }} />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={8}>
                              <Form.Item name="trafficWarnPct" label={t('salesbot.renewals.trafficWarnPct')} extra={t('salesbot.renewals.trafficWarnPctExtra')}>
                                <InputNumber min={1} max={100} style={{ width: '100%' }} />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={12}>
                              <Form.Item name="extraTrafficPricePerGb" label={t('salesbot.renewals.extraTrafficPricePerGb')} extra={t('salesbot.renewals.extraTrafficPricePerGbExtra')}>
                                <InputNumber min={0} style={{ width: '100%' }} />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={12}>
                              <Form.Item name="extraDayPrice" label={t('salesbot.renewals.extraDayPrice')} extra={t('salesbot.renewals.extraDayPriceExtra')}>
                                <InputNumber min={0} style={{ width: '100%' }} />
                              </Form.Item>
                            </Col>
                          </Row>
                          {saveBtn}
                        </>
                      ),
                    },
                    {
                      key: 'templates',
                      label: t('salesbot.tabs.templates'),
                      children: (
                        <>
                          <Row gutter={16}>
                            <Col xs={24} md={8}>
                              <Form.Item name="forceJoinEnabled" label={t('salesbot.templates.forceJoinEnabled')} valuePropName="checked" extra={t('salesbot.templates.forceJoinEnabledExtra')}>
                                <Switch />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={8}>
                              <Form.Item name="forceJoinChannel" label={t('salesbot.templates.forceJoinChannel')} extra={t('salesbot.templates.forceJoinChannelExtra')}>
                                <Input dir="ltr" className="phoenix-ltr" placeholder="@my_channel" />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={8}>
                              <Form.Item name="referralBonusAmount" label={t('salesbot.templates.referralBonusAmount')} extra={t('salesbot.templates.referralBonusAmountExtra')}>
                                <InputNumber min={0} style={{ width: '100%' }} />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={8}>
                              <Form.Item name="supportEnabled" label={t('salesbot.templates.supportEnabled')} valuePropName="checked" extra={t('salesbot.templates.supportEnabledExtra')}>
                                <Switch />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={12}>
                              <Form.Item name="welcomeMessage" label={t('salesbot.templates.welcomeMessage')} extra={t('salesbot.templates.welcomeMessageExtra')}>
                                <Input.TextArea rows={3} placeholder={t('salesbot.templates.welcomePlaceholder')} />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={12}>
                              <Form.Item name="rulesMessage" label={t('salesbot.templates.rulesMessage')} extra={t('salesbot.templates.rulesMessageExtra')}>
                                <Input.TextArea rows={3} placeholder={t('salesbot.templates.rulesPlaceholder')} />
                              </Form.Item>
                            </Col>
                            <Col xs={24}>
                              <Form.Item name="footerMessage" label={t('salesbot.templates.footerMessage')} extra={t('salesbot.templates.footerMessageExtra')}>
                                <Input placeholder={t('salesbot.templates.footerPlaceholder')} />
                              </Form.Item>
                            </Col>
                          </Row>
                          {saveBtn}
                        </>
                      ),
                    },
                    {
                      key: 'plans',
                      label: t('salesbot.tabs.plans', { count: plans.length }),
                      children: (
                        <>
                          <Button type="primary" icon={<PlusOutlined />} style={{ marginBottom: 12 }} onClick={() => setPlanModalOpen(true)}>{t('salesbot.actions.newPlan')}</Button>
                          <Table rowKey="id" columns={planCols} dataSource={plans} locale={emptyLocale} scroll={{ x: 'max-content' }} pagination={{ pageSize: 10 }} />
                        </>
                      ),
                    },
                    {
                      key: 'discounts',
                      label: t('salesbot.tabs.discounts', { count: discounts.length }),
                      children: (
                        <>
                          <Button type="primary" icon={<PlusOutlined />} style={{ marginBottom: 12 }} onClick={() => setDiscountModalOpen(true)}>{t('salesbot.actions.newDiscount')}</Button>
                          <Table rowKey="id" columns={discountCols} dataSource={discounts} locale={emptyLocale} scroll={{ x: 'max-content' }} pagination={{ pageSize: 10 }} />
                        </>
                      ),
                    },
                    {
                      key: 'orders',
                      label: t('salesbot.tabs.orders', { count: orders.length }),
                      children: <Table rowKey="id" columns={orderCols} dataSource={orders} locale={emptyLocale} scroll={{ x: 'max-content' }} pagination={{ pageSize: 10 }} />,
                    },
                    {
                      key: 'customers',
                      label: t('salesbot.tabs.customers', { count: customers.length }),
                      children: <Table rowKey="id" columns={customerCols} dataSource={customers} locale={emptyLocale} scroll={{ x: 'max-content' }} pagination={{ pageSize: 10 }} />,
                    },
                    {
                      key: 'broadcasts',
                      label: t('salesbot.tabs.broadcasts', { count: broadcasts.length }),
                      children: (
                        <>
                          <Button type="primary" icon={<PlusOutlined />} style={{ marginBottom: 12 }} onClick={() => setBroadcastModalOpen(true)}>{t('salesbot.actions.newBroadcast')}</Button>
                          <Table rowKey="id" columns={broadcastCols} dataSource={broadcasts} locale={emptyLocale} scroll={{ x: 'max-content' }} pagination={{ pageSize: 10 }} />
                        </>
                      ),
                    },
                    {
                      key: 'support_reports',
                      label: t('salesbot.tabs.supportReports', { count: tickets.length }),
                      children: (
                        <>
                          <Divider titlePlacement="start">{t('salesbot.reports.financialDivider')}</Divider>
                          <Typography.Paragraph>
                            {t('salesbot.reports.summary', {
                              dailyRevenue: (report?.dailyRevenue ?? 0).toLocaleString(),
                              dailyOrders: report?.dailyOrders ?? 0,
                              monthlyRevenue: (report?.monthlyRevenue ?? 0).toLocaleString(),
                              monthlyOrders: report?.monthlyOrders ?? 0,
                              totalRevenue: (report?.totalRevenue ?? 0).toLocaleString(),
                            })}
                          </Typography.Paragraph>
                          <Divider titlePlacement="start">{t('salesbot.reports.ticketsDivider')}</Divider>
                          <Table rowKey="id" columns={ticketCols} dataSource={tickets} locale={emptyLocale} scroll={{ x: 'max-content' }} pagination={{ pageSize: 5 }} />
                          <Divider titlePlacement="start">{t('salesbot.reports.ledgerDivider')}</Divider>
                          <Table rowKey="id" columns={ledgerCols} dataSource={ledger} locale={emptyLocale} scroll={{ x: 'max-content' }} pagination={{ pageSize: 10 }} />
                        </>
                      ),
                    },
                  ]}
                />
              </Form>
            </Card>
          </Layout.Content>
        </Layout>
      </Layout>

      <Modal title={t('salesbot.modals.newPlanTitle')} open={planModalOpen} onCancel={() => setPlanModalOpen(false)} onOk={() => planForm.submit()}>
        <Form form={planForm} layout="vertical" initialValues={{ enabled: true, durationDays: 30, trafficGb: 50, deviceLimit: 1 }} onFinish={(v) => void handleCreatePlan(v)}>
          <Form.Item name="name" label={t('salesbot.tables.planName')} rules={[{ required: true }]}><Input /></Form.Item>
          <Form.Item name="price" label={t('salesbot.tables.price')} rules={[{ required: true }]}><InputNumber min={0} style={{ width: '100%' }} /></Form.Item>
          <Form.Item name="durationDays" label={t('salesbot.tables.durationDays')}><InputNumber min={1} style={{ width: '100%' }} /></Form.Item>
          <Form.Item name="trafficGb" label={t('salesbot.tables.trafficGb')}><InputNumber min={0} style={{ width: '100%' }} /></Form.Item>
          <Form.Item name="deviceLimit" label={t('salesbot.tables.deviceLimit')}><InputNumber min={0} style={{ width: '100%' }} /></Form.Item>
          <Form.Item name="enabled" label={t('salesbot.modals.enabled')} valuePropName="checked"><Switch /></Form.Item>
        </Form>
      </Modal>

      <Modal title={t('salesbot.modals.newDiscountTitle')} open={discountModalOpen} onCancel={() => setDiscountModalOpen(false)} onOk={() => discountForm.submit()}>
        <Form form={discountForm} layout="vertical" initialValues={{ discountType: 'percent', enabled: true, maxUses: 0, minOrderAmount: 0 }} onFinish={(v) => void handleCreateDiscount(v)}>
          <Form.Item name="code" label={t('salesbot.tables.code')} rules={[{ required: true }]}><Input dir="ltr" /></Form.Item>
          <Form.Item name="discountType" label={t('salesbot.tables.type')} rules={[{ required: true }]}>
            <Select options={[{ value: 'percent', label: t('salesbot.tables.percent') }, { value: 'fixed', label: t('salesbot.tables.fixed') }]} />
          </Form.Item>
          <Form.Item name="value" label={t('salesbot.tables.value')} rules={[{ required: true }]}><InputNumber min={0} style={{ width: '100%' }} /></Form.Item>
          <Form.Item name="minOrderAmount" label={t('salesbot.modals.minOrderAmount')}><InputNumber min={0} style={{ width: '100%' }} /></Form.Item>
          <Form.Item name="maxUses" label={t('salesbot.modals.maxUses')}><InputNumber min={0} style={{ width: '100%' }} /></Form.Item>
          <Form.Item name="enabled" label={t('salesbot.modals.enabled')} valuePropName="checked"><Switch /></Form.Item>
        </Form>
      </Modal>

      <Modal title={t('salesbot.modals.newBroadcastTitle')} open={broadcastModalOpen} onCancel={() => setBroadcastModalOpen(false)} onOk={() => broadcastForm.submit()}>
        <Form form={broadcastForm} layout="vertical" onFinish={(v) => void handleCreateBroadcast(v)}>
          <Form.Item name="message" label={t('salesbot.tables.message')} rules={[{ required: true }]}><Input.TextArea rows={4} /></Form.Item>
          <Form.Item name="scheduledAt" label={t('salesbot.modals.scheduledAt')}><InputNumber min={0} style={{ width: '100%' }} /></Form.Item>
        </Form>
      </Modal>

      <Modal title={t('salesbot.modals.replyTicketTitle')} open={replyTicketId > 0} onCancel={() => setReplyTicketId(0)} onOk={() => replyForm.submit()}>
        <Form form={replyForm} layout="vertical" onFinish={(v) => void handleReplyTicket(v)}>
          <Form.Item name="reply" label={t('salesbot.tables.adminReply')} rules={[{ required: true }]}><Input.TextArea rows={4} /></Form.Item>
          <Form.Item name="close" label={t('salesbot.modals.closeAfterReply')} valuePropName="checked"><Switch /></Form.Item>
        </Form>
      </Modal>
    </ConfigProvider>
  );
}
