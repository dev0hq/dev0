<script lang="ts">
  import { onDestroy, onMount, untrack } from 'svelte';
  import ConfirmModal from '../components/ConfirmModal.svelte';
  import { UiButton, UiToolbar } from '../components/ui';
  import SettingsGeneralTab from './settings/SettingsGeneralTab.svelte';
  import SettingsAppearanceTab from './settings/SettingsAppearanceTab.svelte';
  import SettingsPathsPanel from './settings/SettingsPathsPanel.svelte';
  import SettingsSafetyPanel from './settings/SettingsSafetyPanel.svelte';
  import SettingsModulesTab from './settings/SettingsModulesTab.svelte';
  import SettingsProfileExportPanel from './settings/SettingsProfileExportPanel.svelte';
  import { coreApi } from '../lib/coreApi';
  import { cachedFetch } from '../lib/ttlCache';
  import type { ModuleSpec } from '../lib/moduleTypes';
  import { copyText, savePref } from '../lib/ui';
  import type { Config, Paths } from '../lib/types';
  import {
    ALLOWED_SETTINGS_TABS,
    appearanceSlice,
    cloneConfig,
    DEFAULT_KEYBINDINGS,
    loadSettingsTab,
    plainEqual,
    SETTINGS_TABS,
    validateAccent,
    validateBindAddress,
    validateDnsPort,
    validateFontSize,
    validateRetention,
    validateTld,
    type SettingsTab,
  } from './settings/settingsHelpers';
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
    return next;
  };

  let tab = $state<SettingsTab>(loadSettingsTab());
  let draft = $state<Config>(untrack(() => snapshotClone(cfg)));
  let lastCfgRef: Config = untrack(() => cfg);
  let baselineObj = $state<Config>(untrack(() => snapshotClone(cfg)));
  let saving = $state(false);
  let saveFailed = $state(false);
  let lastTabReqSeq = 0;
  let fontSizeDraft = $state(untrack(() => String(cfg.fontSize ?? 14)));
  let retentionDraft = $state(untrack(() => String(cfg.backupRetention ?? 10)));
  let dnsPortDraft = $state(untrack(() => String(cfg.dnsPort ?? 5353)));
  let profileExport = $state('');
  let exportPanelRef = $state<{ scrollIntoView: () => void } | undefined>(undefined);
  let secretsStatus = $state('Checking');
  let osAutostart = $state<boolean | null>(null);
  let appearanceTimer: ReturnType<typeof setTimeout> | undefined;
  let confirmState = $state<ConfirmState | null>(null);

  const isDirty = $derived(!plainEqual(draft, baselineObj));
  const isNonLoopbackBind = $derived(
    (draft.bindAddress ?? '').trim() !== '127.0.0.1' && (draft.bindAddress ?? '').trim() !== '::1',
  );
  const accentError = $derived(validateAccent(draft.accentOverride ?? ''));
  const fontSizeError = $derived(validateFontSize(fontSizeDraft));
  const retentionError = $derived(validateRetention(retentionDraft));
  const tldError = $derived(validateTld(draft.tld ?? ''));
  const bindError = $derived(validateBindAddress(draft.bindAddress ?? ''));
  const dnsPortError = $derived(validateDnsPort(dnsPortDraft));
  const hardValidationError = $derived(
    accentError || fontSizeError || tldError || bindError || retentionError || dnsPortError,
  );

  function syncDraftNumbers(c: Config) {
    fontSizeDraft = String(c.fontSize ?? 14);
    retentionDraft = String(c.backupRetention ?? 10);
    dnsPortDraft = String(c.dnsPort ?? 5353);
  }

  $effect(() => {
    const incoming = cfg;
    untrack(() => {
      if (incoming === lastCfgRef) return;
      lastCfgRef = incoming;
      if (plainEqual(draft, baselineObj)) {
        draft = snapshotClone(incoming);
        baselineObj = snapshotClone(incoming);
        syncDraftNumbers(incoming);
      }
    });
  });

  $effect(() => {
    const req = tabRequest;
    if (!req || req.seq === lastTabReqSeq) return;
    untrack(() => {
      lastTabReqSeq = req.seq;
      if ((ALLOWED_SETTINGS_TABS as readonly string[]).includes(req.tab)) setTab(req.tab as SettingsTab);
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
    if (accentError || fontSizeError) return;
    appearanceTimer = setTimeout(() => {
      appearanceTimer = undefined;
      if (!accentError && !fontSizeError) onApplyAppearance(appearanceSlice(draft));
    }, 120);
  }

  function parseBoundedInt(val: string, apply: (n: number) => void, valid: (n: number) => boolean) {
    if (!/^\d+$/.test(val.trim())) return;
    const n = Number(val.trim());
    if (valid(n)) apply(n);
  }

  function setTab(next: SettingsTab) {
    tab = next;
    savePref('settingsTab', next);
    if (next === 'safety') void loadSecretsHealth();
  }

  function handleTabKeydown(e: KeyboardEvent, idx: number) {
    const nextIdx = computeNextTabIndex(e.key, idx);
    if (nextIdx >= 0) {
      e.preventDefault();
      const target = SETTINGS_TABS[nextIdx];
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
        syncDraftNumbers(baselineObj);
        onApplyAppearance(appearanceSlice(baselineObj));
      },
    };
  }

  async function save() {
    if (saving) return;
    if (hardValidationError) return void onLog('config', 'warn', hardValidationError);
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
      syncDraftNumbers(clean);
    } finally {
      saving = false;
    }
  }

  function handleWindowKeydown(e: KeyboardEvent) {
    if (!isActive || confirmState) return;
    if ((e.ctrlKey || e.metaKey) && !e.shiftKey && e.key.toLowerCase() === 's') {
      e.preventDefault();
      if (!saving && !hardValidationError) void save();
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
      {#if isDirty}<UiButton size="sm" onclick={requestDiscardChanges}>Discard</UiButton>{/if}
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
          <SettingsGeneralTab
            {draft}
            {paths}
            {version}
            {platform}
            {goVersion}
            {osAutostart}
            {secretsStatus}
            onDraftChange={(next) => (draft = next)}
            onRequestQuitApp={() =>
              (confirmState = {
                title: 'Exit dev0 completely?',
                message: 'Closing dev0 stops managed local services and terminates active terminal or SSH sessions.',
                confirmLabel: 'Exit dev0',
                danger: true,
                run: () => void coreApi.quitApp(),
              })}
            {onLog}
          />
        {:else if tab === 'appearance'}
          <SettingsAppearanceTab
            {draft}
            {fontSizeDraft}
            {fontSizeError}
            {accentError}
            onDraftChange={(next) => (draft = next)}
            onFontSizeInput={(val) => {
              fontSizeDraft = val;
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
          />
        {:else if tab === 'paths'}
          <SettingsPathsPanel
            {draft}
            {isNonLoopbackBind}
            {tldError}
            {bindError}
            {dnsPortDraft}
            {dnsPortError}
            onDraftChange={(next) => (draft = next)}
            onDnsPortInput={(val) => {
              dnsPortDraft = val;
              parseBoundedInt(
                val,
                (n) => (draft.dnsPort = n),
                (n) => n === 53 || (n >= 1024 && n <= 65535),
              );
            }}
            onMergeServerFields={mergeServerFields}
            {onImported}
            onConfirm={(spec) => (confirmState = spec)}
            {onLog}
          />
        {:else if tab === 'safety'}
          <SettingsSafetyPanel
            {draft}
            {retentionDraft}
            {retentionError}
            onDraftChange={(next) => (draft = next)}
            onRetentionDraftChange={(val) => {
              retentionDraft = val;
              parseBoundedInt(
                val,
                (n) => (draft.backupRetention = n),
                (n) => n >= 1 && n <= 100,
              );
            }}
            onReplaceConfig={async (next) => {
              draft = cloneConfig(next);
              baselineObj = cloneConfig(next);
              syncDraftNumbers(next);
              await onImported(next);
            }}
            onConfirm={(spec) => (confirmState = spec)}
            {onLog}
          />
        {:else if tab === 'modules'}
          <SettingsModulesTab
            {draft}
            {modules}
            onToggleModule={stageToggleModule}
            onResetKeybindings={() => {
              draft.keybindings = { ...DEFAULT_KEYBINDINGS };
              onLog('config', 'info', 'Reset keyboard shortcuts to defaults (click Save settings to persist)');
            }}
            onKeybindingChange={(k, v) => (draft.keybindings = { ...draft.keybindings, [k]: v })}
          />
        {/if}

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
