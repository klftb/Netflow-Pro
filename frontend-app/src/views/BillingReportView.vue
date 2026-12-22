<template>
  <div class="d-flex flex-column gap-3">
    <!-- Query Controls & Export Toolbar -->
    <div class="glass-card">
      <div class="row g-2 align-items-end">
        <div class="col-md-2">
          <label class="form-label small fw-bold text-muted-custom mb-1">计费周期</label>
          <select v-model="req.period" class="form-select form-select-sm" @change="loadReport">
            <option value="month">本月度 (Month)</option>
            <option value="week">本周 (Week)</option>
            <option value="day">今日 (Day)</option>
            <option value="custom">自定义起止时间</option>
          </select>
        </div>

        <div class="col-md-2">
          <label class="form-label small fw-bold text-muted-custom mb-1">统计聚合维度</label>
          <select v-model="req.group_by" class="form-select form-select-sm" @change="loadReport">
            <option value="department">按业务部门 (Tenant/Dept)</option>
            <option value="site">按机房站点 (NetBox Site)</option>
            <option value="subnet">按明细子网 (CIDR Subnet)</option>
          </select>
        </div>

        <div class="col-md-2">
          <label class="form-label small fw-bold text-muted-custom mb-1">出口设备过滤</label>
          <select v-model="req.exporter_ip" class="form-select form-select-sm" @change="loadReport">
            <option value="">全网边界聚合</option>
            <option v-for="exp in store.state.exporterList" :key="exp.exporter_ip" :value="exp.exporter_ip">
              {{ exp.device_name || exp.exporter_ip }}
            </option>
          </select>
        </div>

        <div class="col-md-2">
          <label class="form-label small fw-bold text-muted-custom mb-1">带宽配额基准 (Mbps)</label>
          <input v-model.number="req.bandwidth_cap_mbps" type="number" min="0" step="100" class="form-control form-control-sm font-monospace" placeholder="例如 10000" />
        </div>

        <div class="col-md-4 d-flex flex-wrap gap-2">
          <button class="btn btn-sm btn-primary fw-bold" :disabled="loading" @click="loadReport">
            <span v-if="loading" class="spinner-border spinner-border-sm me-1"></span>
            <i v-else class="fas fa-calculator me-1"></i>生成 95 计费报表
          </button>
          <div class="btn-group btn-group-sm">
            <button class="btn btn-outline-success" :disabled="exporting" @click="exportReport('csv')"><i class="fas fa-file-csv me-1"></i>CSV</button>
            <button class="btn btn-outline-info" :disabled="exporting" @click="exportReport('html')"><i class="fas fa-file-code me-1"></i>HTML</button>
            <button class="btn btn-outline-danger" :disabled="exporting" @click="exportReport('pdf')"><i class="fas fa-file-pdf me-1"></i>PDF</button>
          </div>
          <button v-if="store.isAdmin.value" class="btn btn-sm btn-outline-warning" :disabled="pushing" @click="pushNow">
            <i class="fas fa-paper-plane me-1" :class="{ 'fa-spin': pushing }"></i>推送 Webhook
          </button>
        </div>
      </div>

      <div v-if="req.period === 'custom'" class="row g-2 mt-2">
        <div class="col-auto d-flex align-items-center gap-2">
          <span class="small text-muted-custom">自定义区间:</span>
          <input v-model="customStart" type="datetime-local" class="form-control form-control-sm" />
          <span class="small text-muted-custom">至</span>
          <input v-model="customEnd" type="datetime-local" class="form-control form-control-sm" />
        </div>
      </div>
    </div>

    <!-- Summary KPI Strip -->
    <div v-if="report" class="row g-3">
      <div class="col-6 col-xl-3">
        <div class="glass-card">
          <div class="kpi-label">计费统计区间</div>
          <div class="fw-bold font-monospace small mt-1" style="color: var(--text-main);">{{ report.start_time }}</div>
          <div class="fw-bold font-monospace small text-muted-custom">→ {{ report.end_time }}</div>
        </div>
      </div>
      <div class="col-6 col-xl-3">
        <div class="glass-card">
          <div class="kpi-label">周期聚合总计费流量</div>
          <div class="kpi-value text-rx-val">{{ report.formatted_total }}</div>
        </div>
      </div>
      <div class="col-6 col-xl-3">
        <div class="glass-card">
          <div class="kpi-label">全维度叠加 95 计费峰值</div>
          <div class="kpi-value text-tx-val">{{ (report.total_p95_mbps || 0).toFixed(2) }} Mbps</div>
        </div>
      </div>
      <div class="col-6 col-xl-3">
        <div class="glass-card">
          <div class="kpi-label">覆盖计费单元 / 耗时</div>
          <div class="kpi-value text-info-val">{{ (report.rows || []).length }} 组</div>
          <div class="small text-muted-custom font-monospace">{{ (report.query_time_ms || 0).toFixed(1) }} ms</div>
        </div>
      </div>
    </div>

    <!-- Chart -->
    <div class="glass-card">
      <h6 class="fw-bold mb-2"><i class="fas fa-chart-bar text-info me-2"></i>各部门 / 机房 95 计费带宽对比图 (Mbps)</h6>
      <div ref="chartEl" style="width: 100%; height: 320px;"></div>
    </div>

    <!-- Detailed Billing Ranking Table -->
    <div class="glass-card">
      <h6 class="fw-bold mb-2"><i class="fas fa-list-ol text-warning me-2"></i>95th Percentile 计费明细排行</h6>
      <div class="table-responsive">
        <table class="table table-sm table-custom table-hover mb-0">
          <thead>
            <tr>
              <th>#</th>
              <th>分组标识</th>
              <th>部门 / Tenant</th>
              <th>机房 Site</th>
              <th>涵盖子网</th>
              <th class="text-end">5m 采样桶</th>
              <th class="text-end">周期总流量</th>
              <th class="text-end">平均速率</th>
              <th class="text-end">最高瞬时峰值</th>
              <th class="text-end">95 计费峰值 (Mbps)</th>
              <th v-if="req.bandwidth_cap_mbps > 0" style="width: 120px;">配额利用率</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="row in report?.rows || []" :key="row.rank + row.group_key">
              <td class="font-monospace fw-bold">{{ row.rank }}</td>
              <td class="fw-bold text-info">{{ row.group_key }}</td>
              <td>{{ row.department || '--' }}</td>
              <td><span v-if="row.site" class="badge bg-primary-subtle text-primary">{{ row.site }}</span><span v-else>--</span></td>
              <td class="font-monospace small text-muted-custom text-truncate" style="max-width: 200px;" :title="row.subnets_summary">{{ row.subnets_summary || '--' }}</td>
              <td class="text-end font-monospace">{{ row.sample_buckets }}</td>
              <td class="text-end font-monospace text-rx-val">{{ row.formatted_bytes }}</td>
              <td class="text-end font-monospace">{{ row.avg_mbps.toFixed(2) }} Mbps</td>
              <td class="text-end font-monospace">{{ row.peak_mbps.toFixed(2) }} Mbps</td>
              <td class="text-end font-monospace fw-bold text-tx-val">{{ row.p95_mbps.toFixed(2) }} Mbps</td>
              <td v-if="req.bandwidth_cap_mbps > 0">
                <div class="d-flex align-items-center gap-1">
                  <div class="progress flex-grow-1" style="height: 6px; background: rgba(148,163,184,0.2);">
                    <div class="progress-bar" :class="row.cap_utilization >= 85 ? 'bg-danger' : 'bg-info'" :style="{ width: `${Math.min(100, row.cap_utilization || 0)}%` }"></div>
                  </div>
                  <span class="small font-monospace">{{ (row.cap_utilization || 0).toFixed(1) }}%</span>
                </div>
              </td>
            </tr>
            <tr v-if="!report?.rows || report.rows.length === 0">
              <td :colspan="req.bandwidth_cap_mbps > 0 ? 11 : 10" class="text-center py-4 text-muted-custom">所选时间窗口与网段条件下暂无 95 计费样本</td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <!-- Admin Only: Automated Scheduled Billing Push -->
    <div v-if="store.isAdmin.value" class="glass-card">
      <div class="d-flex justify-content-between align-items-center mb-3 flex-wrap gap-2">
        <div>
          <h6 class="fw-bold mb-0"><i class="fas fa-calendar-check text-success me-2"></i>定期 95 计费报表 Webhook 自动推送策略</h6>
          <div class="small text-muted-custom">复用【告警中心】中的企业微信/钉钉/飞书 Webhook 通道定时推送汇总账单</div>
        </div>
        <span v-if="schedule.last_sent_at" class="small font-monospace text-muted-custom">
          上次推送: {{ schedule.last_sent_at }} ({{ schedule.last_status }})
        </span>
      </div>

      <div class="row g-2 align-items-end">
        <div class="col-md-2">
          <div class="form-check form-switch mb-1">
            <input id="chkBillingSched" v-model="schedule.enabled" class="form-check-input" type="checkbox" />
            <label class="form-check-label small fw-bold" for="chkBillingSched">启用定时推送</label>
          </div>
        </div>
        <div class="col-md-3">
          <label class="form-label small fw-bold text-muted-custom mb-1">推送周期</label>
          <select v-model="schedule.frequency" class="form-select form-select-sm">
            <option value="daily">每日汇总 (Daily)</option>
            <option value="weekly">每周汇总 (Weekly)</option>
            <option value="monthly">每月度账单 (Monthly)</option>
          </select>
        </div>
        <div class="col-md-3">
          <label class="form-label small fw-bold text-muted-custom mb-1">默认统计维度</label>
          <select v-model="schedule.group_by" class="form-select form-select-sm">
            <option value="department">按业务部门</option>
            <option value="site">按机房站点</option>
            <option value="subnet">按网段</option>
          </select>
        </div>
        <div class="col-md-2">
          <label class="form-label small fw-bold text-muted-custom mb-1">配额阈值 (Mbps)</label>
          <input v-model.number="schedule.bandwidth_cap_mbps" type="number" min="0" class="form-control form-control-sm font-monospace" />
        </div>
        <div class="col-md-2">
          <button class="btn btn-sm btn-success w-100 fw-bold" @click="saveSchedule">
            <i class="fas fa-save me-1"></i>保存定时策略
          </button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, watch, onMounted, onBeforeUnmount, nextTick } from 'vue';
import * as echarts from 'echarts';
import { apiJson, apiDownload, getChartTheme } from '../utils/api';
import { useAppStore } from '../store/useAppStore';

const store = useAppStore();
const loading = ref(false);
const exporting = ref(false);
const pushing = ref(false);

const customStart = ref('');
const customEnd = ref('');
const req = ref({
  period: 'month',
  start_time: '',
  end_time: '',
  group_by: 'department',
  exporter_ip: '',
  bandwidth_cap_mbps: 1000
});

const report = ref(null);
const schedule = ref({ enabled: false, frequency: 'monthly', group_by: 'department', bandwidth_cap_mbps: 1000, last_sent_at: '', last_status: '' });

const chartEl = ref(null);
let chartInst = null;
let resizeObs = null;

function buildReqPayload(format = 'json') {
  const payload = { ...req.value, format };
  if (req.value.period === 'custom') {
    const norm = (v) => (v && v.length === 16 ? `${v.replace('T', ' ')}:00` : v.replace('T', ' '));
    payload.start_time = norm(customStart.value);
    payload.end_time = norm(customEnd.value);
  }
  return payload;
}

async function loadReport() {
  loading.value = true;
  try {
    const res = await apiJson('/reports/billing/query', { method: 'POST', body: JSON.stringify(buildReqPayload('json')) });
    if (res.code === 0 && res.data) {
      report.value = res.data;
      await nextTick();
      renderChart();
    } else {
      store.showToast(res.message || '报表查询失败', 'danger');
    }
  } catch (e) {
    if (e.message !== 'Unauthorized (401)') store.showToast(`查询失败: ${e.message}`, 'danger');
  } finally {
    loading.value = false;
  }
}

async function exportReport(fmt) {
  exporting.value = true;
  try {
    await apiDownload('/reports/billing/export', { method: 'POST', body: JSON.stringify(buildReqPayload(fmt)) }, `netflow_billing.${fmt}`);
    store.showToast(`已生成并下载 ${fmt.toUpperCase()} 95 计费报表`, 'success');
  } catch (e) {
    store.showToast(`导出失败: ${e.message}`, 'danger');
  } finally {
    exporting.value = false;
  }
}

async function pushNow() {
  pushing.value = true;
  try {
    const res = await apiJson('/reports/billing/push', { method: 'POST', body: JSON.stringify(buildReqPayload('json')) });
    store.showToast(res.message || '推送结果未知', res.code === 0 ? 'success' : 'danger');
  } catch (e) {
    store.showToast(`推送失败: ${e.message}`, 'danger');
  } finally {
    pushing.value = false;
  }
}

async function fetchSchedule() {
  if (!store.isAdmin.value) return;
  try {
    const res = await apiJson('/reports/billing/schedule');
    if (res.code === 0 && res.data) schedule.value = res.data;
  } catch {
    // ignore
  }
}

async function saveSchedule() {
  try {
    const res = await apiJson('/reports/billing/schedule', { method: 'POST', body: JSON.stringify(schedule.value) });
    store.showToast(res.message || '保存成功', res.code === 0 ? 'success' : 'danger');
    if (res.code === 0) fetchSchedule();
  } catch (e) {
    store.showToast(`保存失败: ${e.message}`, 'danger');
  }
}

function renderChart() {
  if (!chartEl.value || !report.value) return;
  if (!chartInst) chartInst = echarts.init(chartEl.value);
  const rows = (report.value.rows || []).slice(0, 15);
  const ct = getChartTheme(store.state.isDark);
  const axisColor = ct.axisColor;
  const splitColor = ct.splitColor;

  if (!rows.length) {
    chartInst.clear();
    return;
  }

  chartInst.setOption(
    {
      backgroundColor: 'transparent',
      tooltip: {
        trigger: 'axis',
        axisPointer: { type: 'shadow' },
        backgroundColor: ct.tooltipBg,
        borderColor: ct.tooltipBorder,
        textStyle: { color: ct.tooltipText }
      },
      legend: { data: ['95 计费峰值 (Mbps)', '平均速率 (Mbps)', '瞬时最高峰值 (Mbps)'], textStyle: { color: axisColor }, top: 0 },
      grid: { left: 16, right: 24, top: 38, bottom: 42, containLabel: true },
      xAxis: {
        type: 'category',
        data: rows.map((r) => r.group_key),
        axisLabel: { color: axisColor, rotate: rows.length > 6 ? 20 : 0 }
      },
      yAxis: {
        type: 'value',
        axisLabel: { color: axisColor, formatter: '{value} Mbps' },
        splitLine: { lineStyle: { color: splitColor, type: 'dashed' } }
      },
      series: [
        {
          name: '95 计费峰值 (Mbps)',
          type: 'bar',
          data: rows.map((r) => Number(r.p95_mbps.toFixed(2))),
          itemStyle: { color: ct.rx, borderRadius: [3, 3, 0, 0] },
          markLine: req.value.bandwidth_cap_mbps > 0
            ? {
                silent: true,
                label: { formatter: `配额上限: ${req.value.bandwidth_cap_mbps} Mbps`, color: ct.cap },
                lineStyle: { color: ct.cap, type: 'dashed' },
                data: [{ yAxis: req.value.bandwidth_cap_mbps }]
              }
            : undefined
        },
        { name: '平均速率 (Mbps)', type: 'bar', data: rows.map((r) => Number(r.avg_mbps.toFixed(2))), itemStyle: { color: ct.tx, borderRadius: [3, 3, 0, 0] } },
        { name: '瞬时最高峰值 (Mbps)', type: 'line', smooth: true, data: rows.map((r) => Number(r.peak_mbps.toFixed(2))), lineStyle: { width: 2, color: ct.baseline }, itemStyle: { color: ct.baseline } }
      ]
    },
    true
  );
}

watch(() => store.state.isDark, renderChart);

onMounted(() => {
  loadReport();
  fetchSchedule();
  resizeObs = new ResizeObserver(() => chartInst?.resize());
  if (chartEl.value) resizeObs.observe(chartEl.value);
});

onBeforeUnmount(() => {
  resizeObs?.disconnect();
  chartInst?.dispose();
});
</script>
