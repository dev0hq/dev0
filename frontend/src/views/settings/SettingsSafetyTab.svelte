<script lang="ts">
  import { coreApi } from '../../lib/coreApi';
  import { copyText } from '../../lib/ui';
  import type { Config } from '../../lib/types';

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
    const keyPreview =
      keyMaterial.length > 26 ? `${keyMaterial.slice(0, 14)}…${keyMaterial.slice(-8)}` : keyMaterial;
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
        r.host.toLowerCase().includes(q) ||
        r.keyType.toLowerCase().includes(q) ||
        r.comment.toLowerCase().includes(q),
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

<section class="panel">
  <div class="panel-head"><span>Database and Redis safety</span><span class="mono muted">Guardrails</span></div>
  <div class="panel-body form-stack">
    <label class="check-card">
      <input
        type="checkbox"
        checked={draft.safeModeDefault}
        onchange={(e) => patch({ safeModeDefault: (e.currentTarget as HTMLInputElement).checked })}
      />
      <div>
        <strong>Enable Safe Mode by default</strong>
        <div class="hint">
          Blocks unguarded DELETE/UPDATE without WHERE, DROP/TRUNCATE, Redis FLUSHALL/FLUSHDB, and blocking KEYS *.
        </div>
      </div>
    </label>
    <div class="row-2">
      <label class="field">
        <span>Backup retention count (1–100)</span>
        <input
          class="mono"
          type="text"
          inputmode="numeric"
          aria-invalid={Boolean(retentionError)}
          value={retentionDraft}
          oninput={(e) => onRetentionDraftChange((e.currentTarget as HTMLInputElement).value)}
        />
        {#if retentionError}
          <span class="val-err">{retentionError}</span>
        {/if}
      </label>
      <label class="field">
        <span>Automatic backup schedule</span>
        <select
          value={draft.backupSchedule}
          onchange={(e) => patch({ backupSchedule: (e.currentTarget as HTMLSelectElement).value })}
        >
          <option value="off">Off (manual only)</option>
          <option value="hourly">Every hour (local DBs)</option>
          <option value="daily">Daily (local DBs)</option>
        </select>
      </label>
    </div>
    <div>
      <button class="btn btn-danger" type="button" onclick={onPruneBackups}>Prune old backups now</button>
    </div>
  </div>
</section>

<section class="panel">
  <div class="panel-head">
    <span>Encrypted profile sync (AES-256-GCM)</span>
    <span class="mono muted">Move settings, hosts & DBs</span>
  </div>
  <div class="panel-body form-stack">
    <div class="path-picker">
      <input
        type={showPass ? 'text' : 'password'}
        aria-label="Encrypted profile passphrase"
        autocomplete="new-password"
        placeholder="Passphrase (12+ chars export, 6+ legacy import)"
        value={cryptoPass}
        oninput={(e) => onCryptoPassChange((e.currentTarget as HTMLInputElement).value)}
      />
      <button
        class="btn btn-sm"
        type="button"
        aria-pressed={showPass}
        onclick={() => (showPass = !showPass)}
      >
        {showPass ? 'Hide' : 'Show'}
      </button>
      <button
        class="btn btn-sm btn-primary"
        type="button"
        disabled={cryptoPass.length < 12}
        onclick={onExportEncrypted}
      >
        Export encrypted
      </button>
      <button
        class="btn btn-sm"
        type="button"
        disabled={cryptoPass.length < 6 || !cryptoBlob.trim()}
        onclick={onConfirmImport}
      >
        Import encrypted
      </button>
    </div>
    <div class="hint">
      Passphrase length: <strong class="mono">{cryptoPass.length}</strong> characters (minimum 12 for export, 6 for
      legacy import). Passphrase is cleared only after a successful export or import.
    </div>
    <textarea
      class="readonly-area"
      aria-label="Encrypted profile JSON bundle"
      spellcheck="false"
      placeholder="Paste encrypted .dev0profile JSON here to import, or click Export encrypted."
      value={cryptoBlob}
      oninput={(e) => onCryptoBlobChange((e.currentTarget as HTMLTextAreaElement).value)}
    ></textarea>
    {#if cryptoBlob.trim()}
      <div class="actions">
        <button class="btn btn-sm" type="button" onclick={() => void copyBlob()}>Copy bundle</button>
        {#if coreApi.isDesktop()}
          <button class="btn btn-sm" type="button" onclick={() => void saveBlobFile()}>Save file…</button>
        {/if}
        <button class="btn btn-sm" type="button" onclick={() => onCryptoBlobChange('')}>Clear</button>
      </div>
    {/if}
  </div>
</section>

<section class="panel">
  <div class="panel-head">
    <span>Trusted SSH known_hosts</span>
    <div class="actions">
      <button class="btn btn-sm" type="button" onclick={openKnownHostsFolder}>Open folder</button>
      <button class="btn btn-sm" type="button" disabled={knownHostsLoading} onclick={onReloadKnownHosts}>
        Refresh
      </button>
    </div>
  </div>
  <div class="panel-body form-stack">
    <div class="path-picker">
      <input
        type="text"
        aria-label="Filter trusted SSH hosts"
        placeholder="Filter trusted hosts…"
        bind:value={knownFilter}
      />
      {#if knownFilter}
        <button class="btn btn-sm" type="button" onclick={() => (knownFilter = '')}>Clear</button>
      {/if}
    </div>

    {#if knownHostsError}
      <div class="err-banner" role="alert">
        <span>Failed to read known_hosts: {knownHostsError}</span>
        <button class="btn btn-sm" type="button" onclick={onReloadKnownHosts}>Retry</button>
      </div>
    {/if}

    {#if knownHostsLoading}
      <div class="skel-list" aria-label="Loading known_hosts">
        <div class="skel" style="height: 36px;"></div>
        <div class="skel" style="height: 36px;"></div>
      </div>
    {:else if knownRows.length === 0}
      <div class="empty-note">No trusted SSH fingerprints yet.</div>
    {:else if filteredKnownRows.length === 0}
      <div class="empty-note">No matching known_hosts entries.</div>
    {:else}
      <div class="kh-list">
        {#each filteredKnownRows as row (row.raw)}
          <div class="kh-row">
            <div class="kh-meta">
              <div class="kh-top">
                <strong class="mono">{row.host}</strong>
                {#if row.keyType}
                  <span class="badge off">{row.keyType}</span>
                {/if}
              </div>
              <div class="mono muted kh-key" title={row.raw}>
                {row.keyPreview}{row.comment ? ` · ${row.comment}` : ''}
              </div>
            </div>
            <div class="actions">
              <button class="btn btn-sm" type="button" onclick={() => void copyKnownHost(row)}>Copy</button>
              <button
                class="btn btn-sm btn-danger"
                type="button"
                onclick={() => onRevokeKnownHost(row.raw, row.host)}
              >
                Revoke
              </button>
            </div>
          </div>
        {/each}
      </div>
    {/if}
  </div>
</section>

<style>
  .form-stack {
    display: flex;
    flex-direction: column;
    gap: var(--control-gap);
  }
  .row-2 {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: var(--control-gap);
  }
  .field {
    display: flex;
    flex-direction: column;
    gap: 6px;
    font-size: 14px;
    min-width: 0;
  }
  .field span {
    color: var(--text-2);
    font-size: 13px;
  }
  input[type='text'],
  input[type='password'],
  select,
  textarea {
    padding: 8px 10px;
    border-radius: 5px;
    border: 1px solid var(--border-strong);
    background: var(--bg-deep);
    color: var(--text);
    font-size: 14px;
    min-width: 0;
  }
  input.mono {
    font-family: var(--font-mono);
    font-size: 13px;
  }
  .val-err {
    font-size: 12px;
    color: var(--red);
  }
  .err-banner {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 8px 10px;
    border-radius: 5px;
    background: var(--red-bg);
    border: 1px solid var(--red-border);
    color: var(--red);
    font-size: 12px;
  }
  .check-card {
    display: flex;
    align-items: flex-start;
    gap: 12px;
    padding: var(--panel-pad);
    border: 1px solid var(--border);
    border-radius: 5px;
    background: var(--bg-ctx);
    cursor: pointer;
  }
  .hint {
    font-size: 12px;
    color: var(--muted);
    margin-top: 2px;
    line-height: 1.4;
  }
  .path-picker {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    align-items: center;
  }
  .path-picker input {
    flex: 1;
    min-width: 180px;
  }
  .readonly-area {
    width: 100%;
    min-height: 120px;
    padding: 10px 12px;
    background: var(--bg-deep);
    color: var(--term-text);
    font-family: var(--font-mono);
    font-size: 12px;
    border: 1px solid var(--border);
    border-radius: 5px;
    resize: vertical;
  }
  .skel-list {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .empty-note {
    padding: var(--panel-pad);
    border: 1px dashed var(--border-strong);
    border-radius: 5px;
    color: var(--muted);
    font-size: 13px;
  }
  .kh-list {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .kh-row {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 10px;
    padding: var(--list-row-pad);
    border: 1px solid var(--border);
    border-radius: 5px;
    background: var(--bg-ctx);
    flex-wrap: wrap;
  }
  .kh-meta {
    min-width: 0;
    flex: 1;
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .kh-top {
    display: flex;
    align-items: center;
    gap: 6px;
    flex-wrap: wrap;
  }
  .kh-key {
    font-size: 12px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  @media (max-width: 980px) {
    .row-2 {
      grid-template-columns: 1fr;
    }
  }
</style>
