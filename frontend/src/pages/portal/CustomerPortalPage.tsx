import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Alert, Button, Card, Col, Divider, Form, Input, List, Modal, Result, Row, Space, Spin, Tag, Typography, message } from 'antd';
import { CheckCircleOutlined, LinkOutlined, LoginOutlined, LogoutOutlined, SafetyCertificateOutlined, ShoppingCartOutlined, UserAddOutlined } from '@ant-design/icons';

import { HttpUtil, currencyFractionDigits, formatMoney } from '@/utils';

interface PortalAccount { id: number; email: string; state: string; emailVerifiedAt: number; csrfToken?: string }
interface Product { id: number; slug: string; name: string; description?: string; currency: string; amountMinor: number; active: boolean }
interface Order { orderId: string; paymentId: string; amount: number; amountMinor: number; currency: string; status: string; gatewayUrl?: string; payInfo?: string }
interface CustomerService { id: number; orderId: string; status: string; createdAt: number; fulfilledAt: number }

const csrfHeaders = (csrf: string) => ({ headers: { 'X-Phoenix-Customer-CSRF': csrf, 'Content-Type': 'application/json' }, silent: true });

/** Public, customer-only commercial portal. This does not share the operator SPA session. */
export default function CustomerPortalPage() {
  const queryClient = useQueryClient();
  const [account, setAccount] = useState<PortalAccount | null>(null);
  const [csrf, setCSRF] = useState('');
  const [busy, setBusy] = useState(false);
  const [links, setLinks] = useState<string[] | null>(null);
  const [messageApi, holder] = message.useMessage();

  const catalog = useQuery({
    queryKey: ['customer-portal', 'catalog'],
    queryFn: async () => {
      const result = await HttpUtil.get<Product[]>('/api/portal/catalog', undefined, { silent: true });
      if (!result.success || !result.obj) throw new Error(result.msg || 'Catalogue is unavailable.');
      return result.obj;
    },
    retry: false,
  });
  const orders = useQuery({
    queryKey: ['customer-portal', 'orders'],
    enabled: Boolean(account),
    queryFn: async () => {
      const result = await HttpUtil.get<Order[]>('/api/portal/orders', undefined, { silent: true });
      if (!result.success || !result.obj) throw new Error(result.msg || 'Orders are unavailable.');
      return result.obj;
    },
    retry: false,
  });
  const services = useQuery({
    queryKey: ['customer-portal', 'services'],
    enabled: Boolean(account),
    queryFn: async () => {
      const result = await HttpUtil.get<CustomerService[]>('/api/portal/services', undefined, { silent: true });
      if (!result.success || !result.obj) throw new Error(result.msg || 'Services are unavailable.');
      return result.obj;
    },
    retry: false,
  });

  async function authenticate(kind: 'login' | 'register', values: { email: string; password: string }) {
    setBusy(true);
    try {
      const result = await HttpUtil.post<PortalAccount>(`/api/portal/${kind}`, values, { headers: { 'Content-Type': 'application/json' }, silent: true });
      if (!result.success || !result.obj || !result.obj.csrfToken) {
        messageApi.error(result.msg || 'We could not sign you in.');
        return;
      }
      setAccount(result.obj);
      setCSRF(result.obj.csrfToken);
      queryClient.invalidateQueries({ queryKey: ['customer-portal', 'orders'] });
      queryClient.invalidateQueries({ queryKey: ['customer-portal', 'services'] });
      messageApi.success(kind === 'register' ? 'Your customer account is ready.' : 'Welcome back.');
    } finally { setBusy(false); }
  }

  async function createOrder(productId: number) {
    if (!csrf) return;
    setBusy(true);
    try {
      const result = await HttpUtil.post<Order>('/api/portal/orders', { productId }, csrfHeaders(csrf));
      if (!result.success || !result.obj) { messageApi.error(result.msg || 'Order could not be created.'); return; }
      const order = result.obj;
      queryClient.invalidateQueries({ queryKey: ['customer-portal', 'orders'] });
      if (order.gatewayUrl) window.open(order.gatewayUrl, '_blank', 'noopener,noreferrer');
      messageApi.success(order.gatewayUrl ? 'Your secure payment page was opened.' : 'Order created. Follow the payment instructions below.');
    } finally { setBusy(false); }
  }

  async function revealLinks(serviceId: number) {
    setBusy(true);
    try {
      const result = await HttpUtil.get<string[]>(`/api/portal/services/${serviceId}/links`, undefined, { silent: true });
      if (!result.success || !result.obj) { messageApi.error(result.msg || 'Connection links are temporarily unavailable.'); return; }
      setLinks(result.obj);
    } finally { setBusy(false); }
  }

  async function logout() {
    const result = await HttpUtil.post('/api/portal/logout', undefined, csrfHeaders(csrf));
    if (result.success) {
      setAccount(null); setCSRF(''); setLinks(null); queryClient.removeQueries({ queryKey: ['customer-portal', 'orders'] }); queryClient.removeQueries({ queryKey: ['customer-portal', 'services'] }); messageApi.success('You have been signed out.');
    } else messageApi.error(result.msg || 'Sign-out failed.');
  }

  return <main style={{ minHeight: '100vh', padding: '32px 16px', background: '#f5f7fb' }}>
    {holder}
    <div style={{ maxWidth: 1080, margin: '0 auto' }}>
      <Space direction="vertical" size={20} style={{ width: '100%' }}>
        <Card bordered={false} style={{ boxShadow: '0 8px 28px rgba(15,23,42,.08)' }}>
          <Row justify="space-between" align="middle" gutter={[16, 16]}>
            <Col><Space><SafetyCertificateOutlined style={{ color: '#1677ff', fontSize: 28 }} /><div><Typography.Title level={2} style={{ margin: 0 }}>Customer Portal</Typography.Title><Typography.Text type="secondary">Secure services, orders and payment handoffs.</Typography.Text></div></Space></Col>
            <Col>{account ? <Space><Typography.Text>{account.email}</Typography.Text><Button icon={<LogoutOutlined />} onClick={() => void logout()}>Sign out</Button></Space> : <Tag color="blue">Customer access</Tag>}</Col>
          </Row>
        </Card>

        {!account ? <Row gutter={[20, 20]}>
          {(['login', 'register'] as const).map((kind) => <Col xs={24} md={12} key={kind}><Card title={kind === 'login' ? 'Sign in' : 'Create your account'}>
            <Form layout="vertical" onFinish={(values) => void authenticate(kind, values)}>
              <Form.Item name="email" label="Email" rules={[{ required: true, type: 'email' }]}><Input autoComplete="email" /></Form.Item>
              <Form.Item name="password" label="Password" extra={kind === 'register' ? 'Use at least 12 characters.' : undefined} rules={[{ required: true, min: 12 }]}><Input.Password autoComplete={kind === 'login' ? 'current-password' : 'new-password'} /></Form.Item>
              <Button block type="primary" htmlType="submit" loading={busy} icon={kind === 'login' ? <LoginOutlined /> : <UserAddOutlined />}>{kind === 'login' ? 'Sign in securely' : 'Create secure account'}</Button>
            </Form>
          </Card></Col>)}
        </Row> : <Card title="Your orders" extra={<Button onClick={() => orders.refetch()}>Refresh</Button>}>
          {orders.isLoading ? <Spin /> : orders.data?.length ? <List dataSource={orders.data} renderItem={(order) => <List.Item><List.Item.Meta title={<Space><Typography.Text code>{order.orderId}</Typography.Text><Tag color={order.status === 'fulfilled' ? 'green' : 'blue'}>{order.status.replaceAll('_', ' ')}</Tag></Space>} description={`${formatMoney(order.amount, order.currency)} · payment ${order.paymentId}`} /></List.Item>} /> : <Result icon={<CheckCircleOutlined />} title="No orders yet" subTitle="Choose a service below to create your first secure order." />}
        </Card>}

        {account && <Card title="Your services" extra={<Button onClick={() => services.refetch()}>Refresh</Button>}>
          {services.isLoading ? <Spin /> : services.data?.length ? <List dataSource={services.data} renderItem={(service) => <List.Item actions={[service.status === 'active' ? <Button type="primary" icon={<LinkOutlined />} loading={busy} onClick={() => void revealLinks(service.id)}>Connection links</Button> : null]}><List.Item.Meta title={<Space><Typography.Text code>{service.orderId}</Typography.Text><Tag color={service.status === 'active' ? 'green' : 'orange'}>{service.status.replaceAll('_', ' ')}</Tag></Space>} description={service.status === 'active' ? 'Your service is ready. Reveal links only on a device you control.' : 'This service is being reconciled by the provider.'} /></List.Item>} /> : <Result icon={<CheckCircleOutlined />} title="No active services yet" subTitle="Paid orders appear here after secure fulfillment." />}
        </Card>}

        <Divider><ShoppingCartOutlined /> Service catalogue</Divider>
        {catalog.isLoading ? <Spin /> : catalog.isError ? <Alert type="error" showIcon message="Catalogue unavailable" description={(catalog.error as Error).message} /> : <Row gutter={[20, 20]}>{catalog.data?.map((product) => <Col xs={24} md={12} lg={8} key={product.id}><Card title={product.name} extra={<Tag color="geekblue">{product.slug}</Tag>} style={{ height: '100%' }} actions={account ? [<Button type="primary" loading={busy} onClick={() => void createOrder(product.id)}>Choose plan</Button>] : []}>
          <Typography.Paragraph type="secondary">{product.description || 'A managed, curated service plan.'}</Typography.Paragraph><Typography.Title level={3}>{formatMoney(product.amountMinor / 10 ** currencyFractionDigits(product.currency), product.currency)}</Typography.Title>{!account && <Typography.Text type="secondary">Sign in to place a secure order.</Typography.Text>}
        </Card></Col>)}</Row>}
      </Space>
      <Modal title="Your connection links" open={links !== null} onCancel={() => setLinks(null)} footer={<Button onClick={() => setLinks(null)}>Close</Button>}>
        <Alert type="warning" showIcon message="Treat these links like passwords" description="Anyone with a copied connection link may be able to use this service." style={{ marginBottom: 16 }} />
        <Space direction="vertical" style={{ width: '100%' }}>{links?.map((link) => <Typography.Paragraph key={link} copyable={{ text: link }} ellipsis={{ tooltip: link }}><Typography.Text code>{link}</Typography.Text></Typography.Paragraph>)}</Space>
      </Modal>
    </div>
  </main>;
}
