import { useCallback, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  Alert,
  Button,
  Card,
  Checkbox,
  Col,
  Form,
  Input,
  InputNumber,
  Row,
  Select,
  Space,
  Spin,
  Switch,
  Table,
  Tag,
  Typography,
  message,
} from 'antd';
import {
  ReloadOutlined,
  SaveOutlined,
  SafetyCertificateOutlined,
  SyncOutlined,
} from '@ant-design/icons';
import type { ColumnsType } from 'antd/es/table';

import { HttpUtil } from '@/utils';

export interface CleanEgressConfig {
  enabled: boolean;
  domainStrategy: 'AsIs' | 'UseIPv4' | 'UseIPv6';
  alignDnsQueryStrategy: boolean;
  targetOutboundTag: string;
  categories: string[];
  customDomains: string[];
  probeIntervalMin: number;
  notifyTelegram: boolean;
  cooldownMin: number;
}

export interface CleanEgressTargetResult {
  target: string;
  stack: string;
  status: string;
  statusCode?: number;
  latencyMs?: number;
  detail?: string;
}

export interface CleanEgressState {
  overallStatus: string;
  ipv4Status: string;
  ipv6Status: string;
  lastCheckedAt: number;
  lastNotifiedAt: number;
  lastNotifiedStatus?: string;
  consecutiveFlagged: number;
  nextCheckAfter: number;
  recommendation?: string;
  results: CleanEgressTargetResult[];
}

export interface CleanEgressResponse {
  config: CleanEgressConfig;
  state: CleanEgressState;
  outboundTags: string[];
  telegramReady: boolean;
}

const DEFAULT_CONFIG: CleanEgressConfig = {
  enabled: false,
  domainStrategy: 'AsIs',
  alignDnsQueryStrategy: true,
  targetOutboundTag: '',
  categories: ['google', 'cloudflare', 'openai'],
  customDomains: [],
  probeIntervalMin: 240,
  notifyTelegram: false,
  cooldownMin: 60,
};

function statusTagColor(status: string): string {
  switch (status) {
    case 'clean':
      return 'success';
    case 'captcha':
      return 'warning';
    case 'blocked':
      return 'error';
    case 'rate_limited':
      return 'orange';
    case 'timeout':
      return 'volcano';
    default:
      return 'default';
  }
}

export default function CleanEgressTab() {
  const { t } = useTranslation();
  const [messageApi, messageContextHolder] = message.useMessage();
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [probing, setProbing] = useState(false);
  const [config, setConfig] = useState<CleanEgressConfig>(DEFAULT_CONFIG);
  const [customDomainsText, setCustomDomainsText] = useState('');
  const [state, setState] = useState<CleanEgressState | null>(null);
  const [outboundTags, setOutboundTags] = useState<string[]>([]);
  const [telegramReady, setTelegramReady] = useState(false);

  const applyResponse = useCallback((obj: CleanEgressResponse) => {
    const nextCfg: CleanEgressConfig = { ...DEFAULT_CONFIG, ...(obj.config || {}) };
    setConfig(nextCfg);
    setCustomDomainsText((nextCfg.customDomains || []).join('\n'));
    setState(obj.state || null);
    setOutboundTags(Array.isArray(obj.outboundTags) ? obj.outboundTags : []);
    setTelegramReady(Boolean(obj.telegramReady));
  }, []);

  const fetchStatus = useCallback(async () => {
    setLoading(true);
    try {
      const msg = await HttpUtil.get('/panel/api/xray/clean-egress');
      if (msg?.success && msg.obj) {
        applyResponse(msg.obj as CleanEgressResponse);
      } else {
        messageApi.error(msg?.msg || t('somethingWentWrong'));
      }
    } finally {
      setLoading(false);
    }
  }, [applyResponse, messageApi, t]);

  useEffect(() => {
    void fetchStatus();
  }, [fetchStatus]);

  async function onSave() {
    setSaving(true);
    try {
      const customDomains = customDomainsText
        .split(/[\n,]+/)
        .map((s) => s.trim())
        .filter(Boolean);
      const payload: CleanEgressConfig = {
        ...config,
        customDomains,
      };
      const msg = await HttpUtil.post('/panel/api/xray/clean-egress', payload, {
        headers: { 'Content-Type': 'application/json' },
      });
      if (msg?.success && msg.obj) {
        applyResponse(msg.obj as CleanEgressResponse);
        messageApi.success(t('pages.xray.cleanEgress.saved', 'Clean Egress settings saved. Restart Xray to apply routing changes.'));
      } else {
        messageApi.error(msg?.msg || t('somethingWentWrong'));
      }
    } finally {
      setSaving(false);
    }
  }

  async function onProbe() {
    setProbing(true);
    try {
      const msg = await HttpUtil.post('/panel/api/xray/clean-egress/probe', {});
      if (msg?.success && msg.obj) {
        applyResponse(msg.obj as CleanEgressResponse);
        messageApi.success(t('pages.xray.cleanEgress.probeDone', 'Egress reputation check completed.'));
      } else {
        messageApi.error(msg?.msg || t('somethingWentWrong'));
      }
    } finally {
      setProbing(false);
    }
  }

  const statusLabel = (s: string) => t(`pages.xray.cleanEgress.status.${s}`, s);

  const columns: ColumnsType<CleanEgressTargetResult> = [
    {
      title: t('pages.xray.cleanEgress.colTarget', 'Target'),
      dataIndex: 'target',
      key: 'target',
      render: (val: string) => <span className="phoenix-ltr">{val}</span>,
    },
    {
      title: t('pages.xray.cleanEgress.colStack', 'Stack'),
      dataIndex: 'stack',
      key: 'stack',
      width: 90,
      render: (val: string) => <Tag className="phoenix-ltr">{val.toUpperCase()}</Tag>,
    },
    {
      title: t('pages.xray.cleanEgress.colStatus', 'Status'),
      dataIndex: 'status',
      key: 'status',
      width: 130,
      render: (val: string) => <Tag color={statusTagColor(val)}>{statusLabel(val)}</Tag>,
    },
    {
      title: t('pages.xray.cleanEgress.colCode', 'HTTP'),
      dataIndex: 'statusCode',
      key: 'statusCode',
      width: 80,
      render: (val?: number) => <span className="phoenix-ltr">{val || '-'}</span>,
    },
    {
      title: t('pages.xray.cleanEgress.colLatency', 'Latency'),
      dataIndex: 'latencyMs',
      key: 'latencyMs',
      width: 100,
      render: (val?: number) => <span className="phoenix-ltr">{val ? `${val} ms` : '-'}</span>,
    },
  ];

  const categoryOptions = [
    { value: 'google', label: t('pages.xray.cleanEgress.catGoogle', 'Google / reCAPTCHA') },
    { value: 'cloudflare', label: t('pages.xray.cleanEgress.catCloudflare', 'Cloudflare / Turnstile') },
    { value: 'openai', label: t('pages.xray.cleanEgress.catOpenAI', 'OpenAI / ChatGPT') },
  ];

  const lastCheckedText = state?.lastCheckedAt
    ? new Date(state.lastCheckedAt).toLocaleString()
    : t('pages.xray.cleanEgress.neverChecked', 'Never');

  return (
    <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
      {messageContextHolder}
      <Alert
        type="info"
        showIcon
        icon={<SafetyCertificateOutlined />}
        title={t('pages.xray.cleanEgress.scopeTitle', 'Server-side IP reputation shield')}
        description={t(
          'pages.xray.cleanEgress.scopeDesc',
          'Anti-CAPTCHA / Clean Egress mitigates IP-reputation CAPTCHAs via Xray-native domainStrategy, DNS queryStrategy alignment, and targeted outbound routing. Client-side TLS or browser fingerprint challenges still depend on the client app.',
        )}
      />

      {loading ? (
        <div style={{ textAlign: 'center', padding: 32 }}>
          <Spin />
        </div>
      ) : (
        <>
          <Card
            size="small"
            title={t('pages.xray.cleanEgress.statusCardTitle', 'Egress Reputation Status')}
            extra={
              <Space>
                <Button icon={<ReloadOutlined />} onClick={() => void fetchStatus()} disabled={probing}>
                  {t('refresh', 'Refresh')}
                </Button>
                <Button
                  type="primary"
                  icon={<SyncOutlined spin={probing} />}
                  loading={probing}
                  onClick={() => void onProbe()}
                >
                  {t('pages.xray.cleanEgress.testReputation', 'Test Reputation')}
                </Button>
              </Space>
            }
          >
            <Space wrap size="large" style={{ marginBottom: state?.results?.length ? 12 : 0 }}>
              <div>
                <Typography.Text type="secondary">{t('pages.xray.cleanEgress.overall', 'Overall')}: </Typography.Text>
                <Tag color={statusTagColor(state?.overallStatus || 'unknown')}>
                  {statusLabel(state?.overallStatus || 'unknown')}
                </Tag>
              </div>
              <div>
                <Typography.Text type="secondary">IPv4: </Typography.Text>
                <Tag color={statusTagColor(state?.ipv4Status || 'unknown')}>
                  {statusLabel(state?.ipv4Status || 'unknown')}
                </Tag>
              </div>
              <div>
                <Typography.Text type="secondary">IPv6: </Typography.Text>
                <Tag color={statusTagColor(state?.ipv6Status || 'unknown')}>
                  {statusLabel(state?.ipv6Status || 'unknown')}
                </Tag>
              </div>
              <div>
                <Typography.Text type="secondary">{t('pages.xray.cleanEgress.lastChecked', 'Last checked')}: </Typography.Text>
                <Typography.Text className="phoenix-ltr">{lastCheckedText}</Typography.Text>
              </div>
            </Space>

            {state?.recommendation && (
              <Alert
                type="warning"
                showIcon
                style={{ marginTop: 8, marginBottom: state?.results?.length ? 12 : 0 }}
                title={state.recommendation}
              />
            )}

            {state?.results && state.results.length > 0 && (
              <Table<CleanEgressTargetResult>
                size="small"
                rowKey={(r) => `${r.target}-${r.stack}`}
                columns={columns}
                dataSource={state.results}
                pagination={false}
              />
            )}
          </Card>

          <Card
            size="small"
            title={t('pages.xray.cleanEgress.settingsCardTitle', 'Xray Clean Egress Settings')}
            extra={
              <Button type="primary" icon={<SaveOutlined />} loading={saving} onClick={() => void onSave()}>
                {t('save', 'Save')}
              </Button>
            }
          >
            <Form layout="vertical">
              <Row gutter={16}>
                <Col xs={24} md={8}>
                  <Form.Item label={t('pages.xray.cleanEgress.enable', 'Enable Clean Egress')}>
                    <Switch
                      checked={config.enabled}
                      onChange={(checked) => setConfig((prev) => ({ ...prev, enabled: checked }))}
                    />
                  </Form.Item>
                </Col>
                <Col xs={24} md={8}>
                  <Form.Item label={t('pages.xray.cleanEgress.domainStrategy', 'Domain Strategy')}>
                    <Select
                      className="phoenix-ltr"
                      value={config.domainStrategy}
                      onChange={(val) => setConfig((prev) => ({ ...prev, domainStrategy: val }))}
                      options={[
                        { value: 'AsIs', label: 'AsIs' },
                        { value: 'UseIPv4', label: 'UseIPv4' },
                        { value: 'UseIPv6', label: 'UseIPv6' },
                      ]}
                    />
                  </Form.Item>
                </Col>
                <Col xs={24} md={8}>
                  <Form.Item label={t('pages.xray.cleanEgress.alignDns', 'Align Xray DNS queryStrategy')}>
                    <Switch
                      checked={config.alignDnsQueryStrategy}
                      onChange={(checked) => setConfig((prev) => ({ ...prev, alignDnsQueryStrategy: checked }))}
                    />
                  </Form.Item>
                </Col>
              </Row>

              <Row gutter={16}>
                <Col xs={24} md={12}>
                  <Form.Item
                    label={t('pages.xray.cleanEgress.targetOutbound', 'Target Clean Outbound')}
                    extra={t(
                      'pages.xray.cleanEgress.targetOutboundHelp',
                      'Optional. Selected domain categories route through this outbound tag; skipped safely if removed.',
                    )}
                  >
                    <Select
                      className="phoenix-ltr"
                      allowClear
                      value={config.targetOutboundTag || undefined}
                      placeholder={t('pages.xray.cleanEgress.noOutbound', 'None (strategy only)')}
                      onChange={(val) => setConfig((prev) => ({ ...prev, targetOutboundTag: val || '' }))}
                      options={outboundTags.map((tag) => ({ value: tag, label: tag }))}
                    />
                  </Form.Item>
                </Col>
                <Col xs={24} md={6}>
                  <Form.Item label={t('pages.xray.cleanEgress.probeInterval', 'Probe Interval (min)')}>
                    <InputNumber
                      min={60}
                      max={1440}
                      style={{ width: '100%' }}
                      value={config.probeIntervalMin}
                      onChange={(val) => setConfig((prev) => ({ ...prev, probeIntervalMin: Number(val) || 240 }))}
                    />
                  </Form.Item>
                </Col>
                <Col xs={24} md={6}>
                  <Form.Item label={t('pages.xray.cleanEgress.cooldown', 'Alert Cooldown (min)')}>
                    <InputNumber
                      min={15}
                      max={1440}
                      style={{ width: '100%' }}
                      value={config.cooldownMin}
                      onChange={(val) => setConfig((prev) => ({ ...prev, cooldownMin: Number(val) || 60 }))}
                    />
                  </Form.Item>
                </Col>
              </Row>

              <Form.Item label={t('pages.xray.cleanEgress.categories', 'High-CAPTCHA Domain Categories')}>
                <Checkbox.Group
                  options={categoryOptions}
                  value={config.categories}
                  onChange={(vals) => setConfig((prev) => ({ ...prev, categories: vals as string[] }))}
                />
              </Form.Item>

              <Form.Item
                label={t('pages.xray.cleanEgress.customDomains', 'Custom Domains')}
                extra={t('pages.xray.cleanEgress.customDomainsHelp', 'One domain per line (e.g. example.com).')}
              >
                <Input.TextArea
                  className="phoenix-ltr"
                  rows={3}
                  value={customDomainsText}
                  onChange={(e) => setCustomDomainsText(e.target.value)}
                  placeholder="example.com"
                />
              </Form.Item>

              <Form.Item
                label={t('pages.xray.cleanEgress.notifyTelegram', 'Telegram Alerts on Status Change')}
                extra={
                  telegramReady
                    ? t('pages.xray.cleanEgress.telegramReady', 'Telegram bot is configured and ready.')
                    : t('pages.xray.cleanEgress.telegramNotReady', 'Configure Telegram Bot in Panel Settings to receive alerts.')
                }
              >
                <Switch
                  checked={config.notifyTelegram}
                  disabled={!telegramReady && !config.notifyTelegram}
                  onChange={(checked) => setConfig((prev) => ({ ...prev, notifyTelegram: checked }))}
                />
              </Form.Item>
            </Form>
          </Card>
        </>
      )}
    </Space>
  );
}
