import { useEffect, useState } from 'react';
import { Alert, Button, Input, Modal, Space, Statistic, Upload } from 'antd';
import type { UploadFile } from 'antd';
import { InboxOutlined, UploadOutlined } from '@ant-design/icons';

import { HttpUtil } from '@/utils';

const { Dragger } = Upload;

interface ResellerTransferReport {
  resellerId?: number;
  username?: string;
  createdReseller?: boolean;
  existingReseller?: boolean;
  generatedPassword?: string;
  inboundCount?: number;
  createdInboundCount?: number;
  reusedInboundCount?: number;
  repairedInboundCount?: number;
  usageRestored?: boolean;
  usageClientCount?: number;
  usageArchiveCount?: number;
  clientReport?: {
    created?: number;
    updated?: number;
    failed?: number;
    errors?: Array<{ index?: number; email?: string; error?: string }>;
  };
}

interface ResellerTransferModalProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onImported: () => void;
}

export default function ResellerTransferModal({ open, onOpenChange, onImported }: ResellerTransferModalProps) {
  const [fileList, setFileList] = useState<UploadFile[]>([]);
  const [payload, setPayload] = useState<unknown>(null);
  const [parseError, setParseError] = useState('');
  const [report, setReport] = useState<ResellerTransferReport | null>(null);
  const [submitting, setSubmitting] = useState(false);

  useEffect(() => {
    if (!open) {
      setFileList([]);
      setPayload(null);
      setParseError('');
      setReport(null);
      setSubmitting(false);
    }
  }, [open]);

  function readFile(file: File) {
    setParseError('');
    setReport(null);
    if (file.size > 25 * 1024 * 1024) {
      setPayload(null);
      setParseError('The transfer file is larger than 25 MB.');
      return;
    }
    const reader = new FileReader();
    reader.onload = () => {
      try {
        setPayload(JSON.parse(String(reader.result || '')));
      } catch {
        setPayload(null);
        setParseError('The selected file is not valid JSON.');
      }
    };
    reader.onerror = () => {
      setPayload(null);
      setParseError('The selected file could not be read.');
    };
    reader.readAsText(file);
  }

  async function submit() {
    if (!payload) {
      setParseError('Choose a valid PHOENIX reseller transfer file first.');
      return;
    }
    setSubmitting(true);
    try {
      const msg = await HttpUtil.post<ResellerTransferReport>('/panel/api/resellers/transfer/import', payload, {
        headers: { 'Content-Type': 'application/json' },
      });
      const nextReport = (msg.obj || null) as ResellerTransferReport | null;
      setReport(nextReport);
      if (msg.success) {
        onImported();
      }
    } finally {
      setSubmitting(false);
    }
  }

  const clientReport = report?.clientReport;
  const errors = clientReport?.errors || [];
  return (
    <Modal
      open={open}
      title="Import reseller transfer"
      onCancel={() => onOpenChange(false)}
      footer={[
        <Button key="cancel" onClick={() => onOpenChange(false)}>Close</Button>,
        <Button key="import" type="primary" icon={<UploadOutlined />} loading={submitting} onClick={submit}>
          Import
        </Button>,
      ]}
      destroyOnHidden
    >
      <Space direction="vertical" size="middle" style={{ width: '100%' }}>
        <Alert
          type="info"
          showIcon
          message="Import a reseller exported from another PHOENIX server"
          description="Current PHOENIX exports create missing inbounds under the administrator importing the file, so they appear in the destination Inbounds page. V3 exports also restore the selected reseller's measured usage. Matching destination inbounds and accounting conflicts are never overwritten."
        />
        <Alert
          type="warning"
          showIcon
          message="The reseller password is not stored in the transfer file"
          description="A new reseller receives a generated password shown once after a successful import. Reset it before sharing access."
        />
        <Dragger
          accept=".json,application/json"
          maxCount={1}
          fileList={fileList}
          beforeUpload={(file) => {
            setFileList([file]);
            readFile(file);
            return false;
          }}
          onRemove={() => {
            setFileList([]);
            setPayload(null);
            setParseError('');
            setReport(null);
          }}
        >
          <p className="ant-upload-drag-icon"><InboxOutlined /></p>
          <p className="ant-upload-text">Click or drag a PHOENIX reseller JSON export here</p>
          <p className="ant-upload-hint">The export contains this reseller's account configuration, assigned inbounds, explicitly assigned clients, and—when exported by V3 or later—their exact usage history.</p>
        </Dragger>
        {parseError && <Alert type="error" showIcon message={parseError} />}
        {report && (
          <>
            <Alert
              type={report.createdReseller ? 'success' : 'info'}
              showIcon
              message={report.createdReseller
                ? `Reseller ${report.username || ''} was created.`
                : `Existing reseller ${report.username || ''} was kept unchanged.`}
            />
            {report.generatedPassword && (
              <Alert
                type="warning"
                showIcon
                message="Save this generated password now"
                description={<Input value={report.generatedPassword} readOnly aria-label="Generated reseller password" />}
              />
            )}
            {report.usageRestored && (
              <Alert
                type="success"
                showIcon
                message="Usage restored exactly"
                description={`${report.usageClientCount || 0} client counters and ${report.usageArchiveCount || 0} archived usage records were restored without overwriting destination accounting.`}
              />
            )}
            <Space wrap>
              <Statistic title="Inbounds available" value={report.inboundCount || 0} />
              <Statistic title="Inbounds created" value={report.createdInboundCount || 0} />
              <Statistic title="Inbounds reused" value={report.reusedInboundCount || 0} />
              <Statistic title="Invisible inbounds repaired" value={report.repairedInboundCount || 0} />
              <Statistic title="Clients created" value={clientReport?.created || 0} />
              <Statistic title="Clients updated" value={clientReport?.updated || 0} />
              <Statistic title="Client failures" value={clientReport?.failed || 0} />
            </Space>
            {errors.length > 0 && (
              <Alert
                type="error"
                showIcon
                message="The client import was incomplete"
                description={(
                  <div style={{ maxHeight: 180, overflow: 'auto' }}>
                    {errors.map((item, index) => (
                      <div key={`${item.index ?? index}-${item.email ?? ''}`}>
                        {item.email ? `${item.email}: ` : ''}{item.error || 'Unknown error'}
                      </div>
                    ))}
                  </div>
                )}
              />
            )}
          </>
        )}
      </Space>
    </Modal>
  );
}
