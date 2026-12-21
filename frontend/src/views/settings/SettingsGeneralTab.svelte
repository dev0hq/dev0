<script lang="ts">
  import { onMount } from 'svelte';
  import { UiButton, UiFormField, UiStatusDot } from '../../components/ui';
  import { coreApi } from '../../lib/coreApi';
  import { cachedFetch, setCached } from '../../lib/ttlCache';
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
  let checkingUpdates = $state(false);
  let installingUpdate = $state(false);

  const secretsTone = $derived(getSecretsTone(secretsStatus));
  const updateTone = $derived(getUpdateTone(updateStatus));
  const updateStateLabel = $derived(getUpdateStateLabel(updateStatus));

  function patchDraft<K extends keyof Config>(key: K, value: Config[K]) {
    onDraftChange({ ...draft, [key]: value });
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
      onLog('notify', 'ok', 'Sent test OS notification');
    } catch (err) {
      onLog('notify', 'warn', String(err));
    }
  }

  onMount(() => {
    void cachedFetch('settings:updateStatus', 60_000, () => coreApi.getUpdateStatus())
      .then((st) => (updateStatus = st))
      .catch(() => (updateStatus = null));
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
        <span class="check-row-desc">
          Keeps local services running in the notification area. Right-click the tray icon to exit.
        </span>
      </span>
      <input
        type="checkbox"
        checked={draft.minimizeToTray}
        onchange={(e) => patchDraft('minimizeToTray', (e.currentTarget as HTMLInputElement).checked)}
      />
    </label>
    <label class="check-row">
      <span class="check-row-meta">
        <span class="check-row-title">Start dev0 at OS sign-in</span>
        <span class="check-row-desc">
          Starts automatically when you sign in.{osAutostart === null
            ? ''
            : osAutostart
              ? ' Currently enabled.'
              : ' Currently disabled.'}
        </span>
      </span>
      <input
        type="checkbox"
        checked={draft.launchAtStartup}
        onchange={(e) => patchDraft('launchAtStartup', (e.currentTarget as HTMLInputElement).checked)}
      />
    </label>
    <label class="check-row">
      <span class="check-row-meta">
        <span class="check-row-title">Start minimized to tray</span>
        <span class="check-row-desc">Launch quietly into the system tray without opening the main window.</span>
      </span>
      <input
        type="checkbox"
        checked={draft.startMinimized}
        onchange={(e) => patchDraft('startMinimized', (e.currentTarget as HTMLInputElement).checked)}
      />
    </label>
    <label class="check-row">
      <span class="check-row-meta">
        <span class="check-row-title">Auto-start local services on launch</span>
        <span class="check-row-desc">
          Starts enabled services with detected binaries and free ports immediately at startup.
        </span>
      </span>
      <input
        type="checkbox"
        checked={draft.autoStartServices}
        onchange={(e) => patchDraft('autoStartServices', (e.currentTarget as HTMLInputElement).checked)}
      />
    </label>
    <label class="check-row">
      <span class="check-row-meta">
        <span class="check-row-title">Native OS notifications</span>
        <span class="check-row-desc">
          Alerts on service errors, share tunnels, SQL imports, backups, and updates when unfocused.
        </span>
      </span>
      <input
        type="checkbox"
        checked={draft.notificationsEnabled}
        onchange={(e) => patchDraft('notificationsEnabled', (e.currentTarget as HTMLInputElement).checked)}
      />
    </label>
    <label class="check-row">
      <span class="check-row-meta">
        <span class="check-row-title">Check for updates on launch</span>
        <span class="check-row-desc">Checks GitHub Releases for new versions and verifies downloaded updates.</span>
      </span>
      <input
        type="checkbox"
        checked={draft.autoCheckUpdates}
        onchange={(e) => patchDraft('autoCheckUpdates', (e.currentTarget as HTMLInputElement).checked)}
      />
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
        value={draft.globalHotkey}
        oninput={(e) => patchDraft('globalHotkey', (e.currentTarget as HTMLInputElement).value)}
      />
    </UiFormField>
  </div>
</section>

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
    <div class="row-wrap">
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
