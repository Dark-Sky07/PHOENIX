import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter, useLocation } from 'react-router-dom';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';

import { ThemeProvider } from '@/hooks/useTheme';
import { Status } from '@/models/status';
import type { CounterIncidentStatus } from '@/models/status';
import { DBInbound } from '@/models/dbinbound';

const GB = 1024 ** 3;
const mockInbounds = [
  new DBInbound({ id: 1, remark: 'Reality-443', port: 443, protocol: 'vless', enable: true, up: 12 * GB, down: 80 * GB, total: 0, expiryTime: 0,
    settings: JSON.stringify({ clients: [], decryption: 'none' }), streamSettings: JSON.stringify({ network: 'tcp', security: 'reality', realitySettings: {} }), sniffing: '{}', allocate: '{}' } as never),
  new DBInbound({ id: 3, remark: 'OpenVPN-1194', port: 1194, protocol: 'openvpn', enable: true, up: 1 * GB, down: 9 * GB, total: 100 * GB, expiryTime: Date.now() + 86400000 * 20,
    settings: JSON.stringify({ clients: [] }), streamSettings: '', sniffing: '{}', allocate: '{}' } as never),
  new DBInbound({ id: 15, remark: 'L2TP', port: 1701, protocol: 'l2tp', enable: false, up: 0, down: 0, total: 0, expiryTime: 0,
    settings: JSON.stringify({ clients: [] }), streamSettings: '', sniffing: '{}', allocate: '{}' } as never),
];

vi.mock('@/pages/inbounds/useInbounds', () => ({
  useInbounds: () => ({
    fetched: true,
    fetchError: '',
    dbInbounds: mockInbounds,
    clientCount: { 1: { clients: 4, active: ['a@x', 'b@x'], deactive: ['c@x'], depleted: ['d@x'], expiring: [], online: ['a@x'] } },
    onlineClients: ['a@x'],
    lastOnlineMap: {},
    statsVersion: 0,
    totals: { up: 13 * GB, down: 89 * GB },
    expireDiff: 0,
    trafficDiff: 0,
    subSettings: { enable: true },
    remarkModel: '-ieo',
    datepicker: 'gregorian',
    tgBotEnable: false,
    ipLimitEnable: false,
    pageSize: 0,
    refresh: async () => {},
    hydrateInbound: async () => null,
    applyTrafficEvent: () => {},
    applyClientStatsEvent: () => {},
  }),
}));

vi.mock('@/hooks/useWebSocket', () => ({ useWebSocket: () => {} }));

vi.mock('@/api/queries/useAllSettings', async () => {
  const { AllSetting } = await import('@/models/setting');
  const allSetting = new AllSetting({ webPort: 2053, webBasePath: '/', subEnable: true, subJsonEnable: true });
  return {
    useAllSettings: () => ({
      allSetting,
      updateSetting: () => {},
      fetched: true,
      spinning: false,
      setSpinning: () => {},
      saveDisabled: false,
      saveAll: async () => {},
    }),
  };
});

const xrayTemplate = {
  log: { loglevel: 'warning' },
  inbounds: [],
  outbounds: [
    { tag: 'direct', protocol: 'freedom', settings: {} },
    { tag: 'blocked', protocol: 'blackhole', settings: {} },
  ],
  routing: { domainStrategy: 'AsIs', rules: [{ type: 'field', outboundTag: 'blocked', ip: ['geoip:private'] }], balancers: [] },
  dns: { servers: ['1.1.1.1'] },
};
vi.mock('@/hooks/useXraySetting', () => ({
  useXraySetting: () => ({
    fetched: true, spinning: false, saveDisabled: false, fetchError: '',
    xraySetting: JSON.stringify(xrayTemplate), setXraySetting: () => {},
    templateSettings: xrayTemplate, setTemplateSettings: () => {},
    outboundTestUrl: 'https://www.google.com/generate_204', setOutboundTestUrl: () => {},
    inboundTags: ['inbound-443'], clientReverseTags: [], subscriptionOutbounds: [], subscriptionOutboundTags: [],
    outboundsTraffic: [], outboundTestStates: {}, subscriptionTestStates: {}, testingAll: false,
    fetchAll: async () => {}, fetchOutboundsTraffic: async () => {}, resetOutboundsTraffic: async () => {},
    testOutbound: async () => null, testSubscriptionOutbound: async () => null, testAllOutbounds: async () => {},
    saveAll: async () => {}, resetToDefault: async () => {},
  }),
}));

const noop = async () => ({ success: true, msg: '', obj: null });
const mockClients = [
  { id: 1, email: 'ali@phoenix', subId: 'sub-ali', uuid: 'u1', totalGB: 50 * GB, expiryTime: Date.now() + 10 * 86400000, enable: true, inboundIds: [1, 3], group: 'vip', comment: 'tg:@ali',
    traffic: { up: 2 * GB, down: 20 * GB, total: 50 * GB, enable: true, lastOnline: Date.now() - 60000 } },
  { id: 2, email: 'sara@phoenix', subId: 'sub-sara', uuid: 'u2', totalGB: 0, expiryTime: 0, enable: true, inboundIds: [1], traffic: { up: GB, down: 3 * GB, total: 0, enable: true } },
  { id: 3, email: 'reza@phoenix', subId: 'sub-reza', uuid: 'u3', totalGB: 10 * GB, expiryTime: Date.now() - 86400000, enable: false, inboundIds: [15], traffic: { up: 5 * GB, down: 5 * GB, total: 10 * GB, enable: false } },
];
vi.mock('@/hooks/useClients', () => ({
  useClients: () => ({
    clients: mockClients, total: 3, filtered: 3,
    summary: { total: 3, active: 2, online: ['ali@phoenix'], depleted: ['reza@phoenix'], expiring: ['ali@phoenix'], deactive: ['reza@phoenix'] },
    allGroups: ['vip'],
    hydrate: async () => null,
    ownerOf: () => undefined,
    query: {}, setQuery: () => {},
    inbounds: [
      { id: 1, remark: 'Reality-443', tag: 'inbound-443', protocol: 'vless', port: 443 },
      { id: 3, remark: 'OpenVPN-1194', tag: 'inbound-1194', protocol: 'openvpn', port: 1194 },
      { id: 15, remark: 'L2TP', tag: 'inbound-1701', protocol: 'l2tp', port: 1701 },
    ],
    onlines: ['ali@phoenix'], loading: false, fetched: true, fetchError: '',
    subSettings: { enable: true }, ipLimitEnable: false, tgBotEnable: false, expireDiff: 0, trafficDiff: 0, pageSize: 0,
    refresh: async () => {}, create: noop, bulkCreate: noop, update: noop, remove: noop, bulkDelete: noop, bulkAdjust: noop,
    bulkAddToGroup: noop, bulkRemoveFromGroup: noop, attach: noop, bulkAttach: noop, detach: noop, bulkDetach: noop,
    resetTraffic: noop, resetAllTraffics: noop, delDepleted: noop, setEnable: noop,
    applyTrafficEvent: () => {}, applyClientStatsEvent: () => {},
  }),
}));
vi.mock('@/api/queries/useNodesQuery', () => ({
  useNodesQuery: () => ({
    nodes: [], totals: { total: 0, online: 0, offline: 0, avgLatency: 0 },
    loading: false, fetched: true, fetchError: '', error: null, refetch: async () => {},
  }),
}));

const statusObj = {
  counterIncidents: { available: true, databaseCount: 0, fallbackPresent: false, pendingInProcess: false, daemonIdentityCount: 0 } as CounterIncidentStatus,
  nodeSnapshotSafety: { available: true, nodeCount: 0 },
  cpu: 5.8, cpuCores: 4, logicalPro: 8, cpuSpeedMhz: 2900,
  disk: { current: 65820373811.2, total: 171798691840 },
  loads: [0.42, 0.51, 0.47],
  mem: { current: 3328599654.4, total: 8589934592 },
  netIO: { up: 2263899, down: 7579498 },
  netTraffic: { sent: 1331445393576, recv: 4224690142682 },
  publicIP: { ipv4: '185.92.14.37', ipv6: '2a02:4780:12:ab::1' },
  swap: { current: 644245094.4, total: 2147483648 },
  tcpCount: 392, udpCount: 107, uptime: 3197021, appUptime: 266400,
  appStats: { threads: 23, mem: 155189248, uptime: 266400 },
  xray: { state: 'running', errorMsg: '', version: '25.9.11', color: 'green' },
  nativeSidecar: { supported: true, state: 'running', errorMsg: '', inboundCount: 2, clientCount: 7, lastReconciledAt: 1731800000000 },
  openvpn: { state: 'running', errorMsg: '', inboundCount: 1, onlineClients: 14, manualStop: false, color: 'green' },
  l2tp: { state: 'stop', errorMsg: '', inboundCount: 1, onlineClients: 0, manualStop: true, color: 'orange' },
};

vi.mock('@/api/queries/useSession', () => ({
  useSession: () => ({
    session: { role: 'admin', username: 'admin', name: 'Admin' },
    role: 'admin', isAdmin: true, isReseller: false, loading: false, error: null,
  }),
}));

vi.mock('@/api/queries/useStatusQuery', () => ({
  useStatusQuery: () => ({
    status: new Status(statusObj as never),
    fetched: true,
    fetchError: '',
    refresh: async () => {},
  }),
}));

vi.mock('@/utils', async (importOriginal) => {
  const mod = await importOriginal<typeof import('@/utils')>();
  return {
    ...mod,
    HttpUtil: {
      ...mod.HttpUtil,
      get: vi.fn(async (url: string) => {
        if (url === '/panel/api/clients/groups') {
          return { success: true, msg: '', obj: [
            { name: 'vip', clientCount: 2, trafficUsed: 2147483648, up: 1073741824, down: 1073741824 },
            { name: 'trial', clientCount: 1, trafficUsed: 0, up: 0, down: 0 },
          ] };
        }
        return { success: true, msg: '', obj: {} };
      }),
      post: vi.fn(async () => ({ success: true, msg: '', obj: {} })),
    },
  };
});

function wrap(ui: React.ReactNode) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={queryClient}>
      <ThemeProvider>
        <MemoryRouter initialEntries={['/']}>{ui}</MemoryRouter>
      </ThemeProvider>
    </QueryClientProvider>,
  );
}

function CurrentPath() {
  return <output data-testid="current-path">{useLocation().pathname}</output>;
}

/** Ignore React act() noise, jsdom gaps and antd deprecation notices from pre-existing code. */
function isRealError(args: unknown[]): boolean {
  const text = String(args[0]);
  return !text.includes('act(') && !text.includes('ResizeObserver') && !text.includes('is deprecated');
}

describe('smoke: redesigned pages', () => {
  const errors: unknown[][] = [];
  beforeEach(() => {
    errors.length = 0;
    vi.spyOn(console, 'error').mockImplementation((...args: unknown[]) => { errors.push(args); });
  });
  afterEach(() => {
    statusObj.counterIncidents = { available: true, databaseCount: 0, fallbackPresent: false, pendingInProcess: false, daemonIdentityCount: 0 };
    statusObj.nodeSnapshotSafety = { available: true, nodeCount: 0 };
    statusObj.openvpn.errorMsg = '';
    statusObj.nativeSidecar = { supported: true, state: 'running', errorMsg: '', inboundCount: 2, clientCount: 7, lastReconciledAt: 1731800000000 };
    cleanup();
    vi.restoreAllMocks();
  });

  it('renders the dashboard without runtime errors', async () => {
    const { default: IndexPage } = await import('@/pages/index/IndexPage');
    const { container } = wrap(<IndexPage />);
    expect(container.querySelector('.dash-hero')).toBeTruthy();
    expect(container.querySelector('.accounting-safety-panel.is-healthy')).toBeTruthy();
    expect(screen.getByText('Accounting protection active')).toBeTruthy();
    // Healthy accounting is summarized by the safety card instead of an
    // unconditional page-wide warning; protocol-specific advice appears only
    // when that managed service is configured.
    expect(container.querySelector('.reseller-traffic-warning')).toBeNull();
    expect(container.querySelector('.native-protocol-panel.is-running')).toBeTruthy();
    expect(screen.getByText('Native protocols')).toBeTruthy();
    expect(screen.getByText('ShadowTLS v3')).toBeTruthy();
    expect(screen.getByText('7')).toBeTruthy();
    const openvpnWarning = container.querySelector('.openvpn-credential-warning');
    expect(openvpnWarning).toBeTruthy();
    expect(openvpnWarning?.textContent).toContain('A session ending without that evidence leaves a durable incident');
    expect(openvpnWarning?.textContent).toContain('its usage is never invented');
    expect(container.querySelectorAll('.resource-tile').length).toBe(2);
    expect(container.querySelectorAll('.service-row').length).toBeGreaterThanOrEqual(3);
    expect(screen.getAllByText('Xray').length).toBeGreaterThan(0);
    expect(screen.getAllByText('OpenVPN').length).toBeGreaterThan(0);
    expect(screen.getAllByText(/L2TP/).length).toBeGreaterThan(0);
    expect(screen.getByText('185.92.14.37')).toBeTruthy();
    const realErrors = errors.filter(isRealError);
    expect(realErrors, JSON.stringify(realErrors.map((a) => String(a[0]).slice(0, 200)))).toEqual([]);
  });

  it('keeps unavailable native-sidecar status neutral and only links to managed inbounds', async () => {
    const { default: IndexPage } = await import('@/pages/index/IndexPage');
    statusObj.nativeSidecar = undefined as never;
    const { container } = wrap(<><IndexPage /><CurrentPath /></>);

    const panel = container.querySelector('.native-protocol-panel');
    expect(panel?.classList.contains('is-unknown')).toBe(true);
    expect(screen.getByText('Status unavailable')).toBeTruthy();
    expect(within(panel as HTMLElement).queryAllByRole('button')).toHaveLength(1);
    fireEvent.click(within(panel as HTMLElement).getByRole('button', { name: /Open Inbounds/ }));
    expect(screen.getByTestId('current-path').textContent).toBe('/inbounds');
  });

  it('does not infer an empty native runtime before its first reconciliation', async () => {
    const { default: IndexPage } = await import('@/pages/index/IndexPage');
    statusObj.nativeSidecar = { supported: true, state: 'unknown', errorMsg: '', inboundCount: 0, clientCount: 0, lastReconciledAt: 0 };
    const { container } = wrap(<IndexPage />);

    expect(container.querySelector('.native-protocol-panel.is-unknown')).toBeTruthy();
    expect(screen.getByText('Awaiting verification')).toBeTruthy();
    expect(screen.getByText(/has not completed its first reconciliation/i)).toBeTruthy();
  });

  it('surfaces native reconciliation failure without presenting it as running', async () => {
    const { default: IndexPage } = await import('@/pages/index/IndexPage');
    statusObj.nativeSidecar = { supported: true, state: 'error', errorMsg: 'managed native runtime needs administrator review; inspect panel logs', inboundCount: 1, clientCount: 2, lastReconciledAt: 1731800000000 };
    const { container } = wrap(<IndexPage />);

    expect(container.querySelector('.native-protocol-panel.is-error')).toBeTruthy();
    expect(screen.getByText('Managed native runtime needs review')).toBeTruthy();
    expect(screen.getByText('managed native runtime needs administrator review; inspect panel logs')).toBeTruthy();
  });

  it('shows daemon errors even while OpenVPN is running', async () => {
    const { default: IndexPage } = await import('@/pages/index/IndexPage');
    statusObj.openvpn.errorMsg = 'OpenVPN traffic poll incomplete for 1 inbound(s); missing usage may require review';
    const { container } = wrap(<IndexPage />);
    const warning = container.querySelector('.service-row-warning');
    expect(warning?.textContent).toContain('traffic poll incomplete');
    expect(warning?.getAttribute('role')).toBe('alert');
    expect(warning?.closest('.service-row')?.classList.contains('is-running')).toBe(true);
  });

  it('warns when accounting incident status is active or unavailable', async () => {
    const { default: IndexPage } = await import('@/pages/index/IndexPage');
    const states = [
      { available: true, databaseCount: 1, fallbackPresent: false, pendingInProcess: false },
      { available: true, databaseCount: 0, fallbackPresent: true, pendingInProcess: false },
      { available: true, databaseCount: 0, fallbackPresent: false, pendingInProcess: true },
      { available: false, databaseCount: 0, fallbackPresent: false, pendingInProcess: false },
    ];
    for (const state of states) {
      statusObj.counterIncidents = state;
      const { container } = wrap(<IndexPage />);
      expect(container.querySelector('.ant-alert-error')).toBeTruthy();
      cleanup();
    }
    statusObj.counterIncidents = { available: true, databaseCount: 0, fallbackPresent: false, pendingInProcess: false, daemonIdentityCount: 0 };
    const { container } = wrap(<IndexPage />);
    expect(container.querySelector('.ant-alert-error')).toBeNull();
  });

  it('names retained TUIC journal evidence even when database barriers are zero', async () => {
    const { default: IndexPage } = await import('@/pages/index/IndexPage');
    statusObj.counterIncidents = {
      available: true,
      databaseCount: 0,
      fallbackPresent: true,
      tuicJournalCount: 1,
      pendingInProcess: false,
      daemonIdentityCount: 0,
    };
    const { container } = wrap(<IndexPage />);

    expect(container.querySelector('.accounting-safety-panel.is-review')).toBeTruthy();
    expect(screen.getByText('TUIC journals: 1')).toBeTruthy();
    expect(container.querySelector('.reseller-traffic-warning')?.textContent).toContain('Local journal evidence: TUIC journals: 1.');
  });

  it('shows a recognized stale update hand-off as bounded maintenance, not administrator review', async () => {
    const { default: IndexPage } = await import('@/pages/index/IndexPage');
    statusObj.counterIncidents = {
      available: true,
      databaseCount: 0,
      activePollCount: 0,
      fallbackPresent: false,
      maintenanceActive: true,
      maintenanceRecoveryPending: true,
      pendingInProcess: true,
      daemonIdentityCount: 0,
    };
    const { container } = wrap(<IndexPage />);

    expect(container.querySelector('.reseller-traffic-warning')).toBeNull();
    expect(container.querySelector('.accounting-safety-panel.is-maintenance')).toBeTruthy();
    expect(screen.getByText('Finalizing a safe update')).toBeTruthy();
  });

  it('distinguishes a recent in-flight poll from persistent accounting evidence', async () => {    const { default: IndexPage } = await import('@/pages/index/IndexPage');
    statusObj.counterIncidents = {
      available: true,
      databaseCount: 1,
      activePollCount: 1,
      fallbackPresent: false,
      pendingInProcess: false,
      daemonIdentityCount: 0,
    };
    const { container } = wrap(<IndexPage />);

    expect(container.querySelector('.reseller-traffic-warning')).toBeNull();
    expect(container.querySelector('.reseller-traffic-polling')).toBeTruthy();
    expect(container.querySelector('.accounting-safety-panel.is-polling')).toBeTruthy();
    expect(screen.getByText('Traffic accounting poll in progress')).toBeTruthy();
  });

  it('opens the non-destructive reconciliation review from the accounting safety card', async () => {
    const { default: IndexPage } = await import('@/pages/index/IndexPage');
    statusObj.counterIncidents = { available: true, databaseCount: 2, fallbackPresent: false, pendingInProcess: false, daemonIdentityCount: 0 };
    const { container } = wrap(<><IndexPage /><CurrentPath /></>);

    expect(container.querySelector('.accounting-safety-panel.is-review')).toBeTruthy();
    // i18next is configured for {count}, not its default {{count}} syntax.
    // The operator must see the actual evidence count in this safety alert.
    expect(container.querySelector('.reseller-traffic-warning')?.textContent).toContain('Detected 2 database incident');
    expect(container.querySelector('.reseller-traffic-warning')?.textContent).not.toContain('{{count}}');
    expect(screen.getByText('Accounting review required')).toBeTruthy();
    expect(container.querySelector('.accounting-safety-metric b')?.textContent).toBe('2');
    fireEvent.click(screen.getByRole('button', { name: 'Open reconciliation' }));
    expect(screen.getByTestId('current-path').textContent).toBe('/resellers/reconciliation');
  });

  it('warns about missing or unavailable daemon identity diagnostics', async () => {
    const { default: IndexPage } = await import('@/pages/index/IndexPage');
    for (const daemonIdentityCount of [2, undefined]) {
      statusObj.counterIncidents = { available: true, databaseCount: 0, fallbackPresent: false, pendingInProcess: false, daemonIdentityCount };
      const { container } = wrap(<IndexPage />);
      expect(container.querySelector('.daemon-identity-warning')).toBeTruthy();
      cleanup();
    }
    statusObj.counterIncidents = { available: true, databaseCount: 0, fallbackPresent: false, pendingInProcess: false, daemonIdentityCount: 0 };
    const { container } = wrap(<IndexPage />);
    expect(container.querySelector('.daemon-identity-warning')).toBeNull();
  });

  it('warns about all registered remote nodes or unavailable node safety status', async () => {
    const { default: IndexPage } = await import('@/pages/index/IndexPage');
    for (const state of [{ available: true, nodeCount: 2 }, { available: false, nodeCount: 0 }, undefined, { available: true, nodeCount: -1 }]) {
      statusObj.nodeSnapshotSafety = state as never;
      const { container } = wrap(<IndexPage />);
      expect(container.querySelector('.node-traffic-safety-warning')).toBeTruthy();
      cleanup();
    }
    statusObj.nodeSnapshotSafety = { available: true, nodeCount: 0 };
    const { container } = wrap(<IndexPage />);
    expect(container.querySelector('.node-traffic-safety-warning')).toBeNull();
  });

  it('treats absent or malformed incident data as unavailable', async () => {
    const { default: IndexPage } = await import('@/pages/index/IndexPage');
    const inputs = [undefined, null, {}, { available: true, databaseCount: -1, fallbackPresent: false, pendingInProcess: false },
      { available: 'true', databaseCount: 0, fallbackPresent: false, pendingInProcess: false }];
    for (const input of inputs) {
      statusObj.counterIncidents = input as never;
      const { container } = wrap(<IndexPage />);
      expect(container.querySelector('.ant-alert-error')).toBeTruthy();
      cleanup();
    }
  });

  it('renders the inbounds page without runtime errors', async () => {
    const { default: InboundsPage } = await import('@/pages/inbounds/InboundsPage');
    const { container } = wrap(<InboundsPage />);
    await waitFor(() => expect(container.querySelector('.inbound-list-card')).toBeTruthy());
    expect(container.querySelector('.phoenix-page-header')).toBeTruthy();
    expect(container.querySelectorAll('.phoenix-stat').length).toBe(5);
    expect(container.querySelectorAll('.ant-table-row').length).toBe(3);
    expect(container.querySelectorAll('.phoenix-chip.is-protocol').length).toBe(3);
    expect(container.querySelectorAll('.client-traffic-cell').length).toBe(3);
    expect(screen.getByText('Reality-443')).toBeTruthy();
    const realErrors = errors.filter(isRealError);
    expect(realErrors, JSON.stringify(realErrors.map((a) => String(a[0]).slice(0, 300)))).toEqual([]);
  });

  it('renders the clients page without runtime errors', async () => {
    const { default: ClientsPage } = await import('@/pages/clients/ClientsPage');
    const { container } = wrap(<ClientsPage />);
    await waitFor(() => expect(container.querySelector('.clients-card')).toBeTruthy());
    expect(container.querySelector('.phoenix-page-header')).toBeTruthy();
    expect(container.querySelectorAll('.phoenix-stat').length).toBe(6);
    expect(container.querySelectorAll('.ant-table-row').length).toBe(3);
    expect(container.querySelectorAll('.ant-table-row .phoenix-pill').length).toBe(3);
    expect(screen.getByText('ali@phoenix')).toBeTruthy();
    const realErrors = errors.filter(isRealError);
    expect(realErrors, JSON.stringify(realErrors.map((a) => String(a[0]).slice(0, 300)))).toEqual([]);
  });

  it('renders the settings page without runtime errors', async () => {
    const { default: SettingsPage } = await import('@/pages/settings/SettingsPage');
    const { container } = wrap(<SettingsPage />);
    await waitFor(() => expect(container.querySelector('.phoenix-section-card')).toBeTruthy());
    expect(container.querySelectorAll('.phoenix-subnav-item').length).toBe(8);
    expect(container.querySelector('.phoenix-subnav-item.is-active')).toBeTruthy();
    expect(container.querySelector('.phoenix-dirty')).toBeTruthy();
    expect(container.querySelectorAll('.setting-list-item').length).toBeGreaterThan(3);
    const realErrors = errors.filter(isRealError);
    expect(realErrors, JSON.stringify(realErrors.map((a) => String(a[0]).slice(0, 300)))).toEqual([]);
  });

  it('renders the xray page without runtime errors', async () => {
    const { default: XrayPage } = await import('@/pages/xray/XrayPage');
    const { container } = wrap(<XrayPage />);
    await waitFor(() => expect(container.querySelector('.xray-card')).toBeTruthy());
    expect(container.querySelectorAll('.phoenix-subnav-item').length).toBe(8);
    const realErrors = errors.filter(isRealError);
    expect(realErrors, JSON.stringify(realErrors.map((a) => String(a[0]).slice(0, 300)))).toEqual([]);
  });

  it('renders the groups page without runtime errors', async () => {
    const { default: GroupsPage } = await import('@/pages/groups/GroupsPage');
    const { container } = wrap(<GroupsPage />);
    await waitFor(() => expect(screen.getByText('vip')).toBeTruthy());
    expect(container.querySelector('.phoenix-page-header')).toBeTruthy();
    expect(container.querySelectorAll('.phoenix-stat').length).toBeGreaterThanOrEqual(2);
    expect(container.querySelector('.phoenix-table-card')).toBeTruthy();
    expect(container.querySelectorAll('.ant-table-row').length).toBe(2);
    const realErrors = errors.filter(isRealError);
    expect(realErrors, JSON.stringify(realErrors.map((a) => String(a[0]).slice(0, 300)))).toEqual([]);
  });

  it('uses compact group cards on a mobile viewport', async () => {
    const originalWidth = window.innerWidth;
    Object.defineProperty(window, 'innerWidth', { configurable: true, value: 390 });
    try {
      const { default: GroupsPage } = await import('@/pages/groups/GroupsPage');
      const { container } = wrap(<GroupsPage />);
      await waitFor(() => expect(container.querySelectorAll('.group-card')).toHaveLength(2));
      expect(container.querySelector('.ant-table-wrapper')).toBeNull();
      expect(screen.getAllByLabelText('Actions')).toHaveLength(2);
      const realErrors = errors.filter(isRealError);
      expect(realErrors, JSON.stringify(realErrors.map((a) => String(a[0]).slice(0, 300)))).toEqual([]);
    } finally {
      Object.defineProperty(window, 'innerWidth', { configurable: true, value: originalWidth });
    }
  });

  it('renders the nodes page without runtime errors', async () => {
    const { default: NodesPage } = await import('@/pages/nodes/NodesPage');
    const { container } = wrap(<NodesPage />);
    await waitFor(() => expect(container.querySelector('.node-list-card')).toBeTruthy());
    expect(container.querySelector('.phoenix-page-header')).toBeTruthy();
    expect(container.querySelectorAll('.phoenix-stat').length).toBe(4);
    const realErrors = errors.filter(isRealError);
    expect(realErrors, JSON.stringify(realErrors.map((a) => String(a[0]).slice(0, 300)))).toEqual([]);
  });

  it('renders the login stage without runtime errors', async () => {
    const { default: LoginPage } = await import('@/pages/login/LoginPage');
    const { container } = wrap(<LoginPage />);
    await waitFor(() => expect(container.querySelector('.login-stage')).toBeTruthy());
    expect(container.querySelector('.login-aside')).toBeTruthy();
    expect(container.querySelector('form')).toBeTruthy();
    const realErrors = errors.filter(isRealError);
    expect(realErrors, JSON.stringify(realErrors.map((a) => String(a[0]).slice(0, 200)))).toEqual([]);
  });
});
