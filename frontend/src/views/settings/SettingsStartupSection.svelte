<script lang="ts">
  import { UiFormField } from '../../components/ui';
  import type { Config } from '../../lib/types';

  interface Props {
    draft: Config;
    osAutostart: boolean | null;
    onPatchDraft: <K extends keyof Config>(key: K, value: Config[K]) => void;
  }

  let { draft, osAutostart, onPatchDraft }: Props = $props();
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
        onchange={(e) => onPatchDraft('minimizeToTray', (e.currentTarget as HTMLInputElement).checked)}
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
        onchange={(e) => onPatchDraft('launchAtStartup', (e.currentTarget as HTMLInputElement).checked)}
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
        onchange={(e) => onPatchDraft('startMinimized', (e.currentTarget as HTMLInputElement).checked)}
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
        onchange={(e) => onPatchDraft('autoStartServices', (e.currentTarget as HTMLInputElement).checked)}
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
        onchange={(e) => onPatchDraft('notificationsEnabled', (e.currentTarget as HTMLInputElement).checked)}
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
        onchange={(e) => onPatchDraft('autoCheckUpdates', (e.currentTarget as HTMLInputElement).checked)}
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
        oninput={(e) => onPatchDraft('globalHotkey', (e.currentTarget as HTMLInputElement).value)}
      />
    </UiFormField>
  </div>
</section>

<style>
  .settings-section {
    display: flex;
    flex-direction: column;
    min-width: 0;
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
</style>
