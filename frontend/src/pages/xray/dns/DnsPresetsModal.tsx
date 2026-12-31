import { useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Button, Empty, Input, Modal, Segmented, Space, Tag } from 'antd';
import { SearchOutlined } from '@ant-design/icons';
import './DnsPresetsModal.css';

interface DnsPresetsModalProps {
  open: boolean;
  onClose: () => void;
  onInstall: (servers: string[]) => void;
}

type PresetCategory = 'global' | 'iran';
type PresetKind = 'dns' | 'doh' | 'security' | 'adblock' | 'family' | 'anti-sanction' | 'local';
type FilterTab = 'all' | 'global' | 'iran' | 'doh' | 'family';

interface DnsPreset {
  name: string;
  category: PresetCategory;
  kind: PresetKind;
  isDoh?: boolean;
  data: string[];
}

const PRESETS: DnsPreset[] = [
  // Global public resolvers
  { name: 'Cloudflare DNS', category: 'global', kind: 'dns', data: ['1.1.1.1', '1.0.0.1', '2606:4700:4700::1111', '2606:4700:4700::1001'] },
  { name: 'Cloudflare DNS (DoH)', category: 'global', kind: 'doh', isDoh: true, data: ['https+local://1.1.1.1/dns-query', 'https+local://1.0.0.1/dns-query'] },
  { name: 'Cloudflare Security', category: 'global', kind: 'security', data: ['1.1.1.2', '1.0.0.2', '2606:4700:4700::1112', '2606:4700:4700::1002'] },
  { name: 'Cloudflare Security (DoH)', category: 'global', kind: 'security', isDoh: true, data: ['https+local://1.1.1.2/dns-query', 'https+local://1.0.0.2/dns-query'] },
  { name: 'Cloudflare Family DNS', category: 'global', kind: 'family', data: ['1.1.1.3', '1.0.0.3', '2606:4700:4700::1113', '2606:4700:4700::1003'] },
  { name: 'Cloudflare Family (DoH)', category: 'global', kind: 'family', isDoh: true, data: ['https+local://1.1.1.3/dns-query', 'https+local://1.0.0.3/dns-query'] },
  { name: 'Google DNS', category: 'global', kind: 'dns', data: ['8.8.8.8', '8.8.4.4', '2001:4860:4860::8888', '2001:4860:4860::8844'] },
  { name: 'Google DNS (DoH)', category: 'global', kind: 'doh', isDoh: true, data: ['https+local://8.8.8.8/dns-query', 'https+local://8.8.4.4/dns-query'] },
  { name: 'Quad9 DNS', category: 'global', kind: 'security', data: ['9.9.9.9', '149.112.112.112', '2620:fe::fe', '2620:fe::9'] },
  { name: 'Quad9 DNS (DoH)', category: 'global', kind: 'security', isDoh: true, data: ['https+local://9.9.9.9/dns-query', 'https+local://149.112.112.112/dns-query'] },
  { name: 'Quad9 Unfiltered', category: 'global', kind: 'dns', data: ['9.9.9.10', '149.112.112.10', '2620:fe::10', '2620:fe::fe:10'] },
  { name: 'AdGuard DNS', category: 'global', kind: 'adblock', data: ['94.140.14.14', '94.140.15.15', '2a10:50c0::ad1:ff', '2a10:50c0::ad2:ff'] },
  { name: 'AdGuard DNS (DoH)', category: 'global', kind: 'adblock', isDoh: true, data: ['https+local://dns.adguard-dns.com/dns-query', '94.140.14.14', '94.140.15.15', '2a10:50c0::ad1:ff', '2a10:50c0::ad2:ff'] },
  { name: 'AdGuard Non-Filtering', category: 'global', kind: 'dns', data: ['94.140.14.140', '94.140.14.141', '2a10:50c0::1:ff', '2a10:50c0::2:ff'] },
  { name: 'AdGuard Non-Filtering (DoH)', category: 'global', kind: 'doh', isDoh: true, data: ['https+local://unfiltered.adguard-dns.com/dns-query', '94.140.14.140', '94.140.14.141', '2a10:50c0::1:ff', '2a10:50c0::2:ff'] },
  { name: 'AdGuard Family DNS', category: 'global', kind: 'family', data: ['94.140.14.15', '94.140.15.16', '2a10:50c0::bad1:ff', '2a10:50c0::bad2:ff'] },
  { name: 'AdGuard Family (DoH)', category: 'global', kind: 'family', isDoh: true, data: ['https+local://family.adguard-dns.com/dns-query', '94.140.14.15', '94.140.15.16', '2a10:50c0::bad1:ff', '2a10:50c0::bad2:ff'] },
  { name: 'Control D Unfiltered (DoH)', category: 'global', kind: 'doh', isDoh: true, data: ['https+local://freedns.controld.com/p0', '76.76.2.0', '76.76.10.0', '2606:1a40::', '2606:1a40:1::'] },
  { name: 'Control D Malware (DoH)', category: 'global', kind: 'security', isDoh: true, data: ['https+local://freedns.controld.com/p1', '76.76.2.1', '76.76.10.1', '2606:1a40::1', '2606:1a40:1::1'] },
  { name: 'Control D Ads & Trackers (DoH)', category: 'global', kind: 'adblock', isDoh: true, data: ['https+local://freedns.controld.com/p2', '76.76.2.2', '76.76.10.2', '2606:1a40::2', '2606:1a40:1::2'] },
  { name: 'OpenDNS Home', category: 'global', kind: 'dns', data: ['208.67.222.222', '208.67.220.220', '2620:119:35::35', '2620:119:53::53'] },
  { name: 'OpenDNS (DoH)', category: 'global', kind: 'doh', isDoh: true, data: ['https+local://doh.opendns.com/dns-query'], '208.67.222.222', '208.67.220.220', '2620:119:35::35', '2620:119:53::53'] },
  { name: 'OpenDNS FamilyShield', category: 'global', kind: 'family', data: ['208.67.222.123', '208.67.220.123', '2620:119:35::123', '2620:119:53::123'] },
  { name: 'CleanBrowsing Security', category: 'global', kind: 'security', data: ['185.228.168.9', '185.228.169.9'] },
  { name: 'CleanBrowsing Security (DoH)', category: 'global', kind: 'security', isDoh: true, data: ['https+local://doh.cleanbrowsing.org/doh/security-filter/', '185.228.168.9', '185.228.169.9'] },
  { name: 'CleanBrowsing Family', category: 'global', kind: 'family', data: ['185.228.168.168', '185.228.169.168', '2a0d:2a00:1::', '2a0d:2a00:2::'] },
  { name: 'CleanBrowsing Family (DoH)', category: 'global', kind: 'family', isDoh: true, data: ['https+local://doh.cleanbrowsing.org/doh/family-filter/', '185.228.168.168', '185.228.169.168', '2a0d:2a00:1::', '2a0d:2a00:2::'] },
  { name: 'DNS.SB', category: 'global', kind: 'dns', data: ['185.222.222.222', '45.11.45.11', '2a09::', '2a11::'] },
  { name: 'DNS.SB (DoH)', category: 'global', kind: 'doh', isDoh: true, data: ['https+local://185.222.222.222/dns-query', 'https+local://45.11.45.11/dns-query'] },
  { name: 'Yandex DNS', category: 'global', kind: 'dns', data: ['77.88.8.8', '77.88.8.1', '2a02:6b8::feed:0ff', '2a02:6b8:0:1::feed:0ff'] },
  { name: 'AliDNS', category: 'global', kind: 'dns', data: ['223.5.5.5', '223.6.6.6'] },
  { name: 'AliDNS (DoH)', category: 'global', kind: 'doh', isDoh: true, data: ['https+local://223.5.5.5/dns-query', 'https+local://223.6.6.6/dns-query'] },
  { name: 'Localhost', category: 'global', kind: 'local', data: ['localhost'] },
  // Iran-friendly & anti-sanction resolvers
  { name: 'Shecan (Free)', category: 'iran', kind: 'anti-sanction', data: ['178.22.122.100', '185.51.200.2'] },
  { name: 'Shecan (DoH)', category: 'iran', kind: 'anti-sanction', isDoh: true, data: ['https+local://free.shecan.ir/dns-query', '178.22.122.100', '185.51.200.2'] },
  { name: 'Electro', category: 'iran', kind: 'anti-sanction', data: ['78.157.42.100', '78.157.42.101'] },
  { name: '403.online', category: 'iran', kind: 'anti-sanction', data: ['10.202.10.202', '10.202.10.102'] },
  { name: '403.online (DoH)', category: 'iran', kind: 'anti-sanction', isDoh: true, data: ['https+local://dns.403.online/dns-query', '10.202.10.202', '10.202.10.102'] },
  { name: 'Radar Game', category: 'iran', kind: 'anti-sanction', data: ['10.202.10.10', '10.202.10.11'] },
  { name: 'Begzar', category: 'iran', kind: 'anti-sanction', data: ['185.55.226.26', '185.55.225.25'] },
  { name: 'Hostiran', category: 'iran', kind: 'anti-sanction', data: ['172.29.0.100', '172.29.2.100'] },
];

const KIND_COLOR: Record<PresetKind, string> = {
  dns: 'green',
  doh: 'blue',
  security: 'geekblue',
  adblock: 'cyan',
  family: 'purple',
  'anti-sanction': 'gold',
  local: 'default',
};

export default function DnsPresetsModal({ open, onClose, onInstall }: DnsPresetsModalProps) {
  const { t } = useTranslation();
  const [filter, setFilter] = useState<FilterTab>('all');
  const [query, setQuery] = useState('');

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    return PRESETS.filter((preset) => {
      if (filter === 'global' && preset.category !== 'global') return false;
      if (filter === 'iran' && preset.category !== 'iran') return false;
      if (filter === 'doh' && !preset.isDoh) return false;
      if (filter === 'family' && preset.kind !== 'family') return false;
      if (!q) return true;
      return preset.name.toLowerCase().includes(q)
        || preset.data.some((d) => d.toLowerCase().includes(q));
    });
  }, [filter, query]);

  function kindLabel(kind: PresetKind): string {
    switch (kind) {
      case 'doh': return t('pages.xray.dns.dnsPresetDoh', 'DoH');
      case 'security': return t('pages.xray.dns.dnsPresetSecurity', 'Security');
      case 'adblock': return t('pages.xray.dns.dnsPresetAdblock', 'Ad-Block');
      case 'family': return t('pages.xray.dns.dnsPresetFamily');
      case 'anti-sanction': return t('pages.xray.dns.dnsPresetAntiSanction', 'Anti-Sanction');
      case 'local': return t('pages.xray.dns.dnsPresetLocal', 'Local');
      default: return 'DNS';
    }
  }

  return (
    <Modal
      open={open}
      title={t('pages.xray.dns.dnsPresetTitle')}
      footer={null}
      width={620}
      mask={{ closable: false }}
      onCancel={onClose}
    >
      <div className="dns-preset-toolbar">
        <Segmented<FilterTab>
          block
          value={filter}
          onChange={setFilter}
          options={[
            { label: t('pages.xray.dns.dnsPresetAll', 'All'), value: 'all' },
            { label: t('pages.xray.dns.dnsPresetGlobal', 'Global'), value: 'global' },
            { label: t('pages.xray.dns.dnsPresetIran', 'Iran'), value: 'iran' },
            { label: t('pages.xray.dns.dnsPresetDoh', 'DoH'), value: 'doh' },
            { label: t('pages.xray.dns.dnsPresetFamily'), value: 'family' },
          ]}
        />
        <Input
          allowClear
          prefix={<SearchOutlined />}
          value={query}
          placeholder={t('pages.xray.dns.dnsPresetSearch', 'Search preset or IP/URL...')}
          onChange={(e) => setQuery(e.target.value)}
        />
      </div>
      {filtered.length === 0 ? (
        <Empty description={t('pages.xray.dns.dnsPresetEmpty', 'No matching DNS presets')} />
      ) : (
        <div className="preset-list">
          {filtered.map((preset) => (
            <div key={preset.name} className="preset-row">
              <div className="preset-meta">
                <Space size="small" align="center" wrap>
                  <Tag color={KIND_COLOR[preset.kind]}>{kindLabel(preset.kind)}</Tag>
                  {preset.isDoh && preset.kind !== 'doh' && (
                    <Tag color="blue">{t('pages.xray.dns.dnsPresetDoh', 'DoH')}</Tag>
                  )}
                  <span className="preset-name">{preset.name}</span>
                </Space>
                <span className="preset-addrs phoenix-ltr">{preset.data.join(', ')}</span>
              </div>
              <Button type="primary" size="small" onClick={() => onInstall([...preset.data])}>
                {t('install')}
              </Button>
            </div>
          ))}
        </div>
      )}
    </Modal>
  );
      }
