<script lang="ts">
  import { onDestroy, onMount, untrack } from 'svelte';
  import ConfirmModal from '../components/ConfirmModal.svelte';
  import { UiButton, UiFormField, UiSelect, UiStatusDot, UiToolbar, type UiSelectItem } from '../components/ui';
  import SettingsPathsTab from './settings/SettingsPathsTab.svelte';
  import SettingsSafetyTab from './settings/SettingsSafetyTab.svelte';
  import { coreApi, runtimeApi } from '../lib/coreApi';
  import { cachedFetch, invalidateCache, setCached } from '../lib/ttlCache';
  import { databaseApi } from '../modules/database/api';
  import { settingsApi } from '../modules/settings/api';
  import type { ModuleSpec } from '../lib/moduleTypes';
  import { accentInkFor, contrastRatio, copyText, loadPref, savePref } from '../lib/ui';
  import type { Config, Density, DetectedStack, EditorInfo, Paths, ThemeMode, UpdateStatus } from '../lib/types';

  function cloneConfig(c: Config): Config {
    return structuredClone($state.snapshot(c)) as Config;
  }

  function appearanceSlice(c: Config): Pick<Config, 'theme' | 'density' | 'fontSize' | 'accentOverride'> {
    return {
      theme: c.theme,
      density: c.density,
      fontSize: c.fontSize,
      accentOverride: c.accentOverride,
    };
  }

  function plainEqual(a: unknown, b: unknown): boolean {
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

  interface TabRequest {
    seq: number;
    tab: string;
  }

  interface Props {
    cfg: Config;
    paths: Paths;
    version: string;
    platform: string;
    goVersion: string;
    modules: ModuleSpec[];
    isActive?: boolean;
    tabRequest?: TabRequest | null;
    onApplyAppearance: (next: Pick<Config, 'theme' | 'density' | 'fontSize' | 'accentOverride'>) => void;
    onSave: (next: Config) => Promise<boolean | void>;
    onImported: (next: Config) => Promise<void>;
    onLog: (source: string, level: string, message: string) => void;
    saveState: string;
  }

  type SettingsTab = 'general' | 'appearance' | 'paths' | 'safety' | 'modules';
  const SETTINGS_TABS: readonly { id: SettingsTab; label: string }[] = [
    { id: 'general', label: 'General & Tray' },
    { id: 'appearance', label: 'Appearance' },
    { id: 'paths', label: 'Paths & Stack' },
    { id: 'safety', label: 'Safety & SSH' },
    { id: 'modules', label: 'Modules & Shortcuts' },
  ];
  const ALLOWED_SETTINGS_TABS: readonly SettingsTab[] = SETTINGS_TABS.map((t) => t.id);
  const DEFAULT_KEYBINDINGS: Record<string, string> = {
    palette: 'Ctrl+K',
    logs: 'Ctrl+`',
    refresh: 'Ctrl+R',
  };
  const THEME_ITEMS: UiSelectItem[] = [
    { value: 'system', label: 'System (follows Windows)' },
    { value: 'dark', label: 'Dark (Warm Graphite)' },
    { value: 'light', label: 'Light (Warm Stone)' },
  ];
  const DENSITY_ITEMS: UiSelectItem[] = [
    { value: 'comfortable', label: 'Comfortable' },
    { value: 'compact', label: 'Compact' },
  ];
  const WEB_SERVER_ITEMS: UiSelectItem[] = [
    { value: 'nginx', label: 'Nginx (default)' },
    { value: 'caddy', label: 'Caddy (auto TLS)' },
    { value: 'apache', label: 'Apache (.htaccess)' },
  ];
  type VhostConfig = Config & {
    webServer?: 'nginx' | 'caddy' | 'apache' | string;
    dnsEnabled?: boolean;
    dnsPort?: number;
  };
  const DARK_CANVAS = '#141311';
  const LIGHT_CANVAS = '#f3f0ea';

  function loadSettingsTab(): SettingsTab {
    const raw = loadPref('settingsTab', 'general');
    return (ALLOWED_SETTINGS_TABS as readonly string[]).includes(raw) ? (raw as SettingsTab) : 'general';
  }

  let {
    cfg,
    paths,
    version,
    platform,
    goVersion,
    modules,
    isActive = true,
    tabRequest = null,
    onApplyAppearance,
    onSave,
    onImported,
    onLog,
    saveState,
  }: Props = $props();

  let tab = $state<SettingsTab>(loadSettingsTab());
  let draft = $state<Config>(untrack(() => cloneConfig(cfg)));
  let lastCfgRef: Config = untrack(() => cfg);
  let baselineObj = $state<Config>(untrack(() => cloneConfig(cfg)));
  let saving = $state(false);
  let lastTabReqSeq = 0;

  let fontSizeDraft = $state(untrack(() => String(cfg.fontSize ?? 14)));
  let retentionDraft = $state(untrack(() => String(cfg.backupRetention ?? 10)));
  let dnsPortDraft = $state(untrack(() => String((cfg as VhostConfig).dnsPort ?? 5353)));

  let profileExport = $state('');
  let exportPanelEl = $state<HTMLElement | undefined>(undefined);
  let knownHostsText = $state('');
  let knownHostsLoading = $state(false);
  let knownHostsError = $state('');
  let secretsStatus = $state('Checking');
  let osAutostart = $state<boolean | null>(null);
  let updateStatus = $state<UpdateStatus | null>(null);
  let checkingUpdates = $state(false);
  let installingUpdate = $state(false);
  let appearanceTimer: ReturnType<typeof setTimeout> | undefined;

  // Editors & Laragon/XAMPP Importer state
  let detectedEditors = $state.raw<EditorInfo[]>([]);
  let editorsError = $state('');
  let customEdName = $state('');
  let customEdPath = $state('');
  let customEdArgs = $state('{{.Path}}');
  let detectedStacks = $state.raw<DetectedStack[]>([]);
  let importApache = $state(true);
  let importApachePort = $state(8080);
  let profileName = $state('');
  let cryptoPass = $state('');
  let cryptoBlob = $state('');

  let confirmState = $state<{
    title: string;
    message: string;
    detail?: string;
    confirmLabel: string;
    danger: boolean;
    run: () => void | Promise<void>;
  } | null>(null);

  const foundEditors = $derived(detectedEditors.filter((e) => e.found));
  const isDirty = $derived(!plainEqual(draft, baselineObj));
  const isNonLoopbackBind = $derived.by(() => {
    const addr = (draft.bindAddress ?? '').trim();
    return addr !== '127.0.0.1' && addr !== '::1';
  });

  const accentRaw = $derived((draft.accentOverride ?? '').trim());
  const accentValidHex = $derived(/^#[0-9a-fA-F]{6}$/.test(accentRaw));
  const accentError = $derived(
    accentRaw && !accentValidHex ? 'Use a 6-digit hex color like #E5A93B (or leave blank for default).' : '',
  );
  const effectiveAccentHex = $derived(accentValidHex ? accentRaw : draft.theme === 'light' ? '#835714' : '#e5a93b');
  const accentContrast = $derived.by(() => {
    const hex = effectiveAccentHex;
    const darkRatio = contrastRatio(hex, DARK_CANVAS);
    const lightRatio = contrastRatio(hex, LIGHT_CANVAS);
    const ink = accentInkFor(hex);
    const inkRatio = contrastRatio(hex, ink);
    return { hex, darkRatio, lightRatio, ink, inkRatio };
  });

  const fontSizeError = $derived.by(() => {
    const trimmed = fontSizeDraft.trim();
    if (!/^\d+$/.test(trimmed)) return 'Enter a whole number between 12 and 18.';
    const n = Number(trimmed);
    if (n < 12 || n > 18) return 'Font size must be between 12 and 18 px.';
    return '';
  });

  const retentionError = $derived.by(() => {
    const trimmed = retentionDraft.trim();
    if (!/^\d+$/.test(trimmed)) return 'Enter a whole number between 1 and 100.';
    const n = Number(trimmed);
    if (n < 1 || n > 100) return 'Retention count must be between 1 and 100.';
    return '';
  });

  const tldError = $derived.by(() => {
    const t = (draft.tld ?? '').trim();
    if (!t) return 'Local TLD cannot be empty.';
    if (!/^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]*[a-z0-9])?)*$/i.test(t)) {
      return 'Use letters, digits, or hyphens without a leading dot (e.g. test, local.test).';
    }
    return '';
  });

  const bindError = $derived.by(() => {
    const addr = (draft.bindAddress ?? '').trim();
    if (!addr) return 'Bind address cannot be empty (e.g. 127.0.0.1).';
    if (/\s/.test(addr)) return 'Bind address must not contain spaces.';
    return '';
  });

  const dnsPortError = $derived.by(() => {
    const trimmed = dnsPortDraft.trim();
    if (!/^\d+$/.test(trimmed)) return 'Enter port 53 or a number between 1024 and 65535.';
    const n = Number(trimmed);
    if (n !== 53 && (n < 1024 || n > 65535)) return 'DNS port must be 53 or between 1024 and 65535.';
    return '';
  });

  const draftWebServer = $derived(((draft as VhostConfig).webServer ?? 'nginx').toLowerCase() || 'nginx');
  const draftDnsEnabled = $derived(Boolean((draft as VhostConfig).dnsEnabled));

  const keybindingConflicts = $derived.by(() => {
    const seen = new Map<string, string[]>();
    for (const [k, v] of Object.entries(draft.keybindings ?? {})) {
      const norm = v.trim().toLowerCase();
      if (!norm) continue;
      if (!seen.has(norm)) seen.set(norm, []);
      seen.get(norm)!.push(k);
    }
    const conflicts: string[] = [];
    for (const [combo, keys] of seen.entries()) {
      if (keys.length > 1) {
        conflicts.push(`${combo} (${keys.join(', ')})`);
      }
    }
    return conflicts;
  });

  const hardValidationError = $derived(
    accentError || fontSizeError || tldError || bindError || retentionError || dnsPortError,
  );

  const secretsTone = $derived.by((): 'ok' | 'warn' | 'err' | 'off' => {
    const low = secretsStatus.toLowerCase();
    if (low === 'checking') return 'off';
    if (low.includes('fail') || low.includes('error') || low.includes('unavail')) return 'err';
    if (low.includes('preview') || low.includes('warn') || low.includes('fallback')) return 'warn';
    return 'ok';
  });

  const updateTone = $derived.by((): 'ok' | 'warn' | 'off' => {
    const st = updateStatus?.state;
    if (st === 'ready' || updateStatus?.available) return 'warn';
    if (st === 'up-to-date' || st === 'idle') return 'ok';
    return 'off';
  });

  const updateStateLabel = $derived.by(() => {
    const st = updateStatus?.state;
    if (st === 'ready') return 'Restart to apply update';
    if (updateStatus?.available && updateStatus.latestVersion) return `v${updateStatus.latestVersion} available`;
    if (st === 'up-to-date') return 'Up to date';
    if (!st || st === 'unconfigured') return 'Not configured';
    return st;
  });

  // Sync incoming cfg updates only for server-changed fields or when draft is clean.
  $effect(() => {
    const incoming = cfg;
    untrack(() => {
      if (incoming === lastCfgRef) return;
      const dirty = !plainEqual(draft, baselineObj);
      lastCfgRef = incoming;
      if (!dirty) {
        draft = cloneConfig(incoming);
        baselineObj = cloneConfig(incoming);
        fontSizeDraft = String(incoming.fontSize ?? 14);
        retentionDraft = String(incoming.backupRetention ?? 10);
        dnsPortDraft = String((incoming as VhostConfig).dnsPort ?? 5353);
      }
    });
  });

  $effect(() => {
    const req = tabRequest;
    if (!req || req.seq === lastTabReqSeq) return;
    untrack(() => {
      lastTabReqSeq = req.seq;
      if ((ALLOWED_SETTINGS_TABS as readonly string[]).includes(req.tab)) {
        setTab(req.tab as SettingsTab);
      }
    });
  });

  function mergeServerFields(next: Config, fields: Array<keyof Config>) {
    const nextDraft: Record<string, unknown> = { ...draft };
    const nextBase: Record<string, unknown> = { ...baselineObj };
    const src = $state.snapshot(next) as unknown as Record<string, unknown>;
    for (const f of fields) {
      const val = src[f];
      nextDraft[f] = structuredClone(val);
      nextBase[f] = structuredClone(val);
    }
    draft = nextDraft as unknown as Config;
    baselineObj = nextBase as unknown as Config;
  }

  function scheduleAppearanceApply() {
    if (appearanceTimer) clearTimeout(appearanceTimer);
    if (accentError || fontSizeError) return;
    appearanceTimer = setTimeout(() => {
      appearanceTimer = undefined;
      if (accentError || fontSizeError) return;
      onApplyAppearance(appearanceSlice(draft));
    }, 120);
  }

  function handleFontSizeInput(val: string) {
    fontSizeDraft = val;
    const trimmed = val.trim();
    if (!/^\d+$/.test(trimmed)) return;
    const n = Number(trimmed);
    if (n >= 12 && n <= 18) {
      draft.fontSize = n;
      scheduleAppearanceApply();
    }
  }

  function handleRetentionInput(val: string) {
    retentionDraft = val;
    const trimmed = val.trim();
    if (!/^\d+$/.test(trimmed)) return;
    const n = Number(trimmed);
    if (n >= 1 && n <= 100) {
      draft.backupRetention = n;
    }
  }

  function handleDnsPortInput(val: string) {
    dnsPortDraft = val;
    const trimmed = val.trim();
    if (!/^\d+$/.test(trimmed)) return;
    const n = Number(trimmed);
    if (n === 53 || (n >= 1024 && n <= 65535)) {
      (draft as VhostConfig).dnsPort = n;
    }
  }

  function setWebServer(val: string) {
    (draft as VhostConfig).webServer = val;
  }

  function setDnsEnabled(enabled: boolean) {
    (draft as VhostConfig).dnsEnabled = enabled;
  }

  function handleAccentPicker(val: string) {
    draft.accentOverride = val.toUpperCase();
    scheduleAppearanceApply();
  }

  function resetAccent() {
    draft.accentOverride = '';
    scheduleAppearanceApply();
  }

  function setTab(next: SettingsTab) {
    tab = next;
    savePref('settingsTab', next);
    if (next === 'safety') void loadSafety();
  }

  function handleTabKeydown(e: KeyboardEvent, idx: number) {
    let nextIdx = -1;
    if (e.key === 'ArrowRight' || e.key === 'ArrowDown') nextIdx = (idx + 1) % SETTINGS_TABS.length;
    else if (e.key === 'ArrowLeft' || e.key === 'ArrowUp') {
      nextIdx = (idx - 1 + SETTINGS_TABS.length) % SETTINGS_TABS.length;
    } else if (e.key === 'Home') nextIdx = 0;
    else if (e.key === 'End') nextIdx = SETTINGS_TABS.length - 1;
    if (nextIdx >= 0) {
      e.preventDefault();
      const target = SETTINGS_TABS[nextIdx];
      setTab(target.id);
      queueMicrotask(() => {
        document.getElementById(`stab-${target.id}`)?.focus();
      });
    }
  }

  function isDraftModuleEnabled(id: string, required?: boolean): boolean {
    if (required) return true;
    if (Array.isArray(draft.disabledModules)) {
      return !draft.disabledModules.includes(id);
    }
    return draft.enabledModules.includes(id);
  }

  function stageToggleModule(id: string) {
    const spec = modules.find((m) => m.id === id);
    if (spec?.required) return;
    const set = new Set(modules.filter((m) => isDraftModuleEnabled(m.id, m.required)).map((m) => m.id));
    if (set.has(id)) {
      if (set.size <= 2) {
        onLog('config', 'warn', 'At least two modules must remain enabled.');
        return;
      }
      set.delete(id);
    } else {
      set.add(id);
    }
    draft.enabledModules = Array.from(set);
    draft.disabledModules = modules.filter((m) => !m.required && !set.has(m.id)).map((m) => m.id);
  }

  function resetKeybindings() {
    draft.keybindings = { ...DEFAULT_KEYBINDINGS };
    onLog('config', 'info', 'Reset keyboard shortcuts to defaults (click Save settings to persist)');
  }

  function requestDiscardChanges() {
    if (!isDirty) return;
    confirmState = {
      title: 'Discard unsaved changes?',
      message: 'Revert all modified settings back to the last saved configuration?',
      confirmLabel: 'Discard changes',
      danger: true,
      run: () => {
        if (appearanceTimer) {
          clearTimeout(appearanceTimer);
          appearanceTimer = undefined;
        }
        draft = cloneConfig(baselineObj);
        fontSizeDraft = String(baselineObj.fontSize ?? 14);
        retentionDraft = String(baselineObj.backupRetention ?? 10);
        dnsPortDraft = String((baselineObj as VhostConfig).dnsPort ?? 5353);
        onApplyAppearance(appearanceSlice(baselineObj));
      },
    };
  }

  async function save() {
    if (saving) return;
    if (hardValidationError) {
      onLog('config', 'warn', hardValidationError);
      return;
    }
    if (appearanceTimer) {
      clearTimeout(appearanceTimer);
      appearanceTimer = undefined;
    }
    saving = true;
    try {
      const clean: Config = {
        ...cloneConfig(draft),
        tld: draft.tld.trim(),
        bindAddress: draft.bindAddress.trim(),
        accentOverride: (draft.accentOverride ?? '').trim(),
        wwwRoots: draft.wwwRoots.map((s) => s.trim()).filter(Boolean),
      };
      const result = await onSave(clean);
      if (result === false) return;
      invalidateCache('settings:autostart');
      invalidateCache('meta:editors');
      draft = cloneConfig(clean);
      baselineObj = cloneConfig(clean);
      fontSizeDraft = String(clean.fontSize);
      retentionDraft = String(clean.backupRetention);
      dnsPortDraft = String((clean as VhostConfig).dnsPort ?? 5353);
    } finally {
      saving = false;
    }
  }

  function handleWindowKeydown(e: KeyboardEvent) {
    if (!isActive || confirmState) return;
    const ctrl = e.ctrlKey || e.metaKey;
    if (ctrl && !e.shiftKey && e.key.toLowerCase() === 's') {
      e.preventDefault();
      if (!saving && !hardValidationError) {
        void save();
      }
    }
  }

  async function addWwwRoot() {
    try {
      const picked = await coreApi.pickDirectory('Select project root folder', draft.wwwRoots[0] || '');
      if (!picked) return;
      const exists = draft.wwwRoots.some((r) => r.toLowerCase() === picked.toLowerCase());
      if (!exists) {
        draft.wwwRoots = [...draft.wwwRoots, picked];
        onLog('config', 'info', `added project root ${picked} (click Save settings)`);
      }
    } catch (err) {
      onLog('config', 'err', String(err));
    }
  }

  function removeWwwRoot(idx: number) {
    draft.wwwRoots = draft.wwwRoots.filter((_, i) => i !== idx);
  }

  async function browseField(field: 'runtimeDir' | 'backupDir', title: string) {
    try {
      const picked = await coreApi.pickDirectory(title, draft[field] || '');
      if (picked) {
        draft[field] = picked;
      }
    } catch (err) {
      onLog('config', 'err', String(err));
    }
  }

  async function loadSecretsHealth(force = false) {
    try {
      secretsStatus = await cachedFetch('settings:secretsHealth', 45_000, () => coreApi.getSecretsHealth(), force);
    } catch (err) {
      secretsStatus = String(err);
    }
  }

  async function loadKnownHosts() {
    knownHostsLoading = true;
    knownHostsError = '';
    try {
      knownHostsText = await coreApi.readKnownHosts();
    } catch (err) {
      const msg = String(err);
      knownHostsError = msg;
      onLog('ssh', 'err', msg);
    } finally {
      knownHostsLoading = false;
    }
  }

  async function loadSafety() {
    await Promise.all([loadSecretsHealth(), loadKnownHosts()]);
  }

  function requestRevokeKnownHost(rawLine: string, hostLabel: string) {
    confirmState = {
      title: `Revoke host key for "${hostLabel}"?`,
      message: 'Removing this known_hosts entry forces re-verification the next time you connect.',
      detail: rawLine,
      confirmLabel: 'Revoke key',
      danger: true,
      run: async () => {
        try {
          knownHostsText = await coreApi.removeKnownHost(rawLine);
          onLog('ssh', 'ok', `Revoked trusted key for ${hostLabel}`);
        } catch (err) {
          onLog('ssh', 'err', String(err));
        }
      },
    };
  }

  function requestPruneBackups() {
    confirmState = {
      title: 'Prune old database backups?',
      message: `Delete older backup snapshots beyond the latest ${draft.backupRetention} kept per database?`,
      confirmLabel: 'Prune backups',
      danger: true,
      run: async () => {
        try {
          const n = await databaseApi.pruneBackupsNow();
          invalidateCache('db:backups');
          onLog('backup', 'ok', `pruned ${n} old snapshots (keeping ${draft.backupRetention})`);
        } catch (err) {
          onLog('backup', 'err', String(err));
        }
      },
    };
  }

  function requestQuitApp() {
    confirmState = {
      title: 'Exit dev0 completely?',
      message: 'Closing dev0 stops managed local services and terminates active terminal or SSH sessions.',
      confirmLabel: 'Exit dev0',
      danger: true,
      run: () => {
        void coreApi.quitApp();
      },
    };
  }

  async function performExportEncrypted() {
    const pass = cryptoPass;
    if (pass.length < 12) {
      onLog('profile', 'warn', 'Passphrase must be at least 12 characters to export an encrypted profile');
      return;
    }
    try {
      cryptoBlob = await settingsApi.exportEncryptedProfile(pass);
      cryptoPass = '';
      onLog('profile', 'ok', 'Encrypted profile ready to copy');
    } catch (err) {
      onLog('profile', 'err', String(err));
    }
  }

  function requestExportEncrypted() {
    if (cryptoPass.length < 12) {
      onLog('profile', 'warn', 'Passphrase must be at least 12 characters to export an encrypted profile');
      return;
    }
    if (cryptoBlob.trim()) {
      confirmState = {
        title: 'Overwrite existing encrypted bundle?',
        message: 'Replace the text currently in the bundle box with a freshly exported encrypted profile?',
        confirmLabel: 'Overwrite & export',
        danger: true,
        run: performExportEncrypted,
      };
      return;
    }
    void performExportEncrypted();
  }

  async function doImportEncrypted() {
    const pass = cryptoPass;
    const blob = cryptoBlob;
    if (pass.length < 12 || !blob.trim()) return;
    try {
      const next = await settingsApi.importEncryptedProfile(blob, pass);
      cryptoPass = '';
      draft = cloneConfig(next);
      baselineObj = cloneConfig(next);
      fontSizeDraft = String(next.fontSize ?? 14);
      retentionDraft = String(next.backupRetention ?? 10);
      await onImported(next);
      onLog('profile', 'ok', 'Imported encrypted profile bundle');
    } catch (err) {
      onLog('profile', 'err', String(err));
    }
  }

  function requestImportEncrypted() {
    confirmState = {
      title: 'Import encrypted profile bundle?',
      message:
        'Importing this bundle replaces your current settings, saved SSH hosts, and database connections. Only import bundles you trust.',
      confirmLabel: 'Import bundle',
      danger: true,
      run: doImportEncrypted,
    };
  }

  async function doExport() {
    try {
      profileExport = await settingsApi.exportProfile();
      queueMicrotask(() => {
        exportPanelEl?.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
      });
    } catch (err) {
      onLog('profile', 'err', String(err));
    }
  }

  async function copyProfileExport() {
    if (!profileExport) return;
    const ok = await copyText(profileExport);
    onLog('profile', ok ? 'ok' : 'warn', ok ? 'Copied profile export JSON.' : 'Clipboard write failed.');
  }

  async function saveProfileFile() {
    if (!profileExport) return;
    try {
      const saved = await coreApi.saveFileWithDialog(
        'Save profile export',
        'dev0-profile.json',
        'JSON',
        '*.json',
        profileExport,
      );
      if (saved) onLog('profile', 'ok', `Saved profile to ${saved}`);
    } catch (err) {
      onLog('profile', 'err', String(err));
    }
  }

  async function runUpdateCheck() {
    checkingUpdates = true;
    try {
      updateStatus = await coreApi.checkForUpdates();
      setCached('settings:updateStatus', updateStatus, 60_000);
      if (updateStatus.available) {
        onLog('updater', 'info', `Update available: ${updateStatus.latestVersion}`);
      } else {
        onLog('updater', 'ok', 'dev0 is up to date');
      }
    } catch (err) {
      onLog('updater', 'warn', String(err));
    } finally {
      checkingUpdates = false;
    }
  }

  async function runUpdateInstall() {
    installingUpdate = true;
    try {
      await coreApi.installUpdate();
      updateStatus = await coreApi.getUpdateStatus();
      setCached('settings:updateStatus', updateStatus, 60_000);
      onLog('updater', 'ok', 'Update staged; restart dev0 to finish');
    } catch (err) {
      onLog('updater', 'err', String(err));
    } finally {
      installingUpdate = false;
    }
  }

  async function sendTestToast() {
    try {
      await coreApi.sendTestNotification();
      onLog('notify', 'ok', 'Sent test Windows notification');
    } catch (err) {
      onLog('notify', 'warn', String(err));
    }
  }

  async function loadEditors(force = false) {
    editorsError = '';
    try {
      detectedEditors = await cachedFetch('meta:editors', 60_000, () => runtimeApi.listEditors(), force);
    } catch (err) {
      detectedEditors = [];
      const msg = String(err);
      editorsError = msg;
      onLog('editor', 'err', `Failed to load installed editors: ${msg}`);
    }
  }

  async function pickCustomEditorExe() {
    try {
      const p = await coreApi.pickFile('Select editor executable', 'Executable', '*.exe;*.cmd;*.bat');
      if (p) customEdPath = p;
    } catch (err) {
      onLog('editor', 'err', String(err));
    }
  }

  function addCustomEditor() {
    if (!customEdName.trim() || !customEdPath.trim()) return;
    const id =
      customEdName
        .trim()
        .toLowerCase()
        .replace(/[^a-z0-9]+/g, '-')
        .replace(/^-|-$/g, '') || `editor-${Date.now()}`;
    const args = customEdArgs.trim() ? customEdArgs.trim().split(/\s+/) : ['{{.Path}}'];
    const existing = draft.customEditors ?? [];
    draft.customEditors = [
      ...existing.filter((e) => e.id !== id),
      { id, name: customEdName.trim(), path: customEdPath.trim(), args },
    ];
    if (!draft.defaultEditor) draft.defaultEditor = id;
    customEdName = '';
    customEdPath = '';
    customEdArgs = '{{.Path}}';
    onLog('editor', 'info', `Added ${id} (click Save settings to persist)`);
  }

  function removeCustomEditor(id: string) {
    draft.customEditors = (draft.customEditors ?? []).filter((e) => e.id !== id);
    if (draft.defaultEditor === id) draft.defaultEditor = '';
  }

  async function scanStacks(extraDir = '') {
    try {
      detectedStacks = await runtimeApi.scanExternalStacks(extraDir);
      if (detectedStacks.length === 0) onLog('importer', 'info', 'No Laragon/XAMPP stacks found automatically');
    } catch (err) {
      onLog('importer', 'err', String(err));
    }
  }

  async function browseAndScanStack() {
    try {
      const picked = await coreApi.pickDirectory('Select Laragon or XAMPP root folder', '');
      if (picked) await scanStacks(picked);
    } catch (err) {
      onLog('importer', 'err', String(err));
    }
  }

  async function runImport(st: DetectedStack) {
    try {
      const hasApache = Boolean(st.services.apache);
      const next = await runtimeApi.applyStackImport(st, true, hasApache && importApache, importApachePort);
      // Merge only importer-owned fields so unrelated dirty draft edits remain intact.
      mergeServerFields(next, ['wwwRoots', 'runtimeDir', 'activePhp']);
      await onImported(next);
      onLog('importer', 'ok', `Imported ${st.kind} from ${st.rootDir}`);
    } catch (err) {
      onLog('importer', 'err', String(err));
    }
  }

  async function saveProfile() {
    if (!profileName.trim()) return;
    try {
      const next = await settingsApi.saveStackProfile({
        name: profileName.trim(),
        activePhp: draft.activePhp,
        defaultEditor: draft.defaultEditor,
      });
      profileName = '';
      mergeServerFields(next, ['profiles']);
      await onImported(next);
      onLog('profiles', 'ok', 'Saved stack profile.');
    } catch (err) {
      onLog('profiles', 'err', String(err));
    }
  }

  async function applyProfile(name: string) {
    try {
      const next = await settingsApi.applyStackProfile(name);
      mergeServerFields(next, ['activePhp', 'defaultEditor', 'profiles']);
      await onImported(next);
      onLog('profiles', 'ok', `Applied profile "${name}".`);
    } catch (err) {
      onLog('profiles', 'err', String(err));
    }
  }

  function requestDeleteProfile(name: string) {
    confirmState = {
      title: `Delete stack profile "${name}"?`,
      message: 'Remove this saved PHP and editor preset?',
      confirmLabel: 'Delete profile',
      danger: true,
      run: async () => {
        try {
          const next = await settingsApi.deleteStackProfile(name);
          mergeServerFields(next, ['profiles']);
          await onImported(next);
          onLog('profiles', 'info', `Deleted profile "${name}".`);
        } catch (err) {
          onLog('profiles', 'err', String(err));
        }
      },
    };
  }

  onMount(() => {
    if (tab === 'safety') {
      void loadSafety();
    } else {
      void loadSecretsHealth(false);
    }
    void loadEditors(false);
    void cachedFetch('settings:autostart', 60_000, () => coreApi.getAutostartStatus())
      .then((ok) => (osAutostart = ok))
      .catch(() => (osAutostart = null));
    void cachedFetch('settings:updateStatus', 60_000, () => coreApi.getUpdateStatus())
      .then((st) => (updateStatus = st))
      .catch(() => (updateStatus = null));
  });

  onDestroy(() => {
    if (appearanceTimer) {
      clearTimeout(appearanceTimer);
      appearanceTimer = undefined;
    }
    // Revert any live previewed CSS changes if the user leaves without saving.
    if (!plainEqual(draft, baselineObj)) {
      onApplyAppearance(appearanceSlice(baselineObj));
    }
  });
</script>

<svelte:window onkeydown={handleWindowKeydown} />

<div class="workbench">
  <UiToolbar title="Settings">
    {#snippet meta()}
      {#if isDirty}
        <span class="badge warn">Unsaved changes</span>
      {:else if saveState}
        <span class="badge ok">{saveState}</span>
      {/if}
    {/snippet}
    {#snippet actions()}
      {#if isDirty}
        <UiButton size="sm" onclick={requestDiscardChanges}>Discard</UiButton>
      {/if}
      <UiButton size="sm" icon="download" onclick={doExport}>Export profile</UiButton>
      <UiButton
        variant="primary"
        size="sm"
        disabled={saving || Boolean(hardValidationError)}
        title={hardValidationError || 'Save settings (Ctrl+S)'}
        onclick={() => void save()}
      >
        {saving ? 'Saving…' : 'Save settings'}
      </UiButton>
    {/snippet}
  </UiToolbar>

  {#if hardValidationError}
    <div class="inline-banner err" role="alert">Fix before saving: {hardValidationError}</div>
  {/if}

  <div class="settings-split">
    <nav class="settings-rail" aria-label="Settings sections">
      <div class="stab-rail" role="tablist" aria-label="Settings sections">
        {#each SETTINGS_TABS as st, idx (st.id)}
          <button
            id="stab-{st.id}"
            class="stab"
            class:sel-row={tab === st.id}
            type="button"
            role="tab"
            tabindex={tab === st.id ? 0 : -1}
            aria-selected={tab === st.id}
            onclick={() => setTab(st.id)}
            onkeydown={(e) => handleTabKeydown(e, idx)}
          >
            {st.label}
          </button>
        {/each}
      </div>
    </nav>

    <div class="wb-scroll">
      <div class="settings-content">
        {#if tab === 'general'}
          <section class="settings-section">
            <div class="section-head">
              <h2 class="section-title">Startup and system tray</h2>
            </div>
            <div class="check-list">
              <label class="check-row">
                <span class="check-row-meta">
                  <span class="check-row-title">Minimize to system tray on close</span>
                  <span class="check-row-desc">
                    Keeps local services running in the notification area. Right-click the tray icon to exit.
                  </span>
                </span>
                <input type="checkbox" bind:checked={draft.minimizeToTray} />
              </label>
              <label class="check-row">
                <span class="check-row-meta">
                  <span class="check-row-title">Start dev0 when signing in to Windows</span>
                  <span class="check-row-desc">
                    Starts automatically when you sign in.{osAutostart === null
                      ? ''
                      : osAutostart
                        ? ' Currently enabled.'
                        : ' Currently disabled.'}
                  </span>
                </span>
                <input type="checkbox" bind:checked={draft.launchAtStartup} />
              </label>
              <label class="check-row">
                <span class="check-row-meta">
                  <span class="check-row-title">Start minimized to tray</span>
                  <span class="check-row-desc">
                    Launch quietly into the system tray without opening the main window.
                  </span>
                </span>
                <input type="checkbox" bind:checked={draft.startMinimized} />
              </label>
              <label class="check-row">
                <span class="check-row-meta">
                  <span class="check-row-title">Auto-start local services on launch</span>
                  <span class="check-row-desc">
                    Starts enabled services with detected binaries and free ports immediately at startup.
                  </span>
                </span>
                <input type="checkbox" bind:checked={draft.autoStartServices} />
              </label>
              <label class="check-row">
                <span class="check-row-meta">
                  <span class="check-row-title">Native Windows Toast notifications</span>
                  <span class="check-row-desc">
                    Alerts on service errors, share tunnels, SQL imports, backups, and updates when unfocused.
                  </span>
                </span>
                <input type="checkbox" bind:checked={draft.notificationsEnabled} />
              </label>
              <label class="check-row">
                <span class="check-row-meta">
                  <span class="check-row-title">Check for updates on launch</span>
                  <span class="check-row-desc">
                    Checks GitHub Releases for new versions and verifies downloaded updates.
                  </span>
                </span>
                <input type="checkbox" bind:checked={draft.autoCheckUpdates} />
              </label>
            </div>
            <div class="field-block">
              <UiFormField
                label="Global hotkey"
                forId="settings-global-hotkey"
                hint="Optional shortcut to toggle the window, e.g. Ctrl+Alt+Space."
              >
                <input
                  id="settings-global-hotkey"
                  class="ui-input mono"
                  type="text"
                  placeholder="Leave blank to disable"
                  bind:value={draft.globalHotkey}
                />
              </UiFormField>
            </div>
          </section>

          <section class="settings-section">
            <div class="section-head">
              <h2 class="section-title">Updates &amp; notifications</h2>
              <UiStatusDot tone={updateTone} label={updateStateLabel} />
            </div>
            <div class="section-body">
              <div class="row-wrap">
                <UiButton size="sm" icon="refresh" loading={checkingUpdates} onclick={runUpdateCheck}>
                  {checkingUpdates ? 'Checking…' : 'Check for updates'}
                </UiButton>
                {#if updateStatus?.available}
                  <UiButton
                    variant="primary"
                    size="sm"
                    icon="download"
                    loading={installingUpdate}
                    onclick={runUpdateInstall}
                  >
                    {installingUpdate ? 'Downloading…' : `Install v${updateStatus.latestVersion}`}
                  </UiButton>
                {/if}
                {#if updateStatus?.state === 'ready'}
                  <UiButton variant="primary" size="sm" onclick={() => coreApi.restartToUpdate()}>
                    Restart to apply update
                  </UiButton>
                {/if}
                {#if coreApi.isDesktop()}
                  <UiButton size="sm" onclick={sendTestToast}>Send test notification</UiButton>
                {/if}
              </div>
              {#if updateStatus}
                <div class="update-trust-row">
                  {#if updateStatus.signed}
                    <span class="badge ok">Signed (Ed25519)</span>
                    <span class="form-hint">Updates require a valid Ed25519 signature and SHA-512 digest.</span>
                  {:else}
                    <span class="badge warn">Unsigned (checksum only)</span>
                    <span class="form-hint">Updates are verified by SHA-256 checksum only.</span>
                  {/if}
                </div>
                {#if updateStatus.error}
                  <p class="form-hint section-note update-err">{updateStatus.error}</p>
                {/if}
              {/if}
            </div>
          </section>

          <section class="settings-section">
            <div class="section-head">
              <h2 class="section-title">About dev0</h2>
              <span class="mono muted about-ver">v{version}</span>
            </div>
            <div class="kv-list">
              <div class="kv-row">
                <span class="kv-key">Version</span>
                <span class="kv-val mono">{version}</span>
              </div>
              <div class="kv-row">
                <span class="kv-key">Platform</span>
                <span class="kv-val mono">{platform}</span>
              </div>
              <div class="kv-row">
                <span class="kv-key">Runtime</span>
                <span class="kv-val mono">{goVersion}</span>
              </div>
              <div class="kv-row">
                <span class="kv-key">Config file</span>
                <span class="kv-val mono" title={paths.configFile}>{paths.configFile}</span>
              </div>
              <div class="kv-row">
                <span class="kv-key">Secrets store</span>
                <UiStatusDot tone={secretsTone} label={secretsStatus} />
              </div>
            </div>
            <div class="row-wrap section-actions">
              <UiButton size="sm" onclick={() => coreApi.windowHideToTray()}>Test hide to tray</UiButton>
              <UiButton variant="danger" size="sm" onclick={requestQuitApp}>Exit dev0 completely</UiButton>
            </div>
          </section>
        {:else if tab === 'appearance'}
          <section class="settings-section">
            <div class="section-head">
              <h2 class="section-title">Appearance</h2>
            </div>
            <div class="section-body form-stack">
              <div class="form-grid-2">
                <UiFormField label="Theme mode" forId="settings-theme">
                  <UiSelect
                    id="settings-theme"
                    items={THEME_ITEMS}
                    value={draft.theme}
                    fullWidth
                    onValueChange={(v) => {
                      draft.theme = v as ThemeMode;
                      scheduleAppearanceApply();
                    }}
                  />
                </UiFormField>
                <UiFormField label="Density" forId="settings-density">
                  <UiSelect
                    id="settings-density"
                    items={DENSITY_ITEMS}
                    value={draft.density}
                    fullWidth
                    onValueChange={(v) => {
                      draft.density = v as Density;
                      scheduleAppearanceApply();
                    }}
                  />
                </UiFormField>
              </div>
              <UiFormField
                label="Base font size (12–18 px)"
                forId="settings-font-size"
                error={fontSizeError || undefined}
              >
                <input
                  id="settings-font-size"
                  class="ui-input mono font-size-in"
                  type="text"
                  inputmode="numeric"
                  aria-invalid={Boolean(fontSizeError)}
                  value={fontSizeDraft}
                  oninput={(e) => handleFontSizeInput((e.currentTarget as HTMLInputElement).value)}
                />
              </UiFormField>
              <UiFormField
                label="Custom accent color"
                forId="accent-override-hex"
                hint="Optional 6-digit hex color, e.g. #E5A93B."
                error={accentError || undefined}
              >
                <div class="accent-row">
                  <input
                    class="accent-picker"
                    type="color"
                    aria-label="Pick custom accent color"
                    value={effectiveAccentHex}
                    oninput={(e) => handleAccentPicker((e.currentTarget as HTMLInputElement).value)}
                  />
                  <input
                    id="accent-override-hex"
                    class="ui-input mono"
                    type="text"
                    spellcheck="false"
                    placeholder="Theme default"
                    aria-invalid={Boolean(accentError)}
                    bind:value={draft.accentOverride}
                    oninput={scheduleAppearanceApply}
                  />
                  <UiButton size="sm" disabled={!accentRaw} onclick={resetAccent}>Reset to default</UiButton>
                </div>
                {#if !accentError}
                  <div class="contrast-readout" aria-live="polite">
                    <span
                      class="badge {accentContrast.darkRatio >= 4.5
                        ? 'ok'
                        : accentContrast.darkRatio >= 3
                          ? 'warn'
                          : 'red'}"
                    >
                      Dark bg {accentContrast.darkRatio.toFixed(1)}:1
                    </span>
                    <span
                      class="badge {accentContrast.lightRatio >= 4.5
                        ? 'ok'
                        : accentContrast.lightRatio >= 3
                          ? 'warn'
                          : 'red'}"
                    >
                      Light bg {accentContrast.lightRatio.toFixed(1)}:1
                    </span>
                    <span class="badge {accentContrast.inkRatio >= 4.5 ? 'ok' : 'warn'}">
                      Button ink ({accentContrast.ink}) {accentContrast.inkRatio.toFixed(1)}:1
                    </span>
                  </div>
                {/if}
              </UiFormField>
            </div>
            <div class="check-list section-check-tail">
              <label class="check-row">
                <span class="check-row-meta">
                  <span class="check-row-title">Translucent window backdrop</span>
                  <span class="check-row-desc">Subtle translucency on Windows 11 (requires restart).</span>
                </span>
                <input type="checkbox" bind:checked={draft.translucentBackdrop} />
              </label>
            </div>
          </section>
        {:else if tab === 'paths'}
          <SettingsPathsTab
            {draft}
            {isNonLoopbackBind}
            {tldError}
            {bindError}
            {editorsError}
            {foundEditors}
            {detectedEditors}
            {customEdName}
            {customEdArgs}
            {customEdPath}
            {detectedStacks}
            {importApache}
            {importApachePort}
            {profileName}
            onDraftChange={(next) => (draft = next)}
            onAddWwwRoot={addWwwRoot}
            onRemoveWwwRoot={removeWwwRoot}
            onBrowseField={browseField}
            onRemoveCustomEditor={removeCustomEditor}
            onRetryEditors={() => loadEditors(true)}
            onCustomEdNameChange={(v) => (customEdName = v)}
            onCustomEdArgsChange={(v) => (customEdArgs = v)}
            onCustomEdPathChange={(v) => (customEdPath = v)}
            onPickCustomEditorExe={pickCustomEditorExe}
            onAddCustomEditor={addCustomEditor}
            onScanStacks={() => scanStacks()}
            onBrowseAndScanStack={browseAndScanStack}
            onImportApacheChange={(v) => (importApache = v)}
            onImportApachePortChange={(v) => (importApachePort = v)}
            onRunImport={runImport}
            onProfileNameChange={(v) => (profileName = v)}
            onSaveProfile={saveProfile}
            onApplyProfile={applyProfile}
            onDeleteProfile={requestDeleteProfile}
            {onLog}
          />
          <section class="settings-section">
            <div class="section-head">
              <h2 class="section-title">Web server &amp; loopback DNS</h2>
            </div>
            <div class="section-body form-stack">
              <div class="form-grid-2">
                <UiFormField
                  label="Web server"
                  forId="settings-web-server"
                  hint="Virtual host config format generated for local sites."
                >
                  <UiSelect
                    id="settings-web-server"
                    items={WEB_SERVER_ITEMS}
                    value={draftWebServer}
                    fullWidth
                    onValueChange={setWebServer}
                  />
                </UiFormField>
                <UiFormField
                  label="Loopback DNS port"
                  forId="settings-dns-port"
                  hint="Default 5353 requires no elevation. Port 53 requires elevated setup."
                  error={dnsPortError || undefined}
                >
                  <input
                    id="settings-dns-port"
                    class="ui-input mono"
                    type="text"
                    inputmode="numeric"
                    aria-invalid={Boolean(dnsPortError)}
                    value={dnsPortDraft}
                    oninput={(e) => handleDnsPortInput((e.currentTarget as HTMLInputElement).value)}
                  />
                </UiFormField>
              </div>
              <div class="check-list">
                <label class="check-row">
                  <span class="check-row-meta">
                    <span class="check-row-title">Enable wildcard loopback DNS</span>
                    <span class="check-row-desc">
                      Responds with 127.0.0.1 / ::1 for *.{draft.tld || 'test'} and registered site aliases on 127.0.0.1.
                    </span>
                  </span>
                  <input
                    type="checkbox"
                    checked={draftDnsEnabled}
                    onchange={(e) => setDnsEnabled((e.currentTarget as HTMLInputElement).checked)}
                  />
                </label>
              </div>
            </div>
          </section>
        {:else if tab === 'safety'}
          <SettingsSafetyTab
            {draft}
            {retentionDraft}
            {retentionError}
            {cryptoPass}
            {cryptoBlob}
            {knownHostsText}
            {knownHostsLoading}
            {knownHostsError}
            onDraftChange={(next) => (draft = next)}
            onRetentionDraftChange={handleRetentionInput}
            onPruneBackups={requestPruneBackups}
            onCryptoPassChange={(v) => (cryptoPass = v)}
            onCryptoBlobChange={(v) => (cryptoBlob = v)}
            onExportEncrypted={requestExportEncrypted}
            onConfirmImport={requestImportEncrypted}
            onReloadKnownHosts={loadKnownHosts}
            onRevokeKnownHost={requestRevokeKnownHost}
            {onLog}
          />
        {:else if tab === 'modules'}
          <section class="settings-section">
            <div class="section-head">
              <h2 class="section-title">Visible modules</h2>
            </div>
            <div class="check-list">
              {#each modules as mod (mod.id)}
                <label class="check-row" class:row-disabled={Boolean(mod.required)}>
                  <span class="check-row-meta">
                    <span class="check-row-title">{mod.label}</span>
                    <span class="check-row-desc">{mod.description}</span>
                  </span>
                  <input
                    type="checkbox"
                    checked={isDraftModuleEnabled(mod.id, mod.required)}
                    disabled={Boolean(mod.required)}
                    onchange={() => stageToggleModule(mod.id)}
                  />
                </label>
              {/each}
            </div>
          </section>

          <section class="settings-section">
            <div class="section-head">
              <h2 class="section-title">Keyboard shortcuts</h2>
              <UiButton size="sm" onclick={resetKeybindings}>Reset defaults</UiButton>
            </div>
            <p class="form-hint section-note">
              Format: modifier(s) + key, e.g. <span class="mono">Ctrl+K</span>, <span class="mono">Ctrl+`</span>,
              <span class="mono">Ctrl+Shift+P</span>, <span class="mono">Alt+1</span>.
            </p>
            {#if keybindingConflicts.length > 0}
              <div class="inline-banner warn" role="alert">
                Shortcut conflict detected: {keybindingConflicts.join('; ')}
              </div>
            {/if}
            <div class="check-list">
              {#each Object.entries(draft.keybindings) as [k, v] (k)}
                <div class="check-row">
                  <span class="mono check-row-title">{k}</span>
                  <input
                    class="ui-input mono shortcut-in"
                    type="text"
                    aria-label="Shortcut for {k}"
                    value={v}
                    oninput={(e) => {
                      draft.keybindings = { ...draft.keybindings, [k]: (e.currentTarget as HTMLInputElement).value };
                    }}
                  />
                </div>
              {/each}
            </div>
          </section>
        {/if}

        {#if profileExport}
          <section class="settings-section" bind:this={exportPanelEl}>
            <div class="section-head">
              <h2 class="section-title">Secret-free profile export</h2>
              <div class="row-gap-sm">
                <UiButton size="sm" icon="copy" onclick={() => void copyProfileExport()}>Copy</UiButton>
                {#if coreApi.isDesktop()}
                  <UiButton variant="primary" size="sm" icon="save" onclick={saveProfileFile}>Save file…</UiButton>
                {/if}
                <UiButton
                  variant="icon"
                  size="sm"
                  icon="close"
                  ariaLabel="Close export"
                  onclick={() => (profileExport = '')}
                />
              </div>
            </div>
            <div class="section-body">
              <textarea
                class="ui-textarea mono w-full readonly-area"
                aria-label="Secret-free profile export JSON"
                readonly
                value={profileExport}></textarea>
            </div>
          </section>
        {/if}
      </div>
    </div>
  </div>
</div>

<ConfirmModal
  open={confirmState !== null}
  title={confirmState?.title ?? ''}
  message={confirmState?.message ?? ''}
  detail={confirmState?.detail ?? ''}
  confirmLabel={confirmState?.confirmLabel ?? 'Confirm'}
  danger={confirmState?.danger ?? false}
  onCancel={() => (confirmState = null)}
  onConfirm={async () => {
    const fn = confirmState?.run;
    try {
      await fn?.();
    } finally {
      confirmState = null;
    }
  }}
/>

<style>
  .settings-split {
    flex: 1;
    min-width: 0;
    min-height: 0;
    display: grid;
    grid-template-columns: 204px minmax(0, 1fr);
    overflow: hidden;
  }
  .settings-rail {
    display: flex;
    flex-direction: column;
    min-width: 0;
    min-height: 0;
    background: var(--bg-ctx);
    border-right: 1px solid var(--border);
    overflow-y: auto;
    padding: 8px 0;
  }
  .stab-rail {
    display: flex;
    flex-direction: column;
  }
  .stab {
    width: 100%;
    text-align: left;
    padding: 9px 14px;
    font-size: 0.9286rem;
    font-weight: 500;
    color: var(--text-2);
    background: transparent;
  }
  .stab:hover {
    background: var(--surface-hover);
    color: var(--text);
  }
  .stab.sel-row {
    font-weight: 600;
  }
  .settings-content {
    display: flex;
    flex-direction: column;
    gap: 28px;
    max-width: 760px;
    min-width: 0;
  }
  .settings-section {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .section-body {
    padding-top: 12px;
  }
  .section-note {
    margin: 8px 0 0;
  }
  .update-trust-row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    margin-top: 10px;
  }
  .update-err {
    color: var(--red);
  }
  .section-actions {
    padding-top: 12px;
  }
  .section-check-tail {
    margin-top: 8px;
  }
  .field-block {
    padding-top: 14px;
  }
  .check-list {
    display: flex;
    flex-direction: column;
  }
  .check-row {
    cursor: pointer;
  }
  .check-row.row-disabled {
    cursor: default;
    opacity: 0.72;
  }
  .check-row input[type='checkbox'] {
    flex: none;
    accent-color: var(--accent);
  }
  .form-stack {
    display: flex;
    flex-direction: column;
    gap: 14px;
  }
  .font-size-in {
    max-width: 180px;
  }
  .accent-row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
  }
  .accent-picker {
    width: 38px;
    height: var(--input-h);
    padding: 2px;
    border-radius: var(--radius-md);
    border: 1px solid var(--border-strong);
    background: var(--bg-deep);
    cursor: pointer;
    flex: none;
  }
  .accent-row input[type='text'] {
    flex: 1;
    min-width: 140px;
  }
  .contrast-readout {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    margin-top: 4px;
  }
  .about-ver {
    font-size: 0.8571rem;
  }
  .kv-list {
    display: flex;
    flex-direction: column;
  }
  .shortcut-in {
    width: 180px;
    flex: none;
  }
  .readonly-area {
    min-height: 148px;
    resize: vertical;
  }
  @media (max-width: 980px) {
    .settings-split {
      grid-template-columns: minmax(0, 1fr);
      grid-template-rows: auto minmax(0, 1fr);
    }
    .settings-rail {
      border-right: none;
      border-bottom: 1px solid var(--border);
      padding: 0;
      overflow-x: auto;
      overflow-y: hidden;
    }
    .stab-rail {
      flex-direction: row;
      white-space: nowrap;
    }
    .stab {
      width: auto;
      flex: none;
      padding: 9px 12px;
    }
    .stab.sel-row::before {
      top: auto;
      right: 0;
      width: auto;
      height: var(--indicator-w);
    }
  }
</style>
