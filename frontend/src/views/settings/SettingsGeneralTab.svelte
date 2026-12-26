<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { Events } from '@wailsio/runtime';
  import { UiButton, UiFormField, UiSelect, UiStatusDot, type UiSelectItem } from '../../components/ui';
  import { coreApi } from '../../lib/coreApi';
  import { cachedFetch, setCached } from '../../lib/ttlCache';
  import { loadPref, savePref } from '../../lib/ui';
  import type { Config, Paths, UpdateStatus } from '../../lib/types';
  import SettingsDaemonSection from './SettingsDaemonSection.svelte';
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
  let updateChannel = $state<'stable' | 'prerelease'>(loadPref('updateChannel', 'stable') === 'prerelease' ? 'prerelease' : 'stable');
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

  function formatBytesMB(bytes: number): string {
    return `${(Math.max(0, bytes) / (1024 * 1024)).toFixed(1)} MB`;
  }

  async function changeChannel(next: string) {
    const ch: 'stable' | 'prerelease' = next === 'prerelease' ? 'prerelease' : 'stable';
    if (ch === updateChannel || switchingChannel) return;
    switchingChannel = true;
    try {
      updateStatus = await coreApi.setUpdateChannel(ch);
      updateChannel = ch;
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
      onLog('updater', updateStatus.available ? 'info' : 'ok', updateStatus.available ? `Update available: ${updateStatus.latestVersion}` : 'dev0 is up to date');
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
        void coreApi.getUpdateStatus().then((st) => (updateStatus = st)).catch(() => {});
      });
      offError = Events.On('shell:update-error', () => {
        downloadProgress = null;
        void coreApi.getUpdateStatus().then((st) => (updateStatus = st)).catch(() => {});
      });
    }
  });

  onDestroy(() => {
    offProgress?.();
    offReady?.();
    offError?.();
  });
</script>

<section class="settings-section">
  <div class="section-head">
    <h2 class="section-title">Startup and system tray</h2>
  </div>
  <div class="check-list">
    <label class="check-row">
      <span class="check-row-meta">
        <span class="check-row-title">Minimize to system tray on close</span>
        <span class="check-row-desc">Keeps local services running in the notification area. Right-click the tray icon to exit.</span>
      </span>
      <input type="checkbox" checked={draft.minimizeToTray} onchange={(e) => patchDraft('minimizeToTray', (e.currentTarget as HTMLInputElement).checked)} />
    </label>
    <label class="check-row">
      <span class="check-row-meta">
        <span class="check-row-title">Start dev0 at OS sign-in</span>
        <span class="check-row-desc">Starts automatically when you sign in.{osAutostart === null ? '' : osAutostart ? ' Currently enabled.' : ' Currently disabled.'}</span>
      </span>
      <input type="checkbox" checked={draft.launchAtStartup} onchange={(e) => patchDraft('launchAtStartup', (e.currentTarget as HTMLInputElement).checked)} />
    </label>
    <label class="check-row">
      <span class="check-row-meta">
        <span class="check-row-title">Start minimized to tray</span>
        <span class="check-row-desc">Launch quietly into the system tray without opening the main window.</span>
      </span>
      <input type="checkbox" checked={draft.startMinimized} onchange={(e) => patchDraft('startMinimized', (e.currentTarget as HTMLInputElement).checked)} />
    </label>
    <label class="check-row">
      <span class="check-row-meta">
        <span class="check-row-title">Auto-start local services on launch</span>
        <span class="check-row-desc">Starts enabled services with detected binaries and free ports immediately at startup.</span>
      </span>
      <input type="checkbox" checked={draft.autoStartServices} onchange={(e) => patchDraft('autoStartServices', (e.currentTarget as HTMLInputElement).checked)} />
    </label>
    <label class="check-row">
      <span class="check-row-meta">
        <span class="check-row-title">Native OS notifications</span>
        <span class="check-row-desc">Alerts on service errors, share tunnels, SQL imports, backups, and updates when unfocused.</span>
      </span>
      <input type="checkbox" checked={draft.notificationsEnabled} onchange={(e) => patchDraft('notificationsEnabled', (e.currentTarget as HTMLInputElement).checked)} />
    </label>
    <label class="check-row">
      <span class="check-row-meta">
        <span class="check-row-title">Check for updates on launch</span>
        <span class="check-row-desc">Checks GitHub Releases for new versions and verifies downloaded updates.</span>
      </span>
      <input type="checkbox" checked={draft.autoCheckUpdates} onchange={(e) => patchDraft('autoCheckUpdates', (e.currentTarget as HTMLInputElement).checked)} />
    </label>
  </div>
  <div class="field-block">
    <UiFormField label="Global hotkey" forId="settings-global-hotkey" hint="Optional shortcut to toggle the window, e.g. Ctrl+Alt+Space.">
      <input id="settings-global-hotkey" class="ui-input mono" type="text" placeholder="Leave blank to disable" value={draft.globalHotkey} oninput={(e) => patchDraft('globalHotkey', (e.currentTarget as HTMLInputElement).value)} />
    </UiFormField>
  </div>
</section>

<SettingsDaemonSection {draft} idleTimeoutDraft={daemonIdleDraft} idleTimeoutError={daemonIdleError} {onDraftChange} onIdleTimeoutInput={onDaemonIdleInput} />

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
        <UiButton variant="primary" size="sm" onclick={() => coreApi.restartToUpdate()}>Restart to apply update</UiButton>
      {/if}
      {#if coreApi.isDesktop()}
        <UiButton size="sm" onclick={sendTestToast}>Send test notification</UiButton>
      {/if}
    </div>
    {#if downloadProgress}
      <div class="update-progress" role="progressbar" aria-valuenow={progressPct} aria-valuemin={0} aria-valuemax={100}>
        <div class="update-progress-track">
          <div class="update-progress-fill" style={`width:${progressPct}%`}></div>
        </div>
        <div class="update-progress-meta mono muted">
          <span>{progressPct}%</span>
          {#if downloadProgress.total > 0}
            <span>{formatBytesMB(downloadProgress.written)} / {formatBytesMB(downloadProgress.total)}</span>
          {:else}
            <span>{formatBytesMB(downloadProgress.written)}</span>
          {/if}
          {#if downloadProgress.rate > 0}
            <span>{formatBytesMB(downloadProgress.rate)}/s</span>
          {/if}
        </div>
      </div>
    {/if}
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
      {#if updateStatus.signatureFailed}
        <div class="inline-banner err section-note" role="alert">
          <div>
            <strong>Verification failed — do not install this unverified build.</strong>
            <p class="update-recovery-copy">{updateStatus.recoveryHint || 'Verify the SHA-256/SHA-512 checksum against the official release page or download manually.'}</p>
            <UiButton size="sm" variant="ghost" onclick={() => void coreApi.openURL(RELEASES_URL)}>Open official releases</UiButton>
          </div>
        </div>
      {:else if updateStatus.error}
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
    <div class="kv-row"><span class="kv-key">Version</span><span class="kv-val mono">{version}</span></div>
    <div class="kv-row"><span class="kv-key">Platform</span><span class="kv-val mono">{platform}</span></div>
    <div class="kv-row"><span class="kv-key">Runtime</span><span class="kv-val mono">{goVersion}</span></div>
    <div class="kv-row"><span class="kv-key">Config file</span><span class="kv-val mono" title={paths.configFile}>{paths.configFile}</span></div>
    <div class="kv-row"><span class="kv-key">Secrets store</span><UiStatusDot tone={secretsTone} label={secretsStatus} /></div>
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
  .section-note {
    margin: 8px 0 0;
  }
  .update-progress {
    display: flex;
    flex-direction: column;
    gap: 6px;
    margin-top: 10px;
  }
  .update-progress-track {
    width: 100%;
    height: 6px;
    border-radius: var(--radius-sm);
    background: var(--bg-deep);
    border: 1px solid var(--border);
    overflow: hidden;
  }
  .update-progress-fill {
    height: 100%;
    background: var(--accent);
    transition: width 120ms linear;
  }
  .update-progress-meta {
    display: flex;
    gap: 12px;
    font-size: 0.7857rem;
  }
  .update-trust-row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    margin-top: 10px;
  }
  .update-recovery-copy {
    margin: 4px 0 6px;
    font-size: 0.8571rem;
  }
  .update-err {
    color: var(--red);
  }
  .section-actions {
    padding-top: 12px;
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
  .check-row input[type='checkbox'] {
    flex: none;
    accent-color: var(--accent);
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
