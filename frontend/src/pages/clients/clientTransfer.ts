export interface ClientTransferTraffic {
  up: number;
  down: number;
  lastOnline?: number;
  reset?: number;
  expiryTime?: number;
  total?: number;
}

export interface ClientExportRequest {
  emails: string[];
  url: string;
}

const CLIENT_EXPORT_URL = '/panel/api/clients/export';

// Keep the request construction independent from the page so selected exports
// cannot accidentally lose their server-side filter when the toolbar changes.
// Repeated parameters preserve every valid client label, including a label
// containing a comma.
export function buildClientExportRequest(selection?: readonly string[]): ClientExportRequest {
  const emails = (selection ?? [])
    .map((email) => email.trim())
    .filter((email) => email.length > 0);
  if (emails.length === 0) return { emails, url: CLIENT_EXPORT_URL };

  const params = new URLSearchParams();
  emails.forEach((email) => params.append('email', email));
  return { emails, url: `${CLIENT_EXPORT_URL}?${params.toString()}` };
}
