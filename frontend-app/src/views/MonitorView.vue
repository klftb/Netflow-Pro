<template>
  <div>
    <!-- Device Grid View -->
    <div v-if="!selectedDevice">
      <div class="glass-card py-2 px-3 mb-3 d-flex justify-content-between align-items-center flex-wrap gap-2">
        <div class="input-group input-group-sm" style="width: 300px;">
          <span class="input-group-text" style="background: var(--input-bg); border-color: var(--input-border); color: var(--text-muted);">
            <i class="fas fa-search"></i>
          </span>
          <input v-model.trim="searchKeyword" type="text" class="form-control" placeholder="搜索设备 IP、名称、位置..." />
        </div>

        <div v-if="store.isAdmin.value" class="d-flex gap-2 flex-wrap">
          <button class="btn btn-sm btn-outline-info" :disabled="syncing" @click="syncAllFromLibreNMS">
            <i class="fas fa-sync-alt me-1" :class="{ 'fa-spin': syncing }"></i>全网同步 LibreNMS 设备与端口
          </button>
          <button class="btn btn-sm btn-primary" @click="store.openDeviceEditModal(null)">
            <i class="fas fa-plus me-1"></i>手动纳管设备
          </button>
        </div>
      </div>

      <div class="row g-3">
        <div v-for="dev in filteredDevices" :key="dev.exporter_ip" class="col-md-6 col-xl-4">
          <div class="glass-card h-100 d-flex flex-column">
            <div class="d-flex justify-content-between align-items-start mb-2">
              <div>
                <h6 class="fw-bold mb-0 d-flex align-items-center gap-2">
                  <span>{{ dev.device_name || dev.exporter_ip }}</span>
                  <span class="badge" :class="getDeviceTypeBadgeClass(dev.device_type)" style="font-size: 0.7rem;">
                    {{ dev.device_type || 'Switch' }}
                  </span>
                </h6>
                <div class="small font-monospace text-muted-custom">{{ dev.exporter_ip }}</div>
              </div>
              <span class="badge" :class="dev.status === 'online' ? 'bg-success' : (dev.status === 'sampling' ? 'bg-info text-dark' : 'bg-secondary')">
                {{ dev.status === 'online' ? '在线活跃' : (dev.status === 'sampling' ? '采样活跃' : '离线/静默') }}
              </span>
            </div>

            <div class="small text-muted-custom mb-3">
              <span v-if="dev.location" class="me-2"><i class="fas fa-map-marker-alt me-1"></i>{{ dev.location }}</span>
              <span v-if="dev.sampling_rate > 1" class="badge bg-warning-subtle text-warning border border-warning">
                1:{{ dev.sampling_rate }} 采样校准
              </span>
            </div>

            <div class="row g-2 text-center mb-3">
              <div class="col-4">
                <div class="p-2 rounded" style="background: var(--bg-body); border: 1px solid var(--border-color);">
                  <div class="small text-muted-custom">入向 Rx</div>
                  <div class="fw-bold font-monospace text-rx-val small">{{ formatBps(dev.total_rx_bps) }}</div>
                </div>
              </div>
              <div class="col-4">
                <div class="p-2 rounded" style="background: var(--bg-body); border: 1px solid var(--border-color);">
                  <div class="small text-muted-custom">出向 Tx</div>
                  <div class="fw-bold font-monospace text-tx-val small">{{ formatBps(dev.total_tx_bps) }}</div>
                </div>
              </div>
              <div class="col-4">
                <div class="p-2 rounded" style="background: var(--bg-body); border: 1px solid var(--border-color);" title="按设备去重统计（每条流仅计一次，避免 LAN/WAN 双口重复累加）">
                  <div class="small text-muted-custom">24h 总量</div>
                  <div class="fw-bold font-monospace text-info-val small">{{ formatBytes(dev.total_bytes) }}</div>
                </div>
              </div>
            </div>

            <div class="mt-auto d-flex justify-content-between align-items-center pt-2 border-top" :style="{ borderColor: 'var(--border-color)' }">
              <span class="small text-muted-custom">
                <i class="fas fa-ethernet me-1"></i>活跃接口: {{ dev.sampling_if_count || 0 }} / {{ dev.total_if_count || (dev.interfaces || []).length }}
              </span>
              <div class="d-flex gap-1">
                <button class="btn btn-xs btn-outline-info" @click="openDeviceSubView(dev)">
                  <i class="fas fa-list me-1"></i>接口透视
                </button>
                <button v-if="store.isAdmin.value" class="btn btn-xs btn-outline-warning" title="编辑设备" @click="store.openDeviceEditModal(dev)">
                  <i class="fas fa-edit"></i>
                </button>
                <button v-if="store.isAdmin.value" class="btn btn-xs btn-outline-danger" title="删除纳管设备" @click="deleteDevice(dev.exporter_ip)">
                  <i class="fas fa-trash-alt"></i>
                </button>
              </div>
            </div>
          </div>
        </div>
        <div v-if="filteredDevices.length === 0" class="col-12">
          <div class="glass-card text-center py-5 text-muted-custom">暂无匹配设备数据</div>
        </div>
      </div>
    </div>

    <!-- Single Device Interface Sub-View -->
    <div v-else class="glass-card">
      <div class="d-flex justify-content-between align-items-center mb-3 flex-wrap gap-2">
        <div class="d-flex align-items-center gap-2">
          <button class="btn btn-sm btn-outline-secondary" @click="selectedDeviceIp = ''">
            <i class="fas fa-arrow-left me-1"></i>返回设备列表
          </button>
          <div>
            <h6 class="mb-0 fw-bold">{{ selectedDevice.device_name || selectedDevice.exporter_ip }}</h6>
            <div class="small font-monospace text-muted-custom">{{ selectedDevice.exporter_ip }} · {{ selectedDevice.location || '未设置机房' }}</div>
          </div>
        </div>

        <div class="d-flex align-items-center gap-2 flex-wrap">
          <input v-model.trim="ifSearch" type="text" class="form-control form-control-sm" style="width: 200px;" placeholder="过滤接口名或别名..." />
          <div class="btn-group btn-group-sm">
            <button class="btn" :class="ifFilter === 'all' ? 'btn-primary' : 'btn-outline-secondary'" @click="ifFilter = 'all'">全部</button>
            <button class="btn" :class="ifFilter === 'active' ? 'btn-primary' : 'btn-outline-secondary'" @click="ifFilter = 'active'">仅活跃流</button>
          </div>
          <button v-if="store.isAdmin.value" class="btn btn-sm btn-outline-info" :disabled="syncing" @click="syncSingleFromLibreNMS(selectedDevice.exporter_ip)">
            <i class="fas fa-sync me-1" :class="{ 'fa-spin': syncing }"></i>同步此设备端口
          </button>
        </div>
      </div>

      <div class="table-responsive">
        <table class="table table-sm table-custom table-hover mb-0">
          <thead>
            <tr>
              <th>IfIndex</th>
              <th>接口名称</th>
              <th>LibreNMS 接口备注 (ifAlias)</th>
              <th>自定义别名 / 显示名</th>
              <th>端口速率 (Mbps)</th>
              <th class="text-end">入向速率 (Rx)</th>
              <th class="text-end">出向速率 (Tx)</th>
              <th class="text-end">24h 总流量</th>
              <th class="text-end">操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="iface in filteredInterfaces" :key="iface.if_index">
              <td class="font-monospace text-muted-custom">{{ iface.if_index }}</td>
              <td class="fw-bold font-monospace">
                <span>{{ iface.if_name || `if-${iface.if_index}` }}</span>
                <span
                  v-if="getInterfaceKindBadge(iface)"
                  class="badge ms-1"
                  :class="getInterfaceKindBadge(iface).cls"
                  style="font-size: 0.65rem; font-weight: 500; font-family: inherit;"
                >{{ getInterfaceKindBadge(iface).label }}</span>
              </td>
              <td class="small" style="max-width: 240px;">
                <div v-if="iface.if_alias" class="text-info">{{ iface.if_alias }}</div>
                <div v-else-if="iface.if_descr && iface.if_descr !== iface.if_name" class="text-muted-custom">{{ iface.if_descr }}</div>
                <span v-else class="text-muted-custom">--</span>
              </td>
              <td>
                <input
                  v-if="store.isAdmin.value"
                  v-model="iface.display_name"
                  type="text"
                  class="form-control form-control-sm"
                  style="min-width: 180px;"
                />
                <span v-else>{{ iface.display_name || '--' }}</span>
              </td>
              <td>
                <input
                  v-if="store.isAdmin.value"
                  v-model.number="iface.speed_mbps"
                  type="number"
                  min="0"
                  class="form-control form-control-sm font-monospace"
                  style="width: 100px;"
                />
                <span v-else class="font-monospace">{{ iface.speed_mbps || 1000 }}</span>
              </td>
              <td class="text-end font-monospace text-rx-val">{{ formatBps(iface.rx_bps) }}</td>
              <td class="text-end font-monospace text-tx-val">{{ formatBps(iface.tx_bps) }}</td>
              <td class="text-end font-monospace">{{ iface.formatted_bytes || formatBytes(iface.total_bytes) }}</td>
              <td class="text-end">
                <div class="d-flex justify-content-end gap-1">
                  <button v-if="store.isAdmin.value" class="btn btn-xs btn-outline-success" title="保存接口名/带宽" @click="saveIfRow(selectedDevice.exporter_ip, iface)">
                    <i class="fas fa-save"></i>
                  </button>
                  <button class="btn btn-xs btn-outline-primary" @click="store.jumpToTrafficAnalysis(selectedDevice.exporter_ip, iface.if_index)">
                    <i class="fas fa-microscope me-1"></i>透视会话
                  </button>
                </div>
              </td>
            </tr>
            <tr v-if="filteredInterfaces.length === 0">
              <td colspan="9" class="text-center py-4 text-muted-custom">未找到匹配端口</td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, computed, watch, onMounted } from 'vue';
import { apiJson, formatBps, formatBytes, getDeviceTypeBadgeClass } from '../utils/api';
import { useAppStore } from '../store/useAppStore';

const store = useAppStore();
const searchKeyword = ref('');
const selectedDeviceIp = ref('');
const ifFilter = ref('all');
const ifSearch = ref('');
const syncing = ref(false);

const filteredDevices = computed(() => {
  const kw = searchKeyword.value.toLowerCase();
  return (store.state.deviceOverviewList || []).filter((d) => {
    if (!kw) return true;
    return (
      (d.exporter_ip || '').toLowerCase().includes(kw) ||
      (d.device_name || '').toLowerCase().includes(kw) ||
      (d.location || '').toLowerCase().includes(kw)
    );
  });
});

const selectedDevice = computed(() => {
  if (!selectedDeviceIp.value) return null;
  return (store.state.deviceOverviewList || []).find((d) => d.exporter_ip === selectedDeviceIp.value) || null;
});

const filteredInterfaces = computed(() => {
  if (!selectedDevice.value) return [];
  const kw = ifSearch.value.toLowerCase();
  return (selectedDevice.value.interfaces || []).filter((i) => {
    if (ifFilter.value === 'active' && !i.has_flow) return false;
    if (!kw) return true;
    return (
      String(i.if_index).includes(kw) ||
      (i.if_name || '').toLowerCase().includes(kw) ||
      (i.if_alias || '').toLowerCase().includes(kw) ||
      (i.if_descr || '').toLowerCase().includes(kw) ||
      (i.display_name || '').toLowerCase().includes(kw)
    );
  });
});

function getInterfaceKindBadge(iface) {
  const name = (iface.if_name || '').trim();
  const alias = (iface.if_alias || '').trim();
  const descr = (iface.if_descr || '').trim();
  const combined = `${name} ${iface.display_name || ''} ${descr}`.toLowerCase();
  if (/^vlan[-_\s.]?\d+/i.test(name) || /\bvlan\s*\d+/i.test(descr)) {
    return { label: 'VLAN/内网', cls: 'bg-info-subtle text-info border border-info-subtle' };
  }
  if (/(ssl\.root|ipsec|spoke|vpn|\btun\b|^tun_|l2t\.)/i.test(combined)) {
    return { label: 'VPN/隧道', cls: 'bg-warning-subtle text-warning border border-warning-subtle' };
  }
  if (!alias && /^Port #\d+$/i.test(name)) {
    return { label: '未收录', cls: 'bg-secondary-subtle text-secondary border border-secondary-subtle' };
  }
  if (/(mpls|pppoe|\bctc\b|\bcnc\b|\bwan\b|\bisp\b)/i.test(alias)) {
    return { label: 'WAN/专线', cls: 'bg-primary-subtle text-primary border border-primary-subtle' };
  }
  return null;
}

function openDeviceSubView(dev) {
  selectedDeviceIp.value = dev.exporter_ip;
}

async function saveIfRow(exporterIp, iface) {
  try {
    const res = await apiJson('/config/exporters/interfaces', {
      method: 'POST',
      body: JSON.stringify({
        exporter_ip: exporterIp,
        if_index: iface.if_index,
        if_name: iface.if_name,
        if_descr: iface.if_descr || '',
        if_alias: iface.if_alias || '',
        display_name: iface.display_name,
        speed_mbps: Number(iface.speed_mbps) || 0
      })
    });
    if (res.code === 0) {
      store.showToast('接口配置已保存', 'success');
      await store.fetchDeviceOverview();
    } else {
      store.showToast(res.message || '保存失败', 'danger');
    }
  } catch (e) {
    store.showToast(`保存失败: ${e.message}`, 'danger');
  }
}

async function deleteDevice(ip) {
  if (!confirm(`确认从纳管列表删除设备 ${ip} 吗？（不影响历史流记录）`)) return;
  try {
    const res = await apiJson(`/config/exporters/${encodeURIComponent(ip)}`, { method: 'DELETE' });
    if (res.code === 0) {
      store.showToast(`设备 ${ip} 已移除`, 'success');
      await Promise.all([store.fetchSharedCatalogs(), store.fetchDeviceOverview()]);
    } else {
      store.showToast(res.message || '删除失败', 'danger');
    }
  } catch (e) {
    store.showToast(`删除异常: ${e.message}`, 'danger');
  }
}

async function syncAllFromLibreNMS() {
  syncing.value = true;
  try {
    const res = await apiJson('/config/librenms/sync-all', { method: 'POST' });
    if (res.code === 0) {
      store.showToast(res.message || 'LibreNMS 全网同步完成', 'success');
      await Promise.all([store.fetchSharedCatalogs(), store.fetchDeviceOverview()]);
    } else {
      store.showToast(res.message || 'LibreNMS 同步失败', 'danger');
    }
  } catch (e) {
    store.showToast(`同步异常: ${e.message}`, 'danger');
  } finally {
    syncing.value = false;
  }
}

async function syncSingleFromLibreNMS(ip) {
  syncing.value = true;
  try {
    const res = await apiJson(`/config/librenms/sync-device/${encodeURIComponent(ip)}`, { method: 'POST' });
    if (res.code === 0) {
      store.showToast(res.message || `设备 ${ip} 端口同步成功`, 'success');
      await store.fetchDeviceOverview();
    } else {
      store.showToast(res.message || '同步失败', 'danger');
    }
  } catch (e) {
    store.showToast(`同步异常: ${e.message}`, 'danger');
  } finally {
    syncing.value = false;
  }
}

watch(() => store.state.refreshTick, () => store.fetchDeviceOverview());
onMounted(() => {
  if (!store.state.deviceOverviewList.length) store.fetchDeviceOverview();
});
</script>
