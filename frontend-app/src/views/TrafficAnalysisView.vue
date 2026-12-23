<template>
  <div class="d-flex flex-column gap-3">
    <!-- Filter Panel -->
    <div class="glass-card">
      <div class="row g-2 align-items-end">
        <div class="col-md-3">
          <label class="form-label small fw-bold text-muted-custom mb-1">监控网元设备 (Exporter)</label>
          <select v-model="filters.exporter_ip" class="form-select form-select-sm" @change="onDeviceChange">
            <option value="">全部设备</option>
            <option v-for="exp in store.state.exporterList" :key="exp.exporter_ip" :value="exp.exporter_ip">
              {{ exp.device_name || exp.exporter_ip }} ({{ exp.exporter_ip }})
            </option>
          </select>
        </div>

        <div class="col-md-3">
          <label class="form-label small fw-bold text-muted-custom mb-1">具体接口 (Interface)</label>
          <select v-model.number="filters.if_index" class="form-select form-select-sm">
            <option :value="0">全部接口</option>
            <option v-for="iface in deviceInterfaces" :key="iface.if_index" :value="iface.if_index">
              [{{ iface.if_index }}] {{ iface.display_name || iface.if_name }}
            </option>
          </select>
        </div>

        <div class="col-md-3">
          <label class="form-label small fw-bold text-muted-custom mb-1">时间区间</label>
          <div class="btn-group btn-group-sm w-100">
            <button v-for="p in ['15m', '1h', '6h', '24h', '7d', '30d']" :key="p" type="button" class="btn"
                    :class="timePreset === p ? 'btn-primary' : 'btn-outline-secondary'" @click="setPreset(p)">
              {{ p.toUpperCase() }}
            </button>
          </div>
        </div>

        <div class="col-md-3">
          <label class="form-label small fw-bold text-muted-custom mb-1">流量方向 &amp; 协议/应用 (动态字典)</label>
          <div class="d-flex gap-1">
            <select v-model="filters.direction" class="form-select form-select-sm">
              <option value="all">双向流量</option>
              <option value="inbound">仅入向 (Rx)</option>
              <option value="outbound">仅出向 (Tx)</option>
            </select>
            <select v-model="filters.app" class="form-select form-select-sm">
              <option value="">全部应用</option>
              <option v-for="app in store.dynamicAppOptions.value" :key="app" :value="app">{{ app }}</option>
            </select>
          </div>
        </div>

        <div class="col-md-3">
          <label class="form-label small fw-bold text-muted-custom mb-1">主机 A (Src IP / CIDR)</label>
          <input v-model.trim="filters.src_ip" type="text" class="form-control form-control-sm font-monospace" placeholder="如 10.36.0.0/16" />
        </div>

        <div class="col-md-1 d-flex justify-content-center">
          <button type="button" class="btn btn-sm btn-outline-info w-100" title="对调 Host A 与 Host B" @click="swapHosts">
            <i class="fas fa-exchange-alt"></i>
          </button>
        </div>

        <div class="col-md-3">
          <label class="form-label small fw-bold text-muted-custom mb-1">主机 B (Dst IP / CIDR)</label>
          <input v-model.trim="filters.dst_ip" type="text" class="form-control form-control-sm font-monospace" placeholder="如 8.8.8.8" />
        </div>

        <div class="col-md-2">
          <label class="form-label small fw-bold text-muted-custom mb-1">端口 / 协议</label>
          <div class="input-group input-group-sm">
            <input v-model.number="filters.port" type="number" min="0" max="65535" class="form-control font-monospace" placeholder="端口" />
            <select v-model="filters.proto" class="form-select">
              <option value="">全协议</option>
              <option value="tcp">TCP</option>
              <option value="udp">UDP</option>
              <option value="icmp">ICMP</option>
            </select>
          </div>
        </div>

        <div class="col-md-3 d-flex gap-2">
          <button type="button" class="btn btn-sm btn-primary flex-grow-1 fw-bold" :disabled="loading" @click="search(1)">
            <i class="fas fa-search me-1"></i>执行透视查询
          </button>
          <button type="button" class="btn btn-sm btn-outline-secondary" @click="resetFilters">重置</button>
        </div>
      </div>

      <div v-if="timePreset === 'custom'" class="row g-2 mt-2">
        <div class="col-auto d-flex align-items-center gap-2">
          <span class="small text-muted-custom">自定义区间:</span>
          <input v-model="customStart" type="datetime-local" class="form-control form-control-sm" />
          <span class="small text-muted-custom">至</span>
          <input v-model="customEnd" type="datetime-local" class="form-control form-control-sm" />
        </div>
      </div>
    </div>

    <!-- Interface Trend Chart -->
    <div class="glass-card">
      <div class="d-flex justify-content-between align-items-center mb-2 flex-wrap gap-2">
        <h6 class="mb-0 fw-bold"><i class="fas fa-wave-square text-info me-2"></i>过滤条件速率曲线与统计概览</h6>
        <div class="d-flex gap-3 small font-monospace">
          <span class="text-rx-val">总流量: {{ formatBytes(trendMeta.total_bytes) }}</span>
          <span class="text-tx-val">95th: {{ formatBps(trendMeta.p95_bps) }}</span>
          <span class="text-info-val">Peak: {{ formatBps(trendMeta.max_bps) }}</span>
          <span class="text-muted-custom">{{ (trendMeta.query_time_ms || 0).toFixed(1) }} ms</span>
        </div>
      </div>
      <div ref="chartEl" style="width: 100%; height: 260px;"></div>
    </div>

    <!-- Paginated Sessions Table + CSV Export -->
    <div class="glass-card">
      <div class="d-flex justify-content-between align-items-center mb-2 flex-wrap gap-2">
        <div class="d-flex align-items-center gap-2">
          <h6 class="mb-0 fw-bold"><i class="fas fa-table text-primary me-2"></i>五元组明细会话列表</h6>
          <span class="badge bg-secondary-subtle text-secondary font-monospace">共 {{ totalCount.toLocaleString() }} 条记录</span>
          <span v-if="notice" class="badge bg-warning-subtle text-warning border border-warning">{{ notice }}</span>
        </div>

        <div class="d-flex align-items-center gap-2 flex-wrap">
          <select v-model.number="pageSize" class="form-select form-select-sm" style="width: 110px;" @change="search(1)">
            <option :value="20">20 条/页</option>
            <option :value="50">50 条/页</option>
            <option :value="100">100 条/页</option>
          </select>
          <button type="button" class="btn btn-sm btn-outline-success" :disabled="exporting" @click="exportCSV">
            <i class="fas fa-file-csv me-1" :class="{ 'fa-spin': exporting }"></i>导出 CSV
          </button>
        </div>
      </div>

      <div class="table-responsive">
        <table class="table table-sm table-custom table-hover mb-2">
          <thead>
            <tr>
              <th @click="toggleSort('first_switched')" style="cursor: pointer;">开始时间 {{ sortIcon('first_switched') }}</th>
              <th @click="toggleSort('src_ip')" style="cursor: pointer;">源 IP / 端口 {{ sortIcon('src_ip') }}</th>
              <th @click="toggleSort('dst_ip')" style="cursor: pointer;">目的 IP / 端口 {{ sortIcon('dst_ip') }}</th>
              <th>协议 / 应用</th>
              <th>入接口 → 出接口</th>
              <th class="text-end" @click="toggleSort('duration')" style="cursor: pointer;">时长 {{ sortIcon('duration') }}</th>
              <th class="text-end" @click="toggleSort('bytes')" style="cursor: pointer;">速率 / 总流量 {{ sortIcon('bytes') }}</th>
              <th class="text-end" @click="toggleSort('pkts')" style="cursor: pointer;">包数 {{ sortIcon('pkts') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="(s, idx) in sessions" :key="idx">
              <td class="font-monospace small">{{ s.first_switched }}</td>
              <td class="font-monospace small">
                <a href="javascript:void(0)" class="text-info text-decoration-none" @click.stop="store.jumpToIpInspector(s.src_ip)">
                  {{ s.src_ip }}:{{ s.src_port }}
                </a>
                <div v-if="s.src_hostname" class="text-muted-custom" style="font-size: 0.72rem;">{{ s.src_hostname }}</div>
              </td>
              <td class="font-monospace small">
                <a href="javascript:void(0)" class="text-info text-decoration-none" @click.stop="store.jumpToIpInspector(s.dst_ip)">
                  {{ s.dst_ip }}:{{ s.dst_port }}
                </a>
                <div v-if="s.dst_hostname" class="text-muted-custom" style="font-size: 0.72rem;">{{ s.dst_hostname }}</div>
              </td>
              <td>
                <span class="badge bg-primary-subtle text-primary me-1">{{ s.proto }}</span>
                <span class="badge bg-secondary-subtle text-secondary">{{ s.app_name || 'Other' }}</span>
              </td>
              <td class="small font-monospace">{{ s.in_if_name || s.in_if }} → {{ s.out_if_name || s.out_if }}</td>
              <td class="text-end font-monospace small">{{ s.duration_sec }}s</td>
              <td class="text-end font-monospace small">
                <div class="text-info-val">{{ s.formatted_rate || formatBps(s.bps) }}</div>
                <div class="text-muted-custom">{{ s.formatted_bytes || formatBytes(s.bytes) }}</div>
              </td>
              <td class="text-end font-monospace small">{{ (s.packets || 0).toLocaleString() }}</td>
            </tr>
            <tr v-if="!loading && sessions.length === 0">
              <td colspan="8" class="text-center py-4 text-muted-custom">未命中匹配会话明细</td>
            </tr>
          </tbody>
        </table>
      </div>

      <!-- Pagination Controls -->
      <div class="d-flex justify-content-between align-items-center flex-wrap gap-2">
        <div class="small text-muted-custom">第 {{ page }} / {{ totalPages }} 页</div>
        <div class="btn-group btn-group-sm">
          <button class="btn btn-outline-secondary" :disabled="page <= 1" @click="search(1)">首页</button>
          <button class="btn btn-outline-secondary" :disabled="page <= 1" @click="search(page - 1)">上一页</button>
          <button class="btn btn-outline-secondary" :disabled="page >= totalPages" @click="search(page + 1)">下一页</button>
          <button class="btn btn-outline-secondary" :disabled="page >= totalPages" @click="search(totalPages)">末页</button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, computed, watch, onMounted, onBeforeUnmount, nextTick } from 'vue';
import * as echarts from 'echarts';
import { apiJson, apiDownload, formatBps, formatBytes, formatTimeLabel, getChartTheme, resolveTimeWindow } from '../utils/api';
import { useAppStore } from '../store/useAppStore';

const store = useAppStore();
const loading = ref(false);
const exporting = ref(false);
const timePreset = ref('6h');
const customStart = ref('');
const customEnd = ref('');

const filters = ref({
  exporter_ip: '',
  if_index: 0,
  direction: 'all',
  src_ip: '',
  dst_ip: '',
  app: '',
  port: 0,
  proto: ''
});

const deviceInterfaces = ref([]);
const sessions = ref([]);
const totalCount = ref(0);
const page = ref(1);
const pageSize = ref(20);
const sortBy = ref('bytes');
const sortOrder = ref('desc');
const notice = ref('');
const trendMeta = ref({ total_bytes: 0, p95_bps: 0, max_bps: 0, query_time_ms: 0, points: [] });

const totalPages = computed(() => Math.max(1, Math.ceil(totalCount.value / pageSize.value)));

const chartEl = ref(null);
let chartInst = null;
let resizeObs = null;

async function onDeviceChange() {
  filters.value.if_index = 0;
  if (!filters.value.exporter_ip) {
    deviceInterfaces.value = [];
    return;
  }
  try {
    const res = await apiJson(`/config/exporters/${encodeURIComponent(filters.value.exporter_ip)}/interfaces`);
    if (res.code === 0) deviceInterfaces.value = res.data || [];
  } catch {
    deviceInterfaces.value = [];
  }
}

function setPreset(p) {
  timePreset.value = p;
  search(1);
}

function swapHosts() {
  const tmp = filters.value.src_ip;
  filters.value.src_ip = filters.value.dst_ip;
  filters.value.dst_ip = tmp;
  search(1);
}

function resetFilters() {
  filters.value = { exporter_ip: '', if_index: 0, direction: 'all', src_ip: '', dst_ip: '', app: '', port: 0, proto: '' };
  deviceInterfaces.value = [];
  search(1);
}

function toggleSort(col) {
  if (sortBy.value === col) {
    sortOrder.value = sortOrder.value === 'desc' ? 'asc' : 'desc';
  } else {
    sortBy.value = col;
    sortOrder.value = 'desc';
  }
  search(1);
}

function sortIcon(col) {
  if (sortBy.value !== col) return '↕';
  return sortOrder.value === 'desc' ? '↓' : '↑';
}

function buildPayload(targetPage) {
  const win = resolveTimeWindow(timePreset.value, customStart.value, customEnd.value);
  return {
    start_time: win.start_time,
    end_time: win.end_time,
    exporter_ip: filters.value.exporter_ip,
    if_index: Number(filters.value.if_index) || 0,
    direction: filters.value.direction,
    src_ip: filters.value.src_ip,
    dst_ip: filters.value.dst_ip,
    app: filters.value.app,
    port: Number(filters.value.port) || 0,
    proto: filters.value.proto,
    limit: pageSize.value,
    offset: (targetPage - 1) * pageSize.value,
    sort_by: sortBy.value,
    sort_order: sortOrder.value
  };
}

async function search(targetPage = 1) {
  page.value = targetPage;
  loading.value = true;
  const payload = buildPayload(targetPage);
  try {
    const [sessRes, trendRes] = await Promise.all([
      apiJson('/traffic/sessions', { method: 'POST', body: JSON.stringify(payload) }),
      apiJson('/traffic/trend', { method: 'POST', body: JSON.stringify(payload) })
    ]);
    if (sessRes.code === 0 && sessRes.data) {
      sessions.value = sessRes.data.items || [];
      totalCount.value = Number(sessRes.data.total_count) || 0;
      notice.value = sessRes.data.notice || '';
    }
    if (trendRes.code === 0 && trendRes.data) {
      trendMeta.value = trendRes.data;
      await nextTick();
      renderChart(trendRes.data.points || []);
    }
  } catch (e) {
    if (e.message !== 'Unauthorized (401)') store.showToast(`查询失败: ${e.message}`, 'danger');
  } finally {
    loading.value = false;
  }
}

async function exportCSV() {
  exporting.value = true;
  try {
    const payload = buildPayload(1);
    payload.limit = 10000;
    payload.offset = 0;
    await apiDownload('/traffic/sessions/export', { method: 'POST', body: JSON.stringify(payload) }, 'netflow_sessions.csv');
    store.showToast('CSV 会话明细已开始下载', 'success');
  } catch (e) {
    store.showToast(`导出失败: ${e.message}`, 'danger');
  } finally {
    exporting.value = false;
  }
}

function renderChart(points) {
  if (!chartEl.value || chartEl.value.clientWidth < 30) return;
  if (!chartInst) chartInst = echarts.init(chartEl.value);
  const ct = getChartTheme(store.state.isDark);
  const axisColor = ct.axisColor;
  const splitColor = ct.splitColor;
  let spanSec = 3600;
  if (points.length >= 2) {
    const t0 = new Date(String(points[0].timestamp).replace(' ', 'T')).getTime();
    const t1 = new Date(String(points[points.length - 1].timestamp).replace(' ', 'T')).getTime();
    if (!Number.isNaN(t0) && !Number.isNaN(t1) && t1 > t0) {
      spanSec = (t1 - t0) / 1000;
    }
  }
  chartInst.setOption(
    {
      backgroundColor: 'transparent',
      tooltip: {
        trigger: 'axis',
        backgroundColor: ct.tooltipBg,
        borderColor: ct.tooltipBorder,
        textStyle: { color: ct.tooltipText },
        valueFormatter: (v) => formatBps(v)
      },
      legend: { data: ['出向 (Tx)', '入向 (Rx)'], textStyle: { color: axisColor }, top: 0 },
      grid: { left: 16, right: 24, top: 34, bottom: 26, containLabel: true },
      xAxis: { type: 'category', data: points.map((p) => formatTimeLabel(p.timestamp, spanSec)), axisLabel: { color: axisColor } },
      yAxis: {
        type: 'value',
        axisLabel: { color: axisColor, formatter: (v) => formatBps(v) },
        splitLine: { lineStyle: { color: splitColor, type: 'dashed' } }
      },
      series: [
        { name: '出向 (Tx)', type: 'line', smooth: true, showSymbol: false, data: points.map((p) => p.tx_bps || 0), lineStyle: { width: 2, color: ct.tx }, itemStyle: { color: ct.tx }, areaStyle: { color: ct.txArea } },
        { name: '入向 (Rx)', type: 'line', smooth: true, showSymbol: false, data: points.map((p) => p.rx_bps || 0), lineStyle: { width: 2, color: ct.rx }, itemStyle: { color: ct.rx }, areaStyle: { color: ct.rxArea } }
      ]
    },
    true
  );
}

watch(
  () => store.state.pendingAnalysisTarget,
  async (val) => {
    if (val) {
      filters.value.exporter_ip = val.exporterIp || '';
      await onDeviceChange();
      filters.value.if_index = val.ifIndex || 0;
      if (val.srcIp !== undefined) filters.value.src_ip = val.srcIp || '';
      if (val.dstIp !== undefined) filters.value.dst_ip = val.dstIp || '';
      if (val.port !== undefined) filters.value.port = Number(val.port) || 0;
      if (val.proto !== undefined) filters.value.proto = String(val.proto || '').toLowerCase();
      if (val.timePreset) timePreset.value = val.timePreset;
      store.state.pendingAnalysisTarget = null;
      search(1);
    }
  },
  { immediate: true }
);

watch(() => store.state.refreshTick, () => search(page.value));
watch(() => store.state.isDark, () => renderChart(trendMeta.value.points || []));

onMounted(() => {
  search(1);
  resizeObs = new ResizeObserver(() => chartInst?.resize());
  if (chartEl.value) resizeObs.observe(chartEl.value);
});

onBeforeUnmount(() => {
  resizeObs?.disconnect();
  chartInst?.dispose();
});
</script>
