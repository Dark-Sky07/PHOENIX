import { useEffect, useState } from 'react';
import { Button, Form, Input, Select, Space, Switch, Alert } from 'antd';
import { MinusOutlined, PlusOutlined, ReloadOutlined } from '@ant-design/icons';

import { HttpUtil, RandomUtil } from '@/utils';
import { InputAddon } from '@/components/ui';

interface ApiMsg<T = unknown> {
  success?: boolean;
  obj?: T;
}

interface DNSCertificateProfile {
  id: number;
  name: string;
  domains: string[];
  enabled: boolean;
  lastIssuedAt?: number;
}

function CertificateSelector({ field, label }: { field: 'certificate' | 'coverCertificate'; label: string }) {
  const form = Form.useFormInstance();
  const source = Form.useWatch(['settings', field, 'source'], form) ?? 'panel';
  const [profiles, setProfiles] = useState<DNSCertificateProfile[]>([]);
  const [profilesLoading, setProfilesLoading] = useState(false);

  useEffect(() => {
    let alive = true;
    setProfilesLoading(true);
    void (async () => {
      try {
        const msg = await HttpUtil.get('/panel/api/setting/cert/dns-profiles', undefined, { silent: true }) as ApiMsg<DNSCertificateProfile[]>;
        if (alive && msg?.success) setProfiles(Array.isArray(msg.obj) ? msg.obj : []);
      } finally {
        if (alive) setProfilesLoading(false);
      }
    })();
    return () => { alive = false; };
  }, []);

  const enabledProfiles = profiles.filter((profile) => profile.enabled);
  return (
    <>
      <Form.Item name={['settings', field, 'source']} label={label} required>
        <Select
          options={[
            { value: 'panel', label: 'Panel certificate' },
            { value: 'dns_profile', label: 'Managed DNS certificate profile' },
          ]}
          onChange={(value) => {
            if (value === 'panel') form.setFieldValue(['settings', field, 'dnsProfileId'], undefined);
          }}
        />
      </Form.Item>
      {source === 'dns_profile' && (
        <Form.Item
          name={['settings', field, 'dnsProfileId']}
          label="DNS certificate profile"
          required
          extra="Only enabled DNS certificate profiles are available. Issue its certificate from Settings before enabling this inbound."
        >
          <Select
            loading={profilesLoading}
            placeholder="Select an issued DNS certificate profile"
            options={enabledProfiles.map((profile) => ({
              value: profile.id,
              label: `${profile.name} — ${profile.domains.join(', ') || 'no domains'}`,
            }))}
          />
        </Form.Item>
      )}
    </>
  );
}

function NativeClientList() {
  const form = Form.useFormInstance();
  return (
    <Form.List name={['settings', 'clients']}>
      {(fields, { add, remove }) => (
        <>
          <Form.Item
            label="Native clients"
            extra="At least one enabled credential is required. Later changes can also be made from the Clients page."
          >
            <Button
              size="small"
              onClick={() => add({
                email: RandomUtil.randomLowerAndNum(10),
                password: RandomUtil.randomSeq(24),
                enable: true,
              })}
            >
              <PlusOutlined /> Add client
            </Button>
          </Form.Item>
          {fields.map((field, index) => (
            <Form.Item key={field.key} wrapperCol={{ span: 24 }} required>
              <Space.Compact block>
                <InputAddon>{String(index + 1)}</InputAddon>
                <Form.Item name={[field.name, 'email']} noStyle rules={[{ required: true, message: 'Client email is required' }]}>
                  <Input placeholder="Client email" />
                </Form.Item>
                <Form.Item name={[field.name, 'password']} noStyle rules={[{ required: true, message: 'Client password is required' }]}>
                  <Input placeholder="Password" />
                </Form.Item>
                <Button
                  aria-label="Regenerate native client password"
                  icon={<ReloadOutlined />}
                  onClick={() => form.setFieldValue(
                    ['settings', 'clients', field.name, 'password'],
                    RandomUtil.randomSeq(24),
                  )}
                />
                <Form.Item name={[field.name, 'enable']} noStyle valuePropName="checked">
                  <Switch aria-label="Enable native client" />
                </Form.Item>
                <Button aria-label="Remove native client" onClick={() => remove(field.name)}>
                  <MinusOutlined />
                </Button>
              </Space.Compact>
            </Form.Item>
          ))}
        </>
      )}
    </Form.List>
  );
}

// NativeFields is deliberately compact: it exposes only the three supported
// sidecar protocols and the closed settings contract. There is no Xray stream,
// arbitrary certificate path or raw sing-box JSON escape hatch here.
export default function NativeFields({ protocol }: { protocol: 'anytls' | 'naive' | 'shadowtls' }) {
  return (
    <>
      {protocol === 'anytls' && <CertificateSelector field="certificate" label="TLS certificate" />}
      {protocol === 'naive' && (
        <>
          <CertificateSelector field="certificate" label="TLS certificate" />
          <Form.Item name={['settings', 'network']} label="Transport" required>
            <Select options={[{ value: 'tcp', label: 'HTTPS over TCP' }, { value: 'udp', label: 'QUIC over UDP' }]} />
          </Form.Item>
        </>
      )}
      {protocol === 'shadowtls' && (
        <>
          <CertificateSelector field="coverCertificate" label="Cover TLS certificate" />
          <Form.Item name={['settings', 'version']} label="ShadowTLS version">
            <Input disabled value="3" />
          </Form.Item>
          <Alert
            type="info"
            showIcon
            message="ShadowTLS profiles are delivered through the sing-box subscription"
            description="A standalone ShadowTLS URI does not include the required encrypted Shadowsocks payload, so PHOENIX intentionally does not publish one."
            className="mb-12"
          />
        </>
      )}
      <NativeClientList />
    </>
  );
}
