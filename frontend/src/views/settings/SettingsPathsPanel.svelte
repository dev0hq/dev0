<script lang="ts">
  import { onMount } from 'svelte';
  import { coreApi } from '../../lib/coreApi';
  import type { Config, DetectedStack, EditorInfo } from '../../lib/types';
  import SettingsPathsTab from './SettingsPathsTab.svelte';
  import SettingsRemotesSection from './SettingsRemotesSection.svelte';
  import SettingsWebServerSection from './SettingsWebServerSection.svelte';
  import { DEFAULT_PROXY_CONFIG, DEFAULT_REMOTES_CONFIG } from './settingsHelpers';
  import {
    applyExternalStackImport,
    applyStackProfileEntry,
    buildCustomEditorEntry,
    deleteStackProfileEntry,
    loadEditorsCached,
    saveStackProfileEntry,
    scanExternalStacksList,
  } from './settingsActions';

  interface ConfirmSpec {
    title: string;
    message: string;
    detail?: string;
    confirmLabel: string;
    danger: boolean;
    run: () => void | Promise<void>;
  }

  interface Props {
    draft: Config;
    isNonLoopbackBind: boolean;
    tldError: string;
    bindError: string;
    dnsPortDraft: string;
    dnsPortError: string;
    proxyHttpPortDraft: string;
    proxyHttpPortError: string;
    proxyHttpsPortDraft: string;
    proxyHttpsPortError: string;
    remotesTimeoutDraft: string;
    remotesTimeoutError: string;
    onDraftChange: (next: Config) => void;
    onDnsPortInput: (val: string) => void;
    onProxyHttpPortInput: (val: string) => void;
    onProxyHttpsPortInput: (val: string) => void;
    onRemotesTimeoutInput: (val: string) => void;
    onMergeServerFields: (next: Config, fields: Array<keyof Config>) => void;
    onImported: (next: Config) => Promise<void>;
    onConfirm: (spec: ConfirmSpec) => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let {
    draft,
    isNonLoopbackBind,
    tldError,
    bindError,
    dnsPortDraft,
    dnsPortError,
    proxyHttpPortDraft,
    proxyHttpPortError,
    proxyHttpsPortDraft,
    proxyHttpsPortError,
    remotesTimeoutDraft,
    remotesTimeoutError,
    onDraftChange,
    onDnsPortInput,
    onProxyHttpPortInput,
    onProxyHttpsPortInput,
    onRemotesTimeoutInput,
    onMergeServerFields,
    onImported,
    onConfirm,
    onLog,
  }: Props = $props();

  let detectedEditors = $state.raw<EditorInfo[]>([]);
  let editorsError = $state('');
  let customEdName = $state('');
  let customEdPath = $state('');
  let customEdArgs = $state('{{.Path}}');
  let detectedStacks = $state.raw<DetectedStack[]>([]);
  let importApache = $state(true);
  let importApachePort = $state(8080);
  let profileName = $state('');

  const foundEditors = $derived(detectedEditors.filter((e) => e.found));

  async function tryLog<T>(
    source: string,
    fn: () => Promise<T>,
    okMsg?: string | ((v: T) => string),
  ): Promise<T | undefined> {
    try {
      const val = await fn();
      if (okMsg) onLog(source, 'ok', typeof okMsg === 'function' ? okMsg(val) : okMsg);
      return val;
    } catch (err) {
      onLog(source, 'err', String(err));
      return undefined;
    }
  }

  async function loadEditors(force = false) {
    editorsError = '';
    try {
      detectedEditors = await loadEditorsCached(force);
    } catch (err) {
      detectedEditors = [];
      editorsError = String(err);
      onLog('editor', 'err', `Failed to load installed editors: ${editorsError}`);
    }
  }

  async function scanStacks(extraDir = '') {
    const list = await tryLog('importer', () => scanExternalStacksList(extraDir));
    if (!list) return;
    detectedStacks = list;
    if (list.length === 0) onLog('importer', 'info', 'No Laragon/XAMPP stacks found automatically');
  }

  function addCustomEditor() {
    if (!customEdName.trim() || !customEdPath.trim()) return;
    const entry = buildCustomEditorEntry(customEdName, customEdPath, customEdArgs);
    const nextEditors = [...(draft.customEditors ?? []).filter((e) => e.id !== entry.id), entry];
    onDraftChange({ ...draft, customEditors: nextEditors, defaultEditor: draft.defaultEditor || entry.id });
    customEdName = '';
    customEdPath = '';
    customEdArgs = '{{.Path}}';
    onLog('editor', 'info', `Added ${entry.id} (click Save settings to persist)`);
  }

  function removeCustomEditor(id: string) {
    onDraftChange({
      ...draft,
      customEditors: (draft.customEditors ?? []).filter((e) => e.id !== id),
      defaultEditor: draft.defaultEditor === id ? '' : draft.defaultEditor,
    });
  }

  onMount(() => void loadEditors(false));
</script>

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
  {onDraftChange}
  onAddWwwRoot={() =>
    void tryLog('config', async () => {
      const picked = await coreApi.pickDirectory('Select project root folder', draft.wwwRoots[0] || '');
      if (picked && !draft.wwwRoots.some((r) => r.toLowerCase() === picked.toLowerCase())) {
        onDraftChange({ ...draft, wwwRoots: [...draft.wwwRoots, picked] });
        onLog('config', 'info', `added project root ${picked} (click Save settings)`);
      }
    })}
  onRemoveWwwRoot={(idx) => onDraftChange({ ...draft, wwwRoots: draft.wwwRoots.filter((_, i) => i !== idx) })}
  onBrowseField={(field, title) =>
    void tryLog('config', async () => {
      const picked = await coreApi.pickDirectory(title, draft[field] || '');
      if (picked) onDraftChange({ ...draft, [field]: picked });
    })}
  onRemoveCustomEditor={removeCustomEditor}
  onRetryEditors={() => loadEditors(true)}
  onCustomEdNameChange={(v) => (customEdName = v)}
  onCustomEdArgsChange={(v) => (customEdArgs = v)}
  onCustomEdPathChange={(v) => (customEdPath = v)}
  onPickCustomEditorExe={() =>
    void tryLog('editor', async () => {
      const p = await coreApi.pickFile('Select editor executable', 'Executable', '*.exe;*.cmd;*.bat');
      if (p) customEdPath = p;
    })}
  onAddCustomEditor={addCustomEditor}
  onScanStacks={() => scanStacks()}
  onBrowseAndScanStack={() =>
    void tryLog('importer', async () => {
      const picked = await coreApi.pickDirectory('Select Laragon or XAMPP root folder', '');
      if (picked) await scanStacks(picked);
    })}
  onImportApacheChange={(v) => (importApache = v)}
  onImportApachePortChange={(v) => (importApachePort = v)}
  onRunImport={(st) =>
    void tryLog(
      'importer',
      async () => {
        const next = await applyExternalStackImport(st, importApache, importApachePort);
        onMergeServerFields(next, ['wwwRoots', 'runtimeDir', 'activePhp']);
        await onImported(next);
        return st;
      },
      (s) => `Imported ${s.kind} from ${s.rootDir}`,
    )}
  onProfileNameChange={(v) => (profileName = v)}
  onSaveProfile={() =>
    profileName.trim() &&
    void tryLog(
      'profiles',
      async () => {
        const next = await saveStackProfileEntry(profileName, draft.activePhp ?? '', draft.defaultEditor ?? '');
        profileName = '';
        onMergeServerFields(next, ['profiles']);
        await onImported(next);
      },
      'Saved stack profile.',
    )}
  onApplyProfile={(name) =>
    void tryLog(
      'profiles',
      async () => {
        const next = await applyStackProfileEntry(name);
        onMergeServerFields(next, ['activePhp', 'defaultEditor', 'webServer', 'proxy', 'servicePorts', 'profiles']);
        await onImported(next);
      },
      `Applied profile "${name}".`,
    )}
  onDeleteProfile={(name) =>
    onConfirm({
      title: `Delete stack profile "${name}"?`,
      message: 'Remove this saved PHP and editor preset?',
      confirmLabel: 'Delete profile',
      danger: true,
      run: () =>
        tryLog('profiles', async () => {
          const next = await deleteStackProfileEntry(name);
          onMergeServerFields(next, ['profiles']);
          await onImported(next);
          onLog('profiles', 'info', `Deleted profile "${name}".`);
        }),
    })}
  {onLog}
/>
<SettingsWebServerSection
  {draft}
  {dnsPortDraft}
  {dnsPortError}
  {proxyHttpPortDraft}
  {proxyHttpPortError}
  {proxyHttpsPortDraft}
  {proxyHttpsPortError}
  onWebServerChange={(v) =>
    onDraftChange({
      ...draft,
      webServer: v,
      proxy: { ...DEFAULT_PROXY_CONFIG, ...(draft.proxy ?? {}), engine: v },
    })}
  {onProxyHttpPortInput}
  {onProxyHttpsPortInput}
  onTrafficCaptureChange={(enabled) =>
    onDraftChange({
      ...draft,
      proxy: { ...DEFAULT_PROXY_CONFIG, ...(draft.proxy ?? {}), trafficCapture: enabled },
    })}
  {onDnsPortInput}
  onDnsEnabledChange={(v) => onDraftChange({ ...draft, dnsEnabled: v })}
/>
<SettingsRemotesSection
  {draft}
  {remotesTimeoutDraft}
  {remotesTimeoutError}
  {onRemotesTimeoutInput}
  onAllowAutoTunnelChange={(enabled) =>
    onDraftChange({
      ...draft,
      remotes: { ...DEFAULT_REMOTES_CONFIG, ...(draft.remotes ?? {}), allowAutoTunnel: enabled },
    })}
/>
