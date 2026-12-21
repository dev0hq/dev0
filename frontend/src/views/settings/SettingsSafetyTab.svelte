<script lang="ts">
  import { UiButton, UiFormField, UiSelect, type UiSelectItem } from '../../components/ui';
  import { coreApi } from '../../lib/coreApi';
  import { copyText } from '../../lib/ui';
  import type { Config } from '../../lib/types';
  import SettingsMcpHubModal from './SettingsMcpHubModal.svelte';

  interface KnownHostRow {
    raw: string;
    host: string;
    keyType: string;
    keyPreview: string;
    comment: string;
    isComment: boolean;
  }

  interface Props {
    draft: Config;
    retentionDraft: string;
    retentionError?: string;
    cryptoPass: string;
    cryptoBlob: string;
    knownHostsText: string;
    knownHostsLoading?: boolean;
    knownHostsError?: string;
    onDraftChange: (next: Config) => void;
    onRetentionDraftChange: (v: string) => void;
    onPruneBackups: () => void;
    onCryptoPassChange: (v: string) => void;
    onCryptoBlobChange: (v: string) => void;
    onExportEncrypted: () => void;
    onConfirmImport: () => void;
    onReloadKnownHosts: () => void;
    onRevokeKnownHost: (rawLine: string, hostLabel: string) => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  const BACKUP_SCHEDULE_ITEMS: UiSelectItem[] = [
    { value: 'off', label: 'Off (manual only)' },
    { value: 'hourly', label: 'Every hour (local DBs)' },
    { value: 'daily', label: 'Daily (local DBs)' },
  ];

  let {
    draft,
    retentionDraft,
    retentionError = '',
    cryptoPass,
    cryptoBlob,
    knownHostsText,
    knownHostsLoading = false,
    knownHostsError = '',
    onDraftChange,
    onRetentionDraftChange,
    onPruneBackups,
    onCryptoPassChange,
    onCryptoBlobChange,
    onExportEncrypted,
    onConfirmImport,
    onReloadKnownHosts,
    onRevokeKnownHost,
    onLog,
  }: Props = $props();

  let showPass = $state(false);
  let knownFilter = $state('');
  let mcpHubOpen = $state(false);

  function patch(fields: Partial<Config>) {
    onDraftChange({ ...draft, ...fields });
  }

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

  async function copyBlob() {
    if (!cryptoBlob) return;
    const ok = await copyText(cryptoBlob);
    onLog('profile', ok ? 'ok' : 'warn', ok ? 'Copied encrypted profile bundle.' : 'Clipboard write failed.');
  }

  async function saveBlobFile() {
    if (!cryptoBlob) return;
    try {
      const saved = await coreApi.saveFileWithDialog(
        'Save encrypted profile bundle',
        'dev0-profile.dev0profile',
        'dev0 Encrypted Profile',
        '*.dev0profile;*.json',
        cryptoBlob,
      );
      if (saved) onLog('profile', 'ok', `Saved encrypted bundle to ${saved}`);
    } catch (err) {
      onLog('profile', 'err', String(err));
    }
  }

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
    <h2 class="section-title">Database and Redis safety</h2>
  </div>
  <div class="check-list">
    <label class="check-row">
      <span class="check-row-meta">
        <span class="check-row-title">Enable Safe Mode by default</span>
        <span class="check-row-desc">
          Blocks unguarded DELETE/UPDATE without WHERE, DROP/TRUNCATE, Redis FLUSHALL/FLUSHDB, and blocking KEYS *.
        </span>
      </span>
      <input
        type="checkbox"
        checked={draft.safeModeDefault}
        onchange={(e) => patch({ safeModeDefault: (e.currentTarget as HTMLInputElement).checked })}
      />
    </label>
  </div>
  <div class="section-body form-stack">
    <div class="form-grid-2">
      <UiFormField
        label="Backup retention count (1–100)"
        forId="settings-retention"
        error={retentionError || undefined}
      >
        <input
          id="settings-retention"
          class="ui-input mono"
          type="text"
          inputmode="numeric"
          aria-invalid={Boolean(retentionError)}
          value={retentionDraft}
          oninput={(e) => onRetentionDraftChange((e.currentTarget as HTMLInputElement).value)}
        />
      </UiFormField>
      <UiFormField label="Automatic backup schedule" forId="settings-backup-schedule">
        <UiSelect
          id="settings-backup-schedule"
          items={BACKUP_SCHEDULE_ITEMS}
          value={draft.backupSchedule ?? 'off'}
          fullWidth
          onValueChange={(v) => patch({ backupSchedule: v })}
        />
      </UiFormField>
    </div>
    <div class="row-wrap">
      <UiButton variant="danger" size="sm" icon="trash" onclick={onPruneBackups}>Prune old backups now</UiButton>
    </div>
  </div>
</section>

<section class="settings-section">
  <div class="section-head">
    <h2 class="section-title">Logs & Local MCP Bridge</h2>
  </div>
  <div class="check-list">
    <label class="check-row">
      <span class="check-row-meta">
        <span class="check-row-title">Enable opt-in local read-first MCP bridge</span>
        <span class="check-row-desc">
          Allows <code>dev0.exe --mcp</code> over stdio. Disabled by default; exposes strictly read-only, Safe-Mode-enforced
          tools with zero telemetry.
        </span>
      </span>
      <input
        type="checkbox"
        checked={Boolean(draft.mcpEnabled)}
        onchange={(e) => patch({ mcpEnabled: (e.currentTarget as HTMLInputElement).checked })}
      />
    </label>
  </div>
  <div class="section-body form-stack">
    <div class="row-wrap">
      <UiButton size="sm" icon="plug" onclick={() => (mcpHubOpen = true)}>Open MCP Hub…</UiButton>
      <span class="form-hint">Loopback HTTP server, live write approvals, and audit log.</span>
    </div>
    <div class="form-grid-2">
      <UiFormField label="Log rotate max size (MB)" forId="settings-log-max-mb">
        <input
          id="settings-log-max-mb"
          class="ui-input mono"
          type="number"
          min="1"
          max="512"
          value={draft.logRotateMaxMb ?? 10}
          oninput={(e) => {
            const n = Number((e.currentTarget as HTMLInputElement).value);
            if (Number.isFinite(n) && n >= 1 && n <= 512) patch({ logRotateMaxMb: Math.round(n) });
          }}
        />
      </UiFormField>
      <UiFormField label="Rotated log backups kept" forId="settings-log-keep">
        <input
          id="settings-log-keep"
          class="ui-input mono"
          type="number"
          min="1"
          max="20"
          value={draft.logRotateKeep ?? 3}
          oninput={(e) => {
            const n = Number((e.currentTarget as HTMLInputElement).value);
            if (Number.isFinite(n) && n >= 1 && n <= 20) patch({ logRotateKeep: Math.round(n) });
          }}
        />
      </UiFormField>
    </div>
  </div>
</section>

<section class="settings-section">
  <div class="section-head">
    <h2 class="section-title">Encrypted profile sync</h2>
  </div>
  <div class="section-body form-stack">
    <div class="path-picker">
      <input
        class="ui-input flex-1"
        type={showPass ? 'text' : 'password'}
        aria-label="Encrypted profile passphrase"
        autocomplete="new-password"
        placeholder="Passphrase (12+ characters required)"
        value={cryptoPass}
        oninput={(e) => onCryptoPassChange((e.currentTarget as HTMLInputElement).value)}
      />
      <UiButton size="sm" ariaPressed={showPass} onclick={() => (showPass = !showPass)}>
        {showPass ? 'Hide' : 'Show'}
      </UiButton>
      <UiButton size="sm" icon="upload" disabled={cryptoPass.length < 12} onclick={onExportEncrypted}>
        Export encrypted
      </UiButton>
      <UiButton
        size="sm"
        icon="download"
        disabled={cryptoPass.length < 12 || !cryptoBlob.trim()}
        onclick={onConfirmImport}
      >
        Import encrypted
      </UiButton>
    </div>
    <p class="form-hint">
      Length: <span class="mono">{cryptoPass.length}</span> characters (minimum 12). Cleared automatically after a successful
      export or import.
    </p>
    <textarea
      class="ui-textarea mono w-full blob-area"
      aria-label="Encrypted profile JSON bundle"
      spellcheck="false"
      placeholder="Paste encrypted .dev0profile JSON here to import, or click Export encrypted."
      value={cryptoBlob}
      oninput={(e) => onCryptoBlobChange((e.currentTarget as HTMLTextAreaElement).value)}></textarea>
    {#if cryptoBlob.trim()}
      <div class="row-wrap">
        <UiButton size="sm" icon="copy" onclick={() => void copyBlob()}>Copy bundle</UiButton>
        {#if coreApi.isDesktop()}
          <UiButton size="sm" icon="save" onclick={() => void saveBlobFile()}>Save file…</UiButton>
        {/if}
        <UiButton size="sm" variant="ghost" onclick={() => onCryptoBlobChange('')}>Clear</UiButton>
      </div>
    {/if}
  </div>
</section>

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

<SettingsMcpHubModal
  open={mcpHubOpen}
  mcpEnabled={Boolean(draft.mcpEnabled)}
  onClose={() => (mcpHubOpen = false)}
  {onLog}
/>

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
  .path-picker {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    align-items: center;
  }
  .path-picker input {
    min-width: 180px;
  }
  .blob-area {
    min-height: 120px;
    resize: vertical;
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
