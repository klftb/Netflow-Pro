export const API_BASE =
  typeof window !== 'undefined' &&
  window.location &&
  window.location.protocol &&
  window.location.protocol.startsWith('http')
    ? `${window.location.origin}/api/v1`
    : 'http://127.0.0.1:8080/api/v1';

let unauthorizedHandler = null;

export function setUnauthorizedHandler(fn) {
  unauthorizedHandler = fn;
}

export async function apiFetch(path, options = {}) {
  const url = path.startsWith('http') ? path : `${API_BASE}${path.startsWith('/') ? path : `/${path}`}`;
  const headers = new Headers(options.headers || {});
  const token = localStorage.getItem('flow_auth_token');
  if (token && !headers.has('Authorization')) {
    headers.set('Authorization', `Bearer ${token}`);
  }
  if (options.body && typeof options.body === 'string' && !headers.has('Content-Type')) {
    headers.set('Content-Type', 'application/json');
  }
  const resp = await fetch(url, { ...options, headers });
  if (resp.status === 401 && !url.includes('/auth/login')) {
    localStorage.removeItem('flow_auth_token');
    if (unauthorizedHandler) {
      unauthorizedHandler('登录会话已过期或未授权，请重新登录');
    }
    throw new Error('Unauthorized (401)');
  }
  return resp;
}

export async function apiJson(path, options = {}) {
  const resp = await apiFetch(path, options);
  return resp.json();
}

export async function apiDownload(path, options = {}, defaultFilename = 'export.dat') {
  const resp = await apiFetch(path, options);
  if (!resp.ok) {
    let msg = `HTTP ${resp.status}`;
    try {
      const body = await resp.json();
      if (body && body.message) msg = body.message;
    } catch {
      // ignore non-json error body
    }
    throw new Error(msg);
  }
  const blob = await resp.blob();
  const disp = resp.headers.get('Content-Disposition') || '';
  const match = disp.match(/filename\*?=(?:UTF-8'')?["']?([^"';\n]+)["']?/i);
  const filename = match ? decodeURIComponent(match[1]) : defaultFilename;
  const href = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = href;
  a.download = filename;
  document.body.appendChild(a);
  a.click();
  document.body.removeChild(a);
  setTimeout(() => URL.revokeObjectURL(href), 2000);
}

export function formatBps(bps) {
  const v = Number(bps) || 0;
  if (v === 0) return '0 bps';
  if (v >= 1e9) return `${(v / 1e9).toFixed(2)} Gbps`;
  if (v >= 1e6) return `${(v / 1e6).toFixed(2)} Mbps`;
  if (v >= 1e3) return `${(v / 1e3).toFixed(2)} Kbps`;
  return `${v.toFixed(0)} bps`;
}

export function formatRateValue(bps, unit = 'Mbps') {
  const v = Number(bps) || 0;
  switch (unit) {
    case 'MB/s':
      return `${(v / 8e6).toFixed(2)} MB/s`;
    case 'Gbps':
      return `${(v / 1e9).toFixed(3)} Gbps`;
    case 'bps':
      return `${Math.round(v)} bps`;
    default:
      return `${(v / 1e6).toFixed(2)} Mbps`;
  }
}

export function formatBytes(bytes) {
  const b = Number(bytes) || 0;
  if (b === 0) return '0 B';
  const k = 1024;
  const sizes = ['B', 'KB', 'MB', 'GB', 'TB', 'PB'];
  const i = Math.min(Math.floor(Math.log(b) / Math.log(k)), sizes.length - 1);
  return `${(b / Math.pow(k, i)).toFixed(2)} ${sizes[i]}`;
}

export function getChartTheme(isDark) {
  if (isDark) {
    return {
      axisColor: '#9aa8bc',
      splitColor: '#2c3645',
      labelColor: '#e6ebf2',
      emptyColor: '#8fa0b6',
      tooltipBg: '#1d2530',
      tooltipBorder: '#4e5d73',
      tooltipText: '#e6ebf2',
      rx: '#5b89c4',
      rxArea: 'rgba(91, 137, 196, 0.14)',
      tx: '#4fa383',
      txArea: 'rgba(79, 163, 131, 0.12)',
      p95: '#94a3b8',
      baseline: '#8b9bb0',
      peak: '#7ca3d4',
      cap: '#d9736e',
      brushBg: 'rgba(91, 137, 196, 0.16)',
      brushBorder: '#5b89c4',
      sankeyPalette: ['#5b89c4', '#4fa383', '#7a8ea8', '#cc9248', '#687996', '#5c9aa3', '#9aa6b5', '#b57b76']
    };
  }
  return {
    axisColor: '#4b5563',
    splitColor: '#d9e0e8',
    labelColor: '#1f2937',
    emptyColor: '#6b7688',
    tooltipBg: '#fcfcfd',
    tooltipBorder: '#b0bac9',
    tooltipText: '#1f2937',
    rx: '#1f4f82',
    rxArea: 'rgba(31, 79, 130, 0.11)',
    tx: '#2d7a64',
    txArea: 'rgba(45, 122, 100, 0.09)',
    p95: '#64748b',
    baseline: '#6b7688',
    peak: '#1f4f82',
    cap: '#a6302b',
    brushBg: 'rgba(31, 79, 130, 0.12)',
    brushBorder: '#1f4f82',
    sankeyPalette: ['#1f4f82', '#2d7a64', '#4d647f', '#9c6b30', '#5e6f8c', '#3c7a82', '#7a8796', '#9a5a55']
  };
}

export function formatTimeLabel(ts, spanSeconds = 86400) {
  if (!ts) return '';
  const str = String(ts).replace('T', ' ').substring(0, 19);
  if (spanSeconds <= 86400) {
    return str.substring(11, 16);
  }
  return str.substring(5, 16);
}

export function getProtoName(proto) {
  const p = Number(proto);
  if (p === 6) return 'TCP';
  if (p === 17) return 'UDP';
  if (p === 1) return 'ICMP';
  if (p === 47) return 'GRE';
  if (p === 50) return 'ESP';
  return p ? `Proto-${p}` : 'Unknown';
}

export function getDeviceTypeBadgeClass(type) {
  if (type === 'Firewall') return 'bg-danger-subtle text-danger border border-danger';
  if (type === 'Router') return 'bg-warning-subtle text-warning border border-warning';
  if (type === 'Core Switch') return 'bg-primary-subtle text-primary border border-primary';
  if (type === 'Switch') return 'bg-info-subtle text-info border border-info';
  return 'bg-secondary-subtle text-secondary border border-secondary';
}

export function sanitizeLocalDatetime(val) {
  return val ? String(val).replace('T', ' ').substring(0, 16) : '';
}

export function formatLocalDateTimeStr(dateObj) {
  const pad = (n) => String(n).padStart(2, '0');
  return `${dateObj.getFullYear()}-${pad(dateObj.getMonth() + 1)}-${pad(dateObj.getDate())} ${pad(dateObj.getHours())}:${pad(dateObj.getMinutes())}:${pad(dateObj.getSeconds())}`;
}

export function resolveTimeWindow(preset = '6h', customStart = '', customEnd = '') {
  const now = new Date();
  if (preset === 'custom' && customStart && customEnd) {
    const normalize = (v) => (v.length === 16 ? `${v.replace('T', ' ')}:00` : v.replace('T', ' '));
    return { start_time: normalize(customStart), end_time: normalize(customEnd) };
  }
  const mapMs = {
    '15m': 15 * 60 * 1000,
    '1h': 3600 * 1000,
    '6h': 6 * 3600 * 1000,
    '24h': 24 * 3600 * 1000,
    '7d': 7 * 24 * 3600 * 1000,
    '30d': 30 * 24 * 3600 * 1000
  };
  const delta = mapMs[preset] || mapMs['24h'];
  const start = new Date(now.getTime() - delta);
  return {
    start_time: formatLocalDateTimeStr(start),
    end_time: formatLocalDateTimeStr(now)
  };
}

