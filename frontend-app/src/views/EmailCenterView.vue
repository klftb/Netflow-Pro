<template>
  <div class="d-flex flex-column gap-3">
    <div class="glass-card py-2 px-3 d-flex flex-column gap-2">
      <div class="d-flex justify-content-between align-items-center flex-wrap gap-2">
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
        <button
          v-if="store.isAdmin.value"
          type="button"
          class="btn btn-sm btn-outline-primary text-nowrap"
          @click="$emit('go-rules')"
        >
          <i class="fas fa-sliders-h me-1"></i>前往策略绑定邮件条件
        </button>
      </div>
      <div class="small text-muted-custom">
        配置顺序：先维护 <strong>1. 告警通知模板</strong> 与 <strong>2. 告警通知人员组</strong>，再前往「告警规则与通知策略」按策略绑定告警条件、邮件触发条件、模板与人员组。
      </div>
    </div>

    <EmailTemplatesTab v-if="activeTab === 'templates'" />
    <EmailGroupsTab v-else-if="activeTab === 'groups'" />
    <EmailSmtpTab v-else-if="activeTab === 'smtp'" />
    <EmailConditionsTab v-else-if="activeTab === 'conditions'" />
    <EmailTestTab v-else-if="activeTab === 'test'" />
    <EmailHistorySilenceTab v-else-if="activeTab === 'history'" />
  </div>
</template>

<script setup>
import { ref, watch } from 'vue';
import { useAppStore } from '../store/useAppStore';
import EmailTemplatesTab from '../components/email/EmailTemplatesTab.vue';
import EmailGroupsTab from '../components/email/EmailGroupsTab.vue';
import EmailSmtpTab from '../components/email/EmailSmtpTab.vue';
import EmailConditionsTab from '../components/email/EmailConditionsTab.vue';
import EmailTestTab from '../components/email/EmailTestTab.vue';
import EmailHistorySilenceTab from '../components/email/EmailHistorySilenceTab.vue';

const props = defineProps({
  initialTab: { type: String, default: 'templates' }
});
defineEmits(['go-rules']);

const store = useAppStore();
const activeTab = ref(props.initialTab || 'templates');

watch(() => props.initialTab, (val) => {
  if (val) activeTab.value = val;
});

const TABS = [
  { id: 'templates', label: '1. 告警通知模板', icon: 'fa-file-code' },
  { id: 'groups', label: '2. 告警通知人员组', icon: 'fa-users' },
  { id: 'smtp', label: '3. SMTP 邮箱配置', icon: 'fa-server' },
  { id: 'conditions', label: '4. 全局默认兜底', icon: 'fa-filter' },
  { id: 'test', label: '5. 测试发送验证', icon: 'fa-vial' },
  { id: 'history', label: '6. 发送历史与静默', icon: 'fa-history' }
];
</script>
