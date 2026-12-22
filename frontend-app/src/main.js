import { createApp } from 'vue';
import 'bootstrap/dist/css/bootstrap.min.css';
import 'bootstrap/dist/js/bootstrap.bundle.min.js';
import '@fortawesome/fontawesome-free/css/all.min.css';
import './styles/theme.css';
import App from './App.vue';

// Apply saved theme before first paint to prevent flash (CSP-safe external script)
const savedTheme = localStorage.getItem('netflow_theme');
const initialMode = savedTheme === 'light' ? 'light' : 'dark';
document.documentElement.setAttribute('data-bs-theme', initialMode);
document.documentElement.style.colorScheme = initialMode;
document.body.classList.toggle('theme-light', initialMode === 'light');

createApp(App).mount('#app');
