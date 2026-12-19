<script lang="ts">
  import type { Config } from '../../lib/types';

  interface Props {
    draft: Config;
    cryptoPass: string;
    cryptoBlob: string;
    knownHostsText: string;
    onDraftChange: (next: Config) => void;
    onPruneBackups: () => void;
    onCryptoPassChange: (v: string) => void;
    onCryptoBlobChange: (v: string) => void;
    onExportEncrypted: () => void;
    onConfirmImport: () => void;
  }

  let {
    draft,
    cryptoPass,
    cryptoBlob,
    knownHostsText,
    onDraftChange,
    onPruneBackups,
    onCryptoPassChange,
    onCryptoBlobChange,
    onExportEncrypted,
    onConfirmImport,
  }: Props = $props();

  function patch(fields: Partial<Config>) {
    onDraftChange({ ...draft, ...fields });
  }
</script>

<section class="panel">
  <div class="panel-head"><span>Database and Redis safety</span><span class="mono muted">Guardrails</span></div>
  <div class="panel-body form-stack">
    <label class="check-card">
      <input type="checkbox" checked={draft.safeModeDefault} onchange={(e) => patch({ safeModeDefault: (e.currentTarget as HTMLInputElement).checked })} />
      <div>
        <strong>Enable Safe Mode by default</strong>
        <div class="hint">Blocks unguarded DELETE/UPDATE without WHERE, DROP/TRUNCATE, Redis FLUSHALL/FLUSHDB, and blocking KEYS *.</div>
      </div>
    </label>
    <div class="row-2">
      <label class="field">
        <span>Backup retention count</span>
        <input type="number" min="1" max="100" value={draft.backupRetention} oninput={(e) => patch({ backupRetention: Number((e.currentTarget as HTMLInputElement).value) || 10 })} />
      </label>
      <label class="field">
        <span>Automatic backup schedule</span>
        <select value={draft.backupSchedule} onchange={(e) => patch({ backupSchedule: (e.currentTarget as HTMLSelectElement).value })}>
          <option value="off">Off (manual only)</option>
          <option value="hourly">Every hour (local DBs)</option>
          <option value="daily">Daily (local DBs)</option>
        </select>
      </label>
    </div>
    <div>
      <button class="btn" type="button" onclick={onPruneBackups}>Prune old backups now</button>
    </div>
  </div>
</section>

<section class="panel">
  <div class="panel-head"><span>Encrypted profile sync (AES-256-GCM)</span><span class="mono muted">Move settings, hosts & DBs</span></div>
  <div class="panel-body form-stack">
    <div class="path-picker">
      <input type="password" placeholder="Passphrase (min 12 chars export, 6+ legacy import)" value={cryptoPass} oninput={(e) => onCryptoPassChange((e.currentTarget as HTMLInputElement).value)} />
      <button class="btn btn-sm btn-primary" type="button" disabled={cryptoPass.length < 12} onclick={onExportEncrypted}>Export encrypted</button>
      <button class="btn btn-sm" type="button" disabled={cryptoPass.length < 6 || !cryptoBlob.trim()} onclick={onConfirmImport}>Import encrypted</button>
    </div>
    <textarea
      class="readonly-area"
      placeholder="Paste encrypted .dev0profile JSON here to import, or click Export encrypted."
      value={cryptoBlob}
      oninput={(e) => onCryptoBlobChange((e.currentTarget as HTMLTextAreaElement).value)}
    ></textarea>
  </div>
</section>

<section class="panel">
  <div class="panel-head"><span>Trusted SSH known_hosts</span><span class="mono muted">TOFU store</span></div>
  <textarea class="readonly-area" readonly value={knownHostsText || '(No trusted SSH fingerprints yet.)'}></textarea>
</section>

<style>
  .form-stack { display: flex; flex-direction: column; gap: 12px; }
  .row-2 { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; }
  .field { display: flex; flex-direction: column; gap: 6px; font-size: 14px; }
  .field span { color: var(--text-2); font-size: 13px; }
  input[type='number'], input[type='password'], select, textarea { padding: 8px 10px; border-radius: 5px; border: 1px solid var(--border-strong); background: var(--bg-deep); color: var(--text); font-size: 14px; }
  .check-card { display: flex; align-items: flex-start; gap: 12px; padding: 11px 12px; border: 1px solid var(--border); border-radius: 5px; background: var(--bg-ctx); cursor: pointer; }
  .hint { font-size: 12px; color: var(--muted); margin-top: 2px; line-height: 1.4; }
  .path-picker { display: flex; gap: 6px; align-items: center; }
  .path-picker input { flex: 1; }
  .readonly-area { width: 100%; min-height: 140px; border: none; padding: 12px 14px; background: var(--bg-deep); color: var(--term-text); font-family: var(--font-mono); font-size: 12px; }
</style>
