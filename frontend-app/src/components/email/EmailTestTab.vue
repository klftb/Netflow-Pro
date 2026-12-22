<template>
  <div class="glass-card">
    <div class="mb-3">
      <h6 class="fw-bold mb-1"><i class="fas fa-vial text-warning me-2"></i>5. 测试发送验证</h6>
      <div class="small text-muted-custom">验证 SMTP 连通性、触发级别策略、人员组邮箱及自定义模板变量渲染，结果会同步写入邮件发送历史。</div>
    </div>

    <div class="row g-3 mb-3">
      <div class="col-md-4">
        <label class="form-label small fw-bold text-muted-custom">选择通知人员组</label>
        <select v-model="form.group_id" class="form-select form-select-sm">
          <option value="">（全部匹配人员组）</option>
          <option v-for="g in groups" :key="g.id" :value="g.id">{{ g.name }} ({{ g.recipients }})</option>
        </select>
      </div>
      <div class="col-md-4">
        <label class="form-label small fw-bold text-muted-custom">或填写临时测试邮箱（优先于人员组）</label>
        <input v-model.trim="form.to" type="text" class="form-control form-control-sm font-monospace" placeholder="you@example.com" />
      </div>
      <div class="col-md-4">
        <label class="form-label small fw-bold text-muted-custom">选用模板</label>
        <select v-model="form.template_id" class="form-select form-select-sm">
          <option value="">（自动按事件类型选用启用模板）</option>
          <option v-for="t in templates" :key="t.id" :value="t.id">[{{ t.event_kind }}] {{ t.name }}</option>
        </select>
      </div>
      <div class="col-md-3">
        <label class="form-label small fw-bold text-muted-custom">模拟告警级别</label>
        <select v-model="form.severity" class="form-select form-select-sm">
          <option value="CRITICAL">CRITICAL</option>
          <option value="HIGH">HIGH</option>
          <option value="MEDIUM">MEDIUM</option>
          <option value="LOW">LOW</option>
        </select>
      </div>
      <div class="col-md-3">
        <label class="form-label small fw-bold text-muted-custom">模拟事件类型</label>
        <select v-model="form.event_kind" class="form-select form-select-sm">
          <option value="TRIGGER">告警触发 (TRIGGER)</option>
          <option value="RECOVERY">告警恢复 (RECOVERY)</option>
        </select>
      </div>
      <div class="col-md-3 d-flex align-items-end pb-1">
        <div class="form-check form-switch mb-0">
          <input id="ecForceTest" v-model="form.force_send" class="form-check-input" type="checkbox" />
          <label class="form-check-label small" for="ecForceTest">忽略级别限制强制发送</label>
        </div>
      </div>
      <div class="col-md-3 d-flex align-items-end justify-content-end">
        <button class="btn btn-sm btn-warning fw-bold text-dark w-100" :disabled="sending || !store.isAdmin.value" @click="send">
          <span v-if="sending" class="spinner-border spinner-border-sm me-1"></span>
          <i v-else class="fas fa-paper-plane me-1"></i>立即测试发送
        </button>
      </div>
    </div>

    <div v-if="result" class="p-3 rounded" style="background: var(--bg-body); border: 1px solid var(--border-color);">
      <div class="d-flex justify-content-between align-items-center mb-2 flex-wrap gap-2">
        <span class="badge" :class="result.sent ? 'bg-success' : (result.skipped ? 'bg-warning text-dark' : 'bg-danger')">
          {{ result.sent ? '发送成功' : (result.skipped ? '按规则跳过' : '发送失败') }}
        </span>
        <span class="small font-monospace text-muted-custom">收件人: {{ result.recipients }} · 耗时: {{ result.duration_ms || 0 }} ms</span>
      </div>
      <div class="small mb-2">{{ result.message }}</div>
      <div class="small text-muted-custom mb-1">实际渲染标题：<strong style="color: var(--text-main);">{{ result.subject }}</strong></div>
      <iframe
        :srcdoc="result.body_html"
        sandbox=""
        style="width: 100%; height: 280px; border: 1px solid var(--border-color); border-radius: 6px; background: #ffffff;"
      ></iframe>
    </div>
  </div>
</template>

<script setup>
import { ref, onMounted } from 'vue';
import { apiJson } from '../../utils/api';
import { useAppStore } from '../../store/useAppStore';

const store = useAppStore();
const groups = ref([]);
const templates = ref([]);
const sending = ref(false);
const result = ref(null);
const form = ref({
  group_id: '',
  to: '',
  template_id: '',
  severity: 'CRITICAL',
  event_kind: 'TRIGGER',
  force_send: false
});

async function loadOptions() {
  try {
    const [gRes, tRes] = await Promise.all([apiJson('/email-center/groups'), apiJson('/email-center/templates')]);
    if (gRes.code === 0) groups.value = gRes.data || [];
    if (tRes.code === 0) templates.value = tRes.data || [];
  } catch {
    // ignore
  }
}

async function send() {
  sending.value = true;
  result.value = null;
  try {
    const res = await apiJson('/email-center/test', { method: 'POST', body: JSON.stringify(form.value) });
    if (res.data) result.value = res.data;
    if (res.code === 0) store.showToast(res.message || '测试完成', res.data?.sent ? 'success' : 'warning');
    else store.showToast(res.message || '测试失败', 'danger');
  } catch (e) {
    store.showToast(`请求失败: ${e.message}`, 'danger');
  } finally {
    sending.value = false;
  }
}

onMounted(loadOptions);
</script>
