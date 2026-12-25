import { useCallback, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Badge, Button, Card, Empty, Space, Table, Tag, Typography } from 'antd';
import type { TableColumnsType } from 'antd';
import { ReloadOutlined } from '@ant-design/icons';

import { HttpUtil } from '@/utils';

export interface ISPSnapshotRow {
  isp: string;
  requests: number;
  errors: number;
  errorRatePct: number;
  avgLatencyMs: number;
  maxLatencyMs: number;
  lastSeenUnix: number;
}

export interface ISPAlertRow {
  isp: string;
  reason: string;
  requests: number;
  errorRatePct: number;
  avgLatencyMs: number;
}

interface ISPStatsPayload {
  buckets: ISPSnapshotRow[];
  alerts: ISPAlertRow[];
}

/**
 * Privacy-preserving per-ISP aggregate health widget.
 * Displays latency, error rate, and alert badges with no individual user IPs or PII.
 */
export default function ISPHealthCard() {
  const { t } = useTranslation();
  const [loading, setLoading] = useState(false);
  const [buckets, setBuckets] = useState<ISPSnapshotRow[]>([]);
  const [alerts, setAlerts] = useState<ISPAlertRow[]>([]);

  const fetchStats = useCallback(async () => {
    setLoading(true);
    try {
      const res = await HttpUtil.get<ISPStatsPayload>('/panel/api/server/isp-stats', undefined, { silent: true });
      if (res.success && res.obj) {
        setBuckets(Array.isArray(res.obj.buckets) ? res.obj.buckets : []);
        setAlerts(Array.isArray(res.obj.alerts) ? res.obj.alerts : []);
      }
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void fetchStats();
  }, [fetchStats]);

  const alertByISP = new Map<string, ISPAlertRow>();
  for (const a of alerts) {
    alertByISP.set(a.isp, a);
  }

  const columns: TableColumnsType<ISPSnapshotRow> = [
    {
      title: t('ispHealth.colIsp'),
      dataIndex: 'isp',
      key: 'isp',
      render: (isp: string) => {
        const alert = alertByISP.get(isp);
        return (
          <Space>
            <Typography.Text strong>{isp}</Typography.Text>
            {alert ? <Tag color="red">{alert.reason}</Tag> : <Tag color="green">{t('ispHealth.healthy')}</Tag>}
          </Space>
        );
      },
    },
    { title: t('ispHealth.colRequests'), dataIndex: 'requests', key: 'requests' },
    {
      title: t('ispHealth.colErrorRate'),
      dataIndex: 'errorRatePct',
      key: 'errorRatePct',
      render: (v: number) => `${v.toFixed(1)}%`,
    },
    {
      title: t('ispHealth.colAvgLatency'),
      dataIndex: 'avgLatencyMs',
      key: 'avgLatencyMs',
      render: (v: number) => `${v.toFixed(0)} ms`,
    },
    {
      title: t('ispHealth.colMaxLatency'),
      dataIndex: 'maxLatencyMs',
      key: 'maxLatencyMs',
      render: (v: number) => `${v} ms`,
    },
  ];

  return (
    <Card
      size="small"
      style={{ marginTop: 16 }}
      title={
        <Space>
          <span>{t('ispHealth.title')}</span>
          <Badge
            count={alerts.length}
            showZero={false}
            style={{ backgroundColor: alerts.length > 0 ? 'var(--phoenix-error)' : 'var(--phoenix-success)' }}
          />
        </Space>
      }
      extra={
        <Button size="small" icon={<ReloadOutlined />} loading={loading} onClick={() => void fetchStats()}>
          {t('ispHealth.refresh')}
        </Button>
      }
    >
      {buckets.length === 0 ? (
        <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={t('ispHealth.empty')} />
      ) : (
        <Table rowKey="isp" size="small" scroll={{ x: 'max-content' }} columns={columns} dataSource={buckets} pagination={{ pageSize: 5 }} />
      )}
    </Card>
  );
}
