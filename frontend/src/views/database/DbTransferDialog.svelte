<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { Events } from '@wailsio/runtime';
  import { UiButton, UiDialog, UiFormField } from '../../components/ui';
  import { coreApi } from '../../lib/coreApi';
  import type { DBConnection } from '../../lib/types';
  import { databaseApi, type ExportProgress, type SQLExportOptions } from '../../modules/database/api';
  import { formatBytes, joinExportPath } from './dbHelpers';

  interface Props {
    open: boolean;
    active: DBConnection | null;
    database?: string;
    tables: string[];
    onClose: () => void;
    onLog?: (source: string, level: string, message: string) => void;
  }

  let { open, active, database = '', tables, onClose, onLog }: Props = $props();

  type BoolKey = 'includeCreateDb' | 'includeDropTable' | 'includeCreateTable' | 'includeTruncate' | 'includeData';
  const SQL_TOGGLES: { key: BoolKey; label: string; mono?: boolean }[] = [
    { key: 'includeCreateDb', label: 'CREATE DATABASE', mono: true },
    { key: 'includeDropTable', label: 'DROP TABLE', mono: true },
    { key: 'includeCreateTable', label: 'CREATE TABLE', mono: true },
    { key: 'includeTruncate', label: 'TRUNCATE', mono: true },
    { key: 'includeData', label: 'INSERT data' },
  ];

  let tableFilter = $state('');
  let selectedTables = $state<string[]>([]);
  let flags = $state<Record<BoolKey, boolean>>({
    includeCreateDb: false,
    includeDropTable: false,
    includeCreateTable: true,
    includeTruncate: false,
    includeData: true,
  });
  let insertBatchSize = $state(100);
  let gzip = $state(false);
  let encrypt = $state(false);
  let passphrase = $state('');
  let outDir = $state('');
  let fileName = $state('');
  let exporting = $state(false);
  let errorMsg = $state('');
  let progress = $state.raw<ExportProgress | null>(null);
  let prevOpen = false;

  const filteredTables = $derived(
    tableFilter.trim() ? tables.filter((t) => t.toLowerCase().includes(tableFilter.trim().toLowerCase())) : tables,
  );
  const selectedSet = $derived(new Set(selectedTables));
  const toggleTable = (tbl: string, on: boolean) => {
    selectedTables = on
      ? selectedSet.has(tbl)
        ? selectedTables
        : [...selectedTables, tbl]
      : selectedTables.filter((t) => t !== tbl);
  };
  const setFilteredSelection = (add: boolean) => {
    const scope = new Set(filteredTables);
    selectedTables = add
      ? tables.filter((t) => selectedSet.has(t) || scope.has(t))
      : selectedTables.filter((t) => !scope.has(t));
  };

  $effect(() => {
    if (open && !prevOpen) {
      errorMsg = '';
      progress = null;
      passphrase = '';
      tableFilter = '';
      selectedTables = [...tables];
      const stem = (database || active?.databaseName || active?.label || 'database').replace(/[^a-zA-Z0-9._-]+/g, '_');
      fileName = `${stem || 'database'}.sql${encrypt ? '.gz.enc' : gzip ? '.gz' : ''}`;
    } else if (!open && prevOpen) {
      passphrase = '';
    }
    prevOpen = open;
  });

  function toggleGzip(next: boolean) {
    if (encrypt) return;
    gzip = next;
    fileName = `${fileName.replace(/\.(sql\.gz\.enc|sql\.gz|sql|gz|enc)$/i, '') || 'database'}.sql${next ? '.gz' : ''}`;
  }

  function toggleEncrypt(next: boolean) {
    encrypt = next;
    if (next) gzip = true;
    else passphrase = '';
    const base = fileName.replace(/\.(sql\.gz\.enc|sql\.gz|sql|gz|enc)$/i, '') || 'database';
    fileName = `${base}.sql${next ? '.gz.enc' : gzip ? '.gz' : ''}`;
  }

  async function pickOutDir() {
    try {
      const dir = await coreApi.pickDirectory('Choose SQL export folder', outDir);
      if (dir) outDir = dir;
    } catch (err) {
      errorMsg = String(err);
    }
  }

  async function handleSubmit() {
    if (!active || exporting) return;
    if (tables.length > 0 && selectedTables.length === 0) return void (errorMsg = 'Select at least one table.');
    if (!outDir.trim()) return void (errorMsg = 'Choose an output directory.');
    const cleanName = fileName.trim();
    if (!cleanName || /[\\/]|\.\./.test(cleanName)) return void (errorMsg = 'Enter a valid file name.');
    if (encrypt && !passphrase.trim()) return void (errorMsg = 'Enter a backup encryption passphrase.');
    const batch = Number.isFinite(insertBatchSize) ? Math.min(1000, Math.max(1, Math.round(insertBatchSize))) : 100;
    insertBatchSize = batch;
    const opts: SQLExportOptions = {
      database: database || active.databaseName || undefined,
      tables: selectedTables.length > 0 ? selectedTables : undefined,
      ...flags,
      insertBatchSize: batch,
      gzip: encrypt ? true : gzip,
      outPath: joinExportPath(outDir, cleanName),
    };
    const secret = passphrase;
    passphrase = '';
    exporting = true;
    errorMsg = '';
    progress = null;
    try {
      const res = encrypt
        ? await databaseApi.exportEncryptedDBBackup(active.id, opts, secret)
        : await databaseApi.exportDBSQLAdvanced(active.id, opts);
      onLog?.(
        'db',
        'ok',
        `${encrypt ? 'Exported encrypted backup' : 'Exported'} ${res.rows.toLocaleString()} rows (${formatBytes(res.bytes)}) to ${res.outPath}`,
      );
      onClose();
    } catch (err) {
      errorMsg = String(err);
    } finally {
      passphrase = '';
      exporting = false;
    }
  }

  let offProgress: (() => void) | null = null;
  onMount(() => {
    if (coreApi.isDesktop()) {
      offProgress = Events.On('db:export-progress', (ev) => {
        const p = ev.data as ExportProgress | undefined;
        if (p && typeof p.rows === 'number') progress = p;
      });
    }
  });
  onDestroy(() => {
    offProgress?.();
    offProgress = null;
  });
</script>

<UiDialog
  {open}
  onClose={() => {
    if (!exporting) onClose();
  }}
  title="Export Database as SQL"
  description={database || active?.databaseName || active?.label || 'Streaming SQL dump'}
  level="modal"
  width="600px"
  dismissible={!exporting}
>
  <form
    class="stack"
    onsubmit={(e) => {
      e.preventDefault();
      void handleSubmit();
    }}
  >
    <UiFormField label={`Tables (${selectedTables.length} / ${tables.length} selected)`}>
      {#snippet headerRight()}
        <div class="row-gap-sm">
          <UiButton
            size="sm"
            variant="ghost"
            disabled={exporting || filteredTables.length === 0}
            onclick={() => setFilteredSelection(true)}
          >
            Select all
          </UiButton>
          <UiButton
            size="sm"
            variant="ghost"
            disabled={exporting || filteredTables.length === 0}
            onclick={() => setFilteredSelection(false)}
          >
            Select none
          </UiButton>
        </div>
      {/snippet}
      <input
        class="ui-input"
        type="search"
        placeholder="Filter tables…"
        aria-label="Filter tables"
        disabled={exporting}
        bind:value={tableFilter}
      />
      <div class="tbl-list" role="group" aria-label="Tables to export">
        {#if filteredTables.length === 0}
          <span class="tbl-empty muted">
            {tables.length === 0 ? 'No tables available.' : 'No tables match filter.'}
          </span>
        {:else}
          {#each filteredTables as tbl (tbl)}
            <label class="tbl-item">
              <input
                type="checkbox"
                disabled={exporting}
                checked={selectedSet.has(tbl)}
                onchange={(e) => toggleTable(tbl, (e.currentTarget as HTMLInputElement).checked)}
              />
              <span class="mono">{tbl}</span>
            </label>
          {/each}
        {/if}
      </div>
    </UiFormField>

    <div class="opt-grid form-grid-2" role="group" aria-label="SQL export options">
      {#each SQL_TOGGLES as item (item.key)}
        <label class="chk-item">
          <input type="checkbox" disabled={exporting} bind:checked={flags[item.key]} />
          <span class:mono={item.mono}>{item.label}</span>
        </label>
      {/each}
      <label class="chk-item">
        <input
          type="checkbox"
          disabled={exporting || encrypt}
          checked={gzip || encrypt}
          onchange={(e) => toggleGzip((e.currentTarget as HTMLInputElement).checked)}
        />
        <span>gzip (<span class="mono">.sql.gz</span>)</span>
      </label>
      <label class="chk-item">
        <input
          type="checkbox"
          disabled={exporting}
          checked={encrypt}
          onchange={(e) => toggleEncrypt((e.currentTarget as HTMLInputElement).checked)}
        />
        <span>Encrypt backup (AES-256-GCM <span class="mono">.sql.gz.enc</span>)</span>
      </label>
    </div>

    {#if encrypt}
      <UiFormField
        label="Encryption passphrase"
        forId="transfer-enc-pass"
        required
        hint="Used once to encrypt this backup and cleared immediately. Not stored."
      >
        <input
          id="transfer-enc-pass"
          class="ui-input"
          type="password"
          autocomplete="new-password"
          disabled={exporting}
          placeholder="Enter strong passphrase…"
          bind:value={passphrase}
        />
      </UiFormField>
    {/if}

    <div class="form-grid-2">
      <UiFormField label="Insert batch size (1–1000)" forId="transfer-batch-size">
        <input
          id="transfer-batch-size"
          class="ui-input mono"
          type="number"
          min="1"
          max="1000"
          disabled={exporting || !flags.includeData}
          bind:value={insertBatchSize}
        />
      </UiFormField>
      <UiFormField label="File name" forId="transfer-file-name">
        <input
          id="transfer-file-name"
          class="ui-input mono"
          type="text"
          disabled={exporting}
          placeholder={`dump.sql${encrypt ? '.gz.enc' : gzip ? '.gz' : ''}`}
          bind:value={fileName}
        />
      </UiFormField>
    </div>

    <UiFormField label="Output directory" forId="transfer-out-dir">
      <div class="row-gap-sm">
        <input
          id="transfer-out-dir"
          class="ui-input mono flex-1"
          type="text"
          disabled={exporting}
          placeholder="Select output folder…"
          bind:value={outDir}
        />
        <UiButton size="sm" disabled={exporting} onclick={pickOutDir}>Browse…</UiButton>
      </div>
    </UiFormField>

    {#if exporting || progress}
      <div class="prog-box stack-sm" role="status" aria-live="polite">
        <div class="prog-track"><div class="prog-fill" class:indeterminate={!progress?.done}></div></div>
        <div class="prog-meta mono muted">
          {progress
            ? `${progress.rows.toLocaleString()} rows · ${formatBytes(progress.bytes)}${progress.done ? ' · Done' : ''}`
            : 'Starting export…'}
        </div>
      </div>
    {/if}

    {#if errorMsg}<div class="field-error" role="alert">{errorMsg}</div>{/if}
    <div class="form-actions">
      <UiButton disabled={exporting} onclick={onClose}>Cancel</UiButton>
      <UiButton variant="primary" type="submit" disabled={exporting || !active} loading={exporting}>
        {exporting ? 'Exporting…' : encrypt ? 'Export encrypted' : 'Export SQL'}
      </UiButton>
    </div>
  </form>
</UiDialog>

<style>
  .tbl-list {
    display: flex;
    flex-direction: column;
    max-height: 152px;
    overflow: auto;
    background: var(--bg-deep);
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    padding: 4px;
  }
  .tbl-item {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 4px 8px;
    border-radius: var(--radius-xs);
    font-size: 0.8571rem;
    cursor: pointer;
  }
  .tbl-item:hover {
    background: var(--row-hover);
  }
  .tbl-empty {
    padding: 10px;
    font-size: 0.8571rem;
  }
  .opt-grid {
    padding: 8px 10px;
    background: var(--bg);
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
  }
  .chk-item {
    display: inline-flex;
    align-items: center;
    gap: 7px;
    font-size: 0.8571rem;
    cursor: pointer;
  }
  .prog-box {
    padding: 8px 10px;
    background: var(--bg-deep);
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
  }
  .prog-track {
    height: 6px;
    width: 100%;
    overflow: hidden;
    background: var(--surface-2);
    border-radius: var(--radius-full);
  }
  .prog-fill {
    height: 100%;
    width: 100%;
    background: var(--accent);
    border-radius: var(--radius-full);
  }
  .prog-meta {
    font-size: 0.7857rem;
  }
  @media (prefers-reduced-motion: no-preference) {
    @keyframes progSlide {
      0% {
        transform: translateX(-60%);
      }
      100% {
        transform: translateX(160%);
      }
    }
    .prog-fill.indeterminate {
      width: 45%;
      animation: progSlide 1.2s ease-in-out infinite;
    }
  }
</style>
