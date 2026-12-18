import { useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Alert, Button, Descriptions, Empty, Input, Modal, Popconfirm, Select, Space, Table, Tag, Typography } from 'antd';
import { DeleteOutlined, PlusOutlined, PoweroffOutlined, ReloadOutlined, SafetyCertificateOutlined, ThunderboltOutlined } from '@ant-design/icons';

import { keys } from '@/api/queryKeys';
import { HttpUtil } from '@/utils';

interface DirectAccessHealth {
  checkedAt: number;
  success: boolean;
  delay?: number;
  httpStatus?: number;
  egressIp?: string;
  countryCode?: string;
  error?: string;
}

interface DirectAccessRoute {
  kind: 'fixed' | 'conditional' | 'balancer' | 'unrouted' | string;
  outboundTag?: string;
  outboundProtocol?: string;
  conditionalRuleCount?: number;
  usesWireGuard: boolean;
  hasSameLocationFailover: boolean;
}

interface DirectAccessLocation {
  inboundId: number;
  inboundTag: string;
  label: string;
  protocol: string;
  enabled: boolean;
  route: DirectAccessRoute;
  health?: DirectAccessHealth;
}

interface DirectAccessEgress {
  tag: string;
  health?: DirectAccessHealth;
}

interface DirectAccessFailoverGroup {
  id: number;
  location: string;
  inboundTag: string;
  primaryOutboundTag: string;
  backupOutboundTags: string[];
  balancerTag: string;
  verifiedCountryCode?: string;
  enabled: boolean;
  activeOutboundTag?: string;
  consecutiveFailures: number;
  lastHealthCheckAt?: number;
  lastFailoverAt?: number;
  lastError?: string;
}

interface DirectAccessStatus {
  summary: {
    localInbounds: number;
    routedInbounds: number;
    wireGuardLocations: number;
    healthyLocations: number;
    unhealthyLocations: number;
    activeFailoverGroups: number;
    lastAutomaticCheck?: number;
    automaticIntervalSec: number;
  };
  locations: DirectAccessLocation[];
  wireGuardEgresses: DirectAccessEgress[];
  failoverGroups: DirectAccessFailoverGroup[];
}

async function getDirectAccessStatus(): Promise<DirectAccessStatus> {
  const msg = await HttpUtil.get<DirectAccessStatus>('/panel/api/xray/direct-access/status', undefined, { silent: true });
  if (!msg.success || !msg.obj) throw new Error(msg.msg || 'Unable to load Smart Direct status');
  return msg.obj;
}

async function checkDirectAccess(): Promise<DirectAccessStatus> {
  const msg = await HttpUtil.post<DirectAccessStatus>('/panel/api/xray/direct-access/check', undefined, { silent: true });
  if (!msg.success || !msg.obj) throw new Error(msg.msg || 'Unable to run Smart Direct health check');
  return msg.obj;
}

async function createFailoverGroup(input: { location: string; inboundTag: string; backupOutboundTags: string[] }): Promise<DirectAccessFailoverGroup> {
  const msg = await HttpUtil.post<DirectAccessFailoverGroup>('/panel/api/xray/direct-access/failover-groups', input, { silent: true });
  if (!msg.success || !msg.obj) throw new Error(msg.msg || 'Unable to stage a same-location backup group');
  return msg.obj;
}

async function setFailoverGroupActive(id: number, active: boolean): Promise<DirectAccessFailoverGroup> {
  const action = active ? 'activate' : 'deactivate';
  const msg = await HttpUtil.post<DirectAccessFailoverGroup>(`/panel/api/xray/direct-access/failover-groups/${id}/${action}`, undefined, { silent: true });
  if (!msg.success || !msg.obj) throw new Error(msg.msg || `Unable to ${action} same-location failover`);
  return msg.obj;
}

async function deleteFailoverGroup(id: number): Promise<void> {
  const msg = await HttpUtil.post(`/panel/api/xray/direct-access/failover-groups/${id}/del`, undefined, { silent: true });
  if (!msg.success) throw new Error(msg.msg || 'Unable to delete same-location backup group');
}

function formatTime(value?: number): string {
  if (!value) return '—';
  return new Date(value).toLocaleString();
}

function HealthTag({ health }: { health?: DirectAccessHealth }) {
  const { t } = useTranslation();
  if (!health) return <Tag>{t('pages.xray.directAccess.notChecked', 'Not checked yet')}</Tag>;
  if (!health.success) return <Tag color="error">{t('pages.xray.directAccess.unhealthy', 'Unhealthy')}</Tag>;
  return <Tag color="success">{t('pages.xray.directAccess.healthy', 'Healthy')}</Tag>;
}

export function DirectAccessTab() {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const statusQuery = useQuery({
    queryKey: keys.xray.directAccess(),
    queryFn: getDirectAccessStatus,
    staleTime: 30_000,
  });
  const checkMutation = useMutation({
    mutationFn: checkDirectAccess,
    onSuccess: (status) => queryClient.setQueryData(keys.xray.directAccess(), status),
  });
  const [createModalOpen, setCreateModalOpen] = useState(false);
  const [draftInboundTag, setDraftInboundTag] = useState<string>();
  const [draftLocation, setDraftLocation] = useState('');
  const [draftBackups, setDraftBackups] = useState<string[]>([]);
  const refreshStatus = () => queryClient.invalidateQueries({ queryKey: keys.xray.directAccess() });
  const createGroupMutation = useMutation({
    mutationFn: createFailoverGroup,
    onSuccess: async () => {
      setCreateModalOpen(false);
      setDraftInboundTag(undefined);
      setDraftLocation('');
      setDraftBackups([]);
      await refreshStatus();
    },
  });
  const activateGroupMutation = useMutation({
    mutationFn: (id: number) => setFailoverGroupActive(id, true),
    onSuccess: refreshStatus,
  });
  const deactivateGroupMutation = useMutation({
    mutationFn: (id: number) => setFailoverGroupActive(id, false),
    onSuccess: refreshStatus,
  });
  const deleteGroupMutation = useMutation({
    mutationFn: deleteFailoverGroup,
    onSuccess: refreshStatus,
  });

  const locations = statusQuery.data?.locations ?? [];
  const egresses = statusQuery.data?.wireGuardEgresses ?? [];
  const failoverGroups = statusQuery.data?.failoverGroups ?? [];
  const stagedLocationOptions = locations.filter((location) => (
    location.enabled
    && location.route.kind === 'fixed'
    && location.route.usesWireGuard
    && !failoverGroups.some((group) => group.inboundTag === location.inboundTag)
  ));
  const selectedDraftLocation = stagedLocationOptions.find((location) => location.inboundTag === draftInboundTag);
  const backupOptions = egresses
    .filter((egress) => egress.tag !== selectedDraftLocation?.route.outboundTag)
    .map((egress) => ({
      value: egress.tag,
      label: `${egress.tag}${egress.health?.countryCode ? ` · ${egress.health.countryCode}` : ''}`,
    }));
  const columns = useMemo(() => [
    {
      title: t('pages.xray.directAccess.location', 'Location'),
      key: 'location',
      render: (_: unknown, row: DirectAccessLocation) => (
        <Space direction="vertical" size={0}>
          <Typography.Text strong>{row.label}</Typography.Text>
          <Typography.Text type="secondary" code>{row.inboundTag}</Typography.Text>
        </Space>
      ),
    },
    {
      title: t('pages.xray.directAccess.egress', 'Protected egress'),
      key: 'egress',
      render: (_: unknown, row: DirectAccessLocation) => (
        <Space direction="vertical" size={2}>
          <Tag color="geekblue">WireGuard</Tag>
          <Typography.Text code>{row.route.outboundTag || '—'}</Typography.Text>
          {row.route.kind === 'conditional' && (
            <Typography.Text type="warning" style={{ fontSize: 12 }}>
              {t('pages.xray.directAccess.conditionalRoute', 'Conditional route')}
            </Typography.Text>
          )}
        </Space>
      ),
    },
    {
      title: t('pages.xray.directAccess.health', 'Health'),
      key: 'health',
      render: (_: unknown, row: DirectAccessLocation) => (
        <Space direction="vertical" size={2}>
          <HealthTag health={row.health} />
          {row.health?.success && (
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              {row.health.delay ? `${row.health.delay} ms` : '—'}
              {row.health.countryCode ? ` · ${row.health.countryCode}` : ''}
              {row.health.egressIp ? ` · ${row.health.egressIp}` : ''}
            </Typography.Text>
          )}
          {!row.health?.success && row.health?.error && (
            <Typography.Text type="danger" style={{ fontSize: 12 }}>{row.health.error}</Typography.Text>
          )}
        </Space>
      ),
    },
    {
      title: t('pages.xray.directAccess.inbound', 'Inbound'),
      key: 'inbound',
      render: (_: unknown, row: DirectAccessLocation) => (
        <Space>
          <Tag>{row.protocol}</Tag>
          {!row.enabled && <Tag color="default">{t('pages.xray.directAccess.disabled', 'Disabled')}</Tag>}
        </Space>
      ),
    },
  ], [t]);

  const groupColumns = useMemo(() => [
    {
      title: t('pages.xray.directAccess.location', 'Location'),
      key: 'location',
      render: (_: unknown, group: DirectAccessFailoverGroup) => (
        <Space direction="vertical" size={0}>
          <Typography.Text strong>{group.location}</Typography.Text>
          <Typography.Text type="secondary" code>{group.inboundTag}</Typography.Text>
        </Space>
      ),
    },
    {
      title: t('pages.xray.directAccess.primary', 'Primary'),
      key: 'primary',
      render: (_: unknown, group: DirectAccessFailoverGroup) => (
        <Space direction="vertical" size={2}>
          <Typography.Text code>{group.primaryOutboundTag}</Typography.Text>
          {group.backupOutboundTags.map((tag) => <Tag key={tag}>{tag}</Tag>)}
        </Space>
      ),
    },
    {
      title: t('pages.xray.directAccess.failoverStatus', 'Failover status'),
      key: 'status',
      render: (_: unknown, group: DirectAccessFailoverGroup) => (
        <Space direction="vertical" size={2}>
          <Tag color={group.enabled ? 'success' : 'default'}>
            {group.enabled ? t('pages.xray.directAccess.active', 'Active') : t('pages.xray.directAccess.staged', 'Staged')}
          </Tag>
          {group.enabled && <Typography.Text code>{group.activeOutboundTag || '—'}</Typography.Text>}
          {group.verifiedCountryCode && <Typography.Text type="secondary">{group.verifiedCountryCode}</Typography.Text>}
          {group.lastError && <Typography.Text type="danger" style={{ fontSize: 12 }}>{group.lastError}</Typography.Text>}
        </Space>
      ),
    },
    {
      title: t('actions', 'Actions'),
      key: 'actions',
      render: (_: unknown, group: DirectAccessFailoverGroup) => (
        <Space wrap>
          {group.enabled ? (
            <Popconfirm
              title={t('pages.xray.directAccess.deactivateConfirm', 'Restore the original fixed route for this location?')}
              onConfirm={() => deactivateGroupMutation.mutate(group.id)}
            >
              <Button size="small" icon={<PoweroffOutlined />} loading={deactivateGroupMutation.isPending}>
                {t('pages.xray.directAccess.deactivate', 'Deactivate')}
              </Button>
            </Popconfirm>
          ) : (
            <Popconfirm
              title={t('pages.xray.directAccess.activateConfirm', 'Activate automatic same-location failover? PHOENIX will verify every candidate, then explicitly replace only this fixed route with a reversible managed balancer. Xray hot-applies the change when possible and may require a controlled restart; kariz is never touched.')}
              onConfirm={() => activateGroupMutation.mutate(group.id)}
            >
              <Button size="small" type="primary" icon={<ThunderboltOutlined />} loading={activateGroupMutation.isPending}>
                {t('pages.xray.directAccess.activate', 'Activate')}
              </Button>
            </Popconfirm>
          )}
          {!group.enabled && (
            <Popconfirm
              title={t('pages.xray.directAccess.deleteConfirm', 'Delete this staged backup group?')}
              onConfirm={() => deleteGroupMutation.mutate(group.id)}
            >
              <Button size="small" danger icon={<DeleteOutlined />} loading={deleteGroupMutation.isPending}>
                {t('delete', 'Delete')}
              </Button>
            </Popconfirm>
          )}
        </Space>
      ),
    },
  ], [activateGroupMutation, deactivateGroupMutation, deleteGroupMutation, t]);

  const status = statusQuery.data;
  const automaticMinutes = status ? Math.max(1, Math.round(status.summary.automaticIntervalSec / 60)) : 15;

  return (
    <div className="direct-access-tab">
      <Space direction="vertical" size="large" style={{ width: '100%' }}>
        <Alert
          showIcon
          type="info"
          icon={<SafetyCertificateOutlined />}
          message={t('pages.xray.directAccess.title', 'Smart Direct — safe automatic checks')}
          description={t(
            'pages.xray.directAccess.info',
            'PHOENIX detects existing local inbound → WireGuard mappings and checks their egress health. It stays read-only until a superadmin explicitly activates a proven same-location backup group; WireGuard settings, the firewall, and protected tunnels are never changed.',
          )}
        />

        <Descriptions size="small" bordered column={{ xs: 1, sm: 2, lg: 4 }}>
          <Descriptions.Item label={t('pages.xray.directAccess.detected', 'Detected locations')}>
            {status?.summary.wireGuardLocations ?? '—'}
          </Descriptions.Item>
          <Descriptions.Item label={t('pages.xray.directAccess.healthy', 'Healthy')}>
            {status ? `${status.summary.healthyLocations}/${status.summary.wireGuardLocations}` : '—'}
          </Descriptions.Item>
          <Descriptions.Item label={t('pages.xray.directAccess.autoCheck', 'Automatic check')}>
            {t('pages.xray.directAccess.everyMinutes', 'Every {{minutes}} minutes', { minutes: automaticMinutes })}
          </Descriptions.Item>
          <Descriptions.Item label={t('pages.xray.directAccess.lastCheck', 'Last scheduled check')}>
            {formatTime(status?.summary.lastAutomaticCheck)}
          </Descriptions.Item>
        </Descriptions>

        <Space wrap>
          <Button
            type="primary"
            icon={<ThunderboltOutlined />}
            loading={checkMutation.isPending}
            onClick={() => checkMutation.mutate()}
          >
            {t('pages.xray.directAccess.checkNow', 'Check all WireGuard locations now')}
          </Button>
          <Button icon={<ReloadOutlined />} loading={statusQuery.isFetching} onClick={() => statusQuery.refetch()}>
            {t('pages.xray.directAccess.refresh', 'Refresh status')}
          </Button>
          <Button
            icon={<PlusOutlined />}
            disabled={stagedLocationOptions.length === 0 || egresses.length < 2}
            onClick={() => setCreateModalOpen(true)}
          >
            {t('pages.xray.directAccess.addBackup', 'Add same-location backup')}
          </Button>
        </Space>

        {statusQuery.isError && (
          <Alert type="error" showIcon message={(statusQuery.error as Error).message} />
        )}
        {checkMutation.isError && (
          <Alert type="error" showIcon message={(checkMutation.error as Error).message} />
        )}
        {(createGroupMutation.isError || activateGroupMutation.isError || deactivateGroupMutation.isError || deleteGroupMutation.isError) && (
          <Alert
            type="error"
            showIcon
            message={((createGroupMutation.error || activateGroupMutation.error || deactivateGroupMutation.error || deleteGroupMutation.error) as Error | null)?.message || 'Same-location failover action failed'}
          />
        )}

        {locations.length === 0 && !statusQuery.isLoading ? (
          <Empty
            description={t(
              'pages.xray.directAccess.empty',
              'No local inbound with a fixed WireGuard egress route was found. Existing settings were not changed.',
            )}
          />
        ) : (
          <Table
            rowKey={(row) => `${row.inboundId}:${row.route.outboundTag}`}
            size="middle"
            loading={statusQuery.isLoading}
            pagination={false}
            scroll={{ x: 720 }}
            columns={columns}
            dataSource={locations}
          />
        )}

        <Space direction="vertical" size="middle" style={{ width: '100%' }}>
          <Typography.Title level={4} style={{ margin: 0 }}>
            {t('pages.xray.directAccess.backupGroups', 'Same-location backup groups')}
          </Typography.Title>
          <Typography.Text type="secondary">
            {t('pages.xray.directAccess.backupGroupsHint', 'Stage an explicit backup first. Activation verifies every candidate and changes only the selected fixed route into a reversible Xray balancer; later automatic switches do not restart Xray.')}
          </Typography.Text>
          {failoverGroups.length === 0 ? (
            <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={t('pages.xray.directAccess.noBackupGroups', 'No same-location backup groups have been staged.')} />
          ) : (
            <Table
              rowKey="id"
              size="small"
              pagination={false}
              scroll={{ x: 820 }}
              columns={groupColumns}
              dataSource={failoverGroups}
            />
          )}
        </Space>

        <Modal
          open={createModalOpen}
          title={t('pages.xray.directAccess.addBackup', 'Add same-location backup')}
          okText={t('pages.xray.directAccess.stageBackup', 'Stage backup group')}
          cancelText={t('close', 'Close')}
          confirmLoading={createGroupMutation.isPending}
          okButtonProps={{ disabled: !draftInboundTag || !draftLocation.trim() || draftBackups.length === 0 }}
          onCancel={() => setCreateModalOpen(false)}
          onOk={() => {
            if (!draftInboundTag) return;
            createGroupMutation.mutate({ location: draftLocation.trim(), inboundTag: draftInboundTag, backupOutboundTags: draftBackups });
          }}
        >
          <Space direction="vertical" size="middle" style={{ width: '100%' }}>
            <Alert
              type="warning"
              showIcon
              message={t('pages.xray.directAccess.backupEvidenceTitle', 'Only proven same-location paths are accepted')}
              description={t('pages.xray.directAccess.backupEvidenceHint', 'Before activation PHOENIX probes every selected WireGuard egress and requires a successful egress IP and the same observed country. It never infers a group from a tag name.')}
            />
            <Typography.Text>{t('pages.xray.directAccess.location', 'Location')}</Typography.Text>
            <Select
              value={draftInboundTag}
              placeholder={t('pages.xray.directAccess.chooseLocation', 'Choose a fixed WireGuard location')}
              onChange={(inboundTag) => {
                const location = stagedLocationOptions.find((item) => item.inboundTag === inboundTag);
                setDraftInboundTag(inboundTag);
                setDraftLocation(location?.label || '');
                setDraftBackups([]);
              }}
              options={stagedLocationOptions.map((location) => ({
                value: location.inboundTag,
                label: `${location.label} · ${location.route.outboundTag}`,
              }))}
            />
            <Input
              value={draftLocation}
              maxLength={96}
              onChange={(event) => setDraftLocation(event.target.value)}
              placeholder={t('pages.xray.directAccess.locationLabel', 'Operator-confirmed location label')}
            />
            <Typography.Text>{t('pages.xray.directAccess.backupEgresses', 'Backup WireGuard egresses')}</Typography.Text>
            <Select
              mode="multiple"
              value={draftBackups}
              disabled={!selectedDraftLocation}
              placeholder={t('pages.xray.directAccess.chooseBackup', 'Choose one or more proven backups')}
              onChange={setDraftBackups}
              options={backupOptions}
            />
          </Space>
        </Modal>

        <Alert
          showIcon
          type="warning"
          message={t('pages.xray.directAccess.failoverTitle', 'Location integrity is preserved')}
          description={t(
            'pages.xray.directAccess.failoverDescription',
            'PHOENIX does not guess whether two WireGuard tags represent the same country and will not silently move users between locations. Automatic failover is available only after explicit backup grouping, current same-country health proof, and a superadmin activation.',
          )}
        />
      </Space>
    </div>
  );
}
