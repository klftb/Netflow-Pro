<template>
  <div v-if="store.state.showChangePwdModal" class="modal-backdrop-custom" @click.self="close">
    <div class="modal-panel-custom" style="max-width: 440px;">
      <div class="p-3 border-bottom d-flex justify-content-between align-items-center" :style="{ borderColor: 'var(--border-color)' }">
        <h6 class="mb-0 fw-bold"><i class="fas fa-key text-warning me-2"></i>修改登录密码</h6>
        <button type="button" class="btn-close" @click="close"></button>
      </div>

      <div class="p-3">
        <div class="mb-3">
          <label class="form-label small fw-bold text-muted-custom">当前原密码</label>
          <input v-model="oldPassword" type="password" class="form-control form-control-sm" placeholder="请输入原密码" />
        </div>
        <div class="mb-3">
          <label class="form-label small fw-bold text-muted-custom">新密码（至少 8 位）</label>
          <input v-model="newPassword" type="password" class="form-control form-control-sm" placeholder="请输入不少于 8 位的新密码" />
        </div>
        <div class="mb-2">
          <label class="form-label small fw-bold text-muted-custom">确认新密码</label>
          <input v-model="confirmPassword" type="password" class="form-control form-control-sm" placeholder="再次输入新密码" @keyup.enter="submit" />
        </div>
        <div v-if="errMsg" class="alert alert-danger py-2 px-3 small mt-2 mb-0">{{ errMsg }}</div>
      </div>

      <div class="p-3 border-top d-flex justify-content-end gap-2" :style="{ borderColor: 'var(--border-color)' }">
        <button type="button" class="btn btn-sm btn-outline-secondary" @click="close">取消</button>
        <button type="button" class="btn btn-sm btn-warning px-3 fw-bold" :disabled="saving" @click="submit">
          <span v-if="saving" class="spinner-border spinner-border-sm me-1"></span>
          确认修改密码
        </button>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref } from 'vue';
import { apiJson } from '../utils/api';
import { useAppStore } from '../store/useAppStore';

const store = useAppStore();
const oldPassword = ref('');
const newPassword = ref('');
const confirmPassword = ref('');
const errMsg = ref('');
const saving = ref(false);

function close() {
  store.state.showChangePwdModal = false;
  oldPassword.value = '';
  newPassword.value = '';
  confirmPassword.value = '';
  errMsg.value = '';
}

async function submit() {
  errMsg.value = '';
  if (!oldPassword.value || !newPassword.value) {
    errMsg.value = '请填写原密码和新密码';
    return;
  }
  if (newPassword.value.length < 8) {
    errMsg.value = '新密码长度不能少于 8 位';
    return;
  }
  if (newPassword.value !== confirmPassword.value) {
    errMsg.value = '两次输入的新密码不一致';
    return;
  }
  saving.value = true;
  try {
    const res = await apiJson('/auth/change-password', {
      method: 'POST',
      body: JSON.stringify({
        old_password: oldPassword.value,
        new_password: newPassword.value
      })
    });
    if (res.code === 0) {
      close();
      store.logout('密码已修改，请使用新密码重新登录');
    } else {
      errMsg.value = res.message || '修改失败';
    }
  } catch (e) {
    errMsg.value = `请求异常: ${e.message}`;
  } finally {
    saving.value = false;
  }
}
</script>
