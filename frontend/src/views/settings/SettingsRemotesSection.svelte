<script lang="ts">
  import { UiFormField } from '../../components/ui';
  import type { Config } from '../../lib/types';

  interface Props {
    draft: Config;
    remotesTimeoutDraft: string;
    remotesTimeoutError: string;
    onRemotesTimeoutInput: (val: string) => void;
    onAllowAutoTunnelChange: (enabled: boolean) => void;
  }

  let { draft, remotesTimeoutDraft, remotesTimeoutError, onRemotesTimeoutInput, onAllowAutoTunnelChange }: Props =
    $props();

  const allowAutoTunnel = $derived(Boolean(draft.remotes?.allowAutoTunnel));
</script>

<section class="settings-section">
  <div class="section-head">
    <h2 class="section-title">Remote devboxes</h2>
  </div>
  <div class="section-body form-stack">
    <div class="form-grid-2">
      <UiFormField
        label="Default SSH timeout (seconds)"
        forId="settings-remotes-timeout"
        hint="Connection and command timeout for remote devbox actions (5–600 s)."
        error={remotesTimeoutError || undefined}
      >
        <input
          id="settings-remotes-timeout"
          class="ui-input mono"
          type="text"
          inputmode="numeric"
          aria-invalid={Boolean(remotesTimeoutError)}
          value={remotesTimeoutDraft}
          oninput={(e) => onRemotesTimeoutInput((e.currentTarget as HTMLInputElement).value)}
        />
      </UiFormField>
    </div>
    <div class="check-list">
      <label class="check-row">
        <span class="check-row-meta">
          <span class="check-row-title">Allow automatic loopback tunnels on trusted devboxes</span>
          <span class="check-row-desc">
            Opt-in permission for non-production workspaces to open declared loopback forwards automatically. Production
            devboxes always require explicit confirmation.
          </span>
        </span>
        <input
          type="checkbox"
          checked={allowAutoTunnel}
          onchange={(e) => onAllowAutoTunnelChange((e.currentTarget as HTMLInputElement).checked)}
        />
      </label>
    </div>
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
  .form-stack {
    display: flex;
    flex-direction: column;
    gap: 14px;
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
