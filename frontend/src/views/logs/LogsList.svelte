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
  import './logsList.css';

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
        {const gKey = $derived(`grp-${grp.fingerprint}`)}
        {const isExpanded = $derived(expandedKey === gKey)}
        {const isSelected = $derived(selectedKey === gKey)}
        <div
          class={['entry', { 'is-expanded': Boolean(isExpanded), 'is-selected': Boolean(isSelected) }]}
          role="presentation"
          onpointerdown={() => onSelectKey?.(gKey)}
        >
          <div class="row">
            <span class="badge {grp.level === 'err' ? 'red' : 'warn'} mono">×{grp.count}</span>
            <span class="mono src" title={grp.source}>{grp.source}</span>
            <span class="mono muted ts">{grp.lastTs}</span>
            <span class="mono msg">{grp.sampleMessage}</span>
            <div class="row-hover-actions">
              {#if grp.details}
                <button
                  class={['btn-icon sm', { active: Boolean(isExpanded) }]}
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
      {const isExpanded = $derived(expandedKey === key)}
      {const isSelected = $derived(selectedKey === key)}
      {const isJson = $derived(
        entry.details ? (isExpanded ? isJsonDetails(entry) : looksLikeJson(entry.details)) : false,
      )}
      <div
        class={['entry', { 'is-expanded': Boolean(isExpanded), 'is-selected': Boolean(isSelected) }]}
        role="presentation"
        onpointerdown={() => onSelectKey?.(key)}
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
                {const chipActive = $derived(activeFieldSet.has(formatFieldToken(fk, fv)))}
                <button
                  class={['field-chip mono', { active: Boolean(chipActive) }]}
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
                class={['btn-icon sm', { active: Boolean(isExpanded) }]}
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
