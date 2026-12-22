<template>
  <div class="d-flex flex-column gap-3">
    <div class="glass-card py-2 px-3">
      <div class="d-flex flex-wrap gap-2">
        <button
          v-for="tab in TABS"
          :key="tab.id"
          type="button"
          class="btn btn-sm"
          :class="activeTab === tab.id ? 'btn-primary fw-semibold' : 'btn-outline-secondary'"
          @click="activeTab = tab.id"
        >
          <i class="fas me-1" :class="tab.icon"></i>{{ tab.label }}
        </button>
      </div>
    </div>

    <EmailSmtpTab v-if="activeTab === 'smtp'" />
    <EmailConditionsTab v-else-if="activeTab === 'conditions'" />
    <EmailGroupsTab v-else-if="activeTab === 'groups'" />
    <EmailTemplatesTab v-else-if="activeTab === 'templates'" />
    <EmailTestTab v-else-if="activeTab === 'test'" />
    <EmailHistorySilenceTab v-else-if="activeTab === 'history'" />
  </div>
</template>

<script setup>
import { ref } from 'vue';
import EmailSmtpTab from '../components/email/EmailSmtpTab.vue';
import EmailConditionsTab from '../components/email/EmailConditionsTab.vue';
import EmailGroupsTab from '../components/email/EmailGroupsTab.vue';
import EmailTemplatesTab from '../components/email/EmailTemplatesTab.vue';
import EmailTestTab from '../components/email/EmailTestTab.vue';
import EmailHistorySilenceTab from '../components/email/EmailHistorySilenceTab.vue';

const activeTab = ref('smtp');
const TABS = [
  { id: 'smtp', label: '1. SMTP 邮箱配置', icon: 'fa-server' },
  { id: 'conditions', label: '2. 触发条件与级别', icon: 'fa-filter' },
  { id: 'groups', label: '3. 通知人员组', icon: 'fa-users' },
  { id: 'templates', label: '4. 告警邮件模板', icon: 'fa-file-code' },
  { id: 'test', label: '5. 测试发送验证', icon: 'fa-vial' },
  { id: 'history', label: '6. 发送历史与静默', icon: 'fa-history' }
];
</script>
