<template>
  <div class="login-overlay">
    <div class="login-card">
      <div class="text-center mb-4">
        <div
          class="d-inline-flex align-items-center justify-content-center mb-3"
          style="width: 68px; height: 68px; border-radius: 16px; background: #ffffff; padding: 10px; box-shadow: 0 6px 18px rgba(15, 23, 42, 0.16); border: 1px solid rgba(15, 23, 42, 0.08);"
        >
          <img :src="logoMarkUrl" alt="NetFlow Pro" style="width: 100%; height: 100%; object-fit: contain; display: block;" />
        </div>
        <h4 class="fw-bold mb-1" style="color: var(--text-main);">NetFlow Pro 监控中心</h4>
        <div class="small text-muted-custom">企业级全维网络流分析与 95 计费治理平台</div>
      </div>

      <form @submit.prevent="submitLogin">
        <div class="mb-3">
          <label class="form-label small fw-bold text-muted-custom">用户名 / AD 域账号</label>
          <div class="input-group input-group-sm">
            <span class="input-group-text" style="background: var(--input-bg); border-color: var(--input-border); color: var(--text-muted);">
              <i class="fas fa-user"></i>
            </span>
            <input v-model.trim="username" type="text" class="form-control" placeholder="输入 admin 或 AD 域账号" autocomplete="username" autofocus />
          </div>
        </div>

        <div class="mb-3">
          <label class="form-label small fw-bold text-muted-custom">登录密码</label>
          <div class="input-group input-group-sm">
            <span class="input-group-text" style="background: var(--input-bg); border-color: var(--input-border); color: var(--text-muted);">
              <i class="fas fa-lock"></i>
            </span>
            <input v-model="password" :type="showPwd ? 'text' : 'password'" class="form-control" placeholder="请输入登录密码" autocomplete="current-password" />
            <button type="button" class="btn btn-outline-secondary" @click="showPwd = !showPwd" tabindex="-1">
              <i :class="showPwd ? 'fas fa-eye-slash' : 'fas fa-eye'"></i>
            </button>
          </div>
        </div>

        <div v-if="errorMsg" class="alert alert-danger py-2 px-3 small mb-3">
          <i class="fas fa-exclamation-circle me-1"></i>{{ errorMsg }}
        </div>

        <button id="btnLoginSubmit" type="submit" class="btn btn-primary w-100 fw-semibold py-2" :disabled="loading">
          <span v-if="loading" class="spinner-border spinner-border-sm me-2"></span>
          <i v-else class="fas fa-sign-in-alt me-2"></i>
          {{ loading ? '正在验证身份...' : '安全登录系统' }}
        </button>
      </form>

      <div class="mt-3 pt-3 border-top text-center small text-muted-custom" :style="{ borderColor: 'var(--border-color)' }">
        <i class="fas fa-shield-alt text-muted-custom me-1"></i>支持本地 RBAC 账号与企业 AD/LDAP 域控统一认证
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref } from 'vue';
import { apiJson } from '../utils/api';
import { useAppStore } from '../store/useAppStore';
import logoMarkUrl from '../assets/logo-mark.png';

const store = useAppStore();
const username = ref('');
const password = ref('');
const showPwd = ref(false);
const loading = ref(false);
const errorMsg = ref('');

async function submitLogin() {
  errorMsg.value = '';
  if (!username.value || !password.value) {
    errorMsg.value = '请输入用户名和密码';
    return;
  }
  loading.value = true;
  try {
    const res = await apiJson('/auth/login', {
      method: 'POST',
      body: JSON.stringify({ username: username.value, password: password.value })
    });
    if (res.code === 0 && res.data && res.data.token) {
      await store.completeLogin(res.data);
      password.value = '';
      store.showToast(`欢迎回来，${res.data.user?.display_name || res.data.user?.username}`, 'success');
    } else {
      errorMsg.value = res.message || '登录失败，请核对账号或密码';
    }
  } catch (e) {
    errorMsg.value = `登录请求异常: ${e.message}`;
  } finally {
    loading.value = false;
  }
}
</script>
