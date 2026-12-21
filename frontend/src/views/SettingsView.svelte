<script lang="ts">
  import { onDestroy, onMount, untrack } from 'svelte';
  import ConfirmModal from '../components/ConfirmModal.svelte';
  import { UiButton, UiToolbar } from '../components/ui';
  import SettingsProfileExportPanel from './settings/SettingsProfileExportPanel.svelte';
  import SettingsSectionRouter from './settings/SettingsSectionRouter.svelte';
  import { coreApi } from '../lib/coreApi';
  import { cachedFetch } from '../lib/ttlCache';
  import type { ModuleSpec } from '../lib/moduleTypes';
  import { copyText, savePref } from '../lib/ui';
  import type { Config, Paths } from '../lib/types';
  import {
    appearanceSlice,
    cloneConfig,
    DEFAULT_DAEMON_CONFIG,
    DEFAULT_KEYBINDINGS,
    DEFAULT_PROXY_CONFIG,
    DEFAULT_REMOTES_CONFIG,
    filterSettingsTabs,
    loadSettingsTab,
    normalizeSettingsTab,
    plainEqual,
    type SettingsTab,
  } from './settings/settingsHelpers';
  import { createSettingsNumberDrafts, parseBoundedInt } from './settings/settingsNumberDrafts.svelte';
  import './settings/settingsView.css';
  import {
    computeNextTabIndex,
    computeToggledModules,
    exportPlainProfile,
    invalidateAfterSave,
    loadSecretsHealthCached,
    mergeConfigFields,
    sanitizeConfigForSave,
    saveProfileExportFile,
  } from './settings/settingsActions';

  interface Props {
    cfg: Config;
    paths: Paths;
    version: string;
    platform: string;
    goVersion: string;
    modules: ModuleSpec[];
    isActive?: boolean;
    tabRequest?: { seq: number; tab: string } | null;
    onApplyAppearance: (next: Pick<Config, 'theme' | 'density' | 'fontSize' | 'accentOverride'>) => void;
    onSave: (next: Config) => Promise<boolean | void>;
    onImported: (next: Config) => Promise<void>;
    onLog: (source: string, level: string, message: string) => void;
    saveState: string;
  }

  interface ConfirmState {
    title: string;
    message: string;
    detail?: string;
    confirmLabel: string;
    danger: boolean;
    run: () => void | Promise<void>;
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

  const snapshotClone = (c: Config): Config => {
    const next = cloneConfig($state.snapshot(c) as Config);
    next.mcpEnabled = Boolean(next.mcpEnabled);
    next.daemon = { ...DEFAULT_DAEMON_CONFIG, ...(next.daemon ?? {}) };
    next.remotes = { ...DEFAULT_REMOTES_CONFIG, ...(next.remotes ?? {}) };
    next.proxy = { ...DEFAULT_PROXY_CONFIG, ...(next.proxy ?? {}) };
    if (!next.proxy.engine && next.webServer) next.proxy.engine = next.webServer;
    return next;
  };

  let tab = $state<SettingsTab>(loadSettingsTab());
  let railSearch = $state('');
  let draft = $state<Config>(untrack(() => snapshotClone(cfg)));
  let lastCfgRef: Config = untrack(() => cfg);
  let baselineObj = $state<Config>(untrack(() => snapshotClone(cfg)));
  let saving = $state(false);
  let saveFailed = $state(false);
  let lastTabReqSeq = 0;
  let profileExport = $state('');
  let exportPanelRef = $state<{ scrollIntoView: () => void } | undefined>(undefined);
  let secretsStatus = $state('Checking');
  let osAutostart = $state<boolean | null>(null);
  let appearanceTimer: ReturnType<typeof setTimeout> | undefined;
  let confirmState = $state<ConfirmState | null>(null);

  const nums = createSettingsNumberDrafts(untrack(() => cfg));
  const errs = $derived(nums.validateAll(draft));
  const visibleTabs = $derived(filterSettingsTabs(railSearch));
  const isDirty = $derived(!plainEqual(draft, baselineObj));
  const isNonLoopbackBind = $derived(
    (draft.bindAddress ?? '').trim() !== '127.0.0.1' && (draft.bindAddress ?? '').trim() !== '::1',
  );

  $effect(() => {
    const incoming = cfg;
    untrack(() => {
      if (incoming === lastCfgRef) return;
      lastCfgRef = incoming;
      if (plainEqual(draft, baselineObj)) {
        draft = snapshotClone(incoming);
        baselineObj = snapshotClone(incoming);
        nums.sync(incoming);
      }
    });
  });

  $effect(() => {
    const req = tabRequest;
    if (!req || req.seq === lastTabReqSeq) return;
    untrack(() => {
      lastTabReqSeq = req.seq;
      const mapped = normalizeSettingsTab(req.tab);
      if (mapped) setTab(mapped);
    });
  });

  function mergeServerFields(next: Config, fields: Array<keyof Config>) {
    const merged = mergeConfigFields(draft, baselineObj, $state.snapshot(next) as Config, fields);
    draft = merged.draft;
    baselineObj = merged.baseline;
  }

  function clearAppearanceTimer() {
    if (appearanceTimer) {
      clearTimeout(appearanceTimer);
      appearanceTimer = undefined;
    }
  }

  function scheduleAppearanceApply() {
    clearAppearanceTimer();
    if (errs.accentError || errs.fontSizeError) return;
    appearanceTimer = setTimeout(() => {
      appearanceTimer = undefined;
      if (!errs.accentError && !errs.fontSizeError) onApplyAppearance(appearanceSlice(draft));
    }, 120);
  }

  function setTab(next: SettingsTab) {
    tab = next;
    savePref('settingsTab', next);
    if (next === 'security') void loadSecretsHealth();
  }

  function handleTabKeydown(e: KeyboardEvent, idx: number) {
    const nextIdx = computeNextTabIndex(e.key, idx, visibleTabs.length);
    if (nextIdx >= 0) {
      e.preventDefault();
      const target = visibleTabs[nextIdx];
      setTab(target.id);
      queueMicrotask(() => document.getElementById(`stab-${target.id}`)?.focus());
    }
  }

  function stageToggleModule(id: string) {
    const res = computeToggledModules(modules, draft, id);
    if (!res) return;
    if ('error' in res) return void onLog('config', 'warn', res.error);
    draft.enabledModules = res.enabledModules;
    draft.disabledModules = res.disabledModules;
  }

  function requestDiscardChanges() {
    if (!isDirty) return;
    confirmState = {
      title: 'Discard unsaved changes?',
      message: 'Revert all modified settings back to the last saved configuration?',
      confirmLabel: 'Discard changes',
      danger: true,
      run: () => {
        clearAppearanceTimer();
        saveFailed = false;
        draft = snapshotClone(baselineObj);
        nums.sync(baselineObj);
        onApplyAppearance(appearanceSlice(baselineObj));
      },
    };
  }

  async function save() {
    if (saving) return;
    if (errs.hardError) return void onLog('config', 'warn', errs.hardError);
    clearAppearanceTimer();
    saving = true;
    saveFailed = false;
    try {
      const clean = sanitizeConfigForSave(snapshotClone(draft));
      if ((await onSave(clean)) === false) {
        saveFailed = true;
        return;
      }
      invalidateAfterSave();
      draft = cloneConfig(clean);
      baselineObj = cloneConfig(clean);
      nums.sync(clean);
    } finally {
      saving = false;
    }
  }

  function handleWindowKeydown(e: KeyboardEvent) {
    if (!isActive || confirmState) return;
    if ((e.ctrlKey || e.metaKey) && !e.shiftKey && e.key.toLowerCase() === 's') {
      e.preventDefault();
      if (!saving && !errs.hardError) void save();
    }
  }

  async function loadSecretsHealth(force = false) {
    try {
      secretsStatus = await loadSecretsHealthCached(force);
    } catch (err) {
      secretsStatus = String(err);
    }
  }

  async function doExport() {
    try {
      profileExport = await exportPlainProfile();
      queueMicrotask(() => exportPanelRef?.scrollIntoView());
    } catch (err) {
      onLog('profile', 'err', String(err));
    }
  }

  async function handleSaveProfileFile() {
    try {
      const saved = await saveProfileExportFile(profileExport);
      if (saved) onLog('profile', 'ok', `Saved profile to ${saved}`);
    } catch (err) {
      onLog('profile', 'err', String(err));
    }
  }

  onMount(() => {
    void loadSecretsHealth(false);
    void cachedFetch('settings:autostart', 60_000, () => coreApi.getAutostartStatus())
      .then((ok) => (osAutostart = ok))
      .catch(() => (osAutostart = null));
  });

  onDestroy(() => {
    clearAppearanceTimer();
    if (!plainEqual(draft, baselineObj)) onApplyAppearance(appearanceSlice(baselineObj));
  });
</script>

<svelte:window onkeydown={handleWindowKeydown} />

<div class="workbench">
  <UiToolbar title="Settings">
    {#snippet meta()}
      {#if saveFailed && saveState}
        <span class="badge err">{saveState}</span>
      {:else if isDirty}
        <span class="badge warn">Unsaved changes</span>
      {:else if saveState}
        <span class="badge ok">{saveState}</span>
      {/if}
    {/snippet}
    {#snippet actions()}
      {#if isDirty}<UiButton size="sm" variant="ghost" onclick={requestDiscardChanges}>Discard</UiButton>{/if}
      <UiButton
        variant="primary"
        size="sm"
        disabled={saving || Boolean(errs.hardError)}
        title={errs.hardError || 'Save settings (Ctrl+S)'}
        onclick={() => void save()}
      >
        {saving ? 'Saving…' : 'Save settings'}
      </UiButton>
    {/snippet}
  </UiToolbar>

  {#if errs.hardError}
    <div class="inline-banner err" role="alert">Fix before saving: {errs.hardError}</div>
  {/if}

  <div class="settings-split">
    <nav class="settings-rail" aria-label="Settings sections">
      <div class="settings-rail-search">
        <input
          class="ui-input"
          type="search"
          aria-label="Filter settings sections"
          placeholder="Filter sections…"
          bind:value={railSearch}
        />
      </div>
      {#if visibleTabs.length === 0}
        <div class="settings-rail-empty">No matching section.</div>
      {:else}
        <div class="stab-rail" role="tablist" aria-label="Settings sections">
          {#each visibleTabs as st, idx (st.id)}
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
      {/if}
    </nav>

    <div class="wb-scroll">
      <div class="settings-content">
        <SettingsSectionRouter
          {tab}
          {draft}
          {paths}
          {version}
          {platform}
          {goVersion}
          {modules}
          {osAutostart}
          {secretsStatus}
          {isNonLoopbackBind}
          fontSizeDraft={nums.fontSize}
          fontSizeError={errs.fontSizeError}
          accentError={errs.accentError}
          tldError={errs.tldError}
          bindError={errs.bindError}
          dnsPortDraft={nums.dnsPort}
          dnsPortError={errs.dnsPortError}
          proxyHttpPortDraft={nums.proxyHttpPort}
          proxyHttpPortError={errs.proxyHttpPortError}
          proxyHttpsPortDraft={nums.proxyHttpsPort}
          proxyHttpsPortError={errs.proxyHttpsPortError}
          remotesTimeoutDraft={nums.remotesTimeout}
          remotesTimeoutError={errs.remotesTimeoutError}
          daemonIdleDraft={nums.daemonIdle}
          daemonIdleError={errs.daemonIdleError}
          retentionDraft={nums.retention}
          retentionError={errs.retentionError}
          onDraftChange={(next) => (draft = next)}
          onDaemonIdleInput={(val) => {
            nums.daemonIdle = val;
            parseBoundedInt(
              val,
              (n) => (draft.daemon = { ...DEFAULT_DAEMON_CONFIG, ...(draft.daemon ?? {}), idleTimeoutSec: n }),
              (n) => n >= 0 && n <= 86400,
            );
          }}
          onFontSizeInput={(val) => {
            nums.fontSize = val;
            parseBoundedInt(
              val,
              (n) => {
                draft.fontSize = n;
                scheduleAppearanceApply();
              },
              (n) => n >= 12 && n <= 18,
            );
          }}
          onScheduleAppearanceApply={scheduleAppearanceApply}
          onDnsPortInput={(val) => {
            nums.dnsPort = val;
            parseBoundedInt(
              val,
              (n) => (draft.dnsPort = n),
              (n) => n === 53 || (n >= 1024 && n <= 65535),
            );
          }}
          onProxyHttpPortInput={(val) => {
            nums.proxyHttpPort = val;
            parseBoundedInt(
              val,
              (n) => (draft.proxy = { ...DEFAULT_PROXY_CONFIG, ...(draft.proxy ?? {}), httpPort: n }),
              (n) => n >= 1 && n <= 65535,
            );
          }}
          onProxyHttpsPortInput={(val) => {
            nums.proxyHttpsPort = val;
            parseBoundedInt(
              val,
              (n) => (draft.proxy = { ...DEFAULT_PROXY_CONFIG, ...(draft.proxy ?? {}), httpsPort: n }),
              (n) => n >= 1 && n <= 65535,
            );
          }}
          onRemotesTimeoutInput={(val) => {
            nums.remotesTimeout = val;
            parseBoundedInt(
              val,
              (n) => (draft.remotes = { ...DEFAULT_REMOTES_CONFIG, ...(draft.remotes ?? {}), defaultTimeoutSec: n }),
              (n) => n >= 5 && n <= 600,
            );
          }}
          onRetentionDraftChange={(val) => {
            nums.retention = val;
            parseBoundedInt(
              val,
              (n) => (draft.backupRetention = n),
              (n) => n >= 1 && n <= 100,
            );
          }}
          onMergeServerFields={mergeServerFields}
          {onImported}
          onExportPlainProfile={doExport}
          onReplaceConfig={async (next) => {
            const normalized = snapshotClone(next);
            draft = normalized;
            baselineObj = cloneConfig(normalized);
            nums.sync(normalized);
            await onImported(next);
          }}
          onToggleModule={stageToggleModule}
          onResetKeybindings={() => {
            draft.keybindings = { ...DEFAULT_KEYBINDINGS };
            onLog('config', 'info', 'Reset keyboard shortcuts to defaults (click Save settings to persist)');
          }}
          onKeybindingChange={(k, v) => (draft.keybindings = { ...draft.keybindings, [k]: v })}
          onRequestQuitApp={() =>
            (confirmState = {
              title: 'Exit dev0 completely?',
              message: 'Closing dev0 stops managed local services and terminates active terminal or SSH sessions.',
              confirmLabel: 'Exit dev0',
              danger: true,
              run: () => void coreApi.quitApp(),
            })}
          onConfirm={(spec) => (confirmState = spec)}
          {onLog}
        />

        {#if profileExport}
          <SettingsProfileExportPanel
            bind:this={exportPanelRef}
            {profileExport}
            onCopy={async () => {
              const ok = await copyText(profileExport);
              onLog('profile', ok ? 'ok' : 'warn', ok ? 'Copied profile export JSON.' : 'Clipboard write failed.');
            }}
            onSaveFile={() => void handleSaveProfileFile()}
            onClose={() => (profileExport = '')}
          />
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
