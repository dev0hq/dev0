<script lang="ts">
  import { onDestroy, onMount, untrack } from 'svelte';
  import ConfirmModal from '../components/ConfirmModal.svelte';
  import SettingsPathsTab from './settings/SettingsPathsTab.svelte';
  import SettingsSafetyTab from './settings/SettingsSafetyTab.svelte';
  import { backend } from '../lib/backend';
  import type { ModuleSpec } from '../lib/moduleTypes';
  import { loadPref, savePref } from '../lib/ui';
  import type { Config, DetectedStack, EditorInfo, Paths } from '../lib/types';

  function cloneConfig(c: Config): Config {
    return JSON.parse(JSON.stringify(c)) as Config;
  }

  interface Props {
    cfg: Config;
    paths: Paths;
    version: string;
    platform: string;
    goVersion: string;
    modules: ModuleSpec[];
    onApplyAppearance: (next: Config) => void;
    onSave: (next: Config) => Promise<void>;
    onImported: (next: Config) => Promise<void>;
    onToggleModule: (id: string) => void;
    onLog: (source: string, level: string, message: string) => void;
    saveState: string;
  }

  type SettingsTab = 'general' | 'appearance' | 'paths' | 'safety' | 'modules';
  const ALLOWED_SETTINGS_TABS: readonly SettingsTab[] = ['general', 'appearance', 'paths', 'safety', 'modules'];

  function loadSettingsTab(): SettingsTab {
    const raw = loadPref('settingsTab', 'general');
    return (ALLOWED_SETTINGS_TABS as readonly string[]).includes(raw) ? (raw as SettingsTab) : 'general';
  }

  let { cfg, paths, version, platform, goVersion, modules, onApplyAppearance, onSave, onImported, onToggleModule, onLog, saveState }: Props = $props();
  let tab = $state<SettingsTab>(loadSettingsTab());
  let draft = $state<Config>(untrack(() => cloneConfig(cfg)));
  let lastCfgRef: Config = untrack(() => cfg);
  let profileExport = $state('');
  let knownHostsText = $state('');
  let secretsStatus = $state('Checking');
  let baselineSnapshot = $state(untrack(() => JSON.stringify(cfg)));
  let appearanceTimer: ReturnType<typeof setTimeout> | undefined;

  // Editors & Laragon/XAMPP Importer state
  let detectedEditors = $state<EditorInfo[]>([]);
  let customEdName = $state('');
  let customEdPath = $state('');
  let customEdArgs = $state('{{.Path}}');
  let detectedStacks = $state<DetectedStack[]>([]);
  let importApache = $state(true);
  let importApachePort = $state(8080);
  let profileName = $state('');
  let cryptoPass = $state('');
  let cryptoBlob = $state('');
  let confirmImportOpen = $state(false);

  const foundEditors = $derived(detectedEditors.filter((e) => e.found));
  const isDirty = $derived(baselineSnapshot !== '' && JSON.stringify(draft) !== baselineSnapshot);
  const isNonLoopbackBind = $derived.by(() => {
    const addr = (draft.bindAddress ?? '').trim();
    return addr !== '127.0.0.1' && addr !== '::1';
  });

  $effect(() => {
    const incoming = cfg;
    untrack(() => {
      if (incoming === lastCfgRef) return;
      const prevModules = JSON.stringify(lastCfgRef.enabledModules);
      const nextModules = JSON.stringify(incoming.enabledModules);
      const prevTheme = lastCfgRef.theme;
      const dirty = baselineSnapshot !== '' && JSON.stringify(draft) !== baselineSnapshot;
      lastCfgRef = incoming;
      if (prevModules !== nextModules) {
        draft.enabledModules = [...incoming.enabledModules];
      }
      if (!dirty) {
        const nextSnap = JSON.stringify(incoming);
        if (nextSnap !== JSON.stringify(draft)) {
          draft = cloneConfig(incoming);
        }
        if (prevModules === nextModules || incoming.theme !== prevTheme) {
          baselineSnapshot = nextSnap;
        }
      }
    });
  });

  function scheduleAppearanceApply() {
    if (appearanceTimer) clearTimeout(appearanceTimer);
    const snapshot = cloneConfig(draft);
    appearanceTimer = setTimeout(() => {
      appearanceTimer = undefined;
      onApplyAppearance(snapshot);
    }, 120);
  }

  function setTab(next: 'general' | 'appearance' | 'paths' | 'safety' | 'modules') {
    tab = next;
    savePref('settingsTab', next);
    if (next === 'safety') void loadSafety();
  }

  async function save() {
    if (appearanceTimer) {
      clearTimeout(appearanceTimer);
      appearanceTimer = undefined;
    }
    const clean = {
      ...cloneConfig(draft),
      wwwRoots: draft.wwwRoots.map((s) => s.trim()).filter(Boolean),
    };
    await onSave(clean);
    draft = cloneConfig(clean);
    baselineSnapshot = JSON.stringify(clean);
  }

  async function addWwwRoot() {
    try {
      const picked = await backend.pickDirectory('Select project root folder', draft.wwwRoots[0] || '');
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
      const picked = await backend.pickDirectory(title, draft[field] || '');
      if (picked) {
        draft[field] = picked;
      }
    } catch (err) {
      onLog('config', 'err', String(err));
    }
  }

  async function loadSecretsHealth() {
    try {
      secretsStatus = await backend.getSecretsHealth();
    } catch (err) {
      secretsStatus = String(err);
    }
  }

  async function loadSafety() {
    await loadSecretsHealth();
    try {
      knownHostsText = await backend.readKnownHosts();
    } catch (err) {
      onLog('ssh', 'err', String(err));
    }
  }

  async function pruneBackups() {
    try {
      const n = await backend.pruneBackupsNow();
      onLog('backup', 'ok', `pruned ${n} old snapshots (keeping ${draft.backupRetention})`);
    } catch (err) {
      onLog('backup', 'err', String(err));
    }
  }

  async function doExportEncrypted() {
    const pass = cryptoPass;
    if (pass.length < 12) {
      onLog('profile', 'warn', 'Passphrase must be at least 12 characters to export an encrypted profile');
      return;
    }
    try {
      cryptoBlob = await backend.exportEncryptedProfile(pass);
      onLog('profile', 'ok', 'Encrypted profile ready to copy');
    } catch (err) {
      onLog('profile', 'err', String(err));
    } finally {
      cryptoPass = '';
    }
  }

  async function doImportEncrypted() {
    const pass = cryptoPass;
    const blob = cryptoBlob;
    if (pass.length < 6 || !blob.trim()) return;
    try {
      const next = await backend.importEncryptedProfile(blob, pass);
      draft = cloneConfig(next);
      baselineSnapshot = JSON.stringify(next);
      await onImported(next);
      onLog('profile', 'ok', 'Imported encrypted profile bundle');
    } catch (err) {
      onLog('profile', 'err', String(err));
    } finally {
      cryptoPass = '';
    }
  }

  async function doExport() {
    profileExport = await backend.exportProfile();
  }

  async function loadEditors() {
    try {
      detectedEditors = await backend.listEditors();
    } catch {
      detectedEditors = [];
    }
  }

  async function pickCustomEditorExe() {
    try {
      const p = await backend.pickFile('Select editor executable', 'Executable', '*.exe;*.cmd;*.bat');
      if (p) customEdPath = p;
    } catch (err) {
      onLog('editor', 'err', String(err));
    }
  }

  function addCustomEditor() {
    if (!customEdName.trim() || !customEdPath.trim()) return;
    const id = customEdName.trim().toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '') || `editor-${Date.now()}`;
    const args = customEdArgs.trim() ? customEdArgs.trim().split(/\s+/) : ['{{.Path}}'];
    const existing = draft.customEditors ?? [];
    draft.customEditors = [...existing.filter((e) => e.id !== id), { id, name: customEdName.trim(), path: customEdPath.trim(), args }];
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
      detectedStacks = await backend.scanExternalStacks(extraDir);
      if (detectedStacks.length === 0) onLog('importer', 'info', 'No Laragon/XAMPP stacks found automatically');
    } catch (err) {
      onLog('importer', 'err', String(err));
    }
  }

  async function browseAndScanStack() {
    const picked = await backend.pickDirectory('Select Laragon or XAMPP root folder', '');
    if (picked) await scanStacks(picked);
  }

  async function runImport(st: DetectedStack) {
    try {
      const hasApache = Boolean(st.services.apache);
      const next = await backend.applyStackImport(st, true, hasApache && importApache, importApachePort);
      draft = cloneConfig(next);
      baselineSnapshot = JSON.stringify(next);
      await onImported(next);
      onLog('importer', 'ok', `Imported ${st.kind} from ${st.rootDir}`);
    } catch (err) {
      onLog('importer', 'err', String(err));
    }
  }

  async function saveProfile() {
    if (!profileName.trim()) return;
    try {
      const next = await backend.saveStackProfile({
        name: profileName.trim(),
        activePhp: draft.activePhp,
        defaultEditor: draft.defaultEditor,
      });
      profileName = '';
      draft = cloneConfig(next);
      baselineSnapshot = JSON.stringify(next);
      await onImported(next);
    } catch (err) {
      onLog('profiles', 'err', String(err));
    }
  }

  async function applyProfile(name: string) {
    try {
      const next = await backend.applyStackProfile(name);
      draft = cloneConfig(next);
      baselineSnapshot = JSON.stringify(next);
      await onImported(next);
    } catch (err) {
      onLog('profiles', 'err', String(err));
    }
  }

  async function deleteProfile(name: string) {
    try {
      const next = await backend.deleteStackProfile(name);
      draft = cloneConfig(next);
      baselineSnapshot = JSON.stringify(next);
      await onImported(next);
    } catch (err) {
      onLog('profiles', 'err', String(err));
    }
  }

  onMount(() => {
    if (tab === 'safety') {
      void loadSafety();
    } else {
      void loadSecretsHealth();
    }
    void loadEditors();
  });

  onDestroy(() => {
    if (appearanceTimer) clearTimeout(appearanceTimer);
  });
</script>

<div class="page-head">
  <div>
    <h1>Settings</h1>
    <p class="page-sub">App behavior, system tray, theme, paths, safety, and modules persisted to {paths.configFile}.</p>
  </div>
  <div class="actions">
    {#if isDirty}
      <span class="badge warn">Unsaved changes</span>
    {:else if saveState}
      <span class="badge ok">{saveState}</span>
    {/if}
    <button class="btn" type="button" onclick={doExport}>Export profile</button>
    <button class="btn btn-primary" type="button" onclick={save}>Save settings</button>
  </div>
</div>

<div class="settings-shell">
  <nav class="stab-rail" aria-label="Settings sections">
    <button class="stab" class:active={tab === 'general'} type="button" onclick={() => setTab('general')}>General & Tray</button>
    <button class="stab" class:active={tab === 'appearance'} type="button" onclick={() => setTab('appearance')}>Appearance</button>
    <button class="stab" class:active={tab === 'paths'} type="button" onclick={() => setTab('paths')}>Paths & Stack</button>
    <button class="stab" class:active={tab === 'safety'} type="button" onclick={() => setTab('safety')}>Safety & SSH</button>
    <button class="stab" class:active={tab === 'modules'} type="button" onclick={() => setTab('modules')}>Modules & Shortcuts</button>
  </nav>

  <div class="stab-body">
    {#if tab === 'general'}
      <section class="panel">
        <div class="panel-head"><span>Startup and system tray</span><span class="mono muted">Tray & startup</span></div>
        <div class="panel-body form-stack">
          <label class="check-card">
            <input type="checkbox" bind:checked={draft.minimizeToTray} />
            <div>
              <strong>Minimize to system tray on close</strong>
              <div class="hint">Closing the window keeps Nginx, PHP, MySQL, Postgres, and Redis running in the notification area. Right-click the tray icon to exit completely.</div>
            </div>
          </label>
          <label class="check-card">
            <input type="checkbox" bind:checked={draft.launchAtStartup} />
            <div>
              <strong>Start dev0 when signing in to Windows</strong>
              <div class="hint">Adds a user-level HKCU\...\Run registry entry (no administrator prompt needed).</div>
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
              <div class="hint">Starts all enabled services with detected binaries and free ports immediately at startup.</div>
            </div>
          </label>
        </div>
      </section>

      <section class="panel">
        <div class="panel-head"><span>About dev0</span><span class="mono muted">v{version}</span></div>
        <div class="panel-body about-grid">
          <div><span class="muted">Version</span><div class="mono">{version}</div></div>
          <div><span class="muted">Platform</span><div class="mono">{platform}</div></div>
          <div><span class="muted">Runtime</span><div class="mono">{goVersion}</div></div>
          <div><span class="muted">Secrets store</span><div class="mono">{secretsStatus}</div></div>
          <div class="actions" style="grid-column:1 / -1;padding-top:6px;">
            <button class="btn" type="button" onclick={() => backend.windowHideToTray()}>Test hide to tray</button>
            <button class="btn" type="button" onclick={() => backend.quitApp()}>Exit dev0 completely</button>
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
            <input type="number" min="12" max="18" bind:value={draft.fontSize} oninput={scheduleAppearanceApply} />
          </label>
          <label class="field">
            <span>Custom accent hex (optional, e.g. #E5A93B)</span>
            <input type="text" placeholder="Leave blank for theme default" bind:value={draft.accentOverride} oninput={scheduleAppearanceApply} />
          </label>
        </div>
      </section>
    {:else if tab === 'paths'}
      <SettingsPathsTab
        {draft}
        {isNonLoopbackBind}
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
        onDeleteProfile={deleteProfile}
      />
    {:else if tab === 'safety'}
      <SettingsSafetyTab
        {draft}
        {cryptoPass}
        {cryptoBlob}
        {knownHostsText}
        onDraftChange={(next) => (draft = next)}
        onPruneBackups={pruneBackups}
        onCryptoPassChange={(v) => (cryptoPass = v)}
        onCryptoBlobChange={(v) => (cryptoBlob = v)}
        onExportEncrypted={doExportEncrypted}
        onConfirmImport={() => (confirmImportOpen = true)}
      />
    {:else if tab === 'modules'}
      <section class="panel">
        <div class="panel-head"><span>Visible modules</span><span class="mono muted">Toggle rail tabs without rebuilding</span></div>
        <div class="panel-body module-grid">
          {#each modules as mod (mod.id)}
            <label class="module-toggle">
              <input
                type="checkbox"
                checked={Boolean(mod.required) || draft.enabledModules.includes(mod.id)}
                disabled={Boolean(mod.required)}
                onchange={() => onToggleModule(mod.id)}
              />
              <div><strong>{mod.label}</strong><div class="hint">{mod.description}</div></div>
            </label>
          {/each}
        </div>
      </section>

      <section class="panel">
        <div class="panel-head"><span>Keyboard shortcuts</span><span class="mono muted">config.json</span></div>
        <div class="panel-body form-stack">
          {#each Object.entries(draft.keybindings) as [k, v] (k)}
            <div class="shortcut-row">
              <span class="mono">{k}</span>
              <input class="shortcut-in" type="text" value={v} oninput={(e) => { draft.keybindings = { ...draft.keybindings, [k]: (e.currentTarget as HTMLInputElement).value }; }} />
            </div>
          {/each}
        </div>
      </section>
    {/if}

    {#if profileExport}
      <section class="panel">
        <div class="panel-head"><span>Secret-free profile export</span><button class="btn btn-sm" type="button" onclick={() => (profileExport = '')}>Close</button></div>
        <textarea class="readonly-area" readonly value={profileExport}></textarea>
      </section>
    {/if}
  </div>
</div>

<ConfirmModal
  open={confirmImportOpen}
  title="Import encrypted profile bundle?"
  message="Importing this bundle replaces your current settings, saved SSH hosts, and database connections. Only import bundles you trust."
  confirmLabel="Import bundle"
  danger={true}
  onCancel={() => (confirmImportOpen = false)}
  onConfirm={() => {
    confirmImportOpen = false;
    void doImportEncrypted();
  }}
/>

<style>
  .settings-shell { display: grid; grid-template-columns: 196px 1fr; gap: 18px; align-items: start; }
  .stab-rail { display: flex; flex-direction: column; gap: 4px; position: sticky; top: 0; }
  .stab { text-align: left; padding: 9px 12px; border-radius: 5px; font-size: 14px; color: var(--text-2); border: 1px solid transparent; }
  .stab:hover { background: var(--surface); color: var(--text); }
  .stab.active { background: var(--accent-bg); color: var(--accent); border-color: var(--accent-border); font-weight: 600; }
  .stab-body { display: flex; flex-direction: column; gap: 16px; min-width: 0; }
  .form-stack { display: flex; flex-direction: column; gap: 12px; }
  .field { display: flex; flex-direction: column; gap: 6px; font-size: 14px; }
  .field span { color: var(--text-2); font-size: 13px; }
  input[type='text'], input[type='number'], select, textarea { padding: 8px 10px; border-radius: 5px; border: 1px solid var(--border-strong); background: var(--bg-deep); color: var(--text); font-size: 14px; }
  textarea, .shortcut-in { font-family: var(--font-mono); font-size: 13px; }
  .check-card { display: flex; align-items: flex-start; gap: 12px; padding: 11px 12px; border: 1px solid var(--border); border-radius: 5px; background: var(--bg-ctx); cursor: pointer; }
  .hint { font-size: 12px; color: var(--muted); margin-top: 2px; line-height: 1.4; }
  .about-grid { display: grid; grid-template-columns: repeat(2, 1fr); gap: 12px; }
  .module-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 10px; }
  .module-toggle { display: flex; align-items: flex-start; gap: 10px; padding: 10px 12px; border: 1px solid var(--border); border-radius: 5px; background: var(--bg-ctx); font-size: 14px; }
  .shortcut-row { display: flex; justify-content: space-between; align-items: center; gap: 12px; }
  .shortcut-in { width: 160px; }
  .readonly-area { width: 100%; min-height: 140px; border: none; padding: 12px 14px; background: var(--bg-deep); color: var(--term-text); font-family: var(--font-mono); font-size: 12px; }
  @media (max-width: 980px) { .settings-shell, .module-grid, .about-grid { grid-template-columns: 1fr; } }
</style>
