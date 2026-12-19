import { useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Alert, Button, Card, Descriptions, Empty, Form, Input, Modal, Popconfirm, Select, Space, Switch, Table, Tag, Tooltip, Typography } from 'antd';
import { CloudDownloadOutlined, CloudOutlined, DeleteOutlined, EditOutlined, LinkOutlined, PlusOutlined, ReloadOutlined, SafetyCertificateOutlined } from '@ant-design/icons';

import { keys } from '@/api/queryKeys';
import { HttpUtil } from '@/utils';
import { getMessage } from '@/utils/messageBus';

interface TunnelInstall {
  supported: boolean;
  installed: boolean;
  managedPath?: string;
  releaseVersion?: string;
  reason?: string;
}

interface TunnelRoute {
  id: number;
  connectorId: number;
  inboundId: number;
  hostname: string;
  remark: string;
  enabled: boolean;
  originPort: number;
  loopbackBound: boolean;
  ready: boolean;
  readinessReason?: string;
  dnsCnameExpected: string;
}

interface TunnelConnector {
  id: number;
  name: string;
  tunnelId: string;
  hasCredentials: boolean;
  enabled: boolean;
  status: string;
  pid: number;
  lastError?: string;
  lastObservedAt?: number;
  routes: TunnelRoute[];
}

interface TunnelInbound {
  inboundId: number;
  inboundTag: string;
  remark: string;
  protocol: string;
  port: number;
  network: string;
  security: string;
  enabled: boolean;
  local: boolean;
  eligible: boolean;
  reason?: string;
  originCertificateConfigured: boolean;
  listen: string;
  loopbackBound: boolean;
  strictTunnelRouteCount: number;
}

interface TunnelStatus {
  install: TunnelInstall;
  connectors: TunnelConnector[];
  inbounds: TunnelInbound[];
  eligibleInbounds: number;
  strictRoutes: number;
}

type ConnectorInput = { name: string; tunnelId: string; credentials?: string; enabled: boolean };
type RouteInput = { connectorId: number; inboundId: number; hostname: string; remark?: string };

const JSON_OPTIONS = { silent: true, headers: { 'Content-Type': 'application/json' } } as const;

function errorMessage(error: unknown, fallback: string): string {
  return error instanceof Error && error.message.trim() ? error.message : fallback;
}

function needsRecentAuthentication(messageText: string): boolean {
  return messageText.toLowerCase().includes('recent reauthentication required');
}

function statusColor(status: string): 'success' | 'processing' | 'warning' | 'error' | 'default' {
  if (status === 'healthy') return 'success';
  if (status === 'starting') return 'processing';
  if (status === 'degraded') return 'warning';
  if (status === 'error') return 'error';
  return 'default';
}

function transportLabel(row: TunnelInbound): string {
  return `${row.protocol.toUpperCase()} · ${row.network || '—'} · ${row.security || 'none'} · local :${row.port}`;
}

async function getStatus(): Promise<TunnelStatus> {
  const msg = await HttpUtil.get<TunnelStatus>('/panel/api/xray/tunnel-access/status', undefined, { silent: true });
  if (!msg.success || !msg.obj) throw new Error(msg.msg || 'Unable to load Cloudflare Tunnel status');
  return msg.obj;
}

export function EdgeAccessTab() {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const [connectorForm] = Form.useForm<ConnectorInput>();
  const [routeForm] = Form.useForm<RouteInput>();
  const [connectorOpen, setConnectorOpen] = useState(false);
  const [editingConnector, setEditingConnector] = useState<TunnelConnector | null>(null);
  const [routeOpen, setRouteOpen] = useState(false);
  const [actionError, setActionError] = useState('');
  const [reauthOpen, setReauthOpen] = useState(false);
  const [reauthPassword, setReauthPassword] = useState('');
  const [reauthCode, setReauthCode] = useState('');
  const [reauthError, setReauthError] = useState('');
  const [reauthing, setReauthing] = useState(false);
  const [pendingRetry, setPendingRetry] = useState<(() => Promise<void>) | null>(null);

  const statusQuery = useQuery({
    queryKey: keys.xray.edgeAccess(),
    queryFn: getStatus,
    staleTime: 8_000,
    refetchInterval: 10_000,
  });
  const status = statusQuery.data;

  const invalidate = async () => {
    await queryClient.invalidateQueries({ queryKey: keys.xray.edgeAccess() });
  };

  function reportActionError(error: unknown, retry?: () => Promise<void>) {
    const message = errorMessage(error, t('pages.xray.edgeAccess.actionFailed', 'The Cloudflare Tunnel action could not be completed.'));
    setActionError(message);
    getMessage().error(message);
    if (retry && needsRecentAuthentication(message)) {
      setPendingRetry(() => retry);
      setReauthError('');
      setReauthOpen(true);
    }
  }

  const installMutation = useMutation({
    mutationFn: async () => {
      const msg = await HttpUtil.post<TunnelInstall>('/panel/api/xray/tunnel-access/install', undefined, { silent: true });
      if (!msg.success || !msg.obj) throw new Error(msg.msg || 'Could not install cloudflared');
      return msg.obj;
    },
    onSuccess: async () => {
      setActionError('');
      getMessage().success(t('pages.xray.edgeAccess.installSucceeded', 'cloudflared was installed and connector reconciliation started.'));
      await invalidate();
    },
  });

  const connectorMutation = useMutation({
    mutationFn: async (input: ConnectorInput) => {
      const msg = await HttpUtil.post<TunnelConnector>('/panel/api/xray/tunnel-access/connectors', input, JSON_OPTIONS);
      if (!msg.success || !msg.obj) throw new Error(msg.msg || 'Could not save the Cloudflare connector');
      return msg.obj;
    },
    onSuccess: async () => {
      setActionError('');
      setConnectorOpen(false);
      setEditingConnector(null);
      connectorForm.resetFields();
      getMessage().success(t('pages.xray.edgeAccess.connectorSaved', 'Cloudflare named-tunnel connector saved.'));
      await invalidate();
    },
  });

  const updateConnectorMutation = useMutation({
    mutationFn: async ({ id, input }: { id: number; input: ConnectorInput }) => {
      const msg = await HttpUtil.post<TunnelConnector>(`/panel/api/xray/tunnel-access/connectors/${id}`, input, JSON_OPTIONS);
      if (!msg.success || !msg.obj) throw new Error(msg.msg || 'Could not update the Cloudflare connector');
      return msg.obj;
    },
    onSuccess: async () => {
      setActionError('');
      setConnectorOpen(false);
      setEditingConnector(null);
      connectorForm.resetFields();
      getMessage().success(t('pages.xray.edgeAccess.connectorUpdated', 'Cloudflare named-tunnel connector updated.'));
      await invalidate();
    },
  });

  const routeMutation = useMutation({
    mutationFn: async (input: RouteInput) => {
      const msg = await HttpUtil.post<TunnelRoute>('/panel/api/xray/tunnel-access/routes', input, JSON_OPTIONS);
      if (!msg.success || !msg.obj) throw new Error(msg.msg || 'Could not create the strict hostname route');
      return msg.obj;
    },
    onSuccess: async () => {
      setActionError('');
      setRouteOpen(false);
      routeForm.resetFields();
      getMessage().success(t('pages.xray.edgeAccess.routeSaved', 'Strict Tunnel route saved. The origin was moved to loopback and no direct subscription fallback is emitted.'));
      await invalidate();
    },
  });

  const deleteRouteMutation = useMutation({
    mutationFn: async (id: number) => {
      const msg = await HttpUtil.post(`/panel/api/xray/tunnel-access/routes/${id}/del`, undefined, { silent: true });
      if (!msg.success) throw new Error(msg.msg || 'Could not remove the strict hostname route');
    },
    onSuccess: async () => {
      setActionError('');
      getMessage().success(t('pages.xray.edgeAccess.routeRemoved', 'Strict Tunnel route removed.'));
      await invalidate();
    },
  });

  const deleteConnectorMutation = useMutation({
    mutationFn: async (id: number) => {
      const msg = await HttpUtil.post(`/panel/api/xray/tunnel-access/connectors/${id}/del`, undefined, { silent: true });
      if (!msg.success) throw new Error(msg.msg || 'Could not remove the Cloudflare connector');
    },
    onSuccess: async () => {
      setActionError('');
      getMessage().success(t('pages.xray.edgeAccess.connectorRemoved', 'Cloudflare connector removed.'));
      await invalidate();
    },
  });

  async function submitInstall() {
    try { await installMutation.mutateAsync(); } catch (error) { reportActionError(error, submitInstall); }
  }
  async function submitConnector() {
    const values = await connectorForm.validateFields();
    const input: ConnectorInput = { ...values, enabled: values.enabled ?? true };
    if (editingConnector && !input.credentials?.trim()) delete input.credentials;
    try {
      if (editingConnector) await updateConnectorMutation.mutateAsync({ id: editingConnector.id, input });
      else await connectorMutation.mutateAsync(input);
    } catch (error) {
      reportActionError(error, submitConnector);
    }
  }
  async function submitRoute() {
    const values = await routeForm.validateFields();
    try { await routeMutation.mutateAsync(values); } catch (error) { reportActionError(error, submitRoute); }
  }
  async function removeRoute(id: number) {
    try { await deleteRouteMutation.mutateAsync(id); } catch (error) { reportActionError(error, () => removeRoute(id)); }
  }
  async function removeConnector(id: number) {
    try { await deleteConnectorMutation.mutateAsync(id); } catch (error) { reportActionError(error, () => removeConnector(id)); }
  }

  async function confirmRecentAuthentication() {
    if (!reauthPassword) {
      setReauthError(t('pages.xray.edgeAccess.passwordRequired', 'Password is required.'));
      return;
    }
    setReauthing(true);
    setReauthError('');
    try {
      const msg = await HttpUtil.post('/reauth', { password: reauthPassword, twoFactorCode: reauthCode }, JSON_OPTIONS);
      if (!msg.success) {
        setReauthError(msg.msg || t('pages.xray.edgeAccess.reauthFailed', 'Could not confirm this sensitive action.'));
        return;
      }
      const retry = pendingRetry;
      setReauthPassword('');
      setReauthCode('');
      setReauthOpen(false);
      setPendingRetry(null);
      setActionError('');
      getMessage().success(t('pages.xray.edgeAccess.reauthSucceeded', 'Sensitive actions are confirmed for the next 10 minutes.'));
      if (retry) await retry();
    } finally {
      setReauthing(false);
    }
  }

  const eligibleInbounds = useMemo(() => status?.inbounds.filter((row) => row.eligible) ?? [], [status]);
  const canCreateRoute = !!status?.install.installed && status.connectors.some((row) => row.enabled && row.hasCredentials) && eligibleInbounds.length > 0;

  const routeColumns = [
    {
      title: t('pages.xray.edgeAccess.hostname', 'Public hostname'),
      dataIndex: 'hostname',
      render: (hostname: string, row: TunnelRoute) => (
        <Space direction="vertical" size={1}>
          <Typography.Text strong>{hostname}:443</Typography.Text>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>{row.remark}</Typography.Text>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>CNAME → {row.dnsCnameExpected}</Typography.Text>
        </Space>
      ),
    },
    {
      title: t('pages.xray.edgeAccess.origin', 'Strict origin'),
      key: 'origin',
      render: (_: unknown, row: TunnelRoute) => (
        <Space direction="vertical" size={2}>
          <Tag color={row.loopbackBound ? 'success' : 'error'}>{row.loopbackBound ? '127.0.0.1 bound' : 'not loopback bound'}</Tag>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>127.0.0.1:{row.originPort}</Typography.Text>
        </Space>
      ),
    },
    {
      title: t('pages.xray.edgeAccess.health', 'Reachability evidence'),
      key: 'health',
      render: (_: unknown, row: TunnelRoute) => (
        <Space direction="vertical" size={2}>
          <Tag color={row.ready ? 'success' : 'warning'}>{row.ready ? 'Ready — strict-only' : 'Withheld from subscriptions'}</Tag>
          {!row.ready && <Typography.Text type="secondary" style={{ fontSize: 12 }}>{row.readinessReason || 'Waiting for connector health'}</Typography.Text>}
        </Space>
      ),
    },
    {
      title: t('pages.xray.edgeAccess.actions', 'Actions'),
      key: 'actions',
      render: (_: unknown, row: TunnelRoute) => (
        <Popconfirm
          title={t('pages.xray.edgeAccess.removeRouteConfirm', 'Remove this strict route? If it is the final route for the inbound, its prior listener binding is restored.')}
          onConfirm={() => removeRoute(row.id)}
          okButtonProps={{ loading: deleteRouteMutation.isPending }}
        >
          <Button danger size="small" icon={<DeleteOutlined />}>{t('pages.xray.edgeAccess.remove', 'Remove')}</Button>
        </Popconfirm>
      ),
    },
  ];

  const inboundColumns = [
    {
      title: t('pages.xray.edgeAccess.inbound', 'Inbound'),
      key: 'inbound',
      render: (_: unknown, row: TunnelInbound) => (
        <Space direction="vertical" size={1}>
          <Typography.Text strong>{row.remark || row.inboundTag || `#${row.inboundId}`}</Typography.Text>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>{row.inboundTag}</Typography.Text>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>{transportLabel(row)}</Typography.Text>
        </Space>
      ),
    },
    {
      title: t('pages.xray.edgeAccess.compatibility', 'Tunnel compatibility'),
      key: 'compatibility',
      render: (_: unknown, row: TunnelInbound) => row.eligible ? (
        <Space direction="vertical" size={2}>
          <Tag color="success">{t('pages.xray.edgeAccess.compatible', 'Compatible')}</Tag>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>{row.strictTunnelRouteCount > 0 ? `${row.strictTunnelRouteCount} strict route(s)` : 'No strict route yet'}</Typography.Text>
        </Space>
      ) : (
        <Space direction="vertical" size={2}>
          <Tag>{t('pages.xray.edgeAccess.unsupported', 'Not supported')}</Tag>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>{row.reason || 'Not compatible with Cloudflare Tunnel'}</Typography.Text>
        </Space>
      ),
    },
    {
      title: t('pages.xray.edgeAccess.binding', 'Origin binding'),
      key: 'binding',
      render: (_: unknown, row: TunnelInbound) => <Tag color={row.loopbackBound ? 'success' : 'default'}>{row.loopbackBound ? 'loopback only' : row.listen || 'all interfaces'}</Tag>,
    },
  ];

  return (
    <Space direction="vertical" size={16} style={{ width: '100%' }}>
      <Alert
        type="info"
        showIcon
        icon={<SafetyCertificateOutlined />}
        message={t('pages.xray.edgeAccess.title', 'Cloudflare Tunnel — strict, panel-managed access')}
        description={t('pages.xray.edgeAccess.info', 'This runs a real local cloudflared named-tunnel connector. Each enabled route moves its compatible local Xray inbound to 127.0.0.1 and publishes only the Cloudflare hostname on port 443. There is no direct IP or hostname fallback in subscriptions; unhealthy connectors fail closed.')}
      />
      <Alert
        type="warning"
        showIcon
        message={t('pages.xray.edgeAccess.prerequisitesTitle', 'Required Cloudflare preparation')}
        description={t('pages.xray.edgeAccess.prerequisites', 'In Cloudflare Zero Trust, create a named tunnel and download its JSON credentials. For every hostname, create a proxied CNAME to TUNNEL-UUID.cfargotunnel.com. Paste the credentials only into the connector form below; PHOENIX encrypts them at rest, writes them as an owner-only file, and never returns them through this API. Token-mode tunnels are not accepted because their ingress rules are not panel-managed.')}
      />
      {actionError && <Alert type="error" showIcon closable onClose={() => setActionError('')} message={actionError} />}

      <Card size="small" title={t('pages.xray.edgeAccess.connectorRuntime', 'Connector runtime')} extra={<Button size="small" icon={<ReloadOutlined />} onClick={() => statusQuery.refetch()} loading={statusQuery.isFetching}>{t('pages.xray.edgeAccess.refresh', 'Refresh')}</Button>}>
        {statusQuery.isError ? <Alert type="error" showIcon message={errorMessage(statusQuery.error, 'Cloudflare Tunnel status could not be loaded.')} /> : (
          <Descriptions size="small" column={{ xs: 1, sm: 2, md: 3 }}>
            <Descriptions.Item label="cloudflared"><Tag color={status?.install.installed ? 'success' : 'warning'}>{status?.install.installed ? 'Installed' : 'Not installed'}</Tag></Descriptions.Item>
            <Descriptions.Item label="Managed path"><Typography.Text code>{status?.install.managedPath || 'Unavailable'}</Typography.Text></Descriptions.Item>
            <Descriptions.Item label="Strict routes">{status?.strictRoutes ?? 0}</Descriptions.Item>
          </Descriptions>
        )}
        {!status?.install.installed && status?.install.supported && (
          <Space style={{ marginTop: 12 }}>
            <Tooltip title={status.install.reason}><Button type="primary" icon={<CloudDownloadOutlined />} onClick={submitInstall} loading={installMutation.isPending}>{t('pages.xray.edgeAccess.install', 'Install verified cloudflared')}</Button></Tooltip>
            <Typography.Text type="secondary">{status.install.reason}</Typography.Text>
          </Space>
        )}
        {!status?.install.supported && <Alert style={{ marginTop: 12 }} type="error" showIcon message={status?.install.reason || 'This platform cannot use panel-managed cloudflared.'} />}
      </Card>

      <Card size="small" title={t('pages.xray.edgeAccess.connectors', 'Named-tunnel connectors')} extra={<Button icon={<PlusOutlined />} onClick={() => { setEditingConnector(null); connectorForm.resetFields(); connectorForm.setFieldsValue({ enabled: true }); setConnectorOpen(true); }} disabled={!status?.install.supported}>{t('pages.xray.edgeAccess.addConnector', 'Add connector')}</Button>}>
        {!status?.connectors.length ? <Empty description={t('pages.xray.edgeAccess.noConnectors', 'No Cloudflare named-tunnel connector has been configured.')} /> : (
          <Space direction="vertical" size={12} style={{ width: '100%' }}>
            {status.connectors.map((connector) => (
              <Card key={connector.id} size="small" type="inner" title={<Space><CloudOutlined /><span>{connector.name}</span><Tag color={statusColor(connector.status)}>{connector.status}</Tag></Space>} extra={<Space><Button size="small" icon={<EditOutlined />} onClick={() => { setEditingConnector(connector); connectorForm.resetFields(); connectorForm.setFieldsValue({ name: connector.name, tunnelId: connector.tunnelId, enabled: connector.enabled }); setConnectorOpen(true); }}>{t('pages.xray.edgeAccess.edit', 'Edit')}</Button><Popconfirm title={t('pages.xray.edgeAccess.removeConnectorConfirm', 'Remove this connector? Remove all of its hostname routes first.')} onConfirm={() => removeConnector(connector.id)}><Button danger size="small" icon={<DeleteOutlined />} disabled={connector.routes.length > 0}>{t('pages.xray.edgeAccess.remove', 'Remove')}</Button></Popconfirm></Space>}>
                <Space direction="vertical" size={4} style={{ width: '100%' }}>
                  <Typography.Text type="secondary">Tunnel ID: <Typography.Text code>{connector.tunnelId}</Typography.Text>{connector.pid ? ` · PID ${connector.pid}` : ''}</Typography.Text>
                  {connector.lastError && <Alert type={connector.status === 'error' ? 'error' : 'warning'} showIcon message={connector.lastError} />}
                  {connector.routes.length > 0 && <Table<TunnelRoute> size="small" rowKey="id" columns={routeColumns} dataSource={connector.routes} pagination={false} scroll={{ x: 800 }} />}
                </Space>
              </Card>
            ))}
          </Space>
        )}
      </Card>

      <Card size="small" title={t('pages.xray.edgeAccess.inboundsTitle', 'Compatible local Xray origins')} extra={<Tooltip title={canCreateRoute ? '' : t('pages.xray.edgeAccess.cannotRoute', 'Install cloudflared, add a connector with named-tunnel credentials, and choose a compatible local inbound first.')}><Button type="primary" icon={<LinkOutlined />} onClick={() => { routeForm.resetFields(); setRouteOpen(true); }} disabled={!canCreateRoute}>{t('pages.xray.edgeAccess.addRoute', 'Add strict hostname route')}</Button></Tooltip>}>
        {status?.inbounds.length ? <Table<TunnelInbound> rowKey="inboundId" columns={inboundColumns} dataSource={status.inbounds} pagination={false} scroll={{ x: 780 }} /> : <Empty description={t('pages.xray.edgeAccess.empty', 'No inbounds are available.')} />}
      </Card>

      <Modal title={editingConnector ? t('pages.xray.edgeAccess.editConnectorTitle', 'Edit Cloudflare named-tunnel connector') : t('pages.xray.edgeAccess.connectorTitle', 'Add Cloudflare named-tunnel connector')} open={connectorOpen} onCancel={() => { setConnectorOpen(false); setEditingConnector(null); }} onOk={submitConnector} okText={editingConnector ? t('pages.xray.edgeAccess.updateConnector', 'Update connector') : t('pages.xray.edgeAccess.saveConnector', 'Save connector')} confirmLoading={connectorMutation.isPending || updateConnectorMutation.isPending} destroyOnClose>
        <Alert type="warning" showIcon style={{ marginBottom: 16 }} message={t('pages.xray.edgeAccess.credentialsWarning', 'Paste only the named-tunnel JSON credentials downloaded from Cloudflare. They are encrypted at rest and never shown again.')} />
        <Form form={connectorForm} layout="vertical" initialValues={{ enabled: true }}>
          <Form.Item name="name" label={t('pages.xray.edgeAccess.connectorName', 'Connector name')} rules={[{ required: true, message: 'Enter a connector name' }]}><Input placeholder="primary-cloudflare-tunnel" autoComplete="off" /></Form.Item>
          <Form.Item name="tunnelId" label={t('pages.xray.edgeAccess.tunnelId', 'Cloudflare tunnel UUID')} rules={[{ required: true, message: 'Enter the tunnel UUID' }]}><Input placeholder="12345678-1234-1234-1234-123456789abc" autoComplete="off" /></Form.Item>
          <Form.Item name="enabled" label={t('pages.xray.edgeAccess.connectorEnabled', 'Connector enabled')} valuePropName="checked"><Switch checkedChildren={t('pages.xray.edgeAccess.enabled', 'Enabled')} unCheckedChildren={t('pages.xray.edgeAccess.disabled', 'Disabled')} /></Form.Item>
          <Form.Item name="credentials" label={t('pages.xray.edgeAccess.credentials', 'Named-tunnel credentials JSON')} rules={[{ required: !editingConnector, message: 'Paste the JSON credentials' }]} extra={editingConnector ? t('pages.xray.edgeAccess.credentialsUnchanged', 'Leave blank to keep the encrypted credentials currently stored for this connector.') : undefined}><Input.TextArea rows={7} spellCheck={false} autoComplete="off" placeholder={'{"AccountTag":"…","TunnelSecret":"…","TunnelID":"…"}'} /></Form.Item>
        </Form>
      </Modal>

      <Modal title={t('pages.xray.edgeAccess.routeTitle', 'Add strict Cloudflare hostname route')} open={routeOpen} onCancel={() => setRouteOpen(false)} onOk={submitRoute} okText={t('pages.xray.edgeAccess.saveRoute', 'Move origin to loopback and save')} confirmLoading={routeMutation.isPending} destroyOnClose>
        <Alert type="warning" showIcon style={{ marginBottom: 16 }} message={t('pages.xray.edgeAccess.strictWarning', 'This changes the selected Xray inbound to listen only on 127.0.0.1 and restarts Xray. Its subscription will publish only this Cloudflare hostname after the connector becomes healthy.')} />
        <Form form={routeForm} layout="vertical">
          <Form.Item name="connectorId" label={t('pages.xray.edgeAccess.connector', 'Connector')} rules={[{ required: true, message: 'Choose a connector' }]}><Select options={(status?.connectors ?? []).filter((row) => row.enabled && row.hasCredentials).map((row) => ({ value: row.id, label: `${row.name} (${row.tunnelId})` }))} /></Form.Item>
          <Form.Item name="inboundId" label={t('pages.xray.edgeAccess.selectInbound', 'Compatible local inbound')} rules={[{ required: true, message: 'Choose an inbound' }]}><Select options={eligibleInbounds.map((row) => ({ value: row.inboundId, label: `${row.remark || row.inboundTag} — ${transportLabel(row)}` }))} /></Form.Item>
          <Form.Item name="hostname" label={t('pages.xray.edgeAccess.hostname', 'Public hostname')} rules={[{ required: true, message: 'Enter the proxied hostname' }]} extra={t('pages.xray.edgeAccess.hostnameHint', 'Example: edge.example.com. Enter a hostname, not a URL or IP address.')}><Input placeholder="edge.example.com" autoComplete="off" /></Form.Item>
          <Form.Item name="remark" label={t('pages.xray.edgeAccess.remark', 'Subscription label')}><Input placeholder="Cloudflare Tunnel" maxLength={96} /></Form.Item>
        </Form>
      </Modal>

      <Modal title={t('pages.xray.edgeAccess.reauthTitle', 'Confirm sensitive Cloudflare Tunnel action')} open={reauthOpen} onCancel={() => { setReauthOpen(false); setPendingRetry(null); }} onOk={confirmRecentAuthentication} okText={t('pages.xray.edgeAccess.confirmIdentity', 'Confirm identity')} confirmLoading={reauthing} destroyOnClose>
        <Typography.Paragraph>{t('pages.xray.edgeAccess.reauthDescription', 'Confirm your password to change Cloudflare credentials, connector lifecycle, or strict routes. This verification is valid for 10 minutes and does not log you out.')}</Typography.Paragraph>
        {reauthError && <Alert type="error" showIcon message={reauthError} style={{ marginBottom: 12 }} />}
        <Input.Password value={reauthPassword} onChange={(event) => setReauthPassword(event.target.value)} placeholder={t('pages.xray.edgeAccess.currentPassword', 'Current password')} autoComplete="current-password" />
        <Input value={reauthCode} onChange={(event) => setReauthCode(event.target.value)} placeholder={t('pages.xray.edgeAccess.authenticationCode', 'Two-factor or recovery code, if enabled')} autoComplete="one-time-code" style={{ marginTop: 12 }} />
      </Modal>
    </Space>
  );
}
