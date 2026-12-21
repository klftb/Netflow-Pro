<template>
  <div class="row g-3">
    <!-- App Protocol Mappings -->
    <div class="col-lg-7">
      <div class="glass-card h-100">
        <div class="d-flex justify-content-between align-items-center mb-3 flex-wrap gap-2">
          <div>
            <h6 class="mb-0 fw-bold"><i class="fas fa-cubes text-info me-2"></i>自定义 L4/L7 应用端口识别映射</h6>
            <div class="small text-muted-custom">新增或修改后即时生效于全景分析会话过滤与协议分类</div>
          </div>
          <input v-model.trim="appSearch" type="text" class="form-control form-control-sm" style="width: 180px;" placeholder="过滤应用/端口..." />
        </div>

        <div class="row g-2 mb-3 align-items-end">
          <div class="col-3">
            <label class="form-label small text-muted-custom mb-1">协议</label>
            <select v-model.number="newApp.proto" class="form-select form-select-sm">
              <option :value="6">TCP (6)</option>
              <option :value="17">UDP (17)</option>
            </select>
          </div>
          <div class="col-3">
            <label class="form-label small text-muted-custom mb-1">端口</label>
            <input v-model.number="newApp.port" type="number" min="1" max="65535" class="form-control form-control-sm font-monospace" placeholder="端口" />
          </div>
          <div class="col-3">
            <label class="form-label small text-muted-custom mb-1">应用名称</label>
            <input v-model.trim="newApp.app_name" type="text" class="form-control form-control-sm" placeholder="如 NFS" />
          </div>
          <div class="col-3 d-flex gap-1">
            <button class="btn btn-sm btn-primary w-100" @click="saveApp">保存映射</button>
          </div>
        </div>

        <div class="table-responsive" style="max-height: 420px;">
          <table class="table table-sm table-custom table-hover mb-0">
            <thead>
              <tr>
                <th>协议</th>
                <th>端口</th>
                <th>应用名</th>
                <th>分类</th>
                <th class="text-end">操作</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="m in filteredApps" :key="`${m.proto}_${m.port}`">
                <td class="font-monospace">{{ getProtoName(m.proto) }}</td>
                <td class="font-monospace fw-bold text-info">{{ m.port }}</td>
                <td class="fw-bold">{{ m.app_name }}</td>
                <td class="small text-muted-custom">{{ m.category || 'Custom' }}</td>
                <td class="text-end">
                  <button class="btn btn-xs btn-outline-danger" @click="deleteApp(m.proto, m.port)">
                    <i class="fas fa-trash-alt"></i>
                  </button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>
    </div>

    <!-- Exporter Management & SNMP Quick Actions -->
    <div class="col-lg-5">
      <div class="glass-card h-100">
        <div class="d-flex justify-content-between align-items-center mb-3">
          <h6 class="mb-0 fw-bold"><i class="fas fa-hdd text-warning me-2"></i>监控导出器与 SNMP 扫描</h6>
          <button class="btn btn-sm btn-primary" @click="store.openDeviceEditModal(null)">
            <i class="fas fa-plus me-1"></i>添加设备
          </button>
        </div>

        <div class="table-responsive" style="max-height: 460px;">
          <table class="table table-sm table-custom mb-0">
            <thead>
              <tr>
                <th>设备</th>
                <th>类型 / 采样率</th>
                <th class="text-end">端口维护</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="exp in store.state.exporterList" :key="exp.exporter_ip">
                <td>
                  <div class="fw-bold">{{ exp.device_name || exp.exporter_ip }}</div>
                  <div class="small font-monospace text-muted-custom">{{ exp.exporter_ip }}</div>
                </td>
                <td class="small">
                  <div>{{ exp.device_type || 'Switch' }}</div>
                  <div class="text-muted-custom font-monospace">1:{{ exp.sampling_rate || 0 }}</div>
                </td>
                <td class="text-end">
                  <div class="d-flex justify-content-end gap-1">
                    <button class="btn btn-xs btn-outline-info" title="SNMP 扫描设备接口" @click="walkSnmp(exp)">SNMP扫接口</button>
                    <button class="btn btn-xs btn-outline-warning" title="编辑" @click="store.openDeviceEditModal(exp)"><i class="fas fa-edit"></i></button>
                  </div>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, computed } from 'vue';
import { apiJson, getProtoName } from '../../utils/api';
import { useAppStore } from '../../store/useAppStore';

const store = useAppStore();
const appSearch = ref('');
const newApp = ref({ proto: 6, port: null, app_name: '', category: 'Custom' });

const filteredApps = computed(() => {
  const kw = appSearch.value.toLowerCase();
  return (store.state.appMappings || []).filter((a) => {
    if (!kw) return true;
    return `${a.app_name} ${a.port} ${a.category}`.toLowerCase().includes(kw);
  });
});

async function saveApp() {
  if (!newApp.value.port || !newApp.value.app_name) {
    store.showToast('请填写端口号与应用名称', 'warning');
    return;
  }
  try {
    const res = await apiJson('/config/app-mappings', {
      method: 'POST',
      body: JSON.stringify(newApp.value)
    });
    if (res.code === 0) {
      store.showToast('应用映射已保存并即时生效', 'success');
      newApp.value = { proto: 6, port: null, app_name: '', category: 'Custom' };
      await store.fetchSharedCatalogs();
    } else {
      store.showToast(res.message || '保存失败', 'danger');
    }
  } catch (e) {
    store.showToast(`保存失败: ${e.message}`, 'danger');
  }
}

async function deleteApp(proto, port) {
  if (!confirm(`确认删除端口 ${proto}/${port} 的映射吗？`)) return;
  const res = await apiJson(`/config/app-mappings/${proto}/${port}`, { method: 'DELETE' });
  if (res.code === 0) {
    store.showToast('应用映射已删除', 'success');
    await store.fetchSharedCatalogs();
  }
}

async function walkSnmp(exp) {
  try {
    const res = await apiJson('/config/exporters/snmp-interfaces', {
      method: 'POST',
      body: JSON.stringify({
        exporter_ip: exp.exporter_ip,
        community: exp.snmp_community || 'public',
        version: exp.snmp_version || '2c'
      })
    });
    store.showToast(res.message || 'SNMP 扫描完成', res.code === 0 ? 'success' : 'danger');
    if (res.code === 0) store.fetchDeviceOverview();
  } catch (e) {
    store.showToast(`SNMP 扫描失败: ${e.message}`, 'danger');
  }
}
</script>
