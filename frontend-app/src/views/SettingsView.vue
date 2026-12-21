<template>
  <div class="d-flex flex-column gap-3">
    <div class="glass-card py-2 px-3 d-flex justify-content-between align-items-center flex-wrap gap-2">
      <div class="btn-group btn-group-sm flex-wrap">
        <button class="btn" :class="subTab === 'apps' ? 'btn-primary' : 'btn-outline-secondary'" @click="subTab = 'apps'">
          <i class="fas fa-cubes me-1"></i>应用端口与 SNMP
        </button>
        <button class="btn" :class="subTab === 'api' ? 'btn-primary' : 'btn-outline-secondary'" @click="subTab = 'api'">
          <i class="fas fa-plug me-1"></i>第三方 API 与 LDAP
        </button>
        <button class="btn" :class="subTab === 'system' ? 'btn-primary' : 'btn-outline-secondary'" @click="subTab = 'system'">
          <i class="fas fa-stethoscope me-1"></i>服务运维与一键巡检
        </button>
        <button class="btn" :class="subTab === 'backup' ? 'btn-primary' : 'btn-outline-secondary'" @click="subTab = 'backup'">
          <i class="fas fa-users-cog me-1"></i>账号分权与配置备份
        </button>
        <button class="btn" :class="subTab === 'audit' ? 'btn-primary' : 'btn-outline-secondary'" @click="subTab = 'audit'">
          <i class="fas fa-clipboard-list me-1"></i>安全审计日志
        </button>
      </div>
    </div>

    <SettingsAppsAndSnmp v-if="subTab === 'apps'" />
    <SettingsIntegrations v-else-if="subTab === 'api'" />
    <SettingsSystemOps v-else-if="subTab === 'system'" />
    <SettingsUsersAndBackup v-else-if="subTab === 'backup'" />
    <SettingsAuditLogs v-else-if="subTab === 'audit'" />
  </div>
</template>

<script setup>
import { ref } from 'vue';
import SettingsAppsAndSnmp from '../components/settings/SettingsAppsAndSnmp.vue';
import SettingsIntegrations from '../components/settings/SettingsIntegrations.vue';
import SettingsSystemOps from '../components/settings/SettingsSystemOps.vue';
import SettingsUsersAndBackup from '../components/settings/SettingsUsersAndBackup.vue';
import SettingsAuditLogs from '../components/settings/SettingsAuditLogs.vue';

const subTab = ref('apps');
</script>
