import { useCallback, useEffect, useState } from 'react';
import {
  Button,
  Card,
  Col,
  ConfigProvider,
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
  cardPaymentInfo: string;
  targetInboundId: number;
  freeTrialEnabled: boolean;
  trialTrafficGb: number;
  trialDurationHours: number;
  trialDeviceLimit: number;
  referralBonusAmount: number;
  baleEnabled: boolean;
  baleBotTokenSet: boolean;
  baleAdminChatId: number;
  paymentEnabled: boolean;
  paymentProvider: string;
}

interface SalesPlan {
  id: number;
  name: string;
  description: string;
  price: number;
  durationDays: number;
  trafficGb: number;
  deviceLimit: number;
  inboundId: number;
  enabled: boolean;
  sortOrder: number;
}

interface DiscountCode {
  id: number;
  code: string;
  discountType: 'percent' | 'fixed';
  value: number;
  minOrderAmount: number;
  maxUses: number;
  usedCount: number;
  expiresAt: number;
  enabled: boolean;
}

interface SalesOrder {
  id: number;
  customerId: number;
  planId: number;
  type: string;
  amount: number;
  discountCode: string;
  discountAmount: number;
  status: string;
  receiptRef: string;
  note: string;
  createdAt: number;
}

interface SalesCustomer {
  id: number;
  telegramUserId: number;
  username: string;
  walletBalance: number;
  trialClaimed: boolean;
  referralCode: string;
  referredByCustomerId: number;
  referralRewarded: boolean;
}

interface SalesBroadcast {
  id: number;
  message: string;
  status: string;
  scheduledAt: number;
  sentCount: number;
  failedCount: number;
  totalTargets: number;
  cancelRequested: boolean;
}

interface SalesStats {
  totalOrders: number;
  approvedOrders: number;
  approvedRevenue: number;
  activeCustomers: number;
  trialCount: number;
}

interface ReferralSummary {
  bonusAmount: number;
  enabled: boolean;
  totalReferred: number;
  totalRewarded: number;
}

export default function SalesBotPage() {
  const { antdThemeConfig, isDark } = useTheme();
  const [messageApi, contextHolder] = message.useMessage();
  const [loading, setLoading] = useState(false);

  const [config, setConfig] = useState<BotConfig | null>(null);
  const [plans, setPlans] = useState<SalesPlan[]>([]);
  const [discounts, setDiscounts] = useState<DiscountCode[]>([]);
  const [orders, setOrders] = useState<SalesOrder[]>([]);
  const [customers, setCustomers] = useState<SalesCustomer[]>([]);
  const [broadcasts, setBroadcasts] = useState<SalesBroadcast[]>([]);
  const [stats, setStats] = useState<SalesStats | null>(null);
  const [referrals, setReferrals] = useState<ReferralSummary | null>(null);

  const [configForm] = Form.useForm();
  const [planForm] = Form.useForm();
  const [discountForm] = Form.useForm();
  const [broadcastForm] = Form.useForm();

  const [planModalOpen, setPlanModalOpen] = useState(false);
  const [discountModalOpen, setDiscountModalOpen] = useState(false);
  const [broadcastModalOpen, setBroadcastModalOpen] = useState(false);

  const fetchAll = useCallback(async () => {
    setLoading(true);
    try {
      const [cfgRes, planRes, discRes, ordRes, custRes, bcRes, statRes, refRes] = await Promise.all([
        HttpUtil.get<BotConfig>('/panel/api/salesbot/config', undefined, { silent: true }),
        HttpUtil.get<SalesPlan[]>('/panel/api/salesbot/plans', undefined, { silent: true }),
        HttpUtil.get<DiscountCode[]>('/panel/api/salesbot/discounts', undefined, { silent: true }),
        HttpUtil.get<SalesOrder[]>('/panel/api/salesbot/orders', undefined, { silent: true }),
        HttpUtil.get<SalesCustomer[]>('/panel/api/salesbot/customers', undefined, { silent: true }),
        HttpUtil.get<SalesBroadcast[]>('/panel/api/salesbot/broadcasts', undefined, { silent: true }),
        HttpUtil.get<SalesStats>('/panel/api/salesbot/stats', undefined, { silent: true }),
        HttpUtil.get<ReferralSummary>('/panel/api/salesbot/referrals', undefined, { silent: true }),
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
      if (refRes.success && refRes.obj) setReferrals(refRes.obj);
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
      configForm.setFieldsValue({ ...res.obj, botToken: '', baleBotToken: '' });
      messageApi.success('Sales bot settings saved');
    } else {
      messageApi.error(res.msg || 'Failed to save settings');
    }
  };

  const handleCreatePlan = async (values: Record<string, unknown>) => {
    const res = await HttpUtil.post('/panel/api/salesbot/plans', values, { silent: true });
    if (res.success) {
      setPlanModalOpen(false);
      planForm.resetFields();
      messageApi.success('Plan created');
      void fetchAll();
    } else {
      messageApi.error(res.msg || 'Failed to create plan');
    }
  };

  const handleDeletePlan = async (id: number) => {
    const res = await HttpUtil.post(`/panel/api/salesbot/plans/${id}/del`, {}, { silent: true });
    if (res.success) {
      messageApi.success('Plan deleted');
      void fetchAll();
    } else {
      messageApi.error(res.msg || 'Failed to delete plan');
    }
  };

  const handleCreateDiscount = async (values: Record<string, unknown>) => {
    const res = await HttpUtil.post('/panel/api/salesbot/discounts', values, { silent: true });
    if (res.success) {
      setDiscountModalOpen(false);
      discountForm.resetFields();
      messageApi.success('Discount code created');
      void fetchAll();
    } else {
      messageApi.error(res.msg || 'Failed to create discount code');
    }
  };

  const handleDeleteDiscount = async (id: number) => {
    const res = await HttpUtil.post(`/panel/api/salesbot/discounts/${id}/del`, {}, { silent: true });
    if (res.success) {
      messageApi.success('Discount code deleted');
      void fetchAll();
    } else {
      messageApi.error(res.msg || 'Failed to delete discount code');
    }
  };

  const handleOrderAction = async (id: number, action: 'approve' | 'reject') => {
    const res = await HttpUtil.post(`/panel/api/salesbot/orders/${id}/${action}`, {}, { silent: true });
    if (res.success) {
      messageApi.success(`Order ${action}d`);
      void fetchAll();
    } else {
      messageApi.error(res.msg || `Failed to ${action} order`);
    }
  };

  const handleCreateBroadcast = async (values: Record<string, unknown>) => {
    const res = await HttpUtil.post('/panel/api/salesbot/broadcasts', values, { silent: true });
    if (res.success) {
      setBroadcastModalOpen(false);
      broadcastForm.resetFields();
      messageApi.success('Broadcast created');
      void fetchAll();
    } else {
      messageApi.error(res.msg || 'Failed to create broadcast');
    }
  };

  const handleCancelBroadcast = async (id: number) => {
    const res = await HttpUtil.post(`/panel/api/salesbot/broadcasts/${id}/cancel`, {}, { silent: true });
    if (res.success) {
      messageApi.success('Broadcast cancelled');
      void fetchAll();
    } else {
      messageApi.error(res.msg || 'Failed to cancel broadcast');
    }
  };

  const statItems: StatItem[] = [
    { key: 'orders', label: 'Orders', value: stats?.totalOrders ?? 0 },
    { key: 'approved', label: 'Approved', value: stats?.approvedOrders ?? 0, tone: 'success' },
    { key: 'revenue', label: 'Revenue', value: (stats?.approvedRevenue ?? 0).toLocaleString() },
    { key: 'customers', label: 'Customers', value: stats?.activeCustomers ?? 0 },
    { key: 'trials', label: 'Free Trials', value: stats?.trialCount ?? 0 },
    { key: 'referrals', label: 'Referred', value: referrals?.totalReferred ?? 0 },
  ];

  const planCols: TableColumnsType<SalesPlan> = [
    { title: 'Name', dataIndex: 'name', key: 'name' },
    { title: 'Price', dataIndex: 'price', key: 'price', render: (v: number) => v.toLocaleString() },
    { title: 'Days', dataIndex: 'durationDays', key: 'durationDays' },
    { title: 'GB', dataIndex: 'trafficGb', key: 'trafficGb' },
    { title: 'Devices', dataIndex: 'deviceLimit', key: 'deviceLimit' },
    {
      title: 'Status',
      dataIndex: 'enabled',
      key: 'enabled',
      render: (v: boolean) => <Tag color={v ? 'green' : 'default'}>{v ? 'Enabled' : 'Disabled'}</Tag>,
    },
    {
      title: 'Actions',
      key: 'actions',
      render: (_: unknown, row: SalesPlan) => (
        <Popconfirm title="Delete this plan?" onConfirm={() => void handleDeletePlan(row.id)}>
          <Button size="small" danger icon={<DeleteOutlined />} />
        </Popconfirm>
      ),
    },
  ];

  const discountCols: TableColumnsType<DiscountCode> = [
    { title: 'Code', dataIndex: 'code', key: 'code' },
    { title: 'Type', dataIndex: 'discountType', key: 'discountType' },
    { title: 'Value', dataIndex: 'value', key: 'value' },
    {
      title: 'Uses',
      key: 'uses',
      render: (_: unknown, row: DiscountCode) => `${row.usedCount}${row.maxUses > 0 ? ` / ${row.maxUses}` : ''}`,
    },
    {
      title: 'Status',
      dataIndex: 'enabled',
      key: 'enabled',
      render: (v: boolean) => <Tag color={v ? 'green' : 'default'}>{v ? 'Active' : 'Disabled'}</Tag>,
    },
    {
      title: 'Actions',
      key: 'actions',
      render: (_: unknown, row: DiscountCode) => (
        <Popconfirm title="Delete this discount code?" onConfirm={() => void handleDeleteDiscount(row.id)}>
          <Button size="small" danger icon={<DeleteOutlined />} />
        </Popconfirm>
      ),
    },
  ];

  const orderCols: TableColumnsType<SalesOrder> = [
    { title: 'ID', dataIndex: 'id', key: 'id' },
    { title: 'Customer', dataIndex: 'customerId', key: 'customerId' },
    { title: 'Type', dataIndex: 'type', key: 'type' },
    { title: 'Amount', dataIndex: 'amount', key: 'amount', render: (v: number) => v.toLocaleString() },
    {
      title: 'Status',
      dataIndex: 'status',
      key: 'status',
      render: (v: string) => <Tag color={v === 'approved' ? 'green' : v === 'rejected' ? 'red' : 'gold'}>{v}</Tag>,
    },
    { title: 'Receipt', dataIndex: 'receiptRef', key: 'receiptRef' },
    {
      title: 'Actions',
      key: 'actions',
      render: (_: unknown, row: SalesOrder) =>
        row.status === 'pending_payment' || row.status === 'pending_review' ? (
          <Space>
            <Button size="small" type="primary" icon={<CheckOutlined />} onClick={() => void handleOrderAction(row.id, 'approve')}>
              Approve
            </Button>
            <Button size="small" danger icon={<CloseOutlined />} onClick={() => void handleOrderAction(row.id, 'reject')}>
              Reject
            </Button>
          </Space>
        ) : null,
    },
  ];

  const customerCols: TableColumnsType<SalesCustomer> = [
    { title: 'ID', dataIndex: 'id', key: 'id' },
    { title: 'User ID', dataIndex: 'telegramUserId', key: 'telegramUserId' },
    { title: 'Username', dataIndex: 'username', key: 'username' },
    { title: 'Wallet', dataIndex: 'walletBalance', key: 'walletBalance', render: (v: number) => v.toLocaleString() },
    { title: 'Referral Code', dataIndex: 'referralCode', key: 'referralCode' },
    {
      title: 'Trial',
      dataIndex: 'trialClaimed',
      key: 'trialClaimed',
      render: (v: boolean) => <Tag color={v ? 'blue' : 'default'}>{v ? 'Claimed' : 'Available'}</Tag>,
    },
  ];

  const broadcastCols: TableColumnsType<SalesBroadcast> = [
    { title: 'ID', dataIndex: 'id', key: 'id' },
    { title: 'Message', dataIndex: 'message', key: 'message', ellipsis: true },
    { title: 'Status', dataIndex: 'status', key: 'status', render: (v: string) => <Tag>{v}</Tag> },
    {
      title: 'Progress',
      key: 'progress',
      render: (_: unknown, row: SalesBroadcast) => `${row.sentCount} / ${row.totalTargets} (failed: ${row.failedCount})`,
    },
    {
      title: 'Actions',
      key: 'actions',
      render: (_: unknown, row: SalesBroadcast) =>
        row.status === 'draft' || row.status === 'scheduled' || row.status === 'sending' ? (
          <Button size="small" danger onClick={() => void handleCancelBroadcast(row.id)}>
            Cancel
          </Button>
        ) : null,
    },
  ];

  return (
    <ConfigProvider theme={antdThemeConfig}>
      {contextHolder}
      <Layout className={isDark ? 'dark' : ''}>
        <AppSidebar />
        <Layout className="content-shell">
          <Layout.Content id="content-layout" className="content-area">
            <PageHeader
              eyebrow="RESELLER SALES BOT"
              title={
                <Space>
                  <RobotOutlined />
                  <span>Sales Bot</span>
                </Space>
              }
              subtitle="Manage Telegram & Bale sales bots, plans, discount codes, referrals, broadcasts, and orders."
              actions={
                <Button icon={<ReloadOutlined />} loading={loading} onClick={() => void fetchAll()}>
                  Refresh
                </Button>
              }
            />
            <StatStrip items={statItems} />
            <Card style={{ marginTop: 16 }}>
              <Tabs
                items={[
                  {
                    key: 'settings',
                    label: 'Settings',
                    children: (
                      <Form form={configForm} layout="vertical" onFinish={(v) => void handleSaveConfig(v)}>
                        <Row gutter={16}>
                          <Col xs={24} md={8}>
                            <Form.Item name="enabled" label="Telegram Bot Enabled" valuePropName="checked">
                              <Switch />
                            </Form.Item>
                          </Col>
                          <Col xs={24} md={8}>
                            <Form.Item name="freeTrialEnabled" label="Free Trial Enabled" valuePropName="checked">
                              <Switch />
                            </Form.Item>
                          </Col>
                          <Col xs={24} md={8}>
                            <Form.Item name="baleEnabled" label="Bale Mirror Enabled" valuePropName="checked">
                              <Switch />
                            </Form.Item>
                          </Col>
                          <Col xs={24} md={12}>
                            <Form.Item name="botToken" label={`Telegram Bot Token (${config?.botTokenSet ? 'Configured' : 'Not set'})`}>
                              <Input.Password placeholder="Leave blank to keep existing token" />
                            </Form.Item>
                          </Col>
                          <Col xs={24} md={12}>
                            <Form.Item name="baleBotToken" label={`Bale Bot Token (${config?.baleBotTokenSet ? 'Configured' : 'Not set'})`}>
                              <Input.Password placeholder="Leave blank to keep existing Bale token" />
                            </Form.Item>
                          </Col>
                          <Col xs={24} md={8}>
                            <Form.Item name="adminChatId" label="Telegram Admin Chat ID">
                              <InputNumber style={{ width: '100%' }} />
                            </Form.Item>
                          </Col>
                          <Col xs={24} md={8}>
                            <Form.Item name="baleAdminChatId" label="Bale Admin Chat ID">
                              <InputNumber style={{ width: '100%' }} />
                            </Form.Item>
                          </Col>
                          <Col xs={24} md={8}>
                            <Form.Item name="referralBonusAmount" label="Referral Bonus Amount (0 = disabled)">
                              <InputNumber min={0} style={{ width: '100%' }} />
                            </Form.Item>
                          </Col>
                          <Col xs={24} md={8}>
                            <Form.Item name="supportUsername" label="Support Username">
                              <Input placeholder="@support" />
                            </Form.Item>
                          </Col>
                          <Col xs={24} md={8}>
                            <Form.Item name="paymentEnabled" label="Payment Gateway Enabled" valuePropName="checked">
                              <Switch />
                            </Form.Item>
                          </Col>
                          <Col xs={24} md={8}>
                            <Form.Item name="paymentProvider" label="Payment Provider Name">
                              <Input placeholder="e.g. zarinpal / stripe" />
                            </Form.Item>
                          </Col>
                          <Col xs={24} md={8}>
                            <Form.Item name="trialTrafficGb" label="Trial Traffic (GB)">
                              <InputNumber min={1} style={{ width: '100%' }} />
                            </Form.Item>
                          </Col>
                          <Col xs={24} md={8}>
                            <Form.Item name="trialDurationHours" label="Trial Duration (Hours)">
                              <InputNumber min={1} style={{ width: '100%' }} />
                            </Form.Item>
                          </Col>
                          <Col xs={24} md={8}>
                            <Form.Item name="trialDeviceLimit" label="Trial Device Limit">
                              <InputNumber min={1} style={{ width: '100%' }} />
                            </Form.Item>
                          </Col>
                          <Col xs={24} md={12}>
                            <Form.Item name="welcomeMessage" label="Welcome Message">
                              <Input.TextArea rows={3} />
                            </Form.Item>
                          </Col>
                          <Col xs={24} md={12}>
                            <Form.Item name="cardPaymentInfo" label="Card-to-Card Payment Instructions">
                              <Input.TextArea rows={3} />
                            </Form.Item>
                          </Col>
                        </Row>
                        <Button type="primary" htmlType="submit" icon={<SaveOutlined />}>
                          Save Settings
                        </Button>
                      </Form>
                    ),
                  },
                  {
                    key: 'plans',
                    label: `Plans (${plans.length})`,
                    children: (
                      <>
                        <Button type="primary" icon={<PlusOutlined />} style={{ marginBottom: 12 }} onClick={() => setPlanModalOpen(true)}>
                          New Plan
                        </Button>
                        <Table rowKey="id" columns={planCols} dataSource={plans} pagination={{ pageSize: 10 }} />
                      </>
                    ),
                  },
                  {
                    key: 'discounts',
                    label: `Discounts (${discounts.length})`,
                    children: (
                      <>
                        <Button type="primary" icon={<PlusOutlined />} style={{ marginBottom: 12 }} onClick={() => setDiscountModalOpen(true)}>
                          New Discount
                        </Button>
                        <Table rowKey="id" columns={discountCols} dataSource={discounts} pagination={{ pageSize: 10 }} />
                      </>
                    ),
                  },
                  {
                    key: 'orders',
                    label: `Orders (${orders.length})`,
                    children: <Table rowKey="id" columns={orderCols} dataSource={orders} pagination={{ pageSize: 10 }} />,
                  },
                  {
                    key: 'customers',
                    label: `Customers (${customers.length})`,
                    children: <Table rowKey="id" columns={customerCols} dataSource={customers} pagination={{ pageSize: 10 }} />,
                  },
                  {
                    key: 'broadcasts',
                    label: `Broadcasts (${broadcasts.length})`,
                    children: (
                      <>
                        <Button type="primary" icon={<PlusOutlined />} style={{ marginBottom: 12 }} onClick={() => setBroadcastModalOpen(true)}>
                          New Broadcast
                        </Button>
                        <Table rowKey="id" columns={broadcastCols} dataSource={broadcasts} pagination={{ pageSize: 10 }} />
                      </>
                    ),
                  },
                  {
                    key: 'stats',
                    label: 'Stats',
                    children: (
                      <Typography.Paragraph>
                        Total orders: {stats?.totalOrders ?? 0} · Approved: {stats?.approvedOrders ?? 0} · Revenue:{' '}
                        {(stats?.approvedRevenue ?? 0).toLocaleString()} · Referred: {referrals?.totalReferred ?? 0} · Rewarded:{' '}
                        {referrals?.totalRewarded ?? 0}
                      </Typography.Paragraph>
                    ),
                  },
                ]}
              />
            </Card>
          </Layout.Content>
        </Layout>
      </Layout>

      <Modal title="New Sales Plan" open={planModalOpen} onCancel={() => setPlanModalOpen(false)} onOk={() => planForm.submit()}>
        <Form form={planForm} layout="vertical" initialValues={{ enabled: true, durationDays: 30, trafficGb: 50, deviceLimit: 1 }} onFinish={(v) => void handleCreatePlan(v)}>
          <Form.Item name="name" label="Name" rules={[{ required: true }]}><Input /></Form.Item>
          <Form.Item name="price" label="Price" rules={[{ required: true }]}><InputNumber min={0} style={{ width: '100%' }} /></Form.Item>
          <Form.Item name="durationDays" label="Duration (Days)"><InputNumber min={1} style={{ width: '100%' }} /></Form.Item>
          <Form.Item name="trafficGb" label="Traffic (GB)"><InputNumber min={0} style={{ width: '100%' }} /></Form.Item>
          <Form.Item name="deviceLimit" label="Device Limit"><InputNumber min={0} style={{ width: '100%' }} /></Form.Item>
          <Form.Item name="enabled" label="Enabled" valuePropName="checked"><Switch /></Form.Item>
        </Form>
      </Modal>

      <Modal title="New Discount Code" open={discountModalOpen} onCancel={() => setDiscountModalOpen(false)} onOk={() => discountForm.submit()}>
        <Form form={discountForm} layout="vertical" initialValues={{ discountType: 'percent', enabled: true, maxUses: 0, minOrderAmount: 0 }} onFinish={(v) => void handleCreateDiscount(v)}>
          <Form.Item name="code" label="Code" rules={[{ required: true }]}><Input /></Form.Item>
          <Form.Item name="discountType" label="Type" rules={[{ required: true }]}>
            <Select options={[{ value: 'percent', label: 'Percent' }, { value: 'fixed', label: 'Fixed Amount' }]} />
          </Form.Item>
          <Form.Item name="value" label="Value" rules={[{ required: true }]}><InputNumber min={0} style={{ width: '100%' }} /></Form.Item>
          <Form.Item name="minOrderAmount" label="Min Order Amount"><InputNumber min={0} style={{ width: '100%' }} /></Form.Item>
          <Form.Item name="maxUses" label="Max Uses (0 = unlimited)"><InputNumber min={0} style={{ width: '100%' }} /></Form.Item>
          <Form.Item name="enabled" label="Enabled" valuePropName="checked"><Switch /></Form.Item>
        </Form>
      </Modal>

      <Modal title="New Broadcast" open={broadcastModalOpen} onCancel={() => setBroadcastModalOpen(false)} onOk={() => broadcastForm.submit()}>
        <Form form={broadcastForm} layout="vertical" onFinish={(v) => void handleCreateBroadcast(v)}>
          <Form.Item name="message" label="Message" rules={[{ required: true }]}><Input.TextArea rows={4} /></Form.Item>
          <Form.Item name="scheduledAt" label="Scheduled At (Unix ms, 0 = draft)"><InputNumber min={0} style={{ width: '100%' }} /></Form.Item>
        </Form>
      </Modal>
    </ConfigProvider>
  );
}
