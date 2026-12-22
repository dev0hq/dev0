<script lang="ts">
  import { onDestroy } from 'svelte';
  import Icon from '../../components/Icon.svelte';
  import { UiEmptyState } from '../../components/ui';
  import type { ErrorGroup } from '../../lib/types';
  import {
    computeVirtualWindow,
    formatDetails,
    formatEntry,
    formatFieldToken,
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
    selectedKey?: string | null;
    activeFieldFilters?: string[];
    logListEl?: HTMLDivElement;
    onExpandChange: (next: string | null) => void;
    onSelectKey?: (next: string | null) => void;
    onCopyContent: (text: string, label: string) => void;
    onToggleFieldFilter?: (key: string, value: string) => void;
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
    selectedKey = null,
    activeFieldFilters = [],
    logListEl = $bindable(),
    onExpandChange,
    onSelectKey,
    onCopyContent,
    onToggleFieldFilter,
    onClearFilters,
    onSwitchToBuffer,
  }: Props = $props();

  const ROW_ESTIMATE_PX = 31;
  const OVERSCAN_ROWS = 12;
  const MAX_MOUNTED_ROWS = 80;

  let scrollTop = $state(0);
  let viewportHeight = $state(600);
  let scrollRaf: number | null = null;
  let resizeObs: ResizeObserver | null = null;

  const activeFieldSet = $derived(new Set(activeFieldFilters));
  const virtualWindow = $derived(
    computeVirtualWindow(
      displayedRows.length,
      scrollTop,
      viewportHeight,
      ROW_ESTIMATE_PX,
      OVERSCAN_ROWS,
      MAX_MOUNTED_ROWS,
    ),
  );
  const visibleRows = $derived(displayedRows.slice(virtualWindow.startIdx, virtualWindow.endIdx));

  function handleScroll() {
    if (!logListEl || scrollRaf !== null) return;
    scrollRaf = requestAnimationFrame(() => {
      scrollRaf = null;
      if (logListEl) scrollTop = logListEl.scrollTop;
    });
  }

  $effect(() => {
    const el = logListEl;
    if (!el) return;
    viewportHeight = el.clientHeight || 600;
    resizeObs?.disconnect();
    resizeObs = new ResizeObserver(() => {
      if (el.clientHeight > 0) viewportHeight = el.clientHeight;
    });
    resizeObs.observe(el);
    return () => {
      resizeObs?.disconnect();
      resizeObs = null;
    };
  });

  $effect(() => {
    const maxScroll = Math.max(0, displayedRows.length * ROW_ESTIMATE_PX - viewportHeight);
    if (scrollTop > maxScroll + ROW_ESTIMATE_PX * 4) {
      scrollTop = 0;
      if (logListEl) logListEl.scrollTop = 0;
    }
  });

  onDestroy(() => {
    if (scrollRaf !== null) cancelAnimationFrame(scrollRaf);
    resizeObs?.disconnect();
  });
</script>

<div class="log-list" bind:this={logListEl} onscroll={handleScroll}>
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
        {@const isSelected = selectedKey === gKey}
        <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
        <div
          class="entry"
          class:is-expanded={isExpanded}
          class:is-selected={isSelected}
          onclick={() => onSelectKey?.(gKey)}
        >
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
    {#if virtualWindow.topSpacerPx > 0}
      <div class="virtual-spacer" style:height="{virtualWindow.topSpacerPx}px" aria-hidden="true"></div>
    {/if}
    {#each visibleRows as { entry, key } (key)}
      {@const isExpanded = expandedKey === key}
      {@const isSelected = selectedKey === key}
      {@const isJson = entry.details ? (isExpanded ? isJsonDetails(entry) : looksLikeJson(entry.details)) : false}
      <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
      <div
        class="entry"
        class:is-expanded={isExpanded}
        class:is-selected={isSelected}
        onclick={() => onSelectKey?.(key)}
      >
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
                {@const chipActive = activeFieldSet.has(formatFieldToken(fk, fv))}
                <button
                  class="field-chip mono"
                  class:active={chipActive}
                  type="button"
                  aria-pressed={chipActive}
                  title={chipActive ? `Remove filter ${fk}=${fv}` : `Filter by ${fk}=${fv}`}
                  onclick={() => onToggleFieldFilter?.(fk, fv)}
                >
                  {fk}={fv}
                </button>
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
    {#if virtualWindow.bottomSpacerPx > 0}
      <div class="virtual-spacer" style:height="{virtualWindow.bottomSpacerPx}px" aria-hidden="true"></div>
    {/if}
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
  .entry.is-selected {
    background: var(--surface-2);
    box-shadow: inset 2px 0 0 var(--border-strong);
  }
  .entry.is-selected .row-hover-actions,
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
    background: var(--surface);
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
  .virtual-spacer {
    flex: none;
    width: 100%;
    pointer-events: none;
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
    border: 1px solid transparent;
    background: var(--surface-2);
    color: var(--muted);
    max-width: 140px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    cursor: pointer;
  }
  .field-chip:hover,
  .field-chip:focus-visible {
    color: var(--text);
    border-color: var(--border-strong);
  }
  .field-chip.active {
    color: var(--text);
    border-color: var(--border-strong);
    background: var(--surface);
  }
</style>
