<template>
  <div class="d-flex flex-column gap-3">
    <!-- Export & Import -->
    <div class="row g-3">
      <div class="col-lg-6">
        <div class="glass-card h-100 d-flex flex-column">
          <h6 class="fw-bold text-primary mb-2"><i class="fas fa-file-download me-2"></i>系统全量配置导出 (.json)</h6>
          <p class="small text-muted-custom mb-3">按模块打包导出账号、SNMP/API、IPAM 业务网段，用于灾备归档或快速克隆环境。</p>

          <div class="p-3 rounded mb-3 d-flex flex-column gap-2" style="background: var(--bg-body); border: 1px solid var(--border-color);">
            <div class="form-check">
              <input id="chkExpAcc" v-model="exportSections.accounts" class="form-check-input" type="checkbox" />
              <label class="form-check-label small" for="chkExpAcc"><strong>accounts</strong> — 平台账号、视野分权与 LDAP 配置</label>
            </div>
            <div class="form-check">
              <input id="chkExpSnmp" v-model="exportSections.snmp_api" class="form-check-input" type="checkbox" />
              <label class="form-check-label small" for="chkExpSnmp"><strong>snmp_api</strong> — 监控设备、接口、应用映射与告警规则</label>
            </div>
            <div class="form-check">
              <input id="chkExpIpam" v-model="exportSections.ipam" class="form-check-input" type="checkbox" />
              <label class="form-check-label small" for="chkExpIpam"><strong>ipam</strong> — 业务网段与 32 位主机名映射</label>
            </div>
          </div>

          <div class="mt-auto d-flex gap-2 flex-wrap">
            <button class="btn btn-sm btn-primary flex-grow-1 fw-bold" @click="exportBundle">
              <i class="fas fa-download me-1"></i>导出配置 JSON
            </button>
            <button class="btn btn-sm btn-outline-info" @click="downloadTemplate">
              <i class="fas fa-file-code me-1"></i>下载标准演示模板
            </button>
          </div>
        </div>
      </div>

      <div class="col-lg-6">
        <div class="glass-card h-100 d-flex flex-column">
          <h6 class="fw-bold text-success mb-2"><i class="fas fa-file-upload me-2"></i>配置导入与热重载</h6>
          <p class="small text-muted-custom mb-3">上传标准 JSON 配置包后将自动合并入库并即时热刷新后台内存缓存。</p>

          <input type="file" class="form-control form-control-sm mb-3" accept=".json,application/json" @change="onFileSelect" />

          <div v-if="importSummary" class="p-2 mb-3 rounded small" style="background: var(--bg-body); border: 1px solid var(--border-color);">
            <div class="fw-bold text-info mb-1">待导入配置预览 ({{ importFileName }})</div>
            <div class="d-flex flex-wrap gap-2">
              <span class="badge bg-secondary">账号: {{ importSummary.users }}</span>
              <span class="badge bg-primary">设备: {{ importSummary.exporters }}</span>
              <span class="badge bg-info text-dark">端口: {{ importSummary.interfaces }}</span>
              <span class="badge bg-warning text-dark">应用: {{ importSummary.apps }}</span>
              <span class="badge bg-success">网段: {{ importSummary.subnets }}</span>
              <span class="badge bg-danger">主机: {{ importSummary.hosts }}</span>
            </div>
          </div>

          <button class="btn btn-sm btn-success w-100 mt-auto fw-bold" :disabled="!pendingBundle || importing" @click="importBundle">
            <i class="fas fa-cloud-upload-alt me-1" :class="{ 'fa-spin': importing }"></i>导入并立即热生效
          </button>
        </div>
      </div>
    </div>

    <!-- Account Management + RBAC Security Hardening (3.1) + Row-Level Scoping (3.2) -->
    <div class="glass-card">
      <div class="d-flex justify-content-between align-items-center mb-3 flex-wrap gap-2">
        <div>
          <h6 class="mb-0 fw-bold"><i class="fas fa-user-shield text-warning me-2"></i>平台访问账号、强口令与部门分权管理</h6>
          <div class="small text-muted-custom">本地账号强制至少 8 位密码或随机生成强密码；可为只读账号限定设备及业务网段隔离视野</div>
        </div>
        <button class="btn btn-sm btn-outline-secondary" @click="fetchUsers">
          <i class="fas fa-sync-alt me-1"></i>刷新列表
        </button>
      </div>

      <!-- Generated Strong Password Notice -->
      <div v-if="generatedPwdBanner" class="alert alert-success d-flex justify-content-between align-items-center py-2 px-3 small mb-3">
        <div>
          <i class="fas fa-key me-1"></i>
          账号 <strong>{{ generatedPwdBanner.username }}</strong> 已生成强随机初始密码（仅显示一次）：
          <code class="ms-2 px-2 py-1 bg-dark text-warning rounded font-monospace fw-bold">{{ generatedPwdBanner.password }}</code>
        </div>
        <div class="d-flex gap-2">
          <button class="btn btn-xs btn-outline-success" @click="copyPwd(generatedPwdBanner.password)">复制密码</button>
          <button class="btn-close btn-close-sm" @click="generatedPwdBanner = null"></button>
        </div>
      </div>

      <!-- User Form -->
      <div class="p-3 rounded mb-3" style="background: var(--bg-body); border: 1px solid var(--border-color);">
        <div class="row g-2 align-items-end">
          <div class="col-md-2">
            <label class="form-label small fw-bold text-muted-custom mb-1">登录用户名 *</label>
            <input v-model.trim="userForm.username" type="text" class="form-control form-control-sm font-monospace" placeholder="如 noc_ops" />
          </div>
          <div class="col-md-2">
            <label class="form-label small fw-bold text-muted-custom mb-1">显示名称</label>
            <input v-model.trim="userForm.display_name" type="text" class="form-control form-control-sm" placeholder="如 值班员" />
          </div>
          <div class="col-md-2">
            <label class="form-label small fw-bold text-muted-custom mb-1">角色权限</label>
            <select v-model="userForm.role" class="form-select form-select-sm">
              <option value="viewer">只读用户 (viewer)</option>
              <option value="admin">系统管理员 (admin)</option>
            </select>
          </div>
          <div class="col-md-2">
            <label class="form-label small fw-bold text-muted-custom mb-1">认证类型</label>
            <select v-model="userForm.auth_type" class="form-select form-select-sm">
              <option value="local">本地密码认证</option>
              <option value="ldap">企业 AD / LDAP</option>
            </select>
          </div>
          <div v-if="userForm.auth_type === 'local'" class="col-md-4">
            <label class="form-label small fw-bold text-muted-custom mb-1 d-flex justify-content-between">
              <span>登录密码 ({{ isEditingExisting ? '留空保持原密码' : '≥8 位或勾选随机生成' }})</span>
              <span class="form-check form-check-inline m-0">
                <input id="chkGenPwd" v-model="userForm.generate_password" class="form-check-input" type="checkbox" :disabled="!!userForm.password" />
                <label class="form-check-label text-info" for="chkGenPwd">生成强密码</label>
              </span>
            </label>
            <input
              v-model="userForm.password"
              type="password"
              class="form-control form-control-sm font-monospace"
              :disabled="userForm.generate_password && !isEditingExisting"
              :placeholder="userForm.generate_password ? '保存后自动生成 12 位强密码' : '至少 8 位密码（修改已有账号可留空）'"
            />
          </div>
        </div>

        <!-- 3.2 Row-Level Data Scope Selector when role === 'viewer' -->
        <div v-if="userForm.role === 'viewer'" class="row g-3 mt-2 pt-2 border-top" :style="{ borderColor: 'var(--border-color)' }">
          <div class="col-md-6">
            <div class="small fw-bold text-info mb-1">
              <i class="fas fa-server me-1"></i>限定可查看设备视野（全不勾选 = 全网设备可见）
            </div>
            <div class="d-flex flex-wrap gap-2 p-2 rounded" style="max-height: 110px; overflow-y: auto; background: var(--bg-card); border: 1px solid var(--border-color);">
              <label v-for="exp in store.state.exporterList" :key="exp.exporter_ip" class="form-check form-check-inline small m-0">
                <input class="form-check-input" type="checkbox" :value="exp.exporter_ip" v-model="userForm.allowed_exporters" />
                <span class="form-check-label font-monospace">{{ exp.device_name || exp.exporter_ip }} ({{ exp.exporter_ip }})</span>
              </label>
              <span v-if="!store.state.exporterList.length" class="small text-muted-custom">暂无纳管设备</span>
            </div>
          </div>

          <div class="col-md-6">
            <div class="small fw-bold text-success mb-1">
              <i class="fas fa-sitemap me-1"></i>限定可查看业务网段/部门（全不勾选 = 全网段可见）
            </div>
            <div class="d-flex flex-wrap gap-2 p-2 rounded" style="max-height: 110px; overflow-y: auto; background: var(--bg-card); border: 1px solid var(--border-color);">
              <label v-for="bg in store.state.businessGroups" :key="bg.cidr" class="form-check form-check-inline small m-0">
                <input class="form-check-input" type="checkbox" :value="bg.cidr" v-model="userForm.allowed_subnets" />
                <span class="form-check-label font-monospace">{{ bg.department || bg.group_name }} ({{ bg.cidr }})</span>
              </label>
              <span v-if="!store.state.businessGroups.length" class="small text-muted-custom">暂无业务网段定义</span>
            </div>
          </div>
        </div>

        <div class="d-flex justify-content-end gap-2 mt-3">
          <button class="btn btn-sm btn-outline-secondary" @click="resetUserForm">清空表单</button>
          <button class="btn btn-sm btn-primary fw-bold px-3" @click="saveUser">
            <i class="fas fa-save me-1"></i>{{ isEditingExisting ? '更新账号配置' : '创建并保存账号' }}
          </button>
        </div>
      </div>

      <!-- Users List -->
      <div class="table-responsive">
        <table class="table table-sm table-custom table-hover mb-0">
          <thead>
            <tr>
              <th>用户名</th>
              <th>显示名</th>
              <th>角色</th>
              <th>认证方式</th>
              <th>数据范围视野 (Scope)</th>
              <th class="text-end">操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="u in users" :key="u.username">
              <td class="fw-bold font-monospace">{{ u.username }}</td>
              <td>{{ u.display_name }}</td>
              <td>
                <span class="badge" :class="u.role === 'admin' ? 'bg-danger-subtle text-danger' : 'bg-secondary-subtle text-secondary'">{{ u.role }}</span>
              </td>
              <td>
                <span class="badge" :class="u.auth_type === 'ldap' ? 'bg-info-subtle text-info' : 'bg-primary-subtle text-primary'">{{ u.auth_type }}</span>
              </td>
              <td class="small">
                <span v-if="u.role === 'admin' || (!(u.allowed_exporters?.length) && !(u.allowed_subnets?.length))" class="text-muted-custom">
                  全网无限制
                </span>
                <div v-else class="d-flex flex-wrap gap-1">
                  <span v-if="u.allowed_exporters?.length" class="badge bg-info-subtle text-info border border-info font-monospace">
                    设备: {{ u.allowed_exporters.length }} 台 ({{ u.allowed_exporters.join(', ') }})
                  </span>
                  <span v-if="u.allowed_subnets?.length" class="badge bg-success-subtle text-success border border-success font-monospace">
                    网段: {{ u.allowed_subnets.length }} 个 ({{ u.allowed_subnets.join(', ') }})
                  </span>
                </div>
              </td>
              <td class="text-end">
                <div class="d-flex justify-content-end gap-1">
                  <button class="btn btn-xs btn-outline-warning" title="编辑账号或分权" @click="editUser(u)"><i class="fas fa-edit"></i></button>
                  <button v-if="u.username !== 'admin'" class="btn btn-xs btn-outline-danger" title="删除账号" @click="deleteUser(u.username)">
                    <i class="fas fa-trash-alt"></i>
                  </button>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, computed, onMounted } from 'vue';
import { apiJson } from '../../utils/api';
import { useAppStore } from '../../store/useAppStore';

const store = useAppStore();

// Config export/import
const exportSections = ref({ accounts: true, snmp_api: true, ipam: true });
const pendingBundle = ref(null);
const importFileName = ref('');
const importSummary = ref(null);
const importing = ref(false);

// Users
const users = ref([]);
const generatedPwdBanner = ref(null);
const userForm = ref({
  username: '',
  display_name: '',
  role: 'viewer',
  auth_type: 'local',
  password: '',
  generate_password: true,
  allowed_exporters: [],
  allowed_subnets: []
});

const isEditingExisting = computed(() =>
  users.value.some((u) => u.username.toLowerCase() === (userForm.value.username || '').toLowerCase())
);

function resetUserForm() {
  userForm.value = {
    username: '',
    display_name: '',
    role: 'viewer',
    auth_type: 'local',
    password: '',
    generate_password: true,
    allowed_exporters: [],
    allowed_subnets: []
  };
}

function editUser(u) {
  userForm.value = {
    username: u.username,
    display_name: u.display_name || '',
    role: u.role || 'viewer',
    auth_type: u.auth_type || 'local',
    password: '',
    generate_password: false,
    allowed_exporters: [...(u.allowed_exporters || [])],
    allowed_subnets: [...(u.allowed_subnets || [])]
  };
}

async function fetchUsers() {
  try {
    const res = await apiJson('/config/users');
    if (res.code === 0) users.value = res.data || [];
  } catch {
    // ignore
  }
}

async function saveUser() {
  if (!userForm.value.username) {
    store.showToast('请输入用户名', 'warning');
    return;
  }
  if (!isEditingExisting.value && userForm.value.auth_type === 'local') {
    if (!userForm.value.generate_password && (!userForm.value.password || userForm.value.password.length < 8)) {
      store.showToast('新建本地账号必须输入不少于 8 位密码，或勾选自动生成强密码', 'warning');
      return;
    }
  }
  try {
    const res = await apiJson('/config/users', { method: 'POST', body: JSON.stringify(userForm.value) });
    if (res.code === 0) {
      store.showToast('账号配置保存生效', 'success');
      if (res.data?.generated_password) {
        generatedPwdBanner.value = {
          username: res.data.username,
          password: res.data.generated_password
        };
      }
      resetUserForm();
      await fetchUsers();
    } else {
      store.showToast(res.message || '保存失败', 'danger');
    }
  } catch (e) {
    store.showToast(`保存失败: ${e.message}`, 'danger');
  }
}

async function deleteUser(username) {
  if (!confirm(`确认永久删除账号 ${username} 吗？`)) return;
  const res = await apiJson(`/config/users/${encodeURIComponent(username)}`, { method: 'DELETE' });
  store.showToast(res.message || '删除结果', res.code === 0 ? 'success' : 'danger');
  if (res.code === 0) fetchUsers();
}

async function copyPwd(txt) {
  try {
    await navigator.clipboard?.writeText(txt);
    store.showToast('随机密码已复制到剪贴板', 'success');
  } catch {
    store.showToast('请手动选中并复制上方密码', 'info');
  }
}

function getSelectedSections() {
  const s = [];
  if (exportSections.value.accounts) s.push('accounts');
  if (exportSections.value.snmp_api) s.push('snmp_api');
  if (exportSections.value.ipam) s.push('ipam');
  return s;
}

async function exportBundle() {
  const sec = getSelectedSections();
  if (!sec.length) {
    store.showToast('请至少勾选一个配置模块', 'warning');
    return;
  }
  const res = await apiJson(`/config/export?sections=${sec.join(',')}`);
  if (res.code === 0 && res.data) {
    const blob = new Blob([JSON.stringify(res.data, null, 2)], { type: 'application/json' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = `netflow_pro_config_${new Date().toISOString().slice(0, 10)}.json`;
    a.click();
    URL.revokeObjectURL(url);
    store.showToast('配置包导出成功', 'success');
  } else {
    store.showToast(res.message || '导出失败', 'danger');
  }
}

function downloadTemplate() {
  const tpl = {
    version: '2.0',
    exported_at: new Date().toISOString(),
    accounts: {
      users: [
        { username: 'netops_demo', display_name: '运维示例账号', role: 'admin', auth_type: 'local', password: 'NetFlow@Demo2026' },
        { username: 'noc_viewer', display_name: '值班只读示例', role: 'viewer', auth_type: 'local', password: 'NetFlow@Viewer26', allowed_subnets: ['10.36.0.0/16'] }
      ],
      ldap_enabled: false,
      ldap_url: 'ldap://ad.example.com:389',
      ldap_base_dn: 'DC=example,DC=com',
      ldap_user_filter: '(&(objectClass=user)(sAMAccountName=%s))',
      ldap_default_role: 'viewer'
    },
    snmp_api: {
      port_scan_threshold: 100,
      silence_minutes: 5,
      exporters: [],
      interfaces: [],
      app_mappings: [{ proto: 6, port: 443, app_name: 'HTTPS', category: 'Web' }]
    },
    ipam: {
      subnets: [{ group_id: 1, group_name: 'Demo-RD-VLAN10', cidr: '10.36.10.0/24', department: 'R&D', source: 'Local', site: 'CQ-IDC' }],
      hosts: []
    }
  };
  const blob = new Blob([JSON.stringify(tpl, null, 2)], { type: 'application/json' });
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = 'netflow_pro_template.json';
  a.click();
  URL.revokeObjectURL(url);
}

function onFileSelect(e) {
  const file = e.target.files?.[0];
  if (!file) return;
  importFileName.value = file.name;
  const reader = new FileReader();
  reader.onload = () => {
    try {
      const obj = JSON.parse(String(reader.result || '{}'));
      pendingBundle.value = obj;
      importSummary.value = {
        users: obj.accounts?.users?.length || 0,
        exporters: obj.snmp_api?.exporters?.length || 0,
        interfaces: obj.snmp_api?.interfaces?.length || 0,
        apps: obj.snmp_api?.app_mappings?.length || 0,
        subnets: obj.ipam?.subnets?.length || 0,
        hosts: obj.ipam?.hosts?.length || 0
      };
    } catch {
      pendingBundle.value = null;
      importSummary.value = null;
      store.showToast('JSON 格式解析失败，请检查文件', 'danger');
    }
  };
  reader.readAsText(file);
}

async function importBundle() {
  if (!pendingBundle.value) return;
  const sec = getSelectedSections();
  if (!sec.length) {
    store.showToast('请选择要导入恢复的模块', 'warning');
    return;
  }
  importing.value = true;
  try {
    const res = await apiJson(`/config/import?sections=${sec.join(',')}`, {
      method: 'POST',
      body: JSON.stringify(pendingBundle.value)
    });
    store.showToast(res.message || '导入完成', res.code === 0 ? 'success' : 'danger');
    if (res.code === 0) {
      await Promise.all([store.fetchSharedCatalogs(), fetchUsers()]);
    }
  } finally {
    importing.value = false;
  }
}

onMounted(fetchUsers);
</script>
