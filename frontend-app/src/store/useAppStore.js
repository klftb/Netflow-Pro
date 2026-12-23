import { reactive, computed } from 'vue';
import { apiJson, setUnauthorizedHandler } from '../utils/api';

const VALID_NAVS = ['dashboard', 'monitor', 'traffic_analysis', 'network', 'alerts', 'billing', 'settings'];

const state = reactive({
  // Auth
  isLoggedIn: !!localStorage.getItem('flow_auth_token'),
  currentUser: null,
  authChecked: false,

  // Theme & Layout
  isDark: localStorage.getItem('netflow_theme') !== 'light',
  sidebarCollapsed: localStorage.getItem('netflow_sidebar_collapsed') === '1',

  // Navigation
  activeNav: 'dashboard',
  refreshTick: 0,
  autoRefreshSec: Number(localStorage.getItem('netflow_auto_refresh') || '0'),

  // Shared Global Filter & Cross-Page State
  timeRange: '6h',
  customTime: { start: '', end: '' },
  trendCompare: '',
  quickHeaderIp: '',
  pendingIpInspectorTarget: null, // string IP or { ip, timeRange, customTime, exporterIp }
  pendingAnalysisTarget: null, // { exporterIp, ifIndex }

  // Shared Catalogs
  exporterList: [],
  deviceOverviewList: [],
  businessGroups: [],
  appMappings: [],
  systemInfo: {},
  alertSummary: { total_active: 0, critical_count: 0, high_count: 0, medium_count: 0, acked_count: 0, resolved_count: 0, events: [] },

  // Shared Modals & Toast
  showChangePwdModal: false,
  deviceModal: { open: false, isNew: true, form: {} },
  toast: { visible: false, message: '', type: 'success' }
});

let toastTimer = null;
let autoRefreshTimer = null;

export function showToast(message, type = 'success') {
  state.toast = { visible: true, message, type };
  if (toastTimer) clearTimeout(toastTimer);
  toastTimer = setTimeout(() => {
    state.toast.visible = false;
  }, 3500);
}

export const isAdmin = computed(() => {
  return String(state.currentUser?.role || '').toLowerCase() === 'admin';
});

export const isViewer = computed(() => !isAdmin.value);

export const userRoleLabel = computed(() => {
  if (!state.currentUser) return '未登录';
  if (isAdmin.value) return '系统管理员';
  return state.currentUser.auth_type === 'ldap' ? '域用户 (只读)' : '只读用户 (Viewer)';
});

export const dynamicAppOptions = computed(() => {
  const seen = new Set();
  const list = [];
  for (const m of state.appMappings || []) {
    const name = (m.app_name || '').trim();
    if (name && !seen.has(name)) {
      seen.add(name);
      list.push(name);
    }
  }
  return list.sort((a, b) => a.localeCompare(b));
});

export function applyThemeClass() {
  if (typeof document !== 'undefined') {
    const mode = state.isDark ? 'dark' : 'light';
    document.body.classList.toggle('theme-light', !state.isDark);
    document.documentElement.setAttribute('data-bs-theme', mode);
    document.documentElement.style.colorScheme = mode;
  }
}

export function toggleTheme() {
  state.isDark = !state.isDark;
  localStorage.setItem('netflow_theme', state.isDark ? 'dark' : 'light');
  applyThemeClass();
}

export function toggleSidebar() {
  state.sidebarCollapsed = !state.sidebarCollapsed;
  localStorage.setItem('netflow_sidebar_collapsed', state.sidebarCollapsed ? '1' : '0');
}

export function setAutoRefresh(sec) {
  const val = Number(sec) || 0;
  state.autoRefreshSec = val;
  localStorage.setItem('netflow_auto_refresh', String(val));
  if (autoRefreshTimer) {
    clearInterval(autoRefreshTimer);
    autoRefreshTimer = null;
  }
  if (val > 0) {
    autoRefreshTimer = setInterval(() => {
      if (state.isLoggedIn) {
        state.refreshTick++;
      }
    }, val * 1000);
  }
}

export function triggerRefresh() {
  state.refreshTick++;
}

export function switchNav(nav, updateHash = true) {
  let target = VALID_NAVS.includes(nav) ? nav : 'dashboard';
  // Role guard for 3.1 RBAC isolation
  if (target === 'settings' && state.currentUser && !isAdmin.value) {
    target = 'dashboard';
  }
  state.activeNav = target;
  if (updateHash && typeof window !== 'undefined') {
    window.location.hash = `#/${target}`;
  }
}

export function syncRouteFromHash() {
  if (typeof window === 'undefined') return;
  const h = (window.location.hash || '').replace(/^#\/?/, '').trim();
  const [base, hashQuery] = h.split('?');
  const searchParams = new URLSearchParams(hashQuery || window.location.search || '');
  const deepIp = (searchParams.get('ip') || '').trim();
  const deepRange = (searchParams.get('range') || '').trim();
  if (deepIp) {
    state.quickHeaderIp = deepIp;
    state.pendingIpInspectorTarget = {
      ip: deepIp,
      timeRange: deepRange || '6h',
      customTime: null,
      exporterIp: ''
    };
    switchNav('alerts', false);
    return;
  }
  if (VALID_NAVS.includes(base)) {
    switchNav(base, false);
  }
}

export function jumpToIpInspector(ip, opts = {}) {
  const target = (ip || '').trim();
  if (!target) return;
  state.quickHeaderIp = target;
  state.pendingIpInspectorTarget = {
    ip: target,
    timeRange: opts.timeRange || '',
    customTime: opts.customTime ? { ...opts.customTime } : null,
    exporterIp: opts.exporterIp !== undefined ? opts.exporterIp : ''
  };
  switchNav('alerts');
}

export function jumpToTrafficAnalysis(exporterIp, ifIndex = 0, extra = null) {
  state.pendingAnalysisTarget = {
    exporterIp: exporterIp || '',
    ifIndex: Number(ifIndex) || 0,
    ...(extra && typeof extra === 'object' ? extra : {})
  };
  switchNav('traffic_analysis');
}

export function logout(msg = '') {
  localStorage.removeItem('flow_auth_token');
  state.isLoggedIn = false;
  state.currentUser = null;
  if (autoRefreshTimer) {
    clearInterval(autoRefreshTimer);
    autoRefreshTimer = null;
  }
  if (msg) {
    showToast(msg, 'warning');
  }
}

setUnauthorizedHandler((msg) => {
  logout(msg);
});

export async function fetchSharedCatalogs() {
  if (!state.isLoggedIn) return;
  try {
    const [expRes, bgRes, appRes, sysRes] = await Promise.all([
      apiJson('/config/exporters').catch(() => ({ code: -1 })),
      apiJson('/config/business-groups').catch(() => ({ code: -1 })),
      apiJson('/config/app-mappings').catch(() => ({ code: -1 })),
      apiJson('/config/system-info').catch(() => ({ code: -1 }))
    ]);
    if (expRes.code === 0) state.exporterList = expRes.data || [];
    if (bgRes.code === 0) state.businessGroups = bgRes.data || [];
    if (appRes.code === 0) state.appMappings = appRes.data || [];
    if (sysRes.code === 0) state.systemInfo = sysRes.data || {};
  } catch (e) {
    console.warn('fetchSharedCatalogs failed:', e);
  }
}

export async function fetchDeviceOverview() {
  if (!state.isLoggedIn) return;
  try {
    const res = await apiJson('/devices/overview');
    if (res.code === 0) {
      state.deviceOverviewList = res.data || [];
    }
  } catch (e) {
    console.warn('fetchDeviceOverview failed:', e);
  }
}

export async function fetchAlertBadgeSummary() {
  if (!state.isLoggedIn) return;
  try {
    const res = await apiJson('/alerts/summary?status=ALL');
    if (res.code === 0 && res.data) {
      state.alertSummary = res.data;
    }
  } catch (e) {
    console.warn('fetchAlertBadgeSummary failed:', e);
  }
}

export async function checkCurrentUser() {
  const token = localStorage.getItem('flow_auth_token');
  if (!token) {
    state.isLoggedIn = false;
    state.currentUser = null;
    state.authChecked = true;
    return false;
  }
  try {
    const res = await apiJson('/auth/me');
    if (res.code === 0 && res.data) {
      state.currentUser = res.data;
      state.isLoggedIn = true;
      state.authChecked = true;
      if (state.activeNav === 'settings' && !isAdmin.value) {
        switchNav('dashboard');
      }
      setAutoRefresh(state.autoRefreshSec);
      await Promise.all([fetchSharedCatalogs(), fetchDeviceOverview(), fetchAlertBadgeSummary()]);
      return true;
    }
  } catch {
    // handled by apiJson / fallback
  }
  localStorage.removeItem('flow_auth_token');
  state.isLoggedIn = false;
  state.currentUser = null;
  state.authChecked = true;
  return false;
}

export async function completeLogin(loginRespData) {
  localStorage.setItem('flow_auth_token', loginRespData.token);
  state.currentUser = loginRespData.user;
  state.isLoggedIn = true;
  state.authChecked = true;
  if (state.activeNav === 'settings' && !isAdmin.value) {
    switchNav('dashboard');
  }
  setAutoRefresh(state.autoRefreshSec);
  await Promise.all([fetchSharedCatalogs(), fetchDeviceOverview(), fetchAlertBadgeSummary()]);
}

export function openDeviceEditModal(device = null) {
  if (!isAdmin.value) return;
  if (!device) {
    state.deviceModal = {
      open: true,
      isNew: true,
      form: {
        exporter_ip: '',
        device_name: '',
        device_type: 'Switch',
        description: '',
        location: '',
        admin: '',
        snmp_community: 'public',
        snmp_version: '2c',
        sampling_rate: 1000
      }
    };
  } else {
    state.deviceModal = {
      open: true,
      isNew: false,
      form: {
        exporter_ip: device.exporter_ip || '',
        device_name: device.device_name || '',
        device_type: device.device_type || 'Switch',
        description: device.description || '',
        location: device.location || '',
        admin: device.admin || '',
        snmp_community: device.snmp_community || 'public',
        snmp_version: device.snmp_version || '2c',
        sampling_rate: Number(device.sampling_rate) || 0
      }
    };
  }
}

export const useAppStore = () => ({
  state,
  isAdmin,
  isViewer,
  userRoleLabel,
  dynamicAppOptions,
  showToast,
  applyThemeClass,
  toggleTheme,
  toggleSidebar,
  setAutoRefresh,
  triggerRefresh,
  switchNav,
  syncRouteFromHash,
  jumpToIpInspector,
  jumpToTrafficAnalysis,
  logout,
  checkCurrentUser,
  completeLogin,
  fetchSharedCatalogs,
  fetchDeviceOverview,
  fetchAlertBadgeSummary,
  openDeviceEditModal
});
