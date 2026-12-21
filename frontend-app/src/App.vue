<template>
  <div>
    <!-- Login Screen -->
    <LoginOverlay v-if="!store.state.isLoggedIn" />

    <!-- Main Authenticated Workspace -->
    <div v-else class="app-layout">
      <SidebarNav />

      <main class="app-main" :class="{ 'sidebar-collapsed': store.state.sidebarCollapsed }">
        <TopHeader />

        <div class="content-body">
          <DashboardView v-if="store.state.activeNav === 'dashboard'" />
          <MonitorView v-else-if="store.state.activeNav === 'monitor'" />
          <TrafficAnalysisView v-else-if="store.state.activeNav === 'traffic_analysis'" />
          <NetworkView v-else-if="store.state.activeNav === 'network'" />
          <AlertsAndInspectorView v-else-if="store.state.activeNav === 'alerts'" />
          <BillingReportView v-else-if="store.state.activeNav === 'billing'" />
          <SettingsView v-else-if="store.state.activeNav === 'settings' && store.isAdmin.value" />
        </div>
      </main>
    </div>

    <!-- Shared Modals -->
    <ChangePasswordModal />
    <DeviceEditModal />

    <!-- Floating Toast Notification -->
    <div v-if="store.state.toast.visible" class="toast-banner" :class="toastClass">
      <i class="fas" :class="toastIcon"></i>
      <span class="flex-grow-1">{{ store.state.toast.message }}</span>
      <button type="button" class="btn-close btn-close-sm" @click="store.state.toast.visible = false"></button>
    </div>
  </div>
</template>

<script setup>
import { computed, onMounted, onBeforeUnmount } from 'vue';
import { useAppStore } from './store/useAppStore';
import LoginOverlay from './components/LoginOverlay.vue';
import SidebarNav from './components/SidebarNav.vue';
import TopHeader from './components/TopHeader.vue';
import ChangePasswordModal from './components/ChangePasswordModal.vue';
import DeviceEditModal from './components/DeviceEditModal.vue';
import DashboardView from './views/DashboardView.vue';
import MonitorView from './views/MonitorView.vue';
import TrafficAnalysisView from './views/TrafficAnalysisView.vue';
import NetworkView from './views/NetworkView.vue';
import AlertsAndInspectorView from './views/AlertsAndInspectorView.vue';
import BillingReportView from './views/BillingReportView.vue';
import SettingsView from './views/SettingsView.vue';

const store = useAppStore();

const toastClass = computed(() => {
  const t = store.state.toast.type;
  if (t === 'danger') return 'bg-danger text-white';
  if (t === 'warning') return 'bg-warning text-dark';
  if (t === 'info') return 'bg-info text-dark';
  return 'bg-success text-white';
});

const toastIcon = computed(() => {
  const t = store.state.toast.type;
  if (t === 'danger') return 'fa-exclamation-circle';
  if (t === 'warning') return 'fa-exclamation-triangle';
  return 'fa-check-circle';
});

onMounted(async () => {
  store.applyThemeClass();
  store.syncRouteFromHash();
  window.addEventListener('hashchange', store.syncRouteFromHash);
  await store.checkCurrentUser();
});

onBeforeUnmount(() => {
  window.removeEventListener('hashchange', store.syncRouteFromHash);
});
</script>
