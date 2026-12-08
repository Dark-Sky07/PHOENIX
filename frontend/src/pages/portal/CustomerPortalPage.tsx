import { useEffect, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Alert, Button, Card, Col, Divider, Form, Input, List, Modal, Result, Row, Select, Space, Spin, Tag, Typography, message } from 'antd';
import { CheckCircleOutlined, CustomerServiceOutlined, FileTextOutlined, LinkOutlined, LoginOutlined, LogoutOutlined, SafetyCertificateOutlined, ShoppingCartOutlined, UserAddOutlined } from '@ant-design/icons';

import { HttpUtil, currencyFractionDigits, formatMoney } from '@/utils';
import { useMediaQuery } from '@/hooks/useMediaQuery';

interface PortalAccount { id: number; email: string; state: string; emailVerifiedAt: number; csrfToken?: string }
interface Product { id: number; slug: string; name: string; description?: string; currency: string; amountMinor: number; active: boolean }
interface Order { orderId: string; paymentId: string; amount: number; amountMinor: number; currency: string; status: string; gatewayUrl?: string; payInfo?: string }
interface CustomerService { id: number; orderId: string; status: string; createdAt: number; fulfilledAt: number }
interface NotificationEndpoint { id: number; channel: string; enabled: boolean; verifiedAt: number; verificationExpiresAt?: number; createdAt: number }
interface NotificationDelivery { id: number; endpointId: number; channel: string; event: string; subject: string; status: string; attempts: number; lastError?: string; createdAt: number; deliveredAt: number }
interface Receipt { number: string; orderId: string; paymentId: string; amountMinor: number; currency: string; gateway: string; issuedAt: number }
interface SupportTicket { id: number; customerAccountId: number; subject: string; status: string; createdAt: number; updatedAt: number }
interface SupportMessage { id: number; ticketId: number; senderRole: 'customer' | 'admin' | string; message: string; createdAt: number }
interface SupportThread { ticket: SupportTicket; messages: SupportMessage[] }

const csrfHeaders = (csrf: string) => ({ headers: { 'X-Phoenix-Customer-CSRF': csrf, 'Content-Type': 'application/json' }, silent: true });

/** Public, customer-only commercial portal. This does not share the operator SPA session. */
export default function CustomerPortalPage() {
  const queryClient = useQueryClient();
  const { isMobile } = useMediaQuery();
  const [account, setAccount] = useState<PortalAccount | null>(null);
  const [csrf, setCSRF] = useState('');
  const [busy, setBusy] = useState(false);
  const [links, setLinks] = useState<string[] | null>(null);
  const [selectedTicket, setSelectedTicket] = useState<number | null>(null);
  const [newTicketOpen, setNewTicketOpen] = useState(false);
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
  const endpoints = useQuery({
    queryKey: ['customer-portal', 'notification-endpoints'], enabled: Boolean(account),
    queryFn: async () => { const result = await HttpUtil.get<NotificationEndpoint[]>('/api/portal/notifications/endpoints', undefined, { silent: true }); if (!result.success || !result.obj) throw new Error(result.msg || 'Notification destinations are unavailable.'); return result.obj; }, retry: false,
  });
  const deliveries = useQuery({
    queryKey: ['customer-portal', 'notification-deliveries'], enabled: Boolean(account),
    queryFn: async () => { const result = await HttpUtil.get<NotificationDelivery[]>('/api/portal/notifications/deliveries', undefined, { silent: true }); if (!result.success || !result.obj) throw new Error(result.msg || 'Notification history is unavailable.'); return result.obj; }, retry: false,
  });
  const receipts = useQuery({
    queryKey: ['customer-portal', 'receipts'], enabled: Boolean(account),
    queryFn: async () => { const result = await HttpUtil.get<Receipt[]>('/api/portal/receipts', undefined, { silent: true }); if (!result.success || !result.obj) throw new Error(result.msg || 'Receipts are unavailable.'); return result.obj; }, retry: false,
  });
  const supportTickets = useQuery({
    queryKey: ['customer-portal', 'support'], enabled: Boolean(account),
    queryFn: async () => { const result = await HttpUtil.get<SupportTicket[]>('/api/portal/support', undefined, { silent: true }); if (!result.success || !result.obj) throw new Error(result.msg || 'Support threads are unavailable.'); return result.obj; }, retry: false,
  });
  const supportThread = useQuery({
    queryKey: ['customer-portal', 'support', selectedTicket], enabled: Boolean(account && selectedTicket),
    queryFn: async () => { const result = await HttpUtil.get<SupportThread>(`/api/portal/support/${selectedTicket}`, undefined, { silent: true }); if (!result.success || !result.obj) throw new Error(result.msg || 'Support conversation is unavailable.'); return result.obj; }, retry: false,
  });

  useEffect(() => {
    let active = true;
    void (async () => {
      const result = await HttpUtil.get<PortalAccount>('/api/portal/me', undefined, { silent: true });
      if (active && result.success && result.obj?.csrfToken) {
        setAccount(result.obj);
        setCSRF(result.obj.csrfToken);
      }
    })();
    return () => { active = false; };
  }, []);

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

  async function addEndpoint(values: { channel: string; address: string }) {
    if (!csrf) return;
    setBusy(true);
    try {
      const result = await HttpUtil.post<NotificationEndpoint>('/api/portal/notifications/endpoints', values, csrfHeaders(csrf));
      if (!result.success) { messageApi.error(result.msg || 'Notification destination could not be added.'); return; }
      messageApi.success('Verification code queued. Enter it below after it arrives.');
      queryClient.invalidateQueries({ queryKey: ['customer-portal', 'notification-endpoints'] }); queryClient.invalidateQueries({ queryKey: ['customer-portal', 'notification-deliveries'] });
    } finally { setBusy(false); }
  }

  async function verifyEndpoint(id: number, code: string) {
    setBusy(true);
    try {
      const result = await HttpUtil.post(`/api/portal/notifications/endpoints/${id}/verify`, { code }, csrfHeaders(csrf));
      if (!result.success) { messageApi.error(result.msg || 'Verification failed.'); return; }
      messageApi.success('Notification destination verified.'); queryClient.invalidateQueries({ queryKey: ['customer-portal', 'notification-endpoints'] });
    } finally { setBusy(false); }
  }

  async function deleteEndpoint(id: number) {
    setBusy(true);
    try {
      const result = await HttpUtil.post(`/api/portal/notifications/endpoints/${id}/delete`, undefined, csrfHeaders(csrf));
      if (!result.success) { messageApi.error(result.msg || 'Destination could not be removed.'); return; }
      queryClient.invalidateQueries({ queryKey: ['customer-portal', 'notification-endpoints'] }); queryClient.invalidateQueries({ queryKey: ['customer-portal', 'notification-deliveries'] });
    } finally { setBusy(false); }
  }

  async function createSupportTicket(values: { subject: string; message: string }) {
    if (!csrf) return;
    setBusy(true);
    try {
      const result = await HttpUtil.post<SupportThread>('/api/portal/support', values, csrfHeaders(csrf));
      if (!result.success || !result.obj) { messageApi.error(result.msg || 'Support request could not be created.'); return; }
      setNewTicketOpen(false);
      setSelectedTicket(result.obj.ticket.id);
      queryClient.invalidateQueries({ queryKey: ['customer-portal', 'support'] });
      queryClient.invalidateQueries({ queryKey: ['customer-portal', 'support', result.obj.ticket.id] });
      messageApi.success('Your support request is open. Replies stay in this secure Portal thread.');
    } finally { setBusy(false); }
  }

  async function replySupportTicket(message: string) {
    if (!csrf || !selectedTicket) return;
    setBusy(true);
    try {
      const result = await HttpUtil.post<SupportMessage>(`/api/portal/support/${selectedTicket}/reply`, { message }, csrfHeaders(csrf));
      if (!result.success) { messageApi.error(result.msg || 'Support reply could not be sent.'); return; }
      queryClient.invalidateQueries({ queryKey: ['customer-portal', 'support'] });
      queryClient.invalidateQueries({ queryKey: ['customer-portal', 'support', selectedTicket] });
      messageApi.success('Your reply was added to the support thread.');
    } finally { setBusy(false); }
  }

  async function logout() {
    const result = await HttpUtil.post('/api/portal/logout', undefined, csrfHeaders(csrf));
    if (result.success) {
      setAccount(null); setCSRF(''); setLinks(null); setSelectedTicket(null); setNewTicketOpen(false); queryClient.removeQueries({ queryKey: ['customer-portal', 'orders'] }); queryClient.removeQueries({ queryKey: ['customer-portal', 'services'] }); queryClient.removeQueries({ queryKey: ['customer-portal', 'notification-endpoints'] }); queryClient.removeQueries({ queryKey: ['customer-portal', 'notification-deliveries'] }); queryClient.removeQueries({ queryKey: ['customer-portal', 'receipts'] }); queryClient.removeQueries({ queryKey: ['customer-portal', 'support'] }); messageApi.success('You have been signed out.');
    } else messageApi.error(result.msg || 'Sign-out failed.');
  }

  return <main style={{ minHeight: '100vh', padding: isMobile ? '20px 12px' : '32px 16px', background: '#f5f7fb' }}>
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

        {account && <Card title="Payment receipts" extra={<Button onClick={() => receipts.refetch()}>Refresh</Button>}>
          <Alert type="info" showIcon icon={<FileTextOutlined />} message="Payment evidence" description="Receipts confirm completed payment evidence. They are not tax invoices." style={{ marginBottom: 16 }} />
          {receipts.isLoading ? <Spin /> : receipts.data?.length ? <List dataSource={receipts.data} renderItem={(receipt) => <List.Item><List.Item.Meta title={<Space><Typography.Text code>{receipt.number}</Typography.Text><Tag color="green">paid</Tag></Space>} description={`${formatMoney(receipt.amountMinor / 10 ** currencyFractionDigits(receipt.currency), receipt.currency)} · ${receipt.gateway} · order ${receipt.orderId} · issued ${new Date(receipt.issuedAt).toLocaleString()}`} /></List.Item>} /> : <Typography.Text type="secondary">Completed payments will appear here as receipts.</Typography.Text>}
        </Card>}

        {account && <Card title="Customer support" extra={<Space><Button onClick={() => supportTickets.refetch()}>Refresh</Button><Button type="primary" icon={<CustomerServiceOutlined />} onClick={() => setNewTicketOpen(true)}>New request</Button></Space>}>
          <Alert type="info" showIcon message="Private support threads" description="Messages stay inside this Portal. If a panel operator replies, a generic notification can alert your verified destinations without including the conversation." style={{ marginBottom: 16 }} />
          {supportTickets.isLoading ? <Spin /> : supportTickets.data?.length ? <List dataSource={supportTickets.data} renderItem={(ticket) => <List.Item actions={[<Button size="small" onClick={() => setSelectedTicket(ticket.id)}>Open thread</Button>]}><List.Item.Meta title={<Space><Typography.Text strong>{ticket.subject}</Typography.Text><Tag color={ticket.status === 'closed' ? 'default' : ticket.status === 'answered' ? 'green' : 'blue'}>{ticket.status.replaceAll('_', ' ')}</Tag></Space>} description={`Updated ${new Date(ticket.updatedAt).toLocaleString()}`} /></List.Item>} /> : <Typography.Text type="secondary">No support requests yet. Open one when you need help with a service or order.</Typography.Text>}
        </Card>}

        {account && <Card title="Notifications" extra={<Button onClick={() => { void endpoints.refetch(); void deliveries.refetch(); }}>Refresh</Button>}>
          <Alert type="info" showIcon message="Choose where we can send order and service updates" description="Email, Telegram chat IDs, and SMS numbers are encrypted. A verification code proves you control each destination." style={{ marginBottom: 16 }} />
          <Form layout={isMobile ? 'vertical' : 'inline'} onFinish={(values) => void addEndpoint(values)} style={{ marginBottom: 16 }}>
            <Form.Item name="channel" rules={[{ required: true }]}><Select style={{ width: isMobile ? '100%' : undefined, minWidth: isMobile ? 0 : 130 }} placeholder="Channel" options={[{ value: 'email', label: 'Email' }, { value: 'telegram', label: 'Telegram chat ID' }, { value: 'sms', label: 'SMS' }]} /></Form.Item>
            <Form.Item name="address" rules={[{ required: true }]}><Input style={{ width: isMobile ? '100%' : undefined, minWidth: isMobile ? 0 : 260 }} placeholder="Email, chat ID, or +E.164 number" /></Form.Item>
            <Button block={isMobile} type="primary" htmlType="submit" loading={busy}>Add destination</Button>
          </Form>
          {endpoints.isLoading ? <Spin /> : <List size="small" dataSource={endpoints.data || []} locale={{ emptyText: 'No notification destinations yet.' }} renderItem={(endpoint) => <List.Item actions={[endpoint.enabled ? <Button danger size="small" loading={busy} onClick={() => void deleteEndpoint(endpoint.id)}>Remove</Button> : <Form layout="inline" onFinish={(values) => void verifyEndpoint(endpoint.id, values.code)}><Form.Item name="code" rules={[{ required: true, len: 6 }]}><Input size="small" maxLength={6} placeholder="6-digit code" /></Form.Item><Button size="small" htmlType="submit" loading={busy}>Verify</Button></Form>]}><List.Item.Meta title={<Space><Tag color={endpoint.channel === 'email' ? 'blue' : endpoint.channel === 'telegram' ? 'cyan' : 'purple'}>{endpoint.channel}</Tag><Tag color={endpoint.enabled ? 'green' : 'orange'}>{endpoint.enabled ? 'verified' : 'verification pending'}</Tag></Space>} description={endpoint.enabled ? 'Enabled for customer order and service updates.' : 'Code expires in 15 minutes.'} /></List.Item>} />}
          {deliveries.data?.length ? <Typography.Paragraph type="secondary" style={{ marginTop: 12 }}>Latest delivery: {deliveries.data[0].event.replaceAll('.', ' ')} · {deliveries.data[0].status}{deliveries.data[0].lastError ? ` · ${deliveries.data[0].lastError}` : ''}</Typography.Paragraph> : null}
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
      <Modal title="Open a support request" open={newTicketOpen} onCancel={() => setNewTicketOpen(false)} footer={null} destroyOnHidden>
        <Form layout="vertical" onFinish={(values: { subject: string; message: string }) => void createSupportTicket(values)}>
          <Form.Item name="subject" label="Subject" rules={[{ required: true, whitespace: true, max: 160 }]}><Input autoFocus maxLength={160} /></Form.Item>
          <Form.Item name="message" label="How can we help?" rules={[{ required: true, whitespace: true, max: 4096 }]}><Input.TextArea rows={6} maxLength={4096} showCount /></Form.Item>
          <Button type="primary" htmlType="submit" loading={busy}>Open secure support thread</Button>
        </Form>
      </Modal>
      <Modal title={supportThread.data ? `Support: ${supportThread.data.ticket.subject}` : 'Support thread'} open={selectedTicket !== null} onCancel={() => setSelectedTicket(null)} footer={<Button onClick={() => setSelectedTicket(null)}>Close</Button>} width={720} destroyOnHidden>
        {supportThread.isLoading ? <div style={{ textAlign: 'center', padding: 32 }}><Spin /></div> : supportThread.isError ? <Result status="error" title="Support thread unavailable" subTitle={(supportThread.error as Error).message} extra={<Button onClick={() => supportThread.refetch()}>Retry</Button>} /> : supportThread.data ? <Space direction="vertical" size={16} style={{ width: '100%' }}>
          <Alert type={supportThread.data.ticket.status === 'closed' ? 'warning' : 'info'} showIcon message={supportThread.data.ticket.status === 'closed' ? 'This support thread is closed' : 'Private customer support conversation'} description={supportThread.data.ticket.status === 'closed' ? 'You can read this conversation, but cannot add another reply.' : 'Only you and the panel support operator can read messages in this thread.'} />
          <List bordered dataSource={supportThread.data.messages} renderItem={(entry) => <List.Item><List.Item.Meta title={<Space><Tag color={entry.senderRole === 'admin' ? 'blue' : 'gold'}>{entry.senderRole === 'admin' ? 'Support operator' : 'You'}</Tag><Typography.Text type="secondary">{new Date(entry.createdAt).toLocaleString()}</Typography.Text></Space>} description={<Typography.Paragraph style={{ whiteSpace: 'pre-wrap', marginBottom: 0 }}>{entry.message}</Typography.Paragraph>} /></List.Item>} />
          {supportThread.data.ticket.status !== 'closed' && <Form layout="vertical" onFinish={(values: { message: string }) => void replySupportTicket(values.message)}>
            <Form.Item name="message" label="Add a reply" rules={[{ required: true, whitespace: true, max: 4096 }]}><Input.TextArea rows={4} maxLength={4096} showCount /></Form.Item>
            <Button type="primary" htmlType="submit" loading={busy}>Send reply</Button>
          </Form>}
        </Space> : null}
      </Modal>
    </div>
  </main>;
}
