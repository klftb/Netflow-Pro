<template>
  <div v-if="store.state.deviceModal.open" class="modal-backdrop-custom" @click.self="close">
    <div class="modal-panel-custom" style="max-width: 660px;">
      <div class="p-3 border-bottom d-flex justify-content-between align-items-center" :style="{ borderColor: 'var(--border-color)' }">
        <h6 class="mb-0 fw-bold">
          <i class="fas fa-server text-primary me-2"></i>
          {{ store.state.deviceModal.isNew ? '新增交换机 / 防火墙监控设备' : `编辑设备属性 (${form.exporter_ip})` }}
        </h6>
        <button type="button" class="btn-close" @click="close"></button>
      </div>

      <div class="p-3">
        <div class="row g-3">
          <div class="col-md-6">
            <label class="form-label small fw-bold text-muted-custom">设备管理 IP (Exporter IP) *</label>
            <input v-model.trim="form.exporter_ip" type="text" class="form-control form-control-sm font-monospace" :disabled="!store.state.deviceModal.isNew" placeholder="如: 10.36.0.1" />
          </div>
          <div class="col-md-6">
            <label class="form-label small fw-bold text-muted-custom">设备名称 / 主机名 (Hostname) *</label>
            <input v-model.trim="form.device_name" type="text" class="form-control form-control-sm" placeholder="如: Core-SW-01" />
          </div>
          <div class="col-md-4">
            <label class="form-label small fw-bold text-muted-custom">设备类型</label>
            <select v-model="form.device_type" class="form-select form-select-sm">
              <option value="Switch">接入/汇聚交换机 (Switch)</option>
              <option value="Core Switch">核心交换机 (Core Switch)</option>
              <option value="Router">路由器 (Router)</option>
              <option value="Firewall">防火墙 (Firewall)</option>
              <option value="Other">其他网络设备 (Other)</option>
            </select>
          </div>
          <div class="col-md-4">
            <label class="form-label small fw-bold text-muted-custom">物理机房位置</label>
            <input v-model.trim="form.location" type="text" class="form-control form-control-sm" placeholder="如: IDC-A01" />
          </div>
          <div class="col-md-4">
            <label class="form-label small fw-bold text-muted-custom">责任人 / 运维组</label>
            <input v-model.trim="form.admin" type="text" class="form-control form-control-sm" placeholder="NetOps" />
          </div>
          <div class="col-md-4">
            <label class="form-label small fw-bold text-muted-custom">SNMP 团体名</label>
            <input v-model.trim="form.snmp_community" type="text" class="form-control form-control-sm" />
          </div>
          <div class="col-md-4">
            <label class="form-label small fw-bold text-muted-custom">SNMP 版本</label>
            <select v-model="form.snmp_version" class="form-select form-select-sm">
              <option value="2c">SNMP v2c</option>
              <option value="1">SNMP v1</option>
              <option value="3">SNMP v3</option>
            </select>
          </div>
          <div class="col-md-4">
            <label class="form-label small fw-bold text-muted-custom">采样率 (1:N, 0=按报文/自动)</label>
            <input v-model.number="form.sampling_rate" type="number" min="0" class="form-control form-control-sm font-monospace" placeholder="例如 1000 或 0" />
          </div>
          <div class="col-12">
            <label class="form-label small fw-bold text-muted-custom">备注描述</label>
            <input v-model.trim="form.description" type="text" class="form-control form-control-sm" placeholder="设备用途描述" />
          </div>
        </div>
      </div>

      <div class="p-3 border-top d-flex justify-content-end gap-2" :style="{ borderColor: 'var(--border-color)' }">
        <button type="button" class="btn btn-sm btn-outline-secondary" @click="close">取消</button>
        <button type="button" class="btn btn-sm btn-primary px-3" :disabled="saving" @click="save">
          <span v-if="saving" class="spinner-border spinner-border-sm me-1"></span>
          保存设备配置
        </button>
      </div>
    </div>
  </div>
</template>

<script setup>
import { computed, ref } from 'vue';
import { apiJson } from '../utils/api';
import { useAppStore } from '../store/useAppStore';

const store = useAppStore();
const saving = ref(false);
const form = computed(() => store.state.deviceModal.form);

function close() {
  store.state.deviceModal.open = false;
}

async function save() {
  if (!form.value.exporter_ip || !form.value.device_name) {
    store.showToast('请填写设备管理 IP 和设备名称', 'warning');
    return;
  }
  saving.value = true;
  try {
    const res = await apiJson('/config/exporters', {
      method: 'POST',
      body: JSON.stringify(form.value)
    });
    if (res.code === 0) {
      store.showToast('设备属性保存成功', 'success');
      close();
      await Promise.all([store.fetchSharedCatalogs(), store.fetchDeviceOverview()]);
    } else {
      store.showToast(res.message || '保存失败', 'danger');
    }
  } catch (e) {
    store.showToast(`保存异常: ${e.message}`, 'danger');
  } finally {
    saving.value = false;
  }
}
</script>
