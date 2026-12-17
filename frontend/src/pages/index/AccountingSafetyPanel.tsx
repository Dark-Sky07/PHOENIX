import { useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import { Button, Card, Tag } from 'antd';
import {
  CheckCircleFilled,
  ExclamationCircleFilled,
  SafetyCertificateOutlined,
  WarningFilled,
} from '@ant-design/icons';

import type { CounterIncidentStatus, NodeSnapshotSafetyStatus } from '@/models/status';
import './AccountingSafetyPanel.css';

type SafetyTone = 'healthy' | 'polling' | 'maintenance' | 'review' | 'unknown';

interface AccountingSafetyPanelProps {
  status?: CounterIncidentStatus;
  nodeSafety?: NodeSnapshotSafetyStatus;
  onOpenReconciliation: () => void;
}

function safetyTone(status?: CounterIncidentStatus, nodeSafety?: NodeSnapshotSafetyStatus): SafetyTone {
  if (!status?.available || status.daemonIdentityCount === undefined || !nodeSafety?.available) return 'unknown';
  // activePollCount is optional during a rolling upgrade. Missing data is
  // intentionally treated as zero, preserving the previous fail-closed UI.
  const activePollCount = status.activePollCount ?? 0;
  // The updater's dead-but-recognized hand-off remains fail-closed until the
  // next successful poll, but has no unresolved traffic evidence. Present it
  // as bounded maintenance rather than telling an operator to reconcile zero
  // incidents.
  const maintenanceRecoveryPending = status.maintenanceRecoveryPending === true;
  if (status.databaseCount > activePollCount || status.fallbackPresent || (status.pendingInProcess && !maintenanceRecoveryPending) || status.daemonIdentityCount > 0 || nodeSafety.nodeCount > 0) return 'review';
  if (maintenanceRecoveryPending) return 'maintenance';
  if (activePollCount > 0) return 'polling';
  return 'healthy';
}

/**
 * Explains the fail-closed accounting guard directly on the overview. This is
 * intentionally not a repair control: operators inspect the dedicated
 * reconciliation page before any evidence can be archived or cleared.
 */
export default function AccountingSafetyPanel({ status, nodeSafety, onOpenReconciliation }: AccountingSafetyPanelProps) {
  const { t } = useTranslation();
  const tone = safetyTone(status, nodeSafety);
  const copy = useMemo(() => {
    switch (tone) {
      case 'healthy':
        return {
          icon: <CheckCircleFilled />,
          title: t('pages.index.accountingSafetyHealthy', 'Accounting protection active'),
          description: t('pages.index.accountingSafetyHealthyDescription', 'No unresolved Xray, L2TP, database, or local accounting evidence is currently blocking protected operations.'),
        };
      case 'polling':
        return {
          icon: <SafetyCertificateOutlined />,
          title: t('pages.index.accountingSafetyPolling', 'Accounting poll in progress'),
          description: t('pages.index.accountingSafetyPollingDescription', 'A recent Xray poll is being captured and persisted. It is still protected by its durable marker and does not require reconciliation unless it remains after the collection window.'),
        };
      case 'maintenance':
        return {
          icon: <SafetyCertificateOutlined />,
          title: t('pages.index.accountingSafetyMaintenance', 'Finalizing a safe update'),
          description: t('pages.index.accountingSafetyMaintenanceDescription', 'The updater has completed its hand-off. One protected Xray poll is verifying the replacement baseline; no administrator review is needed unless new accounting evidence appears.'),
        };
      case 'review':
        return {
          icon: <ExclamationCircleFilled />,
          title: t('pages.index.accountingSafetyReview', 'Accounting review required'),
          description: t('pages.index.accountingSafetyReviewDescription', 'Traffic totals may be incomplete. Protected changes stay fail-closed until the captured evidence is reviewed and reconciled.'),
        };
      default:
        return {
          icon: <WarningFilled />,
          title: t('pages.index.accountingSafetyUnavailable', 'Accounting status unavailable'),
          description: t('pages.index.accountingSafetyUnavailableDescription', 'The panel cannot verify its accounting guards. Treat traffic-sensitive changes as blocked and inspect reconciliation status.'),
        };
    }
  }, [t, tone]);

  const databaseValue = status?.available ? String(status.databaseCount) : '—';
  // Database barriers and local journals are intentionally shown separately:
  // a retained TUIC journal can be the only fail-closed evidence after its
  // committed poll marker was already removed.
  const journalEvidence = [
    status?.xrayJournalCount ? t('pages.index.accountingSafetyXrayJournals', 'Xray journals: {count}', { count: status.xrayJournalCount }) : '',
    status?.tuicJournalCount ? t('pages.index.accountingSafetyTuicJournals', 'TUIC journals: {count}', { count: status.tuicJournalCount }) : '',
    status?.nativeJournalCount ? t('pages.index.accountingSafetyNativeJournals', 'Native journals: {count}', { count: status.nativeJournalCount }) : '',
  ].filter(Boolean).join(' · ');
  const evidenceValue = status?.available
    ? (status.fallbackPresent ? journalEvidence || t('pages.index.accountingSafetyDetected', 'Detected') : t('pages.index.accountingSafetyClear', 'Clear'))
    : '—';
  const captureValue = status?.available
    ? (status.maintenanceRecoveryPending
      ? t('pages.index.accountingSafetyMaintenance', 'Finalizing update')
      : status.pendingInProcess
        ? t('pages.index.accountingSafetyPending', 'Pending')
        : (status.activePollCount ?? 0) > 0
        ? t('pages.index.accountingSafetyPolling', 'Polling')
        : t('pages.index.accountingSafetyClear', 'Clear'))
    : '—';
  const nodeValue = nodeSafety?.available ? String(nodeSafety.nodeCount) : '—';

  return (
    <Card className={`accounting-safety-panel is-${tone}`}>
      <div className="accounting-safety-main">
        <span className="accounting-safety-icon" aria-hidden="true">{tone === 'healthy' ? <SafetyCertificateOutlined /> : copy.icon}</span>
        <div className="accounting-safety-copy">
          <span className="phoenix-eyebrow">{t('pages.index.accountingSafetyTitle', 'Accounting safety')}</span>
          <strong>{copy.title}</strong>
          <p>{copy.description}</p>
        </div>
      </div>

      <div className="accounting-safety-metrics" aria-label={t('pages.index.accountingSafetyTitle', 'Accounting safety')}>
        <div className="accounting-safety-metric">
          <span>{t('pages.index.accountingSafetyDatabase', 'Database barriers')}</span>
          <b>{databaseValue}</b>
        </div>
        <div className="accounting-safety-metric">
          <span>{t('pages.index.accountingSafetyEvidence', 'Local evidence')}</span>
          <Tag color={tone === 'unknown' ? 'default' : status?.fallbackPresent ? 'red' : 'green'}>{evidenceValue}</Tag>
        </div>
        <div className="accounting-safety-metric">
          <span>{t('pages.index.accountingSafetyCapture', 'Capture')}</span>
          <Tag color={tone === 'unknown' ? 'default' : tone === 'maintenance' || tone === 'polling' ? 'blue' : status?.pendingInProcess ? 'orange' : 'green'}>{captureValue}</Tag>
        </div>
        <div className="accounting-safety-metric">
          <span>{t('pages.index.accountingSafetyNodes', 'Remote nodes to review')}</span>
          <b>{nodeValue}</b>
        </div>
      </div>

      <Button type={tone === 'review' || tone === 'unknown' ? 'primary' : 'default'} onClick={onOpenReconciliation} className="accounting-safety-action">
        {t('pages.index.accountingSafetyOpen', 'Open reconciliation')}
      </Button>
    </Card>
  );
}
