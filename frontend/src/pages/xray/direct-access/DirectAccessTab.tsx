import { useMemo } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Alert, Button, Descriptions, Empty, Space, Table, Tag, Typography } from 'antd';
import { ReloadOutlined, SafetyCertificateOutlined, ThunderboltOutlined } from '@ant-design/icons';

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

interface DirectAccessStatus {
  summary: {
    localInbounds: number;
    routedInbounds: number;
    wireGuardLocations: number;
    healthyLocations: number;
    unhealthyLocations: number;
    lastAutomaticCheck?: number;
    automaticIntervalSec: number;
  };
  locations: DirectAccessLocation[];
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

  const locations = statusQuery.data?.locations ?? [];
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
            'pages.xray.directAccess.description',
            'PHOENIX detects existing local inbound → WireGuard mappings and checks their egress health. This phase never changes routes, WireGuard settings, the firewall, Xray, or protected tunnels.',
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
        </Space>

        {statusQuery.isError && (
          <Alert type="error" showIcon message={(statusQuery.error as Error).message} />
        )}
        {checkMutation.isError && (
          <Alert type="error" showIcon message={(checkMutation.error as Error).message} />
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

        <Alert
          showIcon
          type="warning"
          message={t('pages.xray.directAccess.failoverTitle', 'Location integrity is preserved')}
          description={t(
            'pages.xray.directAccess.failoverDescription',
            'PHOENIX does not guess whether two WireGuard tags represent the same country and will not silently move users between locations. Automatic same-location failover will be enabled only after explicit backup grouping is added.',
          )}
        />
      </Space>
    </div>
  );
}
