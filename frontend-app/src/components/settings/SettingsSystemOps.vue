<template>
  <div class="d-flex flex-column gap-3">
    <!-- Core Platform Services -->
    <div class="glass-card">
      <div class="d-flex justify-content-between align-items-center mb-3 flex-wrap gap-2">
        <div>
          <h6 class="fw-bold mb-1"><i class="fas fa-server text-primary me-2"></i>平台核心服务集群运行状态</h6>
          <div class="small text-muted-custom">实时查看采集器、Kafka KRaft 缓冲队列、ClickHouse 与后端引擎状态及安全重启</div>
        </div>
        <button class="btn btn-sm btn-outline-secondary" :disabled="servicesLoading" @click="fetchServices">
          <i class="fas fa-sync-alt me-1" :class="{ 'fa-spin': servicesLoading }"></i>刷新状态
        </button>
      </div>

      <div class="row g-3">
        <div v-for="srv in services" :key="srv.id" class="col-12 col-md-6 col-xl-3">
          <div class="p-3 rounded h-100 d-flex flex-column" style="background: var(--bg-body); border: 1px solid var(--border-color);">
            <div class="d-flex justify-content-between align-items-start mb-2">
              <div class="fw-bold text-truncate">{{ srv.name }}</div>
              <span class="badge" :class="srv.status === 'active' ? 'bg-success' : 'bg-danger'">
                {{ srv.status === 'active' ? '运行中' : '已停止' }}
              </span>
            </div>
            <div class="small font-monospace text-muted-custom mb-2">{{ srv.type }} · {{ srv.service_name }}</div>
            <div class="small text-muted-custom mb-3">{{ srv.description }}</div>
            <div class="small font-monospace mb-3 d-flex flex-column gap-1">
              <div>PID: <strong>{{ srv.pid > 0 ? srv.pid : '--' }}</strong></div>
              <div>内存: <strong class="text-info">{{ srv.memory || '--' }}</strong></div>
              <div>端口: {{ srv.port || '--' }}</div>
              <div class="text-truncate" :title="srv.uptime">运行时间: {{ srv.uptime || '--' }}</div>
            </div>
            <button class="btn btn-sm btn-outline-danger w-100 mt-auto" :disabled="restartingId === srv.id" @click="restartService(srv)">
              <i class="fas fa-redo me-1" :class="{ 'fa-spin': restartingId === srv.id }"></i>
              {{ restartingId === srv.id ? '重启中...' : '重启服务' }}
            </button>
          </div>
        </div>
      </div>
    </div>

    <!-- One-Click Health Inspection -->
    <div class="glass-card">
      <div class="d-flex justify-content-between align-items-center mb-3 flex-wrap gap-2">
        <div>
          <h6 class="fw-bold mb-1"><i class="fas fa-stethoscope text-success me-2"></i>服务系统一键全面健康巡检</h6>
          <div class="small text-muted-custom">并发检查服务存活、ClickHouse 入库活跃度、Kafka 积压延迟、UDP 端口与外部集成状态</div>
        </div>
        <button class="btn btn-sm btn-success fw-bold" :disabled="inspecting" @click="runInspect">
          <i class="fas fa-bolt me-1" :class="{ 'fa-spin': inspecting }"></i>
          {{ inspecting ? '正在深度巡检...' : '开始一键全面巡检' }}
        </button>
      </div>

      <div v-if="report" class="p-3 rounded mb-3" style="background: var(--bg-body); border: 1px solid var(--border-color);">
        <div class="row g-3 align-items-center text-center">
          <div class="col-md-3">
            <div class="small text-muted-custom">健康综合评分</div>
            <div class="display-6 fw-bold" :class="report.score >= 90 ? 'text-success' : (report.score >= 70 ? 'text-warning' : 'text-danger')">
              {{ report.score }} <span class="fs-6 text-muted-custom">/ 100</span>
            </div>
            <span class="badge" :class="report.overall_status === 'healthy' ? 'bg-success' : 'bg-warning text-dark'">{{ report.overall_status }}</span>
          </div>
          <div class="col-md-3">
            <div class="small text-muted-custom">耗时</div>
            <div class="h5 fw-bold font-monospace text-info mb-0">{{ report.duration_ms }} ms</div>
          </div>
          <div class="col-md-3">
            <div class="small text-muted-custom">正常通过</div>
            <div class="h5 fw-bold font-monospace text-success mb-0">{{ report.passed_checks }} / {{ report.total_checks }}</div>
          </div>
          <div class="col-md-3">
            <div class="small text-muted-custom">告警 / 异常</div>
            <div class="h5 fw-bold font-monospace mb-0" :class="report.warning_checks + report.failed_checks > 0 ? 'text-danger' : 'text-muted-custom'">
              {{ report.warning_checks + report.failed_checks }} 项
            </div>
          </div>
        </div>
      </div>

      <div v-if="report?.items?.length" class="table-responsive">
        <table class="table table-sm table-custom mb-0">
          <thead>
            <tr>
              <th>状态</th>
              <th>检查项</th>
              <th>类别</th>
              <th>耗时</th>
              <th>诊断信息</th>
              <th>处置建议</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="item in report.items" :key="item.id">
              <td>
                <span class="badge" :class="item.status === 'pass' ? 'bg-success' : (item.status === 'warn' ? 'bg-warning text-dark' : 'bg-danger')">
                  {{ item.status }}
                </span>
              </td>
              <td class="fw-bold">{{ item.name }}</td>
              <td class="font-monospace small">{{ item.category }}</td>
              <td class="font-monospace small">{{ item.latency_ms }} ms</td>
              <td class="small">{{ item.message }} <span v-if="item.details" class="text-muted-custom font-monospace d-block">{{ item.details }}</span></td>
              <td class="small text-warning">{{ item.suggestion || '--' }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <!-- Thresholds & Retention -->
    <div class="row g-3">
      <div class="col-md-6">
        <div class="glass-card h-100">
          <h6 class="fw-bold text-danger mb-3"><i class="fas fa-bell me-2"></i>NBA 异常安全感知阈值调节</h6>
          <div class="mb-2">
            <label class="form-label small fw-bold text-muted-custom">单源端口扫描阈值 (Ports / 2m)</label>
            <input v-model.number="thresholds.port_scan_threshold" type="number" min="10" max="5000" class="form-control form-control-sm font-monospace" />
          </div>
          <div class="mb-3">
            <label class="form-label small fw-bold text-muted-custom">断流静默超时 (Minutes)</label>
            <input v-model.number="thresholds.silence_minutes" type="number" min="1" max="120" class="form-control form-control-sm font-monospace" />
          </div>
          <button class="btn btn-sm btn-danger" @click="saveThresholds"><i class="fas fa-check me-1"></i>保存并热生效阈值</button>
        </div>
      </div>

      <div class="col-md-6">
        <div class="glass-card h-100">
          <h6 class="fw-bold text-info mb-3"><i class="fas fa-database me-2"></i>底层存储架构与留存策略</h6>
          <ul class="list-group list-group-flush small">
            <li class="list-group-item d-flex justify-content-between px-0 bg-transparent" style="color: var(--text-main); border-color: var(--border-color);">
              <span>ClickHouse 明细表 (flows_raw):</span>
              <span class="badge bg-primary font-monospace">{{ store.state.systemInfo.retention_raw || '7 Days' }}</span>
            </li>
            <li class="list-group-item d-flex justify-content-between px-0 bg-transparent" style="color: var(--text-main); border-color: var(--border-color);">
              <span>5 分钟聚合 Rollup MV (flows_5m):</span>
              <span class="badge bg-success font-monospace">{{ store.state.systemInfo.retention_5m || '90 Days' }}</span>
            </li>
            <li class="list-group-item d-flex justify-content-between px-0 bg-transparent" style="color: var(--text-main); border-color: var(--border-color);">
              <span>Kafka 采集缓冲模式:</span>
              <span class="badge bg-info font-monospace">{{ store.state.systemInfo.kafka_mode || 'KRaft 9092' }}</span>
            </li>
          </ul>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, onMounted } from 'vue';
import { apiJson } from '../../utils/api';
import { useAppStore } from '../../store/useAppStore';

const store = useAppStore();
const services = ref([]);
const servicesLoading = ref(false);
const restartingId = ref('');
const inspecting = ref(false);
const report = ref(null);
const thresholds = ref({
  port_scan_threshold: store.state.systemInfo?.port_scan_threshold || 100,
  silence_minutes: store.state.systemInfo?.silence_minutes || 5
});

async function fetchServices() {
  servicesLoading.value = true;
  try {
    const res = await apiJson('/system/services');
    if (res.code === 0) services.value = res.data || [];
  } finally {
    servicesLoading.value = false;
  }
}

async function restartService(srv) {
  if (!confirm(`确认重启核心服务【${srv.name}】吗？`)) return;
  restartingId.value = srv.id;
  try {
    const res = await apiJson('/system/services/restart', {
      method: 'POST',
      body: JSON.stringify({ service_id: srv.id })
    });
    store.showToast(res.message || '重启指令已发送', res.code === 0 ? 'success' : 'danger');
    setTimeout(fetchServices, srv.id === 'flow-backend' ? 3500 : 1500);
  } catch (e) {
    store.showToast(`重启失败: ${e.message}`, 'danger');
  } finally {
    setTimeout(() => {
      restartingId.value = '';
    }, 3000);
  }
}

async function runInspect() {
  inspecting.value = true;
  try {
    const res = await apiJson('/system/inspect', { method: 'POST', body: '{}' });
    if (res.code === 0 && res.data) {
      report.value = res.data;
      fetchServices();
    } else {
      store.showToast(res.message || '巡检失败', 'danger');
    }
  } finally {
    inspecting.value = false;
  }
}

async function saveThresholds() {
  const res = await apiJson('/config/alert-thresholds', { method: 'POST', body: JSON.stringify(thresholds.value) });
  store.showToast(res.message || '保存完成', res.code === 0 ? 'success' : 'danger');
}

onMounted(fetchServices);
</script>
