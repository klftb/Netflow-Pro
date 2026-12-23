<template>
  <div class="glass-card">
    <div class="d-flex justify-content-between align-items-center mb-3 flex-wrap gap-2">
      <div>
        <h6 class="fw-bold mb-1"><i class="fas fa-filter text-muted-custom me-2"></i>4. 全局邮件总开关与默认兜底条件</h6>
        <div class="small text-muted-custom">作为总开关与默认值使用：单条告警策略可在「告警规则与通知策略」中独立覆盖触发级别、恢复通知、通知模板与人员组（默认仅 CRITICAL）。</div>
      </div>
      <button v-if="store.isAdmin.value" class="btn btn-sm btn-primary" :disabled="saving" @click="save">
        <span v-if="saving" class="spinner-border spinner-border-sm me-1"></span>
        <i v-else class="fas fa-save me-1"></i>保存触发条件
      </button>
    </div>

    <div class="d-flex flex-column gap-3">
      <div class="p-3 rounded" style="background: var(--bg-body); border: 1px solid var(--border-color);">
        <div class="form-check form-switch mb-2">
          <input id="ecGlobalEnabled" v-model="form.enabled" class="form-check-input" type="checkbox" role="switch" />
          <label class="form-check-label fw-bold" for="ecGlobalEnabled">启用全局邮件告警投递</label>
        </div>
        <div class="form-check form-switch mb-0">
          <input id="ecResolveEnabled" v-model="form.notify_on_resolve" class="form-check-input" type="checkbox" role="switch" />
          <label class="form-check-label small" for="ecResolveEnabled">告警恢复为 RESOLVED 时发送恢复邮件（仍受下方级别过滤限制）</label>
        </div>
      </div>

      <div class="p-3 rounded" style="background: var(--bg-body); border: 1px solid var(--border-color);">
        <div class="small fw-bold text-muted-custom mb-2">触发邮件的告警级别（至少勾选 1 项）</div>
        <div class="d-flex flex-wrap gap-3">
          <label v-for="s in SEVERITIES" :key="s.val" class="d-inline-flex align-items-center gap-2" style="cursor: pointer;">
            <input v-model="form.severities" type="checkbox" class="form-check-input mt-0" :value="s.val" />
            <span class="badge" :class="s.badge">{{ s.val }}</span>
            <span class="small">{{ s.desc }}</span>
          </label>
        </div>
      </div>

      <div class="p-3 rounded" style="background: var(--bg-body); border: 1px solid var(--border-color);">
        <div class="small fw-bold text-muted-custom mb-2">限定告警类型（全不选 = 全部类型均允许发送邮件）</div>
        <div class="row g-2">
          <div v-for="rt in RULE_TYPES" :key="rt.val" class="col-md-6 col-xl-4">
            <label class="d-flex align-items-center gap-2 small" style="cursor: pointer;">
              <input v-model="form.rule_types" type="checkbox" class="form-check-input mt-0" :value="rt.val" />
              <span>{{ rt.label }}</span>
              <span class="font-monospace text-muted-custom" style="font-size: 0.72rem;">({{ rt.val }})</span>
            </label>
          </div>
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
const saving = ref(false);
const SEVERITIES = [
  { val: 'CRITICAL', badge: 'bg-danger', desc: '严重告警（推荐默认）' },
  { val: 'HIGH', badge: 'bg-warning text-dark', desc: '高危告警' },
  { val: 'MEDIUM', badge: 'bg-info text-dark', desc: '中等告警' },
  { val: 'LOW', badge: 'bg-secondary', desc: '低危提示' }
];
const RULE_TYPES = [
  { val: 'BANDWIDTH_UTILIZATION', label: '线路带宽利用率' },
  { val: 'TRAFFIC_SPIKE', label: '基线流量突增' },
  { val: 'PORT_SCAN_ATTACK', label: '端口扫描探测' },
  { val: 'HOST_SWEEP_SCAN', label: '水平扫主机扩散' },
  { val: 'EXPOSURE_HIGH_RISK', label: '违规公网暴露' },
  { val: 'EXFILTRATION_UPLOAD', label: '异常公网上传' },
  { val: 'FLOOD_OR_TUNNEL', label: '洪泛反射与 ICMP 隧道' },
  { val: 'SYSTEM_DISK_USAGE', label: '磁盘水位自监控' },
  { val: 'DEVICE_SILENCE', label: '设备断流静默' }
];

const form = ref({
  enabled: true,
  severities: ['CRITICAL'],
  rule_types: [],
  notify_on_resolve: true
});

async function load() {
  try {
    const res = await apiJson('/email-center/conditions');
    if (res.code === 0 && res.data) {
      form.value = {
        enabled: !!res.data.enabled,
        severities: Array.isArray(res.data.severities) && res.data.severities.length ? res.data.severities : ['CRITICAL'],
        rule_types: Array.isArray(res.data.rule_types) ? res.data.rule_types : [],
        notify_on_resolve: res.data.notify_on_resolve !== false
      };
    }
  } catch (e) {
    store.showToast(`加载触发条件失败: ${e.message}`, 'danger');
  }
}

async function save() {
  if (!form.value.severities.length) {
    store.showToast('请至少选择一个告警级别', 'warning');
    return;
  }
  saving.value = true;
  try {
    const res = await apiJson('/email-center/conditions', { method: 'POST', body: JSON.stringify(form.value) });
    if (res.code === 0) store.showToast(res.message || '触发条件已保存', 'success');
    else store.showToast(res.message || '保存失败', 'danger');
  } catch (e) {
    store.showToast(`保存失败: ${e.message}`, 'danger');
  } finally {
    saving.value = false;
  }
}

onMounted(load);
</script>
