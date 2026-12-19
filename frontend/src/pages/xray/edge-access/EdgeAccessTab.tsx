import { useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Alert, Button, Descriptions, Empty, Form, Input, Modal, Popconfirm, Select, Space, Table, Tag, Tooltip, Typography } from 'antd';
import { CloudOutlined, DeleteOutlined, PlusOutlined, ReloadOutlined, SafetyCertificateOutlined } from '@ant-design/icons';

import { keys } from '@/api/queryKeys';
import { HttpUtil } from '@/utils';
import { getMessage } from '@/utils/messageBus';

interface EdgeAccessProfile {
  id: string;
  hostname: string;
  sni: string;
  port: number;
  remark: string;
}

interface EdgeAccessInbound {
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
  directFallback: boolean;
  profiles: EdgeAccessProfile[];
  manualExternalProxyCount: number;
}

interface EdgeAccessStatus {
  eligibleInbounds: number;
  stagedProfiles: number;
  inbounds: EdgeAccessInbound[];
}

type EdgeAccessStageInput = { inboundId: number; hostname: string; remark?: string };
type EdgeAccessDeleteInput = { inboundId: number; profileId: string };
type PendingEdgeAction =
  | { kind: 'stage'; input: EdgeAccessStageInput }
  | { kind: 'delete'; input: EdgeAccessDeleteInput };

function errorMessage(error: unknown, fallback: string): string {
  return error instanceof Error && error.message.trim() ? error.message : fallback;
}

function requiresRecentReauthentication(messageText: string): boolean {
  return messageText.toLowerCase().includes('recent reauthentication required');
}

async function getStatus(): Promise<EdgeAccessStatus> {
  const msg = await HttpUtil.get<EdgeAccessStatus>('/panel/api/xray/edge-access/status', undefined, { silent: true });
  if (!msg.success || !msg.obj) throw new Error(msg.msg || 'Unable to load Cloudflare Edge Access status');
  return msg.obj;
}

async function stageProfile(input: EdgeAccessStageInput): Promise<EdgeAccessInbound> {
  // setupAxios deliberately form-encodes legacy panel POSTs by default. This
  // endpoint uses Gin's ShouldBindJSON, so without this explicit content type
  // the server receives `inboundId=…&hostname=…`, rejects it as invalid JSON,
  // and no profile is ever staged.
  const msg = await HttpUtil.post<EdgeAccessInbound>('/panel/api/xray/edge-access/profiles', input, {
    silent: true,
    headers: { 'Content-Type': 'application/json' },
  });
  if (!msg.success || !msg.obj) throw new Error(msg.msg || 'Unable to stage Cloudflare edge profile');
  return msg.obj;
}

async function deleteProfile(input: EdgeAccessDeleteInput): Promise<EdgeAccessInbound> {
  const msg = await HttpUtil.post<EdgeAccessInbound>(`/panel/api/xray/edge-access/inbounds/${input.inboundId}/profiles/${encodeURIComponent(input.profileId)}/del`, undefined, { silent: true });
  if (!msg.success || !msg.obj) throw new Error(msg.msg || 'Unable to remove Cloudflare edge profile');
  return msg.obj;
}

function transportLabel(row: EdgeAccessInbound): string {
  return `${row.protocol.toUpperCase()} · ${row.network || '—'} · ${row.security || 'none'} · :${row.port}`;
}

export function EdgeAccessTab() {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const statusQuery = useQuery({
    queryKey: keys.xray.edgeAccess(),
    queryFn: getStatus,
    staleTime: 20_000,
  });
  const [form] = Form.useForm<EdgeAccessStageInput>();
  const [stageOpen, setStageOpen] = useState(false);
  const [actionError, setActionError] = useState('');
  const [reauthOpen, setReauthOpen] = useState(false);
  const [reauthPassword, setReauthPassword] = useState('');
  const [reauthCode, setReauthCode] = useState('');
  const [reauthError, setReauthError] = useState('');
  const [reauthing, setReauthing] = useState(false);
  const [pendingReauthAction, setPendingReauthAction] = useState<PendingEdgeAction | null>(null);

  function handleActionError(error: unknown, action: PendingEdgeAction) {
    const message = errorMessage(error, t('pages.xray.edgeAccess.actionFailed', 'The Cloudflare Edge Access action could not be completed.'));
    // A staging failure otherwise remains behind the open modal, which made
    // invalid requests look like a button that silently did nothing. Surface
    // the exact server or transport error immediately as well as in the modal.
    setActionError(message);
    getMessage().error(message);
    if (requiresRecentReauthentication(message)) {
      setPendingReauthAction(action);
      setReauthError('');
      setReauthOpen(true);
    }
  }

  const stageMutation = useMutation({
    mutationFn: stageProfile,
    onSuccess: async () => {
      setActionError('');
      setPendingReauthAction(null);
      setStageOpen(false);
      form.resetFields();
      getMessage().success(t('pages.xray.edgeAccess.stageSucceeded', 'Cloudflare hostname staged. The direct fallback remains available in subscriptions.'));
      await queryClient.invalidateQueries({ queryKey: keys.xray.edgeAccess() });
    },
    onError: (error, input) => handleActionError(error, { kind: 'stage', input }),
  });
  const deleteMutation = useMutation({
    mutationFn: deleteProfile,
    onSuccess: async () => {
      setActionError('');
      setPendingReauthAction(null);
      getMessage().success(t('pages.xray.edgeAccess.removeSucceeded', 'Cloudflare subscription alternative removed.'));
      await queryClient.invalidateQueries({ queryKey: keys.xray.edgeAccess() });
    },
    onError: (error, input) => handleActionError(error, { kind: 'delete', input }),
  });

  async function confirmRecentAuthentication() {
    if (!reauthPassword) {
      setReauthError(t('pages.xray.edgeAccess.passwordRequired', 'Password is required.'));
      return;
    }
    setReauthing(true);
    setReauthError('');
    try {
      const msg = await HttpUtil.post('/reauth', {
        password: reauthPassword,
        twoFactorCode: reauthCode,
      }, { silent: true });
      if (!msg.success) {
        setReauthError(msg.msg || t('pages.xray.edgeAccess.reauthFailed', 'Could not confirm this sensitive action.'));
        return;
      }
      const action = pendingReauthAction;
      setReauthPassword('');
      setReauthCode('');
      setReauthOpen(false);
      setPendingReauthAction(null);
      setActionError('');
      getMessage().success(t('pages.xray.edgeAccess.reauthSucceeded', 'Sensitive actions are confirmed for the next 10 minutes.'));
      if (action?.kind === 'stage') stageMutation.mutate(action.input);
      if (action?.kind === 'delete') deleteMutation.mutate(action.input);
    } finally {
      setReauthing(false);
    }
  }

  function cancelRecentAuthentication() {
    setReauthOpen(false);
    setReauthPassword('');
    setReauthCode('');
    setReauthError('');
    setPendingReauthAction(null);
  }

  const eligible = useMemo(() => statusQuery.data?.inbounds.filter((row) => row.eligible) ?? [], [statusQuery.data]);
  const rows = statusQuery.data?.inbounds ?? [];
  const noEligibleInbounds = !statusQuery.isLoading && !statusQuery.isError && rows.length > 0 && eligible.length === 0;
  const stageDisabledReason = statusQuery.isError
    ? t('pages.xray.edgeAccess.statusLoadFailed', 'Cloudflare Edge Access status could not be loaded. Refresh and resolve the displayed error before staging.')
    : t('pages.xray.edgeAccess.noEligible', 'No eligible inbound is available. Use a local enabled VLESS, VMess, or Trojan inbound on TLS port 443 with WebSocket or gRPC and an origin certificate.');

  const columns = [
    {
      title: t('pages.xray.edgeAccess.inbound', 'Inbound'),
      key: 'inbound',
      render: (_: unknown, row: EdgeAccessInbound) => (
        <Space direction="vertical" size={1}>
          <Typography.Text strong>{row.remark || row.inboundTag || `#${row.inboundId}`}</Typography.Text>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>{row.inboundTag}</Typography.Text>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>{transportLabel(row)}</Typography.Text>
        </Space>
      ),
    },
    {
      title: t('pages.xray.edgeAccess.compatibility', 'Cloudflare compatibility'),
      key: 'compatibility',
      render: (_: unknown, row: EdgeAccessInbound) => row.eligible ? (
        <Space direction="vertical" size={2}>
          <Tag color="success">{t('pages.xray.edgeAccess.compatible', 'Compatible')}</Tag>
          {!row.originCertificateConfigured && <Typography.Text type="warning" style={{ fontSize: 12 }}>
            {t('pages.xray.edgeAccess.certMissing', 'No inbound certificate was detected. Configure the Cloudflare-to-origin TLS certificate before enabling the DNS route.')}
          </Typography.Text>}
        </Space>
      ) : (
        <Space direction="vertical" size={2}>
          <Tag>{t('pages.xray.edgeAccess.directOnly', 'Direct only')}</Tag>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>{row.reason || 'Not compatible with Cloudflare edge access'}</Typography.Text>
        </Space>
      ),
    },
    {
      title: t('pages.xray.edgeAccess.profiles', 'Staged edge endpoints'),
      key: 'profiles',
      render: (_: unknown, row: EdgeAccessInbound) => row.profiles.length > 0 ? (
        <Space direction="vertical" size={4}>
          {row.profiles.map((profile) => (
            <Space key={profile.id} wrap>
              <Tag color="blue">{profile.hostname}:443</Tag>
              <Typography.Text type="secondary">{profile.remark}</Typography.Text>
              <Popconfirm
                title={t('pages.xray.edgeAccess.removeConfirm', 'Remove this Cloudflare subscription alternative? Direct profiles and manually-created alternatives stay unchanged.')}
                onConfirm={() => {
                  setActionError('');
                  deleteMutation.mutate({ inboundId: row.inboundId, profileId: profile.id });
                }}
              >
                <Button type="text" danger size="small" icon={<DeleteOutlined />} loading={deleteMutation.isPending}>
                  {t('delete', 'Delete')}
                </Button>
              </Popconfirm>
            </Space>
          ))}
          {row.directFallback && <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {t('pages.xray.edgeAccess.directRetained', 'A clearly-labelled direct fallback is included beside every staged edge endpoint.')}
          </Typography.Text>}
        </Space>
      ) : <Typography.Text type="secondary">—</Typography.Text>,
    },
  ];

  return (
    <Space direction="vertical" size="large" style={{ width: '100%' }}>
      <Alert
        showIcon
        type="info"
        icon={<CloudOutlined />}
        message={t('pages.xray.edgeAccess.title', 'Cloudflare Edge Access — staged subscription alternatives')}
        description={t('pages.xray.edgeAccess.info', 'Use a Cloudflare-proxied hostname you control for compatible TLS WebSocket or gRPC inbounds. PHOENIX publishes it as an additional client endpoint and retains the direct profile. This page never asks for a Cloudflare API token, changes DNS, starts a tunnel, restarts Xray, or promises reachability on every network.')}
      />
      <Alert
        showIcon
        type="warning"
        icon={<SafetyCertificateOutlined />}
        message={t('pages.xray.edgeAccess.prerequisitesTitle', 'Before staging an endpoint')}
        description={t('pages.xray.edgeAccess.prerequisites', 'Create the hostname and its proxied route in your Cloudflare zone yourself, route it to this server over TLS, and test it externally. Reality, raw TCP, UDP, and remote-node inbounds remain direct; they are reported here instead of being silently converted.')}
      />

      <Descriptions size="small" bordered column={{ xs: 1, sm: 2, lg: 3 }}>
        <Descriptions.Item label={t('pages.xray.edgeAccess.compatibleInbounds', 'Compatible inbounds')}>{statusQuery.data?.eligibleInbounds ?? '—'}</Descriptions.Item>
        <Descriptions.Item label={t('pages.xray.edgeAccess.stagedProfiles', 'Staged edge endpoints')}>{statusQuery.data?.stagedProfiles ?? '—'}</Descriptions.Item>
        <Descriptions.Item label={t('pages.xray.edgeAccess.directFallback', 'Direct fallback')}>{t('pages.xray.edgeAccess.alwaysRetained', 'Always retained')}</Descriptions.Item>
      </Descriptions>

      <Space wrap>
        <Button icon={<ReloadOutlined />} loading={statusQuery.isFetching} onClick={() => void statusQuery.refetch()}>{t('refresh', 'Refresh')}</Button>
        <Tooltip title={eligible.length === 0 ? stageDisabledReason : undefined}>
          <span>
            <Button
              type="primary"
              icon={<PlusOutlined />}
              disabled={eligible.length === 0}
              onClick={() => {
                setActionError('');
                setStageOpen(true);
              }}
            >
              {t('pages.xray.edgeAccess.stage', 'Stage Cloudflare hostname')}
            </Button>
          </span>
        </Tooltip>
      </Space>

      {statusQuery.isError && (
        <Alert
          showIcon
          type="error"
          message={errorMessage(statusQuery.error, t('pages.xray.edgeAccess.statusLoadFailed', 'Cloudflare Edge Access status could not be loaded.'))}
          action={<Button size="small" onClick={() => void statusQuery.refetch()}>{t('refresh', 'Refresh')}</Button>}
        />
      )}
      {noEligibleInbounds && (
        <Alert
          showIcon
          type="warning"
          message={t('pages.xray.edgeAccess.noEligible', 'No eligible inbound is available. Use a local enabled VLESS, VMess, or Trojan inbound on TLS port 443 with WebSocket or gRPC and an origin certificate.')}
        />
      )}
      {actionError && (
        <Alert
          showIcon
          type="error"
          message={actionError}
          action={requiresRecentReauthentication(actionError) && !reauthOpen ? (
            <Button size="small" onClick={() => setReauthOpen(true)}>{t('pages.xray.edgeAccess.confirmIdentity', 'Confirm identity')}</Button>
          ) : undefined}
        />
      )}

      {rows.length === 0 ? <Empty description={t('pages.xray.edgeAccess.empty', 'No inbounds are available.')} /> : <Table<EdgeAccessInbound> rowKey="inboundId" columns={columns} dataSource={rows} pagination={false} scroll={{ x: 820 }} />}

      <Modal
        title={t('pages.xray.edgeAccess.stageTitle', 'Stage a Cloudflare endpoint')}
        open={stageOpen}
        okText={t('pages.xray.edgeAccess.stage', 'Stage Cloudflare hostname')}
        okButtonProps={{ loading: stageMutation.isPending }}
        onCancel={() => {
          setStageOpen(false);
          form.resetFields();
          setActionError('');
        }}
        onOk={() => {
          setActionError('');
          void form.validateFields().then((values) => stageMutation.mutate(values)).catch(() => undefined);
        }}
      >
        {actionError && (
          <Alert
            showIcon
            type="error"
            message={actionError}
            style={{ marginBottom: 16 }}
          />
        )}
        <Form form={form} layout="vertical">
          <Form.Item name="inboundId" label={t('pages.xray.edgeAccess.inbound', 'Inbound')} rules={[{ required: true, message: t('pages.xray.edgeAccess.selectInbound', 'Choose a compatible inbound') }]}>
            <Select
              placeholder={t('pages.xray.edgeAccess.selectInbound', 'Choose a compatible inbound')}
              options={eligible.map((row) => ({
                value: row.inboundId,
                label: `${row.remark || row.inboundTag} — ${transportLabel(row)}`,
              }))}
            />
          </Form.Item>
          <Form.Item name="hostname" label={t('pages.xray.edgeAccess.hostname', 'Cloudflare hostname')} rules={[{ required: true, message: t('pages.xray.edgeAccess.hostnameRequired', 'Enter the proxied hostname') }]} extra={t('pages.xray.edgeAccess.hostnameHint', 'Example: edge.example.com. Enter a hostname, not a URL or IP address.')}>
            <Input autoComplete="off" placeholder="edge.example.com" />
          </Form.Item>
          <Form.Item name="remark" label={t('pages.xray.edgeAccess.remark', 'Subscription label')} extra={t('pages.xray.edgeAccess.remarkHint', 'Shown only in client subscriptions; defaults to “Cloudflare edge”.')}>
            <Input maxLength={96} placeholder={t('pages.xray.edgeAccess.defaultRemark', 'Cloudflare edge')} />
          </Form.Item>
        </Form>
      </Modal>

      <Modal
        open={reauthOpen}
        title={t('pages.xray.edgeAccess.reauthTitle', 'Confirm sensitive Cloudflare Edge action')}
        okText={t('pages.xray.edgeAccess.confirmIdentity', 'Confirm identity')}
        confirmLoading={reauthing}
        onOk={() => void confirmRecentAuthentication()}
        onCancel={cancelRecentAuthentication}
      >
        <Typography.Paragraph>
          {t('pages.xray.edgeAccess.reauthDescription', 'Confirm your password to stage or remove a Cloudflare subscription alternative. This verification is valid for 10 minutes and does not log you out.')}
        </Typography.Paragraph>
        {reauthError && <Alert showIcon type="error" message={reauthError} style={{ marginBottom: 12 }} />}
        <Input.Password
          autoFocus
          aria-label={t('pages.xray.edgeAccess.currentPassword', 'Current password')}
          placeholder={t('pages.xray.edgeAccess.currentPassword', 'Current password')}
          autoComplete="current-password"
          value={reauthPassword}
          onChange={(event) => setReauthPassword(event.target.value)}
          onPressEnter={() => void confirmRecentAuthentication()}
        />
        <Input
          aria-label={t('pages.xray.edgeAccess.authenticationCode', 'Two-factor or recovery code')}
          placeholder={t('pages.xray.edgeAccess.authenticationCode', 'Two-factor or recovery code, if enabled')}
          autoComplete="one-time-code"
          inputMode="numeric"
          style={{ marginTop: 12 }}
          value={reauthCode}
          onChange={(event) => setReauthCode(event.target.value)}
          onPressEnter={() => void confirmRecentAuthentication()}
        />
      </Modal>
    </Space>
  );
}
