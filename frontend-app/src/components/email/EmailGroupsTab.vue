<template>
  <div class="glass-card">
    <div class="d-flex justify-content-between align-items-center mb-3 flex-wrap gap-2">
      <div>
        <h6 class="fw-bold mb-1"><i class="fas fa-users text-muted-custom me-2"></i>2. 告警通知人员组</h6>
        <div class="small text-muted-custom">按值班组/部门管理收件人邮箱，可单独限定本组接收级别（不选则继承全局触发条件）。</div>
      </div>
      <button v-if="store.isAdmin.value" class="btn btn-sm btn-primary" @click="openNew">
        <i class="fas fa-plus me-1"></i>新增人员组
      </button>
    </div>

    <div v-if="editing" class="p-3 mb-3 rounded" style="background: var(--bg-body); border: 1px solid var(--border-color);">
      <div class="row g-2">
        <div class="col-md-4">
          <label class="form-label small fw-bold text-muted-custom">人员组名称 *</label>
          <input v-model.trim="editing.name" type="text" class="form-control form-control-sm" placeholder="如: 核心网值班组" />
        </div>
        <div class="col-md-8">
          <label class="form-label small fw-bold text-muted-custom">备注说明</label>
          <input v-model.trim="editing.description" type="text" class="form-control form-control-sm" placeholder="职责范围说明" />
        </div>
        <div class="col-12">
          <label class="form-label small fw-bold text-muted-custom">成员邮箱列表（支持逗号、分号或换行分隔）*</label>
          <textarea v-model="editing.recipients" rows="2" class="form-control form-control-sm font-monospace" placeholder="ops1@example.com, ops2@example.com"></textarea>
        </div>
        <div class="col-12">
          <div class="small fw-bold text-muted-custom mb-1">本组接收级别（留空 = 继承全局条件）</div>
          <div class="d-flex flex-wrap gap-3">
            <label v-for="sv in ['CRITICAL', 'HIGH', 'MEDIUM', 'LOW']" :key="sv" class="d-inline-flex align-items-center gap-1 small" style="cursor: pointer;">
              <input v-model="editing.severities" type="checkbox" class="form-check-input mt-0" :value="sv" />
              <span>{{ sv }}</span>
            </label>
          </div>
        </div>
        <div class="col-12 d-flex justify-content-between align-items-center mt-2">
          <div class="form-check form-switch mb-0">
            <input id="ecGrpEnabled" v-model="editing.enabled" class="form-check-input" type="checkbox" />
            <label class="form-check-label small" for="ecGrpEnabled">{{ editing.enabled ? '启用' : '停用' }}</label>
          </div>
          <div class="d-flex gap-2">
            <button class="btn btn-sm btn-outline-secondary" @click="editing = null">取消</button>
            <button class="btn btn-sm btn-success" @click="save">保存人员组</button>
          </div>
        </div>
      </div>
    </div>

    <div class="table-responsive">
      <table class="table table-sm table-custom mb-0">
        <thead>
          <tr>
            <th>组名</th>
            <th>成员邮箱</th>
            <th>接收级别</th>
            <th>状态</th>
            <th v-if="store.isAdmin.value" class="text-end">操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="g in groups" :key="g.id" :class="{ 'opacity-75': !g.enabled }">
            <td class="fw-bold">
              {{ g.name }}
              <div v-if="g.description" class="small fw-normal text-muted-custom">{{ g.description }}</div>
            </td>
            <td class="font-monospace small" style="max-width: 360px; word-break: break-all;">{{ g.recipients }}</td>
            <td class="small">
              <span v-if="!g.severities || !g.severities.length" class="badge bg-secondary-subtle text-secondary">继承全局</span>
              <span v-for="s in g.severities" :key="s" class="badge bg-info-subtle text-info me-1">{{ s }}</span>
            </td>
            <td>
              <span class="badge" :class="g.enabled ? 'bg-success-subtle text-success' : 'bg-secondary-subtle text-secondary'">
                {{ g.enabled ? '启用' : '停用' }}
              </span>
            </td>
            <td v-if="store.isAdmin.value" class="text-end">
              <div class="d-flex justify-content-end gap-1">
                <button class="btn btn-xs btn-outline-warning" title="编辑" @click="editRow(g)"><i class="fas fa-edit"></i></button>
                <button class="btn btn-xs btn-outline-danger" title="删除" @click="remove(g.id)"><i class="fas fa-trash-alt"></i></button>
              </div>
            </td>
          </tr>
          <tr v-if="groups.length === 0">
            <td colspan="5" class="text-center py-4 text-muted-custom">暂无通知人员组，请点击右上角新增</td>
          </tr>
        </tbody>
      </table>
    </div>
  </div>
</template>

<script setup>
import { ref, onMounted } from 'vue';
import { apiJson } from '../../utils/api';
import { useAppStore } from '../../store/useAppStore';

const store = useAppStore();
const groups = ref([]);
const editing = ref(null);

async function load() {
  try {
    const res = await apiJson('/email-center/groups');
    if (res.code === 0) groups.value = res.data || [];
  } catch (e) {
    store.showToast(`加载人员组失败: ${e.message}`, 'danger');
  }
}

function openNew() {
  editing.value = { id: '', name: '', recipients: '', severities: [], enabled: true, description: '' };
}

function editRow(g) {
  editing.value = { ...g, severities: [...(g.severities || [])] };
}

async function save() {
  if (!editing.value?.name || !editing.value?.recipients) {
    store.showToast('请填写人员组名称和邮箱地址', 'warning');
    return;
  }
  try {
    const res = await apiJson('/email-center/groups', { method: 'POST', body: JSON.stringify(editing.value) });
    if (res.code === 0) {
      editing.value = null;
      store.showToast('人员组已保存', 'success');
      load();
    } else {
      store.showToast(res.message || '保存失败', 'danger');
    }
  } catch (e) {
    store.showToast(`保存失败: ${e.message}`, 'danger');
  }
}

async function remove(id) {
  if (!confirm('确认删除该通知人员组吗？')) return;
  try {
    const res = await apiJson(`/email-center/groups/${encodeURIComponent(id)}`, { method: 'DELETE' });
    if (res.code === 0) {
      store.showToast('人员组已删除', 'success');
      load();
    } else {
      store.showToast(res.message || '删除失败', 'danger');
    }
  } catch (e) {
    store.showToast(`删除失败: ${e.message}`, 'danger');
  }
}

onMounted(load);
</script>
