<template>
  <aside class="app-sidebar" :class="{ collapsed: store.state.sidebarCollapsed }">
    <div class="sidebar-brand">
      <div
        class="d-inline-flex align-items-center justify-content-center flex-shrink-0"
        style="width: 34px; height: 34px; border-radius: 9px; background: #ffffff; padding: 4px; box-shadow: 0 2px 6px rgba(15, 23, 42, 0.14); border: 1px solid rgba(15, 23, 42, 0.08);"
      >
        <img :src="logoMarkUrl" alt="NetFlow Pro" style="width: 100%; height: 100%; object-fit: contain; display: block;" />
      </div>
      <div class="sidebar-text" v-show="!store.state.sidebarCollapsed">
        <div class="fw-bold" style="color: var(--text-main); font-size: 1rem;">NetFlow Pro</div>
        <div style="font-size: 0.72rem; color: var(--text-muted);">Enterprise v2.1</div>
      </div>
    </div>

    <ul class="sidebar-nav">
      <li>
        <button class="sidebar-btn" :class="{ active: store.state.activeNav === 'dashboard' }" @click="store.switchNav('dashboard')" title="全网流量分析大屏">
          <i class="fas fa-tachometer-alt"></i>
          <span class="sidebar-text" v-if="!store.state.sidebarCollapsed">全网流量分析大屏</span>
        </button>
      </li>
      <li>
        <button class="sidebar-btn" :class="{ active: store.state.activeNav === 'monitor' }" @click="store.switchNav('monitor')" title="设备与接口监控">
          <i class="fas fa-server"></i>
          <span class="sidebar-text d-flex align-items-center justify-content-between flex-grow-1" v-if="!store.state.sidebarCollapsed">
            <span>设备与接口监控</span>
            <span class="badge bg-info-subtle text-info rounded-pill" style="font-size: 0.7rem;">{{ deviceCount }}</span>
          </span>
        </button>
      </li>
      <li>
        <button class="sidebar-btn" :class="{ active: store.state.activeNav === 'traffic_analysis' }" @click="store.switchNav('traffic_analysis')" title="接口会话透视">
          <i class="fas fa-microscope"></i>
          <span class="sidebar-text" v-if="!store.state.sidebarCollapsed">接口会话透视</span>
        </button>
      </li>
      <li>
        <button class="sidebar-btn" :class="{ active: store.state.activeNav === 'network' }" @click="store.switchNav('network')" title="业务网段与 IPAM">
          <i class="fas fa-sitemap"></i>
          <span class="sidebar-text" v-if="!store.state.sidebarCollapsed">业务网段与 IPAM</span>
        </button>
      </li>
      <li>
        <button class="sidebar-btn" :class="{ active: store.state.activeNav === 'alerts' }" @click="store.switchNav('alerts')" title="告警中心与 IP 排查">
          <i class="fas fa-bell"></i>
          <span class="sidebar-text d-flex align-items-center justify-content-between flex-grow-1" v-if="!store.state.sidebarCollapsed">
            <span>告警与 IP 排查</span>
            <span v-if="activeAlerts > 0" class="badge bg-danger rounded-pill" style="font-size: 0.7rem;">{{ activeAlerts }}</span>
          </span>
        </button>
      </li>
      <li>
        <button class="sidebar-btn" :class="{ active: store.state.activeNav === 'billing' }" @click="store.switchNav('billing')" title="95 峰值计费报表">
          <i class="fas fa-file-invoice-dollar"></i>
          <span class="sidebar-text" v-if="!store.state.sidebarCollapsed">95 峰值计费报表</span>
        </button>
      </li>
      <li v-if="store.isAdmin.value">
        <button class="sidebar-btn" :class="{ active: store.state.activeNav === 'settings' }" @click="store.switchNav('settings')" title="系统配置与审计">
          <i class="fas fa-sliders-h"></i>
          <span class="sidebar-text" v-if="!store.state.sidebarCollapsed">系统配置与审计</span>
        </button>
      </li>
    </ul>

    <div class="pt-3 border-top d-flex flex-column gap-2" :style="{ borderColor: 'var(--border-color)' }">
      <button class="sidebar-btn" @click="store.toggleTheme" title="切换暗色/亮色主题">
        <i :class="store.state.isDark ? 'fas fa-sun text-warning' : 'fas fa-moon text-primary'"></i>
        <span class="sidebar-text" v-if="!store.state.sidebarCollapsed">{{ store.state.isDark ? '切换亮色主题' : '切换深色主题' }}</span>
      </button>
      <button class="sidebar-btn" @click="store.toggleSidebar" title="折叠/展开导航栏">
        <i :class="store.state.sidebarCollapsed ? 'fas fa-angles-right' : 'fas fa-angles-left'"></i>
        <span class="sidebar-text" v-if="!store.state.sidebarCollapsed">收起侧边栏</span>
      </button>
    </div>
  </aside>
</template>

<script setup>
import { computed } from 'vue';
import { useAppStore } from '../store/useAppStore';
import logoMarkUrl from '../assets/logo-mark.png';

const store = useAppStore();
const deviceCount = computed(() => (store.state.deviceOverviewList || []).length || (store.state.exporterList || []).length);
const activeAlerts = computed(() => Number(store.state.alertSummary?.total_active || 0));
</script>
