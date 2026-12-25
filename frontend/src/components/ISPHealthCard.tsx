import { useCallback, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Badge, Button, Card, Empty, Form, InputNumber, Modal, Popconfirm, Space, Switch, Table, Tag, Typography, message } from 'antd';
import type { TableColumnsType } from 'antd';
import { DeleteOutlined, ReloadOutlined, SettingOutlined } from '@ant-design/icons';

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

export interface ISPHealthConfig {
  enabled: boolean;
  minSamples: number;
  maxErrorRatePct: number;
  maxAvgLatencyMs: number;
  alertCooldownMin: number;
  notifyEnabled: boolean;
}

interface ISPStatsPayload {
  buckets: ISPSnapshotRow[];
  alerts: ISPAlertRow[];
  config?: ISPHealthConfig;
}

const DEFAULT_CONFIG: ISPHealthConfig = {
  enabled: true,
  minSamples: 5,
  maxErrorRatePct: 20,
  maxAvgLatencyMs: 800,
  alertCooldownMin: 30,
  notifyEnabled: false,
};

/**
 * Privacy-preserving per-ISP aggregate health widget with configurable thresholds.
 * Displays latency, error rate, and alert badges with no individual user IPs or PII.
 */
export default function ISPHealthCard() {
  const { t } = useTranslation();
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [buckets, setBuckets] = useState<ISPSnapshotRow[]>([]);
  const [alerts, setAlerts] = useState<ISPAlertRow[]>([]);
  const [config, setConfig] = useState<ISPHealthConfig>(DEFAULT_CONFIG);
  const [form] = Form.useForm<ISPHealthConfig>();

  const fetchStats = useCallback(async () => {
    setLoading(true);
    try {
      const res = await HttpUtil.get<ISPStatsPayload>('/panel/api/server/isp-stats', undefined, { silent: true });
      if (res.success && res.obj) {
        setBuckets(Array.isArray(res.obj.buckets) ? res.obj.buckets : []);
        setAlerts(Array.isArray(res.obj.alerts) ? res.obj.alerts : []);
        if (res.obj.config) {
          setConfig(res.obj.config);
        }
      }
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void fetchStats();
  }, [fetchStats]);

  const openSettings = () => {
    form.setFieldsValue(config);
    setSettingsOpen(true);
  };

  const handleSaveConfig = async (values: ISPHealthConfig) => {
    setSaving(true);
    try {
      const res = await HttpUtil.post<ISPHealthConfig>('/panel/api/server/isp-config', values);
      if (res.success && res.obj) {
        setConfig(res.obj);
        setSettingsOpen(false);
        void message.success(t('ispHealth.saved', 'ISP Health settings saved'));
        void fetchStats();
      }
    } finally {
      setSaving(false);
    }
  };

  const handleReset = async () => {
    setLoading(true);
    try {
      const res = await HttpUtil.post('/panel/api/server/isp-stats/reset');
      if (res.success) {
        void message.success(t('ispHealth.resetDone', 'ISP Health stats reset'));
        void fetchStats();
      }
    } finally {
      setLoading(false);
    }
  };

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
            <Typography.Text strong className="phoenix-ltr" dir="ltr">{isp}</Typography.Text>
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
      render: (v: number) => <span className="phoenix-ltr phoenix-tabular-mono" dir="ltr">{`${v.toFixed(1)}%`}</span>,
    },
    {
      title: t('ispHealth.colAvgLatency'),
      dataIndex: 'avgLatencyMs',
      key: 'avgLatencyMs',
      render: (v: number) => <span className="phoenix-ltr phoenix-tabular-mono" dir="ltr">{`${v.toFixed(0)} ms`}</span>,
    },
    {
      title: t('ispHealth.colMaxLatency'),
      dataIndex: 'maxLatencyMs',
      key: 'maxLatencyMs',
      render: (v: number) => <span className="phoenix-ltr phoenix-tabular-mono" dir="ltr">{`${v} ms`}</span>,
    },
  ];

  return (
    <>
      <Card
        size="small"
        style={{ marginTop: 16 }}
        styles={{ body: { paddingTop: 12 } }}
        title={
          <Space>
            <span>{t('ispHealth.title')}</span>
            <Badge
              count={alerts.length}
              showZero={false}
              style={{ backgroundColor: alerts.length > 0 ? 'var(--phoenix-error)' : 'var(--phoenix-success)' }}
            />
            {!config.enabled && <Tag color="default">{t('disabled', 'Disabled')}</Tag>}
          </Space>
        }
        extra={
          <Space size={6}>
            <Popconfirm title={t('ispHealth.resetConfirm', 'Clear collected ISP Health stats?')} onConfirm={() => void handleReset()}>
              <Button size="small" icon={<DeleteOutlined />} disabled={loading}>
                {t('ispHealth.reset', 'Reset')}
              </Button>
            </Popconfirm>
            <Button size="small" icon={<SettingOutlined />} onClick={openSettings}>
              {t('ispHealth.settings', 'Settings')}
            </Button>
            <Button size="small" icon={<ReloadOutlined />} loading={loading} onClick={() => void fetchStats()}>
              {t('ispHealth.refresh')}
            </Button>
          </Space>
        }
      >
        <Typography.Text type="secondary" style={{ display: 'block', marginBottom: 10, fontSize: 12 }}>
          {t('ispHealth.subtitle', 'Privacy-preserving aggregate latency and error rate from live panel & subscription traffic (no raw IPs stored).')}
        </Typography.Text>
        {buckets.length === 0 ? (
          <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={t('ispHealth.empty')} />
        ) : (
          <Table rowKey="isp" size="small" scroll={{ x: 'max-content' }} columns={columns} dataSource={buckets} pagination={{ pageSize: 5 }} />
        )}
      </Card>

      <Modal
        open={settingsOpen}
        title={t('ispHealth.settingsTitle', 'ISP Health Settings')}
        okText={t('save', 'Save')}
        cancelText={t('cancel', 'Cancel')}
        confirmLoading={saving}
        onOk={() => void form.submit()}
        onCancel={() => setSettingsOpen(false)}
        destroyOnHidden
      >
        <Form<ISPHealthConfig> form={form} layout="vertical" onFinish={(v) => void handleSaveConfig(v)} initialValues={config}>
          <Form.Item name="enabled" label={t('ispHealth.enabled', 'Enable live sampling')} valuePropName="checked">
            <Switch />
          </Form.Item>
          <Form.Item name="minSamples" label={t('ispHealth.minSamples', 'Minimum samples before alert')}>
            <InputNumber min={1} max={10000} style={{ width: '100%' }} />
          </Form.Item>
          <Form.Item name="maxErrorRatePct" label={t('ispHealth.maxErrorRatePct', 'Max error rate (%)')}>
            <InputNumber min={1} max={100} style={{ width: '100%' }} />
          </Form.Item>
          <Form.Item name="maxAvgLatencyMs" label={t('ispHealth.maxAvgLatencyMs', 'Max average latency (ms)')}>
            <InputNumber min={10} max={60000} style={{ width: '100%' }} />
          </Form.Item>
          <Form.Item name="alertCooldownMin" label={t('ispHealth.alertCooldownMin', 'Alert cooldown (minutes)')}>
            <InputNumber min={0} max={1440} style={{ width: '100%' }} />
          </Form.Item>
          <Form.Item name="notifyEnabled" label={t('ispHealth.notifyEnabled', 'Send Telegram alerts on breach')} valuePropName="checked">
            <Switch />
          </Form.Item>
        </Form>
      </Modal>
    </>
  );
}
