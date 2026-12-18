export const keys = {
  session: {
    me: () => ['session', 'me'] as const,
  },
  resellers: {
    root: () => ['resellers'] as const,
    list: () => ['resellers', 'list'] as const,
    assignments: () => ['resellers', 'assignments'] as const,
    report: (id: number) => ['resellers', 'report', id] as const,
    sales: (id: number, period: string) => ['resellers', 'sales', id, period] as const,
    selfReport: () => ['resellers', 'selfReport'] as const,
    notifications: () => ['resellers', 'notifications'] as const,
  },
  server: {
    status: () => ['server', 'status'] as const,
    optimizer: () => ['server', 'optimizer'] as const,
    panelUpdateInfo: () => ['server', 'panelUpdateInfo'] as const,
  },
  nodes: {
    root: () => ['nodes'] as const,
    list: () => ['nodes', 'list'] as const,
  },
  fleet: {
    root: () => ['fleet'] as const,
    enrollments: () => ['fleet', 'enrollments'] as const,
  },
  settings: {
    root: () => ['settings'] as const,
    all: () => ['settings', 'all'] as const,
    defaults: () => ['settings', 'defaults'] as const,
  },
  inbounds: {
    root: () => ['inbounds'] as const,
    slim: () => ['inbounds', 'slim'] as const,
    options: () => ['inbounds', 'options'] as const,
  },
  clients: {
    root: () => ['clients'] as const,
    list: (params: unknown) => ['clients', 'list', params] as const,
    all: () => ['clients', 'all'] as const,
    onlines: () => ['clients', 'onlines'] as const,
    onlinesByGuid: () => ['clients', 'onlinesByGuid'] as const,
    unattributedOnlinesByGuid: () => ['clients', 'unattributedOnlinesByGuid'] as const,
    activeInbounds: () => ['clients', 'activeInbounds'] as const,
    lastOnline: () => ['clients', 'lastOnline'] as const,
    groups: () => ['clients', 'groups'] as const,
  },
  xray: {
    root: () => ['xray'] as const,
    config: () => ['xray', 'config'] as const,
    outboundsTraffic: () => ['xray', 'outboundsTraffic'] as const,
    directAccess: () => ['xray', 'directAccess'] as const,
    edgeAccess: () => ['xray', 'edgeAccess'] as const,
    directAccessSuggestions: () => ['xray', 'directAccess', 'suggestions'] as const,
    directAccessEvents: (id: number) => ['xray', 'directAccess', 'events', id] as const,
  },
} as const;
