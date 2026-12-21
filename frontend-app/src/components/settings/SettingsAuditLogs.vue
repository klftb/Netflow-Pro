<template>
  <div class="glass-card">
    <div class="d-flex justify-content-between align-items-center mb-3 flex-wrap gap-2">
      <div>
        <h6 class="mb-0 fw-bold"><i class="fas fa-clipboard-list text-info me-2"></i>安全操作审计日志 (Audit Logs)</h6>
        <div class="small text-muted-custom">实时留存登录成败、账号/角色与视野变更、规则调优、服务重启及配置导入导出轨迹</div>
      </div>
      <span class="badge bg-info-subtle text-info border border-info font-monospace">共 {{ totalCount.toLocaleString() }} 条</span>
    </div>

    <!-- Search Bar -->
    <div class="row g-2 align-items-end mb-3">
      <div class="col-md-2">
        <label class="form-label small fw-bold text-muted-custom mb-1">操作人 (Username)</label>
        <input v-model.trim="filters.username" type="text" class="form-control form-control-sm" placeholder="如 admin" @keyup.enter="search(1)" />
      </div>
      <div class="col-md-2">
        <label class="form-label small fw-bold text-muted-custom mb-1">操作动作 (Action)</label>
        <select v-model="filters.action" class="form-select form-select-sm" @change="search(1)">
          <option value="">全部动作</option>
          <option value="LOGIN_SUCCESS">LOGIN_SUCCESS</option>
          <option value="LOGIN_FAILED">LOGIN_FAILED</option>
          <option value="CHANGE_PASSWORD">CHANGE_PASSWORD</option>
          <option value="USER_SAVE">USER_SAVE</option>
          <option value="USER_DELETE">USER_DELETE</option>
          <option value="API_SETTINGS_SAVE">API_SETTINGS_SAVE</option>
          <option value="ALERT_RULE_SAVE">ALERT_RULE_SAVE</option>
          <option value="ALERT_RULE_DELETE">ALERT_RULE_DELETE</option>
          <option value="ALERT_STATUS_UPDATE">ALERT_STATUS_UPDATE</option>
          <option value="NOTIFY_SETTINGS_SAVE">NOTIFY_SETTINGS_SAVE</option>
          <option value="THRESHOLDS_SAVE">THRESHOLDS_SAVE</option>
          <option value="SERVICE_RESTART">SERVICE_RESTART</option>
          <option value="CONFIG_EXPORT">CONFIG_EXPORT</option>
          <option value="CONFIG_IMPORT">CONFIG_IMPORT</option>
          <option value="BILLING_PUSH">BILLING_PUSH</option>
          <option value="BILLING_SCHEDULE_SAVE">BILLING_SCHEDULE_SAVE</option>
        </select>
      </div>
      <div class="col-md-3">
        <label class="form-label small fw-bold text-muted-custom mb-1">关键词 / 目标 / IP</label>
        <input v-model.trim="filters.keyword" type="text" class="form-control form-control-sm" placeholder="关键字搜索详情或对象" @keyup.enter="search(1)" />
      </div>
      <div class="col-md-3">
        <label class="form-label small fw-bold text-muted-custom mb-1">时间起止</label>
        <div class="input-group input-group-sm">
          <input v-model="filters.start_time" type="date" class="form-control" />
          <input v-model="filters.end_time" type="date" class="form-control" />
        </div>
      </div>
      <div class="col-md-2 d-flex gap-1">
        <button class="btn btn-sm btn-primary flex-grow-1" :disabled="loading" @click="search(1)">
          <i class="fas fa-search me-1"></i>检索
        </button>
        <button class="btn btn-sm btn-outline-secondary" @click="reset">重置</button>
      </div>
    </div>

    <!-- Audit Table -->
    <div class="table-responsive">
      <table class="table table-sm table-custom table-hover mb-2">
        <thead>
          <tr>
            <th>时间 (Created At)</th>
            <th>操作人</th>
            <th>角色</th>
            <th>操作动作</th>
            <th>目标对象</th>
            <th>操作详情</th>
            <th>来源 IP</th>
            <th>状态</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="item in items" :key="item.id">
            <td class="font-monospace small">{{ formatTs(item.created_at) }}</td>
            <td class="fw-bold">{{ item.username }}</td>
            <td>
              <span class="badge" :class="item.role === 'admin' ? 'bg-danger-subtle text-danger' : 'bg-secondary-subtle text-secondary'">
                {{ item.role }}
              </span>
            </td>
            <td class="font-monospace small text-info">{{ item.action }}</td>
            <td class="font-monospace small">{{ item.target || '--' }}</td>
            <td class="small" style="max-width: 320px; word-break: break-word;">{{ item.detail || '--' }}</td>
            <td class="font-monospace small text-muted-custom">{{ item.client_ip || '--' }}</td>
            <td>
              <span class="badge" :class="item.status === 'SUCCESS' ? 'bg-success-subtle text-success border border-success' : 'bg-danger-subtle text-danger border border-danger'">
                {{ item.status }}
              </span>
            </td>
          </tr>
          <tr v-if="!loading && items.length === 0">
            <td colspan="8" class="text-center py-4 text-muted-custom">暂无匹配的审计记录</td>
          </tr>
        </tbody>
      </table>
    </div>

    <div class="d-flex justify-content-between align-items-center">
      <span class="small text-muted-custom">第 {{ page }} / {{ totalPages }} 页</span>
      <div class="btn-group btn-group-sm">
        <button class="btn btn-outline-secondary" :disabled="page <= 1" @click="search(1)">首页</button>
        <button class="btn btn-outline-secondary" :disabled="page <= 1" @click="search(page - 1)">上一页</button>
        <button class="btn btn-outline-secondary" :disabled="page >= totalPages" @click="search(page + 1)">下一页</button>
        <button class="btn btn-outline-secondary" :disabled="page >= totalPages" @click="search(totalPages)">末页</button>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, computed, onMounted } from 'vue';
import { apiJson } from '../../utils/api';
import { useAppStore } from '../../store/useAppStore';

const store = useAppStore();
const loading = ref(false);
const items = ref([]);
const totalCount = ref(0);
const page = ref(1);
const limit = 30;
const filters = ref({ username: '', action: '', keyword: '', start_time: '', end_time: '' });

const totalPages = computed(() => Math.max(1, Math.ceil(totalCount.value / limit)));

function formatTs(ts) {
  if (!ts) return '--';
  return String(ts).replace('T', ' ').substring(0, 19);
}

function reset() {
  filters.value = { username: '', action: '', keyword: '', start_time: '', end_time: '' };
  search(1);
}

async function search(p = 1) {
  page.value = p;
  loading.value = true;
  try {
    const q = new URLSearchParams({
      username: filters.value.username,
      action: filters.value.action,
      keyword: filters.value.keyword,
      start_time: filters.value.start_time ? `${filters.value.start_time} 00:00:00` : '',
      end_time: filters.value.end_time ? `${filters.value.end_time} 23:59:59` : '',
      limit: String(limit),
      offset: String((p - 1) * limit)
    });
    const res = await apiJson(`/config/audit-logs?${q.toString()}`);
    if (res.code === 0 && res.data) {
      items.value = res.data.items || [];
      totalCount.value = Number(res.data.total_count) || 0;
    } else {
      store.showToast(res.message || '加载审计日志失败', 'danger');
    }
  } catch (e) {
    if (e.message !== 'Unauthorized (401)') store.showToast(`加载异常: ${e.message}`, 'danger');
  } finally {
    loading.value = false;
  }
}

onMounted(() => search(1));
</script>
