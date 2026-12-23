<template>
  <div class="glass-card">
    <div class="d-flex justify-content-between align-items-center mb-3 flex-wrap gap-2">
      <div>
        <h6 class="fw-bold mb-1"><i class="fas fa-server text-muted-custom me-2"></i>3. SMTP 邮箱服务器配置</h6>
        <div class="small text-muted-custom">所有参数持久化保存于数据库，密码经脱敏回显，留空或保持掩码不覆盖原密码。</div>
      </div>
      <button v-if="store.isAdmin.value" class="btn btn-sm btn-primary" :disabled="saving" @click="save">
        <span v-if="saving" class="spinner-border spinner-border-sm me-1"></span>
        <i v-else class="fas fa-save me-1"></i>保存 SMTP 配置
      </button>
    </div>

    <div class="row g-3">
      <div class="col-md-6">
        <label class="form-label small fw-bold text-muted-custom">SMTP 服务器地址 *</label>
        <input v-model.trim="form.smtp_host" type="text" class="form-control form-control-sm font-monospace" placeholder="如: mail.example.com" />
      </div>
      <div class="col-md-3">
        <label class="form-label small fw-bold text-muted-custom">端口</label>
        <input v-model.number="form.smtp_port" type="number" min="1" max="65535" class="form-control form-control-sm font-monospace" placeholder="587" />
      </div>
      <div class="col-md-3">
        <label class="form-label small fw-bold text-muted-custom">加密模式</label>
        <select v-model="form.smtp_tls" class="form-select form-select-sm">
          <option value="none">无加密 (None / 内网 25 中继)</option>
          <option value="starttls">STARTTLS (推荐 587 / 25)</option>
          <option value="ssl">SSL/TLS 隐式加密 (465)</option>
        </select>
      </div>
      <div class="col-md-4">
        <label class="form-label small fw-bold text-muted-custom">发件人邮箱 (From) *</label>
        <input v-model.trim="form.smtp_from" type="text" class="form-control form-control-sm font-monospace" placeholder="netflow@example.com" />
      </div>
      <div class="col-md-4">
        <label class="form-label small fw-bold text-muted-custom">认证用户名（免认证留空）</label>
        <input v-model.trim="form.smtp_user" type="text" class="form-control form-control-sm font-monospace" placeholder="留空表示匿名中继" />
      </div>
      <div class="col-md-4">
        <label class="form-label small fw-bold text-muted-custom">密码 / 授权码</label>
        <div class="input-group input-group-sm">
          <input v-model="form.smtp_password" :type="showPwd ? 'text' : 'password'" class="form-control font-monospace" placeholder="留空保留原密码" />
          <button class="btn btn-outline-secondary" type="button" @click="showPwd = !showPwd">
            <i :class="showPwd ? 'fas fa-eye-slash' : 'fas fa-eye'"></i>
          </button>
        </div>
      </div>
      <div class="col-12">
        <label class="form-label small fw-bold text-muted-custom">站点访问地址（用于告警邮件直达 IP 画像深链）</label>
        <input v-model.trim="form.public_base_url" type="text" class="form-control form-control-sm font-monospace" placeholder="例: http://netflow.example.com:8080" />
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
const showPwd = ref(false);
const form = ref({
  smtp_host: '',
  smtp_port: 25,
  smtp_tls: 'none',
  smtp_from: '',
  smtp_user: '',
  smtp_password: '',
  public_base_url: ''
});

async function load() {
  try {
    const res = await apiJson('/email-center/smtp');
    if (res.code === 0 && res.data) {
      Object.assign(form.value, {
        smtp_host: res.data.smtp_host || '',
        smtp_port: res.data.smtp_port || 587,
        smtp_tls: res.data.smtp_tls || 'starttls',
        smtp_from: res.data.smtp_from || '',
        smtp_user: res.data.smtp_user || '',
        smtp_password: res.data.smtp_password || '',
        public_base_url: res.data.public_base_url || ''
      });
    }
  } catch (e) {
    store.showToast(`加载 SMTP 配置失败: ${e.message}`, 'danger');
  }
}

async function save() {
  saving.value = true;
  try {
    const res = await apiJson('/email-center/smtp', { method: 'POST', body: JSON.stringify(form.value) });
    if (res.code === 0) {
      if (res.data) form.value.smtp_password = res.data.smtp_password || '';
      store.showToast(res.message || 'SMTP 配置已保存', 'success');
    } else {
      store.showToast(res.message || '保存失败', 'danger');
    }
  } catch (e) {
    store.showToast(`保存失败: ${e.message}`, 'danger');
  } finally {
    saving.value = false;
  }
}

onMounted(load);
</script>
