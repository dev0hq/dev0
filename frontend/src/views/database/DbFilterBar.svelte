<script lang="ts">
  import { loadPref, savePref } from '../../lib/ui';
  import {
    UiButton,
    UiDropdownMenu,
    UiSelect,
    UiTabs,
    type UiMenuItem,
    type UiSelectItem,
    type UiTabItem,
  } from '../../components/ui';
  import type { TableFilterInput } from '../../modules/database/api';
  import { MAX_WHERE_HISTORY, pushWhereHistory } from './dbHelpers';

  const WHERE_HISTORY_PREF = 'dbWhereHistory';

  interface Props {
    columns: string[];
    filters: TableFilterInput[];
    rawWhere?: string;
    onApply: (next: TableFilterInput[]) => void;
    onApplyRawWhere?: (clause: string) => void;
  }

  let { columns, filters, rawWhere = '', onApply, onApplyRawWhere }: Props = $props();

  const opItems: UiSelectItem[] = [
    { value: '=', label: '=' },
    { value: '!=', label: '!=' },
    { value: '<', label: '<' },
    { value: '<=', label: '<=' },
    { value: '>', label: '>' },
    { value: '>=', label: '>=' },
    { value: 'LIKE', label: 'LIKE' },
    { value: 'ILIKE', label: 'ILIKE' },
    { value: 'IS NULL', label: 'IS NULL' },
    { value: 'IS NOT NULL', label: 'IS NOT NULL' },
  ];

  const modeTabs: UiTabItem[] = [
    { id: 'visual', label: 'Visual' },
    { id: 'raw', label: 'Raw WHERE' },
  ];

  function loadHistory(): string[] {
    const raw = loadPref(WHERE_HISTORY_PREF, '');
    if (!raw) return [];
    try {
      const parsed = JSON.parse(raw) as unknown;
      if (Array.isArray(parsed)) {
        return parsed
          .filter((item): item is string => typeof item === 'string' && item.trim().length > 0)
          .slice(0, MAX_WHERE_HISTORY);
      }
    } catch {
      // Ignore malformed history preference.
    }
    return [];
  }

  let mode = $state<'visual' | 'raw'>('visual');
  let draftCol = $state('');
  let draftOp = $state('=');
  let draftVal = $state('');
  let draftRaw = $state('');
  let whereHistory = $state<string[]>(loadHistory());

  $effect(() => {
    draftRaw = rawWhere;
    if (rawWhere.trim() && onApplyRawWhere) mode = 'raw';
  });

  const colItems = $derived<UiSelectItem[]>(columns.map((c) => ({ value: c, label: c })));
  const selectedCol = $derived(draftCol && columns.includes(draftCol) ? draftCol : (columns[0] ?? ''));
  const needsValue = $derived(draftOp !== 'IS NULL' && draftOp !== 'IS NOT NULL');

  const historyMenuItems = $derived.by<UiMenuItem[]>(() => {
    if (whereHistory.length === 0) return [];
    const items: UiMenuItem[] = whereHistory.map((clause, idx) => ({
      id: `hist-${idx}`,
      label: clause.length > 64 ? `${clause.slice(0, 64)}…` : clause,
      onSelect: () => {
        draftRaw = clause;
        onApplyRawWhere?.(clause);
      },
    }));
    items.push({ kind: 'separator', id: 'sep-clr' });
    items.push({
      id: 'clear-hist',
      label: 'Clear history',
      icon: 'trash',
      danger: true,
      onSelect: () => {
        whereHistory = [];
        savePref(WHERE_HISTORY_PREF, '[]');
      },
    });
    return items;
  });

  function addFilter() {
    if (!selectedCol) return;
    const next: TableFilterInput = needsValue
      ? { column: selectedCol, op: draftOp, value: draftVal }
      : { column: selectedCol, op: draftOp };
    onApply([...filters, next]);
    draftVal = '';
  }

  function removeFilter(idx: number) {
    onApply(filters.filter((_, i) => i !== idx));
  }

  function applyRaw() {
    const trimmed = draftRaw.trim();
    if (trimmed) {
      whereHistory = pushWhereHistory(whereHistory, trimmed, MAX_WHERE_HISTORY);
      savePref(WHERE_HISTORY_PREF, JSON.stringify(whereHistory));
    }
    onApplyRawWhere?.(trimmed);
  }

  function clearRaw() {
    draftRaw = '';
    onApplyRawWhere?.('');
  }
</script>

<div class="filter-bar">
  <div class="filter-row">
    {#if onApplyRawWhere}
      <UiTabs
        variant="segmented"
        size="sm"
        ariaLabel="Filter mode"
        items={modeTabs}
        value={mode}
        onValueChange={(v) => (mode = v === 'raw' ? 'raw' : 'visual')}
      />
    {/if}

    {#if mode === 'raw' && onApplyRawWhere}
      <form
        class="filter-form flex-1"
        onsubmit={(e) => {
          e.preventDefault();
          applyRaw();
        }}
      >
        <input
          class="ui-input mono raw-where-input flex-1"
          type="text"
          aria-label="Raw WHERE clause"
          placeholder="status = 'active' AND id > 10"
          bind:value={draftRaw}
        />
        {#if whereHistory.length > 0}
          <UiDropdownMenu
            label="History"
            triggerIcon="history"
            triggerIconSize={12}
            triggerClass="btn btn-sm btn-ghost"
            align="end"
            ariaLabel="Recent WHERE clauses"
            items={historyMenuItems}
          />
        {/if}
        <UiButton size="sm" variant="primary" type="submit">Apply</UiButton>
        {#if rawWhere || draftRaw}
          <UiButton size="sm" variant="ghost" onclick={clearRaw}>Clear</UiButton>
        {/if}
      </form>
    {:else}
      <form
        class="filter-form flex-1"
        onsubmit={(e) => {
          e.preventDefault();
          addFilter();
        }}
      >
        <UiSelect
          compact
          ariaLabel="Filter column"
          items={colItems}
          value={selectedCol}
          onValueChange={(v) => (draftCol = v)}
          className="flt-col"
        />
        <UiSelect
          compact
          ariaLabel="Filter operator"
          items={opItems}
          value={draftOp}
          onValueChange={(v) => (draftOp = v)}
          className="flt-op"
        />
        {#if needsValue}
          <input
            class="ui-input mono flt-val"
            type="text"
            aria-label="Filter value"
            placeholder={draftOp === 'LIKE' || draftOp === 'ILIKE' ? '%value%' : 'value'}
            bind:value={draftVal}
          />
        {/if}
        <UiButton size="sm" variant="default" type="submit" disabled={!selectedCol}>Add filter</UiButton>
        {#if filters.length > 0}
          <UiButton size="sm" variant="ghost" onclick={() => onApply([])}>Clear ({filters.length})</UiButton>
        {/if}
      </form>
    {/if}
  </div>

  {#if filters.length > 0 && mode === 'visual'}
    <div class="filter-chips">
      {#each filters as f, idx (`${f.column}:${f.op}:${f.value ?? ''}:${idx}`)}
        <span class="flt-chip mono">
          <span>{f.column} {f.op}{f.op === 'IS NULL' || f.op === 'IS NOT NULL' ? '' : ` ${f.value ?? ''}`}</span>
          <button
            type="button"
            class="flt-chip-x"
            aria-label={`Remove filter on ${f.column}`}
            onclick={() => removeFilter(idx)}
          >
            ×
          </button>
        </span>
      {/each}
    </div>
  {/if}
</div>

<style>
  .filter-bar {
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding: 6px 12px;
    background: var(--bg);
    border-bottom: 1px solid var(--border);
    flex: none;
  }
  .filter-row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
  }
  .filter-form {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
    min-width: 0;
  }
  :global(.flt-col) {
    min-width: 130px;
    max-width: 200px;
  }
  :global(.flt-op) {
    min-width: 100px;
    max-width: 130px;
  }
  .flt-val {
    height: var(--input-h-sm);
    width: 180px;
    font-size: 0.8571rem;
  }
  .raw-where-input {
    height: var(--input-h-sm);
    min-width: 200px;
    font-size: 0.8571rem;
  }
  .filter-chips {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
  .flt-chip {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    padding: 2px 7px;
    border-radius: var(--radius-sm);
    background: var(--surface-2);
    border: 1px solid var(--border);
    font-size: 0.7857rem;
    color: var(--text);
  }
  .flt-chip-x {
    border: none;
    background: transparent;
    color: var(--muted);
    cursor: pointer;
    padding: 0 2px;
    font-size: 0.8571rem;
    line-height: 1;
  }
  .flt-chip-x:hover {
    color: var(--text);
  }
</style>
