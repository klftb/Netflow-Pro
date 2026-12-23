<template>
  <div class="d-flex flex-column gap-3">
    <!-- Dedicated Page Header Bar -->
    <div class="glass-card py-2 px-3 d-flex justify-content-between align-items-center flex-wrap gap-2">
      <div class="d-flex align-items-center gap-3 flex-wrap">
        <button type="button" class="btn btn-sm btn-outline-secondary text-nowrap" @click="$emit('cancel')">
          <i class="fas fa-arrow-left me-1"></i>返回策略列表
        </button>
        <div>
          <div class="d-flex align-items-center gap-2 flex-wrap">
            <h6 class="mb-0 fw-bold">{{ isNew ? '新建告警策略' : '编辑告警策略' }}</h6>
            <span class="badge bg-secondary-subtle text-secondary font-monospace">{{ form.rule_type }}</span>
          </div>
          <div class="small text-muted-custom">{{ isNew ? '配置告警检测条件、作用设备范围与邮件发送条件' : (form.name || form.id) }}</div>
        </div>
      </div>
      <div class="d-flex align-items-center gap-3 flex-wrap">
        <div class="form-check form-switch mb-0">
          <input id="pageRuleEnabled" v-model="form.enabled" class="form-check-input" type="checkbox" />
          <label class="form-check-label small fw-semibold text-nowrap" for="pageRuleEnabled">
            {{ form.enabled ? '策略已启用' : '策略已关闭' }}
          </label>
        </div>
        <button type="button" class="btn btn-sm btn-outline-secondary" @click="$emit('cancel')">取消</button>
        <button type="button" class="btn btn-sm btn-primary fw-semibold" :disabled="saving" @click="submit">
          <span v-if="saving" class="spinner-border spinner-border-sm me-1"></span>
          <i v-else class="fas fa-save me-1"></i>保存告警策略
        </button>
      </div>
    </div>

    <!-- Full-width 2-Column Strategy Workspace -->
    <div class="row g-3 align-items-start">
      <!-- Left: Detection Conditions & Device Scope -->
      <div class="col-xl-7 d-flex flex-column gap-3">
        <div class="glass-card">
          <h6 class="fw-bold mb-3"><i class="fas fa-sliders-h text-muted-custom me-2"></i>1. 基本信息与告警检测条件</h6>
          <div class="row g-3">
            <div class="col-md-6">
              <label class="form-label small fw-bold text-muted-custom">策略名称 *</label>
              <input v-model.trim="form.name" type="text" class="form-control form-control-sm" placeholder="如: 核心出口线路带宽利用率告警" />
            </div>
            <div class="col-md-6">
              <label class="form-label small fw-bold text-muted-custom">检测模型</label>
              <select v-model="form.rule_type" class="form-select form-select-sm" @change="onRuleTypeChange">
                <option value="BANDWIDTH_UTILIZATION">线路带宽利用率 (%)</option>
                <option value="TRAFFIC_SPIKE">基线突增倍率 (Multiplier)</option>
                <option value="PORT_SCAN_ATTACK">端口扫描横向探测 (Ports)</option>
                <option value="HOST_SWEEP_SCAN">水平扫主机 / 慢速横向扩散 (Hosts)</option>
                <option value="EXPOSURE_HIGH_RISK">违规公网暴露 / 双向高危建连 (Sources)</option>
                <option value="EXFILTRATION_UPLOAD">异常公网上传 / 静默外泄 (MB)</option>
                <option value="FLOOD_OR_TUNNEL">DDoS 洪泛 / 放大反射 & ICMP 隧道 (Pkts)</option>
                <option value="SYSTEM_DISK_USAGE">系统与 ClickHouse 磁盘水位 (%)</option>
                <option value="DEVICE_SILENCE">设备断流静默 (Minutes)</option>
              </select>
            </div>
            <div class="col-md-3">
              <label class="form-label small fw-bold text-muted-custom">Warning 阈值 ({{ form.metric_unit }})</label>
              <input v-model.number="form.warning_threshold" type="number" step="0.1" class="form-control form-control-sm font-monospace" />
            </div>
            <div class="col-md-3">
              <label class="form-label small fw-bold text-muted-custom">Critical 阈值 ({{ form.metric_unit }})</label>
              <input v-model.number="form.critical_threshold" type="number" step="0.1" class="form-control form-control-sm font-monospace" />
            </div>
            <div class="col-md-3">
              <label class="form-label small fw-bold text-muted-custom">连续命中次数</label>
              <input v-model.number="form.duration_checks" type="number" min="1" class="form-control form-control-sm font-monospace" />
            </div>
            <div class="col-md-3">
              <label class="form-label small fw-bold text-muted-custom">抑制冷却 (分钟)</label>
              <input v-model.number="form.cooldown_minutes" type="number" min="1" class="form-control form-control-sm font-monospace" />
            </div>
            <div class="col-12">
              <label class="form-label small fw-bold text-muted-custom">白名单 IP / CIDR（逗号分隔，排除监控机 / 备份机 / 合法服务）</label>
              <input v-model.trim="form.ignore_cidrs" type="text" class="form-control form-control-sm font-monospace" placeholder="例: 10.0.0.10,10.0.2.0/24" />
            </div>
            <div class="col-12">
              <label class="form-label small fw-bold text-muted-custom">策略说明</label>
              <textarea v-model.trim="form.description" rows="2" class="form-control form-control-sm" placeholder="说明该策略的监控意图与排查建议"></textarea>
            </div>
          </div>
        </div>

        <div class="glass-card">
          <div class="d-flex justify-content-between align-items-center mb-2 flex-wrap gap-2">
            <h6 class="mb-0 fw-bold"><i class="fas fa-server text-muted-custom me-2"></i>2. 设备 / 设备组作用范围</h6>
            <span class="small text-muted-custom">排除项优先级高于匹配项</span>
          </div>

          <div v-if="form.rule_type === 'SYSTEM_DISK_USAGE'" class="small text-muted-custom py-2">
            <i class="fas fa-info-circle me-1"></i>本机磁盘水位检测针对服务器根分区与 ClickHouse 数据目录，无需配置网络设备范围。
          </div>
          <div v-else class="d-flex flex-column gap-3">
            <!-- Explicit Match Mode Switch (Default: ALL devices) -->
            <div class="d-flex align-items-center justify-content-between flex-wrap gap-2">
              <div class="btn-group btn-group-sm" role="group" aria-label="设备匹配模式">
                <button
                  type="button"
                  class="btn"
                  :class="matchMode === 'all' ? 'btn-primary fw-semibold' : 'btn-outline-secondary'"
                  @click="setMatchMode('all')"
                >
                  全部设备（默认）
                </button>
                <button
                  type="button"
                  class="btn"
                  :class="matchMode === 'custom' ? 'btn-primary fw-semibold' : 'btn-outline-secondary'"
                  @click="setMatchMode('custom')"
                >
                  指定设备 / 设备组
                </button>
              </div>
              <span v-if="matchMode === 'all'" class="badge bg-primary-subtle text-primary">
                当前匹配：全网全部设备
              </span>
            </div>

            <div v-if="matchMode === 'all'" class="small text-muted-custom p-2 px-3 rounded" style="background: var(--bg-body); border: 1px solid var(--border-color);">
              <i class="fas fa-check-circle text-success me-1"></i>默认对全网所有已纳管设备生效；如需跳过个别设备或分组，可在下方「排除范围」中勾选。
            </div>

            <template v-else>
              <div>
                <div class="small fw-semibold text-muted-custom mb-1">匹配范围 — 设备组（类型 / 站点）</div>
                <div v-if="deviceGroupOptions.length > 0" class="d-flex flex-wrap gap-2">
                  <label v-for="grp in deviceGroupOptions" :key="`inc-${grp.value}`" class="d-inline-flex align-items-center gap-1 small px-2 py-1 rounded" style="background: var(--bg-body); border: 1px solid var(--border-color); cursor: pointer;">
                    <input type="checkbox" class="form-check-input mt-0" :value="grp.value" v-model="incGroups" />
                    <span>{{ grp.label }}</span>
                  </label>
                </div>
                <div v-else class="small text-muted-custom">暂无已纳管设备分组信息</div>
              </div>

              <div>
                <div class="small fw-semibold text-muted-custom mb-1">匹配范围 — 指定设备（与所选设备组取并集）</div>
                <div v-if="exporterList.length > 0" class="d-flex flex-wrap gap-2">
                  <label v-for="dev in exporterList" :key="`inc-ip-${dev.exporter_ip}`" class="d-inline-flex align-items-center gap-1 small px-2 py-1 rounded font-monospace" style="background: var(--bg-body); border: 1px solid var(--border-color); cursor: pointer;">
                    <input type="checkbox" class="form-check-input mt-0" :value="dev.exporter_ip" v-model="incIPs" />
                    <span>{{ dev.device_name || dev.exporter_ip }} ({{ dev.exporter_ip }})</span>
                  </label>
                </div>
                <div v-else class="small text-muted-custom">暂无已纳管设备</div>
              </div>
            </template>

            <div class="pt-3 border-top" :style="{ borderColor: 'var(--border-color)' }">
              <div class="small fw-semibold text-muted-custom mb-1">排除范围 — 排除设备组</div>
              <div v-if="deviceGroupOptions.length > 0" class="d-flex flex-wrap gap-2">
                <label v-for="grp in deviceGroupOptions" :key="`exc-${grp.value}`" class="d-inline-flex align-items-center gap-1 small px-2 py-1 rounded" style="background: var(--bg-body); border: 1px solid var(--border-color); cursor: pointer;">
                  <input type="checkbox" class="form-check-input mt-0" :value="grp.value" v-model="excGroups" />
                  <span>{{ grp.label }}</span>
                </label>
              </div>
            </div>

            <div>
              <div class="small fw-semibold text-muted-custom mb-1">排除范围 — 排除指定设备</div>
              <div v-if="exporterList.length > 0" class="d-flex flex-wrap gap-2">
                <label v-for="dev in exporterList" :key="`exc-ip-${dev.exporter_ip}`" class="d-inline-flex align-items-center gap-1 small px-2 py-1 rounded font-monospace" style="background: var(--bg-body); border: 1px solid var(--border-color); cursor: pointer;">
                  <input type="checkbox" class="form-check-input mt-0" :value="dev.exporter_ip" v-model="excIPs" />
                  <span>{{ dev.device_name || dev.exporter_ip }} ({{ dev.exporter_ip }})</span>
                </label>
              </div>
            </div>
          </div>
        </div>
      </div>

      <!-- Right: Notification Conditions, Groups & Templates -->
      <div class="col-xl-5 d-flex flex-column gap-3">
        <div class="glass-card d-flex flex-column gap-3">
          <div class="d-flex justify-content-between align-items-center flex-wrap gap-2">
            <h6 class="mb-0 fw-bold"><i class="fas fa-envelope text-muted-custom me-2"></i>3. 发送告警邮件的条件与路由</h6>
          </div>

          <div class="d-flex flex-wrap gap-4 p-2 px-3 rounded" style="background: var(--bg-body); border: 1px solid var(--border-color);">
            <div class="form-check form-switch mb-0">
              <input id="pageRuleWebhook" v-model="form.notify_enabled" class="form-check-input" type="checkbox" />
              <label class="form-check-label small fw-semibold" for="pageRuleWebhook">推送 Webhook</label>
            </div>
            <div class="form-check form-switch mb-0">
              <input id="pageRuleEmail" v-model="form.email_enabled" class="form-check-input" type="checkbox" />
              <label class="form-check-label small fw-semibold" for="pageRuleEmail">发送告警邮件</label>
            </div>
          </div>

          <div v-if="form.email_enabled" class="d-flex flex-column gap-3">
            <div>
              <label class="form-label small fw-bold text-muted-custom mb-1">触发邮件的级别（全不选 = 继承全局默认）</label>
              <div class="d-flex flex-wrap gap-3 pt-1">
                <label v-for="sv in ['CRITICAL', 'HIGH', 'MEDIUM', 'LOW']" :key="sv" class="d-inline-flex align-items-center gap-1 small" style="cursor: pointer;">
                  <input type="checkbox" class="form-check-input mt-0" :value="sv" v-model="emailSevs" />
                  <span>{{ sv }}</span>
                </label>
              </div>
            </div>

            <div>
              <label class="form-label small fw-bold text-muted-custom mb-1">告警恢复邮件</label>
              <select v-model="form.email_notify_on_resolve" class="form-select form-select-sm">
                <option value="">继承全局设置</option>
                <option value="true">恢复时发送邮件</option>
                <option value="false">恢复时不发送邮件</option>
              </select>
            </div>

            <div>
              <div class="d-flex justify-content-between align-items-center mb-1">
                <label class="form-label small fw-bold text-muted-custom mb-0">绑定通知人员组（全不选 = 继承全局匹配启用组）</label>
                <button type="button" class="btn btn-xs btn-outline-secondary" @click="$emit('open-email-center', 'groups')">管理人员组</button>
              </div>
              <div v-if="emailGroups.length > 0" class="d-flex flex-column gap-2 p-2 rounded" style="background: var(--bg-body); border: 1px solid var(--border-color);">
                <label v-for="g in emailGroups" :key="g.id" class="d-flex align-items-center justify-content-between gap-2 small mb-0" :class="{ 'text-muted-custom': !g.enabled }" style="cursor: pointer;">
                  <span class="d-inline-flex align-items-center gap-2">
                    <input type="checkbox" class="form-check-input mt-0" :value="g.id" v-model="groupIDs" />
                    <span class="fw-semibold">{{ g.name }}</span>
                    <span v-if="!g.enabled" class="badge bg-secondary-subtle text-secondary">停用</span>
                  </span>
                  <span class="font-monospace text-muted-custom" style="font-size: 0.72rem;">{{ g.recipients }}</span>
                </label>
              </div>
              <div v-else class="small text-muted-custom">暂无通知人员组，请点击右上角先创建。</div>
            </div>

            <div>
              <div class="d-flex justify-content-between align-items-center mb-1">
                <label class="form-label small fw-bold text-muted-custom mb-0">触发邮件模板</label>
                <button type="button" class="btn btn-xs btn-outline-secondary" @click="$emit('open-email-center', 'templates')">管理模板</button>
              </div>
              <select v-model="form.email_template_id" class="form-select form-select-sm">
                <option value="">（默认触发模板）</option>
                <option v-for="t in triggerTemplates" :key="t.id" :value="t.id">{{ t.name }}{{ t.enabled ? '' : ' (已停用)' }}</option>
              </select>
            </div>

            <div>
              <label class="form-label small fw-bold text-muted-custom mb-1">恢复邮件模板</label>
              <select v-model="form.email_recovery_template_id" class="form-select form-select-sm">
                <option value="">（默认恢复模板）</option>
                <option v-for="t in recoveryTemplates" :key="t.id" :value="t.id">{{ t.name }}{{ t.enabled ? '' : ' (已停用)' }}</option>
              </select>
            </div>
          </div>
          <div v-else class="small text-muted-custom py-2">
            已关闭此策略的邮件发送（触发时仍会在「实时告警事件」列表中留痕）。
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, computed, watch } from 'vue';
import { apiJson } from '../../utils/api';
import { useAppStore } from '../../store/useAppStore';

const props = defineProps({
  rule: { type: Object, required: true },
  emailGroups: { type: Array, default: () => [] },
  emailTemplates: { type: Array, default: () => [] },
  exporterList: { type: Array, default: () => [] }
});

const emit = defineEmits(['cancel', 'saved', 'open-email-center']);
const store = useAppStore();
const saving = ref(false);

const form = ref({});
const emailSevs = ref([]);
const groupIDs = ref([]);
const matchMode = ref('all');
const incGroups = ref([]);
const incIPs = ref([]);
const excGroups = ref([]);
const excIPs = ref([]);

function setMatchMode(mode) {
  matchMode.value = mode;
  if (mode === 'all') {
    incGroups.value = [];
    incIPs.value = [];
  }
}

function splitCSV(raw) {
  return String(raw || '').split(',').map((s) => s.trim()).filter(Boolean);
}

watch(
  () => props.rule,
  (r) => {
    form.value = {
      ...r,
      exporter_ip: r.exporter_ip || '',
      match_device_groups: r.match_device_groups || '',
      exclude_exporter_ips: r.exclude_exporter_ips || '',
      exclude_device_groups: r.exclude_device_groups || '',
      email_enabled: r.email_enabled !== false,
      email_severities: r.email_severities || '',
      email_notify_on_resolve: r.email_notify_on_resolve || '',
      email_group_ids: r.email_group_ids || '',
      email_template_id: r.email_template_id || '',
      email_recovery_template_id: r.email_recovery_template_id || '',
      description: r.description || ''
    };
    emailSevs.value = splitCSV(r.email_severities);
    groupIDs.value = splitCSV(r.email_group_ids);
    incGroups.value = splitCSV(r.match_device_groups);
    incIPs.value = splitCSV(r.exporter_ip);
    matchMode.value = incGroups.value.length > 0 || incIPs.value.length > 0 ? 'custom' : 'all';
    excGroups.value = splitCSV(r.exclude_device_groups);
    excIPs.value = splitCSV(r.exclude_exporter_ips);
  },
  { immediate: true }
);

const isNew = computed(() => !form.value.id);
const triggerTemplates = computed(() => props.emailTemplates.filter((t) => String(t.event_kind || 'TRIGGER').toUpperCase() === 'TRIGGER'));
const recoveryTemplates = computed(() => props.emailTemplates.filter((t) => String(t.event_kind || '').toUpperCase() === 'RECOVERY'));

const deviceGroupOptions = computed(() => {
  const typeCounts = new Map();
  const locCounts = new Map();
  for (const d of props.exporterList || []) {
    const dt = String(d.device_type || '').trim();
    if (dt) typeCounts.set(dt, (typeCounts.get(dt) || 0) + 1);
    const loc = String(d.location || '').trim();
    if (loc) locCounts.set(loc, (locCounts.get(loc) || 0) + 1);
  }
  const opts = [];
  for (const [k, n] of [...typeCounts.entries()].sort((a, b) => a[0].localeCompare(b[0]))) {
    opts.push({ value: `type:${k}`, label: `类型: ${k} (${n})` });
  }
  for (const [k, n] of [...locCounts.entries()].sort((a, b) => a[0].localeCompare(b[0]))) {
    opts.push({ value: `location:${k}`, label: `站点: ${k} (${n})` });
  }
  return opts;
});

function onRuleTypeChange() {
  const presets = {
    BANDWIDTH_UTILIZATION: { metric_unit: 'percent', warning_threshold: 70, critical_threshold: 85, direction: 'max' },
    TRAFFIC_SPIKE: { metric_unit: 'multiplier', warning_threshold: 3, critical_threshold: 5, direction: 'max' },
    PORT_SCAN_ATTACK: { metric_unit: 'ports', warning_threshold: 100, critical_threshold: 250, direction: 'outbound' },
    HOST_SWEEP_SCAN: { metric_unit: 'hosts', warning_threshold: 20, critical_threshold: 50, direction: 'outbound' },
    EXPOSURE_HIGH_RISK: { metric_unit: 'sources', warning_threshold: 1, critical_threshold: 3, direction: 'inbound' },
    EXFILTRATION_UPLOAD: { metric_unit: 'MB', warning_threshold: 1024, critical_threshold: 4096, direction: 'outbound' },
    FLOOD_OR_TUNNEL: { metric_unit: 'pkts', warning_threshold: 5000, critical_threshold: 20000, direction: 'inbound' },
    SYSTEM_DISK_USAGE: { metric_unit: 'percent', warning_threshold: 80, critical_threshold: 90, direction: 'all' },
    DEVICE_SILENCE: { metric_unit: 'minutes', warning_threshold: 5, critical_threshold: 15, direction: 'all' }
  };
  const p = presets[form.value.rule_type];
  if (p) Object.assign(form.value, p);
}

async function submit() {
  if (!String(form.value.name || '').trim()) {
    store.showToast('请输入策略名称', 'warning');
    return;
  }
  saving.value = true;
  const payload = {
    ...form.value,
    exporter_ip: matchMode.value === 'all' ? '' : incIPs.value.join(','),
    match_device_groups: matchMode.value === 'all' ? '' : incGroups.value.join(','),
    exclude_exporter_ips: excIPs.value.join(','),
    exclude_device_groups: excGroups.value.join(','),
    email_severities: emailSevs.value.join(','),
    email_group_ids: groupIDs.value.join(',')
  };
  try {
    const res = await apiJson('/alerts/rules', { method: 'POST', body: JSON.stringify(payload) });
    if (res.code === 0) {
      store.showToast(res.message || '告警策略保存成功', 'success');
      emit('saved');
    } else {
      store.showToast(res.message || '保存失败', 'danger');
    }
  } catch (e) {
    store.showToast(`保存失败: ${e.message}`, 'danger');
  } finally {
    saving.value = false;
  }
}
</script>
