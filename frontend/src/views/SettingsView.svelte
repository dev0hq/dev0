<script lang="ts">
  import { onDestroy, onMount, untrack } from 'svelte';
  import ConfirmModal from '../components/ConfirmModal.svelte';
  import SettingsPathsTab from './settings/SettingsPathsTab.svelte';
  import SettingsSafetyTab from './settings/SettingsSafetyTab.svelte';
  import { coreApi, runtimeApi } from '../lib/coreApi';
  import { cachedFetch, invalidateCache, setCached } from '../lib/ttlCache';
  import { databaseApi } from '../modules/database/api';
  import { settingsApi } from '../modules/settings/api';
  import type { ModuleSpec } from '../lib/moduleTypes';
  import { accentInkFor, contrastRatio, copyText, loadPref, savePref } from '../lib/ui';
  import type { Config, DetectedStack, EditorInfo, Paths, UpdateStatus } from '../lib/types';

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

  const hardValidationError = $derived(accentError || fontSizeError || tldError || bindError || retentionError);

  const secretsBadgeClass = $derived.by(() => {
    const low = secretsStatus.toLowerCase();
    if (low === 'checking') return 'off';
    if (low.includes('fail') || low.includes('error') || low.includes('unavail')) return 'red';
    if (low.includes('preview') || low.includes('warn') || low.includes('fallback')) return 'warn';
    return 'ok';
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

<div class="page-head">
  <div style="min-width:0;">
    <h1>Settings</h1>
    <p class="page-sub settings-sub">
      App behavior, system tray, theme, paths, safety, and modules persisted to {paths.configFile}.
    </p>
  </div>
  <div class="actions">
    {#if isDirty}
      <span class="badge warn">Unsaved changes</span>
      <button class="btn btn-sm" type="button" onclick={requestDiscardChanges}>Discard</button>
    {:else if saveState}
      <span class="badge ok">{saveState}</span>
    {/if}
    <button class="btn" type="button" onclick={doExport}>Export profile</button>
    <button
      class="btn btn-primary"
      type="button"
      disabled={saving || Boolean(hardValidationError)}
      title={hardValidationError || 'Save settings (Ctrl+S)'}
      onclick={() => void save()}
    >
      {saving ? 'Saving…' : 'Save settings'}
    </button>
  </div>
</div>

{#if hardValidationError}
  <div class="val-banner" role="alert">Fix before saving: {hardValidationError}</div>
{/if}

<div class="settings-shell">
  <div class="stab-rail" role="tablist" aria-label="Settings sections">
    {#each SETTINGS_TABS as st, idx (st.id)}
      <button
        id="stab-{st.id}"
        class="stab"
        class:active={tab === st.id}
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

  <div class="stab-body">
    {#if tab === 'general'}
      <section class="panel">
        <div class="panel-head"><span>Startup and system tray</span></div>
        <div class="panel-body form-stack">
          <label class="check-card">
            <input type="checkbox" bind:checked={draft.minimizeToTray} />
            <div>
              <strong>Minimize to system tray on close</strong>
              <div class="hint">
                Closing the window keeps Nginx, PHP, MySQL, Postgres, and Redis running in the notification area.
                Right-click the tray icon to exit completely.
              </div>
            </div>
          </label>
          <label class="check-card">
            <input type="checkbox" bind:checked={draft.launchAtStartup} />
            <div>
              <strong>Start dev0 when signing in to Windows</strong>
              <div class="hint">
                Managed via Wails v3 Autostart (HKCU\...\Run\dev0){osAutostart === null
                  ? ''
                  : osAutostart
                    ? ' — currently registered.'
                    : ' — not registered.'}
              </div>
            </div>
          </label>
          <label class="check-card">
            <input type="checkbox" bind:checked={draft.startMinimized} />
            <div>
              <strong>Start minimized to tray</strong>
              <div class="hint">Launch quietly into the system tray without opening the main window.</div>
            </div>
          </label>
          <label class="check-card">
            <input type="checkbox" bind:checked={draft.autoStartServices} />
            <div>
              <strong>Auto-start local services on launch</strong>
              <div class="hint">
                Starts all enabled services with detected binaries and free ports immediately at startup.
              </div>
            </div>
          </label>
          <label class="check-card">
            <input type="checkbox" bind:checked={draft.notificationsEnabled} />
            <div>
              <strong>Native Windows Toast notifications</strong>
              <div class="hint">
                Alerts on service errors, live share tunnels, SQL imports, backups, and updates when unfocused.
              </div>
            </div>
          </label>
          <label class="check-card">
            <input type="checkbox" bind:checked={draft.autoCheckUpdates} />
            <div>
              <strong>Check GitHub Releases for updates on launch</strong>
              <div class="hint">Uses Wails v3 built-in updater with SHA256SUMS verification.</div>
            </div>
          </label>
          <label class="field">
            <span>Global hotkey (optional, e.g. Ctrl+Alt+Space)</span>
            <input class="mono" type="text" placeholder="Leave blank to disable" bind:value={draft.globalHotkey} />
          </label>
        </div>
      </section>

      <section class="panel">
        <div class="panel-head">
          <span>Updates & notifications</span>
          <span class="mono muted">{updateStatus?.state ?? 'unconfigured'}</span>
        </div>
        <div class="panel-body form-stack">
          <div class="actions">
            <button class="btn" type="button" disabled={checkingUpdates} onclick={runUpdateCheck}>
              {checkingUpdates ? 'Checking…' : 'Check for updates'}
            </button>
            {#if updateStatus?.available}
              <button class="btn btn-primary" type="button" disabled={installingUpdate} onclick={runUpdateInstall}>
                {installingUpdate ? 'Downloading…' : `Install v${updateStatus.latestVersion}`}
              </button>
            {/if}
            {#if updateStatus?.state === 'ready'}
              <button class="btn btn-primary" type="button" onclick={() => coreApi.restartToUpdate()}>
                Restart to apply update
              </button>
            {/if}
            {#if coreApi.isDesktop()}
              <button class="btn" type="button" onclick={sendTestToast}>Send test notification</button>
            {/if}
          </div>
          {#if updateStatus && !updateStatus.signed}
            <div class="hint">
              Digest-only verification active (set DEV0_UPDATER_PUBKEY at release build time to enforce signatures).
            </div>
          {/if}
        </div>
      </section>

      <section class="panel">
        <div class="panel-head"><span>About dev0</span><span class="mono muted">v{version}</span></div>
        <div class="panel-body about-grid">
          <div>
            <span class="muted">Version</span>
            <div class="mono">{version}</div>
          </div>
          <div>
            <span class="muted">Platform</span>
            <div class="mono">{platform}</div>
          </div>
          <div>
            <span class="muted">Runtime</span>
            <div class="mono">{goVersion}</div>
          </div>
          <div>
            <span class="muted">Secrets store</span>
            <div style="margin-top:3px;">
              <span class="badge {secretsBadgeClass}">{secretsStatus}</span>
            </div>
          </div>
          <div class="actions" style="grid-column:1 / -1;padding-top:6px;">
            <button class="btn" type="button" onclick={() => coreApi.windowHideToTray()}>Test hide to tray</button>
            <button class="btn btn-danger" type="button" onclick={requestQuitApp}>Exit dev0 completely</button>
          </div>
        </div>
      </section>
    {:else if tab === 'appearance'}
      <section class="panel">
        <div class="panel-head"><span>Appearance</span><span class="mono muted">Live preview</span></div>
        <div class="panel-body form-stack">
          <label class="field">
            <span>Theme mode</span>
            <select bind:value={draft.theme} onchange={scheduleAppearanceApply}>
              <option value="system">System (follows Windows)</option>
              <option value="dark">Dark (Warm Graphite)</option>
              <option value="light">Light (Warm Stone)</option>
            </select>
          </label>
          <label class="field">
            <span>Density</span>
            <select bind:value={draft.density} onchange={scheduleAppearanceApply}>
              <option value="comfortable">Comfortable</option>
              <option value="compact">Compact</option>
            </select>
          </label>
          <label class="field">
            <span>Base font size (12–18 px)</span>
            <input
              class="mono"
              type="text"
              inputmode="numeric"
              aria-invalid={Boolean(fontSizeError)}
              value={fontSizeDraft}
              oninput={(e) => handleFontSizeInput((e.currentTarget as HTMLInputElement).value)}
            />
            {#if fontSizeError}
              <span class="val-err">{fontSizeError}</span>
            {/if}
          </label>
          <div class="field">
            <label for="accent-override-hex">Custom accent hex (optional, e.g. #E5A93B)</label>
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
                class="mono"
                type="text"
                spellcheck="false"
                placeholder="Theme default"
                aria-invalid={Boolean(accentError)}
                bind:value={draft.accentOverride}
                oninput={scheduleAppearanceApply}
              />
              <button class="btn btn-sm" type="button" disabled={!accentRaw} onclick={resetAccent}>
                Reset to default
              </button>
            </div>
            {#if accentError}
              <span class="val-err">{accentError}</span>
            {:else}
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
          </div>
          <label class="check-card">
            <input type="checkbox" bind:checked={draft.translucentBackdrop} />
            <div>
              <strong>Translucent Windows 11 Mica backdrop (applies on restart / new windows)</strong>
              <div class="hint">Uses Wails v3 BackgroundTypeTranslucent + Mica on Windows 11 22621+.</div>
            </div>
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
      <section class="panel">
        <div class="panel-head">
          <span>Visible modules</span>
          <span class="mono muted">Staged until Save settings</span>
        </div>
        <div class="panel-body module-grid">
          {#each modules as mod (mod.id)}
            <label class="module-toggle">
              <input
                type="checkbox"
                checked={isDraftModuleEnabled(mod.id, mod.required)}
                disabled={Boolean(mod.required)}
                onchange={() => stageToggleModule(mod.id)}
              />
              <div>
                <strong>{mod.label}</strong>
                <div class="hint">{mod.description}</div>
              </div>
            </label>
          {/each}
        </div>
      </section>

      <section class="panel">
        <div class="panel-head">
          <span>Keyboard shortcuts</span>
          <button class="btn btn-sm" type="button" onclick={resetKeybindings}>Reset defaults</button>
        </div>
        <div class="panel-body form-stack">
          <div class="hint">
            Format: modifier(s) + key, e.g. <span class="mono">Ctrl+K</span>, <span class="mono">Ctrl+`</span>,
            <span class="mono">Ctrl+Shift+P</span>, <span class="mono">Alt+1</span>.
          </div>
          {#if keybindingConflicts.length > 0}
            <div class="warn-note" role="alert">
              Shortcut conflict detected: {keybindingConflicts.join('; ')}
            </div>
          {/if}
          {#each Object.entries(draft.keybindings) as [k, v] (k)}
            <div class="shortcut-row">
              <span class="mono">{k}</span>
              <input
                class="shortcut-in"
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
      <section class="panel" bind:this={exportPanelEl}>
        <div class="panel-head">
          <span>Secret-free profile export</span>
          <div class="actions">
            <button class="btn btn-sm" type="button" onclick={() => void copyProfileExport()}>Copy</button>
            {#if coreApi.isDesktop()}
              <button class="btn btn-sm btn-primary" type="button" onclick={saveProfileFile}>Save file…</button>
            {/if}
            <button class="btn btn-sm" type="button" onclick={() => (profileExport = '')}>Close</button>
          </div>
        </div>
        <textarea class="readonly-area" aria-label="Secret-free profile export JSON" readonly value={profileExport}
        ></textarea>
      </section>
    {/if}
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
  .settings-sub {
    overflow-wrap: anywhere;
  }
  .val-banner {
    padding: 8px 12px;
    border-radius: 5px;
    background: var(--red-bg);
    border: 1px solid var(--red-border);
    color: var(--red);
    font-size: 0.8929rem;
  }
  .val-err {
    font-size: 0.8571rem;
    color: var(--red);
  }
  .warn-note {
    font-size: 0.8571rem;
    color: var(--banner-warn-fg);
    background: var(--accent-bg);
    border: 1px solid var(--accent-border);
    border-radius: 5px;
    padding: 8px 10px;
  }
  .settings-shell {
    display: grid;
    grid-template-columns: 196px 1fr;
    gap: 16px;
    align-items: start;
  }
  .stab-rail {
    display: flex;
    flex-direction: column;
    gap: 4px;
    position: sticky;
    top: 0;
  }
  .stab {
    text-align: left;
    padding: 9px 12px;
    border-radius: 5px;
    font-size: 1rem;
    color: var(--text-2);
    border: 1px solid transparent;
  }
  .stab:hover {
    background: var(--surface);
    color: var(--text);
  }
  .stab.active {
    background: var(--accent-bg);
    color: var(--accent);
    border-color: var(--accent-border);
    font-weight: 600;
  }
  .stab-body {
    display: flex;
    flex-direction: column;
    gap: 14px;
    min-width: 0;
  }
  .form-stack {
    display: flex;
    flex-direction: column;
    gap: var(--control-gap);
  }
  .field {
    display: flex;
    flex-direction: column;
    gap: 6px;
    font-size: 1rem;
    min-width: 0;
  }
  .field span,
  .field label {
    color: var(--text-2);
    font-size: 0.9286rem;
  }
  input[type='text'],
  select,
  textarea {
    padding: 8px 10px;
    border-radius: 5px;
    border: 1px solid var(--border-strong);
    background: var(--bg-deep);
    color: var(--text);
    font-size: 1rem;
    min-width: 0;
  }
  input.mono,
  textarea,
  .shortcut-in {
    font-family: var(--font-mono);
    font-size: 0.9286rem;
  }
  .accent-row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
  }
  .accent-picker {
    width: 40px;
    height: 36px;
    padding: 2px;
    border-radius: 5px;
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
    margin-top: 2px;
  }
  .check-card {
    display: flex;
    align-items: flex-start;
    gap: 12px;
    padding: var(--panel-pad);
    border: 1px solid var(--border);
    border-radius: 5px;
    background: var(--bg-ctx);
    cursor: pointer;
  }
  .hint {
    font-size: 0.8571rem;
    color: var(--muted);
    margin-top: 2px;
    line-height: 1.4;
  }
  .about-grid {
    display: grid;
    grid-template-columns: repeat(2, 1fr);
    gap: var(--control-gap);
  }
  .module-grid {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: var(--control-gap);
  }
  .module-toggle {
    display: flex;
    align-items: flex-start;
    gap: 10px;
    padding: var(--panel-pad);
    border: 1px solid var(--border);
    border-radius: 5px;
    background: var(--bg-ctx);
    font-size: 1rem;
    cursor: pointer;
  }
  .shortcut-row {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 12px;
    flex-wrap: wrap;
  }
  .shortcut-in {
    width: 180px;
  }
  .readonly-area {
    width: 100%;
    min-height: 140px;
    border: none;
    padding: 12px 14px;
    background: var(--bg-deep);
    color: var(--term-text);
    font-family: var(--font-mono);
    font-size: 0.8571rem;
  }
  @media (max-width: 980px) {
    .settings-shell,
    .module-grid,
    .about-grid {
      grid-template-columns: 1fr;
    }
    .stab-rail {
      position: static;
      flex-direction: row;
      overflow-x: auto;
      white-space: nowrap;
      padding-bottom: 4px;
      gap: 4px;
    }
    .stab {
      flex: none;
      padding: 6px 10px;
      font-size: 0.9286rem;
    }
  }
</style>
