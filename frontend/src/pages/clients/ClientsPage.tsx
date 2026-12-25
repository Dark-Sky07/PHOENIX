import { lazy, useCallback, useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  Alert,
  Badge,
  Button,
  Card,
  Checkbox,
  ConfigProvider,
  Dropdown,
  Input,
  Layout,
  Modal,
  Pagination,
  Popover,
  Result,
  Segmented,
  Select,
  Space,
  Spin,
  Switch,
  Table,
  Tag,
  Tooltip,
  message,
} from 'antd';
import type { ColumnsType, TableProps } from 'antd/es/table';
import {
  AppstoreOutlined,
  BarsOutlined,
  ClockCircleOutlined,
  DeleteOutlined,
  EditOutlined,
  FilterOutlined,
  InfoCircleOutlined,
  LinkOutlined,
  MoreOutlined,
  PlusOutlined,
  QrcodeOutlined,
  RestOutlined,
  RetweetOutlined,
  SearchOutlined,
  ShoppingOutlined,
  SortAscendingOutlined,
  TagsOutlined,
  TeamOutlined,
  UsergroupAddOutlined,
  UsergroupDeleteOutlined,
  DownloadOutlined,
  UploadOutlined,
} from '@ant-design/icons';

import { useTheme } from '@/hooks/useTheme';
import { formatInboundLabel } from '@/lib/inbounds/label';
import { useMediaQuery } from '@/hooks/useMediaQuery';
import { useWebSocket } from '@/hooks/useWebSocket';
import { useClients } from '@/hooks/useClients';
import { useNodesQuery } from '@/api/queries/useNodesQuery';
import { useDatepicker } from '@/hooks/useDatepicker';
import type { ClientRecord, InboundOption } from '@/hooks/useClients';
import ClientTrafficCell from '@/components/clients/ClientTrafficCell';
import AppSidebar from '@/layouts/AppSidebar';
import { useSession } from '@/api/queries/useSession';
import { ClipboardManager, FileManager, HttpUtil, IntlUtil, SizeFormatter } from '@/utils';
import { setMessageInstance } from '@/utils/messageBus';
import { LazyMount } from '@/components/utility';
import { PageHeader, StatStrip, type StatItem } from '@/components/ui';
const ClientFormModal = lazy(() => import('./ClientFormModal'));
const ClientInfoModal = lazy(() => import('./ClientInfoModal'));
const ClientQrModal = lazy(() => import('./ClientQrModal'));
const ClientBulkAddModal = lazy(() => import('./ClientBulkAddModal'));
const ClientBulkAdjustModal = lazy(() => import('./ClientBulkAdjustModal'));
const FilterDrawer = lazy(() => import('./FilterDrawer'));
const SubLinksModal = lazy(() => import('./SubLinksModal'));
const BulkAddToGroupModal = lazy(() => import('./BulkAddToGroupModal'));
const BulkAttachInboundsModal = lazy(() => import('./BulkAttachInboundsModal'));
const BulkDetachInboundsModal = lazy(() => import('./BulkDetachInboundsModal'));
const ClientTransferModal = lazy(() => import('./ClientTransferModal'));
import { emptyFilters, activeFilterCount } from './filters';
import type { ClientFilters } from './filters';
import { buildClientExportRequest } from './clientTransfer';
import './ClientsPage.css';

const FILTER_STATE_KEY = 'clientsFilterState';
const DISABLED_PAGE_SIZE = 200;
const VIEW_MODE_KEY = 'clientsViewMode';

type ClientsViewMode = 'table' | 'cards';

function readViewMode(): ClientsViewMode {
  try {
    return localStorage.getItem(VIEW_MODE_KEY) === 'cards' ? 'cards' : 'table';
  } catch {
    return 'table';
  }
}

function TrafficArc({ up, down, total }: { up?: number; down?: number; total?: number }) {
  const used = Math.max(0, (up || 0) + (down || 0));
  const limit = Math.max(0, total || 0);
  const ratio = limit > 0 ? Math.min(1, used / limit) : 0;
  const r = 46;
  const c = 2 * Math.PI * r;
  const dashOffset = c * (1 - (limit > 0 ? ratio : 0));
  const strokeColor = limit > 0 && ratio >= 0.9 ? 'var(--phoenix-error)' : limit > 0 && ratio >= 0.7 ? 'var(--phoenix-warning)' : 'var(--phoenix-primary)';
  return (
    <div className="client-arc-wrap" dir="ltr">
      <svg className="client-arc-svg" viewBox="0 0 116 116" width="116" height="116" aria-hidden="true">
        <circle className="client-arc-track" cx="58" cy="58" r={r} fill="none" strokeWidth="8.5" />
        <circle
          className="client-arc-fill"
          cx="58"
          cy="58"
          r={r}
          fill="none"
          stroke={strokeColor}
          strokeWidth="8.5"
          strokeLinecap="round"
          strokeDasharray={c}
          strokeDashoffset={dashOffset}
          transform="rotate(-90 58 58)"
        />
      </svg>
      <div className="client-arc-center">
        <span className="client-arc-used phoenix-tabular-mono">{SizeFormatter.sizeFormat(used)}</span>
        <span className="client-arc-total phoenix-tabular-mono">{limit > 0 ? SizeFormatter.sizeFormat(limit) : '∞'}</span>
      </div>
    </div>
  );
}

function UngroupIcon() {
  return (
    <span
      style={{
        position: 'relative',
        display: 'inline-flex',
        alignItems: 'center',
        justifyContent: 'center',
        width: '1em',
        height: '1em',
      }}
    >
      <TagsOutlined />
      <span
        aria-hidden="true"
        style={{
          position: 'absolute',
          inset: 0,
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'center',
          pointerEvents: 'none',
        }}
      >
        <span
          style={{
            display: 'block',
            width: '125%',
            height: '1.5px',
            background: 'currentColor',
            transform: 'rotate(-45deg)',
            borderRadius: '1px',
          }}
        />
      </span>
    </span>
  );
}

type Bucket = 'active' | 'deactive' | 'depleted' | 'expiring';

interface PersistedFilterState {
  searchKey: string;
  filters: ClientFilters;
  sort: string;
}

const INBOUND_PROTOCOL_COLORS: Record<string, string> = {
  vless: 'blue',
  vmess: 'geekblue',
  trojan: 'volcano',
  shadowsocks: 'magenta',
  hysteria: 'cyan',
  hysteria2: 'green',
  wireguard: 'gold',
  http: 'purple',
  mixed: 'lime',
  tunnel: 'orange',
  openvpn: 'red',
  tuic: 'orange',
};
const INBOUND_CHIP_LIMIT = 1;

function readFilterState(): PersistedFilterState {
  try {
    const raw = JSON.parse(localStorage.getItem(FILTER_STATE_KEY) || '{}');
    const fromRaw = (raw.filters ?? {}) as Partial<ClientFilters>;
    return {
      searchKey: typeof raw.searchKey === 'string' ? raw.searchKey : '',
      filters: {
        ...emptyFilters(),
        ...fromRaw,
        buckets: Array.isArray(fromRaw.buckets) ? fromRaw.buckets : [],
        protocols: Array.isArray(fromRaw.protocols) ? fromRaw.protocols : [],
        inboundIds: Array.isArray(fromRaw.inboundIds) ? fromRaw.inboundIds : [],
        nodeIds: Array.isArray(fromRaw.nodeIds) ? fromRaw.nodeIds : [],
        groups: Array.isArray(fromRaw.groups) ? fromRaw.groups : [],
        resellerIds: Array.isArray(fromRaw.resellerIds)
          ? fromRaw.resellerIds.filter((id): id is number => typeof id === 'number' && id > 0)
          : [],
      },
      sort: typeof raw.sort === 'string' ? raw.sort : '',
    };
  } catch {
    return { searchKey: '', filters: emptyFilters(), sort: '' };
  }
}

function gbToBytes(gb: number | undefined): number {
  if (!gb || gb <= 0) return 0;
  return Math.round(gb * 1024 * 1024 * 1024);
}

const SORT_OPTIONS: { value: string; column: string; order: 'ascend' | 'descend'; labelKey: string }[] = [
  { value: 'createdAt:ascend', column: 'createdAt', order: 'ascend', labelKey: 'pages.clients.sortOldest' },
  { value: 'createdAt:descend', column: 'createdAt', order: 'descend', labelKey: 'pages.clients.sortNewest' },
  { value: 'updatedAt:descend', column: 'updatedAt', order: 'descend', labelKey: 'pages.clients.sortRecentlyUpdated' },
  { value: 'lastOnline:descend', column: 'lastOnline', order: 'descend', labelKey: 'pages.clients.sortRecentlyOnline' },
  { value: 'email:ascend', column: 'email', order: 'ascend', labelKey: 'pages.clients.sortEmailAZ' },
  { value: 'email:descend', column: 'email', order: 'descend', labelKey: 'pages.clients.sortEmailZA' },
  { value: 'traffic:descend', column: 'traffic', order: 'descend', labelKey: 'pages.clients.sortMostTraffic' },
  { value: 'remaining:descend', column: 'remaining', order: 'descend', labelKey: 'pages.clients.sortHighestRemaining' },
  { value: 'expiryTime:ascend', column: 'expiryTime', order: 'ascend', labelKey: 'pages.clients.sortExpiringSoonest' },
];

const DEFAULT_SORT = SORT_OPTIONS[0];

function sortValueFor(column: string | null, order: 'ascend' | 'descend' | null): string {
  if (!column || !order) return DEFAULT_SORT.value;
  return `${column}:${order}`;
}

export default function ClientsPage() {
  const { t } = useTranslation();
  const { isDark, isUltra, antdThemeConfig } = useTheme();
  const { datepicker } = useDatepicker();
  const { isMobile } = useMediaQuery();
  const [viewMode, setViewMode] = useState<ClientsViewMode>(() => readViewMode());
  const onViewModeChange = useCallback((next: ClientsViewMode) => {
    setViewMode(next);
    try { localStorage.setItem(VIEW_MODE_KEY, next); } catch { /* ignore */ }
  }, []);
  const [modal, modalContextHolder] = Modal.useModal();
  const [messageApi, messageContextHolder] = message.useMessage();
  useEffect(() => { setMessageInstance(messageApi); }, [messageApi]);

  const {
    clients, total, filtered,
    summary: serverSummary,
    allGroups,
    setQuery,
    inbounds, onlines, loading, fetched, fetchError, subSettings,
    tgBotEnable, expireDiff, trafficDiff, pageSize,
    create, update, remove, bulkDelete, bulkAdjust, bulkAddToGroup, bulkRemoveFromGroup, attach, bulkAttach, detach, bulkDetach,
    resetTraffic, resetAllTraffics, delDepleted, setEnable,
    applyTrafficEvent, applyClientStatsEvent,
    refresh,
    hydrate,
    ownerOf,
    resellerOptions = [],
  } = useClients();

  useWebSocket({
    traffic: applyTrafficEvent,
    client_stats: applyClientStatsEvent,
  });

  // Node list for the Nodes filter; the section only renders when the panel
  // actually manages nodes (#4997).
  const { nodes } = useNodesQuery();
  const { isReseller } = useSession();

  const [togglingEmail, setTogglingEmail] = useState<string | null>(null);
  const [formOpen, setFormOpen] = useState(false);
  const [formMode, setFormMode] = useState<'add' | 'edit'>('add');
  const [editingClient, setEditingClient] = useState<ClientRecord | null>(null);
  const [editingAttachedIds, setEditingAttachedIds] = useState<number[]>([]);
  const [infoOpen, setInfoOpen] = useState(false);
  const [infoClient, setInfoClient] = useState<ClientRecord | null>(null);
  const [qrOpen, setQrOpen] = useState(false);
  const [qrClient, setQrClient] = useState<ClientRecord | null>(null);
  const [bulkAddOpen, setBulkAddOpen] = useState(false);
  const [bulkAdjustOpen, setBulkAdjustOpen] = useState(false);
  const [subLinksOpen, setSubLinksOpen] = useState(false);
  const [bulkGroupOpen, setBulkGroupOpen] = useState(false);
  const [bulkAttachOpen, setBulkAttachOpen] = useState(false);
  const [bulkDetachOpen, setBulkDetachOpen] = useState(false);
  const [transferOpen, setTransferOpen] = useState(false);
  const [selectedRowKeys, setSelectedRowKeys] = useState<string[]>([]);

  const initial = readFilterState();
  const [searchKey, setSearchKey] = useState(initial.searchKey);
  const [filters, setFilters] = useState<ClientFilters>(initial.filters);
  const [filterDrawerOpen, setFilterDrawerOpen] = useState(false);

  const initialSort = SORT_OPTIONS.find((o) => o.value === initial.sort) ?? DEFAULT_SORT;
  const [sortColumn, setSortColumn] = useState<string | null>(initialSort.column);
  const [sortOrder, setSortOrder] = useState<'ascend' | 'descend' | null>(initialSort.order);
  const [currentPage, setCurrentPage] = useState(1);
  const [tablePageSize, setTablePageSize] = useState(25);
  // debouncedSearch lags behind the input so we don't spam the server on every
  // keystroke; the search box still feels instant locally.
  const [debouncedSearch, setDebouncedSearch] = useState(searchKey);

  useEffect(() => {
    localStorage.setItem(FILTER_STATE_KEY, JSON.stringify({ searchKey, filters, sort: sortValueFor(sortColumn, sortOrder) }));
  }, [searchKey, filters, sortColumn, sortOrder]);

  useEffect(() => {
    const handle = window.setTimeout(() => setDebouncedSearch(searchKey), 300);
    return () => window.clearTimeout(handle);
  }, [searchKey]);

  useEffect(() => {
    // Reset to page 1 whenever a filter or sort changes — otherwise an empty
    // result set on a high page number leaves the user staring at "no clients".
    setCurrentPage(1);
  }, [debouncedSearch, filters, sortColumn, sortOrder]);

  // The node filter maps onto inbound ids client-side (#4997): the paging API
  // already accepts an inbound CSV, so nodes never have to reach the backend.
  // Sentinel 0 = "local panel" (inbounds without a nodeId).
  const effectiveInboundCsv = useMemo(() => {
    if (!filters.nodeIds.length) return filters.inboundIds.join(',');
    const nodeSet = new Set(filters.nodeIds);
    const nodeInboundIds = inbounds
      .filter((ib) => nodeSet.has(ib.nodeId ?? 0))
      .map((ib) => ib.id);
    const pool = filters.inboundIds.length
      ? nodeInboundIds.filter((id) => filters.inboundIds.includes(id))
      : nodeInboundIds;
    // Nothing matches the selected nodes: send an impossible id so the filter
    // yields an honest empty result instead of being silently ignored.
    return pool.length ? pool.join(',') : '-1';
  }, [filters.nodeIds, filters.inboundIds, inbounds]);

  useEffect(() => {
    setQuery({
      page: currentPage,
      pageSize: tablePageSize,
      search: debouncedSearch,
      filter: filters.buckets.join(','),
      protocol: filters.protocols.join(','),
      inbound: effectiveInboundCsv,
      expiryFrom: filters.expiryFrom,
      expiryTo: filters.expiryTo,
      usageFrom: gbToBytes(filters.usageFromGB),
      usageTo: gbToBytes(filters.usageToGB),
      autoRenew: filters.autoRenew || undefined,
      hasTgId: filters.hasTgId || undefined,
      hasComment: filters.hasComment || undefined,
      group: filters.groups.join(',') || undefined,
      reseller: !isReseller && filters.resellerIds.length ? filters.resellerIds.join(',') : undefined,
      sort: sortColumn || undefined,
      order: sortOrder || undefined,
    });
  }, [setQuery, currentPage, tablePageSize, debouncedSearch, filters, effectiveInboundCsv, sortColumn, sortOrder, isReseller]);

  // A stale admin-only selection may remain in shared local storage after a
  // reseller signs in. Preserve it for the next admin session, but do not show
  // a reseller filter/badge to a reseller session (the server ignores it too).
  const activeCount = activeFilterCount({
    ...filters,
    resellerIds: isReseller ? [] : filters.resellerIds,
  });

  useEffect(() => {
    setTablePageSize(pageSize > 0 ? pageSize : DISABLED_PAGE_SIZE);
  }, [pageSize]);

  const onlineSet = useMemo(() => new Set(onlines || []), [onlines]);
  const inboundsById = useMemo(() => {
    const out: Record<number, InboundOption> = {};
    for (const ib of inbounds) out[ib.id] = ib;
    return out;
  }, [inbounds]);

  const protocolOptions = useMemo(() => {
    const values = new Set<string>((inbounds || []).map((i) => i.protocol).filter((x): x is string => !!x));
    return [...values].sort();
  }, [inbounds]);

  const groupOptions = useMemo(() => {
    const values = new Set<string>(allGroups);
    for (const g of filters.groups) values.add(g);
    return [...values].sort((a, b) => a.localeCompare(b));
  }, [allGroups, filters.groups]);

  const resellerLabels = useMemo(
    () => new Map(resellerOptions.map((reseller) => [reseller.id, reseller.label])),
    [resellerOptions],
  );

  const isOnline = useCallback((email: string) => !!email && onlineSet.has(email), [onlineSet]);

  function inboundLabel(id: number) {
    const ib = inboundsById[id];
    return formatInboundLabel(ib?.tag, ib?.remark);
  }

  const clientBucket = useCallback((row: ClientRecord | null | undefined): Bucket | null => {
    if (!row) return null;
    const traffic = row.traffic || {};
    const used = (traffic.up || 0) + (traffic.down || 0);
    const total = row.totalGB || 0;
    const now = Date.now();
    const expired = (row.expiryTime ?? 0) > 0 && (row.expiryTime ?? 0) <= now;
    const exhausted = total > 0 && used >= total;
    if (expired || exhausted) return 'depleted';
    if (!row.enable) return 'deactive';
    const nearExpiry = (row.expiryTime ?? 0) > 0 && (row.expiryTime ?? 0) - now < (expireDiff || 0);
    const nearLimit = total > 0 && total - used < (trafficDiff || 0);
    if (nearExpiry || nearLimit) return 'expiring';
    return 'active';
  }, [expireDiff, trafficDiff]);

  // The list page renders rows the server already sorted, filtered, and
  // paginated. Local filtering is gone — keep the variable name so the rest
  // of the file (table dataSource, mobile cards, select-all) doesn't need
  // a rename.
  const filteredClients = clients;

  // Server-computed counts that stay stable as the user paginates/filters.
  const summary = serverSummary;

  // Sort is server-side now; the page already arrives in the requested
  // order, so we just hand it through.
  const sortedClients = filteredClients;

  function remainingLabel(row: ClientRecord) {
    const total = row.totalGB || 0;
    if (total <= 0) return '∞';
    const used = (row.traffic?.up || 0) + (row.traffic?.down || 0);
    const r = total - used;
    return r > 0 ? SizeFormatter.sizeFormat(r) : '0';
  }

  function remainingColor(row: ClientRecord): string {
    const total = row.totalGB || 0;
    if (total <= 0) return 'purple';
    const used = (row.traffic?.up || 0) + (row.traffic?.down || 0);
    const ratio = used / total;
    if (ratio >= 1) return 'red';
    if (ratio >= 0.85) return 'orange';
    return 'green';
  }

  function expiryLabel(row: ClientRecord) {
    if (!row.expiryTime) return '∞';
    if (row.expiryTime < 0) {
      const days = Math.round(row.expiryTime / -86400000);
      return `${t('pages.clients.delayedStart')}: ${days}d`;
    }
    return IntlUtil.formatDate(row.expiryTime, datepicker);
  }

  function expiryRelative(row: ClientRecord) {
    if (!row.expiryTime) return '';
    if (row.expiryTime < 0) {
      const days = Math.round(row.expiryTime / -86400000);
      return `${days}d`;
    }
    return IntlUtil.formatRelativeTime(row.expiryTime);
  }

  function expiryColor(row: ClientRecord): string {
    if (!row.expiryTime) return 'purple';
    if (row.expiryTime < 0) return 'blue';
    const now = Date.now();
    if (row.expiryTime <= now) return 'red';
    if (row.expiryTime - now < 86400 * 1000 * 3) return 'orange';
    return 'green';
  }

  async function onToggleEnable(row: ClientRecord, next: boolean) {
    setTogglingEmail(row.email);
    try {
      const msg = await setEnable(row, next);
      if (!msg?.success) {
        messageApi.error(msg?.msg || t('somethingWentWrong'));
      }
    } finally {
      setTogglingEmail(null);
    }
  }

  async function onExport(selection?: string[]) {
    const request = buildClientExportRequest(selection);
    const msg = await HttpUtil.get(request.url);
    if (!msg.success || !msg.obj) return;
    const stamp = new Date().toISOString().replace(/[:.]/g, '-');
    const name = request.emails.length > 0 ? 'phoenix-selected-clients' : 'phoenix-clients';
    FileManager.downloadTextFile(JSON.stringify(msg.obj, null, 2), `${name}-${stamp}.json`, { type: 'application/json' });
  }

  function onAdd() {
    setFormMode('add');
    setEditingClient(null);
    setEditingAttachedIds([]);
    setFormOpen(true);
  }

  async function onEdit(row: ClientRecord) {
    setFormMode('edit');
    // Paged list omits per-client secrets to keep the row payload tiny;
    // edit needs them, so fetch the full record first.
    const full = await hydrate(row.email);
    const merged: ClientRecord = full
      ? { ...row, ...full.client, allowedIPsByInbound: full.allowedIPsByInbound }
      : { ...row };
    setEditingClient(merged);
    const ids = full?.inboundIds ?? (Array.isArray(row.inboundIds) ? row.inboundIds : []);
    setEditingAttachedIds([...ids]);
    setFormOpen(true);
  }

  function onDelete(row: ClientRecord) {
    modal.confirm({
      title: t('pages.clients.deleteConfirmTitle', { email: row.email }),
      content: t('pages.clients.deleteConfirmContent'),
      okText: t('delete'),
      okType: 'danger',
      cancelText: t('cancel'),
      onOk: async () => {
        const msg = await remove(row.email);
        if (msg?.success) messageApi.success(t('pages.clients.toasts.deleted'));
      },
    });
  }

  function onResetTraffic(row: ClientRecord) {
    if (!row?.email) {
      messageApi.warning(t('pages.clients.resetNotPossible'));
      return;
    }
    modal.confirm({
      title: `${t('pages.inbounds.resetTraffic')} — ${row.email}`,
      content: t('pages.inbounds.resetTrafficContent'),
      okText: t('reset'),
      cancelText: t('cancel'),
      onOk: async () => {
        const msg = await resetTraffic(row);
        if (msg?.success) messageApi.success(t('pages.clients.toasts.trafficReset'));
      },
    });
  }

  async function onCopyCheckoutLink(row: ClientRecord) {
    const msg = await HttpUtil.get(
      `/panel/api/clients/checkout-link/${encodeURIComponent(row.email)}`,
      undefined,
      { silent: true },
    );
    if (!msg?.success || !msg.obj) {
      messageApi.error((msg?.msg as string) || t('somethingWentWrong'));
      return;
    }
    const token = String((msg.obj as { token?: string }).token || '');
    if (!token) {
      messageApi.error(t('somethingWentWrong'));
      return;
    }
    const basePath = (typeof window !== 'undefined' && window.X_UI_BASE_PATH) || '';
    const origin = typeof window !== 'undefined' ? window.location.origin : '';
    const link = `${origin}${basePath}/panel/checkout?ref=${encodeURIComponent(token)}`;
    const ok = await ClipboardManager.copyText(link);
    if (ok) messageApi.success(t('pages.clients.checkoutLinkCopied'));
  }

  async function onShowInfo(row: ClientRecord) {
    const full = await hydrate(row.email);
    setInfoClient(full
      ? {
          ...row,
          ...full.client,
          inboundIds: full.inboundIds,
          allowedIPsByInbound: full.allowedIPsByInbound,
        }
      : row);
    setInfoOpen(true);
  }

  async function onShowQr(row: ClientRecord) {
    const full = await hydrate(row.email);
    setQrClient(full
      ? {
          ...row,
          ...full.client,
          inboundIds: full.inboundIds,
          allowedIPsByInbound: full.allowedIPsByInbound,
        }
      : row);
    setQrOpen(true);
  }

  function onResetAllTraffics() {
    modal.confirm({
      title: t('pages.clients.resetAllTrafficsTitle'),
      content: t('pages.clients.resetAllTrafficsContent'),
      okText: t('reset'),
      okType: 'danger',
      cancelText: t('cancel'),
      onOk: async () => {
        const msg = await resetAllTraffics();
        if (msg?.success) messageApi.success(t('pages.clients.toasts.allTrafficsReset'));
      },
    });
  }

  function onDelDepleted() {
    modal.confirm({
      title: t('pages.clients.delDepletedConfirmTitle'),
      content: t('pages.clients.delDepletedConfirmContent'),
      okText: t('delete'),
      okType: 'danger',
      cancelText: t('cancel'),
      onOk: async () => {
        const msg = await delDepleted();
        if (msg?.success) {
          const deleted = msg.obj?.deleted ?? 0;
          messageApi.success(t('pages.clients.toasts.delDepleted', { count: deleted }));
        }
      },
    });
  }

  function onBulkUngroup() {
    const emails = [...selectedRowKeys];
    if (emails.length === 0) return;
    modal.confirm({
      title: t('pages.clients.ungroupConfirmTitle', { count: emails.length }),
      content: t('pages.clients.ungroupConfirmContent'),
      okText: t('confirm'),
      okType: 'danger',
      cancelText: t('cancel'),
      onOk: async () => {
        const msg = await bulkRemoveFromGroup(emails);
        if (msg?.success) {
          setSelectedRowKeys([]);
          const affected = (msg.obj as { affected?: number } | undefined)?.affected ?? emails.length;
          messageApi.success(t('pages.clients.ungroupSuccessToast', { count: affected }));
        }
      },
    });
  }

  function onBulkDelete() {
    const emails = [...selectedRowKeys];
    if (emails.length === 0) return;
    modal.confirm({
      title: t('pages.clients.bulkDeleteConfirmTitle', { count: emails.length }),
      content: t('pages.clients.bulkDeleteConfirmContent'),
      okText: t('delete'),
      okType: 'danger',
      cancelText: t('cancel'),
      onOk: async () => {
        const msg = await bulkDelete(emails);
        setSelectedRowKeys([]);
        const ok = msg?.obj?.deleted ?? 0;
        const skipped = msg?.obj?.skipped ?? [];
        const failed = skipped.length;
        const firstError = skipped[0]?.reason ?? msg?.msg ?? '';
        if (failed === 0 && msg?.success) {
          messageApi.success(t('pages.clients.toasts.bulkDeleted', { count: ok }));
        } else {
          messageApi.warning(firstError
            ? `${t('pages.clients.toasts.bulkDeletedMixed', { ok, failed })} — ${firstError}`
            : t('pages.clients.toasts.bulkDeletedMixed', { ok, failed }));
        }
      },
    });
  }

  const onSave = useCallback(async (
    payload: Record<string, unknown> | { client: Record<string, unknown>; inboundIds: number[] },
    meta: { isEdit: false } | { isEdit: true; email: string; attach: number[]; detach: number[] },
  ) => {
    if (!meta.isEdit) {
      return create(payload);
    }
    if (isReseller && meta.detach.length > 0) {
      messageApi.warning(t('resellers.removalTemporarilyUnavailable'));
      return null;
    }
    const updateMsg = await update(meta.email, payload);
    if (!updateMsg?.success) return updateMsg;
    if (Array.isArray(meta.attach) && meta.attach.length > 0) {
      const r = await attach(meta.email, meta.attach);
      if (!r?.success) return r;
    }
    if (Array.isArray(meta.detach) && meta.detach.length > 0) {
      const r = await detach(meta.email, meta.detach);
      if (!r?.success) return r;
    }
    return updateMsg;
  }, [create, update, attach, detach, isReseller, messageApi, t]);

  const pageClass = useMemo(() => {
    const classes = ['clients-page'];
    if (isDark) classes.push('is-dark');
    if (isUltra) classes.push('is-ultra');
    return classes.join(' ');
  }, [isDark, isUltra]);

  const emailList = (list: string[]) => (
    <div className="client-email-list">{list.map((e) => <div key={e}>{e}</div>)}</div>
  );

  const statItems = useMemo<StatItem[]>(() => [
    { key: 'total', icon: <TeamOutlined />, tone: 'primary', label: t('clients'), value: String(summary.total) },
    {
      key: 'online', tone: 'accent', icon: <span className="phoenix-dot-icon is-online" />, label: t('online'), value: String(summary.online.length),
      popover: summary.online.length ? { title: t('online'), content: emailList(summary.online) } : undefined,
    },
    { key: 'active', tone: 'success', icon: <span className="phoenix-dot-icon is-active" />, label: t('subscription.active'), value: String(summary.active) },
    {
      key: 'expiring', tone: 'warning', icon: <span className="phoenix-dot-icon is-expiring" />, label: t('depletingSoon'), value: String(summary.expiring.length),
      popover: summary.expiring.length ? { title: t('depletingSoon'), content: emailList(summary.expiring) } : undefined,
    },
    {
      key: 'depleted', tone: 'danger', icon: <span className="phoenix-dot-icon is-depleted" />, label: t('depleted'), value: String(summary.depleted.length),
      popover: summary.depleted.length ? { title: t('depleted'), content: emailList(summary.depleted) } : undefined,
    },
    {
      key: 'disabled', tone: 'muted', icon: <span className="phoenix-dot-icon is-disabled" />, label: t('disabled'), value: String(summary.deactive.length),
      popover: summary.deactive.length ? { title: t('disabled'), content: emailList(summary.deactive) } : undefined,
    },
  ], [t, summary]);

  const onTableChange: NonNullable<TableProps<ClientRecord>['onChange']> = (pag) => {
    if (pag?.current) setCurrentPage(pag.current);
    if (pag?.pageSize) setTablePageSize(pag.pageSize);
  };

  const columns = useMemo<ColumnsType<ClientRecord>>(() => [
    {
      title: t('pages.clients.actions'),
      key: 'actions',
      width: 196,
      render: (_v, record) => (
        <Space size={4}>
          <Tooltip title={t('pages.clients.qrCode')}>
            <Button size="small" type="text" style={{ fontSize: 18 }} icon={<QrcodeOutlined />} onClick={() => onShowQr(record)} />
          </Tooltip>
          <Tooltip title={t('pages.clients.clientInfo')}>
            <Button size="small" type="text" style={{ fontSize: 18 }} icon={<InfoCircleOutlined />} onClick={() => onShowInfo(record)} />
          </Tooltip>
          <Tooltip title={isReseller ? t('resellers.resetTemporarilyUnavailable', 'Traffic reset is temporarily unavailable; contact the administrator.') : t('pages.inbounds.resetTraffic')}>
            <Button disabled={isReseller} size="small" type="text" style={{ fontSize: 18 }} icon={<RetweetOutlined />} onClick={() => onResetTraffic(record)} />
          </Tooltip>
          <Tooltip title={t('pages.clients.checkoutLink')}>
            <Button size="small" type="text" style={{ fontSize: 18 }} icon={<ShoppingOutlined />} onClick={() => onCopyCheckoutLink(record)} />
          </Tooltip>
          <Tooltip title={t('edit')}>
            <Button size="small" type="text" style={{ fontSize: 18 }} icon={<EditOutlined />} onClick={() => onEdit(record)} />
          </Tooltip>
          <Tooltip title={isReseller ? t('resellers.removalTemporarilyUnavailable') : t('delete')}>
            <Button disabled={isReseller} size="small" type="text" danger style={{ fontSize: 18 }} icon={<DeleteOutlined />} onClick={() => onDelete(record)} />
          </Tooltip>
        </Space>
      ),
    },
    {
      title: t('pages.clients.enabled'),
      key: 'enable',
      width: 64,
      render: (_v, record) => (
        <Switch
          checked={!!record.enable}
          size="small"
          loading={togglingEmail === record.email}
          onChange={(next) => onToggleEnable(record, next)}
        />
      ),
    },
    {
      title: t('pages.clients.online'),
      key: 'online',
      width: 88,
      render: (_v, record) => {
        const bucket = clientBucket(record);
        const lastOnline = record.traffic?.lastOnline ?? 0;
        const lastOnlineTitle = `${t('lastOnline')}: ${lastOnline > 0 ? IntlUtil.formatDate(lastOnline, datepicker) : '-'}`;
        if (bucket === 'depleted') return (
          <Tooltip title={lastOnlineTitle}>
            <span className="phoenix-pill is-error"><span className="phoenix-dot" />{t('depleted')}</span>
          </Tooltip>
        );
        if (record.enable && isOnline(record.email)) return (
          <span className="phoenix-pill is-running"><span className="phoenix-dot" />{t('pages.clients.online')}</span>
        );
        if (!record.enable) return <span className="phoenix-pill is-muted"><span className="phoenix-dot" />{t('disabled')}</span>;
        if (bucket === 'expiring') return <span className="phoenix-pill is-stop"><span className="phoenix-dot" />{t('depletingSoon')}</span>;
        return (
          <Tooltip title={lastOnlineTitle}>
            <span className="phoenix-pill is-muted"><span className="phoenix-dot" />{t('pages.clients.offline')}</span>
          </Tooltip>
        );
      },
    },
    {
      title: t('pages.clients.client'),
      key: 'email',
      width: 175,
      render: (_v, record) => {
        const owner = ownerOf(record.email, record.inboundIds);
        return (
          <div className="email-cell">
            <span className="email">{record.email}</span>
            {record.subId && <span className="sub" title={record.subId}>{record.subId}</span>}
            {record.comment && <span className="sub" title={record.comment}>{record.comment}</span>}
            {owner !== undefined &&
              (owner ? (
                <Tooltip title={`${t('resellers.createdBy')}: ${owner}`}>
                  <Tag color="blue" style={{ marginTop: 2 }}>
                    {owner}
                  </Tag>
                </Tooltip>
              ) : (
                <Tag style={{ marginTop: 2 }}>{t('resellers.noOwner')}</Tag>
              ))}
          </div>
        );
      },
    },
    {
      title: t('pages.clients.group'),
      key: 'group',
      width: 104,
      hidden: allGroups.length === 0,
      render: (_v, record) => {
        if (!record.group) return <span className="phoenix-muted">—</span>;
        const isActive = filters.groups.includes(record.group);
        return (
          <Tag
            color="geekblue"
            className="client-group-tag"
            style={{ margin: 0, cursor: 'pointer', opacity: isActive ? 0.6 : 1 }}
            onClick={(e) => {
              e.stopPropagation();
              if (!isActive) {
                setFilters({ ...filters, groups: [...filters.groups, record.group!] });
              }
            }}
          >
            {record.group}
          </Tag>
        );
      },
    },
    {
      title: t('pages.clients.attachedInbounds'),
      key: 'inboundIds',
      width: 130,
      render: (_v, record) => {
        const ids = record.inboundIds || [];
        if (ids.length === 0) return <span className="phoenix-muted">—</span>;
        const visible = ids.slice(0, INBOUND_CHIP_LIMIT);
        const overflow = ids.slice(INBOUND_CHIP_LIMIT);
        const chip = (id: number, compact: boolean) => {
          const ib = inboundsById[id];
          const proto = (ib?.protocol || '').toLowerCase();
          const color = INBOUND_PROTOCOL_COLORS[proto] ?? 'default';
          const compactLabel = formatInboundLabel(ib?.tag, ib?.remark);
          return (
            <Tooltip key={id} title={inboundLabel(id)}>
              <Tag color={color} style={{ margin: 2 }}>
                {compact ? compactLabel : inboundLabel(id)}
              </Tag>
            </Tooltip>
          );
        };
        return (
          <>
            {visible.map((id) => chip(id, true))}
            {overflow.length > 0 && (
              <Popover
                trigger="click"
                placement="bottomRight"
                content={
                  <div style={{ display: 'flex', flexDirection: 'column', gap: 4, maxWidth: 280, maxHeight: 280, overflowY: 'auto' }}>
                    {overflow.map((id) => chip(id, false))}
                  </div>
                }
              >
                <Tag color="default" style={{ margin: 2, cursor: 'pointer' }}>
                  +{overflow.length}
                </Tag>
              </Popover>
            )}
          </>
        );
      },
    },
    {
      title: t('pages.clients.traffic'),
      key: 'traffic',
      width: 225,
      render: (_v, record) => (
        <ClientTrafficCell
          up={record.traffic?.up}
          down={record.traffic?.down}
          total={record.totalGB}
          enabled={record.enable}
          trafficDiff={trafficDiff}
        />
      ),
    },
    {
      title: t('pages.clients.remaining'),
      key: 'remaining',
      width: 92,
      render: (_v, record) => <Tag color={remainingColor(record)} className="phoenix-ltr" dir="ltr" style={{ whiteSpace: 'nowrap' }}>{remainingLabel(record)}</Tag>,
    },
    {
      title: t('pages.clients.duration'),
      key: 'expiryTime',
      width: 92,
      render: (_v, record) => (
        <Tooltip title={expiryLabel(record)}>
          <Tag color={expiryColor(record)} className="phoenix-ltr" dir="ltr" style={{ whiteSpace: 'nowrap' }}>{record.expiryTime ? expiryRelative(record) : '∞'}</Tag>
        </Tooltip>
      ),
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps
  ], [t, togglingEmail, clientBucket, isOnline, inboundsById, filters, allGroups, datepicker, trafficDiff, isReseller]);

  const tablePagination = {
    current: currentPage,
    pageSize: tablePageSize,
    total: filtered,
    showSizeChanger: filtered > 10,
    pageSizeOptions: ['10', '25', '50', '100', '200'],
    hideOnSinglePage: filtered <= tablePageSize,
    showTotal: (n: number) => `${n}`,
  };

  const rowSelection = {
    selectedRowKeys,
    onChange: (keys: React.Key[]) => setSelectedRowKeys(keys as string[]),
  };

  function toggleSelect(email: string, checked: boolean) {
    setSelectedRowKeys((prev) => {
      const next = new Set(prev);
      if (checked) next.add(email); else next.delete(email);
      return Array.from(next);
    });
  }

  function selectAll(checked: boolean) {
    setSelectedRowKeys(checked ? filteredClients.map((c) => c.email) : []);
  }

  const allSelected = filteredClients.length > 0 && selectedRowKeys.length === filteredClients.length;
  const someSelected = selectedRowKeys.length > 0 && selectedRowKeys.length < filteredClients.length;

  function clearOneFilter<K extends keyof ClientFilters>(key: K) {
    if (key === 'expiryFrom' || key === 'expiryTo') {
      setFilters({ ...filters, expiryFrom: undefined, expiryTo: undefined });
      return;
    }
    if (key === 'usageFromGB' || key === 'usageToGB') {
      setFilters({ ...filters, usageFromGB: undefined, usageToGB: undefined });
      return;
    }
    setFilters({ ...filters, [key]: emptyFilters()[key] });
  }

  return (
    <ConfigProvider theme={antdThemeConfig}>
      {messageContextHolder}
      {modalContextHolder}
      <Layout className={pageClass}>
        <AppSidebar />

        <Layout className="content-shell">
          <Layout.Content id="content-layout" className="content-area">
            <Spin spinning={!fetched} delay={200} description={t('loading')} size="large">
              {!fetched ? (
                <div className="loading-spacer" />
              ) : fetchError ? (
                <Result
                  status="error"
                  title={t('somethingWentWrong')}
                  subTitle={fetchError}
                  extra={<Button type="primary" loading={loading} onClick={refresh}>{t('refresh')}</Button>}
                />
              ) : (
                <>
                  <PageHeader
                    eyebrow={t('menu.groupManage', 'Manage')}
                    title={t('menu.clients')}
                    subtitle={(
                      <>
                        <span><strong>{summary.total}</strong> {t('clients')}</span>
                        <span className="phoenix-sep">·</span>
                        <span><strong>{summary.online.length}</strong> {t('online')}</span>
                        <span className="phoenix-sep">·</span>
                        <span><strong>{summary.active}</strong> {t('subscription.active')}</span>
                      </>
                    )}
                  />

                  {isReseller && <Alert type="warning" showIcon title={t('resellers.removalTemporarilyUnavailable')} style={{ marginBottom: 16 }} />}
                  <StatStrip items={statItems} size={isMobile ? 'compact' : 'default'} className="clients-stats" />

                  <div className="phoenix-rise phoenix-rise-3">
                    <Card className="phoenix-table-card clients-card">
                        <div className="phoenix-toolbar card-toolbar">
                          {selectedRowKeys.length === 0 ? (
                            <Button type="primary" icon={<PlusOutlined />} onClick={onAdd}>
                              {!isMobile && t('pages.clients.addClients')}
                            </Button>
                          ) : (
                            <>
                              <Tag
                                color="blue"
                                closable
                                onClose={() => setSelectedRowKeys([])}
                                style={{ marginInlineEnd: 0, padding: '4px 8px', fontSize: 13 }}
                              >
                                {t('pages.clients.selectedCount', { count: selectedRowKeys.length })}
                              </Tag>
                              <Button
                                aria-label={t('pages.clients.exportSelected', 'Export selected')}
                                icon={<DownloadOutlined />}
                                onClick={() => onExport([...selectedRowKeys])}
                              >
                                {!isMobile && t('pages.clients.exportSelected', 'Export selected')}
                              </Button>
                              <Button icon={<UsergroupAddOutlined />} onClick={() => setBulkAttachOpen(true)}>
                                {!isMobile && t('pages.clients.attach')}
                              </Button>
                              <Button disabled={isReseller} danger icon={<UsergroupDeleteOutlined />} onClick={() => setBulkDetachOpen(true)}>
                                {!isMobile && t('pages.clients.detach')}
                              </Button>
                              {!isReseller && (
                                <Button icon={<TagsOutlined />} onClick={() => setBulkGroupOpen(true)}>
                                  {!isMobile && t('pages.clients.addToGroup')}
                                </Button>
                              )}
                              {!isReseller && (
                                <Button danger icon={<UngroupIcon />} onClick={onBulkUngroup}>
                                  {!isMobile && t('pages.clients.ungroup')}
                                </Button>
                              )}
                            </>
                          )}
                          <Button icon={<UploadOutlined />} onClick={() => setTransferOpen(true)}>
                            {!isMobile && t('pages.clients.import', 'Import')}
                          </Button>
                          <Button icon={<DownloadOutlined />} onClick={() => onExport()}>
                            {!isMobile && t('pages.clients.export', 'Export')}
                          </Button>
                          <Dropdown
                            trigger={['click']}
                            placement="bottomRight"
                            menu={{
                              items: selectedRowKeys.length > 0
                                ? [
                                  {
                                    key: 'adjust',
                                    icon: <ClockCircleOutlined />,
                                    label: t('pages.clients.adjust'),
                                    onClick: () => setBulkAdjustOpen(true),
                                  },
                                  {
                                    key: 'subLinks',
                                    icon: <LinkOutlined />,
                                    label: t('pages.clients.subLinks'),
                                    onClick: () => setSubLinksOpen(true),
                                  },
                                ]
                                : [
                                  {
                                    key: 'bulk',
                                    icon: <UsergroupAddOutlined />,
                                    label: t('pages.clients.bulk'),
                                    onClick: () => setBulkAddOpen(true),
                                  },
                                  {
                                    key: 'resetAll',
                                    icon: <RetweetOutlined />,
                                    disabled: isReseller,
                                    label: isReseller ? t('resellers.resetTemporarilyUnavailable', 'Traffic reset is temporarily unavailable; contact the administrator.') : t('pages.clients.resetAllTraffics'),
                                    onClick: onResetAllTraffics,
                                  },
                                  {
                                    key: 'delDepleted',
                                    icon: <RestOutlined />,
                                    disabled: isReseller,
                                    label: t('pages.clients.delDepleted'),
                                    danger: true,
                                    onClick: onDelDepleted,
                                  },
                                ],
                            }}
                          >
                            <Button icon={<MoreOutlined />}>
                              {!isMobile && t('more')}
                            </Button>
                          </Dropdown>
                          {selectedRowKeys.length > 0 && (
                            <Button
                              danger
                              icon={<DeleteOutlined />}
                              disabled={isReseller}
                              onClick={onBulkDelete}
                              style={{ marginInlineStart: 'auto' }}
                            >
                              {!isMobile && t('delete')}
                            </Button>
                          )}
                        </div>
                      <div className="phoenix-table-body clients-filters">
                      <div className="clients-quick-pills" role="group" aria-label={t('filter')}>
                        {[
                          { key: 'all', dot: 'dot-orange', label: t('all', 'All') },
                          { key: 'active', dot: 'dot-green', label: t('active', 'Active') },
                          { key: 'expiring', dot: 'dot-orange', label: t('depletingSoon', 'Expiring') },
                          { key: 'depleted', dot: 'dot-red', label: t('depleted', 'Depleted') },
                          { key: 'disabled', dot: 'dot-gray', label: t('disabled', 'Disabled') },
                        ].map((pill) => {
                          const isAll = pill.key === 'all';
                          const selected = isAll ? filters.buckets.length === 0 : filters.buckets.includes(pill.key);
                          return (
                            <button
                              key={pill.key}
                              type="button"
                              className={`clients-pill${selected ? ' is-active' : ''}`}
                              onClick={() => setFilters({
                                ...filters,
                                buckets: isAll ? [] : selected ? filters.buckets.filter((b) => b !== pill.key) : [pill.key],
                              })}
                            >
                              <span className={`dot ${pill.dot}`} />
                              <span>{pill.label}</span>
                            </button>
                          );
                        })}
                      </div>
                      <div className={isMobile ? 'filter-bar mobile' : 'filter-bar'}>
                        <Input
                          value={searchKey}
                          onChange={(e) => setSearchKey(e.target.value)}
                          placeholder={t('pages.clients.searchPlaceholder')}
                          allowClear
                          prefix={<SearchOutlined />}
                          size={isMobile ? 'small' : 'middle'}
                          style={{ maxWidth: 320 }}
                        />
                        <Badge count={activeCount} size="small" offset={[-4, 4]}>
                          <Button
                            icon={<FilterOutlined />}
                            size={isMobile ? 'small' : 'middle'}
                            onClick={() => setFilterDrawerOpen(true)}
                            type={activeCount > 0 ? 'primary' : 'default'}
                          >
                            {!isMobile && t('filter')}
                          </Button>
                        </Badge>
                        <Select
                          value={sortValueFor(sortColumn, sortOrder)}
                          size={isMobile ? 'small' : 'middle'}
                          suffixIcon={<SortAscendingOutlined />}
                          style={{ minWidth: isMobile ? 130 : 200 }}
                          onChange={(value) => {
                            const opt = SORT_OPTIONS.find((o) => o.value === value);
                            setSortColumn(opt?.column ?? null);
                            setSortOrder(opt?.order ?? null);
                          }}
                          options={SORT_OPTIONS.map((o) => ({ value: o.value, label: t(o.labelKey) }))}
                        />
                        {activeCount > 0 && (
                          <Button
                            size={isMobile ? 'small' : 'middle'}
                            onClick={() => setFilters(emptyFilters())}
                          >
                            {t('pages.clients.clearAllFilters')}
                          </Button>
                        )}
                        {(activeCount > 0 || debouncedSearch.trim().length > 0) && (
                          <span className="filter-count">
                            {t('pages.clients.showingCount', { shown: filtered, total })}
                          </span>
                        )}
                        {!isMobile && (
                          <Segmented<ClientsViewMode>
                            className="clients-view-toggle"
                            value={viewMode}
                            onChange={onViewModeChange}
                            options={[
                              { value: 'cards', icon: <AppstoreOutlined />, label: t('pages.clients.viewCards', 'Cards') },
                              { value: 'table', icon: <BarsOutlined />, label: t('pages.clients.viewTable', 'Table') },
                            ]}
                          />
                        )}
                      </div>

                      {activeCount > 0 && (
                        <div className="filter-chips">
                          {filters.buckets.map((b) => (
                            <Tag
                              key={`b-${b}`}
                              closable
                              onClose={() => setFilters({ ...filters, buckets: filters.buckets.filter((x) => x !== b) })}
                            >
                              {bucketChipLabel(b, t)}
                            </Tag>
                          ))}
                          {filters.protocols.map((p) => (
                            <Tag
                              key={`p-${p}`}
                              closable
                              color="blue"
                              onClose={() => setFilters({ ...filters, protocols: filters.protocols.filter((x) => x !== p) })}
                            >
                              {p}
                            </Tag>
                          ))}
                          {filters.inboundIds.map((id) => (
                            <Tag
                              key={`i-${id}`}
                              closable
                              color="cyan"
                              onClose={() => setFilters({ ...filters, inboundIds: filters.inboundIds.filter((x) => x !== id) })}
                            >
                              {inboundLabel(id)}
                            </Tag>
                          ))}
                          {filters.groups.map((g) => (
                            <Tag
                              key={`g-${g}`}
                              closable
                              color="geekblue"
                              onClose={() => setFilters({ ...filters, groups: filters.groups.filter((x) => x !== g) })}
                            >
                              {t('pages.clients.group')}: {g}
                            </Tag>
                          ))}
                          {!isReseller && filters.resellerIds.map((id) => (
                            <Tag
                              key={`r-${id}`}
                              closable
                              color="blue"
                              onClose={() => setFilters({ ...filters, resellerIds: filters.resellerIds.filter((x) => x !== id) })}
                            >
                              {t('resellers.reseller')}: {resellerLabels.get(id) ?? `#${id}`}
                            </Tag>
                          ))}
                          {(filters.expiryFrom || filters.expiryTo) && (
                            <Tag closable color="purple" onClose={() => clearOneFilter('expiryFrom')}>
                              {t('pages.clients.expiryTime')}: {filters.expiryFrom ? IntlUtil.formatDate(filters.expiryFrom, datepicker) : '…'}
                              {' → '}
                              {filters.expiryTo ? IntlUtil.formatDate(filters.expiryTo, datepicker) : '…'}
                            </Tag>
                          )}
                          {(filters.usageFromGB || filters.usageToGB) && (
                            <Tag closable color="orange" onClose={() => clearOneFilter('usageFromGB')}>
                              {t('pages.clients.traffic')}: {filters.usageFromGB ?? 0}{filters.usageToGB ? `–${filters.usageToGB}` : '+'} GB
                            </Tag>
                          )}
                          {filters.autoRenew && (
                            <Tag closable color="gold" onClose={() => clearOneFilter('autoRenew')}>
                              {t('pages.clients.renew')}: {filters.autoRenew === 'on' ? t('enabled') : t('disabled')}
                            </Tag>
                          )}
                          {filters.hasTgId && (
                            <Tag closable onClose={() => clearOneFilter('hasTgId')}>
                              {t('pages.clients.telegramId')}: {filters.hasTgId === 'yes' ? t('pages.clients.has') : t('pages.clients.hasNot')}
                            </Tag>
                          )}
                          {filters.hasComment && (
                            <Tag closable onClose={() => clearOneFilter('hasComment')}>
                              {t('pages.clients.comment')}: {filters.hasComment === 'yes' ? t('pages.clients.has') : t('pages.clients.hasNot')}
                            </Tag>
                          )}
                        </div>
                      )}

                      </div>

                      {!isMobile && viewMode === 'table' ? (
                        <Table<ClientRecord>
                          columns={columns}
                          dataSource={sortedClients}
                          loading={loading}
                          rowKey="email"
                          rowSelection={rowSelection}
                          pagination={tablePagination}
                          rowClassName={(r) => (r.enable ? '' : 'client-row-disabled')}
                          size="middle"
                          scroll={{ x: 'max-content' }}
                          onChange={onTableChange}
                          locale={{
                            emptyText: (
                              <div className="phoenix-empty">
                                <TeamOutlined />
                                <div>{t('noData')}</div>
                              </div>
                            ),
                          }}
                        />
                      ) : (
                        <Spin spinning={loading}>
                          <div className="client-cards phoenix-table-body">
                            {filteredClients.length > 0 && (
                              <div className="card-bulk-bar">
                                <Checkbox
                                  checked={allSelected}
                                  indeterminate={someSelected}
                                  onChange={(e) => selectAll(e.target.checked)}
                                >
                                  {t('pages.clients.selectAll')}
                                </Checkbox>
                                {selectedRowKeys.length > 0 && (
                                  <span className="bulk-count">{selectedRowKeys.length}</span>
                                )}
                              </div>
                            )}
                            {filteredClients.length === 0 && (
                              <div className="card-empty">
                                <TeamOutlined style={{ fontSize: 28, opacity: 0.5 }} />
                                <div>{t('noData')}</div>
                              </div>
                            )}
                            {filteredClients.length > 0 && (
                              <div className="card-pagination">
                                <Pagination
                                  current={currentPage}
                                  pageSize={tablePageSize}
                                  total={filtered}
                                  showSizeChanger={filtered > 10}
                                  pageSizeOptions={['10', '25', '50', '100', '200']}
                                  hideOnSinglePage={filtered <= tablePageSize}
                                  size="small"
                                  showTotal={(n) => `${n}`}
                                  onChange={(p, s) => {
                                    setCurrentPage(p);
                                    if (s && s !== tablePageSize) setTablePageSize(s);
                                  }}
                                />
                              </div>
                            )}
                            <div className="client-cards-grid">
                            {filteredClients.map((row) => {
                              const bucket = clientBucket(row);
                              const firstInboundId = row.inboundIds?.[0];
                              const firstProtocol = firstInboundId !== undefined ? inboundsById[firstInboundId]?.protocol : undefined;
                              const protocolKey = firstProtocol ? String(firstProtocol).toLowerCase() : '';
                              const initial = (row.email || '?').trim().slice(0, 1).toUpperCase();
                              return (
                                <div key={row.email} className={`client-card${selectedRowKeys.includes(row.email) ? ' is-selected' : ''}${row.enable ? '' : ' is-disabled'}`}>
                                  <div className="card-head">
                                    <Checkbox
                                      checked={selectedRowKeys.includes(row.email)}
                                      onChange={(e) => toggleSelect(row.email, e.target.checked)}
                                    />
                                    <span className="client-avatar" aria-hidden="true">
                                      {initial}
                                      {row.enable && bucket !== 'depleted' && isOnline(row.email)
                                        ? <span className="client-avatar-dot is-online" />
                                        : <span className={`client-avatar-dot is-${bucket || 'muted'}`} />}
                                    </span>
                                    <div className="client-card-identity">
                                      <span className="tag-name">{row.email}</span>
                                      <div className="client-card-badges">
                                        {firstProtocol && (
                                          <Tag color={INBOUND_PROTOCOL_COLORS[protocolKey] || 'default'} className="status-tag client-protocol-pill">
                                            {String(firstProtocol).toUpperCase()}
                                          </Tag>
                                        )}
                                        {bucket === 'depleted' && <Tag color="red" className="status-tag">{t('depleted')}</Tag>}
                                        {bucket === 'expiring' && <Tag color="orange" className="status-tag">{t('depletingSoon')}</Tag>}
                                      </div>
                                    </div>
                                    <Switch
                                      checked={!!row.enable}
                                      size="small"
                                      loading={togglingEmail === row.email}
                                      onChange={(next) => onToggleEnable(row, next)}
                                    />
                                  </div>

                                  <div className="client-card-metrics">
                                    <TrafficArc up={row.traffic?.up} down={row.traffic?.down} total={row.totalGB} />
                                  </div>

                                  <div className="client-card-footer" onClick={(e) => e.stopPropagation()}>
                                    <div className="client-card-expiry">
                                      <Tag color={expiryColor(row)} className="status-tag">
                                        <ClockCircleOutlined /> {expiryLabel(row)}{expiryRelative(row) ? ` · ${expiryRelative(row)}` : ''}
                                      </Tag>
                                    </div>
                                    <div className="client-card-footer-spacer" />
                                    <Tooltip title={t('pages.clients.qrCode')}>
                                      <Button size="small" type="text" icon={<QrcodeOutlined />} onClick={() => onShowQr(row)} />
                                    </Tooltip>
                                    <Tooltip title={t('pages.clients.checkoutLink')}>
                                      <Button size="small" type="text" icon={<LinkOutlined />} onClick={() => onCopyCheckoutLink(row)} />
                                    </Tooltip>
                                    <Tooltip title={t('pages.clients.clientInfo')}>
                                      <Button size="small" type="text" icon={<InfoCircleOutlined />} onClick={() => onShowInfo(row)} />
                                    </Tooltip>
                                    <Dropdown
                                        trigger={['click']}
                                        placement="bottomRight"
                                        menu={{
                                          items: [
                                            {
                                              key: 'qr',
                                              label: <><QrcodeOutlined /> {t('pages.clients.qrCode')}</>,
                                              onClick: () => onShowQr(row),
                                            },
                                            {
                                              key: 'reset',
                                              disabled: isReseller,
                                              label: <><RetweetOutlined /> {isReseller ? t('resellers.resetTemporarilyUnavailable', 'Traffic reset is temporarily unavailable; contact the administrator.') : t('pages.inbounds.resetTraffic')}</>,
                                              onClick: () => onResetTraffic(row),
                                            },
                                            {
                                              key: 'checkout-link',
                                              label: <><ShoppingOutlined /> {t('pages.clients.checkoutLink')}</>,
                                              onClick: () => onCopyCheckoutLink(row),
                                            },
                                            {
                                              key: 'edit',
                                              label: <><EditOutlined /> {t('edit')}</>,
                                              onClick: () => onEdit(row),
                                            },
                                            {
                                              key: 'delete',
                                              disabled: isReseller,
                                              danger: true,
                                              label: <><DeleteOutlined /> {t('delete')}</>,
                                              onClick: () => onDelete(row),
                                            },
                                          ],
                                        }}
                                      >
                                        <Button size="small" type="text" icon={<MoreOutlined className="row-action-trigger" />} />
                                      </Dropdown>
                                  </div>
                                </div>
                              );
                            })}
                            </div>
                          </div>
                        </Spin>
                      )}
                    </Card>
                  </div>
                </>
              )}
            </Spin>
          </Layout.Content>
        </Layout>

        <LazyMount when={formOpen}>
          <ClientFormModal
            open={formOpen}
            mode={formMode}
            client={editingClient}
            attachedIds={editingAttachedIds}
            inbounds={inbounds}
            tgBotEnable={tgBotEnable}
            groups={allGroups}
            isReseller={isReseller}
            save={onSave}
            resetTraffic={isReseller ? undefined : resetTraffic}
            onOpenChange={setFormOpen}
          />
        </LazyMount>
        <LazyMount when={infoOpen}>
          <ClientInfoModal
            open={infoOpen}
            client={infoClient}
            inboundsById={inboundsById}
            isOnline={infoClient ? isOnline(infoClient.email) : false}
            subSettings={subSettings}
            onOpenChange={setInfoOpen}
          />
        </LazyMount>
        <LazyMount when={qrOpen}>
          <ClientQrModal
            open={qrOpen}
            client={qrClient}
            inboundsById={inboundsById}
            subSettings={subSettings}
            onOpenChange={setQrOpen}
          />
        </LazyMount>
        <LazyMount when={bulkAddOpen}>
          <ClientBulkAddModal
            open={bulkAddOpen}
            inbounds={inbounds}
            groups={allGroups}
            isReseller={isReseller}
            onOpenChange={setBulkAddOpen}
            onSaved={() => setBulkAddOpen(false)}
          />
        </LazyMount>
        <LazyMount when={bulkAdjustOpen}>
          <ClientBulkAdjustModal
            open={bulkAdjustOpen}
            count={selectedRowKeys.length}
            onOpenChange={setBulkAdjustOpen}
            onSubmit={async (addDays, addBytes) => {
              const msg = await bulkAdjust([...selectedRowKeys], addDays, addBytes);
              if (msg?.success) {
                setSelectedRowKeys([]);
                return msg.obj ?? { adjusted: 0 };
              }
              return null;
            }}
          />
        </LazyMount>
        <LazyMount when={subLinksOpen}>
          <SubLinksModal
            open={subLinksOpen}
            emails={selectedRowKeys}
            clients={clients}
            subSettings={subSettings}
            onOpenChange={setSubLinksOpen}
          />
        </LazyMount>
        <LazyMount when={bulkGroupOpen}>
          <BulkAddToGroupModal
            open={bulkGroupOpen}
            count={selectedRowKeys.length}
            groups={allGroups}
            onOpenChange={setBulkGroupOpen}
            onSubmit={async (group) => {
              const msg = await bulkAddToGroup([...selectedRowKeys], group);
              if (msg?.success) {
                setSelectedRowKeys([]);
                return (msg.obj as { affected?: number } | undefined) ?? { affected: 0 };
              }
              return null;
            }}
          />
        </LazyMount>
        <LazyMount when={bulkAttachOpen}>
          <BulkAttachInboundsModal
            open={bulkAttachOpen}
            count={selectedRowKeys.length}
            inbounds={inbounds}
            onOpenChange={setBulkAttachOpen}
            onSubmit={async (inboundIds) => {
              const msg = await bulkAttach([...selectedRowKeys], inboundIds);
              if (msg?.success) {
                setSelectedRowKeys([]);
                return msg.obj ?? { attached: [], skipped: [], errors: [] };
              }
              return null;
            }}
          />
        </LazyMount>
        <LazyMount when={bulkDetachOpen}>
          <BulkDetachInboundsModal
            open={bulkDetachOpen}
            count={selectedRowKeys.length}
            inbounds={inbounds}
            onOpenChange={setBulkDetachOpen}
            onSubmit={async (inboundIds) => {
              const msg = await bulkDetach([...selectedRowKeys], inboundIds);
              if (msg?.success) {
                setSelectedRowKeys([]);
                return msg.obj ?? { detached: [], skipped: [], errors: [] };
              }
              return null;
            }}
          />
        </LazyMount>
        <LazyMount when={transferOpen}>
          <ClientTransferModal
            open={transferOpen}
            onOpenChange={setTransferOpen}
            onImported={() => {
              setSelectedRowKeys([]);
              refresh();
            }}
          />
        </LazyMount>
        <LazyMount when={filterDrawerOpen}>
          <FilterDrawer
            open={filterDrawerOpen}
            onOpenChange={setFilterDrawerOpen}
            filters={filters}
            onChange={setFilters}
            inbounds={inbounds}
            protocols={protocolOptions}
            groups={groupOptions}
            nodes={nodes}
            resellers={isReseller ? [] : resellerOptions}
          />
        </LazyMount>
      </Layout>
    </ConfigProvider>
  );
}

function bucketChipLabel(b: string, t: (k: string) => string): string {
  switch (b) {
    case 'active': return t('subscription.active');
    case 'expiring': return t('depletingSoon');
    case 'depleted': return t('depleted');
    case 'deactive': return t('disabled');
    case 'online': return t('online');
    default: return b;
  }
}
