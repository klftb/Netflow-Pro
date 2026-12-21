<template>
  <div class="d-flex flex-column gap-3">
    <!-- LibreNMS & NetBox -->
    <div class="glass-card">
      <div class="d-flex justify-content-between align-items-center mb-3">
        <h6 class="mb-0 fw-bold"><i class="fas fa-plug text-info me-2"></i>LibreNMS 与 NetBox IPAM 第三方 API 集成</h6>
        <button class="btn btn-sm btn-primary" :disabled="saving" @click="save">
          <i class="fas fa-save me-1"></i>保存并热生效 API 配置
        </button>
      </div>

      <div class="row g-3">
        <div class="col-md-6">
          <label class="form-label small fw-bold text-muted-custom">LibreNMS API URL</label>
          <input v-model.trim="form.librenms_url" type="text" class="form-control form-control-sm font-monospace" placeholder="http://librenms.example.com/api/v0" />
        </div>
        <div class="col-md-6">
          <label class="form-label small fw-bold text-muted-custom">LibreNMS X-Auth-Token</label>
          <div class="input-group input-group-sm">
            <input v-model="form.librenms_token" :type="showLibre ? 'text' : 'password'" class="form-control font-monospace" />
            <button class="btn btn-outline-secondary" type="button" @click="showLibre = !showLibre"><i :class="showLibre ? 'fas fa-eye-slash' : 'fas fa-eye'"></i></button>
            <button class="btn btn-outline-info" type="button" @click="testLibre">测试连通</button>
          </div>
        </div>

        <div class="col-md-6">
          <label class="form-label small fw-bold text-muted-custom">NetBox API URL</label>
          <input v-model.trim="form.netbox_url" type="text" class="form-control form-control-sm font-monospace" placeholder="http://netbox.example.com/api/" />
        </div>
        <div class="col-md-6">
          <label class="form-label small fw-bold text-muted-custom">NetBox API Token</label>
          <div class="input-group input-group-sm">
            <input v-model="form.netbox_token" :type="showNetbox ? 'text' : 'password'" class="form-control font-monospace" />
            <button class="btn btn-outline-secondary" type="button" @click="showNetbox = !showNetbox"><i :class="showNetbox ? 'fas fa-eye-slash' : 'fas fa-eye'"></i></button>
            <button class="btn btn-outline-info" type="button" @click="testNetbox">测试连通</button>
          </div>
        </div>
      </div>
    </div>

    <!-- AD / LDAP -->
    <div class="glass-card">
      <div class="d-flex justify-content-between align-items-center mb-3">
        <div class="d-flex align-items-center gap-3">
          <h6 class="mb-0 fw-bold"><i class="fas fa-users-cog text-warning me-2"></i>企业 Active Directory / LDAP 域控认证</h6>
          <div class="form-check form-switch mb-0">
            <input id="chkLdapEnabled" v-model="form.ldap_enabled" class="form-check-input" type="checkbox" />
            <label class="form-check-label small fw-bold" for="chkLdapEnabled">启用 LDAP</label>
          </div>
        </div>
        <div class="d-flex gap-2">
          <button class="btn btn-sm btn-outline-warning" @click="testLdap"><i class="fas fa-plug me-1"></i>测试 LDAP 连接</button>
          <button class="btn btn-sm btn-primary" :disabled="saving" @click="save"><i class="fas fa-save me-1"></i>保存域配置</button>
        </div>
      </div>

      <div class="row g-3">
        <div class="col-md-6">
          <label class="form-label small fw-bold text-muted-custom">LDAP 服务器地址</label>
          <input v-model.trim="form.ldap_url" type="text" class="form-control form-control-sm font-monospace" placeholder="ldap://ad.example.com:389" />
        </div>
        <div class="col-md-6">
          <label class="form-label small fw-bold text-muted-custom">Base DN</label>
          <input v-model.trim="form.ldap_base_dn" type="text" class="form-control form-control-sm font-monospace" placeholder="DC=example,DC=com" />
        </div>
        <div class="col-md-6">
          <label class="form-label small fw-bold text-muted-custom">Bind DN</label>
          <input v-model.trim="form.ldap_bind_dn" type="text" class="form-control form-control-sm font-monospace" />
        </div>
        <div class="col-md-6">
          <label class="form-label small fw-bold text-muted-custom">Bind 密码</label>
          <div class="input-group input-group-sm">
            <input v-model="form.ldap_bind_password" :type="showLdapPwd ? 'text' : 'password'" class="form-control font-monospace" />
            <button class="btn btn-outline-secondary" type="button" @click="showLdapPwd = !showLdapPwd"><i :class="showLdapPwd ? 'fas fa-eye-slash' : 'fas fa-eye'"></i></button>
          </div>
        </div>
        <div class="col-md-6">
          <label class="form-label small fw-bold text-muted-custom">用户过滤规则 (User Filter)</label>
          <input v-model.trim="form.ldap_user_filter" type="text" class="form-control form-control-sm font-monospace" />
        </div>
        <div class="col-md-6">
          <label class="form-label small fw-bold text-muted-custom">域用户默认角色</label>
          <select v-model="form.ldap_default_role" class="form-select form-select-sm">
            <option value="viewer">只读用户 (viewer) — 推荐默认</option>
            <option value="admin">系统管理员 (admin)</option>
          </select>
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
const showLibre = ref(false);
const showNetbox = ref(false);
const showLdapPwd = ref(false);

const form = ref({
  librenms_url: '',
  librenms_token: '',
  netbox_url: '',
  netbox_token: '',
  ldap_enabled: false,
  ldap_url: '',
  ldap_base_dn: '',
  ldap_bind_dn: '',
  ldap_bind_password: '',
  ldap_user_filter: '(&(objectClass=user)(sAMAccountName=%s))',
  ldap_default_role: 'viewer'
});

async function load() {
  const res = await apiJson('/config/api-settings');
  if (res.code === 0 && res.data) {
    form.value = { ...form.value, ...res.data };
  }
}

async function save() {
  saving.value = true;
  try {
    const res = await apiJson('/config/api-settings', { method: 'POST', body: JSON.stringify(form.value) });
    store.showToast(res.code === 0 ? '第三方集成配置已保存生效' : res.message || '保存失败', res.code === 0 ? 'success' : 'danger');
    if (res.code === 0) await load();
  } finally {
    saving.value = false;
  }
}

async function testLibre() {
  const res = await apiJson('/config/librenms/test', {
    method: 'POST',
    body: JSON.stringify({ url: form.value.librenms_url, token: form.value.librenms_token })
  });
  store.showToast(res.message || 'LibreNMS 测试完成', res.code === 0 ? 'success' : 'danger');
}

async function testNetbox() {
  const res = await apiJson('/config/netbox/test', {
    method: 'POST',
    body: JSON.stringify({ url: form.value.netbox_url, token: form.value.netbox_token })
  });
  store.showToast(res.message || 'NetBox 测试完成', res.code === 0 ? 'success' : 'danger');
}

async function testLdap() {
  const res = await apiJson('/config/ldap/test', {
    method: 'POST',
    body: JSON.stringify({
      url: form.value.ldap_url,
      base_dn: form.value.ldap_base_dn,
      bind_dn: form.value.ldap_bind_dn,
      bind_password: form.value.ldap_bind_password,
      user_filter: form.value.ldap_user_filter
    })
  });
  store.showToast(res.message || 'LDAP 测试完成', res.code === 0 ? 'success' : 'danger');
}

onMounted(load);
</script>
