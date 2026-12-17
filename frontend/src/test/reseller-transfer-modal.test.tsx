import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';

import { HttpUtil } from '@/utils';
import ResellerTransferModal from '@/pages/resellers/ResellerTransferModal';

const transfer = {
  format: 'phoenix-reseller-transfer',
  version: 1,
  reseller: { username: 'portable-reseller', enable: true },
  inbounds: [],
  clients: [],
};

describe('ResellerTransferModal', () => {
  beforeEach(() => {
    vi.mocked(HttpUtil.post).mockReset();
    vi.mocked(HttpUtil.post).mockResolvedValue({
      success: true,
      msg: '',
      obj: { createdReseller: true, generatedPassword: 'temporary-password' },
    } as never);
    vi.spyOn(FileReader.prototype, 'readAsText').mockImplementation(function (this: FileReader) {
      Object.defineProperty(this, 'result', { configurable: true, value: JSON.stringify(transfer) });
      this.onload?.call(this, new ProgressEvent('load') as ProgressEvent<FileReader>);
    });
  });

  it('posts the selected reseller envelope as JSON', async () => {
    render(
      <ResellerTransferModal
        open
        onOpenChange={vi.fn()}
        onImported={vi.fn()}
      />,
    );

    const file = new File([JSON.stringify(transfer)], 'reseller.json', { type: 'application/json' });
    const input = document.querySelector('input[type="file"]');
    if (!input) throw new Error('transfer file input is missing');
    fireEvent.change(input, { target: { files: [file] } });

    await waitFor(() => expect(screen.getByText('reseller.json')).toBeTruthy());
    fireEvent.click(screen.getByRole('button', { name: /Import$/ }));

    await waitFor(() =>
      expect(HttpUtil.post).toHaveBeenCalledWith(
        '/panel/api/resellers/transfer/import',
        transfer,
        expect.objectContaining({
          headers: expect.objectContaining({ 'Content-Type': 'application/json' }),
        }),
      ),
    );
  });
});
