<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { Events } from '@wailsio/runtime';
  import { coreApi } from '../../lib/coreApi';
  import { UiButton, UiDialog, UiSelect, type UiSelectItem } from '../../components/ui';
  import { databaseApi, type ExportProgress } from '../../modules/database/api';
  import type { DBConnection } from '../../lib/types';
  import { formatBytes, joinExportPath } from './dbHelpers';

  interface Props {
    open: boolean;
    active: DBConnection | null;
    activeTable: string;
    resolveQuery: () => string;
    onClose: () => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { open, active, activeTable, resolveQuery, onClose, onLog }: Props = $props();

  const exportFormatItems: UiSelectItem[] = [
    { value: 'csv', label: 'CSV (RFC 4180)' },
    { value: 'json', label: 'JSON array' },
    { value: 'sql', label: 'SQL INSERTs' },
  ];

  let streamExportFormat = $state<'csv' | 'json' | 'sql'>('csv');
  let streamExportDir = $state('');
  let streamExportName = $state('');
  let streamExporting = $state(false);
  let streamExportErr = $state('');
  let streamExportProgress = $state.raw<ExportProgress | null>(null);
  let prevOpen = false;

  $effect(() => {
    if (open && !prevOpen) {
      streamExportErr = '';
      streamExportProgress = null;
      const base = activeTable || 'query';
      streamExportName = `${base}.${streamExportFormat}`;
    }
    prevOpen = open;
  });

  function updateStreamExportFormat(fmt: 'csv' | 'json' | 'sql') {
    streamExportFormat = fmt;
    const stem = streamExportName.replace(/\.(csv|json|sql)$/i, '') || activeTable || 'query';
    streamExportName = `${stem}.${fmt}`;
  }

  async function pickStreamExportDir() {
    try {
      const dir = await coreApi.pickDirectory('Choose export folder', streamExportDir);
      if (dir) streamExportDir = dir;
    } catch (err) {
      streamExportErr = String(err);
    }
  }

  async function submitStreamExport() {
    if (!active || streamExporting) return;
    const query = resolveQuery();
    if (!query) {
      streamExportErr = 'Enter a SELECT query or select a table to export.';
      return;
    }
    if (!streamExportDir.trim()) {
      streamExportErr = 'Choose an export folder.';
      return;
    }
    const name = streamExportName.trim();
    if (!name || /[\\/]|\.\./.test(name)) {
      streamExportErr = 'Enter a valid file name without path separators.';
      return;
    }
    streamExporting = true;
    streamExportErr = '';
    streamExportProgress = null;
    try {
      const outPath = joinExportPath(streamExportDir, name);
      const res = await databaseApi.exportQueryToFile(active.id, query, streamExportFormat, outPath);
      onLog(
        'db',
        'ok',
        `Streamed ${res.rows.toLocaleString()} rows (${formatBytes(res.bytes)}) to ${res.outPath} in ${res.durationMs} ms`,
      );
      onClose();
    } catch (err) {
      streamExportErr = String(err);
    } finally {
      streamExporting = false;
    }
  }

  let offExportProgress: (() => void) | null = null;
  onMount(() => {
    if (coreApi.isDesktop()) {
      offExportProgress = Events.On('db:export-progress', (event) => {
        const p = event.data as ExportProgress | undefined;
        if (p && typeof p.rows === 'number') {
          streamExportProgress = p;
        }
      });
    }
  });
  onDestroy(() => {
    offExportProgress?.();
    offExportProgress = null;
  });
</script>

<UiDialog
  {open}
  onClose={() => {
    if (!streamExporting) onClose();
  }}
  title="Stream export query to file"
  level="modal"
  width="520px"
  dismissible={!streamExporting}
>
  <form
    class="stack"
    onsubmit={(e) => {
      e.preventDefault();
      void submitStreamExport();
    }}
  >
    <div class="form-field">
      <span class="form-label">Format</span>
      <UiSelect
        ariaLabel="Export format"
        items={exportFormatItems}
        value={streamExportFormat}
        onValueChange={(v) => updateStreamExportFormat((v as 'csv' | 'json' | 'sql') || 'csv')}
      />
    </div>
    <div class="form-field">
      <label class="form-label" for="stream-export-dir">Destination folder</label>
      <div class="row-gap-sm">
        <input
          id="stream-export-dir"
          class="ui-input mono flex-1"
          disabled={streamExporting}
          placeholder="Select folder…"
          bind:value={streamExportDir}
        />
        <UiButton size="sm" disabled={streamExporting} onclick={pickStreamExportDir}>Browse…</UiButton>
      </div>
    </div>
    <div class="form-field">
      <label class="form-label" for="stream-export-name">File name</label>
      <input
        id="stream-export-name"
        class="ui-input mono"
        disabled={streamExporting}
        placeholder={`query.${streamExportFormat}`}
        bind:value={streamExportName}
      />
    </div>
    {#if streamExportProgress}
      <div class="export-progress mono muted">
        {streamExportProgress.rows.toLocaleString()} rows · {formatBytes(streamExportProgress.bytes)}
        {streamExportProgress.done ? ' · Done' : ''}
      </div>
    {/if}
    {#if streamExportErr}<div class="field-error" role="alert">{streamExportErr}</div>{/if}
    <div class="form-actions">
      <UiButton disabled={streamExporting} onclick={onClose}>Cancel</UiButton>
      <UiButton variant="primary" type="submit" disabled={streamExporting} loading={streamExporting}>
        {streamExporting ? 'Exporting…' : 'Export'}
      </UiButton>
    </div>
  </form>
</UiDialog>

<style>
  .export-progress {
    font-size: 0.7857rem;
    padding: 6px 10px;
    background: var(--bg-deep);
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
  }
</style>
