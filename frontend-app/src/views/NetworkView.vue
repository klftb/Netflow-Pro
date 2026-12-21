<template>
  <div class="d-flex flex-column gap-3">
    <!-- SubTab Header -->
    <div class="glass-card py-2 px-3 d-flex justify-content-between align-items-center flex-wrap gap-2">
      <div class="btn-group btn-group-sm">
        <button type="button" class="btn" :class="subTab === 'subnets' ? 'btn-primary' : 'btn-outline-secondary'" @click="subTab = 'subnets'">
          <i class="fas fa-network-wired me-1"></i>业务网段 &amp; NetBox 部门联动
        </button>
        <button type="button" class="btn" :class="subTab === 'hosts' ? 'btn-primary' : 'btn-outline-secondary'" @click="subTab = 'hosts'; fetchHosts()">
          <i class="fas fa-desktop me-1"></i>32位主机名 IPAM 库 ({{ hostsTotal }})
        </button>
      </div>

      <div class="d-flex align-items-center gap-2 flex-wrap">
        <span v-if="syncStatus.last_sync_time" class="small text-muted-custom font-monospace">
          最近同步: {{ syncStatus.last_sync_time }} ({{ syncStatus.last_sync_status }})
        </span>
        <template v-if="store.isAdmin.value">
          <button class="btn btn-sm btn-outline-info" :disabled="netboxSyncing" title="仅拉取上次游标后的变更 IP/网段与删除记录（通常 < 1 秒）" @click="triggerNetboxSync('delta')">
            <i class="fas fa-sync-alt me-1" :class="{ 'fa-spin': netboxSyncing }"></i>
            {{ netboxSyncing ? '同步中...' : '增量同步 NetBox' }}
          </button>
          <button class="btn btn-sm btn-outline-secondary" :disabled="netboxSyncing" title="强制全量对账全部 IP 与部门网段" @click="triggerNetboxSync('full')">
            全量对账
          </button>
        </template>
      </div>
    </div>

    <!-- SubTab 1: Subnets / Business Groups -->
    <div v-if="subTab === 'subnets'" class="d-flex flex-column gap-3">
      <div class="row g-3">
        <div class="col-6 col-xl-3">
          <div class="glass-card">
            <div class="kpi-label">业务网段总数</div>
            <div class="kpi-value text-info-val">{{ mergedSubnets.length }}</div>
          </div>
        </div>
        <div class="col-6 col-xl-3">
          <div class="glass-card">
            <div class="kpi-label">周期活跃内网 IP</div>
            <div class="kpi-value text-rx-val">{{ totalActiveIPs.toLocaleString() }}</div>
          </div>
        </div>
        <div class="col-6 col-xl-3">
          <div class="glass-card">
            <div class="kpi-label">归属网段总流量</div>
            <div class="kpi-value text-tx-val">{{ formatBytes(totalSubnetBytes) }}</div>
          </div>
        </div>
        <div class="col-6 col-xl-3">
          <div class="glass-card">
            <div class="kpi-label">最高占用网段/部门</div>
            <div class="fw-bold fs-5 text-truncate" style="color: var(--text-main);">{{ topSubnet?.group_name || '--' }}</div>
            <div class="small text-muted-custom font-monospace">占比 {{ (topSubnet?.percentage || 0).toFixed(1) }}%</div>
          </div>
        </div>
      </div>

      <div class="glass-card">
        <div class="d-flex justify-content-between align-items-center mb-3 flex-wrap gap-2">
          <div class="input-group input-group-sm" style="width: 300px;">
            <span class="input-group-text" style="background: var(--input-bg); border-color: var(--input-border); color: var(--text-muted);"><i class="fas fa-search"></i></span>
            <input v-model.trim="subnetSearch" type="text" class="form-control" placeholder="过滤 CIDR、部门、机房或 Tenant..." />
          </div>
          <button v-if="store.isAdmin.value" class="btn btn-sm btn-primary" @click="openSubnetModal(null)">
            <i class="fas fa-plus me-1"></i>新增业务网段
          </button>
        </div>

        <div class="table-responsive">
          <table class="table table-sm table-custom table-hover mb-0">
            <thead>
              <tr>
                <th>网段名称</th>
                <th>CIDR 子网</th>
                <th>归属部门 / Tenant</th>
                <th>机房 / Site / Role</th>
                <th>来源</th>
                <th class="text-end">活跃 IP</th>
                <th class="text-end">统计流量</th>
                <th style="width: 110px;">流量占比</th>
                <th v-if="store.isAdmin.value" class="text-end">管理</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="s in filteredSubnets" :key="s.group_id + '_' + s.cidr">
                <td class="fw-bold">{{ s.group_name }}</td>
                <td class="font-monospace text-info">{{ s.cidr }}</td>
                <td>
                  <div>{{ s.department || '--' }}</div>
                  <span v-if="s.tenant" class="badge bg-info-subtle text-info border border-info" style="font-size: 0.7rem;">Tenant: {{ s.tenant }}</span>
                </td>
                <td>
                  <span v-if="s.site" class="badge bg-primary-subtle text-primary me-1" style="font-size: 0.72rem;">{{ s.site }}</span>
                  <span v-if="s.role" class="badge bg-secondary-subtle text-secondary" style="font-size: 0.72rem;">{{ s.role }}</span>
                  <span v-if="!s.site && !s.role" class="text-muted-custom">--</span>
                </td>
                <td>
                  <span class="badge" :class="s.source === 'Netbox' ? 'bg-success-subtle text-success border border-success' : 'bg-secondary-subtle text-secondary'">
                    {{ s.source || 'Local' }}
                  </span>
                </td>
                <td class="text-end font-monospace">{{ s.active_ip_count || 0 }}</td>
                <td class="text-end font-monospace text-info-val">{{ s.formatted_bytes || formatBytes(s.bytes) }}</td>
                <td>
                  <div class="d-flex align-items-center gap-1">
                    <div class="progress flex-grow-1" style="height: 6px; background: rgba(148,163,184,0.2);">
                      <div class="progress-bar bg-success" :style="{ width: `${Math.min(100, s.percentage || 0)}%` }"></div>
                    </div>
                    <span class="small font-monospace">{{ (s.percentage || 0).toFixed(1) }}%</span>
                  </div>
                </td>
                <td v-if="store.isAdmin.value" class="text-end">
                  <div class="d-flex justify-content-end gap-1">
                    <button class="btn btn-xs btn-outline-warning" @click="openSubnetModal(s)"><i class="fas fa-edit"></i></button>
                    <button class="btn btn-xs btn-outline-danger" @click="deleteSubnet(s.group_id)"><i class="fas fa-trash-alt"></i></button>
                  </div>
                </td>
              </tr>
              <tr v-if="filteredSubnets.length === 0">
                <td :colspan="store.isAdmin.value ? 9 : 8" class="text-center py-4 text-muted-custom">暂无业务网段定义</td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>
    </div>

    <!-- SubTab 2: 32-bit IP Hosts -->
    <div v-else class="glass-card">
      <div class="d-flex justify-content-between align-items-center mb-3 flex-wrap gap-2">
        <div class="d-flex align-items-center gap-2 flex-wrap">
          <div class="input-group input-group-sm" style="width: 260px;">
            <span class="input-group-text" style="background: var(--input-bg); border-color: var(--input-border); color: var(--text-muted);"><i class="fas fa-search"></i></span>
            <input v-model.trim="hostKeyword" type="text" class="form-control" placeholder="检索 IP 或主机名..." @keyup.enter="fetchHosts(1)" />
          </div>
          <select v-model="hostSource" class="form-select form-select-sm" style="width: 140px;" @change="fetchHosts(1)">
            <option value="all">全部来源 ({{ hostsTotal }})</option>
            <option value="Netbox">NetBox ({{ netboxHostsCount }})</option>
            <option value="Local">本地自定义 ({{ localHostsCount }})</option>
          </select>
          <button class="btn btn-sm btn-outline-primary" @click="fetchHosts(1)">查询</button>
        </div>

        <button v-if="store.isAdmin.value" class="btn btn-sm btn-primary" @click="openHostModal(null)">
          <i class="fas fa-plus me-1"></i>新增 32 位主机名映射
        </button>
      </div>

      <div class="table-responsive">
        <table class="table table-sm table-custom table-hover mb-2">
          <thead>
            <tr>
              <th>IP 地址</th>
              <th>主机名 (Hostname)</th>
              <th>DNS 域名</th>
              <th>备注 / 设备描述</th>
              <th>同步来源</th>
              <th class="text-end">操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="h in hostsList" :key="h.ip">
              <td class="font-monospace">
                <a href="javascript:void(0)" class="text-info text-decoration-none" @click="store.jumpToIpInspector(h.ip)">{{ h.ip }}</a>
              </td>
              <td class="fw-bold">{{ h.hostname || '--' }}</td>
              <td class="font-monospace small text-muted-custom">{{ h.dns_name || '--' }}</td>
              <td class="small">{{ h.description || '--' }}</td>
              <td>
                <span class="badge" :class="h.source === 'Netbox' ? 'bg-success-subtle text-success' : 'bg-secondary-subtle text-secondary'">
                  {{ h.source }}
                </span>
              </td>
              <td class="text-end">
                <div class="d-flex justify-content-end gap-1">
                  <button class="btn btn-xs btn-outline-info" title="查看 IP 流量画像" @click="store.jumpToIpInspector(h.ip)">
                    <i class="fas fa-chart-line"></i>
                  </button>
                  <button v-if="store.isAdmin.value" class="btn btn-xs btn-outline-warning" @click="openHostModal(h)">
                    <i class="fas fa-edit"></i>
                  </button>
                  <button v-if="store.isAdmin.value" class="btn btn-xs btn-outline-danger" @click="deleteHost(h.ip)">
                    <i class="fas fa-trash-alt"></i>
                  </button>
                </div>
              </td>
            </tr>
            <tr v-if="hostsList.length === 0">
              <td colspan="6" class="text-center py-4 text-muted-custom">暂无主机资产映射记录</td>
            </tr>
          </tbody>
        </table>
      </div>

      <div class="d-flex justify-content-between align-items-center">
        <span class="small text-muted-custom">第 {{ hostPage }} / {{ hostTotalPages }} 页</span>
        <div class="btn-group btn-group-sm">
          <button class="btn btn-outline-secondary" :disabled="hostPage <= 1" @click="fetchHosts(hostPage - 1)">上一页</button>
          <button class="btn btn-outline-secondary" :disabled="hostPage >= hostTotalPages" @click="fetchHosts(hostPage + 1)">下一页</button>
        </div>
      </div>
    </div>

    <!-- Subnet Modal (Admin only) -->
    <div v-if="subnetModalOpen" class="modal-backdrop-custom" @click.self="subnetModalOpen = false">
      <div class="modal-panel-custom" style="max-width: 520px;">
        <div class="p-3 border-bottom d-flex justify-content-between align-items-center" :style="{ borderColor: 'var(--border-color)' }">
          <h6 class="mb-0 fw-bold">{{ subnetForm.group_id ? '编辑业务网段' : '新增业务网段' }}</h6>
          <button type="button" class="btn-close" @click="subnetModalOpen = false"></button>
        </div>
        <div class="p-3 d-flex flex-column gap-2">
          <div>
            <label class="form-label small fw-bold text-muted-custom">网段名称 *</label>
            <input v-model.trim="subnetForm.group_name" type="text" class="form-control form-control-sm" placeholder="如: R&D-Server-VLAN10" />
          </div>
          <div>
            <label class="form-label small fw-bold text-muted-custom">CIDR 网段 *</label>
            <input v-model.trim="subnetForm.cidr" type="text" class="form-control form-control-sm font-monospace" placeholder="如: 10.36.10.0/24" />
          </div>
          <div>
            <label class="form-label small fw-bold text-muted-custom">归属部门 / Tenant</label>
            <input v-model.trim="subnetForm.department" type="text" class="form-control form-control-sm" placeholder="如: 芯片研发部" />
          </div>
          <div class="row g-2">
            <div class="col-4">
              <label class="form-label small fw-bold text-muted-custom">机房 (Site)</label>
              <input v-model.trim="subnetForm.site" type="text" class="form-control form-control-sm" placeholder="CQ-IDC" />
            </div>
            <div class="col-4">
              <label class="form-label small fw-bold text-muted-custom">租户 (Tenant)</label>
              <input v-model.trim="subnetForm.tenant" type="text" class="form-control form-control-sm" />
            </div>
            <div class="col-4">
              <label class="form-label small fw-bold text-muted-custom">用途角色 (Role)</label>
              <input v-model.trim="subnetForm.role" type="text" class="form-control form-control-sm" />
            </div>
          </div>
        </div>
        <div class="p-3 border-top d-flex justify-content-end gap-2" :style="{ borderColor: 'var(--border-color)' }">
          <button class="btn btn-sm btn-outline-secondary" @click="subnetModalOpen = false">取消</button>
          <button class="btn btn-sm btn-primary" @click="saveSubnet">保存网段</button>
        </div>
      </div>
    </div>

    <!-- Host Modal (Admin only) -->
    <div v-if="hostModalOpen" class="modal-backdrop-custom" @click.self="hostModalOpen = false">
      <div class="modal-panel-custom" style="max-width: 480px;">
        <div class="p-3 border-bottom d-flex justify-content-between align-items-center" :style="{ borderColor: 'var(--border-color)' }">
          <h6 class="mb-0 fw-bold">{{ isEditHost ? '编辑 32 位主机映射' : '新增主机 IP 映射' }}</h6>
          <button type="button" class="btn-close" @click="hostModalOpen = false"></button>
        </div>
        <div class="p-3 d-flex flex-column gap-2">
          <div>
            <label class="form-label small fw-bold text-muted-custom">IP 地址 *</label>
            <input v-model.trim="hostForm.ip" type="text" class="form-control form-control-sm font-monospace" :disabled="isEditHost" placeholder="10.36.6.100" />
          </div>
          <div>
            <label class="form-label small fw-bold text-muted-custom">主机名 *</label>
            <input v-model.trim="hostForm.hostname" type="text" class="form-control form-control-sm" placeholder="eda-server-01" />
          </div>
          <div>
            <label class="form-label small fw-bold text-muted-custom">DNS 域名</label>
            <input v-model.trim="hostForm.dns_name" type="text" class="form-control form-control-sm" />
          </div>
          <div>
            <label class="form-label small fw-bold text-muted-custom">资产描述</label>
            <input v-model.trim="hostForm.description" type="text" class="form-control form-control-sm" />
          </div>
        </div>
        <div class="p-3 border-top d-flex justify-content-end gap-2" :style="{ borderColor: 'var(--border-color)' }">
          <button class="btn btn-sm btn-outline-secondary" @click="hostModalOpen = false">取消</button>
          <button class="btn btn-sm btn-primary" @click="saveHost">保存主机</button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, computed, watch, onMounted } from 'vue';
import { apiJson, formatBytes } from '../utils/api';
import { useAppStore } from '../store/useAppStore';

const store = useAppStore();
const subTab = ref('subnets');
const subnetSearch = ref('');
const subnetsSummary = ref([]);
const syncStatus = ref({});
const netboxSyncing = ref(false);

const mergedSubnets = computed(() => {
  const byKey = new Map();
  for (const bg of store.state.businessGroups || []) {
    byKey.set(`${bg.group_id}_${bg.cidr}`, bg);
  }
  return (subnetsSummary.value || []).map((s) => {
    const meta = byKey.get(`${s.group_id}_${s.cidr}`) || {};
    return {
      ...s,
      site: s.site || meta.site || '',
      tenant: s.tenant || meta.tenant || '',
      role: s.role || meta.role || ''
    };
  });
});

const filteredSubnets = computed(() => {
  const kw = subnetSearch.value.toLowerCase();
  if (!kw) return mergedSubnets.value;
  return mergedSubnets.value.filter((s) =>
    `${s.group_name} ${s.cidr} ${s.department} ${s.site} ${s.tenant} ${s.role}`.toLowerCase().includes(kw)
  );
});

const totalActiveIPs = computed(() => mergedSubnets.value.reduce((acc, s) => acc + (Number(s.active_ip_count) || 0), 0));
const totalSubnetBytes = computed(() => mergedSubnets.value.reduce((acc, s) => acc + (Number(s.bytes) || 0), 0));
const topSubnet = computed(() => {
  if (!mergedSubnets.value.length) return null;
  return [...mergedSubnets.value].sort((a, b) => (b.bytes || 0) - (a.bytes || 0))[0];
});

// Subnet Modal
const subnetModalOpen = ref(false);
const subnetForm = ref({ group_id: 0, group_name: '', cidr: '', department: '', site: '', tenant: '', role: '' });

function openSubnetModal(item) {
  subnetForm.value = item
    ? { ...item }
    : { group_id: 0, group_name: '', cidr: '', department: '', site: '', tenant: '', role: '' };
  subnetModalOpen.value = true;
}

async function saveSubnet() {
  if (!subnetForm.value.group_name || !subnetForm.value.cidr) {
    store.showToast('请填写网段名称和 CIDR', 'warning');
    return;
  }
  if (!subnetForm.value.cidr.includes('/')) subnetForm.value.cidr += '/32';
  try {
    const res = await apiJson('/config/business-groups', { method: 'POST', body: JSON.stringify(subnetForm.value) });
    if (res.code === 0) {
      subnetModalOpen.value = false;
      store.showToast('业务网段已保存', 'success');
      await Promise.all([store.fetchSharedCatalogs(), fetchSubnetsSummary()]);
    } else {
      store.showToast(res.message || '保存失败', 'danger');
    }
  } catch (e) {
    store.showToast(`保存失败: ${e.message}`, 'danger');
  }
}

async function deleteSubnet(groupId) {
  if (!confirm('确认删除此业务网段定义吗？')) return;
  try {
    const res = await apiJson(`/config/business-groups/${groupId}`, { method: 'DELETE' });
    if (res.code === 0) {
      store.showToast('已删除业务网段', 'success');
      await Promise.all([store.fetchSharedCatalogs(), fetchSubnetsSummary()]);
    } else {
      store.showToast(res.message || '删除失败', 'danger');
    }
  } catch (e) {
    store.showToast(`删除失败: ${e.message}`, 'danger');
  }
}

// Hosts state
const hostsList = ref([]);
const hostsTotal = ref(0);
const netboxHostsCount = ref(0);
const localHostsCount = ref(0);
const hostKeyword = ref('');
const hostSource = ref('all');
const hostPage = ref(1);
const hostPageSize = 50;
const hostTotalPages = computed(() => Math.max(1, Math.ceil(hostsTotal.value / hostPageSize)));

const hostModalOpen = ref(false);
const isEditHost = ref(false);
const hostForm = ref({ ip: '', hostname: '', dns_name: '', description: '' });

function openHostModal(item) {
  isEditHost.value = !!item;
  hostForm.value = item ? { ...item } : { ip: '', hostname: '', dns_name: '', description: '' };
  hostModalOpen.value = true;
}

async function saveHost() {
  if (!hostForm.value.ip || !hostForm.value.hostname) {
    store.showToast('请填写 IP 地址和主机名', 'warning');
    return;
  }
  try {
    const res = await apiJson('/config/ip-hosts', { method: 'POST', body: JSON.stringify(hostForm.value) });
    if (res.code === 0) {
      hostModalOpen.value = false;
      store.showToast('主机映射已保存', 'success');
      await fetchHosts(hostPage.value);
    } else {
      store.showToast(res.message || '保存失败', 'danger');
    }
  } catch (e) {
    store.showToast(`保存失败: ${e.message}`, 'danger');
  }
}

async function deleteHost(ip) {
  if (!confirm(`确认删除主机映射 ${ip} 吗？`)) return;
  try {
    const res = await apiJson(`/config/ip-hosts/${encodeURIComponent(ip)}`, { method: 'DELETE' });
    if (res.code === 0) {
      store.showToast('主机映射已删除', 'success');
      await fetchHosts(hostPage.value);
    } else {
      store.showToast(res.message || '删除失败', 'danger');
    }
  } catch (e) {
    store.showToast(`删除失败: ${e.message}`, 'danger');
  }
}

async function fetchSubnetsSummary() {
  try {
    const [sumRes, stRes] = await Promise.all([
      apiJson('/config/subnets-summary'),
      apiJson('/config/netbox/sync/status').catch(() => ({ code: -1 }))
    ]);
    if (sumRes.code === 0) subnetsSummary.value = sumRes.data || [];
    if (stRes.code === 0 && stRes.data) syncStatus.value = stRes.data;
  } catch {
    // ignore
  }
}

async function fetchHosts(p = 1) {
  hostPage.value = p;
  try {
    const q = new URLSearchParams({
      keyword: hostKeyword.value,
      source: hostSource.value,
      page: String(p),
      page_size: String(hostPageSize)
    });
    const res = await apiJson(`/config/ip-hosts?${q.toString()}`);
    if (res.code === 0 && res.data) {
      hostsList.value = res.data.items || [];
      hostsTotal.value = res.data.total || 0;
      netboxHostsCount.value = res.data.total_netbox_ips || 0;
      localHostsCount.value = res.data.total_local_ips || 0;
    }
  } catch {
    // ignore
  }
}

async function triggerNetboxSync(mode = 'delta') {
  netboxSyncing.value = true;
  try {
    const isFull = mode === 'full';
    const res = await apiJson(`/config/netbox/sync/now?mode=${isFull ? 'full' : 'delta'}`, { method: 'POST' });
    if (res.code !== 0) {
      store.showToast(res.message || 'NetBox 同步触发失败', 'danger');
      netboxSyncing.value = false;
      return;
    }
    store.showToast(isFull ? 'NetBox 全量对账已启动，正在后台同步...' : 'NetBox 增量同步已启动...', 'info');
    // Poll sync status until finished (max ~90s)
    for (let i = 0; i < 45; i++) {
      await new Promise((r) => setTimeout(r, isFull ? 2000 : 1000));
      const stRes = await apiJson('/config/netbox/sync/status').catch(() => ({ code: -1 }));
      if (stRes.code === 0 && stRes.data) {
        syncStatus.value = stRes.data;
        if (!stRes.data.is_syncing) {
          await Promise.all([store.fetchSharedCatalogs(), fetchSubnetsSummary(), fetchHosts(hostPage.value)]);
          store.showToast(stRes.data.last_sync_status || 'NetBox 同步完成', 'success');
          return;
        }
      }
    }
    await Promise.all([store.fetchSharedCatalogs(), fetchSubnetsSummary(), fetchHosts(hostPage.value)]);
  } catch (e) {
    store.showToast(`NetBox 同步失败: ${e.message}`, 'danger');
  } finally {
    netboxSyncing.value = false;
  }
}

watch(() => store.state.refreshTick, fetchSubnetsSummary);
onMounted(() => {
  fetchSubnetsSummary();
  fetchHosts(1);
});
</script>
