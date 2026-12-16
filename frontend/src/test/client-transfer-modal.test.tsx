import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';

import { HttpUtil } from '@/utils';
import ClientTransferModal from '@/pages/clients/ClientTransferModal';

const transfer = {
  format: 'phoenix-client-transfer',
  version: 1,
  clients: [],
};

describe('ClientTransferModal', () => {
  beforeEach(() => {
    vi.mocked(HttpUtil.post).mockReset();
    vi.mocked(HttpUtil.post).mockResolvedValue({
      success: true,
      msg: '',
      obj: { failed: 0 },
    } as never);
    vi.spyOn(FileReader.prototype, 'readAsText').mockImplementation(function (this: FileReader) {
      Object.defineProperty(this, 'result', { configurable: true, value: JSON.stringify(transfer) });
      this.onload?.call(this, new ProgressEvent('load') as ProgressEvent<FileReader>);
    });
  });

  it('sends a transfer envelope as JSON instead of the panel form encoding', async () => {
    render(
      <ClientTransferModal
        open
        onOpenChange={vi.fn()}
        onImported={vi.fn()}
      />,
    );

    const file = new File([JSON.stringify(transfer)], 'clients.json', { type: 'application/json' });
    const input = document.querySelector('input[type="file"]');
    if (!input) throw new Error('transfer file input is missing');
    fireEvent.change(input, { target: { files: [file] } });

    await waitFor(() => expect(screen.getByText('clients.json')).toBeTruthy());
    fireEvent.click(screen.getByRole('button', { name: /Import$/ }));

    await waitFor(() =>
      expect(HttpUtil.post).toHaveBeenCalledWith(
        '/panel/api/clients/import',
        { ...transfer, replaceAttachments: false },
        expect.objectContaining({
          headers: expect.objectContaining({ 'Content-Type': 'application/json' }),
        }),
      ),
    );
  });
});
