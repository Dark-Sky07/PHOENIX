import { useCallback, useEffect, useState } from 'react';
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

interface BotConfig {
  resellerId: number;
  enabled: boolean;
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
  if (label) return <Tag color="gold">{label}</Tag>;
  return ok ? <Tag color="green">آماده</Tag> : <Tag color="default">تنظیم نشده</Tag>;
}

export default function SalesBotPage() {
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
    messageApi.success('لینک کپی شد');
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
        configForm.setFieldsValue(cfgRes.obj);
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
      messageApi.success('تنظیمات با موفقیت ذخیره شد');
    } else {
      messageApi.error(res.msg || 'ذخیره تنظیمات ناموفق بود');
    }
  };

  const handleCreatePlan = async (values: Record<string, unknown>) => {
    const res = await HttpUtil.post('/panel/api/salesbot/plans', values, { silent: true });
    if (res.success) {
      setPlanModalOpen(false);
      planForm.resetFields();
      messageApi.success('پلن ایجاد شد');
      void fetchAll();
    } else {
      messageApi.error(res.msg || 'خطا در ایجاد پلن');
    }
  };

  const handleDeletePlan = async (id: number) => {
    const res = await HttpUtil.post(`/panel/api/salesbot/plans/${id}/del`, {}, { silent: true });
    if (res.success) {
      messageApi.success('پلن حذف شد');
      void fetchAll();
    }
  };

  const handleCreateDiscount = async (values: Record<string, unknown>) => {
    const res = await HttpUtil.post('/panel/api/salesbot/discounts', values, { silent: true });
    if (res.success) {
      setDiscountModalOpen(false);
      discountForm.resetFields();
      messageApi.success('کد تخفیف ایجاد شد');
      void fetchAll();
    } else {
      messageApi.error(res.msg || 'خطا در ایجاد کد تخفیف');
    }
  };

  const handleDeleteDiscount = async (id: number) => {
    const res = await HttpUtil.post(`/panel/api/salesbot/discounts/${id}/del`, {}, { silent: true });
    if (res.success) {
      messageApi.success('کد تخفیف حذف شد');
      void fetchAll();
    }
  };

  const handleOrderAction = async (id: number, action: 'approve' | 'reject') => {
    const res = await HttpUtil.post(`/panel/api/salesbot/orders/${id}/${action}`, {}, { silent: true });
    if (res.success) {
      messageApi.success(action === 'approve' ? 'سفارش تایید شد' : 'سفارش رد شد');
      void fetchAll();
    } else {
      messageApi.error(res.msg || 'خطا در تغییر وضعیت سفارش');
    }
  };

  const handleCreateBroadcast = async (values: Record<string, unknown>) => {
    const res = await HttpUtil.post('/panel/api/salesbot/broadcasts', values, { silent: true });
    if (res.success) {
      setBroadcastModalOpen(false);
      broadcastForm.resetFields();
      messageApi.success('پیام همگانی ثبت شد');
      void fetchAll();
    }
  };

  const handleCancelBroadcast = async (id: number) => {
    const res = await HttpUtil.post(`/panel/api/salesbot/broadcasts/${id}/cancel`, {}, { silent: true });
    if (res.success) {
      messageApi.success('پیام همگانی لغو شد');
      void fetchAll();
    }
  };

  const handleReplyTicket = async (values: { reply: string; close?: boolean }) => {
    if (!replyTicketId) return;
    const res = await HttpUtil.post(`/panel/api/salesbot/tickets/${replyTicketId}/reply`, values, { silent: true });
    if (res.success) {
      setReplyTicketId(0);
      replyForm.resetFields();
      messageApi.success('پاسخ تیکت ارسال شد');
      void fetchAll();
    } else {
      messageApi.error(res.msg || 'خطا در ارسال پاسخ');
    }
  };

  const statItems: StatItem[] = [
    { key: 'orders', label: 'کل سفارش‌ها', value: stats?.totalOrders ?? 0 },
    { key: 'approved', label: 'تایید شده', value: stats?.approvedOrders ?? 0, tone: 'success' },
    { key: 'revenue', label: 'درآمد کل', value: (stats?.approvedRevenue ?? 0).toLocaleString() },
    { key: 'daily', label: 'فروش ۲۴ ساعت', value: (report?.dailyRevenue ?? 0).toLocaleString(), tone: 'primary' },
    { key: 'customers', label: 'مشتریان', value: stats?.activeCustomers ?? 0 },
    { key: 'trials', label: 'تست رایگان', value: stats?.trialCount ?? 0 },
  ];

  const planCols: TableColumnsType<SalesPlan> = [
    { title: 'نام پلن', dataIndex: 'name', key: 'name' },
    { title: 'قیمت', dataIndex: 'price', key: 'price', render: (v: number) => v.toLocaleString() },
    { title: 'مدت (روز)', dataIndex: 'durationDays', key: 'durationDays' },
    { title: 'حجم (GB)', dataIndex: 'trafficGb', key: 'trafficGb' },
    { title: 'کاربر همزمان', dataIndex: 'deviceLimit', key: 'deviceLimit' },
    {
      title: 'وضعیت',
      dataIndex: 'enabled',
      key: 'enabled',
      render: (v: boolean) => <Tag color={v ? 'green' : 'default'}>{v ? 'فعال' : 'غیرفعال'}</Tag>,
    },
    {
      title: 'عملیات',
      key: 'actions',
      render: (_: unknown, row: SalesPlan) => (
        <Popconfirm title="این پلن حذف شود؟" onConfirm={() => void handleDeletePlan(row.id)}>
          <Button size="small" danger icon={<DeleteOutlined />} />
        </Popconfirm>
      ),
    },
  ];

  const discountCols: TableColumnsType<DiscountCode> = [
    { title: 'کد', dataIndex: 'code', key: 'code' },
    { title: 'نوع', dataIndex: 'discountType', key: 'discountType', render: (v: string) => (v === 'percent' ? 'درصدی' : 'مبلغ ثابت') },
    { title: 'مقدار', dataIndex: 'value', key: 'value' },
    { title: 'استفاده', key: 'uses', render: (_: unknown, row: DiscountCode) => `${row.usedCount}${row.maxUses > 0 ? ` / ${row.maxUses}` : ''}` },
    { title: 'وضعیت', dataIndex: 'enabled', key: 'enabled', render: (v: boolean) => <Tag color={v ? 'green' : 'default'}>{v ? 'فعال' : 'غیرفعال'}</Tag> },
    {
      title: 'عملیات',
      key: 'actions',
      render: (_: unknown, row: DiscountCode) => (
        <Popconfirm title="این کد تخفیف حذف شود؟" onConfirm={() => void handleDeleteDiscount(row.id)}>
          <Button size="small" danger icon={<DeleteOutlined />} />
        </Popconfirm>
      ),
    },
  ];

  const orderCols: TableColumnsType<SalesOrder> = [
    { title: 'شناسه', dataIndex: 'id', key: 'id' },
    { title: 'مشتری', dataIndex: 'customerId', key: 'customerId' },
    { title: 'نوع', dataIndex: 'type', key: 'type' },
    { title: 'مبلغ', dataIndex: 'amount', key: 'amount', render: (v: number) => v.toLocaleString() },
    { title: 'وضعیت', dataIndex: 'status', key: 'status', render: (v: string) => <Tag color={v === 'approved' ? 'green' : v === 'rejected' ? 'red' : 'gold'}>{v}</Tag> },
    { title: 'رسید / ارجاع', dataIndex: 'receiptRef', key: 'receiptRef' },
    {
      title: 'اقدام',
      key: 'actions',
      render: (_: unknown, row: SalesOrder) =>
        row.status === 'pending_payment' || row.status === 'pending_review' ? (
          <Space>
            <Button size="small" type="primary" icon={<CheckOutlined />} onClick={() => void handleOrderAction(row.id, 'approve')}>تایید</Button>
            <Button size="small" danger icon={<CloseOutlined />} onClick={() => void handleOrderAction(row.id, 'reject')}>رد</Button>
          </Space>
        ) : null,
    },
  ];

  const customerCols: TableColumnsType<SalesCustomer> = [
    { title: 'شناسه', dataIndex: 'id', key: 'id' },
    { title: 'آیدی تلگرام/بله', dataIndex: 'telegramUserId', key: 'telegramUserId' },
    { title: 'نام کاربری', dataIndex: 'username', key: 'username' },
    { title: 'موجودی کیف پول', dataIndex: 'walletBalance', key: 'walletBalance', render: (v: number) => v.toLocaleString() },
    { title: 'کد معرف', dataIndex: 'referralCode', key: 'referralCode' },
    { title: 'تست رایگان', dataIndex: 'trialClaimed', key: 'trialClaimed', render: (v: boolean) => <Tag color={v ? 'blue' : 'default'}>{v ? 'دریافت کرده' : 'آزاد'}</Tag> },
  ];

  const broadcastCols: TableColumnsType<SalesBroadcast> = [
    { title: 'شناسه', dataIndex: 'id', key: 'id' },
    { title: 'متن پیام', dataIndex: 'message', key: 'message', ellipsis: true },
    { title: 'وضعیت', dataIndex: 'status', key: 'status', render: (v: string) => <Tag>{v}</Tag> },
    { title: 'ارسال', key: 'progress', render: (_: unknown, row: SalesBroadcast) => `${row.sentCount} / ${row.totalTargets} (خطا: ${row.failedCount})` },
    {
      title: 'اقدام',
      key: 'actions',
      render: (_: unknown, row: SalesBroadcast) =>
        row.status === 'draft' || row.status === 'scheduled' || row.status === 'sending' ? (
          <Button size="small" danger onClick={() => void handleCancelBroadcast(row.id)}>لغو</Button>
        ) : null,
    },
  ];

  const ticketCols: TableColumnsType<SalesTicket> = [
    { title: 'شناسه', dataIndex: 'id', key: 'id' },
    { title: 'مشتری', dataIndex: 'customerId', key: 'customerId' },
    { title: 'موضوع', dataIndex: 'subject', key: 'subject' },
    { title: 'پیام کاربر', dataIndex: 'message', key: 'message', ellipsis: true },
    { title: 'پاسخ مدیر', dataIndex: 'adminReply', key: 'adminReply', ellipsis: true },
    { title: 'وضعیت', dataIndex: 'status', key: 'status', render: (v: string) => <Tag color={v === 'answered' ? 'green' : v === 'closed' ? 'default' : 'gold'}>{v}</Tag> },
    {
      title: 'اقدام',
      key: 'actions',
      render: (_: unknown, row: SalesTicket) => (
        <Button size="small" onClick={() => { setReplyTicketId(row.id); replyForm.setFieldsValue({ reply: row.adminReply || '', close: false }); }}>
          پاسخ
        </Button>
      ),
    },
  ];

  const ledgerCols: TableColumnsType<WalletTx> = [
    { title: 'شناسه', dataIndex: 'id', key: 'id' },
    { title: 'مشتری', dataIndex: 'customerId', key: 'customerId' },
    { title: 'تغییر مبلغ', dataIndex: 'delta', key: 'delta', render: (v: number) => <Tag color={v >= 0 ? 'green' : 'red'}>{v.toLocaleString()}</Tag> },
    { title: 'موجودی بعد', dataIndex: 'balanceAfter', key: 'balanceAfter', render: (v: number) => v.toLocaleString() },
    { title: 'توضیح', dataIndex: 'reason', key: 'reason' },
  ];

  const saveBtn = (
    <Button type="primary" htmlType="submit" icon={<SaveOutlined />} style={{ marginTop: 8 }}>
      ذخیره تنظیمات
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
              eyebrow="RESELLER SALES BOT"
              title={<Space><RobotOutlined /><span>مدیریت ربات فروش</span></Space>}
              subtitle="تنظیم ساده ربات تلگرام و بله، روش‌های پرداخت، هشدار تمدید، پیام‌ها، سفارش‌ها و گزارش مالی — همه گزینه‌ها به صورت اختیاری و امن ذخیره می‌شوند."
              actions={<Button icon={<ReloadOutlined />} loading={loading} onClick={() => void fetchAll()}>بروزرسانی</Button>}
            />
            <StatStrip items={statItems} />
            <Card style={{ marginTop: 16 }}>
              <Form form={configForm} layout="vertical" onFinish={(v) => void handleSaveConfig(v)}>
                <Tabs
                  tabBarGutter={16}
                  items={[
                    {
                      key: 'connection',
                      label: 'اتصال ربات',
                      children: (
                        <>
                          <Alert
                            type="info"
                            showIcon
                            style={{ marginBottom: 16 }}
                            message="تمام توکن‌ها و کلیدهای حساس قبل از ذخیره به صورت رمزگذاری‌شده نگه داری می‌شوند و هرگز در صفحه نمایش داده نمی‌شوند."
                          />
                          <Row gutter={16}>
                            <Col xs={24} md={12}>
                              <Form.Item name="enabled" label="فعال‌سازی ربات تلگرام" valuePropName="checked" extra="با روشن کردن این گزینه، ربات تلگرام شما شروع به پاسخ‌گویی به مشتریان می‌کند.">
                                <Switch />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={12}>
                              <Form.Item name="baleEnabled" label="فعال‌سازی آینه ربات بله" valuePropName="checked" extra="در صورت تمایل، مشتریان داخل پیام‌رسان بله هم از همان پلن‌ها و کیف پول استفاده می‌کنند.">
                                <Switch />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={12}>
                              <Form.Item
                                name="botToken"
                                label={<Space><span>توکن ربات تلگرام</span><StatusTag ok={config?.botTokenSet} /></Space>}
                                extra="توکنی که از BotFather گرفته‌اید. برای تغییر ندادن مقدار قبلی، خالی بگذارید."
                              >
                                <Input.Password placeholder="مثال: 123456:ABC-DEF..." />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={12}>
                              <Form.Item
                                name="baleBotToken"
                                label={<Space><span>توکن ربات بله</span><StatusTag ok={config?.baleBotTokenSet} /></Space>}
                                extra="توکن دریافتی از BotFather بله. برای حفظ توکن قبلی، این کادر را خالی بگذارید."
                              >
                                <Input.Password placeholder="خالی = بدون تغییر" />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={8}>
                              <Form.Item name="adminChatId" label="آیدی عددی مدیر (تلگرام)" extra="اعلان سفارش‌ها و رسیدهای جدید به این آیدی ارسال می‌شود.">
                                <InputNumber style={{ width: '100%' }} placeholder="مثال: 123456789" />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={8}>
                              <Form.Item name="baleAdminChatId" label="آیدی عددی مدیر (بله)" extra="در صورت فعال بودن بله، اعلان‌ها به این چت ارسال می‌شوند.">
                                <InputNumber style={{ width: '100%' }} placeholder="مثال: 987654321" />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={8}>
                              <Form.Item name="supportUsername" label="آیدی پشتیبانی" extra="نام کاربری اکانت پشتیبانی که به خریدار نمایش داده می‌شود.">
                                <Input placeholder="@support" />
                              </Form.Item>
                            </Col>
                          </Row>
                          {saveBtn}
                        </>
                      ),
                    },
                    {
                      key: 'payments',
                      label: 'روش‌های پرداخت',
                      children: (
                        <>
                          <Divider titlePlacement="start">درگاه زرین‌پال (Zarinpal v4)</Divider>
                          <Row gutter={16}>
                            <Col xs={24} md={8}>
                              <Form.Item name="zarinpalEnabled" label="فعال‌سازی زرین‌پال" valuePropName="checked" extra="پرداخت آنلاین ریالی با لینک مستقیم.">
                                <Switch />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={8}>
                              <Form.Item
                                name="zarinpalSandbox"
                                label={<Space><span>حالت آزمایشی (Sandbox)</span>{config?.zarinpalSandbox && <StatusTag label="آزمایشی" />}</Space>}
                                valuePropName="checked"
                                extra="برای تست قبل از فروش واقعی روشن کنید؛ در فروش واقعی خاموش باشد."
                              >
                                <Switch />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={8}>
                              <Form.Item
                                name="zarinpalMerchantId"
                                label={<Space><span>مرچنت کد زرین‌پال</span><StatusTag ok={config?.zarinpalMerchantIdSet} /></Space>}
                                extra="کد ۳۶ کاراکتری درگاه زرین‌پال (رمزگذاری‌شده ذخیره می‌شود)."
                              >
                                <Input.Password placeholder="خالی = بدون تغییر" />
                              </Form.Item>
                            </Col>
                            <Col xs={24}>
                              <Typography.Text type="secondary">لینک وب‌هوک زرین‌پال: </Typography.Text>
                              <Input readOnly dir="ltr" value={zarinpalWebhook} style={{ maxWidth: 520, fontFamily: 'var(--font-mono)' }} addonAfter={<CopyOutlined onClick={() => copyText(zarinpalWebhook)} />} />
                            </Col>
                          </Row>

                          <Divider titlePlacement="start">استارز تلگرام و ارز دیجیتال (Crypto)</Divider>
                          <Row gutter={16}>
                            <Col xs={24} md={8}>
                              <Form.Item name="starsEnabled" label="پرداخت با Telegram Stars (XTR)" valuePropName="checked" extra="پرداخت سریع داخل خود تلگرام بدون نیاز به درگاه بانکی.">
                                <Switch />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={8}>
                              <Form.Item name="cryptoEnabled" label="فعال‌سازی پرداخت کریپتو (NOWPayments)" valuePropName="checked" extra="دریافت پرداخت دلاری/رمزارز با تایید خودکار.">
                                <Switch />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={8}>
                              <Form.Item name="paymentEnabled" label="فعال‌سازی کلی درگاه پرداخت" valuePropName="checked" extra="کلید اصلی نمایش درگاه‌های آنلاین در ربات.">
                                <Switch />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={12}>
                              <Form.Item
                                name="cryptoApiKey"
                                label={<Space><span>کلید API کریپتو</span><StatusTag ok={config?.cryptoApiKeySet} /></Space>}
                                extra="کلید دریافتی از پنل NOWPayments (خالی = بدون تغییر)."
                              >
                                <Input.Password placeholder="خالی = بدون تغییر" />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={12}>
                              <Form.Item
                                name="cryptoIpnSecret"
                                label={<Space><span>کلید IPN / Webhook کریپتو</span><StatusTag ok={config?.cryptoIpnSecretSet} /></Space>}
                                extra="برای بررسی امن امضای پیام‌های پرداخت (HMAC-SHA512)."
                              >
                                <Input.Password placeholder="خالی = بدون تغییر" />
                              </Form.Item>
                            </Col>
                            <Col xs={24}>
                              <Typography.Text type="secondary">لینک وب‌هوک کریپتو: </Typography.Text>
                              <Input readOnly dir="ltr" value={cryptoWebhook} style={{ maxWidth: 520, fontFamily: 'var(--font-mono)' }} addonAfter={<CopyOutlined onClick={() => copyText(cryptoWebhook)} />} />
                            </Col>
                          </Row>

                          <Divider titlePlacement="start">کارت‌به‌کارت (تایید دستی با رسید)</Divider>
                          <Row gutter={16}>
                            <Col xs={24} md={8}>
                              <Form.Item name="cardNumber" label="شماره کارت بانکی" extra="شماره کارت ۱۶ رقمی که به خریدار نمایش داده می‌شود.">
                                <Input placeholder="6037-9971-...." />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={8}>
                              <Form.Item name="cardHolderName" label="نام صاحب حساب" extra="نامی که خریدار هنگام انتقال کارت‌به‌کارت ببیند.">
                                <Input placeholder="نام و نام خانوادگی" />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={8}>
                              <Form.Item name="cardPaymentNote" label="توضیح کوتاه پرداخت" extra="مثلاً: پس از واریز عکس یا کد پیگیری رسید را ارسال کنید.">
                                <Input placeholder="رسید را همینجا ارسال کنید" />
                              </Form.Item>
                            </Col>
                          </Row>
                          {saveBtn}
                        </>
                      ),
                    },
                    {
                      key: 'renewals',
                      label: 'تمدید و هشدارها',
                      children: (
                        <>
                          <Row gutter={16}>
                            <Col xs={24} md={8}>
                              <Form.Item name="freeTrialEnabled" label="اکانت تست رایگان" valuePropName="checked" extra="هر کاربر فقط یک‌بار می‌تواند تست رایگان بگیرد.">
                                <Switch />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={8}>
                              <Form.Item name="autoRenewEnabled" label="تمدید خودکار از کیف پول" valuePropName="checked" extra="اگر موجودی کاربر کافی باشد، پیش از انقضا تمدید می‌شود.">
                                <Switch />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={8}>
                              <Form.Item name="trialTrafficGb" label="حجم تست (گیگابایت)" extra="مقدار حجم مجاز اکانت تست.">
                                <InputNumber min={1} style={{ width: '100%' }} />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={8}>
                              <Form.Item name="trialDurationHours" label="مدت تست (ساعت)" extra="مثلاً ۲۴ برای یک روز کامل.">
                                <InputNumber min={1} style={{ width: '100%' }} />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={8}>
                              <Form.Item name="expiryWarnHours" label="هشدار انقضا (ساعت قبل)" extra="چند ساعت قبل از تمام شدن اشتراک به کاربر یادآوری شود.">
                                <InputNumber min={1} style={{ width: '100%' }} />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={8}>
                              <Form.Item name="trafficWarnPct" label="هشدار مصرف حجم (درصد)" extra="مثلاً ۸۰ یعنی با مصرف ۸۰٪ حجم هشدار ارسال شود.">
                                <InputNumber min={1} max={100} style={{ width: '100%' }} />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={12}>
                              <Form.Item name="extraTrafficPricePerGb" label="قیمت هر گیگابایت حجم اضافه" extra="برای خرید حجم اضافه توسط مشتری (۰ = غیرفعال).">
                                <InputNumber min={0} style={{ width: '100%' }} />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={12}>
                              <Form.Item name="extraDayPrice" label="قیمت هر روز زمان اضافه" extra="برای افزایش مدت اشتراک توسط مشتری (۰ = غیرفعال).">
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
                      label: 'عضویت اجباری و متن‌ها',
                      children: (
                        <>
                          <Row gutter={16}>
                            <Col xs={24} md={8}>
                              <Form.Item name="forceJoinEnabled" label="عضویت اجباری کانال" valuePropName="checked" extra="قبل از خرید یا تست رایگان، عضویت کاربر در کانال بررسی می‌شود.">
                                <Switch />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={8}>
                              <Form.Item name="forceJoinChannel" label="آیدی کانال" extra="مثال: @my_channel (ربات باید ادمین کانال باشد).">
                                <Input placeholder="@my_channel" />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={8}>
                              <Form.Item name="referralBonusAmount" label="پاداش دعوت دوستان" extra="مبلغ هدیه برای اولین خرید دوست دعوت‌شده (۰ = غیرفعال).">
                                <InputNumber min={0} style={{ width: '100%' }} />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={8}>
                              <Form.Item name="supportEnabled" label="سیستم تیکت پشتیبانی" valuePropName="checked" extra="امکان ارسال پیام مستقیم مشتری به پنل شما.">
                                <Switch />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={12}>
                              <Form.Item name="welcomeMessage" label="پیام خوش‌آمدگویی" extra="متنی که کاربر پس از زدن دکمه Start می‌بیند.">
                                <Input.TextArea rows={3} placeholder="به ربات فروش خوش آمدید..." />
                              </Form.Item>
                            </Col>
                            <Col xs={24} md={12}>
                              <Form.Item name="rulesMessage" label="متن قوانین و راهنما" extra="توضیحات استفاده و قوانین برای خریداران.">
                                <Input.TextArea rows={3} placeholder="لطفاً قوانین استفاده را رعایت کنید..." />
                              </Form.Item>
                            </Col>
                            <Col xs={24}>
                              <Form.Item name="footerMessage" label="پاورقی پیام‌ها (Footer)" extra="متن کوتاهی که زیر پیام‌های ربات اضافه می‌شود.">
                                <Input placeholder="پشتیبانی سریع و آنلاین" />
                              </Form.Item>
                            </Col>
                          </Row>
                          {saveBtn}
                        </>
                      ),
                    },
                    {
                      key: 'plans',
                      label: `پلن‌ها (${plans.length})`,
                      children: (
                        <>
                          <Button type="primary" icon={<PlusOutlined />} style={{ marginBottom: 12 }} onClick={() => setPlanModalOpen(true)}>پلن جدید</Button>
                          <Table rowKey="id" columns={planCols} dataSource={plans} scroll={{ x: 'max-content' }} pagination={{ pageSize: 10 }} />
                        </>
                      ),
                    },
                    {
                      key: 'discounts',
                      label: `کدهای تخفیف (${discounts.length})`,
                      children: (
                        <>
                          <Button type="primary" icon={<PlusOutlined />} style={{ marginBottom: 12 }} onClick={() => setDiscountModalOpen(true)}>کد تخفیف جدید</Button>
                          <Table rowKey="id" columns={discountCols} dataSource={discounts} scroll={{ x: 'max-content' }} pagination={{ pageSize: 10 }} />
                        </>
                      ),
                    },
                    {
                      key: 'orders',
                      label: `سفارش‌ها (${orders.length})`,
                      children: <Table rowKey="id" columns={orderCols} dataSource={orders} scroll={{ x: 'max-content' }} pagination={{ pageSize: 10 }} />,
                    },
                    {
                      key: 'customers',
                      label: `مشتریان (${customers.length})`,
                      children: <Table rowKey="id" columns={customerCols} dataSource={customers} scroll={{ x: 'max-content' }} pagination={{ pageSize: 10 }} />,
                    },
                    {
                      key: 'broadcasts',
                      label: `پیام همگانی (${broadcasts.length})`,
                      children: (
                        <>
                          <Button type="primary" icon={<PlusOutlined />} style={{ marginBottom: 12 }} onClick={() => setBroadcastModalOpen(true)}>ارسال پیام همگانی</Button>
                          <Table rowKey="id" columns={broadcastCols} dataSource={broadcasts} scroll={{ x: 'max-content' }} pagination={{ pageSize: 10 }} />
                        </>
                      ),
                    },
                    {
                      key: 'support_reports',
                      label: `پشتیبانی و گزارش مالی (${tickets.length})`,
                      children: (
                        <>
                          <Divider titlePlacement="start">گزارش مالی</Divider>
                          <Typography.Paragraph>
                            فروش ۲۴ ساعت اخیر: {(report?.dailyRevenue ?? 0).toLocaleString()} ({report?.dailyOrders ?? 0} سفارش) ·
                            فروش ۳۰ روز اخیر: {(report?.monthlyRevenue ?? 0).toLocaleString()} ({report?.monthlyOrders ?? 0} سفارش) ·
                            کل فروش تاییدشده: {(report?.totalRevenue ?? 0).toLocaleString()}
                          </Typography.Paragraph>
                          <Divider titlePlacement="start">تیکت‌های پشتیبانی</Divider>
                          <Table rowKey="id" columns={ticketCols} dataSource={tickets} scroll={{ x: 'max-content' }} pagination={{ pageSize: 5 }} />
                          <Divider titlePlacement="start">تاریخچه کیف پول (۲۰ تراکنش اخیر)</Divider>
                          <Table rowKey="id" columns={ledgerCols} dataSource={ledger} scroll={{ x: 'max-content' }} pagination={{ pageSize: 10 }} />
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

      <Modal title="پلن فروش جدید" open={planModalOpen} onCancel={() => setPlanModalOpen(false)} onOk={() => planForm.submit()}>
        <Form form={planForm} layout="vertical" initialValues={{ enabled: true, durationDays: 30, trafficGb: 50, deviceLimit: 1 }} onFinish={(v) => void handleCreatePlan(v)}>
          <Form.Item name="name" label="نام پلن" rules={[{ required: true }]}><Input /></Form.Item>
          <Form.Item name="price" label="قیمت" rules={[{ required: true }]}><InputNumber min={0} style={{ width: '100%' }} /></Form.Item>
          <Form.Item name="durationDays" label="مدت (روز)"><InputNumber min={1} style={{ width: '100%' }} /></Form.Item>
          <Form.Item name="trafficGb" label="حجم (GB)"><InputNumber min={0} style={{ width: '100%' }} /></Form.Item>
          <Form.Item name="deviceLimit" label="محدودیت دستگاه"><InputNumber min={0} style={{ width: '100%' }} /></Form.Item>
          <Form.Item name="enabled" label="فعال" valuePropName="checked"><Switch /></Form.Item>
        </Form>
      </Modal>

      <Modal title="کد تخفیف جدید" open={discountModalOpen} onCancel={() => setDiscountModalOpen(false)} onOk={() => discountForm.submit()}>
        <Form form={discountForm} layout="vertical" initialValues={{ discountType: 'percent', enabled: true, maxUses: 0, minOrderAmount: 0 }} onFinish={(v) => void handleCreateDiscount(v)}>
          <Form.Item name="code" label="کد" rules={[{ required: true }]}><Input /></Form.Item>
          <Form.Item name="discountType" label="نوع" rules={[{ required: true }]}>
            <Select options={[{ value: 'percent', label: 'درصدی' }, { value: 'fixed', label: 'مبلغ ثابت' }]} />
          </Form.Item>
          <Form.Item name="value" label="مقدار" rules={[{ required: true }]}><InputNumber min={0} style={{ width: '100%' }} /></Form.Item>
          <Form.Item name="minOrderAmount" label="حداقل مبلغ سفارش"><InputNumber min={0} style={{ width: '100%' }} /></Form.Item>
          <Form.Item name="maxUses" label="سقف استفاده (۰ = نامحدود)"><InputNumber min={0} style={{ width: '100%' }} /></Form.Item>
          <Form.Item name="enabled" label="فعال" valuePropName="checked"><Switch /></Form.Item>
        </Form>
      </Modal>

      <Modal title="پیام همگانی جدید" open={broadcastModalOpen} onCancel={() => setBroadcastModalOpen(false)} onOk={() => broadcastForm.submit()}>
        <Form form={broadcastForm} layout="vertical" onFinish={(v) => void handleCreateBroadcast(v)}>
          <Form.Item name="message" label="متن پیام" rules={[{ required: true }]}><Input.TextArea rows={4} /></Form.Item>
          <Form.Item name="scheduledAt" label="زمان‌بندی (Unix ms، صفر = پیش‌نویس)"><InputNumber min={0} style={{ width: '100%' }} /></Form.Item>
        </Form>
      </Modal>

      <Modal title="پاسخ به تیکت پشتیبانی" open={replyTicketId > 0} onCancel={() => setReplyTicketId(0)} onOk={() => replyForm.submit()}>
        <Form form={replyForm} layout="vertical" onFinish={(v) => void handleReplyTicket(v)}>
          <Form.Item name="reply" label="پاسخ مدیر" rules={[{ required: true }]}><Input.TextArea rows={4} /></Form.Item>
          <Form.Item name="close" label="بستن تیکت بعد از پاسخ" valuePropName="checked"><Switch /></Form.Item>
        </Form>
      </Modal>
    </ConfigProvider>
  );
}
