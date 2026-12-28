import { useCallback, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  Alert,
  Button,
  Card,
  Collapse,
  Form,
  Input,
  InputNumber,
  Popconfirm,
  Space,
  Switch,
  Table,
  Tabs,
  Tag,
  Typography,
  Upload,
  message,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import {
  CopyOutlined,
  DeleteOutlined,
  DownloadOutlined,
  GlobalOutlined,
  PlusOutlined,
  ReloadOutlined,
  SaveOutlined,
  SearchOutlined,
  UploadOutlined,
} from '@ant-design/icons';

import { HttpUtil } from '@/utils';
import './SmartDnsPage.css';

const { Text, Title } = Typography;

interface ClientEntry {
  token: string;
  name: string;
  enabled: boolean;
  expiresAt: number;
  queries: number;
  bytesUp: number;
  bytesDown: number;
  lastSeen: number;
  lastIp: string;
  ddnsIp?: string;
  ddnsUpdatedAt?: number;
}

interface SmartDnsConfig {
  enabled: boolean;
  edgeIPv4: string;
  edgeIPv6: string;
  dohBaseUrl: string;
  dohListen: string;
  sniListen: string;
  outboundProxy: string;
  upstreamDns: string;
  udpEnabled: boolean;
  udpListen: string;
  dotEnabled: boolean;
  dotListen: string;
  dotCertFile: string;
  dotKeyFile: string;
  dotBaseDomain: string;
  rateLimitRps: number;
  maxConnsPerIp: number;
  idleTimeoutSec: number;
  cacheTtlSec: number;
  cacheMaxEntries: number;
  responseTtlSec: number;
  coreTunnelIp: string;
  enabledPacks: string[];
  customDomains: string[];
  uploadedDomains: string[];
  externalListUrl: string;
  externalDomains: string[];
  externalUpdatedAt: number;
  ipWhitelist: string[];
  clients: ClientEntry[];
}

interface SmartDnsStats {
  enabled: boolean;
  running: boolean;
  sniRunning: boolean;
  udpRunning: boolean;
  dotRunning: boolean;
  activeDomains: number;
  cacheSize: number;
  cacheHits: number;
  cacheMisses: number;
  cacheHitRate: number;
  dohQueries: number;
  udpQueries: number;
  dotQueries: number;
  rewritten: number;
  blocked: number;
  sniActive: number;
  sniBytesUp: number;
  sniBytesDown: number;
  activeClients: number;
  clients: ClientEntry[];
}

interface PackInfo {
  id: string;
  name: string;
  description: string;
  count: number;
  enabled: boolean;
  domains: string[];
}

interface MatchResult {
  matched: boolean;
  domain: string;
  matchedRule?: string;
  source?: string;
  pack?: string;
}

function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let val = bytes;
  let idx = 0;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx += 1;
  }
  return `${val.toFixed(val >= 100 || idx === 0 ? 0 : 1)} ${units[idx]}`;
}

export default function SmartDnsPage() {
  const { t } = useTranslation();
  const [form] = Form.useForm<SmartDnsConfig>();
  const [config, setConfig] = useState<SmartDnsConfig | null>(null);
  const [stats, setStats] = useState<SmartDnsStats | null>(null);
  const [packs, setPacks] = useState<PackInfo[]>([]);
  const [relayScript, setRelayScript] = useState('');
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);

  const [newCustom, setNewCustom] = useState('');
  const [extUrl, setExtUrl] = useState('');
  const [reloadingExt, setReloadingExt] = useState(false);
  const [testHost, setTestHost] = useState('');
  const [testResult, setTestResult] = useState<MatchResult | null>(null);
  const [newClientName, setNewClientName] = useState('');
  const [whitelistText, setWhitelistText] = useState('');

  const loadAll = useCallback(async () => {
    setLoading(true);
    try {
      const [cfgRes, stRes, packRes, relayRes] = await Promise.all([
        HttpUtil.get<SmartDnsConfig>('/panel/api/smart-dns/config'),
        HttpUtil.get<SmartDnsStats>('/panel/api/smart-dns/status'),
        HttpUtil.get<PackInfo[]>('/panel/api/smart-dns/packs'),
        HttpUtil.get<{ script: string }>('/panel/api/smart-dns/relay-script'),
      ]);
      if (cfgRes.success && cfgRes.obj) {
        setConfig(cfgRes.obj);
        form.setFieldsValue(cfgRes.obj);
        setExtUrl(cfgRes.obj.externalListUrl || '');
        setWhitelistText((cfgRes.obj.ipWhitelist || []).join('\n'));
      }
      if (stRes.success && stRes.obj) {
        setStats(stRes.obj);
      }
      if (packRes.success && Array.isArray(packRes.obj)) {
        setPacks(packRes.obj);
      }
      if (relayRes.success && relayRes.obj?.script) {
        setRelayScript(relayRes.obj.script);
      }
    } finally {
      setLoading(false);
    }
  }, [form]);

  useEffect(() => {
    void loadAll();
  }, [loadAll]);

  async function saveConfig(values: SmartDnsConfig) {
    if (!config) return;
    setSaving(true);
    try {
      const payload: SmartDnsConfig = {
        ...config,
        ...values,
      };
      const res = await HttpUtil.post<SmartDnsConfig>('/panel/api/smart-dns/config', payload, {
        headers: { 'Content-Type': 'application/json' },
      });
      if (res.success && res.obj) {
        message.success(t('smartDns.saved', 'Smart DNS settings saved'));
        await loadAll();
      }
    } finally {
      setSaving(false);
    }
  }

  async function togglePack(id: string, enabled: boolean) {
    const res = await HttpUtil.post<PackInfo[]>(
      '/panel/api/smart-dns/packs/toggle',
      { id, enabled },
      { headers: { 'Content-Type': 'application/json' } },
    );
    if (res.success && Array.isArray(res.obj)) {
      setPacks(res.obj);
      await loadAll();
    }
  }

  async function addCustomDomain() {
    if (!newCustom.trim()) return;
    const res = await HttpUtil.post<string[]>(
      '/panel/api/smart-dns/custom',
      { domain: newCustom.trim() },
      { headers: { 'Content-Type': 'application/json' } },
    );
    if (res.success) {
      setNewCustom('');
      await loadAll();
    }
  }

  async function removeCustomDomain(domain: string) {
    const res = await HttpUtil.post(
      '/panel/api/smart-dns/custom/remove',
      { domain },
      { headers: { 'Content-Type': 'application/json' } },
    );
    if (res.success) {
      await loadAll();
    }
  }

  async function handleFileUpload(file: File) {
    const fd = new FormData();
    fd.append('file', file);
    const res = await HttpUtil.post<{ imported: number }>('/panel/api/smart-dns/upload', fd);
    if (res.success) {
      message.success(`Imported ${res.obj?.imported ?? 0} domains`);
      await loadAll();
    }
    return false;
  }

  async function reloadExternalList() {
    setReloadingExt(true);
    try {
      const res = await HttpUtil.post<{ count: number }>(
        '/panel/api/smart-dns/external/reload',
        { url: extUrl.trim() },
        { headers: { 'Content-Type': 'application/json' } },
      );
      if (res.success) {
        message.success(`Loaded ${res.obj?.count ?? 0} domains from external URL`);
        await loadAll();
      }
    } finally {
      setReloadingExt(false);
    }
  }

  async function runDomainTest() {
    if (!testHost.trim()) return;
    const res = await HttpUtil.post<MatchResult>(
      '/panel/api/smart-dns/test',
      { host: testHost.trim() },
      { headers: { 'Content-Type': 'application/json' } },
    );
    if (res.success && res.obj) {
      setTestResult(res.obj);
    }
  }

  async function addClient() {
    const res = await HttpUtil.post<ClientEntry>(
      '/panel/api/smart-dns/clients',
      { name: newClientName.trim() || 'Client' },
      { headers: { 'Content-Type': 'application/json' } },
    );
    if (res.success) {
      setNewClientName('');
      await loadAll();
    }
  }

  async function toggleClient(token: string, enabled: boolean) {
    const res = await HttpUtil.post(
      '/panel/api/smart-dns/clients/toggle',
      { token, enabled },
      { headers: { 'Content-Type': 'application/json' } },
    );
    if (res.success) {
      await loadAll();
    }
  }

  async function deleteClient(token: string) {
    const res = await HttpUtil.post(
      '/panel/api/smart-dns/clients/delete',
      { token },
      { headers: { 'Content-Type': 'application/json' } },
    );
    if (res.success) {
      await loadAll();
    }
  }

  async function saveWhitelist() {
    const list = whitelistText
      .split(/\r?\n/)
      .map((s) => s.trim())
      .filter(Boolean);
    const res = await HttpUtil.post(
      '/panel/api/smart-dns/whitelist',
      { ipWhitelist: list },
      { headers: { 'Content-Type': 'application/json' } },
    );
    if (res.success) {
      message.success(t('smartDns.whitelistSaved', 'IP whitelist updated'));
      await loadAll();
    }
  }

  function copyText(val: string, label: string) {
    void navigator.clipboard.writeText(val);
    message.success(`${label} copied`);
  }

  const baseUrl = (config?.dohBaseUrl || window.location.origin).replace(/\/+$/, '');
  const dotBaseDomain = (config?.dotBaseDomain || '').trim().toLowerCase().replace(/^\.+|\.+$/g, '');
  const clientCols: ColumnsType<ClientEntry> = [
    { title: t('name', 'Name'), dataIndex: 'name', key: 'name' },
    {
      title: 'DoH URL',
      key: 'dohUrl',
      render: (_, row) => {
        const url = `${baseUrl}/dns-query/${row.token}`;
        return (
          <Space>
            <Text code className="phoenix-ltr">{url}</Text>
            <Button size="small" icon={<CopyOutlined />} onClick={() => copyText(url, 'DoH URL')} />
          </Space>
        );
      },
    },
    {
      title: t('smartDns.privateDnsHost', 'Android Private DNS (DoT)'),
      key: 'dotHost',
      render: (_, row) => {
        if (!dotBaseDomain) {
          return <Text type="secondary">-</Text>;
        }
        const host = `${row.token}.${dotBaseDomain}`;
        return (
          <Space>
            <Text code className="phoenix-ltr">{host}</Text>
            <Button size="small" icon={<CopyOutlined />} onClick={() => copyText(host, 'Private DNS')} />
          </Space>
        );
      },
    },
    {
      title: t('smartDns.ddnsUrl', 'DDNS Update URL'),
      key: 'ddnsUrl',
      render: (_, row) => {
        const url = `${baseUrl}/dns-ddns/${row.token}`;
        return (
          <Space>
            <Button size="small" icon={<CopyOutlined />} onClick={() => copyText(url, 'DDNS URL')}>
              {row.ddnsIp ? row.ddnsIp : t('copy', 'Copy')}
            </Button>
          </Space>
        );
      },
    },
    {
      title: t('smartDns.queries', 'Queries'),
      dataIndex: 'queries',
      key: 'queries',
      render: (v: number) => <span className="phoenix-ltr">{v.toLocaleString()}</span>,
    },
    {
      title: t('smartDns.traffic', 'SNI Traffic'),
      key: 'traffic',
      render: (_, row) => (
        <span className="phoenix-ltr">
          {formatBytes((row.bytesUp || 0) + (row.bytesDown || 0))}
        </span>
      ),
    },
    {
      title: t('smartDns.enabled', 'Enabled'),
      key: 'enabled',
      render: (_, row) => (
        <Switch checked={row.enabled} onChange={(checked) => void toggleClient(row.token, checked)} />
      ),
    },
    {
      title: '',
      key: 'actions',
      render: (_, row) => (
        <Space>
          <Button
            size="small"
            icon={<DownloadOutlined />}
            title={t('smartDns.downloadMobileconfig', 'Download iOS / macOS .mobileconfig')}
            href={`/panel/api/smart-dns/clients/${encodeURIComponent(row.token)}/mobileconfig`}
          >
            .mobileconfig
          </Button>
          <Popconfirm title="Delete this client token?" onConfirm={() => void deleteClient(row.token)}>
            <Button size="small" danger icon={<DeleteOutlined />} />
          </Popconfirm>
        </Space>
      ),
    },
  ];

  const customList = config?.customDomains || [];
  const uploadedList = config?.uploadedDomains || [];

  return (
    <div className="smartdns-page">
      <div className="smartdns-header">
        <Space align="center">
          <GlobalOutlined style={{ fontSize: 22 }} />
          <div>
            <Title level={4} style={{ margin: 0 }}>{t('smartDns.title', 'Smart DNS & SNI Proxy')}</Title>
            <Text type="secondary">{t('smartDns.subtitle', 'Anti-sanction DoH resolver with allowlist-only SNI proxy and WARP/outbound routing')}</Text>
          </div>
        </Space>
        <Space>
          <Tag color={stats?.enabled ? 'success' : 'default'}>
            {stats?.enabled ? t('smartDns.running', 'Active') : t('smartDns.disabled', 'Disabled')}
          </Tag>
          {stats?.dotRunning && <Tag color="processing">DoT :853</Tag>}
          <Button icon={<ReloadOutlined />} loading={loading} onClick={() => void loadAll()}>
            {t('refresh', 'Refresh')}
          </Button>
        </Space>
      </div>

      <div className="smartdns-stats-grid">
        <div className="smartdns-stat-card">
          <div className="smartdns-stat-label">{t('smartDns.activeDomains', 'Active Domains')}</div>
          <div className="smartdns-stat-value phoenix-ltr">{(stats?.activeDomains ?? 0).toLocaleString()}</div>
        </div>
        <div className="smartdns-stat-card">
          <div className="smartdns-stat-label">{t('smartDns.dohQueries', 'DoH Queries')}</div>
          <div className="smartdns-stat-value phoenix-ltr">{(stats?.dohQueries ?? 0).toLocaleString()}</div>
        </div>
        <div className="smartdns-stat-card">
          <div className="smartdns-stat-label">{t('smartDns.cacheHitRate', 'Cache Hit Rate')}</div>
          <div className="smartdns-stat-value phoenix-ltr">{(stats?.cacheHitRate ?? 0).toFixed(1)}%</div>
        </div>
        <div className="smartdns-stat-card">
          <div className="smartdns-stat-label">{t('smartDns.sniTraffic', 'SNI Bytes')}</div>
          <div className="smartdns-stat-value phoenix-ltr">
            {formatBytes((stats?.sniBytesUp ?? 0) + (stats?.sniBytesDown ?? 0))}
          </div>
        </div>
        <div className="smartdns-stat-card">
          <div className="smartdns-stat-label">{t('smartDns.activeClients', 'Active Clients')}</div>
          <div className="smartdns-stat-value phoenix-ltr">{(stats?.activeClients ?? 0).toLocaleString()}</div>
        </div>
      </div>

      <Tabs
        items={[
          {
            key: 'settings',
            label: t('smartDns.tabOverview', 'Overview & Settings'),
            children: (
              <Card styles={{ body: { padding: 20 } }}>
                <Form form={form} layout="vertical" onFinish={(v) => void saveConfig(v)}>
                  <div className="smartdns-form-grid">
                    <Form.Item name="enabled" label={t('smartDns.enableService', 'Enable Smart DNS & SNI Proxy')} valuePropName="checked">
                      <Switch />
                    </Form.Item>
                    <Form.Item name="udpEnabled" label={t('smartDns.enableUdp', 'Enable Whitelisted UDP/53')} valuePropName="checked">
                      <Switch />
                    </Form.Item>
                    <Form.Item name="edgeIPv4" label={t('smartDns.edgeIPv4', 'Public Edge IPv4 (Iran Relay)')}>
                      <Input className="phoenix-ltr" placeholder="185.x.x.x" />
                    </Form.Item>
                    <Form.Item name="edgeIPv6" label={t('smartDns.edgeIPv6', 'Public Edge IPv6 (optional)')}>
                      <Input className="phoenix-ltr" placeholder="2001:db8::1" />
                    </Form.Item>
                    <Form.Item name="dohBaseUrl" label={t('smartDns.dohBaseUrl', 'Public DoH Base URL')}>
                      <Input className="phoenix-ltr" placeholder="https://dns.example.com" />
                    </Form.Item>
                    <Form.Item name="sniListen" label={t('smartDns.sniListen', 'SNI Proxy Listen Address')}>
                      <Input className="phoenix-ltr" placeholder=":8443" />
                    </Form.Item>
                    <Form.Item name="outboundProxy" label={t('smartDns.outboundProxy', 'Outbound SOCKS5 / HTTP Proxy (WARP / WireGuard)')}>
                      <Input className="phoenix-ltr" placeholder="socks5://127.0.0.1:10808" />
                    </Form.Item>
                    <Form.Item name="upstreamDns" label={t('smartDns.upstreamDns', 'Upstream DNS')}>
                      <Input className="phoenix-ltr" placeholder="1.1.1.1:53" />
                    </Form.Item>
                    <Form.Item name="udpListen" label={t('smartDns.udpListen', 'UDP Listen Address')}>
                      <Input className="phoenix-ltr" placeholder=":5353" />
                    </Form.Item>
                    <Form.Item name="coreTunnelIp" label={t('smartDns.coreTunnelIp', 'Core Tunnel IP (for Relay Script)')}>
                      <Input className="phoenix-ltr" placeholder="10.8.0.1" />
                    </Form.Item>
                    <Form.Item name="rateLimitRps" label={t('smartDns.rateLimitRps', 'Rate Limit (req/s per IP)')}>
                      <InputNumber min={1} max={5000} style={{ width: '100%' }} />
                    </Form.Item>
                    <Form.Item name="maxConnsPerIp" label={t('smartDns.maxConnsPerIp', 'Max SNI Connections / IP')}>
                      <InputNumber min={1} max={1024} style={{ width: '100%' }} />
                    </Form.Item>
                    <Form.Item name="idleTimeoutSec" label={t('smartDns.idleTimeoutSec', 'Idle Timeout (s)')}>
                      <InputNumber min={10} max={3600} style={{ width: '100%' }} />
                    </Form.Item>
                    <Form.Item name="cacheTtlSec" label={t('smartDns.cacheTtlSec', 'Max Cache TTL (s)')}>
                      <InputNumber min={10} max={86400} style={{ width: '100%' }} />
                    </Form.Item>
                    <Form.Item name="responseTtlSec" label={t('smartDns.responseTtlSec', 'Rewritten Answer TTL (s)')}>
                      <InputNumber min={5} max={3600} style={{ width: '100%' }} />
                    </Form.Item>
                  </div>
                  <Card
                    size="small"
                    title={t('smartDns.dotSettings', 'DNS-over-TLS (DoT, port 853 — RFC 7858)')}
                    styles={{ body: { padding: 16 } }}
                    style={{ marginBottom: 16 }}
                  >
                    <div className="smartdns-form-grid">
                      <Form.Item name="dotEnabled" label={t('smartDns.enableDot', 'Enable DoT Listener (Android Private DNS)')} valuePropName="checked">
                        <Switch />
                      </Form.Item>
                      <Form.Item name="dotListen" label={t('smartDns.dotListen', 'DoT Listen Address')}>
                        <Input className="phoenix-ltr" placeholder=":853" />
                      </Form.Item>
                      <Form.Item name="dotBaseDomain" label={t('smartDns.dotBaseDomain', 'DoT Base Domain (SNI Auth)')}>
                        <Input className="phoenix-ltr" placeholder="dns.example.com" />
                      </Form.Item>
                      <Form.Item name="dotCertFile" label={t('smartDns.dotCertFile', 'DoT TLS Certificate Path')}>
                        <Input className="phoenix-ltr" placeholder="/etc/letsencrypt/live/dns.example.com/fullchain.pem" />
                      </Form.Item>
                      <Form.Item name="dotKeyFile" label={t('smartDns.dotKeyFile', 'DoT TLS Private Key Path')}>
                        <Input className="phoenix-ltr" placeholder="/etc/letsencrypt/live/dns.example.com/privkey.pem" />
                      </Form.Item>
                    </div>
                  </Card>
                  <Button type="primary" htmlType="submit" icon={<SaveOutlined />} loading={saving}>
                    {t('save', 'Save Settings')}
                  </Button>
                </Form>
              </Card>
            ),
          },
          {
            key: 'packs',
            label: t('smartDns.tabPacks', 'Sanctioned Packs'),
            children: (
              <div className="smartdns-packs-grid">
                {packs.map((pack) => (
                  <div key={pack.id} className={`smartdns-pack-card${pack.enabled ? ' is-enabled' : ''}`}>
                    <div className="smartdns-pack-top">
                      <div>
                        <Text strong>{pack.name}</Text>{' '}
                        <Tag>{pack.count}</Tag>
                        <div><Text type="secondary" style={{ fontSize: 12 }}>{pack.description}</Text></div>
                      </div>
                      <Switch checked={pack.enabled} onChange={(checked) => void togglePack(pack.id, checked)} />
                    </div>
                    <Collapse
                      size="small"
                      items={[
                        {
                          key: 'domains',
                          label: t('smartDns.previewDomains', 'Preview domains'),
                          children: (
                            <div className="smartdns-pack-domains">
                              {pack.domains.map((d) => (
                                <Tag key={d} className="phoenix-ltr">{d}</Tag>
                              ))}
                            </div>
                          ),
                        },
                      ]}
                    />
                  </div>
                ))}
              </div>
            ),
          },
          {
            key: 'custom',
            label: t('smartDns.tabCustom', 'Custom Lists'),
            children: (
              <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
                <Card title={t('smartDns.matcherTester', 'Live Domain Matcher Tester')} styles={{ body: { padding: 16 } }}>
                  <Space.Compact style={{ width: '100%', maxWidth: 520 }}>
                    <Input
                      className="phoenix-ltr"
                      placeholder="api.openai.com"
                      value={testHost}
                      onChange={(e) => setTestHost(e.target.value)}
                      onPressEnter={() => void runDomainTest()}
                    />
                    <Button type="primary" icon={<SearchOutlined />} onClick={() => void runDomainTest()}>
                      {t('test', 'Test')}
                    </Button>
                  </Space.Compact>
                  {testResult && (
                    <Alert
                      style={{ marginTop: 12 }}
                      type={testResult.matched ? 'success' : 'info'}
                      showIcon
                      title={
                        testResult.matched
                          ? `${testResult.domain} matched (${testResult.source}${testResult.pack ? `: ${testResult.pack}` : ''}) via ${testResult.matchedRule}`
                          : `${testResult.domain || testHost} does not match any active rule (forwarded upstream)`
                      }
                    />
                  )}
                </Card>

                <Card title={t('smartDns.manualAndUpload', 'Manual Domains & File Upload')} styles={{ body: { padding: 16 } }}>
                  <Space wrap style={{ marginBottom: 12 }}>
                    <Input
                      className="phoenix-ltr"
                      style={{ width: 280 }}
                      placeholder="example.com"
                      value={newCustom}
                      onChange={(e) => setNewCustom(e.target.value)}
                      onPressEnter={() => void addCustomDomain()}
                    />
                    <Button type="primary" icon={<PlusOutlined />} onClick={() => void addCustomDomain()}>
                      {t('add', 'Add')}
                    </Button>
                    <Upload accept=".txt,.list,.csv" showUploadList={false} beforeUpload={(f) => handleFileUpload(f)}>
                      <Button icon={<UploadOutlined />}>{t('smartDns.uploadFile', 'Upload .txt / .list / .csv')}</Button>
                    </Upload>
                  </Space>
                  <div className="smartdns-pack-domains">
                    {customList.map((d) => (
                      <Tag key={`c-${d}`} closable onClose={() => void removeCustomDomain(d)} className="phoenix-ltr">
                        {d}
                      </Tag>
                    ))}
                    {uploadedList.map((d) => (
                      <Tag key={`u-${d}`} color="blue" closable onClose={() => void removeCustomDomain(d)} className="phoenix-ltr">
                        {d}
                      </Tag>
                    ))}
                  </div>
                </Card>

                <Card title={t('smartDns.externalList', 'External Domain List URL')} styles={{ body: { padding: 16 } }}>
                  <Space.Compact style={{ width: '100%', maxWidth: 620 }}>
                    <Input
                      className="phoenix-ltr"
                      placeholder="https://example.com/sanctioned-domains.txt"
                      value={extUrl}
                      onChange={(e) => setExtUrl(e.target.value)}
                    />
                    <Button icon={<ReloadOutlined />} loading={reloadingExt} onClick={() => void reloadExternalList()}>
                      {t('smartDns.syncNow', 'Sync Now')}
                    </Button>
                  </Space.Compact>
                  <div style={{ marginTop: 8 }}>
                    <Text type="secondary">
                      {(config?.externalDomains?.length ?? 0).toLocaleString()} {t('smartDns.externalLoaded', 'domains loaded')}
                    </Text>
                  </div>
                </Card>
              </Space>
            ),
          },
          {
            key: 'clients',
            label: t('smartDns.tabClients', 'Clients & Iran Edge Relay'),
            children: (
              <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
                <Card title={t('smartDns.clientTokens', 'DoH Client Tokens & Accounting')} styles={{ body: { padding: 16 } }}>
                  <Space wrap style={{ marginBottom: 12 }}>
                    <Input
                      style={{ width: 220 }}
                      placeholder={t('smartDns.clientName', 'Client name')}
                      value={newClientName}
                      onChange={(e) => setNewClientName(e.target.value)}
                      onPressEnter={() => void addClient()}
                    />
                    <Button type="primary" icon={<PlusOutlined />} onClick={() => void addClient()}>
                      {t('smartDns.createToken', 'Create DoH Token')}
                    </Button>
                  </Space>
                  <Table
                    rowKey="token"
                    columns={clientCols}
                    dataSource={stats?.clients || []}
                    pagination={{ pageSize: 10 }}
                    scroll={{ x: 'max-content' }}
                  />
                </Card>

                <Card title={t('smartDns.ipWhitelist', 'UDP/53 IP Whitelist (CIDR)')} styles={{ body: { padding: 16 } }}>
                  <Input.TextArea
                    rows={3}
                    className="phoenix-ltr"
                    value={whitelistText}
                    onChange={(e) => setWhitelistText(e.target.value)}
                    placeholder="127.0.0.1/32"
                  />
                  <Button style={{ marginTop: 10 }} type="primary" icon={<SaveOutlined />} onClick={() => void saveWhitelist()}>
                    {t('smartDns.saveWhitelist', 'Save Whitelist')}
                  </Button>
                </Card>

                <Card
                  title={t('smartDns.relayScript', 'Iran Edge Relay Setup Script')}
                  extra={
                    <Button icon={<CopyOutlined />} onClick={() => copyText(relayScript, 'Relay script')}>
                      {t('copy', 'Copy')}
                    </Button>
                  }
                  styles={{ body: { padding: 16 } }}
                >
                  <Alert
                    type="warning"
                    showIcon
                    style={{ marginBottom: 12 }}
                    title={t('smartDns.relayWarning', 'If port 443 is already used by nginx, Caddy, Xray, or the panel, change EDGE_LISTEN_PORT or multiplex via nginx stream.')}
                  />
                  <pre className="smartdns-code-block">{relayScript}</pre>
                </Card>
              </Space>
            ),
          },
        ]}
      />
    </div>
  );
}
