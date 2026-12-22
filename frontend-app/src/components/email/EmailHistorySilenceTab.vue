<template>
  <div class="d-flex flex-column gap-3">
    <!-- Alert Silences Section -->
    <div class="glass-card">
      <div class="d-flex justify-content-between align-items-center mb-3 flex-wrap gap-2">
        <div>
          <h6 class="fw-bold mb-1"><i class="fas fa-bell-slash text-warning me-2"></i>6A. 告警静默规则（维护窗口避免重复通知）</h6>
          <div class="small text-muted-custom">在静默时间段内匹配的告警仍会记录事件，但不会重复发送告警邮件（发送历史记为 SUPPRESSED）。</div>
        </div>
        <button v-if="store.isAdmin.value" class="btn btn-sm btn-primary" @click="openNewSilence">
          <i class="fas fa-plus me-1"></i>新增静默
        </button>
      </div>

      <div v-if="editing" class="p-3 mb-3 rounded" style="background: var(--bg-body); border: 1px solid var(--border-color);">
        <div class="row g-2">
          <div class="col-md-4">
            <label class="form-label small fw-bold text-muted-custom">静默名称 *</label>
            <input v-model.trim="editing.name" type="text" class="form-control form-control-sm" placeholder="如: 核心防火墙升级维护" />
          </div>
          <div class="col-md-4">
            <label class="form-label small fw-bold text-muted-custom">限定规则类型（空=全部）</label>
            <select v-model="editing.rule_type" class="form-select form-select-sm">
              <option value="">全部类型</option>
              <option value="BANDWIDTH_UTILIZATION">BANDWIDTH_UTILIZATION</option>
              <option value="TRAFFIC_SPIKE">TRAFFIC_SPIKE</option>
              <option value="PORT_SCAN_ATTACK">PORT_SCAN_ATTACK</option>
              <option value="HOST_SWEEP_SCAN">HOST_SWEEP_SCAN</option>
              <option value="EXPOSURE_HIGH_RISK">EXPOSURE_HIGH_RISK</option>
              <option value="EXFILTRATION_UPLOAD">EXFILTRATION_UPLOAD</option>
              <option value="FLOOD_OR_TUNNEL">FLOOD_OR_TUNNEL</option>
              <option value="SYSTEM_DISK_USAGE">SYSTEM_DISK_USAGE</option>
              <option value="DEVICE_SILENCE">DEVICE_SILENCE</option>
            </select>
          </div>
          <div class="col-md-4">
            <label class="form-label small fw-bold text-muted-custom">限定级别（空=全部）</label>
            <select v-model="editing.severity" class="form-select form-select-sm">
              <option value="">全部级别</option>
              <option value="CRITICAL">CRITICAL</option>
              <option value="HIGH">HIGH</option>
              <option value="MEDIUM">MEDIUM</option>
              <option value="LOW">LOW</option>
            </select>
          </div>
          <div class="col-md-3">
            <label class="form-label small fw-bold text-muted-custom">设备 IP（可选）</label>
            <input v-model.trim="editing.exporter_ip" type="text" class="form-control form-control-sm font-monospace" placeholder="如: 198.51.100.1" />
          </div>
          <div class="col-md-3">
            <label class="form-label small fw-bold text-muted-custom">告警源 IP/CIDR（可选）</label>
            <input v-model.trim="editing.source_cidr" type="text" class="form-control form-control-sm font-monospace" placeholder="如: 10.0.1.0/24" />
          </div>
          <div class="col-md-3">
            <label class="form-label small fw-bold text-muted-custom">开始时间 *</label>
            <input v-model="editing.starts_at" type="datetime-local" class="form-control form-control-sm font-monospace" />
          </div>
          <div class="col-md-3">
            <label class="form-label small fw-bold text-muted-custom">结束时间 *</label>
            <input v-model="editing.ends_at" type="datetime-local" class="form-control form-control-sm font-monospace" />
          </div>
          <div class="col-12 d-flex justify-content-between align-items-center flex-wrap gap-2">
            <div class="d-flex align-items-center gap-1">
              <span class="small text-muted-custom me-1">快捷时长:</span>
              <button v-for="d in [1, 4, 24, 168]" :key="d" type="button" class="btn btn-xs btn-outline-info" @click="setQuickDuration(d)">
                {{ d < 24 ? `${d}h` : `${d / 24}d` }}
              </button>
            </div>
            <div class="d-flex gap-2">
              <button class="btn btn-sm btn-outline-secondary" @click="editing = null">取消</button>
              <button class="btn btn-sm btn-success" @click="saveSilence">保存静默</button>
            </div>
          </div>
        </div>
      </div>

      <div class="table-responsive">
        <table class="table table-sm table-custom mb-0">
          <thead>
            <tr>
              <th>静默名称</th>
              <th>匹配范围</th>
              <th>生效窗口</th>
              <th>创建人</th>
              <th>状态</th>
              <th v-if="store.isAdmin.value" class="text-end">操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="s in silences" :key="s.id">
              <td class="fw-bold">{{ s.name }}</td>
              <td class="small font-monospace">
                {{ s.rule_type || '全部类型' }} · {{ s.severity || '全部级别' }}
                <span v-if="s.exporter_ip"> · 设备 {{ s.exporter_ip }}</span>
                <span v-if="s.source_cidr"> · 源 {{ s.source_cidr }}</span>
              </td>
              <td class="small font-monospace">{{ s.starts_at }} ~ {{ s.ends_at }}</td>
              <td class="small">{{ s.created_by || '--' }}</td>
              <td>
                <span class="badge" :class="silenceBadge(s).cls">{{ silenceBadge(s).label }}</span>
              </td>
              <td v-if="store.isAdmin.value" class="text-end">
                <button class="btn btn-xs btn-outline-danger" title="删除静默" @click="deleteSilence(s.id)"><i class="fas fa-trash-alt"></i></button>
              </td>
            </tr>
            <tr v-if="silences.length === 0">
              <td colspan="6" class="text-center py-3 text-muted-custom">暂无静默规则</td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <!-- Email Send History Section -->
    <div class="glass-card">
      <div class="d-flex justify-content-between align-items-center mb-3 flex-wrap gap-2">
        <div>
          <h6 class="fw-bold mb-1"><i class="fas fa-history text-info me-2"></i>6B. 邮件发送历史记录（保留 90 天）</h6>
        </div>
        <div class="d-flex gap-2 flex-wrap">
          <select v-model="statusFilter" class="form-select form-select-sm" style="width: 140px;" @change="loadLogs">
            <option value="ALL">全部状态</option>
            <option value="SENT">已发送 (SENT)</option>
            <option value="FAILED">失败 (FAILED)</option>
            <option value="SUPPRESSED">静默拦截</option>
            <option value="SKIPPED">跳过 (SKIPPED)</option>
          </select>
          <input v-model.trim="keyword" type="text" class="form-control form-control-sm" style="width: 200px;" placeholder="搜索标题/收件人/错误..." @keyup.enter="loadLogs" />
          <button class="btn btn-sm btn-outline-info" @click="loadLogs"><i class="fas fa-sync-alt me-1"></i>刷新</button>
        </div>
      </div>

      <div class="table-responsive">
        <table class="table table-sm table-custom mb-0">
          <thead>
            <tr>
              <th>时间</th>
              <th>事件</th>
              <th>级别</th>
              <th>人员组 / 收件人</th>
              <th>邮件标题</th>
              <th>状态</th>
              <th class="text-end">耗时</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="l in logs" :key="l.id">
              <td class="font-monospace small text-nowrap">{{ l.created_at }}</td>
              <td class="small">{{ l.event_kind }}</td>
              <td><span class="badge" :class="l.severity === 'CRITICAL' ? 'bg-danger' : (l.severity === 'HIGH' ? 'bg-warning text-dark' : 'bg-secondary')">{{ l.severity }}</span></td>
              <td class="small" style="max-width: 240px; word-break: break-all;">
                <div v-if="l.group_names" class="fw-semibold">{{ l.group_names }}</div>
                <div class="font-monospace text-muted-custom" style="font-size: 0.74rem;">{{ l.recipients || '--' }}</div>
              </td>
              <td class="small" style="max-width: 300px;">
                <div>{{ l.subject }}</div>
                <div v-if="l.error_msg" class="text-danger" style="font-size: 0.74rem;">{{ l.error_msg }}</div>
              </td>
              <td>
                <span class="badge" :class="logStatusBadge(l.status)">{{ l.status }}</span>
              </td>
              <td class="text-end font-monospace small text-nowrap">{{ l.duration_ms }} ms</td>
            </tr>
            <tr v-if="logs.length === 0">
              <td colspan="7" class="text-center py-4 text-muted-custom">暂无邮件发送记录</td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, onMounted } from 'vue';
import { apiJson } from '../../utils/api';
import { useAppStore } from '../../store/useAppStore';

const store = useAppStore();
const silences = ref([]);
const logs = ref([]);
const editing = ref(null);
const statusFilter = ref('ALL');
const keyword = ref('');

function toLocalInputStr(d) {
  const pad = (n) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

function openNewSilence() {
  const now = new Date();
  const end = new Date(now.getTime() + 3600 * 1000);
  editing.value = {
    id: '',
    name: '',
    rule_type: '',
    exporter_ip: '',
    source_cidr: '',
    severity: '',
    starts_at: toLocalInputStr(now),
    ends_at: toLocalInputStr(end),
    enabled: true,
    note: ''
  };
}

function setQuickDuration(hours) {
  if (!editing.value) return;
  const now = new Date();
  editing.value.starts_at = toLocalInputStr(now);
  editing.value.ends_at = toLocalInputStr(new Date(now.getTime() + hours * 3600 * 1000));
}

function silenceBadge(s) {
  if (!s.enabled) return { label: '已禁用', cls: 'bg-secondary-subtle text-secondary' };
  const now = Date.now();
  const st = new Date(String(s.starts_at).replace(' ', 'T')).getTime();
  const et = new Date(String(s.ends_at).replace(' ', 'T')).getTime();
  if (now >= st && now <= et) return { label: '静默生效中', cls: 'bg-warning text-dark' };
  if (now < st) return { label: '待生效', cls: 'bg-info-subtle text-info' };
  return { label: '已过期', cls: 'bg-secondary-subtle text-secondary' };
}

function logStatusBadge(st) {
  if (st === 'SENT') return 'bg-success';
  if (st === 'FAILED') return 'bg-danger';
  if (st === 'SUPPRESSED') return 'bg-warning text-dark';
  return 'bg-secondary';
}

async function loadSilences() {
  try {
    const res = await apiJson('/email-center/silences');
    if (res.code === 0) silences.value = res.data || [];
  } catch (e) {
    store.showToast(`加载静默规则失败: ${e.message}`, 'danger');
  }
}

async function loadLogs() {
  try {
    const qs = new URLSearchParams({ status: statusFilter.value, q: keyword.value, limit: '100' });
    const res = await apiJson(`/email-center/logs?${qs.toString()}`);
    if (res.code === 0) logs.value = res.data || [];
  } catch (e) {
    store.showToast(`加载发送历史失败: ${e.message}`, 'danger');
  }
}

async function saveSilence() {
  if (!editing.value?.name) {
    store.showToast('请输入静默规则名称', 'warning');
    return;
  }
  try {
    const res = await apiJson('/email-center/silences', { method: 'POST', body: JSON.stringify(editing.value) });
    if (res.code === 0) {
      editing.value = null;
      store.showToast('静默规则已保存', 'success');
      loadSilences();
    } else {
      store.showToast(res.message || '保存失败', 'danger');
    }
  } catch (e) {
    store.showToast(`保存失败: ${e.message}`, 'danger');
  }
}

async function deleteSilence(id) {
  if (!confirm('确认删除该静默规则吗？')) return;
  try {
    const res = await apiJson(`/email-center/silences/${encodeURIComponent(id)}`, { method: 'DELETE' });
    if (res.code === 0) {
      store.showToast('静默规则已删除', 'success');
      loadSilences();
    } else {
      store.showToast(res.message || '删除失败', 'danger');
    }
  } catch (e) {
    store.showToast(`删除失败: ${e.message}`, 'danger');
  }
}

onMounted(() => {
  loadSilences();
  loadLogs();
});
</script>
