import { describe, expect, it } from 'vitest';

import { buildClientExportRequest } from '@/pages/clients/clientTransfer';

describe('buildClientExportRequest', () => {
  it('serializes only the selected, normalized client accounts', () => {
    expect(buildClientExportRequest([' alice@example.test ', 'client,with-comma', '']))
      .toEqual({
        emails: ['alice@example.test', 'client,with-comma'],
        url: '/panel/api/clients/export?email=alice%40example.test&email=client%2Cwith-comma',
      });
  });

  it('keeps the existing full-export request unfiltered when nothing is selected', () => {
    expect(buildClientExportRequest()).toEqual({ emails: [], url: '/panel/api/clients/export' });
  });
});
