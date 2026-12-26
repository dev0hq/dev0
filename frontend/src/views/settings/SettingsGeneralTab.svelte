<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { Events } from '@wailsio/runtime';
  import { UiButton, UiFormField, UiSelect, UiStatusDot, type UiSelectItem } from '../../components/ui';
  import { coreApi } from '../../lib/coreApi';
  import { cachedFetch, setCached } from '../../lib/ttlCache';
  import { loadPref, savePref } from '../../lib/ui';
  import type { Config, Paths, UpdateStatus } from '../../lib/types';
  import SettingsDaemonSection from './SettingsDaemonSection.svelte';
  import SettingsStartupSection from './SettingsStartupSection.svelte';
  import SettingsUpdatesStatus from './SettingsUpdatesStatus.svelte';
  import { getSecretsTone, getUpdateStateLabel, getUpdateTone } from './settingsHelpers';

  interface Props {
    draft: Config;
    paths: Paths;
    version: string;
    platform: string;
    goVersion: string;
    osAutostart: boolean | null;
    secretsStatus: string;
    daemonIdleDraft: string;
    daemonIdleError: string;
    onDraftChange: (next: Config) => void;
    onDaemonIdleInput: (val: string) => void;
    onRequestQuitApp: () => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  interface UpdateProgressPayload {
    written: number;
    total: number;
    rate: number;
    percent: number;
  }

  const CHANNEL_ITEMS: UiSelectItem[] = [
    { value: 'stable', label: 'Stable releases' },
    { value: 'prerelease', label: 'Prerelease (RC / beta)' },
  ];
  const RELEASES_URL = 'https://github.com/dev0hq/dev0/releases';

  let {
    draft,
    paths,
    version,
    platform,
    goVersion,
    osAutostart,
    secretsStatus,
    daemonIdleDraft,
    daemonIdleError,
    onDraftChange,
    onDaemonIdleInput,
    onRequestQuitApp,
    onLog,
  }: Props = $props();

  let updateStatus = $state<UpdateStatus | null>(null);
  let updateChannel = $state<'stable' | 'prerelease'>(
    loadPref('updateChannel', 'stable') === 'prerelease' ? 'prerelease' : 'stable',
  );
  let downloadProgress = $state<UpdateProgressPayload | null>(null);
  let checkingUpdates = $state(false);
  let installingUpdate = $state(false);
  let switchingChannel = $state(false);
  let offProgress: (() => void) | null = null;
  let offReady: (() => void) | null = null;
  let offError: (() => void) | null = null;

  const secretsTone = $derived(getSecretsTone(secretsStatus));
  const updateTone = $derived(getUpdateTone(updateStatus));
  const updateStateLabel = $derived(getUpdateStateLabel(updateStatus));
  const progressPct = $derived(downloadProgress ? Math.max(0, Math.min(100, Math.round(downloadProgress.percent))) : 0);

  function patchDraft<K extends keyof Config>(key: K, value: Config[K]) {
    onDraftChange({ ...draft, [key]: value });
  }

  async function changeChannel(next: string) {
    const ch: 'stable' | 'prerelease' = next === 'prerelease' ? 'prerelease' : 'stable';
    if (ch === updateChannel || switchingChannel) return;
    switchingChannel = true;
    try {
      updateStatus = await coreApi.setUpdateChannel(ch);
      updateChannel = ch;
      onDraftChange({ ...draft, updateChannel: ch });
      savePref('updateChannel', ch);
      setCached('settings:updateStatus', updateStatus, 60_000);
      onLog('updater', 'info', `Switched update channel to ${ch}`);
    } catch (err) {
      onLog('updater', 'warn', String(err));
    } finally {
      switchingChannel = false;
    }
  }

  async function runUpdateCheck() {
    checkingUpdates = true;
    try {
      updateStatus = await coreApi.checkForUpdates();
      setCached('settings:updateStatus', updateStatus, 60_000);
      onLog(
        'updater',
        updateStatus.available ? 'info' : 'ok',
        updateStatus.available ? `Update available: ${updateStatus.latestVersion}` : 'dev0 is up to date',
      );
    } catch (err) {
      onLog('updater', 'warn', String(err));
      updateStatus = await coreApi.getUpdateStatus().catch(() => updateStatus);
    } finally {
      checkingUpdates = false;
    }
  }

  async function runUpdateInstall() {
    installingUpdate = true;
    downloadProgress = { written: 0, total: 0, rate: 0, percent: 0 };
    try {
      await coreApi.installUpdate();
      updateStatus = await coreApi.getUpdateStatus();
      setCached('settings:updateStatus', updateStatus, 60_000);
      downloadProgress = null;
      onLog('updater', 'ok', 'Update staged; restart dev0 to finish');
    } catch (err) {
      onLog('updater', 'err', String(err));
      updateStatus = await coreApi.getUpdateStatus().catch(() => updateStatus);
    } finally {
      installingUpdate = false;
    }
  }

  async function sendTestToast() {
    try {
      await coreApi.sendTestNotification();
      onLog('notify', 'ok', 'Sent test OS notification');
    } catch (err) {
      onLog('notify', 'warn', String(err));
    }
  }

  onMount(() => {
    if (draft.updateChannel === 'prerelease' || draft.updateChannel === 'stable') {
      updateChannel = draft.updateChannel;
    }
    void cachedFetch('settings:updateStatus', 60_000, () => coreApi.getUpdateStatus())
      .then((st) => {
        updateStatus = st;
        if (st?.channel === 'prerelease' || st?.channel === 'stable') updateChannel = st.channel;
      })
      .catch(() => (updateStatus = null));
    if (coreApi.isDesktop()) {
      offProgress = Events.On('shell:update-progress', (ev) => {
        if (ev.data && typeof ev.data === 'object') {
          const d = ev.data as Partial<UpdateProgressPayload>;
          const total = Number(d.total ?? 0);
          const written = Number(d.written ?? 0);
          const percent = typeof d.percent === 'number' ? d.percent : total > 0 ? (written * 100) / total : 0;
          downloadProgress = { written, total, rate: Number(d.rate ?? 0), percent };
        }
      });
      offReady = Events.On('shell:update-ready', () => {
        downloadProgress = null;
        void coreApi
          .getUpdateStatus()
          .then((st) => (updateStatus = st))
          .catch(() => {});
      });
      offError = Events.On('shell:update-error', () => {
        downloadProgress = null;
        void coreApi
          .getUpdateStatus()
          .then((st) => (updateStatus = st))
          .catch(() => {});
      });
    }
  });

  onDestroy(() => {
    offProgress?.();
    offReady?.();
    offError?.();
  });
</script>

<SettingsStartupSection {draft} {osAutostart} onPatchDraft={patchDraft} />

<SettingsDaemonSection
  {draft}
  idleTimeoutDraft={daemonIdleDraft}
  idleTimeoutError={daemonIdleError}
  {onDraftChange}
  onIdleTimeoutInput={onDaemonIdleInput}
/>

<section class="settings-section">
  <div class="section-head">
    <h2 class="section-title">Updates &amp; notifications</h2>
    <UiStatusDot tone={updateTone} label={updateStateLabel} />
  </div>
  <div class="section-body">
    <div class="update-controls">
      <UiFormField label="Update channel" forId="settings-update-channel">
        <UiSelect
          id="settings-update-channel"
          items={CHANNEL_ITEMS}
          value={updateChannel}
          compact={true}
          disabled={switchingChannel || installingUpdate}
          onValueChange={(v) => void changeChannel(v)}
        />
      </UiFormField>
    </div>
    <div class="row-wrap section-actions">
      <UiButton size="sm" icon="refresh" loading={checkingUpdates} onclick={runUpdateCheck}>
        {checkingUpdates ? 'Checking…' : 'Check for updates'}
      </UiButton>
      {#if updateStatus?.available}
        <UiButton variant="primary" size="sm" icon="download" loading={installingUpdate} onclick={runUpdateInstall}>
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
    <SettingsUpdatesStatus {downloadProgress} {progressPct} {updateStatus} releasesUrl={RELEASES_URL} />
  </div>
</section>

<section class="settings-section">
  <div class="section-head">
    <h2 class="section-title">About dev0</h2>
    <span class="mono muted about-ver">v{version}</span>
  </div>
  <div class="kv-list">
    <div class="kv-row"><span class="kv-key">Version</span><span class="kv-val mono">{version}</span></div>
    <div class="kv-row"><span class="kv-key">Platform</span><span class="kv-val mono">{platform}</span></div>
    <div class="kv-row"><span class="kv-key">Runtime</span><span class="kv-val mono">{goVersion}</span></div>
    <div class="kv-row">
      <span class="kv-key">Config file</span><span class="kv-val mono" title={paths.configFile}>
        {paths.configFile}
      </span>
    </div>
    <div class="kv-row">
      <span class="kv-key">Secrets store</span><UiStatusDot tone={secretsTone} label={secretsStatus} />
    </div>
  </div>
  <div class="row-wrap section-actions">
    <UiButton size="sm" variant="ghost" onclick={() => coreApi.windowHideToTray()}>Test hide to tray</UiButton>
    <UiButton size="sm" variant="ghost" className="quiet-danger" onclick={onRequestQuitApp}>Exit dev0</UiButton>
  </div>
</section>

<style>
  .settings-section {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .section-body {
    padding-top: 12px;
  }
  .update-controls {
    max-width: 240px;
  }
  .section-actions {
    padding-top: 12px;
  }
  .about-ver {
    font-size: 0.8571rem;
  }
  .kv-list {
    display: flex;
    flex-direction: column;
  }
  .section-actions :global(.quiet-danger) {
    color: var(--red);
    opacity: 0.85;
  }
  .section-actions :global(.quiet-danger:hover:not(:disabled)),
  .section-actions :global(.quiet-danger:focus-visible:not(:disabled)) {
    opacity: 1;
    background: var(--red-bg);
    color: var(--red);
  }
</style>
