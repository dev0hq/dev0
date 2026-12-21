<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiEmptyState } from '../../components/ui';
  import type { ErrorGroup } from '../../lib/types';
  import {
    formatDetails,
    formatEntry,
    isJsonDetails,
    levelTone,
    looksLikeJson,
    type LogDisplayRow,
  } from './logsHelpers';

  interface Props {
    mode: 'buffer' | 'file';
    loadingFile: boolean;
    groupedMode: boolean;
    errorGroups: ErrorGroup[];
    displayedRows: LogDisplayRow[];
    hasActiveFilter: boolean;
    filesCount: number;
    expandedKey: string | null;
    logListEl?: HTMLDivElement;
    onExpandChange: (next: string | null) => void;
    onCopyContent: (text: string, label: string) => void;
    onClearFilters: () => void;
    onSwitchToBuffer: () => void;
  }

  let {
    mode,
    loadingFile,
    groupedMode,
    errorGroups,
    displayedRows,
    hasActiveFilter,
    filesCount,
    expandedKey,
    logListEl = $bindable(),
    onExpandChange,
    onCopyContent,
    onClearFilters,
    onSwitchToBuffer,
  }: Props = $props();
</script>

<div class="log-list" bind:this={logListEl}>
  {#if mode === 'file' && loadingFile}
    {#each [1, 2, 3, 4, 5, 6] as n (n)}
      <div class="entry">
        <div class="row">
          <div class="skel skel-ts"></div>
          <div class="skel skel-src"></div>
          <div class="skel skel-lvl"></div>
          <div class="skel skel-msg"></div>
        </div>
      </div>
    {/each}
  {:else if groupedMode && mode === 'buffer'}
    {#if errorGroups.length === 0}
      <UiEmptyState
        icon="logs"
        title="No grouped errors"
        description="Repeated warnings and errors appear here grouped by stack fingerprint."
        centered={true}
      />
    {:else}
      {#each errorGroups as grp (grp.fingerprint)}
        {@const gKey = `grp-${grp.fingerprint}`}
        {@const isExpanded = expandedKey === gKey}
        <div class="entry" class:is-expanded={isExpanded}>
          <div class="row">
            <span class="badge {grp.level === 'err' ? 'red' : 'warn'} mono">×{grp.count}</span>
            <span class="mono src" title={grp.source}>{grp.source}</span>
            <span class="mono muted ts">{grp.lastTs}</span>
            <span class="mono msg">{grp.sampleMessage}</span>
            <div class="row-hover-actions">
              {#if grp.details}
                <button
                  class="btn-icon sm"
                  class:active={isExpanded}
                  type="button"
                  aria-label="Toggle error group details"
                  onclick={() => onExpandChange(isExpanded ? null : gKey)}
                >
                  <Icon name="doc" size={12} />
                </button>
              {/if}
            </div>
          </div>
          {#if grp.details && isExpanded}
            <div class="details-wrap">
              <div class="details-head">
                <div class="details-meta mono muted">
                  <span>Fingerprint {grp.fingerprint}</span>
                  <span>first {grp.firstTs}</span>
                  <span>last {grp.lastTs}</span>
                </div>
              </div>
              <pre class="details">{grp.details}</pre>
            </div>
          {/if}
        </div>
      {/each}
    {/if}
  {:else if displayedRows.length === 0}
    <UiEmptyState
      icon="logs"
      title={hasActiveFilter
        ? 'No matching lines'
        : mode === 'file'
          ? filesCount === 0
            ? 'No log files found'
            : 'Log file is empty'
          : 'No events yet'}
      description={hasActiveFilter
        ? 'Adjust filters or clear your search query.'
        : mode === 'file'
          ? 'Select a file above or switch back to Events.'
          : 'Service and app activity appears here.'}
      centered={true}
    >
      {#snippet action()}
        <div class="row-wrap">
          {#if hasActiveFilter}
            <button class="btn btn-sm" type="button" onclick={onClearFilters}>Clear filters</button>
          {/if}
          {#if mode === 'file'}
            <button class="btn btn-sm" type="button" onclick={onSwitchToBuffer}>View events</button>
          {/if}
        </div>
      {/snippet}
    </UiEmptyState>
  {:else}
    {#each displayedRows as { entry, key } (key)}
      {@const isExpanded = expandedKey === key}
      {@const isJson = entry.details ? (isExpanded ? isJsonDetails(entry) : looksLikeJson(entry.details)) : false}
      <div class="entry" class:is-expanded={isExpanded}>
        <div class="row">
          <span class="mono muted ts">{entry.ts}</span>
          <span class="mono src" title={entry.source}>{entry.source}</span>
          <span class="lvl mono lvl-{entry.level}">
            <span class="status-dot {levelTone(entry.level)}" aria-hidden="true"></span>
            <span>{entry.level}</span>
          </span>
          <span class="mono msg">{entry.message}</span>
          {#if entry.fields && Object.keys(entry.fields).length > 0}
            <div class="field-chips">
              {#each Object.entries(entry.fields).slice(0, 4) as [fk, fv] (fk)}
                <span class="field-chip mono" title="{fk}={fv}">{fk}={fv}</span>
              {/each}
            </div>
          {/if}
          <div class="row-hover-actions">
            <button
              class="btn-icon sm"
              type="button"
              title="Copy line"
              aria-label="Copy log line"
              onclick={() => onCopyContent(formatEntry(entry), 'line')}
            >
              <Icon name="copy" size={12} />
            </button>
            {#if entry.details}
              <button
                class="btn-icon sm"
                class:active={isExpanded}
                type="button"
                title={isExpanded ? (isJson ? 'Hide JSON' : 'Hide trace') : isJson ? 'View JSON' : 'View trace'}
                aria-label={isExpanded ? (isJson ? 'Hide JSON' : 'Hide trace') : isJson ? 'View JSON' : 'View trace'}
                aria-expanded={isExpanded}
                onclick={() => onExpandChange(isExpanded ? null : key)}
              >
                <Icon name={isJson ? 'code' : 'doc'} size={12} />
              </button>
            {/if}
          </div>
        </div>
        {#if entry.details && isExpanded}
          <div class="details-wrap">
            <div class="details-head">
              <span class="mono muted">{isJson ? 'JSON payload' : 'Stack trace'}</span>
              <button
                class="btn-icon sm"
                type="button"
                title="Copy {isJson ? 'JSON' : 'trace'}"
                aria-label="Copy {isJson ? 'JSON' : 'trace'}"
                onclick={() => onCopyContent(entry.details || '', isJson ? 'JSON' : 'trace')}
              >
                <Icon name="copy" size={12} />
              </button>
            </div>
            <pre class="details">{formatDetails(entry, isJson)}</pre>
          </div>
        {/if}
      </div>
    {/each}
  {/if}
</div>

<style>
  .log-list {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
    display: flex;
    flex-direction: column;
    background: var(--bg);
  }
  .entry {
    padding: 5px 14px;
    border-bottom: 1px solid var(--border);
    content-visibility: auto;
    contain-intrinsic-size: 0 30px;
  }
  .entry:hover {
    background: var(--surface-hover);
  }
  .entry.is-expanded {
    background: var(--surface);
  }
  .entry.is-expanded .row-hover-actions,
  .entry:hover .row-hover-actions,
  .entry:focus-within .row-hover-actions {
    opacity: 1;
    pointer-events: auto;
  }
  .row {
    display: flex;
    align-items: center;
    gap: 10px;
    min-height: 22px;
  }
  .ts {
    width: 72px;
    font-size: 0.7857rem;
    flex: none;
  }
  .src {
    width: 84px;
    font-size: 0.8571rem;
    flex: none;
    color: var(--text-2);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .lvl {
    width: 58px;
    flex: none;
    display: inline-flex;
    align-items: center;
    gap: 5px;
    font-size: 0.7857rem;
    color: var(--muted);
  }
  .lvl-err {
    color: var(--red);
  }
  .lvl-warn {
    color: var(--accent);
  }
  .lvl-ok {
    color: var(--teal);
  }
  .msg {
    flex: 1;
    min-width: 0;
    font-size: 0.8571rem;
    word-break: break-word;
  }
  .details-wrap {
    margin: 6px 0 2px;
    background: var(--bg-deep);
    border-top: 1px solid var(--border);
    border-bottom: 1px solid var(--border);
  }
  .details-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 4px 10px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-ctx);
    font-size: 0.7857rem;
  }
  .details-meta {
    display: inline-flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 12px;
  }
  .details {
    margin: 0;
    padding: 10px 12px;
    font-family: var(--font-mono);
    font-size: 0.8571rem;
    overflow-x: auto;
    white-space: pre-wrap;
    color: var(--text-2);
  }
  .skel-ts {
    height: 12px;
    width: 64px;
    flex: none;
  }
  .skel-src {
    height: 12px;
    width: 72px;
    flex: none;
  }
  .skel-lvl {
    height: 12px;
    width: 44px;
    flex: none;
  }
  .skel-msg {
    height: 12px;
    flex: 1;
  }
  .field-chips {
    display: inline-flex;
    flex-wrap: wrap;
    gap: 4px;
    max-width: 340px;
    overflow: hidden;
  }
  .field-chip {
    font-size: 0.7857rem;
    padding: 0 5px;
    border-radius: var(--radius-xs);
    background: var(--surface-2);
    color: var(--muted);
    max-width: 140px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
</style>
