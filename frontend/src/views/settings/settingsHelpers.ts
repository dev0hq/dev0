import type { UiSelectItem } from '../../components/ui';
import type { Config, UpdateStatus } from '../../lib/types';
import { loadPref } from '../../lib/ui';

export type SettingsTab = 'general' | 'appearance' | 'paths' | 'safety' | 'modules';

export const SETTINGS_TABS: readonly { id: SettingsTab; label: string }[] = [
  { id: 'general', label: 'General & Tray' },
  { id: 'appearance', label: 'Appearance' },
  { id: 'paths', label: 'Paths & Stack' },
  { id: 'safety', label: 'Safety & SSH' },
  { id: 'modules', label: 'Modules & Shortcuts' },
];

export const ALLOWED_SETTINGS_TABS: readonly SettingsTab[] = SETTINGS_TABS.map((t) => t.id);

export const DEFAULT_KEYBINDINGS: Record<string, string> = {
  palette: 'Ctrl+K',
  logs: 'Ctrl+`',
  refresh: 'Ctrl+R',
};

export const THEME_ITEMS: UiSelectItem[] = [
  { value: 'system', label: 'System (follows OS)' },
  { value: 'dark', label: 'Dark (Warm Graphite)' },
  { value: 'light', label: 'Light (Warm Stone)' },
];

export const DENSITY_ITEMS: UiSelectItem[] = [
  { value: 'comfortable', label: 'Comfortable' },
  { value: 'compact', label: 'Compact' },
];

export const WEB_SERVER_ITEMS: UiSelectItem[] = [
  { value: 'nginx', label: 'Nginx (default)' },
  { value: 'caddy', label: 'Caddy (auto TLS)' },
  { value: 'apache', label: 'Apache (.htaccess)' },
  { value: 'native', label: 'Native Go (SNI + FastCGI)' },
];

export const DEFAULT_DAEMON_CONFIG: NonNullable<Config['daemon']> = {
  enabled: false,
  autoStart: false,
  idleTimeoutSec: 300,
};

export const DEFAULT_REMOTES_CONFIG: NonNullable<Config['remotes']> = {
  defaultTimeoutSec: 30,
  allowAutoTunnel: false,
};

export const DEFAULT_PROXY_CONFIG: NonNullable<Config['proxy']> = {
  engine: 'nginx',
  httpPort: 80,
  httpsPort: 443,
  trafficCapture: false,
};

export function validateDaemonIdleTimeout(val: string): string {
  const trimmed = val.trim();
  if (!/^\d+$/.test(trimmed)) return 'Enter a whole number between 0 and 86400 seconds.';
  const n = Number(trimmed);
  if (n < 0 || n > 86400) return 'Idle timeout must be between 0 and 86400 seconds.';
  return '';
}

export const DARK_CANVAS = '#141311';
export const LIGHT_CANVAS = '#f3f0ea';

export function cloneConfig(c: Config): Config {
  return structuredClone(c) as Config;
}

export function appearanceSlice(c: Config): Pick<Config, 'theme' | 'density' | 'fontSize' | 'accentOverride'> {
  return {
    theme: c.theme,
    density: c.density,
    fontSize: c.fontSize,
    accentOverride: c.accentOverride,
  };
}

export function plainEqual(a: unknown, b: unknown): boolean {
  if (Object.is(a, b)) return true;
  if (typeof a !== 'object' || typeof b !== 'object' || a === null || b === null) return false;
  if (Array.isArray(a)) {
    if (!Array.isArray(b) || a.length !== b.length) return false;
    for (let i = 0; i < a.length; i++) {
      if (!plainEqual(a[i], b[i])) return false;
    }
    return true;
  }
  if (Array.isArray(b)) return false;
  const objA = a as Record<string, unknown>;
  const objB = b as Record<string, unknown>;
  let countA = 0;
  for (const k in objA) {
    if (!Object.prototype.hasOwnProperty.call(objA, k)) continue;
    const va = objA[k];
    if (va === undefined) continue;
    countA++;
    if (!Object.prototype.hasOwnProperty.call(objB, k) || !plainEqual(va, objB[k])) return false;
  }
  let countB = 0;
  for (const k in objB) {
    if (!Object.prototype.hasOwnProperty.call(objB, k)) continue;
    if (objB[k] !== undefined) countB++;
  }
  return countA === countB;
}

export function loadSettingsTab(): SettingsTab {
  const raw = loadPref('settingsTab', 'general');
  return (ALLOWED_SETTINGS_TABS as readonly string[]).includes(raw) ? (raw as SettingsTab) : 'general';
}

export function validateFontSize(val: string): string {
  const trimmed = val.trim();
  if (!/^\d+$/.test(trimmed)) return 'Enter a whole number between 12 and 18.';
  const n = Number(trimmed);
  if (n < 12 || n > 18) return 'Font size must be between 12 and 18 px.';
  return '';
}

export function validateRetention(val: string): string {
  const trimmed = val.trim();
  if (!/^\d+$/.test(trimmed)) return 'Enter a whole number between 1 and 100.';
  const n = Number(trimmed);
  if (n < 1 || n > 100) return 'Retention count must be between 1 and 100.';
  return '';
}

export function validateTld(raw: string): string {
  const t = (raw ?? '').trim();
  if (!t) return 'Local TLD cannot be empty.';
  if (!/^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]*[a-z0-9])?)*$/i.test(t)) {
    return 'Use letters, digits, or hyphens without a leading dot (e.g. test, local.test).';
  }
  return '';
}

export function validateBindAddress(raw: string): string {
  const addr = (raw ?? '').trim();
  if (!addr) return 'Bind address cannot be empty (e.g. 127.0.0.1).';
  if (/\s/.test(addr)) return 'Bind address must not contain spaces.';
  return '';
}

export function validateDnsPort(val: string): string {
  const trimmed = val.trim();
  if (!/^\d+$/.test(trimmed)) return 'Enter port 53 or a number between 1024 and 65535.';
  const n = Number(trimmed);
  if (n !== 53 && (n < 1024 || n > 65535)) return 'DNS port must be 53 or between 1024 and 65535.';
  return '';
}

export function validateProxyPort(val: string, label: string): string {
  const trimmed = val.trim();
  if (!/^\d+$/.test(trimmed)) return `${label} must be a whole number between 1 and 65535.`;
  const n = Number(trimmed);
  if (n < 1 || n > 65535) return `${label} must be between 1 and 65535.`;
  return '';
}

export function validateRemotesTimeout(val: string): string {
  const trimmed = val.trim();
  if (!/^\d+$/.test(trimmed)) return 'Remote timeout must be a whole number between 5 and 600 seconds.';
  const n = Number(trimmed);
  if (n < 5 || n > 600) return 'Remote timeout must be between 5 and 600 seconds.';
  return '';
}

export function validateAccent(raw: string): string {
  const trimmed = (raw ?? '').trim();
  return trimmed && !/^#[0-9a-fA-F]{6}$/.test(trimmed)
    ? 'Use a 6-digit hex color like #E5A93B (or leave blank for default).'
    : '';
}

export function getSecretsTone(status: string): 'ok' | 'warn' | 'err' | 'off' {
  const low = status.toLowerCase();
  if (low === 'checking') return 'off';
  if (low.includes('fail') || low.includes('error') || low.includes('unavail')) return 'err';
  if (low.includes('preview') || low.includes('warn') || low.includes('fallback')) return 'warn';
  return 'ok';
}

export function getUpdateTone(updateStatus: UpdateStatus | null): 'ok' | 'warn' | 'off' {
  const st = updateStatus?.state;
  if (st === 'ready' || updateStatus?.available) return 'warn';
  if (st === 'up-to-date' || st === 'idle') return 'ok';
  return 'off';
}

export function getUpdateStateLabel(updateStatus: UpdateStatus | null): string {
  const st = updateStatus?.state;
  if (st === 'ready') return 'Restart to apply update';
  if (updateStatus?.available && updateStatus.latestVersion) return `v${updateStatus.latestVersion} available`;
  if (st === 'up-to-date') return 'Up to date';
  if (!st || st === 'unconfigured') return 'Not configured';
  return st;
}
