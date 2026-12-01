import { useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import { Alert, Button, Card, Tooltip } from 'antd';
import {
  ApiOutlined,
  ArrowRightOutlined,
  CheckCircleOutlined,
  CloudServerOutlined,
  ExclamationCircleOutlined,
  QuestionCircleOutlined,
  SafetyCertificateOutlined,
} from '@ant-design/icons';

import type { NativeSidecarInfo } from '@/models/status';
import './NativeProtocolsPanel.css';

type RuntimeTone = 'running' | 'stop' | 'error' | 'unknown';

function runtimeTone(status?: NativeSidecarInfo): RuntimeTone {
  // Unsupported or partially validated data is intentionally neutral. It must
  // never inherit a green runtime treatment from a stale/malformed state.
  if (!status || !status.supported) return 'unknown';
  if (status.state === 'running' || status.state === 'stop' || status.state === 'error') return status.state;
  return 'unknown';
}

function RuntimeIcon({ tone }: { tone: RuntimeTone }) {
  if (tone === 'running') return <CheckCircleOutlined />;
  if (tone === 'error') return <ExclamationCircleOutlined />;
  if (tone === 'unknown') return <QuestionCircleOutlined />;
  return <CloudServerOutlined />;
}

/**
 * Read-only runtime summary for the PHOENIX-owned sing-box sidecar. Native
 * protocols intentionally have no start/stop/config controls here: their
 * lifecycle is reconciled from the managed inbound records.
 */
export default function NativeProtocolsPanel({
  status,
  onOpenInbounds,
}: {
  status?: NativeSidecarInfo;
  onOpenInbounds: () => void;
}) {
  const { t } = useTranslation();
  const tone = runtimeTone(status);
  const stateLabel = useMemo(() => {
    if (!status) return t('pages.index.nativeStatusUnavailable');
    if (!status.supported) return t('pages.index.nativeStatusUnsupported');
    return t(`pages.index.nativeStatus${tone.charAt(0).toUpperCase()}${tone.slice(1)}`);
  }, [status, tone, t]);

  const message = useMemo(() => {
    if (!status) return t('pages.index.nativeStatusUnavailableDescription');
    if (!status.supported) return t('pages.index.nativeStatusUnsupportedDescription');
    if (tone === 'unknown') return t('pages.index.nativeStatusUnknownDescription');
    if (tone === 'error') return t('pages.index.nativeStatusErrorDescription');
    if (status.inboundCount === 0) return t('pages.index.nativeEmptyDescription');
    if (tone === 'running') return t('pages.index.nativeStatusRunningDescription', { count: status.inboundCount });
    return t('pages.index.nativeStatusStoppedDescription');
  }, [status, tone, t]);

  const canShowError = tone === 'error' && Boolean(status?.errorMsg.trim());
  const reconciliationLabel = useMemo(() => {
    const reconciledAt = status?.lastReconciledAt ?? 0;
    if (!Number.isFinite(reconciledAt) || reconciledAt <= 0) return t('pages.index.nativeNeverReconciled');
    return t('pages.index.nativeLastReconciled', {
      time: new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' }).format(reconciledAt),
    });
  }, [status?.lastReconciledAt, t]);

  return (
    <Card
      className={`native-protocol-panel is-${tone}`}
      title={(
        <span className="native-protocol-title">
          <span className="native-protocol-title-icon"><ApiOutlined /></span>
          <span>
            <span className="phoenix-eyebrow">{t('pages.index.nativeManagedEyebrow')}</span>
            <span className="native-protocol-title-copy">{t('pages.index.nativeProtocolsTitle')}</span>
          </span>
        </span>
      )}
      extra={(
        <span className={`phoenix-pill is-${tone}`} aria-label={stateLabel}>
          <span className="phoenix-dot" />
          {stateLabel}
        </span>
      )}
    >
      <div className="native-protocol-content">
        <div className="native-protocol-summary">
          <span className={`native-protocol-runtime-icon is-${tone}`}><RuntimeIcon tone={tone} /></span>
          <div>
            <p>{message}</p>
            <span className="native-protocol-managed-note"><SafetyCertificateOutlined /> {t('pages.index.nativeManagedNote')}</span>
          </div>
        </div>

        <div className="native-protocol-tags" aria-label={t('pages.index.nativeProtocolListLabel')}>
          <span>AnyTLS</span>
          <span>Naive</span>
          <span>ShadowTLS v3</span>
        </div>

        <div className="native-protocol-stats" aria-label={t('pages.index.nativeRuntimeMetrics')}>
          <div className="native-protocol-stat">
            <span>{t('pages.index.nativeInbounds')}</span>
            <strong>{status?.inboundCount ?? '—'}</strong>
          </div>
          <div className="native-protocol-stat">
            <span>{t('pages.index.nativeClients')}</span>
            <strong>{status?.clientCount ?? '—'}</strong>
          </div>
          <div className="native-protocol-stat">
            <span>{t('pages.index.nativeRuntime')}</span>
            <strong>sing-box</strong>
          </div>
        </div>

        {canShowError && (
          <Alert
            className="native-protocol-error"
            type="error"
            showIcon
            message={t('pages.index.nativeReconcileIssue')}
            description={<span className="native-protocol-error-message">{status?.errorMsg}</span>}
          />
        )}

        <div className="native-protocol-footer">
          <div className="native-protocol-footer-copy">
            <span>{t('pages.index.nativeManageHint')}</span>
            <span className="native-protocol-last-reconciled">{reconciliationLabel}</span>
          </div>
          <Tooltip title={t('pages.index.nativeOpenInboundsHint')}>
            <Button
              type="link"
              icon={<ArrowRightOutlined />}
              iconPosition="end"
              aria-label={t('pages.index.nativeOpenInbounds')}
              onClick={onOpenInbounds}
            >
              {t('pages.index.nativeOpenInbounds')}
            </Button>
          </Tooltip>
        </div>
      </div>
    </Card>
  );
}
