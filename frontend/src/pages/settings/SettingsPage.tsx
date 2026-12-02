import { useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useLocation, useNavigate } from 'react-router-dom';
import {
  Alert,
  Button,
  Card,
  ConfigProvider,
  FloatButton,
  Layout,
  Modal,
  Spin,
  message,
} from 'antd';
import {
  ApartmentOutlined,
  CloudServerOutlined,
  CloudUploadOutlined,
  CodeOutlined,
  CreditCardOutlined,
  InfoCircleOutlined,
  MessageOutlined,
  ReloadOutlined,
  SafetyOutlined,
  SaveOutlined,
  SettingOutlined,
} from '@ant-design/icons';

import { HttpUtil, PromiseUtil } from '@/utils';
import { setMessageInstance } from '@/utils/messageBus';
import { useTheme } from '@/hooks/useTheme';
import { useMediaQuery } from '@/hooks/useMediaQuery';
import { useAllSettings } from '@/api/queries/useAllSettings';
import { AllSettingSchema } from '@/schemas/setting';
import AppSidebar from '@/layouts/AppSidebar';
import { PageHeader } from '@/components/ui';
import GeneralTab from './GeneralTab';
import SecurityTab from './SecurityTab';
import TelegramTab from './TelegramTab';
import SubscriptionGeneralTab from './SubscriptionGeneralTab';
import SubscriptionFormatsTab from './SubscriptionFormatsTab';
import './SettingsPage.css';

interface ApiMsg {
  success?: boolean;
}

const tabSlugs = ['general', 'security', 'telegram', 'subscription', 'subscription-formats', 'ldap', 'cloud-backup', 'payments'];

function isIp(h: string): boolean {
  if (typeof h !== 'string') return false;
  const v4 = h.split('.');
  if (v4.length === 4 && v4.every((p) => /^\d{1,3}$/.test(p) && Number(p) <= 255)) return true;
  if (!h.includes(':') || h.includes(':::')) return false;
  const parts = h.split('::');
  if (parts.length > 2) return false;
  const split = (s: string) => (s ? s.split(':').filter(Boolean) : []);
  const head = split(parts[0]);
  const tail = split(parts[1]);
  const valid = (seg: string) => /^[0-9a-fA-F]{1,4}$/.test(seg);
  if (![...head, ...tail].every(valid)) return false;
  const groups = head.length + tail.length;
  return parts.length === 2 ? groups < 8 : groups === 8;
}

function scrollTarget() {
  return document.getElementById('content-layout') as HTMLElement;
}

export default function SettingsPage() {
  const { t } = useTranslation();
  const { isDark, isUltra, antdThemeConfig } = useTheme();
  const { isMobile } = useMediaQuery();
  const [modal, modalContextHolder] = Modal.useModal();
  const [messageApi, messageContextHolder] = message.useMessage();

  useEffect(() => {
    setMessageInstance(messageApi);
  }, [messageApi]);

  const {
    allSetting,
    updateSetting,
    fetched,
    spinning,
    setSpinning,
    saveDisabled,
    saveAll,
  } = useAllSettings();

  const [entryHost, setEntryHost] = useState('');
  const [entryPort, setEntryPort] = useState('');
  const [entryIsIP, setEntryIsIP] = useState(false);

  useEffect(() => {
     
    const host = window.location.hostname;
    setEntryHost(host);
    setEntryPort(window.location.port);
    setEntryIsIP(isIp(host));
     
  }, []);

  const [alertVisible, setAlertVisible] = useState(true);
  const location = useLocation();
  const navigate = useNavigate();
  const slug = location.hash.replace(/^#/, '');
  const activeSlug = tabSlugs.includes(slug) ? slug : 'general';

  const categories = useMemo(() => {
    const list = [
      { slug: 'general', icon: <SettingOutlined />, label: t('pages.settings.panelSettings') },
      { slug: 'security', icon: <SafetyOutlined />, label: t('pages.settings.securitySettings') },
      { slug: 'telegram', icon: <MessageOutlined />, label: t('pages.settings.TGBotSettings') },
      { slug: 'subscription', icon: <CloudServerOutlined />, label: t('pages.settings.subSettings') },
      { slug: 'ldap', icon: <ApartmentOutlined />, label: 'LDAP' },
      { slug: 'cloud-backup', icon: <CloudUploadOutlined />, label: t('pages.settings.cloudBackupTitle', 'Cloud Backup') },
      { slug: 'payments', icon: <CreditCardOutlined />, label: t('pages.settings.checkoutTitle', 'Client Checkout') },
    ];
    if (allSetting.subJsonEnable || allSetting.subClashEnable || allSetting.subSingboxEnable || activeSlug === 'subscription-formats') {
      list.push({ slug: 'subscription-formats', icon: <CodeOutlined />, label: 'Sub Formats' });
    }
    return list;
  }, [t, allSetting.subJsonEnable, allSetting.subClashEnable, allSetting.subSingboxEnable, activeSlug]);

  const activeCategory = categories.find((c) => c.slug === activeSlug) ?? categories[0];

  function rebuildUrlAfterRestart(): string {
    const { webDomain, webPort, webBasePath, webCertFile, webKeyFile } = allSetting;
    const newProtocol = (webCertFile || webKeyFile) ? 'https:' : 'http:';

    let base = webBasePath ? webBasePath.replace(/^\//, '') : '';
    if (base && !base.endsWith('/')) base += '/';

    if (!entryIsIP) {
      const url = new URL(window.location.href);
      url.pathname = `/${base}panel/settings`;
      url.protocol = newProtocol;
      return url.toString();
    }

    let finalHost = entryHost;
    let finalPort = entryPort || '';
    if (webDomain && isIp(webDomain)) finalHost = webDomain;
    if (webPort && Number(webPort) !== Number(entryPort)) finalPort = String(webPort);

    const url = new URL(`${newProtocol}//${finalHost}`);
    if (finalPort) url.port = finalPort;
    url.pathname = `/${base}panel/settings`;
    return url.toString();
  }

  async function onSave() {
    const result = AllSettingSchema.safeParse(allSetting);
    if (!result.success) {
      const issue = result.error.issues[0];
      const fieldPath = issue?.path.join('.') ?? 'value';
      const msgKey = issue?.message ?? 'somethingWentWrong';
      messageApi.error(`${fieldPath}: ${t(msgKey, { defaultValue: msgKey })}`);
      return;
    }
    await saveAll();
  }

  function restartPanel() {
    modal.confirm({
      title: t('pages.settings.restartPanel'),
      content: t('pages.settings.restartPanelDesc'),
      okText: t('pages.settings.restartPanel'),
      okButtonProps: { danger: true },
      cancelText: t('cancel'),
      onOk: async () => {
        setSpinning(true);
        try {
          const msg = await HttpUtil.post('/panel/api/setting/restartPanel') as ApiMsg;
          if (!msg?.success) return;
          await PromiseUtil.sleep(5000);
          window.location.replace(rebuildUrlAfterRestart());
        } finally {
          setSpinning(false);
        }
      },
    });
  }

  const confAlerts = useMemo<string[]>(() => {
    const out: string[] = [];
    if (window.location.protocol !== 'https:') {
      out.push(t('pages.settings.warnHttp'));
    }
    if (allSetting.webPort === 2053) {
      out.push(t('pages.settings.warnDefaultPort'));
    }
    const segs = window.location.pathname.split('/').length < 4;
    if (segs && allSetting.webBasePath === '/') {
      out.push(t('pages.settings.warnDefaultBasePath'));
    }
    if (allSetting.subEnable) {
      let subPath = allSetting.subPath;
      if (allSetting.subURI) {
        try { subPath = new URL(allSetting.subURI).pathname; } catch { /* noop */ }
      }
      if (subPath === '/sub/') {
        out.push(t('pages.settings.warnDefaultSubPath'));
      }
    }
    if (allSetting.subJsonEnable) {
      let p = allSetting.subJsonPath;
      if (allSetting.subJsonURI) {
        try { p = new URL(allSetting.subJsonURI).pathname; } catch { /* noop */ }
      }
      if (p === '/json/') {
        out.push(t('pages.settings.warnDefaultJsonPath'));
      }
    }
    return out;
  }, [allSetting, t]);

  const pageClass = useMemo(() => {
    const classes = ['settings-page'];
    if (isDark) classes.push('is-dark');
    if (isUltra) classes.push('is-ultra');
    return classes.join(' ');
  }, [isDark, isUltra]);

  const categoryBody = useMemo(() => {
    switch (activeSlug) {
      case 'security': return <SecurityTab allSetting={allSetting} updateSetting={updateSetting} />;
      case 'telegram': return <TelegramTab allSetting={allSetting} updateSetting={updateSetting} />;
      case 'subscription': return <SubscriptionGeneralTab allSetting={allSetting} updateSetting={updateSetting} />;
      case 'subscription-formats': return <SubscriptionFormatsTab allSetting={allSetting} updateSetting={updateSetting} />;
      case 'ldap': return <GeneralTab allSetting={allSetting} updateSetting={updateSetting} onlySubTab="6" />;
      case 'cloud-backup': return <GeneralTab allSetting={allSetting} updateSetting={updateSetting} onlySubTab="7" />;
      case 'payments': return <GeneralTab allSetting={allSetting} updateSetting={updateSetting} onlySubTab="11" />;
      default: return <GeneralTab allSetting={allSetting} updateSetting={updateSetting} defaultSubTab="1" />;
    }
  }, [activeSlug, allSetting, updateSetting]);

  return (
    <ConfigProvider theme={antdThemeConfig}>
      {messageContextHolder}
      {modalContextHolder}
      <Layout className={pageClass}>
        <AppSidebar />

        <Layout className="content-shell">
          <Layout.Content id="content-layout" className="content-area">
            <Spin spinning={spinning || !fetched} delay={200} description={t('loading')} size="large">
              {!fetched ? (
                <div className="loading-spacer" />
              ) : (
                <>
                  {confAlerts.length > 0 && alertVisible && (
                    <Alert
                      type="error"
                      showIcon
                      closable={{ onClose: () => setAlertVisible(false) }}
                      className="conf-alert"
                      title={t('pages.settings.securityWarnings')}
                      description={(
                        <>
                          <b>{t('pages.settings.panelExposed')}</b>
                          <ul>
                            {confAlerts.map((msg, i) => <li key={i}>{msg}</li>)}
                          </ul>
                        </>
                      )}
                    />
                  )}

                  <PageHeader
                    eyebrow={t('menu.groupSystem', 'System')}
                    title={t('menu.settings')}
                    subtitle={<span>{activeCategory.icon} {activeCategory.label}</span>}
                    actions={(
                      <>
                        {!saveDisabled && (
                          <span className="phoenix-pill is-stop phoenix-dirty">
                            <span className="phoenix-dot" />
                            {t('pages.settings.unsaved', 'Unsaved changes')}
                          </span>
                        )}
                        <Button type="primary" icon={<SaveOutlined />} disabled={saveDisabled} onClick={onSave}>
                          {t('pages.settings.save')}
                        </Button>
                        <Button danger icon={<ReloadOutlined />} disabled={!saveDisabled} onClick={restartPanel}>
                          {t('pages.settings.restartPanel')}
                        </Button>
                      </>
                    )}
                  >
                    <p className="phoenix-note"><InfoCircleOutlined /> {t('pages.settings.infoDesc')}</p>
                    <nav className="phoenix-subnav" aria-label={t('menu.settings')}>
                      {categories.map((c) => (
                        <button
                          key={c.slug}
                          type="button"
                          className={`phoenix-subnav-item${c.slug === activeSlug ? ' is-active' : ''}`}
                          onClick={() => navigate(`/settings#${c.slug}`)}
                        >
                          {c.icon}
                          {!isMobile && <span>{c.label}</span>}
                        </button>
                      ))}
                    </nav>
                  </PageHeader>

                  <FloatButton.BackTop target={scrollTarget} visibilityHeight={200} />

                  <Card className="phoenix-section-card phoenix-rise phoenix-rise-2" key={activeSlug}>
                    {categoryBody}
                  </Card>
                </>
              )}
            </Spin>
          </Layout.Content>
        </Layout>
      </Layout>
    </ConfigProvider>
  );
}
