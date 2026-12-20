<script lang="ts" module>
  export interface NodeVersion {
    version: string;
    dir: string;
    nodeExe: string;
    npmExe?: string;
    source: string;
    active: boolean;
  }

  export interface ComposerStatus {
    installed: boolean;
    path?: string;
    pharPath?: string;
    version?: string;
    source?: string;
    shaVerified?: boolean;
    sha256?: string;
  }
</script>

<script lang="ts">
  import { UiButton, UiEmptyState, UiFormField, UiStatusDot } from '../../components/ui';

  interface Props {
    nodeVersions: NodeVersion[];
    composerStatus: ComposerStatus | null;
    loading?: boolean;
    busy?: string;
    error?: string;
    onRefresh: () => void;
    onInstallComposer: (expectedSHA256: string) => void;
  }

  let {
    nodeVersions,
    composerStatus,
    loading = false,
    busy = '',
    error = '',
    onRefresh,
    onInstallComposer,
  }: Props = $props();

  let composerSHA = $state('');

  const shaValid = $derived(/^[0-9a-fA-F]{64}$/.test(composerSHA.trim()));
  const controlsDisabled = $derived(loading || busy !== '');
</script>

<div class="rt-panel stack">
  {#if error}
    <div class="inline-banner err" role="alert">{error}</div>
  {/if}

  <section class="rt-section">
    <div class="rt-head">
      <div class="row-gap">
        <span class="rt-title">Node.js runtimes</span>
        <span class="rt-count mono muted">{nodeVersions.length}</span>
      </div>
      <UiButton size="sm" icon="refresh" {loading} disabled={controlsDisabled} onclick={onRefresh}>Rescan</UiButton>
    </div>

    {#if nodeVersions.length === 0}
      <UiEmptyState
        title="No Node.js installations detected"
        description="Install Node.js via nvm-windows, fnm, Volta, or place a runtime under runtimes/node/."
        icon="cpu"
        centered={true}
      />
    {:else}
      <div class="rt-table-wrap">
        <table class="rt-table">
          <thead>
            <tr>
              <th>Version</th>
              <th>Source</th>
              <th>Path</th>
            </tr>
          </thead>
          <tbody>
            {#each nodeVersions as nv (nv.dir)}
              <tr>
                <td>
                  <UiStatusDot
                    tone={nv.active ? 'ok' : 'idle'}
                    label="v{nv.version}"
                    mono={true}
                    title={nv.active ? 'Active on PATH' : 'Installed'}
                  />
                </td>
                <td>
                  <span class="rt-source mono">{nv.source}</span>
                </td>
                <td class="mono muted truncate rt-path" title={nv.nodeExe}>{nv.nodeExe}</td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    {/if}
  </section>

  <section class="rt-section">
    <div class="rt-head">
      <div class="row-gap">
        <span class="rt-title">Composer PHAR</span>
        {#if composerStatus?.installed}
          <UiStatusDot
            tone="ok"
            label={composerStatus.version ? `v${composerStatus.version}` : 'Installed'}
            mono={true}
          />
        {:else}
          <UiStatusDot tone="off" label="Not installed" />
        {/if}
      </div>
      {#if composerStatus?.source}
        <span class="rt-source mono">{composerStatus.source}</span>
      {/if}
    </div>

    {#if composerStatus?.installed && composerStatus.path}
      <div class="rt-meta">
        <span class="muted">Binary</span>
        <span class="mono truncate" title={composerStatus.path}>{composerStatus.path}</span>
        {#if composerStatus.sha256}
          <span class="muted">SHA-256</span>
          <span class="mono truncate" title={composerStatus.sha256}>
            {composerStatus.sha256.slice(0, 16)}…{composerStatus.shaVerified ? ' (verified)' : ''}
          </span>
        {/if}
      </div>
    {/if}

    <form
      class="rt-form"
      onsubmit={(e) => {
        e.preventDefault();
        if (!controlsDisabled && shaValid) {
          onInstallComposer(composerSHA.trim());
        }
      }}
    >
      <UiFormField
        label="Install or update Composer PHAR (expected SHA-256)"
        forId="composer-sha-input"
        required
        hint="Downloads over HTTPS from getcomposer.org and verifies SHA-256 before committing."
        error={composerSHA.trim() && !shaValid ? 'Enter a valid 64-character hex SHA-256 checksum.' : undefined}
      >
        <div class="rt-input-row">
          <input
            id="composer-sha-input"
            class="ui-input mono"
            type="text"
            placeholder="64-char hex checksum"
            disabled={controlsDisabled}
            bind:value={composerSHA}
          />
          <UiButton
            variant="primary"
            size="sm"
            type="submit"
            icon="download"
            loading={busy === 'composer'}
            disabled={controlsDisabled || !shaValid}
          >
            {busy === 'composer' ? 'Installing…' : 'Install'}
          </UiButton>
        </div>
      </UiFormField>
    </form>
  </section>
</div>

<style>
  .rt-panel {
    gap: 16px;
    min-width: 0;
  }
  .rt-section {
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    background: var(--bg-ctx);
    overflow: hidden;
    min-width: 0;
  }
  .rt-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    padding: 10px 12px;
    border-bottom: 1px solid var(--border);
    background: var(--surface-1);
  }
  .rt-title {
    font-size: 0.9286rem;
    font-weight: 600;
    color: var(--text);
  }
  .rt-count {
    font-size: 0.7857rem;
  }
  .rt-source {
    font-size: 0.7857rem;
    color: var(--text-2);
    padding: 2px 6px;
    border: 1px solid var(--border);
    border-radius: var(--radius-xs);
    background: var(--bg);
  }
  .rt-table-wrap {
    max-height: 220px;
    overflow: auto;
  }
  .rt-table {
    width: 100%;
    border-collapse: collapse;
    font-size: 0.8571rem;
  }
  .rt-table th,
  .rt-table td {
    padding: 8px 12px;
    text-align: left;
    border-bottom: 1px solid var(--border);
  }
  .rt-table th {
    font-size: 0.7857rem;
    font-weight: 600;
    color: var(--muted);
    text-transform: uppercase;
    letter-spacing: 0.05em;
    background: var(--bg);
  }
  .rt-table tbody tr:last-child td {
    border-bottom: none;
  }
  .rt-path {
    max-width: 280px;
  }
  .rt-meta {
    display: grid;
    grid-template-columns: 72px minmax(0, 1fr);
    gap: 6px 10px;
    padding: 10px 12px;
    border-bottom: 1px solid var(--border);
    font-size: 0.8571rem;
  }
  .rt-form {
    padding: 12px;
  }
  .rt-input-row {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
  }
  .rt-input-row input {
    flex: 1;
    min-width: 0;
    height: var(--input-h-sm);
    font-size: 0.8571rem;
  }
</style>
