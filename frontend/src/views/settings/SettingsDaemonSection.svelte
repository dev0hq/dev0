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
  const daemonDataPlane = $derived(Boolean((daemon as Record<string, unknown>).ownDataPlane));

  function patchDaemon(fields: Partial<NonNullable<Config['daemon']>> & { ownDataPlane?: boolean }) {
    onDraftChange({
      ...draft,
      daemon: { ...daemon, ...fields } as Config['daemon'],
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
    <label class="check-row">
      <span class="check-row-meta">
        <span class="check-row-title">Own local reverse proxy in dev0d</span>
        <span class="check-row-desc">
          Keeps the native Go reverse proxy supervised by dev0d across GUI restarts (IPC v10 <code>proxy.*</code>).
        </span>
      </span>
      <input
        type="checkbox"
        checked={daemon.ownProxy}
        disabled={!daemon.enabled}
        onchange={(e) => patchDaemon({ ownProxy: (e.currentTarget as HTMLInputElement).checked })}
      />
    </label>
    <label class="check-row">
      <span class="check-row-meta">
        <span class="check-row-title">Own SSH &amp; devbox tunnels in dev0d</span>
        <span class="check-row-desc">
          Keeps loopback-only port-forward tunnels active when the desktop window closes (IPC v10 <code>
            tunnel.*
          </code>).
        </span>
      </span>
      <input
        type="checkbox"
        checked={daemon.ownTunnels}
        disabled={!daemon.enabled}
        onchange={(e) => patchDaemon({ ownTunnels: (e.currentTarget as HTMLInputElement).checked })}
      />
    </label>
    <label class="check-row">
      <span class="check-row-meta">
        <span class="check-row-title">Own scheduled jobs in dev0d</span>
        <span class="check-row-desc">
          Runs local cron and DB backup jobs inside the headless daemon with overlap locks (IPC v10 <code>
            jobs.*
          </code>).
        </span>
      </span>
      <input
        type="checkbox"
        checked={daemon.ownScheduler}
        disabled={!daemon.enabled}
        onchange={(e) => patchDaemon({ ownScheduler: (e.currentTarget as HTMLInputElement).checked })}
      />
    </label>
    <label class="check-row">
      <span class="check-row-meta">
        <span class="check-row-title">Own detachable PTY sessions in dev0d</span>
        <span class="check-row-desc">
          Hosts persistent terminal sessions in dev0d <code>pty_mux</code> so tabs survive GUI restarts (IPC v10
          <code>pty.*</code>).
        </span>
      </span>
      <input
        type="checkbox"
        checked={daemon.ownPTY}
        disabled={!daemon.enabled}
        onchange={(e) => patchDaemon({ ownPTY: (e.currentTarget as HTMLInputElement).checked })}
      />
    </label>
    <label class="check-row">
      <span class="check-row-meta">
        <span class="check-row-title">Own MCP Hub v4 in dev0d</span>
        <span class="check-row-desc">
          Runs the Streamable HTTP MCP Hub inside dev0d; mutating calls fail closed when no GUI approver is attached
          (IPC v10 <code>mcp.*</code>).
        </span>
      </span>
      <input
        type="checkbox"
        checked={daemon.ownMCP}
        disabled={!daemon.enabled}
        onchange={(e) => patchDaemon({ ownMCP: (e.currentTarget as HTMLInputElement).checked })}
      />
    </label>
    <label class="check-row">
      <span class="check-row-meta">
        <span class="check-row-title">Host shared data plane in dev0d (opt-in)</span>
        <span class="check-row-desc">
          Shares warm DB/Redis pools, pinned transactions, and live streams across GUI windows, CLI, and MCP via
          <code>DBPoolBroker</code> v3 (IPC v10 <code>db.pool.*</code>).
        </span>
      </span>
      <input
        type="checkbox"
        checked={daemonDataPlane}
        disabled={!daemon.enabled}
        onchange={(e) => patchDaemon({ ownDataPlane: (e.currentTarget as HTMLInputElement).checked })}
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
