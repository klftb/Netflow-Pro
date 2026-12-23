<template>
  <div class="glass-card">
    <div class="d-flex justify-content-between align-items-center mb-3 flex-wrap gap-2">
      <div>
        <h6 class="fw-bold mb-1"><i class="fas fa-file-code text-muted-custom me-2"></i>1. 告警通知模板（支持自定义标题与内容变量）</h6>
        <div class="small text-muted-custom">点击变量标签可直接插入光标位置；所有变量经安全转义渲染，防 XSS 注入。</div>
      </div>
      <button v-if="store.isAdmin.value" class="btn btn-sm btn-primary" @click="openNew">
        <i class="fas fa-plus me-1"></i>新建模板
      </button>
    </div>

    <div v-if="editing" class="p-3 mb-3 rounded" style="background: var(--bg-body); border: 1px solid var(--border-color);">
      <div class="row g-2">
        <div class="col-md-4">
          <label class="form-label small fw-bold text-muted-custom">模板名称 *</label>
          <input v-model.trim="editing.name" type="text" class="form-control form-control-sm" />
        </div>
        <div class="col-md-3">
          <label class="form-label small fw-bold text-muted-custom">适用事件</label>
          <select v-model="editing.event_kind" class="form-select form-select-sm">
            <option value="TRIGGER">告警触发 (TRIGGER)</option>
            <option value="RECOVERY">告警恢复 (RECOVERY)</option>
          </select>
        </div>
        <div class="col-md-5 d-flex align-items-end gap-3 pb-1">
          <div class="form-check form-switch mb-0">
            <input id="ecTplHtml" v-model="editing.is_html" class="form-check-input" type="checkbox" />
            <label class="form-check-label small" for="ecTplHtml">HTML 模板</label>
          </div>
          <div class="form-check form-switch mb-0">
            <input id="ecTplEnabled" v-model="editing.enabled" class="form-check-input" type="checkbox" />
            <label class="form-check-label small" for="ecTplEnabled">{{ editing.enabled ? '启用' : '停用' }}</label>
          </div>
        </div>

        <div class="col-12">
          <div class="small text-muted-custom mb-1">点击插入动态变量（先点击目标输入框）：</div>
          <div class="d-flex flex-wrap gap-1">
            <button
              v-for="v in VARIABLES"
              :key="v.key"
              type="button"
              class="btn btn-xs btn-outline-info font-monospace"
              :title="v.desc"
              @click="insertVar(v.key)"
            >{{ v.key }} <span class="text-muted-custom" style="font-family: inherit;">{{ v.desc }}</span></button>
          </div>
        </div>

        <div class="col-12">
          <label class="form-label small fw-bold text-muted-custom">邮件标题模板 *</label>
          <input
            v-model="editing.subject_tpl"
            type="text"
            class="form-control form-control-sm font-monospace"
            @focus="activeField = 'subject_tpl'"
          />
        </div>
        <div class="col-12">
          <label class="form-label small fw-bold text-muted-custom">邮件正文模板 *</label>
          <textarea
            v-model="editing.body_tpl"
            rows="9"
            class="form-control form-control-sm font-monospace"
            @focus="activeField = 'body_tpl'"
          ></textarea>
        </div>
        <div class="col-12 d-flex justify-content-end gap-2 mt-2">
          <button class="btn btn-sm btn-outline-info" @click="preview">
            <i class="fas fa-eye me-1"></i>实时预览
          </button>
          <button class="btn btn-sm btn-outline-secondary" @click="editing = null; previewData = null">取消</button>
          <button class="btn btn-sm btn-success" @click="save">保存模板</button>
        </div>
      </div>

      <div v-if="previewData" class="mt-3 p-2 rounded" style="border: 1px solid var(--border-color); background: var(--bg-card);">
        <div class="small fw-bold text-muted-custom mb-1">预览标题：</div>
        <div class="fw-bold mb-2">{{ previewData.subject }}</div>
        <div class="small fw-bold text-muted-custom mb-1">预览正文：</div>
        <iframe
          :srcdoc="previewData.body_html"
          sandbox=""
          style="width: 100%; height: 280px; border: 1px solid var(--border-color); border-radius: 6px; background: #ffffff;"
        ></iframe>
      </div>
    </div>

    <div class="table-responsive">
      <table class="table table-sm table-custom mb-0">
        <thead>
          <tr>
            <th>模板名称</th>
            <th>类型</th>
            <th>格式</th>
            <th>标题模板</th>
            <th>状态</th>
            <th v-if="store.isAdmin.value" class="text-end">操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="t in templates" :key="t.id" :class="{ 'opacity-75': !t.enabled }">
            <td class="fw-bold">{{ t.name }}</td>
            <td><span class="badge" :class="t.event_kind === 'RECOVERY' ? 'bg-success-subtle text-success' : 'bg-danger-subtle text-danger'">{{ t.event_kind }}</span></td>
            <td class="small">{{ t.is_html ? 'HTML' : '纯文本' }}</td>
            <td class="font-monospace small" style="max-width: 340px;">{{ t.subject_tpl }}</td>
            <td><span class="badge" :class="t.enabled ? 'bg-success-subtle text-success' : 'bg-secondary-subtle text-secondary'">{{ t.enabled ? '启用' : '停用' }}</span></td>
            <td v-if="store.isAdmin.value" class="text-end">
              <div class="d-flex justify-content-end gap-1">
                <button class="btn btn-xs btn-outline-warning" title="编辑" @click="editing = { ...t }; previewData = null"><i class="fas fa-edit"></i></button>
                <button
                  class="btn btn-xs btn-outline-danger"
                  :disabled="String(t.id || '').startsWith('builtin-')"
                  :title="String(t.id || '').startsWith('builtin-') ? '内置模板不可删除，可编辑或停用' : '删除模板'"
                  @click="remove(t.id)"
                ><i class="fas fa-trash-alt"></i></button>
              </div>
            </td>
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
const templates = ref([]);
const editing = ref(null);
const previewData = ref(null);
const activeField = ref('body_tpl');

const VARIABLES = [
  { key: '{{.Title}}', desc: '标题' },
  { key: '{{.Severity}}', desc: '级别' },
  { key: '{{.Status}}', desc: '状态' },
  { key: '{{.RuleName}}', desc: '规则名' },
  { key: '{{.RuleType}}', desc: '规则类型' },
  { key: '{{.Source}}', desc: '源/目标IP' },
  { key: '{{.DeviceName}}', desc: '设备名' },
  { key: '{{.IfName}}', desc: '接口名' },
  { key: '{{.MetricValue}}', desc: '当前值' },
  { key: '{{.ThresholdValue}}', desc: '阈值' },
  { key: '{{.Unit}}', desc: '单位' },
  { key: '{{.Description}}', desc: '详情' },
  { key: '{{.LastSeen}}', desc: '时间' },
  { key: '{{.HitCount}}', desc: '命中次数' },
  { key: '{{.TopInternalIPs}}', desc: 'Top内网IP' },
  { key: '{{.DetailsHTML}}', desc: '明细表HTML' },
  { key: '{{.DeepLink}}', desc: '排障链接' },
  { key: '{{.DeepLinkHTML}}', desc: '排障按钮HTML' }
];

async function load() {
  try {
    const res = await apiJson('/email-center/templates');
    if (res.code === 0) templates.value = res.data || [];
  } catch (e) {
    store.showToast(`加载模板失败: ${e.message}`, 'danger');
  }
}

function openNew() {
  editing.value = {
    id: '',
    name: '',
    event_kind: 'TRIGGER',
    subject_tpl: '[{{.Severity}}] {{.Title}}',
    body_tpl: '<h3>{{.Title}}</h3>\n<p>级别: {{.Severity}} | 策略: {{.RuleName}}</p>\n<p>{{.Description}}</p>\n{{.DetailsHTML}}\n{{.DeepLinkHTML}}',
    is_html: true,
    enabled: true,
    description: ''
  };
  previewData.value = null;
}

function insertVar(token) {
  if (!editing.value) return;
  editing.value[activeField.value] = (editing.value[activeField.value] || '') + token;
}

async function preview() {
  try {
    const res = await apiJson('/email-center/templates/preview', { method: 'POST', body: JSON.stringify(editing.value) });
    if (res.code === 0 && res.data) previewData.value = res.data;
  } catch (e) {
    store.showToast(`预览失败: ${e.message}`, 'danger');
  }
}

async function save() {
  try {
    const res = await apiJson('/email-center/templates', { method: 'POST', body: JSON.stringify(editing.value) });
    if (res.code === 0) {
      editing.value = null;
      previewData.value = null;
      store.showToast('模板已保存', 'success');
      load();
    } else {
      store.showToast(res.message || '保存失败', 'danger');
    }
  } catch (e) {
    store.showToast(`保存失败: ${e.message}`, 'danger');
  }
}

async function remove(id) {
  if (!confirm('确认删除该邮件模板吗？')) return;
  try {
    const res = await apiJson(`/email-center/templates/${encodeURIComponent(id)}`, { method: 'DELETE' });
    if (res.code === 0) {
      store.showToast('模板已删除', 'success');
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
