<script lang="ts">
  import { UiButton } from '../../components/ui';
  import { coreApi } from '../../lib/coreApi';
  import { copyText } from '../../lib/ui';

  interface KnownHostRow {
    raw: string;
    host: string;
    keyType: string;
    keyPreview: string;
    comment: string;
    isComment: boolean;
  }

  interface Props {
    knownHostsText: string;
    knownHostsLoading?: boolean;
    knownHostsError?: string;
    onReloadKnownHosts: () => void;
    onRevokeKnownHost: (rawLine: string, hostLabel: string) => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let {
    knownHostsText,
    knownHostsLoading = false,
    knownHostsError = '',
    onReloadKnownHosts,
    onRevokeKnownHost,
    onLog,
  }: Props = $props();

  let knownFilter = $state('');

  function parseKnownHostLine(raw: string): KnownHostRow {
    const trimmed = raw.trim();
    if (trimmed.startsWith('#')) {
      return { raw: trimmed, host: '', keyType: '', keyPreview: '', comment: trimmed, isComment: true };
    }
    const parts = trimmed.split(/\s+/);
    const host = parts[0] ?? trimmed;
    const keyType = parts[1] ?? '';
    const keyMaterial = parts[2] ?? '';
    const comment = parts.slice(3).join(' ');
    const keyPreview = keyMaterial.length > 26 ? `${keyMaterial.slice(0, 14)}…${keyMaterial.slice(-8)}` : keyMaterial;
    return { raw: trimmed, host, keyType, keyPreview, comment, isComment: false };
  }

  const knownRows = $derived.by(() => {
    const lines = knownHostsText
      .replace(/\r\n/g, '\n')
      .split('\n')
      .map((l) => l.trim())
      .filter(Boolean);
    return lines.map(parseKnownHostLine).filter((r) => !r.isComment);
  });

  const filteredKnownRows = $derived.by(() => {
    const q = knownFilter.trim().toLowerCase();
    if (!q) return knownRows;
    return knownRows.filter(
      (r) =>
        r.host.toLowerCase().includes(q) || r.keyType.toLowerCase().includes(q) || r.comment.toLowerCase().includes(q),
    );
  });

  async function copyKnownHost(row: KnownHostRow) {
    const ok = await copyText(row.raw);
    onLog('ssh', ok ? 'ok' : 'warn', ok ? `Copied known_hosts entry for ${row.host}` : 'Clipboard write failed.');
  }

  function openKnownHostsFolder() {
    coreApi.openPath('base').catch((err) => onLog('ssh', 'err', String(err)));
  }
</script>

<section class="settings-section">
  <div class="section-head">
    <h2 class="section-title">Trusted SSH hosts</h2>
    <div class="row-gap-sm">
      <UiButton
        variant="icon"
        size="sm"
        icon="external"
        title="Open known_hosts folder"
        ariaLabel="Open known_hosts folder"
        onclick={openKnownHostsFolder}
      />
      <UiButton
        variant="icon"
        size="sm"
        icon="refresh"
        disabled={knownHostsLoading}
        title="Refresh known_hosts"
        ariaLabel="Refresh known_hosts"
        onclick={onReloadKnownHosts}
      />
    </div>
  </div>
  <div class="section-body form-stack">
    <div class="path-picker">
      <input
        class="ui-input flex-1"
        type="text"
        aria-label="Filter trusted SSH hosts"
        placeholder="Filter trusted hosts…"
        bind:value={knownFilter}
      />
      {#if knownFilter}
        <UiButton size="sm" variant="ghost" onclick={() => (knownFilter = '')}>Clear</UiButton>
      {/if}
    </div>

    {#if knownHostsError}
      <div class="inline-banner err" role="alert">
        <span>Failed to read known_hosts: {knownHostsError}</span>
        <UiButton size="sm" onclick={onReloadKnownHosts}>Retry</UiButton>
      </div>
    {/if}

    {#if knownHostsLoading}
      <div class="stack-sm" aria-label="Loading known_hosts">
        <div class="skel skel-row"></div>
        <div class="skel skel-row"></div>
      </div>
    {:else if knownRows.length === 0}
      <p class="form-hint">No trusted SSH host keys recorded yet.</p>
    {:else if filteredKnownRows.length === 0}
      <p class="form-hint">No matching host key entries.</p>
    {:else}
      <div class="hairline-list">
        {#each filteredKnownRows as row (row.raw)}
          <div class="list-row kh-row">
            <div class="list-row-main">
              <div class="row-wrap">
                <span class="list-row-title mono">{row.host}</span>
                {#if row.keyType}
                  <span class="mono muted key-type">{row.keyType}</span>
                {/if}
              </div>
              <span class="list-row-sub mono" title={row.raw}>
                {row.keyPreview}{row.comment ? ` · ${row.comment}` : ''}
              </span>
            </div>
            <div class="row-hover-actions">
              <UiButton
                variant="icon"
                size="sm"
                icon="copy"
                title="Copy host key line"
                ariaLabel="Copy key for {row.host}"
                onclick={() => void copyKnownHost(row)}
              />
              <UiButton
                variant="icon"
                size="sm"
                icon="trash"
                title="Revoke host key"
                ariaLabel="Revoke key for {row.host}"
                className="danger"
                onclick={() => onRevokeKnownHost(row.raw, row.host)}
              />
            </div>
          </div>
        {/each}
      </div>
    {/if}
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
  .path-picker {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    align-items: center;
  }
  .path-picker input {
    min-width: 180px;
  }
  .skel-row {
    height: 40px;
  }
  .hairline-list {
    display: flex;
    flex-direction: column;
    border-top: 1px solid var(--border);
  }
  .kh-row {
    padding-left: 0;
    padding-right: 0;
  }
  .key-type {
    font-size: 0.7857rem;
  }
</style>
