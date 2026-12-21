<template>
  <header class="top-header">
    <div class="d-flex align-items-center gap-3">
      <div>
        <h6 class="mb-0 fw-bold" style="color: var(--text-main);">{{ pageTitle }}</h6>
        <div class="text-muted-custom" style="font-size: 0.75rem;">{{ pageSubtitle }}</div>
      </div>
    </div>

    <div class="d-flex align-items-center gap-2 flex-wrap">
      <!-- Quick IP Trace Jump -->
      <div class="input-group input-group-sm" style="width: 220px;">
        <span class="input-group-text" style="background: var(--input-bg); border-color: var(--input-border); color: var(--text-muted);">
          <i class="fas fa-search-location"></i>
        </span>
        <input
          v-model="store.state.quickHeaderIp"
          type="text"
          class="form-control font-monospace"
          placeholder="输入 IP 一键追踪详情..."
          @keyup.enter="store.jumpToIpInspector(store.state.quickHeaderIp)"
        />
        <button class="btn btn-outline-info" type="button" title="前往 IP 排查画像" @click="store.jumpToIpInspector(store.state.quickHeaderIp)">
          追查
        </button>
      </div>

      <!-- Auto Refresh Duty Toggle (Phase 2.4) -->
      <div class="input-group input-group-sm" style="width: auto;" title="值守自动轮询刷新间隔">
        <span class="input-group-text" style="background: var(--input-bg); border-color: var(--input-border); color: var(--text-muted);">
          <i class="fas fa-clock" :class="{ 'text-success': store.state.autoRefreshSec > 0 }"></i>
        </span>
        <select
          class="form-select form-select-sm"
          :value="store.state.autoRefreshSec"
          @change="store.setAutoRefresh($event.target.value)"
          style="width: 100px;"
        >
          <option value="0">自动: 关闭</option>
          <option value="15">每 15s</option>
          <option value="30">每 30s</option>
          <option value="60">每 1m</option>
        </select>
      </div>

      <button class="btn btn-outline-primary btn-sm" type="button" @click="store.triggerRefresh()" title="立即刷新当前页面数据">
        <i class="fas fa-sync-alt me-1"></i>刷新
      </button>

      <!-- Current User & RBAC Role Badge (Phase 3.1) -->
      <div class="dropdown">
        <button
          class="btn btn-sm btn-outline-secondary dropdown-toggle d-flex align-items-center gap-2"
          type="button"
          data-bs-toggle="dropdown"
          aria-expanded="false"
        >
          <i class="fas fa-user-shield text-info"></i>
          <span class="fw-bold">{{ store.state.currentUser?.display_name || store.state.currentUser?.username || '用户' }}</span>
          <span class="badge" :class="roleBadgeClass">{{ store.userRoleLabel.value }}</span>
        </button>
        <ul class="dropdown-menu dropdown-menu-end shadow-lg" style="background: var(--bg-card); border-color: var(--border-color); font-size: 0.85rem;">
          <li class="px-3 py-2 border-bottom" :style="{ borderColor: 'var(--border-color)' }">
            <div class="small fw-bold" style="color: var(--text-main);">账号: {{ store.state.currentUser?.username }}</div>
            <div class="small text-muted-custom">认证源: {{ store.state.currentUser?.auth_type === 'ldap' ? '企业 AD/LDAP' : '本地数据库' }}</div>
          </li>
          <li v-if="store.state.currentUser?.auth_type !== 'ldap'">
            <button class="dropdown-item py-2" style="color: var(--text-main);" @click="store.state.showChangePwdModal = true">
              <i class="fas fa-key me-2 text-warning"></i>修改登录密码
            </button>
          </li>
          <li>
            <button class="dropdown-item py-2 text-danger" @click="store.logout('您已安全退出登录')">
              <i class="fas fa-sign-out-alt me-2"></i>安全退出登录
            </button>
          </li>
        </ul>
      </div>
    </div>
  </header>
</template>

<script setup>
import { computed } from 'vue';
import { useAppStore } from '../store/useAppStore';

const store = useAppStore();

const NAV_META = {
  dashboard: ['全网流量分析大屏 (Global Overview)', '全局速率趋势、TopN 热点分布与 Sankey 路径拓扑'],
  monitor: ['网络设备与接口监控 (Device Monitor)', '并发状态监测、采样率倍率校准与端口带宽视图'],
  traffic_analysis: ['接口与五元组会话透视 (Deep Flow Analysis)', '指定网元接口颗粒度筛选、多列排序与完整 CSV 导出'],
  network: ['业务网段划分与 IPAM 资产库', 'NetBox 部门/机房联动与 32 位主机名实时映射'],
  alerts: ['告警中心与内网 IP 流量追溯 (Alerts & IP Inspector)', '异常行为秒级告警、Top Offender 溯源与 Webhook 联动'],
  billing: ['NetBox 部门与机房 95 峰值计费报表', '按部门/机房/网段生成日/周/月 95 峰值报表及 CSV/HTML/PDF 导出'],
  settings: ['系统运维配置、账号分权与操作审计', '协议映射、第三方集成、服务重启、健康巡检、RBAC 账号与安全审计日志']
};

const pageTitle = computed(() => (NAV_META[store.state.activeNav] || NAV_META.dashboard)[0]);
const pageSubtitle = computed(() => (NAV_META[store.state.activeNav] || NAV_META.dashboard)[1]);

const roleBadgeClass = computed(() => {
  if (store.isAdmin.value) return 'bg-danger-subtle text-danger border border-danger';
  if (store.state.currentUser?.auth_type === 'ldap') return 'bg-info-subtle text-info border border-info';
  return 'bg-secondary-subtle text-secondary border border-secondary';
});
</script>
