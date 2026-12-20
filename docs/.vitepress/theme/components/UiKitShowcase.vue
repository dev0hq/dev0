<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue';
import { useData } from 'vitepress';

type PreviewTheme = 'dark' | 'light';
type PreviewDensity = 'comfortable' | 'compact';
type AccentId = 'amber' | 'teal' | 'slate' | 'terracotta';

interface AccentPreset {
  id: AccentId;
  label: string;
  hex: string;
  lightHex: string;
}

interface ColorSwatch {
  token: string;
  role: string;
  dark: string;
  light: string;
}

interface WbRow {
  id: string;
  name: string;
  meta: string;
  status: 'ok' | 'warn' | 'err' | 'off';
  stateLabel: string;
}

const { isDark } = useData();
const previewTheme = ref<PreviewTheme>(isDark.value ? 'dark' : 'light');
const density = ref<PreviewDensity>('comfortable');
const accentId = ref<AccentId>('amber');
const copiedToken = ref('');
let copyTimer: ReturnType<typeof setTimeout> | undefined;

watch(isDark, (next) => {
  previewTheme.value = next ? 'dark' : 'light';
});

const accentPresets: AccentPreset[] = [
  { id: 'amber', label: 'Amber', hex: '#e5a93b', lightHex: '#835714' },
  { id: 'teal', label: 'Teal', hex: '#57b8a8', lightHex: '#176659' },
  { id: 'slate', label: 'Slate Blue', hex: '#5e8fd4', lightHex: '#2f5d9f' },
  { id: 'terracotta', label: 'Terracotta', hex: '#c96a4b', lightHex: '#9d4327' },
];

const colorGroups: { title: string; items: ColorSwatch[] }[] = [
  {
    title: 'Surfaces & hairlines',
    items: [
      { token: '--bg', role: 'App canvas', dark: '#141311', light: '#f3f0ea' },
      { token: '--bg-deep', role: 'Inputs & code wells', dark: '#0f0e0c', light: '#e8e4dc' },
      { token: '--bg-ctx', role: 'Toolbars & rail', dark: '#181613', light: '#ece9e2' },
      { token: '--surface', role: 'Elevated panels & dialogs', dark: '#1c1a17', light: '#fcfbf8' },
      { token: '--surface-2', role: 'Active row tonal step', dark: '#24211d', light: '#edeae3' },
      { token: '--surface-hover', role: 'Row hover', dark: '#292520', light: '#e5e1d8' },
      { token: '--border', role: '1px pane hairline', dark: '#2f2b25', light: '#d4cfc5' },
      { token: '--border-strong', role: 'Control border', dark: '#433d34', light: '#b6afa3' },
    ],
  },
  {
    title: 'Ink & semantic status',
    items: [
      { token: '--text', role: 'Primary text', dark: '#f2ede4', light: '#1a1815' },
      { token: '--text-2', role: 'Secondary text', dark: '#c2b9ac', light: '#464037' },
      { token: '--muted', role: 'Labels & metadata', dark: '#a2988a', light: '#5c554b' },
      { token: '--accent', role: 'Primary action & indicator', dark: '#e5a93b', light: '#835714' },
      { token: '--teal', role: 'Running / healthy', dark: '#57b8a8', light: '#176659' },
      { token: '--red', role: 'Error / destructive', dark: '#f0736f', light: '#a82824' },
      { token: '--term-bg', role: 'Terminal background', dark: '#11100e', light: '#f7f4ee' },
      { token: '--term-fg', role: 'Terminal foreground', dark: '#e6dfd3', light: '#1e1b17' },
    ],
  },
];

const iconNames = [
  'services',
  'sites',
  'logs',
  'ssh',
  'database',
  'redis',
  'http',
  'reviews',
  'terminal',
  'settings',
  'play',
  'stop',
  'refresh',
  'copy',
  'search',
  'more-horizontal',
  'plus',
  'trash',
  'edit',
  'external',
  'download',
  'upload',
  'save',
  'shield',
  'sliders',
  'sun',
  'moon',
  'monitor',
  'mail',
  'check',
  'close',
];

const segOptions = [
  { id: 'all', label: 'All' },
  { id: 'running', label: 'Running' },
  { id: 'stopped', label: 'Stopped' },
];
const activeSeg = ref('all');

const tabItems = [
  { id: 'overview', label: 'Overview', count: '6' },
  { id: 'logs', label: 'Logs' },
  { id: 'config', label: 'Config' },
];
const activeTab = ref('overview');

const selectOptions = [
  { value: '8.4', label: 'PHP 8.4 (managed)' },
  { value: '8.3', label: 'PHP 8.3 (managed)' },
  { value: '8.2', label: 'PHP 8.2 (system)' },
];
const selectValue = ref('8.4');
const selectOpen = ref(false);
const selectRootEl = ref<HTMLElement | null>(null);

const selectedLabel = computed(
  () => selectOptions.find((o) => o.value === selectValue.value)?.label ?? 'Select PHP',
);

const railCollapsed = ref(false);
const activeNav = ref('services');
const overflowOpen = ref(false);
const overflowRootEl = ref<HTMLElement | null>(null);
const selectedRowId = ref('nginx');
const lastAction = ref('Ready');

const railItems = [
  { id: 'services', label: 'Services', icon: 'services' },
  { id: 'sites', label: 'Sites', icon: 'sites' },
  { id: 'database', label: 'Database', icon: 'database' },
  { id: 'logs', label: 'Logs', icon: 'logs' },
  { id: 'settings', label: 'Settings', icon: 'settings' },
];

const wbRows = ref<WbRow[]>([
  { id: 'nginx', name: 'Nginx', meta: '127.0.0.1:80 · 443', status: 'ok', stateLabel: 'running' },
  { id: 'php', name: 'PHP-CGI 8.4', meta: '127.0.0.1:9084', status: 'ok', stateLabel: 'running' },
  { id: 'mysql', name: 'MySQL 8.4', meta: '127.0.0.1:3306', status: 'warn', stateLabel: 'starting' },
  { id: 'redis', name: 'Redis 7', meta: '127.0.0.1:6379', status: 'off', stateLabel: 'stopped' },
  { id: 'mailpit', name: 'Mailpit', meta: '127.0.0.1:8025', status: 'err', stateLabel: 'port busy' },
]);

function parseHexRGB(hex: string): [number, number, number] {
  const clean = hex.trim().replace(/^#/, '');
  return [
    parseInt(clean.slice(0, 2), 16),
    parseInt(clean.slice(2, 4), 16),
    parseInt(clean.slice(4, 6), 16),
  ];
}

function relativeLuminance(hex: string): number {
  const [r, g, b] = parseHexRGB(hex);
  const lin = (v: number) => {
    const c = v / 255;
    return c <= 0.03928 ? c / 12.92 : Math.pow((c + 0.055) / 1.055, 2.4);
  };
  return 0.2126 * lin(r) + 0.7152 * lin(g) + 0.0722 * lin(b);
}

function contrastRatio(a: string, b: string): number {
  const l1 = relativeLuminance(a);
  const l2 = relativeLuminance(b);
  return (Math.max(l1, l2) + 0.05) / (Math.min(l1, l2) + 0.05);
}

function pickInk(hex: string): string {
  const darkInk = '#16130e';
  const lightInk = '#fcfbf8';
  return contrastRatio(hex, darkInk) >= contrastRatio(hex, lightInk) ? darkInk : lightInk;
}

const activePreset = computed(() => accentPresets.find((p) => p.id === accentId.value) ?? accentPresets[0]);
const activeAccentHex = computed(() =>
  previewTheme.value === 'light' ? activePreset.value.lightHex : activePreset.value.hex,
);
const activeAccentInk = computed(() => pickInk(activeAccentHex.value));
const activeCanvasHex = computed(() => (previewTheme.value === 'light' ? '#f3f0ea' : '#141311'));
const accentInkContrast = computed(() => contrastRatio(activeAccentHex.value, activeAccentInk.value).toFixed(1));
const accentCanvasContrast = computed(() => contrastRatio(activeAccentHex.value, activeCanvasHex.value).toFixed(1));

const rootStyle = computed(() => ({
  '--k-accent': activeAccentHex.value,
  '--k-accent-ink': activeAccentInk.value,
}));

function dotColorFor(status: 'ok' | 'warn' | 'err' | 'off'): string {
  if (status === 'warn') return '#e5a93b';
  if (status === 'err') return '#f0736f';
  if (status === 'off') return '#a2988a';
  return '#57b8a8';
}

async function copyToken(token: string) {
  try {
    await navigator.clipboard.writeText(`var(${token})`);
  } catch {
    // Ignore clipboard rejection in restricted contexts.
  }
  copiedToken.value = token;
  if (copyTimer) clearTimeout(copyTimer);
  copyTimer = setTimeout(() => {
    copiedToken.value = '';
  }, 1500);
}

function selectOption(val: string) {
  selectValue.value = val;
  selectOpen.value = false;
}

function toggleRow(row: WbRow) {
  if (row.status === 'ok' || row.status === 'warn') {
    row.status = 'off';
    row.stateLabel = 'stopped';
    lastAction.value = `Stopped ${row.name}`;
  } else {
    row.status = 'ok';
    row.stateLabel = 'running';
    lastAction.value = `Started ${row.name}`;
  }
}

function startAllRows() {
  wbRows.value = wbRows.value.map((r) => ({ ...r, status: 'ok', stateLabel: 'running' }));
  lastAction.value = 'Started all services';
}

function stopAllRows() {
  wbRows.value = wbRows.value.map((r) => ({ ...r, status: 'off', stateLabel: 'stopped' }));
  overflowOpen.value = false;
  lastAction.value = 'Stopped all services';
}

function runOverflow(label: string) {
  overflowOpen.value = false;
  lastAction.value = label;
}

function handleDocumentClick(e: MouseEvent) {
  const target = e.target as Node | null;
  if (selectOpen.value && selectRootEl.value && target && !selectRootEl.value.contains(target)) {
    selectOpen.value = false;
  }
  if (overflowOpen.value && overflowRootEl.value && target && !overflowRootEl.value.contains(target)) {
    overflowOpen.value = false;
  }
}

function handleDocumentKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape') {
    selectOpen.value = false;
    overflowOpen.value = false;
  }
}

onMounted(() => {
  document.addEventListener('click', handleDocumentClick);
  document.addEventListener('keydown', handleDocumentKeydown);
});

onBeforeUnmount(() => {
  if (copyTimer) clearTimeout(copyTimer);
  document.removeEventListener('click', handleDocumentClick);
  document.removeEventListener('keydown', handleDocumentKeydown);
});
</script>

<template>
  <section
    class="d0-kit-root"
    :class="[previewTheme === 'dark' ? 'k-dark' : 'k-light']"
    :data-density="density"
    :style="rootStyle"
    aria-label="dev0 UI Kit interactive showcase"
  >
    <div class="k-controls">
      <div class="k-control-group">
        <span class="k-ctrl-label">Theme</span>
        <div class="k-seg" role="group" aria-label="Preview theme">
          <button
            type="button"
            class="k-seg-btn"
            :class="{ active: previewTheme === 'dark' }"
            :aria-pressed="previewTheme === 'dark'"
            @click="previewTheme = 'dark'"
          >
            <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
              <path d="M20.5 14.5A8.5 8.5 0 1 1 9.5 3.5a6.8 6.8 0 0 0 11 11z" />
            </svg>
            Dark
          </button>
          <button
            type="button"
            class="k-seg-btn"
            :class="{ active: previewTheme === 'light' }"
            :aria-pressed="previewTheme === 'light'"
            @click="previewTheme = 'light'"
          >
            <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
              <circle cx="12" cy="12" r="4" />
              <path d="M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M4.93 19.07l1.41-1.41M17.66 6.34l1.41-1.41" />
            </svg>
            Light
          </button>
        </div>
      </div>

      <div class="k-control-group">
        <span class="k-ctrl-label">Density</span>
        <div class="k-seg" role="group" aria-label="Preview density">
          <button
            type="button"
            class="k-seg-btn"
            :class="{ active: density === 'comfortable' }"
            :aria-pressed="density === 'comfortable'"
            @click="density = 'comfortable'"
          >
            Comfortable
          </button>
          <button
            type="button"
            class="k-seg-btn"
            :class="{ active: density === 'compact' }"
            :aria-pressed="density === 'compact'"
            @click="density = 'compact'"
          >
            Compact
          </button>
        </div>
      </div>

      <div class="k-control-group">
        <span class="k-ctrl-label">Accent</span>
        <div class="k-accent-picks" role="group" aria-label="Accent preset">
          <button
            v-for="p in accentPresets"
            :key="p.id"
            type="button"
            class="k-accent-btn"
            :class="{ active: accentId === p.id }"
            :aria-pressed="accentId === p.id"
            :title="`${p.label} (${previewTheme === 'light' ? p.lightHex : p.hex})`"
            @click="accentId = p.id"
          >
            <span class="k-swatch-dot" :style="{ background: previewTheme === 'light' ? p.lightHex : p.hex }"></span>
            <span>{{ p.label }}</span>
          </button>
        </div>
      </div>

      <div class="k-contrast-meta k-mono" aria-live="polite">
        <span class="k-badge k-badge-ok">Ink {{ accentInkContrast }}:1</span>
        <span class="k-badge" :class="Number(accentCanvasContrast) >= 4.5 ? 'k-badge-ok' : 'k-badge-warn'">
          Canvas {{ accentCanvasContrast }}:1
        </span>
      </div>
    </div>

    <!-- 1. Color Tokens & Roles -->
    <div class="k-section">
      <div class="k-sec-head">
        <h3 class="k-sec-title">1. Color tokens &amp; roles</h3>
        <span class="k-sec-meta">Click any swatch to copy its CSS variable</span>
      </div>
      <div v-for="group in colorGroups" :key="group.title" class="k-swatch-group">
        <div class="k-group-label">{{ group.title }}</div>
        <div class="k-swatch-grid">
          <button
            v-for="item in group.items"
            :key="item.token"
            type="button"
            class="k-swatch"
            @click="copyToken(item.token)"
          >
            <span
              class="k-swatch-chip"
              :style="{ background: previewTheme === 'light' ? item.light : item.dark }"
            ></span>
            <span class="k-swatch-info">
              <span class="k-mono k-swatch-name">{{ copiedToken === item.token ? 'Copied var()' : item.token }}</span>
              <span class="k-swatch-role">
                {{ item.role }} · <span class="k-mono">{{ previewTheme === 'light' ? item.light : item.dark }}</span>
              </span>
            </span>
          </button>
        </div>
      </div>
    </div>

    <!-- 2. BrandMark & Key Icons -->
    <div class="k-section">
      <div class="k-sec-head">
        <h3 class="k-sec-title">2. BrandMark &amp; icons</h3>
        <span class="k-sec-meta">Geometric d0 rack mark · 1.75px stroke SVGs</span>
      </div>
      <div class="k-brand-row">
        <div v-for="sz in [16, 20, 28, 40]" :key="sz" class="k-brand-item">
          <svg :width="sz" :height="sz" viewBox="0 0 64 64" fill="none" aria-hidden="true">
            <rect x="2" y="2" width="60" height="60" rx="14" fill="#181613" stroke="#433d34" stroke-width="2" />
            <line x1="12" y1="14" x2="44" y2="14" stroke="#2f2b25" stroke-width="2.5" stroke-linecap="round" />
            <circle cx="51" cy="14" r="3" :fill="dotColorFor('ok')" />
            <rect x="25" y="19" width="5" height="27" rx="2.5" fill="#e5a93b" />
            <circle cx="20.5" cy="37.5" r="6.5" stroke="#e5a93b" stroke-width="4.6" />
            <rect x="36" y="25" width="14" height="19.5" rx="7" stroke="#f2ede4" stroke-width="4.6" />
            <line x1="40" y1="38" x2="46" y2="31.5" stroke="#e5a93b" stroke-width="2.8" stroke-linecap="round" />
          </svg>
          <span class="k-mono k-muted">{{ sz }}px</span>
        </div>
        <span class="k-vsep" aria-hidden="true"></span>
        <div v-for="st in (['ok', 'warn', 'err', 'off'] as const)" :key="st" class="k-brand-item">
          <svg width="24" height="24" viewBox="0 0 64 64" fill="none" aria-hidden="true">
            <rect x="2" y="2" width="60" height="60" rx="14" fill="#181613" stroke="#433d34" stroke-width="2" />
            <line x1="12" y1="14" x2="44" y2="14" stroke="#2f2b25" stroke-width="2.5" stroke-linecap="round" />
            <circle cx="51" cy="14" r="3" :fill="dotColorFor(st)" />
            <rect x="25" y="19" width="5" height="27" rx="2.5" fill="#e5a93b" />
            <circle cx="20.5" cy="37.5" r="6.5" stroke="#e5a93b" stroke-width="4.6" />
            <rect x="36" y="25" width="14" height="19.5" rx="7" stroke="#f2ede4" stroke-width="4.6" />
            <line x1="40" y1="38" x2="46" y2="31.5" stroke="#e5a93b" stroke-width="2.8" stroke-linecap="round" />
          </svg>
          <span class="k-mono k-muted">{{ st }}</span>
        </div>
      </div>

      <div class="k-icon-grid">
        <div v-for="name in iconNames" :key="name" class="k-icon-cell" :title="name">
          <svg
            width="16"
            height="16"
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            stroke-width="1.75"
            stroke-linecap="round"
            stroke-linejoin="round"
            aria-hidden="true"
          >
            <template v-if="name === 'services'">
              <rect x="3" y="4" width="18" height="6" rx="1" />
              <rect x="3" y="14" width="18" height="6" rx="1" />
              <circle cx="7" cy="7" r="1" />
              <circle cx="7" cy="17" r="1" />
            </template>
            <template v-else-if="name === 'sites'">
              <circle cx="12" cy="12" r="9" />
              <path d="M3 12h18M12 3a15 15 0 0 1 0 18M12 3a15 15 0 0 0 0 18" />
            </template>
            <template v-else-if="name === 'logs'">
              <path d="M4 6h16M4 12h10M4 18h14" />
            </template>
            <template v-else-if="name === 'ssh'">
              <polyline points="4 17 10 11 4 5" />
              <line x1="12" y1="19" x2="20" y2="19" />
            </template>
            <template v-else-if="name === 'database'">
              <ellipse cx="12" cy="5" rx="8" ry="3" />
              <path d="M4 5v14c0 1.7 3.6 3 8 3s8-1.3 8-3V5" />
              <path d="M4 12c0 1.7 3.6 3 8 3s8-1.3 8-3" />
            </template>
            <template v-else-if="name === 'redis'">
              <polygon points="12 2 22 7 12 12 2 7 12 2" />
              <polyline points="2 12 12 17 22 12" />
              <polyline points="2 17 12 22 22 17" />
            </template>
            <template v-else-if="name === 'http'">
              <polyline points="17 1 21 5 17 9" />
              <path d="M3 11V9a4 4 0 0 1 4-4h14" />
              <polyline points="7 23 3 19 7 15" />
              <path d="M21 13v2a4 4 0 0 1-4 4H3" />
            </template>
            <template v-else-if="name === 'reviews'">
              <circle cx="6" cy="6" r="2.5" />
              <circle cx="6" cy="18" r="2.5" />
              <circle cx="18" cy="18" r="2.5" />
              <path d="M6 8.5v7M18 15.5V9a3 3 0 0 0-3-3h-4" />
            </template>
            <template v-else-if="name === 'terminal'">
              <rect x="3" y="4" width="18" height="16" rx="2" />
              <polyline points="7 10 10 12.5 7 15" />
              <line x1="12" y1="15" x2="17" y2="15" />
            </template>
            <template v-else-if="name === 'settings'">
              <circle cx="12" cy="12" r="3" />
              <path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09a1.65 1.65 0 0 0-1-1.51 1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09a1.65 1.65 0 0 0 1.51-1 1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33h.09a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82v.09a1.65 1.65 0 0 0 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z" />
            </template>
            <template v-else-if="name === 'play'">
              <polygon points="7 5 19 12 7 19 7 5" />
            </template>
            <template v-else-if="name === 'stop'">
              <rect x="6" y="6" width="12" height="12" rx="1.5" />
            </template>
            <template v-else-if="name === 'refresh'">
              <path d="M21 12a9 9 0 1 1-2.64-6.36L21 8" />
              <polyline points="21 3 21 8 16 8" />
            </template>
            <template v-else-if="name === 'copy'">
              <rect x="9" y="9" width="13" height="13" rx="2" />
              <path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1" />
            </template>
            <template v-else-if="name === 'search'">
              <circle cx="11" cy="11" r="7" />
              <line x1="20" y1="20" x2="16.2" y2="16.2" />
            </template>
            <template v-else-if="name === 'more-horizontal'">
              <circle cx="5" cy="12" r="1.2" fill="currentColor" stroke="none" />
              <circle cx="12" cy="12" r="1.2" fill="currentColor" stroke="none" />
              <circle cx="19" cy="12" r="1.2" fill="currentColor" stroke="none" />
            </template>
            <template v-else-if="name === 'plus'">
              <line x1="12" y1="5" x2="12" y2="19" />
              <line x1="5" y1="12" x2="19" y2="12" />
            </template>
            <template v-else-if="name === 'trash'">
              <polyline points="3 6 5 6 21 6" />
              <path d="M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6" />
              <path d="M10 11v6M14 11v6" />
              <path d="M9 6V4a1 1 0 0 1 1-1h4a1 1 0 0 1 1 1v2" />
            </template>
            <template v-else-if="name === 'edit'">
              <path d="M12 20h9" />
              <path d="M16.5 3.5a2.12 2.12 0 1 1 3 3L7 19l-4 1 1-4Z" />
            </template>
            <template v-else-if="name === 'external'">
              <path d="M14 4h6v6" />
              <line x1="10" y1="14" x2="20" y2="4" />
              <path d="M19 14v5a1 1 0 0 1-1 1H6a1 1 0 0 1-1-1V6a1 1 0 0 1 1-1h5" />
            </template>
            <template v-else-if="name === 'download'">
              <path d="M12 3v12" />
              <polyline points="7 10 12 15 17 10" />
              <path d="M4 17v2a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-2" />
            </template>
            <template v-else-if="name === 'upload'">
              <path d="M12 16V4" />
              <polyline points="7 9 12 4 17 9" />
              <path d="M4 17v2a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-2" />
            </template>
            <template v-else-if="name === 'save'">
              <path d="M19 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h11l5 5v11a2 2 0 0 1-2 2z" />
              <polyline points="17 21 17 13 7 13 7 21" />
              <polyline points="7 3 7 8 15 8" />
            </template>
            <template v-else-if="name === 'shield'">
              <path d="M12 2l8 4v6c0 5-3.4 9.4-8 10-4.6-.6-8-5-8-10V6l8-4z" />
            </template>
            <template v-else-if="name === 'sliders'">
              <line x1="4" y1="7" x2="20" y2="7" />
              <line x1="4" y1="12" x2="20" y2="12" />
              <line x1="4" y1="17" x2="20" y2="17" />
              <circle cx="9" cy="7" r="2" fill="var(--k-bg)" />
              <circle cx="15" cy="12" r="2" fill="var(--k-bg)" />
              <circle cx="10" cy="17" r="2" fill="var(--k-bg)" />
            </template>
            <template v-else-if="name === 'sun'">
              <circle cx="12" cy="12" r="4" />
              <path d="M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M4.93 19.07l1.41-1.41M17.66 6.34l1.41-1.41" />
            </template>
            <template v-else-if="name === 'moon'">
              <path d="M20.5 14.5A8.5 8.5 0 1 1 9.5 3.5a6.8 6.8 0 0 0 11 11z" />
            </template>
            <template v-else-if="name === 'monitor'">
              <rect x="3" y="4" width="18" height="12" rx="1.5" />
              <line x1="8" y1="20" x2="16" y2="20" />
              <line x1="12" y1="16" x2="12" y2="20" />
            </template>
            <template v-else-if="name === 'mail'">
              <rect x="3" y="5" width="18" height="14" rx="2" />
              <polyline points="3 7 12 13 21 7" />
            </template>
            <template v-else-if="name === 'check'">
              <polyline points="20 6 9 17 4 12" />
            </template>
            <template v-else-if="name === 'close'">
              <line x1="6" y1="6" x2="18" y2="18" />
              <line x1="18" y1="6" x2="6" y2="18" />
            </template>
          </svg>
          <span class="k-mono k-icon-name">{{ name }}</span>
        </div>
      </div>
    </div>

    <!-- 3. Buttons & Segmented Control -->
    <div class="k-section">
      <div class="k-sec-head">
        <h3 class="k-sec-title">3. Buttons &amp; segmented control</h3>
        <span class="k-sec-meta">One solid primary per view header</span>
      </div>
      <div class="k-row-wrap">
        <button type="button" class="k-btn">Default</button>
        <button type="button" class="k-btn k-btn-primary">Primary</button>
        <button type="button" class="k-btn k-btn-ghost">Ghost</button>
        <button type="button" class="k-btn k-btn-danger">Danger</button>
        <button type="button" class="k-btn-icon" aria-label="Refresh">
          <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <path d="M21 12a9 9 0 1 1-2.64-6.36L21 8" />
            <polyline points="21 3 21 8 16 8" />
          </svg>
        </button>
        <button type="button" class="k-btn k-btn-sm">Small</button>
        <button type="button" class="k-btn" disabled>Disabled</button>
        <span class="k-vsep" aria-hidden="true"></span>
        <div class="k-seg" role="group" aria-label="Service filter">
          <button
            v-for="opt in segOptions"
            :key="opt.id"
            type="button"
            class="k-seg-btn"
            :class="{ active: activeSeg === opt.id }"
            @click="activeSeg = opt.id"
          >
            {{ opt.label }}
          </button>
        </div>
      </div>
    </div>

    <!-- 4. Underline Tabs, Form Fields & Select -->
    <div class="k-section">
      <div class="k-sec-head">
        <h3 class="k-sec-title">4. Underline tabs, form fields &amp; select</h3>
        <span class="k-sec-meta">2px bottom edge bar · label above, hint or error below</span>
      </div>
      <div class="k-tabs" role="tablist" aria-label="Demo tabs">
        <button
          v-for="t in tabItems"
          :key="t.id"
          type="button"
          role="tab"
          class="k-tab"
          :class="{ active: activeTab === t.id }"
          :aria-selected="activeTab === t.id"
          @click="activeTab = t.id"
        >
          <span>{{ t.label }}</span>
          <span v-if="t.count" class="k-mono k-tab-count">{{ t.count }}</span>
        </button>
      </div>
      <div class="k-form-grid">
        <div class="k-field">
          <label class="k-label" for="k-demo-tld">Local TLD</label>
          <input id="k-demo-tld" class="k-input k-mono" type="text" value="test" readonly />
          <span class="k-hint">Used for local HTTPS hostnames (e.g. billing.test).</span>
        </div>
        <div class="k-field">
          <label class="k-label" for="k-demo-bind">Bind address</label>
          <input id="k-demo-bind" class="k-input k-mono k-input-invalid" type="text" value="bad host" readonly />
          <span class="k-error">Bind address must not contain spaces.</span>
        </div>
        <div class="k-field" ref="selectRootEl">
          <span class="k-label">PHP runtime</span>
          <div class="k-select-wrap">
            <button
              type="button"
              class="k-select-trigger"
              :aria-expanded="selectOpen"
              aria-haspopup="listbox"
              @click="selectOpen = !selectOpen"
            >
              <span class="k-mono">{{ selectedLabel }}</span>
              <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <polyline points="6 9 12 15 18 9" />
              </svg>
            </button>
            <div v-if="selectOpen" class="k-floating" role="listbox" aria-label="PHP runtime options">
              <button
                v-for="opt in selectOptions"
                :key="opt.value"
                type="button"
                role="option"
                class="k-floating-item"
                :aria-selected="selectValue === opt.value"
                @click="selectOption(opt.value)"
              >
                <span class="k-mono">{{ opt.label }}</span>
                <svg v-if="selectValue === opt.value" width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="var(--k-accent)" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                  <polyline points="20 6 9 17 4 12" />
                </svg>
              </button>
            </div>
          </div>
          <span class="k-hint">Custom UiSelect replaces native &lt;select&gt; everywhere.</span>
        </div>
      </div>
    </div>

    <!-- 5. Status Dots, Badges & Empty State -->
    <div class="k-section">
      <div class="k-sec-head">
        <h3 class="k-sec-title">5. Status dots, badges &amp; empty state</h3>
        <span class="k-sec-meta">Badges are status-only — never right-side jargon tags</span>
      </div>
      <div class="k-status-layout">
        <div class="k-status-col">
          <div class="k-row-wrap">
            <span class="k-status-item"><span class="k-dot ok"></span>Running</span>
            <span class="k-status-item"><span class="k-dot warn pulse"></span>Starting</span>
            <span class="k-status-item"><span class="k-dot err"></span>Error</span>
            <span class="k-status-item"><span class="k-dot off"></span>Stopped</span>
            <span class="k-status-item"><span class="k-dot idle"></span>Idle</span>
          </div>
          <div class="k-row-wrap">
            <span class="k-badge k-badge-ok k-mono">ok</span>
            <span class="k-badge k-badge-warn k-mono">warn</span>
            <span class="k-badge k-badge-red k-mono">err</span>
            <span class="k-badge k-badge-off k-mono">stopped</span>
          </div>
        </div>
        <div class="k-empty">
          <span class="k-empty-icon" aria-hidden="true">
            <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round">
              <circle cx="12" cy="12" r="9" />
              <path d="M3 12h18M12 3a15 15 0 0 1 0 18M12 3a15 15 0 0 0 0 18" />
            </svg>
          </span>
          <p class="k-empty-title">No sites configured</p>
          <p class="k-empty-desc">Add a project root folder in Settings to discover local .test projects.</p>
          <button type="button" class="k-btn k-btn-sm">Add project root</button>
        </div>
      </div>
    </div>

    <!-- 6. Mini Rack Line Workbench -->
    <div class="k-section k-section-last">
      <div class="k-sec-head">
        <h3 class="k-sec-title">6. The Rack Line Workbench</h3>
        <span class="k-sec-meta">Collapsible 56px / 176px rail · flat hairlines · hover actions · {{ lastAction }}</span>
      </div>
      <div class="k-wb-frame">
        <aside class="k-wb-rail" :class="{ collapsed: railCollapsed }">
          <div class="k-wb-rail-head">
            <svg width="20" height="20" viewBox="0 0 64 64" fill="none" aria-hidden="true">
              <rect x="2" y="2" width="60" height="60" rx="14" fill="#181613" stroke="#433d34" stroke-width="2" />
              <line x1="12" y1="14" x2="44" y2="14" stroke="#2f2b25" stroke-width="2.5" stroke-linecap="round" />
              <circle cx="51" cy="14" r="3" fill="#57b8a8" />
              <rect x="25" y="19" width="5" height="27" rx="2.5" fill="#e5a93b" />
              <circle cx="20.5" cy="37.5" r="6.5" stroke="#e5a93b" stroke-width="4.6" />
              <rect x="36" y="25" width="14" height="19.5" rx="7" stroke="#f2ede4" stroke-width="4.6" />
              <line x1="40" y1="38" x2="46" y2="31.5" stroke="#e5a93b" stroke-width="2.8" stroke-linecap="round" />
            </svg>
            <span v-if="!railCollapsed" class="k-wb-brand">dev0</span>
            <button
              type="button"
              class="k-btn-icon k-sm k-rail-toggle"
              :title="railCollapsed ? 'Expand rail' : 'Collapse rail'"
              :aria-label="railCollapsed ? 'Expand rail' : 'Collapse rail'"
              @click="railCollapsed = !railCollapsed"
            >
              <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <rect x="3" y="4" width="18" height="16" rx="2" />
                <line x1="9" y1="4" x2="9" y2="20" />
              </svg>
            </button>
          </div>
          <nav class="k-wb-rail-nav" aria-label="Sample workbench navigation">
            <button
              v-for="item in railItems"
              :key="item.id"
              type="button"
              class="k-rail-item"
              :class="{ 'k-sel-row': activeNav === item.id }"
              :title="item.label"
              @click="activeNav = item.id; lastAction = `Switched to ${item.label}`"
            >
              <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <template v-if="item.icon === 'services'">
                  <rect x="3" y="4" width="18" height="6" rx="1" />
                  <rect x="3" y="14" width="18" height="6" rx="1" />
                  <circle cx="7" cy="7" r="1" />
                  <circle cx="7" cy="17" r="1" />
                </template>
                <template v-else-if="item.icon === 'sites'">
                  <circle cx="12" cy="12" r="9" />
                  <path d="M3 12h18M12 3a15 15 0 0 1 0 18M12 3a15 15 0 0 0 0 18" />
                </template>
                <template v-else-if="item.icon === 'database'">
                  <ellipse cx="12" cy="5" rx="8" ry="3" />
                  <path d="M4 5v14c0 1.7 3.6 3 8 3s8-1.3 8-3V5" />
                  <path d="M4 12c0 1.7 3.6 3 8 3s8-1.3 8-3" />
                </template>
                <template v-else-if="item.icon === 'logs'">
                  <path d="M4 6h16M4 12h10M4 18h14" />
                </template>
                <template v-else>
                  <circle cx="12" cy="12" r="3" />
                  <path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09a1.65 1.65 0 0 0-1-1.51 1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09a1.65 1.65 0 0 0 1.51-1 1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33h.09a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82v.09a1.65 1.65 0 0 0 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z" />
                </template>
              </svg>
              <span v-if="!railCollapsed" class="k-rail-label">{{ item.label }}</span>
            </button>
          </nav>
        </aside>

        <div class="k-wb-main">
          <div class="k-wb-toolbar">
            <span class="k-wb-title">Services</span>
            <span class="k-vsep" aria-hidden="true"></span>
            <span class="k-mono k-wb-meta">{{ wbRows.filter((r) => r.status === 'ok').length }}/{{ wbRows.length }} running</span>
            <span class="k-spacer"></span>
            <button type="button" class="k-btn-icon k-sm" title="Refresh" aria-label="Refresh services" @click="lastAction = 'Refreshed statuses'">
              <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <path d="M21 12a9 9 0 1 1-2.64-6.36L21 8" />
                <polyline points="21 3 21 8 16 8" />
              </svg>
            </button>
            <button type="button" class="k-btn k-btn-primary k-btn-sm" @click="startAllRows">Start all</button>
            <div class="k-menu-wrap" ref="overflowRootEl">
              <button
                type="button"
                class="k-btn-icon k-sm"
                title="More actions"
                aria-label="More service actions"
                :aria-expanded="overflowOpen"
                @click="overflowOpen = !overflowOpen"
              >
                <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" aria-hidden="true">
                  <circle cx="5" cy="12" r="1.2" fill="currentColor" stroke="none" />
                  <circle cx="12" cy="12" r="1.2" fill="currentColor" stroke="none" />
                  <circle cx="19" cy="12" r="1.2" fill="currentColor" stroke="none" />
                </svg>
              </button>
              <div v-if="overflowOpen" class="k-floating k-floating-end" role="menu">
                <button type="button" role="menuitem" class="k-floating-item" @click="runOverflow('Opened Mailpit inbox')">
                  <span>Open Mailpit</span>
                </button>
                <button type="button" role="menuitem" class="k-floating-item" @click="runOverflow('Opened services.d folder')">
                  <span>Open services.d</span>
                </button>
                <div class="k-menu-sep" role="separator"></div>
                <button type="button" role="menuitem" class="k-floating-item k-item-danger" @click="stopAllRows">
                  <span>Stop all</span>
                </button>
              </div>
            </div>
          </div>

          <div class="k-wb-list">
            <div
              v-for="row in wbRows"
              :key="row.id"
              class="k-list-row"
              :class="{ 'k-sel-row': selectedRowId === row.id }"
              @click="selectedRowId = row.id"
            >
              <span class="k-dot" :class="[row.status, { pulse: row.status === 'warn' }]"></span>
              <div class="k-list-main">
                <span class="k-list-title">{{ row.name }}</span>
                <span class="k-mono k-list-sub">{{ row.meta }}</span>
              </div>
              <span class="k-mono k-row-state">{{ row.stateLabel }}</span>
              <div class="k-row-hover">
                <button
                  type="button"
                  class="k-btn-icon k-sm"
                  :title="row.status === 'ok' || row.status === 'warn' ? 'Stop' : 'Start'"
                  :aria-label="`${row.status === 'ok' || row.status === 'warn' ? 'Stop' : 'Start'} ${row.name}`"
                  @click.stop="toggleRow(row)"
                >
                  <svg v-if="row.status === 'ok' || row.status === 'warn'" width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <rect x="6" y="6" width="12" height="12" rx="1.5" />
                  </svg>
                  <svg v-else width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <polygon points="7 5 19 12 7 19 7 5" />
                  </svg>
                </button>
                <button
                  type="button"
                  class="k-btn-icon k-sm"
                  title="Copy address"
                  :aria-label="`Copy address for ${row.name}`"
                  @click.stop="lastAction = `Copied ${row.meta}`"
                >
                  <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <rect x="9" y="9" width="13" height="13" rx="2" />
                    <path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1" />
                  </svg>
                </button>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>
  </section>
</template>

<style scoped>
.d0-kit-root {
  --k-row-pad-y: 10px;
  --k-list-pad: 8px 12px;
  --k-toolbar-h: 44px;
  --k-gap: 10px;
  --k-radius-xs: 3px;
  --k-radius-sm: 4px;
  --k-radius-md: 5px;
  --k-radius-lg: 6px;
  --k-radius-full: 9999px;
  --k-indicator-w: 2px;

  margin: 20px 0 28px;
  border: 1px solid var(--k-border);
  border-radius: var(--k-radius-lg);
  background: var(--k-bg);
  color: var(--k-text);
  font-family: var(--d0-font-ui);
  font-size: 14px;
  line-height: 1.45;
  overflow: visible;
}

.d0-kit-root[data-density='compact'] {
  --k-row-pad-y: 6px;
  --k-list-pad: 5px 10px;
  --k-toolbar-h: 38px;
  --k-gap: 6px;
}

.k-dark {
  color-scheme: dark;
  --k-bg: #141311;
  --k-bg-deep: #0f0e0c;
  --k-bg-ctx: #181613;
  --k-surface: #1c1a17;
  --k-surface-2: #24211d;
  --k-surface-hover: #292520;
  --k-border: #2f2b25;
  --k-border-strong: #433d34;
  --k-text: #f2ede4;
  --k-text-2: #c2b9ac;
  --k-muted: #a2988a;
  --k-accent-bg: color-mix(in srgb, var(--k-accent) 16%, var(--k-bg));
  --k-accent-border: color-mix(in srgb, var(--k-accent) 38%, var(--k-border));
  --k-teal: #57b8a8;
  --k-teal-bg: #142724;
  --k-red: #f0736f;
  --k-red-bg: #2c1716;
  --k-red-border: #6b2d2a;
  --k-shadow-lg: 0 18px 44px rgba(10, 9, 7, 0.56);
}

.k-light {
  color-scheme: light;
  --k-bg: #f3f0ea;
  --k-bg-deep: #e8e4dc;
  --k-bg-ctx: #ece9e2;
  --k-surface: #fcfbf8;
  --k-surface-2: #edeae3;
  --k-surface-hover: #e5e1d8;
  --k-border: #d4cfc5;
  --k-border-strong: #b6afa3;
  --k-text: #1a1815;
  --k-text-2: #464037;
  --k-muted: #5c554b;
  --k-accent-bg: color-mix(in srgb, var(--k-accent) 14%, var(--k-surface));
  --k-accent-border: color-mix(in srgb, var(--k-accent) 40%, var(--k-border));
  --k-teal: #176659;
  --k-teal-bg: #dcece8;
  --k-red: #a82824;
  --k-red-bg: #f7dfde;
  --k-red-border: #d69b99;
  --k-shadow-lg: 0 18px 44px rgba(26, 24, 21, 0.22);
}

.k-mono {
  font-family: var(--d0-font-mono);
  font-variant-numeric: tabular-nums;
}

.k-muted {
  color: var(--k-muted);
}

.k-controls {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px 16px;
  padding: 10px 14px;
  background: var(--k-bg-ctx);
  border-bottom: 1px solid var(--k-border);
  border-top-left-radius: var(--k-radius-lg);
  border-top-right-radius: var(--k-radius-lg);
}

.k-control-group {
  display: inline-flex;
  align-items: center;
  gap: 8px;
}

.k-ctrl-label {
  font-size: 12px;
  font-weight: 500;
  color: var(--k-muted);
}

.k-seg {
  display: inline-flex;
  align-items: center;
  background: var(--k-bg-deep);
  border: 1px solid var(--k-border);
  border-radius: var(--k-radius-md);
  padding: 2px;
  gap: 1px;
}

.k-seg-btn {
  height: 24px;
  padding: 0 9px;
  border-radius: var(--k-radius-xs);
  font-size: 12px;
  font-weight: 500;
  color: var(--k-muted);
  display: inline-flex;
  align-items: center;
  gap: 5px;
  background: transparent;
  border: none;
  cursor: pointer;
}

.k-seg-btn:hover {
  color: var(--k-text);
}

.k-seg-btn.active {
  background: var(--k-surface-2);
  color: var(--k-text);
  font-weight: 600;
}

.k-accent-picks {
  display: inline-flex;
  flex-wrap: wrap;
  gap: 4px;
}

.k-accent-btn {
  height: 26px;
  padding: 0 8px;
  border-radius: var(--k-radius-sm);
  border: 1px solid var(--k-border);
  background: var(--k-surface);
  color: var(--k-text-2);
  font-size: 12px;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  cursor: pointer;
}

.k-accent-btn.active {
  border-color: var(--k-accent);
  color: var(--k-text);
  background: var(--k-surface-2);
  font-weight: 600;
}

.k-swatch-dot {
  width: 9px;
  height: 9px;
  border-radius: var(--k-radius-full);
  flex: none;
}

.k-contrast-meta {
  display: inline-flex;
  gap: 6px;
  margin-left: auto;
}

.k-section {
  padding: 18px 16px;
  border-bottom: 1px solid var(--k-border);
}

.k-section-last {
  border-bottom: none;
}

.k-sec-head {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  justify-content: space-between;
  gap: 8px;
  margin-bottom: 12px;
}

.k-sec-title {
  margin: 0 !important;
  font-family: var(--d0-font-display);
  font-size: 15px !important;
  font-weight: 700;
  letter-spacing: -0.015em;
  color: var(--k-text);
}

.k-sec-meta {
  font-size: 12px;
  color: var(--k-muted);
}

.k-group-label {
  font-size: 11px;
  font-weight: 600;
  letter-spacing: 0.06em;
  text-transform: uppercase;
  color: var(--k-muted);
  margin: 10px 0 6px;
}

.k-swatch-group:first-of-type .k-group-label {
  margin-top: 0;
}

.k-swatch-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(195px, 1fr));
  gap: 6px;
}

.k-swatch {
  display: flex;
  align-items: center;
  gap: 9px;
  padding: 7px 9px;
  border: 1px solid var(--k-border);
  border-radius: var(--k-radius-md);
  background: var(--k-bg-ctx);
  text-align: left;
  cursor: pointer;
}

.k-swatch:hover {
  background: var(--k-surface-hover);
  border-color: var(--k-border-strong);
}

.k-swatch-chip {
  width: 24px;
  height: 24px;
  border-radius: var(--k-radius-sm);
  border: 1px solid var(--k-border-strong);
  flex: none;
}

.k-swatch-info {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.k-swatch-name {
  font-size: 12px;
  color: var(--k-text);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.k-swatch-role {
  font-size: 11px;
  color: var(--k-muted);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.k-brand-row {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-end;
  gap: 16px;
  padding-bottom: 14px;
  border-bottom: 1px solid var(--k-border);
  margin-bottom: 12px;
}

.k-brand-item {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 5px;
  font-size: 11px;
}

.k-vsep {
  width: 1px;
  height: 20px;
  background: var(--k-border);
  align-self: center;
}

.k-icon-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(96px, 1fr));
  gap: 4px;
}

.k-icon-cell {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 5px;
  padding: 8px 4px;
  border-radius: var(--k-radius-sm);
  color: var(--k-text-2);
}

.k-icon-cell:hover {
  background: var(--k-surface-hover);
  color: var(--k-text);
}

.k-icon-name {
  font-size: 11px;
  color: var(--k-muted);
  overflow: hidden;
  text-overflow: ellipsis;
  max-width: 100%;
  white-space: nowrap;
}

.k-row-wrap {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--k-gap);
}

.k-btn {
  height: 34px;
  padding: 0 14px;
  border-radius: var(--k-radius-md);
  font-size: 13px;
  font-weight: 500;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  border: 1px solid var(--k-border-strong);
  background: var(--k-surface);
  color: var(--k-text);
  cursor: pointer;
  white-space: nowrap;
}

.k-btn:hover:not(:disabled) {
  background: var(--k-surface-hover);
}

.k-btn:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}

.k-btn-primary {
  background: var(--k-accent);
  border-color: var(--k-accent);
  color: var(--k-accent-ink);
  font-weight: 600;
}

.k-btn-primary:hover:not(:disabled) {
  background: color-mix(in srgb, var(--k-accent) 88%, var(--k-text));
  border-color: color-mix(in srgb, var(--k-accent) 88%, var(--k-text));
}

.k-btn-ghost {
  background: transparent;
  border-color: transparent;
  color: var(--k-text-2);
}

.k-btn-ghost:hover:not(:disabled) {
  background: var(--k-surface-2);
  color: var(--k-text);
}

.k-btn-danger {
  background: var(--k-red-bg);
  border-color: var(--k-red-border);
  color: var(--k-red);
  font-weight: 600;
}

.k-btn-sm {
  height: 28px;
  padding: 0 10px;
  font-size: 12px;
  border-radius: var(--k-radius-sm);
}

.k-btn-icon {
  width: 28px;
  height: 28px;
  padding: 0;
  border-radius: var(--k-radius-sm);
  display: inline-grid;
  place-items: center;
  color: var(--k-text-2);
  background: transparent;
  border: 1px solid transparent;
  cursor: pointer;
  flex: none;
}

.k-btn-icon.k-sm {
  width: 24px;
  height: 24px;
}

.k-btn-icon:hover {
  background: var(--k-surface-2);
  color: var(--k-text);
}

.k-tabs {
  display: flex;
  align-items: stretch;
  gap: 2px;
  border-bottom: 1px solid var(--k-border);
  margin-bottom: 14px;
}

.k-tab {
  position: relative;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 36px;
  padding: 0 12px;
  font-size: 13px;
  font-weight: 500;
  color: var(--k-muted);
  background: transparent;
  border: none;
  cursor: pointer;
}

.k-tab:hover {
  color: var(--k-text);
}

.k-tab.active {
  color: var(--k-text);
  font-weight: 600;
}

.k-tab.active::after {
  content: '';
  position: absolute;
  left: 0;
  right: 0;
  bottom: 0;
  height: var(--k-indicator-w);
  background: var(--k-accent);
}

.k-tab-count {
  font-size: 11px;
  color: var(--k-muted);
}

.k-form-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(190px, 1fr));
  gap: 12px;
}

.k-field {
  display: flex;
  flex-direction: column;
  gap: 5px;
  min-width: 0;
}

.k-label {
  font-size: 12px;
  font-weight: 500;
  color: var(--k-text-2);
}

.k-input {
  height: 32px;
  padding: 0 10px;
  border-radius: var(--k-radius-md);
  border: 1px solid var(--k-border-strong);
  background: var(--k-bg-deep);
  color: var(--k-text);
  font-size: 13px;
  width: 100%;
}

.k-input-invalid {
  border-color: var(--k-red);
}

.k-hint {
  font-size: 11px;
  color: var(--k-muted);
  line-height: 1.4;
}

.k-error {
  font-size: 11px;
  color: var(--k-red);
  line-height: 1.4;
}

.k-select-wrap,
.k-menu-wrap {
  position: relative;
}

.k-select-trigger {
  width: 100%;
  height: 32px;
  padding: 0 8px 0 10px;
  border-radius: var(--k-radius-md);
  border: 1px solid var(--k-border-strong);
  background: var(--k-bg-deep);
  color: var(--k-text);
  font-size: 13px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
  cursor: pointer;
}

.k-select-trigger:hover {
  background: var(--k-surface);
}

.k-floating {
  position: absolute;
  top: calc(100% + 4px);
  left: 0;
  min-width: 100%;
  background: var(--k-surface);
  border: 1px solid var(--k-border-strong);
  border-radius: var(--k-radius-lg);
  box-shadow: var(--k-shadow-lg);
  padding: 4px;
  z-index: 20;
  display: flex;
  flex-direction: column;
}

.k-floating-end {
  left: auto;
  right: 0;
  min-width: 168px;
}

.k-floating-item {
  width: 100%;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 7px 10px;
  border-radius: var(--k-radius-sm);
  font-size: 12px;
  color: var(--k-text-2);
  background: transparent;
  border: none;
  text-align: left;
  cursor: pointer;
  white-space: nowrap;
}

.k-floating-item:hover {
  background: var(--k-accent-bg);
  color: var(--k-text);
}

.k-floating-item.k-item-danger {
  color: var(--k-red);
}

.k-floating-item.k-item-danger:hover {
  background: var(--k-red-bg);
  color: var(--k-red);
}

.k-menu-sep {
  height: 1px;
  margin: 4px 6px;
  background: var(--k-border);
}

.k-status-layout {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
  gap: 16px;
  align-items: start;
}

.k-status-col {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.k-status-item {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  color: var(--k-text-2);
}

.k-dot {
  width: 7px;
  height: 7px;
  border-radius: var(--k-radius-full);
  display: inline-block;
  flex: none;
  background: var(--k-border-strong);
}

.k-dot.ok {
  background: var(--k-teal);
}

.k-dot.warn {
  background: var(--k-accent);
}

.k-dot.err {
  background: var(--k-red);
}

.k-dot.off {
  background: var(--k-muted);
}

.k-dot.idle {
  background: var(--k-border-strong);
}

@media (prefers-reduced-motion: no-preference) {
  @keyframes kDotPulse {
    0%, 100% {
      opacity: 1;
    }
    50% {
      opacity: 0.4;
    }
  }
  .k-dot.pulse {
    animation: kDotPulse 1.2s ease-in-out infinite;
  }
}

.k-badge {
  display: inline-flex;
  align-items: center;
  padding: 2px 8px;
  border-radius: var(--k-radius-sm);
  font-size: 11px;
  font-weight: 500;
  line-height: 1.3;
}

.k-badge-ok {
  background: var(--k-teal-bg);
  color: var(--k-teal);
}

.k-badge-warn {
  background: var(--k-accent-bg);
  color: var(--k-accent);
}

.k-badge-red {
  background: var(--k-red-bg);
  color: var(--k-red);
}

.k-badge-off {
  background: var(--k-surface-2);
  color: var(--k-text-2);
}

.k-empty {
  padding: 16px;
  border: 1px dashed var(--k-border-strong);
  border-radius: var(--k-radius-md);
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 8px;
}

.k-empty-icon {
  width: 32px;
  height: 32px;
  border-radius: var(--k-radius-md);
  border: 1px solid var(--k-border);
  background: var(--k-surface);
  color: var(--k-muted);
  display: grid;
  place-items: center;
}

.k-empty-title {
  margin: 0 !important;
  font-size: 13px;
  font-weight: 600;
  color: var(--k-text);
}

.k-empty-desc {
  margin: 0 !important;
  font-size: 12px;
  color: var(--k-muted);
  line-height: 1.4;
}

.k-wb-frame {
  display: flex;
  border: 1px solid var(--k-border);
  border-radius: var(--k-radius-md);
  overflow: visible;
  background: var(--k-bg);
  min-height: 256px;
}

.k-wb-rail {
  width: 176px;
  flex: none;
  background: var(--k-bg-ctx);
  border-right: 1px solid var(--k-border);
  display: flex;
  flex-direction: column;
}

.k-wb-rail.collapsed {
  width: 56px;
}

.k-wb-rail-head {
  height: var(--k-toolbar-h);
  padding: 0 10px;
  border-bottom: 1px solid var(--k-border);
  display: flex;
  align-items: center;
  gap: 8px;
}

.k-wb-brand {
  font-family: var(--d0-font-display);
  font-size: 14px;
  font-weight: 700;
  letter-spacing: -0.02em;
  color: var(--k-text);
}

.k-rail-toggle {
  margin-left: auto;
}

.k-wb-rail.collapsed .k-wb-rail-head {
  padding: 0;
  justify-content: center;
  gap: 2px;
}

.k-wb-rail.collapsed .k-rail-toggle {
  margin-left: 0;
}

.k-wb-rail-nav {
  display: flex;
  flex-direction: column;
  padding: 6px 0;
}

.k-rail-item {
  position: relative;
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 8px 14px;
  font-size: 13px;
  font-weight: 500;
  color: var(--k-text-2);
  background: transparent;
  border: none;
  cursor: pointer;
  text-align: left;
}

.k-wb-rail.collapsed .k-rail-item {
  justify-content: center;
  padding: 9px 0;
}

.k-rail-item:hover {
  background: var(--k-surface-hover);
  color: var(--k-text);
}

.k-sel-row {
  position: relative;
  background: var(--k-surface-2);
  color: var(--k-text);
}

.k-sel-row::before {
  content: '';
  position: absolute;
  left: 0;
  top: 0;
  bottom: 0;
  width: var(--k-indicator-w);
  background: var(--k-accent);
  pointer-events: none;
}

.k-wb-main {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
}

.k-wb-toolbar {
  display: flex;
  align-items: center;
  gap: 8px;
  min-height: var(--k-toolbar-h);
  padding: 0 12px;
  background: var(--k-bg-ctx);
  border-bottom: 1px solid var(--k-border);
}

.k-wb-title {
  font-family: var(--d0-font-display);
  font-size: 14px;
  font-weight: 700;
  letter-spacing: -0.02em;
}

.k-wb-meta {
  font-size: 12px;
  color: var(--k-muted);
  white-space: nowrap;
}

.k-spacer {
  flex: 1;
}

.k-wb-list {
  display: flex;
  flex-direction: column;
}

.k-list-row {
  position: relative;
  display: flex;
  align-items: center;
  gap: 10px;
  padding: var(--k-list-pad);
  border-bottom: 1px solid var(--k-border);
  cursor: pointer;
}

.k-list-row:last-child {
  border-bottom: none;
}

.k-list-row:hover {
  background: var(--k-surface-hover);
}

.k-list-main {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 1px;
}

.k-list-title {
  font-size: 13px;
  font-weight: 500;
  color: var(--k-text);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.k-list-sub {
  font-size: 11px;
  color: var(--k-muted);
}

.k-row-state {
  font-size: 11px;
  color: var(--k-muted);
  flex: none;
}

.k-row-hover {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  opacity: 0;
  pointer-events: none;
}

.k-list-row:hover .k-row-hover,
.k-list-row:focus-within .k-row-hover,
.k-list-row.k-sel-row .k-row-hover {
  opacity: 1;
  pointer-events: auto;
}

@media (max-width: 720px) {
  .k-status-layout {
    grid-template-columns: minmax(0, 1fr);
  }
  .k-contrast-meta {
    margin-left: 0;
  }
  .k-wb-rail {
    width: 56px;
  }
  .k-wb-brand,
  .k-rail-label {
    display: none;
  }
}
</style>
