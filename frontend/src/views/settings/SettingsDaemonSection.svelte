<script lang="ts">
  import { UiFormField } from '../../components/ui';
  import type { Config } from '../../lib/types';
  import { DEFAULT_DAEMON_CONFIG } from './settingsHelpers';

  interface Props {
    draft: Config;
    idleTimeoutDraft: string;
    idleTimeoutError: string;
    onDraftChange: (next: Config) => void;
    onIdleTimeoutInput: (val: string) => void;
  }

  let { draft, idleTimeoutDraft, idleTimeoutError, onDraftChange, onIdleTimeoutInput }: Props = $props();

  const daemon = $derived({ ...DEFAULT_DAEMON_CONFIG, ...(draft.daemon ?? {}) });

  function patchDaemon(fields: Partial<NonNullable<Config['daemon']>>) {
    onDraftChange({
      ...draft,
      daemon: { ...daemon, ...fields },
    });
  }
</script>

<section class="settings-section">
  <div class="section-head">
    <h2 class="section-title">dev0d background daemon</h2>
  </div>
  <div class="check-list">
    <label class="check-row">
      <span class="check-row-meta">
        <span class="check-row-title">Enable headless dev0d daemon</span>
        <span class="check-row-desc">
          Runs local service supervision over a per-user Named Pipe / Unix socket (no TCP listener).
        </span>
      </span>
      <input
        type="checkbox"
        checked={daemon.enabled}
        onchange={(e) => patchDaemon({ enabled: (e.currentTarget as HTMLInputElement).checked })}
      />
    </label>
    <label class="check-row">
      <span class="check-row-meta">
        <span class="check-row-title">Auto-start dev0d on launch</span>
        <span class="check-row-desc">
          Starts the background daemon automatically when dev0 opens so CLI and UI stay in sync.
        </span>
      </span>
      <input
        type="checkbox"
        checked={daemon.autoStart}
        disabled={!daemon.enabled}
        onchange={(e) => patchDaemon({ autoStart: (e.currentTarget as HTMLInputElement).checked })}
      />
    </label>
  </div>
  <div class="field-block">
    <UiFormField
      label="Idle shutdown timeout (seconds)"
      forId="settings-daemon-idle"
      hint="0 keeps dev0d running until stopped manually. Valid range: 0–86400 seconds."
      error={idleTimeoutError || undefined}
    >
      <input
        id="settings-daemon-idle"
        class="ui-input mono"
        type="text"
        inputmode="numeric"
        aria-invalid={Boolean(idleTimeoutError)}
        value={idleTimeoutDraft}
        oninput={(e) => onIdleTimeoutInput((e.currentTarget as HTMLInputElement).value)}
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
