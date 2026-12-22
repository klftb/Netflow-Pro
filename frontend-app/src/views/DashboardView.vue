<template>
  <div class="d-flex flex-column gap-3">
    <!-- Filter Toolbar -->
    <div class="glass-card py-2 px-3 d-flex flex-wrap align-items-center justify-content-between gap-2">
      <div class="d-flex align-items-center gap-2 flex-wrap">
        <div class="btn-group btn-group-sm" role="group">
          <button
            v-for="p in ['15m', '1h', '6h', '24h', '7d', '30d']"
            :key="p"
            type="button"
            class="btn"
            :class="store.state.timeRange === p ? 'btn-primary' : 'btn-outline-secondary'"
            @click="selectPreset(p)"
          >
            {{ p.toUpperCase() }}
          </button>
        </div>

        <div class="input-group input-group-sm" style="width: auto;">
          <input v-model="customStart" type="datetime-local" class="form-control" title="自定义开始时间" />
          <span class="input-group-text" style="background: var(--bg-elevated); border-color: var(--input-border); color: var(--text-muted);">至</span>
          <input v-model="customEnd" type="datetime-local" class="form-control" title="自定义结束时间" />
          <button class="btn btn-outline-secondary" type="button" @click="applyCustom">应用</button>
        </div>
      </div>

      <div class="d-flex align-items-center gap-2 flex-wrap">
        <select v-model="selectedExporter" class="form-select form-select-sm" style="width: 190px;" @change="fetchAll">
          <option value="">全部网元设备</option>
          <option v-for="exp in store.state.exporterList" :key="exp.exporter_ip" :value="exp.exporter_ip">
            {{ exp.device_name || exp.exporter_ip }} ({{ exp.exporter_ip }})
          </option>
        </select>

        <div class="btn-group btn-group-sm" title="基线同比叠加">
          <button type="button" class="btn" :class="store.state.trendCompare === '' ? 'btn-primary fw-semibold' : 'btn-outline-secondary'" @click="setCompare('')">
            无基线
          </button>
          <button type="button" class="btn" :class="store.state.trendCompare === 'yesterday' ? 'btn-primary fw-semibold' : 'btn-outline-secondary'" @click="setCompare('yesterday')">
            昨日同期
          </button>
          <button type="button" class="btn" :class="store.state.trendCompare === 'last_week' ? 'btn-primary fw-semibold' : 'btn-outline-secondary'" @click="setCompare('last_week')">
            上周同期
          </button>
        </div>
      </div>
    </div>

    <!-- KPI Row (restrained enterprise typography: single neutral hierarchy) -->
    <div class="row g-3">
      <div class="col-6 col-xl-3">
        <div class="glass-card h-100">
          <div class="kpi-label mb-1"><i class="fas fa-tachometer-alt text-muted-custom me-1"></i>实时 / 最新聚合速率</div>
          <div class="kpi-value text-info-val">{{ formatBps(latestTotalBps) }}</div>
          <div class="small text-muted-custom mt-1">平均速率: {{ formatBps(trendMeta.avg_bps) }}</div>
        </div>
      </div>
      <div class="col-6 col-xl-3">
        <div class="glass-card h-100">
          <div class="kpi-label mb-1"><i class="fas fa-database text-muted-custom me-1"></i>查询周期总流量</div>
          <div class="kpi-value">{{ formatBytes(trendMeta.total_bytes) }}</div>
          <div class="small text-muted-custom mt-1">
            数据源: <span class="badge bg-secondary-subtle text-secondary font-monospace">{{ trendMeta.data_source || 'flows_raw' }}</span>
          </div>
        </div>
      </div>
      <div class="col-6 col-xl-3">
        <div class="glass-card h-100">
          <div class="kpi-label mb-1"><i class="fas fa-bolt text-muted-custom me-1"></i>95th 计费峰值速率</div>
          <div class="kpi-value">{{ formatBps(trendMeta.p95_bps) }}</div>
          <div class="small text-muted-custom mt-1">最高瞬时峰值: {{ formatBps(trendMeta.max_bps) }}</div>
        </div>
      </div>
      <div class="col-6 col-xl-3">
        <div class="glass-card h-100">
          <div class="kpi-label mb-1"><i class="fas fa-project-diagram text-muted-custom me-1"></i>采样校准流记录数</div>
          <div class="kpi-value">{{ (trendMeta.total_flows || 0).toLocaleString() }}</div>
          <div class="small text-muted-custom mt-1">查询耗时: {{ (trendMeta.query_time_ms || 0).toFixed(1) }} ms</div>
        </div>
      </div>
    </div>

    <!-- Trend Chart -->
    <div class="glass-card">
      <div class="d-flex justify-content-between align-items-center mb-2 flex-wrap gap-2">
        <div class="d-flex align-items-center flex-wrap gap-2">
          <h6 class="mb-0 fw-semibold">
            <i class="fas fa-chart-area text-muted-custom me-2"></i>双向网络吞吐趋势与基线对比
          </h6>
          <span v-if="trendMeta.compare_label" class="badge bg-info-subtle text-info">叠加: {{ trendMeta.compare_label }}</span>
          <span v-if="brushRangeLabel" class="badge bg-primary-subtle text-primary font-monospace">
            已框选: {{ brushRangeLabel }}
          </span>
          <button v-if="brushRangeLabel" type="button" class="btn btn-xs btn-outline-warning" @click="clearBrushSelection">
            <i class="fas fa-undo me-1"></i>清除框选
          </button>
        </div>
        <div class="d-flex align-items-center gap-3">
          <span v-if="!loading" class="small text-muted-custom">
            <i class="fas fa-arrows-alt-h me-1"></i>鼠标在图上横向拖动可框选时段，联动刷新趋势图与桑基图
          </span>
          <div v-if="loading" class="small text-info"><span class="spinner-border spinner-border-sm me-1"></span>加载中...</div>
        </div>
      </div>
      <div ref="trendChartEl" class="chart-container"></div>
    </div>

    <!-- TopN & Sankey Row -->
    <div class="row g-3">
      <div class="col-lg-6">
        <div class="glass-card h-100">
          <div class="d-flex justify-content-between align-items-center mb-2 flex-wrap gap-2">
            <h6 class="mb-0 fw-semibold"><i class="fas fa-list-ol text-muted-custom me-2"></i>TopN 流量热点排名</h6>
            <div class="d-flex align-items-center gap-2 flex-wrap">
              <div class="btn-group btn-group-xs">
                <button
                  v-for="d in topDimensions"
                  :key="d.key"
                  type="button"
                  class="btn"
                  :class="topDim === d.key ? 'btn-primary' : 'btn-outline-secondary'"
                  @click="switchTopDim(d.key)"
                >
                  {{ d.label }}
                </button>
              </div>
              <button class="btn btn-xs btn-outline-secondary" type="button" @click="toggleTopLimit">
                Top {{ topLimit }}
              </button>
            </div>
          </div>

          <!-- TopN IP Sub-Mode (Phase 2.3) -->
          <div v-if="topDim === 'ip'" class="mb-2 d-flex align-items-center gap-2">
            <span class="small text-muted-custom">IP 统计维度:</span>
            <div class="btn-group btn-group-xs">
              <button type="button" class="btn" :class="topIpMode === 'src' ? 'btn-primary fw-semibold' : 'btn-outline-secondary'" @click="setTopIpMode('src')">Top 源 IP</button>
              <button type="button" class="btn" :class="topIpMode === 'dst' ? 'btn-primary fw-semibold' : 'btn-outline-secondary'" @click="setTopIpMode('dst')">Top 目的 IP</button>
              <button type="button" class="btn" :class="topIpMode === 'pair' ? 'btn-primary fw-semibold' : 'btn-outline-secondary'" @click="setTopIpMode('pair')">Top 会话对 (Src↔Dst)</button>
            </div>
          </div>

          <div class="table-responsive" style="max-height: 360px;">
            <table class="table table-sm table-custom table-hover mb-0">
              <thead>
                <tr>
                  <th>#</th>
                  <th>对象 / 标识</th>
                  <th class="text-end">总流量</th>
                  <th class="text-end">流数</th>
                  <th style="width: 120px;">占比</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="(item, idx) in topNItems" :key="item.key + idx" @click="drillDown(item)">
                  <td class="font-monospace text-muted-custom align-middle">{{ idx + 1 }}</td>
                  <td style="word-break: break-word; min-width: 240px;">
                    <template v-if="topDim === 'ip'">
                      <div class="fw-bold font-monospace" style="line-height: 1.3;">{{ formatTopNPrimary(item) }}</div>
                      <div v-if="formatTopNSub(item)" class="small text-muted-custom" style="line-height: 1.3;">{{ formatTopNSub(item) }}</div>
                    </template>
                    <template v-else>
                      <div class="fw-bold" style="line-height: 1.35;">{{ item.label || item.key }}</div>
                    </template>
                  </td>
                  <td class="text-end font-monospace text-info-val text-nowrap align-middle">{{ item.formatted || formatBytes(item.bytes) }}</td>
                  <td class="text-end font-monospace text-nowrap align-middle">{{ (item.flows || 0).toLocaleString() }}</td>
                  <td class="align-middle">
                    <div class="d-flex align-items-center gap-1">
                      <div class="progress flex-grow-1" style="height: 6px; background: rgba(148,163,184,0.2);">
                        <div class="progress-bar bg-info" :style="{ width: `${Math.min(100, item.percentage || 0)}%` }"></div>
                      </div>
                      <span class="font-monospace small" style="min-width: 40px;">{{ (item.percentage || 0).toFixed(1) }}%</span>
                    </div>
                  </td>
                </tr>
                <tr v-if="topNItems.length === 0">
                  <td colspan="5" class="text-center py-4 text-muted-custom">当前过滤条件下暂无热点流量记录</td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>
      </div>

      <div class="col-lg-6">
        <div class="glass-card h-100">
          <div class="d-flex justify-content-between align-items-center mb-2">
            <h6 class="mb-0 fw-semibold"><i class="fas fa-random text-muted-custom me-2"></i>流量交互路径拓扑 (Sankey Top Flow Paths)</h6>
            <span class="small text-muted-custom font-monospace">{{ sankeyQueryMs.toFixed(1) }} ms</span>
          </div>
          <div ref="sankeyChartEl" style="width: 100%; height: 380px;"></div>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, computed, watch, onMounted, onBeforeUnmount, nextTick } from 'vue';
import * as echarts from 'echarts';
import { apiJson, formatBps, formatBytes, formatLocalDateTimeStr, formatTimeLabel, getChartTheme, resolveTimeWindow } from '../utils/api';
import { useAppStore } from '../store/useAppStore';

const store = useAppStore();
const loading = ref(false);
const selectedExporter = ref('');
const customStart = ref('');
const customEnd = ref('');
const previousPreset = ref('6h');
const brushRangeLabel = ref('');

const trendPoints = ref([]);
const trendMeta = ref({
  data_source: 'flows_raw',
  total_bytes: 0,
  total_flows: 0,
  p95_bps: 0,
  max_bps: 0,
  avg_bps: 0,
  compare_label: '',
  query_time_ms: 0
});

const topDim = ref('ip');
const topIpMode = ref('src');
const topLimit = ref(10);
const topNItems = ref([]);
const sankeyQueryMs = ref(0);

const topDimensions = [
  { key: 'ip', label: 'IP/会话' },
  { key: 'interface', label: '接口' },
  { key: 'app', label: '应用协议' },
  { key: 'business_group', label: '业务网段' }
];

const latestTotalBps = computed(() => {
  if (!trendPoints.value.length) return 0;
  return trendPoints.value[trendPoints.value.length - 1].total_bps || 0;
});

const trendChartEl = ref(null);
const sankeyChartEl = ref(null);
let trendChart = null;
let sankeyChart = null;
let resizeObserver = null;
let reqSeq = 0;

function currentTimeWindow() {
  if (store.state.timeRange === 'custom' && store.state.customTime?.start && store.state.customTime?.end) {
    return resolveTimeWindow('custom', store.state.customTime.start, store.state.customTime.end);
  }
  return resolveTimeWindow(store.state.timeRange, customStart.value, customEnd.value);
}

function toDatetimeLocalValue(ts) {
  return ts ? String(ts).replace(' ', 'T').substring(0, 16) : '';
}

function selectPreset(p) {
  previousPreset.value = p;
  brushRangeLabel.value = '';
  store.state.timeRange = p;
  store.state.customTime = { start: '', end: '' };
  fetchAll();
}

function applyCustom() {
  if (!customStart.value || !customEnd.value) {
    store.showToast('请选择完整的起止时间范围', 'warning');
    return;
  }
  if (store.state.timeRange !== 'custom') previousPreset.value = store.state.timeRange;
  store.state.timeRange = 'custom';
  store.state.customTime = { start: customStart.value, end: customEnd.value };
  brushRangeLabel.value = `${customStart.value.replace('T', ' ')} ~ ${customEnd.value.replace('T', ' ')}`;
  fetchAll();
}

function clearBrushSelection() {
  const restore = previousPreset.value && previousPreset.value !== 'custom' ? previousPreset.value : '6h';
  brushRangeLabel.value = '';
  customStart.value = '';
  customEnd.value = '';
  store.state.timeRange = restore;
  store.state.customTime = { start: '', end: '' };
  trendChart?.dispatchAction({ type: 'brush', areas: [] });
  fetchAll();
}

function formatTopNPrimary(item) {
  const key = String(item?.key || '');
  if (key.includes('|')) {
    return key.split('|').map((s) => s.trim()).join(' ↔ ');
  }
  return key || item?.label || '--';
}

function formatTopNSub(item) {
  const key = String(item?.key || '');
  if (item?.hostname) return item.hostname;
  const lbl = String(item?.label || '');
  if (!lbl || lbl === key) return '';
  if (lbl.startsWith(key)) {
    const rest = lbl.slice(key.length).trim();
    return rest.replace(/^\[|\]$/g, '');
  }
  return lbl;
}

function setCompare(val) {
  store.state.trendCompare = val;
  fetchAll();
}

function switchTopDim(d) {
  topDim.value = d;
  fetchTopN();
}

function setTopIpMode(m) {
  topIpMode.value = m;
  fetchTopN();
}

function toggleTopLimit() {
  topLimit.value = topLimit.value === 10 ? 20 : 10;
  fetchTopN();
}

function drillDown(item) {
  if (!item || !item.key) return;
  if (topDim.value === 'ip') {
    const ipCandidate = String(item.key).split('->')[0].split('|')[0].trim();
    if (ipCandidate && /^\d+\.\d+\.\d+\.\d+/.test(ipCandidate)) {
      store.jumpToIpInspector(ipCandidate.split(':')[0], {
        timeRange: store.state.timeRange,
        customTime: store.state.timeRange === 'custom' ? { ...store.state.customTime } : null,
        exporterIp: selectedExporter.value
      });
    }
  } else if (topDim.value === 'interface') {
    const parts = String(item.key).split('|');
    if (parts.length >= 2) {
      store.jumpToTrafficAnalysis(parts[0], Number(parts[1]) || 0);
    }
  }
}

async function fetchAll() {
  const seq = ++reqSeq;
  loading.value = true;
  const win = currentTimeWindow();

  const trendTask = apiJson('/traffic/trend', {
    method: 'POST',
    body: JSON.stringify({
      start_time: win.start_time,
      end_time: win.end_time,
      exporter_ip: selectedExporter.value,
      compare: store.state.trendCompare
    })
  })
    .then(async (tRes) => {
      if (seq !== reqSeq) return;
      if (tRes.code === 0 && tRes.data) {
        trendPoints.value = tRes.data.points || [];
        trendMeta.value = tRes.data;
        await nextTick();
        renderTrendChart();
      } else {
        store.showToast(tRes.message || '趋势图查询失败', 'danger');
      }
    })
    .catch((e) => {
      if (seq === reqSeq && e.message !== 'Unauthorized (401)') {
        store.showToast(`趋势图加载失败: ${e.message}`, 'danger');
        console.warn('Dashboard trend error:', e);
      }
    });

  const topTask = apiJson('/traffic/topn', {
    method: 'POST',
    body: JSON.stringify({
      start_time: win.start_time,
      end_time: win.end_time,
      dimension: topDim.value,
      ip_mode: topIpMode.value,
      exporter_ip: selectedExporter.value,
      limit: topLimit.value
    })
  })
    .then((topRes) => {
      if (seq !== reqSeq) return;
      if (topRes.code === 0 && topRes.data) {
        topNItems.value = topRes.data.items || [];
      }
    })
    .catch((e) => {
      if (e.message !== 'Unauthorized (401)') console.warn('Dashboard topn error:', e);
    });

  const sankeyTask = apiJson('/traffic/sankey', {
    method: 'POST',
    body: JSON.stringify({
      start_time: win.start_time,
      end_time: win.end_time,
      exporter_ip: selectedExporter.value,
      limit: 15
    })
  })
    .then(async (skRes) => {
      if (seq !== reqSeq) return;
      if (skRes.code === 0 && skRes.data) {
        sankeyQueryMs.value = skRes.data.query_time_ms || 0;
        await nextTick();
        renderSankeyChart(skRes.data.nodes || [], skRes.data.links || []);
      }
    })
    .catch((e) => {
      if (e.message !== 'Unauthorized (401)') console.warn('Dashboard sankey error:', e);
    });

  await Promise.allSettled([trendTask, topTask, sankeyTask]);
  if (seq === reqSeq) loading.value = false;
}

async function fetchTopN() {
  const win = currentTimeWindow();
  try {
    const res = await apiJson('/traffic/topn', {
      method: 'POST',
      body: JSON.stringify({
        start_time: win.start_time,
        end_time: win.end_time,
        dimension: topDim.value,
        ip_mode: topIpMode.value,
        exporter_ip: selectedExporter.value,
        limit: topLimit.value
      })
    });
    if (res.code === 0 && res.data) {
      topNItems.value = res.data.items || [];
    }
  } catch {
    // ignore
  }
}

function handleTrendBrushEnd(params) {
  const areas = params?.areas || [];
  if (!areas.length) return;
  const range = areas[0]?.coordRange;
  const pts = trendPoints.value || [];
  if (!Array.isArray(range) || range.length < 2 || pts.length < 1) return;

  const clamp = (i) => Math.max(0, Math.min(pts.length - 1, Math.round(i)));
  const i0 = clamp(Math.min(range[0], range[1]));
  const i1 = clamp(Math.max(range[0], range[1]));

  const startTs = String(pts[i0].timestamp || '').replace('T', ' ').substring(0, 19);
  let endTs = String(pts[i1].timestamp || '').replace('T', ' ').substring(0, 19);
  if (!startTs || !endTs) return;

  if (i0 === i1 || startTs === endTs) {
    let stepMs = 60000;
    if (pts.length >= 2) {
      const a = new Date(String(pts[0].timestamp).replace(' ', 'T')).getTime();
      const b = new Date(String(pts[1].timestamp).replace(' ', 'T')).getTime();
      if (!Number.isNaN(a) && !Number.isNaN(b) && b > a) stepMs = Math.max(60000, b - a);
    }
    const endDate = new Date(startTs.replace(' ', 'T'));
    if (!Number.isNaN(endDate.getTime())) {
      endTs = formatLocalDateTimeStr(new Date(endDate.getTime() + stepMs));
    }
  }

  if (store.state.timeRange !== 'custom') {
    previousPreset.value = store.state.timeRange;
  }
  customStart.value = toDatetimeLocalValue(startTs);
  customEnd.value = toDatetimeLocalValue(endTs);
  brushRangeLabel.value = `${startTs} ~ ${endTs}`;
  store.state.timeRange = 'custom';
  store.state.customTime = { start: startTs, end: endTs };

  trendChart?.dispatchAction({ type: 'brush', areas: [] });
  fetchAll();
}

function renderTrendChart() {
  if (!trendChartEl.value || trendChartEl.value.clientWidth < 30) return;
  if (!trendChart) {
    trendChart = echarts.init(trendChartEl.value);
    trendChart.on('brushEnd', handleTrendBrushEnd);
  }

  const pts = trendPoints.value || [];
  const ct = getChartTheme(store.state.isDark);
  const axisColor = ct.axisColor;
  const splitColor = ct.splitColor;

  let spanSec = 86400;
  if (pts.length >= 2) {
    const t0 = new Date(pts[0].timestamp.replace(' ', 'T')).getTime();
    const t1 = new Date(pts[pts.length - 1].timestamp.replace(' ', 'T')).getTime();
    if (!Number.isNaN(t0) && !Number.isNaN(t1)) spanSec = Math.max(60, (t1 - t0) / 1000);
  }

  const times = pts.map((p) => formatTimeLabel(p.timestamp, spanSec));
  const tx = pts.map((p) => p.tx_bps || 0);
  const rx = pts.map((p) => p.rx_bps || 0);
  const hasCompare = !!(
    store.state.trendCompare &&
    pts.some((p) => (p.compare_total_bps || 0) > 0 || (p.compare_tx_bps || 0) > 0 || (p.compare_rx_bps || 0) > 0)
  );
  const cmpName = trendMeta.value.compare_label || '同期基线总速率';

  const series = [
    {
      name: '出向 (Tx / Outbound)',
      type: 'line',
      smooth: true,
      showSymbol: false,
      data: tx,
      lineStyle: { width: 2, color: ct.tx },
      itemStyle: { color: ct.tx },
      areaStyle: { color: ct.txArea }
    },
    {
      name: '入向 (Rx / Inbound)',
      type: 'line',
      smooth: true,
      showSymbol: false,
      data: rx,
      lineStyle: { width: 2, color: ct.rx },
      itemStyle: { color: ct.rx },
      areaStyle: { color: ct.rxArea },
      markLine: trendMeta.value.p95_bps > 0
        ? {
            silent: true,
            symbol: 'none',
            label: { formatter: () => `95th: ${formatBps(trendMeta.value.p95_bps)}`, color: ct.p95 },
            lineStyle: { type: 'dashed', color: ct.p95, width: 1.5 },
            data: [{ yAxis: trendMeta.value.p95_bps }]
          }
        : undefined
    }
  ];

  const legendData = ['出向 (Tx / Outbound)', '入向 (Rx / Inbound)'];
  if (hasCompare) {
    legendData.push(cmpName);
    series.push({
      name: cmpName,
      type: 'line',
      smooth: true,
      showSymbol: false,
      data: pts.map((p) => p.compare_total_bps || 0),
      lineStyle: { width: 1.6, type: 'dashed', color: ct.baseline },
      itemStyle: { color: ct.baseline }
    });
  }

  trendChart.setOption(
    {
      backgroundColor: 'transparent',
      tooltip: {
        trigger: 'axis',
        backgroundColor: ct.tooltipBg,
        borderColor: ct.tooltipBorder,
        textStyle: { color: ct.tooltipText },
        valueFormatter: (val) => formatBps(val)
      },
      toolbox: { show: false },
      brush: {
        xAxisIndex: 0,
        brushLink: 'none',
        outOfBrush: { colorAlpha: 0.45 },
        brushStyle: {
          borderWidth: 1,
          color: ct.brushBg,
          borderColor: ct.brushBorder
        }
      },
      legend: { data: legendData, textStyle: { color: axisColor }, top: 0 },
      grid: { left: 16, right: 24, top: 38, bottom: 28, containLabel: true },
      xAxis: {
        type: 'category',
        data: times,
        axisLabel: { color: axisColor },
        axisLine: { lineStyle: { color: splitColor } }
      },
      yAxis: {
        type: 'value',
        axisLabel: { color: axisColor, formatter: (v) => formatBps(v) },
        splitLine: { lineStyle: { color: splitColor, type: 'dashed' } }
      },
      series
    },
    true
  );

  // Keep horizontal drag selection active by default so users can brush any window directly
  trendChart.dispatchAction({
    type: 'takeGlobalCursor',
    key: 'brush',
    brushOption: { brushType: 'lineX', brushMode: 'single' }
  });
}

function renderSankeyChart(nodes, links) {
  if (!sankeyChartEl.value || sankeyChartEl.value.clientWidth < 30) return;
  if (!sankeyChart) sankeyChart = echarts.init(sankeyChartEl.value);
  const ct = getChartTheme(store.state.isDark);
  if (!nodes.length || !links.length) {
    sankeyChart.clear();
    sankeyChart.setOption({
      title: {
        text: '当前时段暂无可用流向拓扑数据',
        left: 'center',
        top: 'middle',
        textStyle: { color: ct.emptyColor, fontSize: 14 }
      }
    });
    return;
  }

  sankeyChart.setOption(
    {
      backgroundColor: 'transparent',
      color: ct.sankeyPalette,
      tooltip: {
        trigger: 'item',
        triggerOn: 'mousemove',
        backgroundColor: ct.tooltipBg,
        borderColor: ct.tooltipBorder,
        textStyle: { color: ct.tooltipText },
        formatter: (p) => {
          if (p.dataType === 'edge') {
            return `${p.data.source} → ${p.data.target}<br/>总流量: <b>${formatBytes(p.data.value)}</b>`;
          }
          return `${p.name}: <b>${formatBytes(p.value)}</b>`;
        }
      },
      series: [
        {
          type: 'sankey',
          layout: 'none',
          emphasis: { focus: 'adjacency' },
          data: nodes,
          links: links,
          label: { color: ct.labelColor, fontSize: 11 },
          lineStyle: { color: 'gradient', curveness: 0.45, opacity: 0.38 }
        }
      ]
    },
    true
  );
}

watch(() => store.state.refreshTick, fetchAll);
watch(() => store.state.isDark, () => {
  renderTrendChart();
  fetchAll();
});

onMounted(() => {
  fetchAll();
  resizeObserver = new ResizeObserver(() => {
    trendChart?.resize();
    sankeyChart?.resize();
  });
  if (trendChartEl.value) resizeObserver.observe(trendChartEl.value);
  if (sankeyChartEl.value) resizeObserver.observe(sankeyChartEl.value);
});

onBeforeUnmount(() => {
  resizeObserver?.disconnect();
  trendChart?.dispose();
  sankeyChart?.dispose();
});
</script>
