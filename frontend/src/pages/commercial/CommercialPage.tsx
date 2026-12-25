import { useCallback, useMemo, useState } from 'react';
import { useQuery, useQueryClient, type QueryKey } from '@tanstack/react-query';
import {
  Alert,
  Button,
  Card,
  Col,
  ConfigProvider,
  Descriptions,
  Empty,
  Form,
  Input,
  InputNumber,
  Layout,
  Modal,
  Popconfirm,
  Result,
  Row,
  Select,
  Space,
  Spin,
  Switch,
  Table,
  Tabs,
  Tag,
  Tooltip,
  Typography,
  message,
} from 'antd';
import type { TableColumnsType, TabsProps } from 'antd';
import {
  BellOutlined,
  CheckCircleOutlined,
  ClockCircleOutlined,
  CloseCircleOutlined,
  CodeOutlined,
  CustomerServiceOutlined,
  EditOutlined,
  KeyOutlined,
  LockOutlined,
  MailOutlined,
  MessageOutlined,
  PlusOutlined,
  ReloadOutlined,
  SafetyCertificateOutlined,
  SendOutlined,
  ShopOutlined,
  ThunderboltOutlined,
} from '@ant-design/icons';

import AppSidebar from '@/layouts/AppSidebar';
import { PageHeader, StatStrip, type StatItem } from '@/components/ui';
import { useTheme } from '@/hooks/useTheme';
import { useMediaQuery } from '@/hooks/useMediaQuery';
import { HttpUtil, currencyFractionDigits, formatMoney } from '@/utils';

interface Product {
  id: number;
  slug: string;
  name: string;
  description: string;
  templateId: number;
  currency: string;
  amountMinor: number;
  active: boolean;
  sortOrder: number;
  createdAt: number;
  updatedAt: number;
}

interface UserTemplate {
  id: number;
  name: string;
  description?: string;
  inboundIds: number[];
}

interface Order {
  id: number;
  publicId: string;
  customerAccountId: number;
  customerEmail: string;
  paymentOrderId: string;
  amountMinor: number;
  currency: string;
  status: string;
  fulfillmentError?: string;
  fulfillmentAttempts: number;
  createdAt: number;
  paidAt: number;
  fulfilledAt: number;
}

type ProviderChannel = 'email' | 'telegram' | 'sms';

interface Provider {
  channel: ProviderChannel;
  enabled: boolean;
  configured: boolean;
  emailFrom?: string;
  smtpHost?: string;
  smtpPort?: number;
  smtpUsername?: string;
  twilioFrom?: string;
  createdAt: number;
  updatedAt: number;
}

interface AddonPublisher {
  id: number;
  keyId: string;
  name: string;
  publicKey: string;
  enabled: boolean;
  createdAt: number;
  updatedAt: number;
}

interface AddonRelease {
  id: number;
  publisherId: number;
  addonKey: string;
  version: string;
  digest: string;
  signature: string;
  state: string;
  createdAt: number;
}

interface AddonInstallation {
  id: number;
  addonReleaseId: number;
  status: 'enabled' | 'disabled' | string;
  createdAt: number;
  updatedAt: number;
}

interface SupportTicket {
  id: number;
  customerAccountId: number;
  subject: string;
  status: string;
  createdAt: number;
  updatedAt: number;
}

interface SupportMessage {
  id: number;
  ticketId: number;
  senderRole: 'customer' | 'admin' | string;
  message: string;
  createdAt: number;
}

interface SupportThread {
  ticket: SupportTicket;
  messages: SupportMessage[];
}

interface ProductForm {
  slug: string;
  name: string;
  description: string;
  templateId: number;
  currency: string;
  amount: number;
  active: boolean;
  sortOrder: number;
}

interface ProviderForm {
  enabled: boolean;
  emailFrom?: string;
  smtpHost?: string;
  smtpPort?: number;
  smtpUsername?: string;
  smtpPassword?: string;
  telegramBotToken?: string;
  twilioAccountSid?: string;
  twilioAuthToken?: string;
  twilioFrom?: string;
}

interface PublisherForm {
  keyId: string;
  name: string;
  publicKey: string;
}

interface ReleaseForm {
  publisherId: number;
  manifest: string;
  signature: string;
}

interface SupportReplyForm {
  message: string;
}

const JSON_OPTIONS = {
  silent: true,
  headers: { 'Content-Type': 'application/json' },
} as const;

const commercialKeys = {
  products: ['commercial', 'products'],
  templates: ['commercial', 'templates'],
  orders: ['commercial', 'orders'],
  issues: ['commercial', 'issues'],
  providers: ['commercial', 'providers'],
  publishers: ['commercial', 'publishers'],
  releases: ['commercial', 'releases'],
  installations: ['commercial', 'installations'],
  support: ['commercial', 'support'],
} as const satisfies Record<string, QueryKey>;

const providerCopy: Record<ProviderChannel, { title: string; description: string; icon: React.ReactNode }> = {
  email: {
    title: 'Email',
    description: 'SMTP over implicit TLS on port 465 or STARTTLS on port 587 only.',
    icon: <MailOutlined />,
  },
  telegram: {
    title: 'Telegram',
    description: 'The official Telegram Bot API only. No custom bot endpoint can be configured.',
    icon: <SendOutlined />,
  },
  sms: {
    title: 'SMS',
    description: 'Twilio’s fixed HTTPS API only. No custom transport or callback URL can be configured.',
    icon: <MessageOutlined />,
  },
};

function formatTime(value?: number): string {
  if (!value) return '—';
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? '—' : date.toLocaleString();
}

function humanize(value: string): string {
  return value.replaceAll('_', ' ');
}

function statusColor(status: string): 'default' | 'processing' | 'success' | 'warning' | 'error' {
  if (status === 'fulfilled' || status === 'enabled' || status === 'published' || status === 'answered') return 'success';
  if (status === 'closed' || status === 'disabled') return 'default';
  if (status.includes('reconciliation') || status.includes('failed')) return 'error';
  if (status.includes('pending') || status.includes('provision') || status === 'open') return 'warning';
  return 'processing';
}

function priceFromMinor(amountMinor: number, currency: string): string {
  return formatMoney(amountMinor / (10 ** currencyFractionDigits(currency)), currency);
}

function minorFromPrice(amount: number, currency: string): number {
  return Math.round(amount * (10 ** currencyFractionDigits(currency)));
}

async function fetchData<T>(path: string): Promise<T> {
  const result = await HttpUtil.get<T>(path, undefined, { silent: true });
  if (!result.success) throw new Error(result.msg || 'The commercial control plane is unavailable.');
  return result.obj as T;
}

async function postData<T>(path: string, data?: unknown): Promise<T | null> {
  const result = await HttpUtil.post<T>(path, data, JSON_OPTIONS);
  if (!result.success) throw new Error(result.msg || 'The requested commercial operation could not be completed.');
  return result.obj;
}

function ProviderState({ provider }: { provider: Provider }) {
  return (
    <Space size={4} wrap>
      <Tag color={provider.enabled ? 'green' : 'default'}>{provider.enabled ? 'enabled' : 'disabled'}</Tag>
      <Tag color={provider.configured ? 'blue' : 'default'}>{provider.configured ? 'configured' : 'not configured'}</Tag>
    </Space>
  );
}

export default function CommercialPage() {
  const { isDark, isUltra, antdThemeConfig } = useTheme();
  const { isMobile } = useMediaQuery();
  const queryClient = useQueryClient();
  const [messageApi, messageContextHolder] = message.useMessage();
  const [productForm] = Form.useForm<ProductForm>();
  const [providerForm] = Form.useForm<ProviderForm>();
  const [publisherForm] = Form.useForm<PublisherForm>();
  const [releaseForm] = Form.useForm<ReleaseForm>();
  const [supportReplyForm] = Form.useForm<SupportReplyForm>();
  const productFormCurrency = Form.useWatch('currency', productForm) || 'USD';
  const [editingProduct, setEditingProduct] = useState<Product | null | undefined>(undefined);
  const [editingProvider, setEditingProvider] = useState<Provider | null>(null);
  const [publisherDialogOpen, setPublisherDialogOpen] = useState(false);
  const [releaseDialogOpen, setReleaseDialogOpen] = useState(false);
  const [selectedTicket, setSelectedTicket] = useState<SupportTicket | null>(null);
  const [actionPending, setActionPending] = useState(false);

  const productsQuery = useQuery({
    queryKey: commercialKeys.products,
    queryFn: () => fetchData<Product[]>('/panel/api/commercial/products'),
    retry: false,
  });
  const templatesQuery = useQuery({
    queryKey: commercialKeys.templates,
    queryFn: () => fetchData<UserTemplate[]>('/panel/api/clients/templates'),
    retry: false,
  });
  const ordersQuery = useQuery({
    queryKey: commercialKeys.orders,
    queryFn: () => fetchData<Order[]>('/panel/api/commercial/orders'),
    retry: false,
  });
  const issuesQuery = useQuery({
    queryKey: commercialKeys.issues,
    queryFn: () => fetchData<Order[]>('/panel/api/commercial/fulfillment/issues'),
    retry: false,
  });
  const providersQuery = useQuery({
    queryKey: commercialKeys.providers,
    queryFn: () => fetchData<Provider[]>('/panel/api/commercial/notifier/providers'),
    retry: false,
  });
  const publishersQuery = useQuery({
    queryKey: commercialKeys.publishers,
    queryFn: () => fetchData<AddonPublisher[]>('/panel/api/commercial/addons/publishers'),
    retry: false,
  });
  const releasesQuery = useQuery({
    queryKey: commercialKeys.releases,
    queryFn: () => fetchData<AddonRelease[]>('/panel/api/commercial/addons/releases'),
    retry: false,
  });
  const installationsQuery = useQuery({
    queryKey: commercialKeys.installations,
    queryFn: () => fetchData<AddonInstallation[]>('/panel/api/commercial/addons/installations'),
    retry: false,
  });
  const supportQuery = useQuery({
    queryKey: commercialKeys.support,
    queryFn: () => fetchData<SupportTicket[]>('/panel/api/commercial/support'),
    retry: false,
  });
  const supportDetailQuery = useQuery({
    queryKey: ['commercial', 'support', selectedTicket?.id],
    enabled: selectedTicket !== null,
    queryFn: () => fetchData<SupportThread>(`/panel/api/commercial/support/${selectedTicket?.id}`),
    retry: false,
  });

  const runAction = useCallback(async (
    operation: () => Promise<unknown>,
    successMessage: string,
    invalidate: QueryKey[],
  ): Promise<boolean> => {
    setActionPending(true);
    try {
      await operation();
      await Promise.all(invalidate.map((queryKey) => queryClient.invalidateQueries({ queryKey })));
      messageApi.success(successMessage);
      return true;
    } catch (error) {
      messageApi.error(error instanceof Error ? error.message : 'The operation could not be completed.');
      return false;
    } finally {
      setActionPending(false);
    }
  }, [messageApi, queryClient]);

  const eligibleTemplates = useMemo(
    () => (templatesQuery.data || []).filter((template) => Array.isArray(template.inboundIds) && template.inboundIds.length > 0),
    [templatesQuery.data],
  );
  const templateNames = useMemo(
    () => new Map((templatesQuery.data || []).map((template) => [template.id, template.name])),
    [templatesQuery.data],
  );
  const publishersById = useMemo(
    () => new Map((publishersQuery.data || []).map((publisher) => [publisher.id, publisher])),
    [publishersQuery.data],
  );
  const installationsByRelease = useMemo(
    () => new Map((installationsQuery.data || []).map((installation) => [installation.addonReleaseId, installation])),
    [installationsQuery.data],
  );

  const refreshAll = useCallback(async () => {
    await Promise.all([
      productsQuery.refetch(),
      templatesQuery.refetch(),
      ordersQuery.refetch(),
      issuesQuery.refetch(),
      providersQuery.refetch(),
      publishersQuery.refetch(),
      releasesQuery.refetch(),
      installationsQuery.refetch(),
      supportQuery.refetch(),
    ]);
  }, [installationsQuery, issuesQuery, ordersQuery, productsQuery, providersQuery, publishersQuery, releasesQuery, supportQuery, templatesQuery]);

  const openProductDialog = useCallback((product?: Product) => {
    setEditingProduct(product ?? null);
    productForm.setFieldsValue(product ? {
      slug: product.slug,
      name: product.name,
      description: product.description,
      templateId: product.templateId,
      currency: product.currency,
      amount: product.amountMinor / (10 ** currencyFractionDigits(product.currency)),
      active: product.active,
      sortOrder: product.sortOrder,
    } : {
      slug: '',
      name: '',
      description: '',
      templateId: undefined,
      currency: 'USD',
      amount: 0,
      active: false,
      sortOrder: 0,
    });
  }, [productForm]);

  const saveProduct = async (values: ProductForm) => {
    const currency = values.currency.trim().toUpperCase();
    const payload = {
      slug: values.slug.trim().toLowerCase(),
      name: values.name.trim(),
      description: values.description?.trim() || '',
      templateId: values.templateId,
      currency,
      amountMinor: minorFromPrice(values.amount, currency),
      active: values.active,
      sortOrder: values.sortOrder || 0,
    };
    const isNew = editingProduct === null;
    const saved = await runAction(
      () => postData(editingProduct ? `/panel/api/commercial/products/${editingProduct.id}` : '/panel/api/commercial/products', payload),
      isNew ? 'Product added to the curated catalogue.' : 'Product updated. Existing order snapshots are unchanged.',
      [commercialKeys.products],
    );
    if (saved) {
      setEditingProduct(undefined);
      productForm.resetFields();
    }
  };

  const openProviderDialog = (provider: Provider) => {
    setEditingProvider(provider);
    providerForm.setFieldsValue({
      enabled: provider.enabled,
      emailFrom: provider.emailFrom,
      smtpHost: provider.smtpHost,
      smtpPort: provider.smtpPort,
      smtpUsername: provider.smtpUsername,
      twilioFrom: provider.twilioFrom,
      smtpPassword: '',
      telegramBotToken: '',
      twilioAccountSid: '',
      twilioAuthToken: '',
    });
  };

  const saveProvider = async (values: ProviderForm) => {
    if (!editingProvider) return;
    const saved = await runAction(
      () => postData(`/panel/api/commercial/notifier/providers/${editingProvider.channel}`, values),
      `${providerCopy[editingProvider.channel].title} provider saved securely.`,
      [commercialKeys.providers],
    );
    if (saved) {
      setEditingProvider(null);
      providerForm.resetFields();
    }
  };

  const savePublisher = async (values: PublisherForm) => {
    const saved = await runAction(
      () => postData('/panel/api/commercial/addons/publishers', {
        keyId: values.keyId.trim(),
        name: values.name.trim(),
        publicKey: values.publicKey.trim(),
      }),
      'Publisher trust anchor added. It remains unapproved until explicitly enabled.',
      [commercialKeys.publishers],
    );
    if (saved) {
      setPublisherDialogOpen(false);
      publisherForm.resetFields();
    }
  };

  const saveRelease = async (values: ReleaseForm) => {
    const saved = await runAction(
      () => postData('/panel/api/commercial/addons/releases', {
        publisherId: values.publisherId,
        manifest: values.manifest.trim(),
        signature: values.signature.trim(),
      }),
      'Signed declarative release published. It remains disabled until approved separately.',
      [commercialKeys.releases, commercialKeys.installations],
    );
    if (saved) {
      setReleaseDialogOpen(false);
      releaseForm.resetFields();
    }
  };

  const refreshInProgress = [
    productsQuery, templatesQuery, ordersQuery, issuesQuery, providersQuery,
    publishersQuery, releasesQuery, installationsQuery, supportQuery,
  ].some((query) => query.isFetching);

  const stats = useMemo<StatItem[]>(() => {
    const activeProducts = (productsQuery.data || []).filter((product) => product.active).length;
    const configuredProviders = (providersQuery.data || []).filter((provider) => provider.enabled && provider.configured).length;
    const enabledAddons = (installationsQuery.data || []).filter((installation) => installation.status === 'enabled').length;
    const openTickets = (supportQuery.data || []).filter((ticket) => ticket.status !== 'closed').length;
    return [
      { key: 'catalogue', icon: <ShopOutlined />, tone: 'primary', label: 'Active products', value: String(activeProducts), hint: `${productsQuery.data?.length || 0} curated offers` },
      { key: 'fulfillment', icon: <ThunderboltOutlined />, tone: issuesQuery.data?.length ? 'danger' : 'success', label: 'Fulfillment review', value: String(issuesQuery.data?.length || 0), hint: issuesQuery.data?.length ? 'operator attention required' : 'no reconciliations queued' },
      { key: 'notifier', icon: <BellOutlined />, tone: configuredProviders ? 'success' : 'warning', label: 'Delivery channels', value: `${configuredProviders}/3`, hint: 'Email · Telegram · SMS' },
      { key: 'support', icon: <CustomerServiceOutlined />, tone: openTickets ? 'accent' : 'muted', label: 'Open support', value: String(openTickets), hint: 'customer-owned threads' },
      { key: 'addons', icon: <SafetyCertificateOutlined />, tone: enabledAddons ? 'accent' : 'muted', label: 'Approved addons', value: String(enabledAddons), hint: 'declarative only' },
    ];
  }, [installationsQuery.data, issuesQuery.data, productsQuery.data, providersQuery.data, supportQuery.data]);

  const productColumns = useMemo<TableColumnsType<Product>>(() => [
    {
      title: 'Product',
      key: 'product',
      render: (_, product) => <Space orientation="vertical" size={0}><Typography.Text strong>{product.name}</Typography.Text><Typography.Text type="secondary" className="phoenix-mono-sm">{product.slug}</Typography.Text></Space>,
    },
    {
      title: 'Reviewed template',
      key: 'template',
      render: (_, product) => <Space orientation="vertical" size={0}><Typography.Text>{templateNames.get(product.templateId) || `Template #${product.templateId}`}</Typography.Text><Typography.Text type="secondary">#{product.templateId}</Typography.Text></Space>,
    },
    { title: 'Price', key: 'price', render: (_, product) => <Typography.Text strong>{priceFromMinor(product.amountMinor, product.currency)}</Typography.Text> },
    { title: 'Order', dataIndex: 'sortOrder', width: 82 },
    { title: 'State', key: 'state', render: (_, product) => <Tag color={product.active ? 'green' : 'default'}>{product.active ? 'active' : 'inactive'}</Tag> },
    {
      title: '',
      key: 'actions',
      width: 86,
      render: (_, product) => <Tooltip title="Edit product"><Button type="text" icon={<EditOutlined />} onClick={() => openProductDialog(product)} aria-label={`Edit ${product.name}`} /></Tooltip>,
    },
  ], [openProductDialog, templateNames]);

  const orderColumns = useMemo<TableColumnsType<Order>>(() => [
    { title: 'Order', dataIndex: 'publicId', render: (value: string) => <Typography.Text code>{value}</Typography.Text> },
    { title: 'Customer', dataIndex: 'customerEmail' },
    { title: 'Payment reference', dataIndex: 'paymentOrderId', render: (value: string) => <Typography.Text className="phoenix-mono-sm">{value}</Typography.Text> },
    { title: 'Amount', key: 'amount', render: (_, order) => priceFromMinor(order.amountMinor, order.currency) },
    { title: 'Status', key: 'status', render: (_, order) => <Tag color={statusColor(order.status)}>{humanize(order.status)}</Tag> },
    { title: 'Created', key: 'created', render: (_, order) => formatTime(order.createdAt) },
  ], []);

  const issueColumns = useMemo<TableColumnsType<Order>>(() => [
    { title: 'Order', dataIndex: 'publicId', render: (value: string) => <Typography.Text code>{value}</Typography.Text> },
    { title: 'Customer', dataIndex: 'customerEmail' },
    { title: 'Status', key: 'status', render: (_, order) => <Tag color={statusColor(order.status)}>{humanize(order.status)}</Tag> },
    { title: 'Attempts', dataIndex: 'fulfillmentAttempts', width: 90 },
    {
      title: 'Safe runtime note',
      key: 'error',
      render: (_, order) => order.fulfillmentError ? <Typography.Text type="danger">{order.fulfillmentError}</Typography.Text> : <Typography.Text type="secondary">Lease is currently held by the fulfillment worker.</Typography.Text>,
    },
    { title: 'Paid', key: 'paid', render: (_, order) => formatTime(order.paidAt) },
  ], []);

  const publisherColumns = useMemo<TableColumnsType<AddonPublisher>>(() => [
    { title: 'Publisher', key: 'publisher', render: (_, publisher) => <Space orientation="vertical" size={0}><Typography.Text strong>{publisher.name}</Typography.Text><Typography.Text type="secondary" className="phoenix-mono-sm">{publisher.keyId}</Typography.Text></Space> },
    { title: 'Ed25519 public key', dataIndex: 'publicKey', render: (value: string) => <Typography.Text ellipsis={{ tooltip: value }} style={{ maxWidth: 220, display: 'block' }} className="phoenix-mono-sm">{value}</Typography.Text> },
    { title: 'Trust state', key: 'enabled', render: (_, publisher) => <Tag color={publisher.enabled ? 'green' : 'orange'}>{publisher.enabled ? 'approved' : 'awaiting approval'}</Tag> },
    {
      title: '',
      key: 'actions',
      width: 155,
      render: (_, publisher) => <Popconfirm
        title={publisher.enabled ? 'Revoke publisher approval?' : 'Approve publisher?'}
        description={publisher.enabled ? 'New releases from this publisher will no longer be accepted.' : 'Only approve a publisher whose public key was independently verified.'}
        okText={publisher.enabled ? 'Revoke' : 'Approve'}
        okButtonProps={{ danger: publisher.enabled }}
        onConfirm={() => void runAction(
          () => postData(`/panel/api/commercial/addons/publishers/${publisher.id}/enabled`, { enabled: !publisher.enabled }),
          publisher.enabled ? 'Publisher approval revoked.' : 'Publisher approved for signed releases.',
          [commercialKeys.publishers],
        )}
      ><Button size="small" danger={publisher.enabled} loading={actionPending}>{publisher.enabled ? 'Revoke' : 'Approve'}</Button></Popconfirm>,
    },
  ], [actionPending, runAction]);

  const releaseColumns = useMemo<TableColumnsType<AddonRelease>>(() => [
    { title: 'Addon', key: 'addon', render: (_, release) => <Space orientation="vertical" size={0}><Typography.Text strong>{release.addonKey}</Typography.Text><Typography.Text type="secondary">version {release.version}</Typography.Text></Space> },
    { title: 'Publisher', key: 'publisher', render: (_, release) => publishersById.get(release.publisherId)?.name || `Publisher #${release.publisherId}` },
    { title: 'Digest', dataIndex: 'digest', render: (value: string) => <Typography.Text ellipsis={{ tooltip: value }} className="phoenix-mono-sm" style={{ maxWidth: 170, display: 'block' }}>{value}</Typography.Text> },
    { title: 'Published', key: 'created', render: (_, release) => formatTime(release.createdAt) },
    {
      title: 'Approval',
      key: 'installation',
      render: (_, release) => {
        const installation = installationsByRelease.get(release.id);
        const enabled = installation?.status === 'enabled';
        return <Space size={8}><Tag color={enabled ? 'green' : 'default'}>{enabled ? 'enabled' : 'disabled'}</Tag><Popconfirm
          title={enabled ? 'Disable this addon approval?' : 'Enable this addon approval?'}
          description="This records an explicit approval only. The panel will not execute addon code, download an artifact, or contact an addon URL."
          okText={enabled ? 'Disable' : 'Enable'}
          okButtonProps={{ danger: enabled }}
          onConfirm={() => void runAction(
            () => postData(`/panel/api/commercial/addons/releases/${release.id}/installation`, { enabled: !enabled }),
            enabled ? 'Addon approval disabled.' : 'Addon approval enabled. No addon code was executed.',
            [commercialKeys.installations],
          )}
        ><Button size="small" loading={actionPending}>{enabled ? 'Disable' : 'Enable'}</Button></Popconfirm></Space>;
      },
    },
  ], [actionPending, installationsByRelease, publishersById, runAction]);

  const ticketColumns = useMemo<TableColumnsType<SupportTicket>>(() => [
    { title: 'Thread', dataIndex: 'id', render: (id: number) => <Typography.Text code>#{id}</Typography.Text>, width: 90 },
    { title: 'Subject', dataIndex: 'subject' },
    { title: 'Customer account', dataIndex: 'customerAccountId', render: (id: number) => `#${id}` },
    { title: 'Status', dataIndex: 'status', render: (status: string) => <Tag color={statusColor(status)}>{humanize(status)}</Tag> },
    { title: 'Updated', dataIndex: 'updatedAt', render: (value: number) => formatTime(value) },
    { title: '', key: 'actions', width: 132, render: (_, ticket) => <Button size="small" icon={<CustomerServiceOutlined />} onClick={() => { setSelectedTicket(ticket); supportReplyForm.resetFields(); }}>Review</Button> },
  ], [supportReplyForm]);

  const tabs: TabsProps['items'] = [
    {
      key: 'catalogue',
      label: <Space size={6}><ShopOutlined />Catalogue</Space>,
      children: <Card className="phoenix-table-card">
        <div className="phoenix-toolbar card-toolbar">
          <Typography.Text type="secondary">Products are fixed-price snapshots of reviewed templates. Existing customer orders never change when a product is edited.</Typography.Text>
          <Button type="primary" icon={<PlusOutlined />} onClick={() => openProductDialog()}>Add product</Button>
        </div>
        {productsQuery.isError ? <Result status="error" title="Catalogue unavailable" subTitle={(productsQuery.error as Error).message} extra={<Button onClick={() => productsQuery.refetch()}>Retry</Button>} /> : <Table<Product> rowKey="id" dataSource={productsQuery.data || []} columns={productColumns} loading={productsQuery.isFetching} pagination={false} scroll={{ x: 860 }} locale={{ emptyText: 'No customer products have been curated yet.' }} />}
      </Card>,
    },
    {
      key: 'orders',
      label: <Space size={6}><ClockCircleOutlined />Orders</Space>,
      children: <Card className="phoenix-table-card">
        <div className="phoenix-toolbar card-toolbar"><Typography.Text type="secondary">Operational order projection only. Immutable sale snapshots, sessions and service credentials are not shown here.</Typography.Text></div>
        {ordersQuery.isError ? <Result status="error" title="Orders unavailable" subTitle={(ordersQuery.error as Error).message} extra={<Button onClick={() => ordersQuery.refetch()}>Retry</Button>} /> : <Table<Order> rowKey="id" dataSource={ordersQuery.data || []} columns={orderColumns} loading={ordersQuery.isFetching} pagination={{ pageSize: 25, showSizeChanger: false }} scroll={{ x: 1020 }} locale={{ emptyText: 'There are no customer orders yet.' }} />}
      </Card>,
    },
    {
      key: 'fulfillment',
      label: <Space size={6}><ThunderboltOutlined />Fulfillment review{issuesQuery.data?.length ? <Tag color="error">{issuesQuery.data.length}</Tag> : null}</Space>,
      children: <Space orientation="vertical" size={16} style={{ width: '100%' }}>
        <Alert type={issuesQuery.data?.length ? 'warning' : 'success'} showIcon icon={issuesQuery.data?.length ? <ClockCircleOutlined /> : <CheckCircleOutlined />} title={issuesQuery.data?.length ? 'Operator reconciliation required' : 'No fulfillment work requires reconciliation'} description={issuesQuery.data?.length ? 'The durable fulfillment worker could not prove a provisioning outcome. Review the affected account and service state before any corrective action outside this panel.' : 'Paid orders are being handled by the bounded fulfillment flow.'} />
        <Card className="phoenix-table-card">
          {issuesQuery.isError ? <Result status="error" title="Fulfillment review unavailable" subTitle={(issuesQuery.error as Error).message} extra={<Button onClick={() => issuesQuery.refetch()}>Retry</Button>} /> : <Table<Order> rowKey="id" dataSource={issuesQuery.data || []} columns={issueColumns} loading={issuesQuery.isFetching} pagination={false} scroll={{ x: 970 }} locale={{ emptyText: 'No reconciliation records.' }} />}
        </Card>
      </Space>,
    },
    {
      key: 'notifier',
      label: <Space size={6}><BellOutlined />Notifier</Space>,
      children: <Space orientation="vertical" size={16} style={{ width: '100%' }}>
        <Alert type="info" showIcon icon={<LockOutlined />} title="Closed delivery adapters" description="Only SMTP TLS/STARTTLS, the official Telegram Bot API, and Twilio SMS are available. Credentials are encrypted at rest and are write-only in this panel." />
        {providersQuery.isError ? <Result status="error" title="Notifier state unavailable" subTitle={(providersQuery.error as Error).message} extra={<Button onClick={() => providersQuery.refetch()}>Retry</Button>} /> : <Row gutter={[16, 16]}>{(providersQuery.data || []).map((provider) => <Col xs={24} lg={8} key={provider.channel}><Card size="small" title={<Space>{providerCopy[provider.channel].icon}<span>{providerCopy[provider.channel].title}</span></Space>} extra={<ProviderState provider={provider} />} style={{ height: '100%' }} actions={[<Button key="configure" icon={<EditOutlined />} onClick={() => openProviderDialog(provider)}>Configure</Button>]}>
          <Typography.Paragraph type="secondary" style={{ minHeight: 46 }}>{providerCopy[provider.channel].description}</Typography.Paragraph>
          {provider.channel === 'email' && <Descriptions size="small" column={1}><Descriptions.Item label="Sender">{provider.emailFrom || '—'}</Descriptions.Item><Descriptions.Item label="Host">{provider.smtpHost ? `${provider.smtpHost}${provider.smtpPort ? `:${provider.smtpPort}` : ''}` : '—'}</Descriptions.Item><Descriptions.Item label="Username">{provider.smtpUsername || '—'}</Descriptions.Item></Descriptions>}
          {provider.channel === 'telegram' && <Typography.Text type="secondary">Bot tokens are never returned after storage.</Typography.Text>}
          {provider.channel === 'sms' && <Descriptions size="small" column={1}><Descriptions.Item label="From">{provider.twilioFrom || '—'}</Descriptions.Item><Descriptions.Item label="Transport">Fixed Twilio HTTPS API</Descriptions.Item></Descriptions>}
        </Card></Col>)}</Row>}
      </Space>,
    },
    {
      key: 'addons',
      label: <Space size={6}><SafetyCertificateOutlined />Addons</Space>,
      children: <Space orientation="vertical" size={16} style={{ width: '100%' }}>
        <Alert type="warning" showIcon icon={<SafetyCertificateOutlined />} title="Curated, signed, declarative only" description="The addon model accepts a publisher’s Ed25519 public key, a signed capability manifest and an explicit approval record. It has no artifact upload, URL, executable command, environment or arbitrary code path." />
        <Card title="Publisher trust anchors" className="phoenix-table-card" extra={<Button type="primary" icon={<PlusOutlined />} onClick={() => { publisherForm.resetFields(); setPublisherDialogOpen(true); }}>Add publisher</Button>}>
          {publishersQuery.isError ? <Result status="error" title="Publishers unavailable" subTitle={(publishersQuery.error as Error).message} extra={<Button onClick={() => publishersQuery.refetch()}>Retry</Button>} /> : <Table<AddonPublisher> rowKey="id" dataSource={publishersQuery.data || []} columns={publisherColumns} loading={publishersQuery.isFetching} pagination={false} scroll={{ x: 760 }} locale={{ emptyText: 'No addon publishers are trusted yet.' }} />}
        </Card>
        <Card title="Signed declarative releases" className="phoenix-table-card" extra={<Button icon={<PlusOutlined />} disabled={!publishersQuery.data?.some((publisher) => publisher.enabled)} onClick={() => { releaseForm.resetFields(); setReleaseDialogOpen(true); }}>Publish release</Button>}>
          {releasesQuery.isError || installationsQuery.isError ? <Result status="error" title="Addon releases unavailable" subTitle={((releasesQuery.error || installationsQuery.error) as Error).message} extra={<Button onClick={() => { void releasesQuery.refetch(); void installationsQuery.refetch(); }}>Retry</Button>} /> : <Table<AddonRelease> rowKey="id" dataSource={releasesQuery.data || []} columns={releaseColumns} loading={releasesQuery.isFetching || installationsQuery.isFetching} pagination={false} scroll={{ x: 920 }} locale={{ emptyText: 'No signed addon releases have been published.' }} />}
        </Card>
      </Space>,
    },
    {
      key: 'support',
      label: <Space size={6}><CustomerServiceOutlined />Customer support{supportQuery.data?.filter((ticket) => ticket.status !== 'closed').length ? <Tag color="processing">{supportQuery.data.filter((ticket) => ticket.status !== 'closed').length}</Tag> : null}</Space>,
      children: <Space orientation="vertical" size={16} style={{ width: '100%' }}>
        <Alert type="info" showIcon icon={<MessageOutlined />} title="Customer-owned support threads" description="Replying queues a generic Portal notification; support content and service credentials are never copied to an outbound delivery." />
        <Card className="phoenix-table-card">
          {supportQuery.isError ? <Result status="error" title="Support threads unavailable" subTitle={(supportQuery.error as Error).message} extra={<Button onClick={() => supportQuery.refetch()}>Retry</Button>} /> : <Table<SupportTicket> rowKey="id" dataSource={supportQuery.data || []} columns={ticketColumns} loading={supportQuery.isFetching} pagination={{ pageSize: 25, showSizeChanger: false }} scroll={{ x: 760 }} locale={{ emptyText: 'No customer support threads.' }} />}
        </Card>
      </Space>,
    },
  ];

  const pageClass = useMemo(() => {
    const classes = ['commercial-page'];
    if (isDark) classes.push('is-dark');
    if (isUltra) classes.push('is-ultra');
    return classes.join(' ');
  }, [isDark, isUltra]);

  const productModalOpen = editingProduct !== undefined;
  const supportThread = supportDetailQuery.data;

  return (
    <ConfigProvider theme={antdThemeConfig}>
      {messageContextHolder}
      <Layout className={pageClass}>
        <AppSidebar />
        <Layout className="content-shell">
          <Layout.Content id="content-layout" className="content-area" dir="ltr" style={{ paddingTop: 20 }}>
            <PageHeader
              eyebrow="COMMERCIAL CONTROL PLANE"
              title="Commercial"
              subtitle="Curate customer offers, review durable fulfillment, operate fixed notification channels and govern signed declarative addons."
              badge={<Tag color="blue">Superadmin operations</Tag>}
              actions={<Button icon={<ReloadOutlined />} loading={refreshInProgress} onClick={() => void refreshAll()}>Refresh</Button>}
            />
            <Alert className="phoenix-rise phoenix-rise-2" type="warning" showIcon icon={<SafetyCertificateOutlined />} title="High-impact commercial changes are guarded" description="Catalogue, support and addon mutations require an interactive superadmin session. Provider changes additionally require recent reauthentication; credentials remain write-only." style={{ marginBottom: 16 }} />
            <StatStrip items={stats} size={isMobile ? 'compact' : 'default'} className="commercial-stats" />
            <div className="phoenix-rise phoenix-rise-3" style={{ marginTop: 16 }}><Tabs items={tabs} /></div>
          </Layout.Content>
        </Layout>
      </Layout>

      <Modal
        open={productModalOpen}
        title={editingProduct ? `Edit ${editingProduct.name}` : 'Add curated product'}
        onCancel={() => { setEditingProduct(undefined); productForm.resetFields(); }}
        okText={editingProduct ? 'Save product' : 'Create product'}
        okButtonProps={{ loading: actionPending }}
        onOk={() => { void productForm.submit(); }}
        width={680}
        destroyOnHidden
      >
        <Alert type="info" showIcon title="Order snapshots are immutable" description="Editing this product updates only future purchases. A product must reference a reviewed template with at least one inbound." style={{ marginBottom: 16 }} />
        <Form<ProductForm> form={productForm} layout="vertical" onFinish={(values) => { void saveProduct(values); }} requiredMark="optional">
          <Row gutter={16}>
            <Col xs={24} sm={12}><Form.Item name="name" label="Customer-facing name" rules={[{ required: true, max: 128 }]}><Input autoFocus /></Form.Item></Col>
            <Col xs={24} sm={12}><Form.Item name="slug" label="Stable slug" extra="Lowercase letters, numbers and hyphens." rules={[{ required: true, pattern: /^[a-z0-9](?:[a-z0-9-]{0,62}[a-z0-9])?$/, message: 'Use lowercase letters, numbers and hyphens.' }]}><Input /></Form.Item></Col>
          </Row>
          <Form.Item name="description" label="Description" rules={[{ max: 1024 }]}><Input.TextArea rows={3} /></Form.Item>
          <Row gutter={16}>
            <Col xs={24} sm={12}><Form.Item name="templateId" label="Reviewed customer template" rules={[{ required: true, message: 'Choose a reviewed template.' }]}><Select loading={templatesQuery.isFetching} placeholder="Choose template" options={eligibleTemplates.map((template) => ({ value: template.id, label: `${template.name} · #${template.id}` }))} notFoundContent={templatesQuery.isFetching ? <Spin size="small" /> : 'No reviewed templates with inbounds'} /></Form.Item></Col>
            <Col xs={24} sm={6}><Form.Item name="currency" label="Currency" normalize={(value: string) => value.toUpperCase()} rules={[{ required: true, pattern: /^[A-Z]{3}$/, message: 'Use a three-letter currency.' }]}><Input maxLength={3} /></Form.Item></Col>
            <Col xs={24} sm={6}><Form.Item name="amount" label="Price" rules={[{ required: true, type: 'number', min: 0.01 }]}><InputNumber min={1 / (10 ** currencyFractionDigits(productFormCurrency))} precision={currencyFractionDigits(productFormCurrency)} style={{ width: '100%' }} /></Form.Item></Col>
          </Row>
          <Row gutter={16}>
            <Col xs={24} sm={12}><Form.Item name="sortOrder" label="Display order" rules={[{ required: true, type: 'number', min: 0 }]}><InputNumber min={0} precision={0} style={{ width: '100%' }} /></Form.Item></Col>
            <Col xs={24} sm={12}><Form.Item name="active" label="Availability" valuePropName="checked"><Switch checkedChildren="Active" unCheckedChildren="Inactive" /></Form.Item></Col>
          </Row>
        </Form>
      </Modal>

      <Modal
        open={editingProvider !== null}
        title={editingProvider ? `Configure ${providerCopy[editingProvider.channel].title}` : 'Configure provider'}
        onCancel={() => { setEditingProvider(null); providerForm.resetFields(); }}
        okText="Store encrypted configuration"
        okButtonProps={{ loading: actionPending }}
        onOk={() => { void providerForm.submit(); }}
        width={640}
        destroyOnHidden
      >
        <Alert type="warning" showIcon icon={<LockOutlined />} title="Write-only credentials" description="Existing passwords, tokens and credentials cannot be read back. Re-enter the required credentials before saving, including when changing only the enabled state." style={{ marginBottom: 16 }} />
        <Form<ProviderForm> form={providerForm} layout="vertical" onFinish={(values) => { void saveProvider(values); }} requiredMark="optional">
          <Form.Item name="enabled" label="Delivery state" valuePropName="checked"><Switch checkedChildren="Enabled" unCheckedChildren="Disabled" /></Form.Item>
          {editingProvider?.channel === 'email' && <>
            <Row gutter={16}>
              <Col xs={24} sm={12}><Form.Item name="emailFrom" label="From address" rules={[{ required: true, type: 'email' }]}><Input autoComplete="off" /></Form.Item></Col>
              <Col xs={24} sm={12}><Form.Item name="smtpHost" label="SMTP host" extra="Public host only; no URL." rules={[{ required: true, max: 253 }]}><Input autoComplete="off" /></Form.Item></Col>
            </Row>
            <Row gutter={16}>
              <Col xs={24} sm={12}><Form.Item name="smtpPort" label="Secure SMTP port" rules={[{ required: true }]}><Select options={[{ value: 465, label: '465 · implicit TLS' }, { value: 587, label: '587 · STARTTLS' }]} /></Form.Item></Col>
              <Col xs={24} sm={12}><Form.Item name="smtpUsername" label="SMTP username" rules={[{ max: 254 }]}><Input autoComplete="username" /></Form.Item></Col>
            </Row>
            <Form.Item name="smtpPassword" label="SMTP password" rules={[{ required: true, max: 512 }]}><Input.Password autoComplete="new-password" /></Form.Item>
          </>}
          {editingProvider?.channel === 'telegram' && <Form.Item name="telegramBotToken" label="Telegram bot token" extra="Only the official Bot API is used." rules={[{ required: true }]}><Input.Password autoComplete="new-password" /></Form.Item>}
          {editingProvider?.channel === 'sms' && <>
            <Row gutter={16}>
              <Col xs={24} sm={12}><Form.Item name="twilioAccountSid" label="Twilio Account SID" rules={[{ required: true, pattern: /^AC[0-9a-fA-F]{32}$/, message: 'Enter a Twilio Account SID.' }]}><Input.Password autoComplete="new-password" /></Form.Item></Col>
              <Col xs={24} sm={12}><Form.Item name="twilioFrom" label="Twilio sender" extra="E.164 number." rules={[{ required: true }]}><Input autoComplete="off" /></Form.Item></Col>
            </Row>
            <Form.Item name="twilioAuthToken" label="Twilio Auth Token" rules={[{ required: true, pattern: /^[A-Za-z0-9]{32}$/, message: 'Enter a Twilio Auth Token.' }]}><Input.Password autoComplete="new-password" /></Form.Item>
          </>}
        </Form>
      </Modal>

      <Modal
        open={publisherDialogOpen}
        title="Add addon publisher"
        onCancel={() => { setPublisherDialogOpen(false); publisherForm.resetFields(); }}
        okText="Add trust anchor"
        okButtonProps={{ loading: actionPending }}
        onOk={() => { void publisherForm.submit(); }}
        destroyOnHidden
      >
        <Alert type="info" showIcon icon={<KeyOutlined />} title="Public key only" description="Paste a base64 Ed25519 public key. The panel never accepts or stores a private signing key." style={{ marginBottom: 16 }} />
        <Form<PublisherForm> form={publisherForm} layout="vertical" onFinish={(values) => { void savePublisher(values); }}>
          <Form.Item name="name" label="Publisher name" rules={[{ required: true, max: 128 }]}><Input autoFocus /></Form.Item>
          <Form.Item name="keyId" label="Stable key ID" extra="Lowercase letters, numbers and hyphens." rules={[{ required: true, pattern: /^[a-z0-9](?:[a-z0-9-]{0,62}[a-z0-9])?$/, message: 'Use lowercase letters, numbers and hyphens.' }]}><Input /></Form.Item>
          <Form.Item name="publicKey" label="Ed25519 public key (base64)" rules={[{ required: true }]}><Input.TextArea rows={3} className="phoenix-mono-sm" /></Form.Item>
        </Form>
      </Modal>

      <Modal
        open={releaseDialogOpen}
        title="Publish signed declarative release"
        onCancel={() => { setReleaseDialogOpen(false); releaseForm.resetFields(); }}
        okText="Verify and publish"
        okButtonProps={{ loading: actionPending }}
        onOk={() => { void releaseForm.submit(); }}
        width={720}
        destroyOnHidden
      >
        <Alert type="warning" showIcon icon={<CodeOutlined />} title="No marketplace code is executed" description="Manifest capabilities are restricted to customer-portal-widget, notification-template and shop-catalog-decoration. Do not paste scripts, URLs, artifacts or private keys; they are not part of this model." style={{ marginBottom: 16 }} />
        <Form<ReleaseForm> form={releaseForm} layout="vertical" onFinish={(values) => { void saveRelease(values); }} initialValues={{ manifest: '{\n  "key": "",\n  "version": "",\n  "title": "",\n  "capabilities": []\n}' }}>
          <Form.Item name="publisherId" label="Approved publisher" rules={[{ required: true }]}><Select placeholder="Choose approved publisher" options={(publishersQuery.data || []).filter((publisher) => publisher.enabled).map((publisher) => ({ value: publisher.id, label: `${publisher.name} · ${publisher.keyId}` }))} /></Form.Item>
          <Form.Item name="manifest" label="Signed JSON manifest" extra="The signer must sign the canonical manifest accepted by the publisher’s release process." rules={[{ required: true, max: 16384 }]}><Input.TextArea rows={8} className="phoenix-mono-sm" /></Form.Item>
          <Form.Item name="signature" label="Ed25519 signature (base64)" rules={[{ required: true }]}><Input.TextArea rows={3} className="phoenix-mono-sm" /></Form.Item>
        </Form>
      </Modal>

      <Modal
        open={selectedTicket !== null}
        title={selectedTicket ? `Support thread #${selectedTicket.id}` : 'Support thread'}
        onCancel={() => { setSelectedTicket(null); supportReplyForm.resetFields(); }}
        footer={<Space><Button onClick={() => { setSelectedTicket(null); supportReplyForm.resetFields(); }}>Close</Button>{selectedTicket?.status !== 'closed' && <Popconfirm title="Close this customer support thread?" description="The customer will no longer be able to reply to this thread." okText="Close thread" okButtonProps={{ danger: true }} onConfirm={() => { if (!selectedTicket) return; void runAction(() => postData(`/panel/api/commercial/support/${selectedTicket.id}/close`), 'Support thread closed.', [commercialKeys.support, ['commercial', 'support', selectedTicket.id]]).then((saved) => { if (saved) setSelectedTicket((ticket) => ticket ? { ...ticket, status: 'closed' } : ticket); }); }}><Button danger loading={actionPending} icon={<CloseCircleOutlined />}>Close thread</Button></Popconfirm>}</Space>}
        width={760}
        destroyOnHidden
      >
        {supportDetailQuery.isLoading ? <div style={{ textAlign: 'center', padding: 32 }}><Spin /></div> : supportDetailQuery.isError ? <Result status="error" title="Thread unavailable" subTitle={(supportDetailQuery.error as Error).message} extra={<Button onClick={() => supportDetailQuery.refetch()}>Retry</Button>} /> : supportThread ? <Space orientation="vertical" size={16} style={{ width: '100%' }}>
          <Descriptions size="small" column={isMobile ? 1 : 2} bordered><Descriptions.Item label="Subject">{supportThread.ticket.subject}</Descriptions.Item><Descriptions.Item label="Customer account">#{supportThread.ticket.customerAccountId}</Descriptions.Item><Descriptions.Item label="Status"><Tag color={statusColor(supportThread.ticket.status)}>{humanize(supportThread.ticket.status)}</Tag></Descriptions.Item><Descriptions.Item label="Updated">{formatTime(supportThread.ticket.updatedAt)}</Descriptions.Item></Descriptions>
          <Card size="small" title="Conversation" styles={{ body: { maxHeight: 310, overflowY: 'auto' } }}>
            <Space orientation="vertical" size={12} style={{ width: '100%' }}>{supportThread.messages.length ? supportThread.messages.map((entry) => <Card key={entry.id} size="small" type="inner" title={<Space><Tag color={entry.senderRole === 'admin' ? 'blue' : 'gold'}>{entry.senderRole === 'admin' ? 'Panel operator' : 'Customer'}</Tag><Typography.Text type="secondary">{formatTime(entry.createdAt)}</Typography.Text></Space>}><Typography.Paragraph style={{ whiteSpace: 'pre-wrap', marginBottom: 0 }}>{entry.message}</Typography.Paragraph></Card>) : <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="No messages in this thread." />}</Space>
          </Card>
          {supportThread.ticket.status !== 'closed' && <Form<SupportReplyForm> form={supportReplyForm} layout="vertical" onFinish={(values) => { if (!selectedTicket) return; void runAction(() => postData(`/panel/api/commercial/support/${selectedTicket.id}/reply`, { message: values.message.trim() }), 'Reply saved and a generic Portal notification was queued.', [commercialKeys.support, ['commercial', 'support', selectedTicket.id]]).then((saved) => { if (saved) { supportReplyForm.resetFields(); void supportDetailQuery.refetch(); } }); }}>
            <Form.Item name="message" label="Reply to customer" extra="The full reply stays in the secure Portal thread; notifications contain only a generic alert." rules={[{ required: true, whitespace: true, max: 4096 }]}><Input.TextArea rows={4} maxLength={4096} showCount /></Form.Item>
            <Button type="primary" htmlType="submit" loading={actionPending} icon={<SendOutlined />}>Send secure reply</Button>
          </Form>}
        </Space> : null}
      </Modal>
    </ConfigProvider>
  );
}
