<script lang="ts">
  import { onDestroy } from 'svelte';
  import Icon from '../../components/Icon.svelte';
  import { UiButton } from '../../components/ui';
  import type { ForeignKeyEdge } from '../../lib/types';
  import { databaseApi, type FKLookupOption } from '../../modules/database/api';

  interface Props {
    connId: string;
    database?: string;
    fk: ForeignKeyEdge;
    search: string;
    onSelect: (value: string) => void;
    onJumpFK?: (fk: ForeignKeyEdge, value: unknown) => void;
    onClose?: () => void;
  }

  let { connId, database = '', fk, search, onSelect, onJumpFK, onClose }: Props = $props();

  let options = $state.raw<FKLookupOption[]>([]);
  let labelCol = $state('');
  let truncated = $state(false);
  let loading = $state(false);
  let errMsg = $state('');
  let activeIdx = $state(0);

  let timer: ReturnType<typeof setTimeout> | null = null;
  let reqSeq = 0;

  function clearTimer() {
    if (timer !== null) {
      clearTimeout(timer);
      timer = null;
    }
  }

  async function fetchOptions(cid: string, db: string, edge: ForeignKeyEdge, q: string) {
    const seq = ++reqSeq;
    if (!cid || !edge.toTable || !edge.toColumn) {
      options = [];
      loading = false;
      return;
    }
    loading = true;
    errMsg = '';
    try {
      const res = await databaseApi.lookupDBFKValues(cid, {
        refTable: edge.toTable,
        refColumn: edge.toColumn,
        search: q.trim(),
        limit: 50,
        database: db || undefined,
      });
      if (seq !== reqSeq) return;
      options = res.options ?? [];
      labelCol = res.labelCol ?? '';
      truncated = Boolean(res.truncated);
      activeIdx = 0;
    } catch (err) {
      if (seq !== reqSeq) return;
      options = [];
      errMsg = String(err);
    } finally {
      if (seq === reqSeq) loading = false;
    }
  }

  $effect(() => {
    const cid = connId;
    const db = database;
    const edge = fk;
    const q = search;
    clearTimer();
    timer = setTimeout(() => {
      void fetchOptions(cid, db, edge, q);
    }, 220);
    return clearTimer;
  });

  onDestroy(() => {
    clearTimer();
    reqSeq++;
  });

  function formatValue(val: unknown): string {
    return val === null || val === undefined ? '' : String(val);
  }

  function handleOptionClick(e: MouseEvent, opt: FKLookupOption) {
    if ((e.ctrlKey || e.metaKey) && onJumpFK) {
      e.preventDefault();
      onJumpFK(fk, opt.value);
      return;
    }
    onSelect(formatValue(opt.value));
  }

  function handleListKeydown(e: KeyboardEvent) {
    if (e.key === 'Escape') {
      e.preventDefault();
      onClose?.();
    } else if (e.key === 'ArrowDown' && options.length > 0) {
      e.preventDefault();
      activeIdx = (activeIdx + 1) % options.length;
    } else if (e.key === 'ArrowUp' && options.length > 0) {
      e.preventDefault();
      activeIdx = (activeIdx - 1 + options.length) % options.length;
    } else if (e.key === 'Enter' && options[activeIdx]) {
      e.preventDefault();
      const opt = options[activeIdx];
      if ((e.ctrlKey || e.metaKey) && onJumpFK) onJumpFK(fk, opt.value);
      else onSelect(formatValue(opt.value));
    }
  }
</script>

<div class="fk-ac" role="region" aria-label={`Foreign key lookup for ${fk.toTable}.${fk.toColumn}`}>
  <div class="fk-ac-head">
    <span class="fk-ac-title mono">
      <Icon name="link" size={12} />
      <span>{fk.toTable}.{fk.toColumn}</span>
      {#if labelCol}
        <span class="muted">({labelCol})</span>
      {/if}
    </span>
    <div class="row-gap-sm">
      {#if onJumpFK && search.trim()}
        <UiButton
          size="sm"
          variant="ghost"
          icon="arrow-right"
          title={`Jump to ${fk.toTable}.${fk.toColumn} = ${search.trim()}`}
          onclick={() => onJumpFK(fk, search.trim())}
        >
          Jump
        </UiButton>
      {/if}
      <span class="fk-hint muted">Ctrl+Click to jump</span>
      {#if onClose}
        <UiButton variant="icon" size="sm" icon="close" ariaLabel="Close FK suggestions" onclick={onClose} />
      {/if}
    </div>
  </div>

  {#if errMsg}
    <div class="fk-ac-state err mono">{errMsg}</div>
  {:else if loading && options.length === 0}
    <div class="fk-ac-state muted">Looking up referenced values…</div>
  {:else if options.length === 0}
    <div class="fk-ac-state muted">No matching rows in {fk.toTable}.</div>
  {:else}
    <div
      class="fk-ac-list"
      role="listbox"
      tabindex="-1"
      aria-label={`Referenced ${fk.toTable} rows`}
      onkeydown={handleListKeydown}
    >
      {#each options as opt, i (String(opt.value) + ':' + i)}
        {const valStr = $derived(formatValue(opt.value))}
        <button
          type="button"
          role="option"
          aria-selected={i === activeIdx}
          class={['fk-ac-item', { active: Boolean(i === activeIdx) }]}
          title={onJumpFK ? `Click to select ${valStr}, Ctrl+Click to jump to ${fk.toTable}` : `Select ${valStr}`}
          onmouseenter={() => (activeIdx = i)}
          onclick={(e) => handleOptionClick(e, opt)}
        >
          <span class="fk-pk mono">{valStr}</span>
          {#if opt.label && opt.label !== valStr}
            <span class="fk-lbl truncate">{opt.label}</span>
          {/if}
        </button>
      {/each}
    </div>
    {#if truncated}
      <div class="fk-ac-foot muted">Showing first {options.length} matches — type to narrow results.</div>
    {/if}
  {/if}
</div>

<style>
  .fk-ac {
    display: flex;
    flex-direction: column;
    max-height: 220px;
    border: 1px solid var(--border-strong);
    border-radius: var(--radius-sm);
    background: var(--surface);
    box-shadow: var(--shadow-sm);
    overflow: hidden;
  }
  .fk-ac-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 4px 8px;
    background: var(--bg);
    border-bottom: 1px solid var(--border);
    flex: none;
  }
  .fk-ac-title {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    font-size: 0.7857rem;
    font-weight: 600;
    color: var(--text);
    min-width: 0;
  }
  .fk-hint {
    font-size: 0.7143rem;
    white-space: nowrap;
  }
  .fk-ac-list {
    display: flex;
    flex-direction: column;
    overflow-y: auto;
    min-height: 0;
  }
  .fk-ac-item {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 5px 10px;
    border: none;
    border-bottom: 1px solid var(--border);
    background: transparent;
    color: var(--text);
    text-align: left;
    cursor: pointer;
    font-size: 0.8571rem;
  }
  .fk-ac-item:last-child {
    border-bottom: none;
  }
  .fk-ac-item:hover,
  .fk-ac-item.active {
    background: var(--accent-bg);
  }
  .fk-ac-item:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: -2px;
  }
  .fk-pk {
    color: var(--accent);
    font-weight: 600;
    flex: none;
  }
  .fk-lbl {
    color: var(--text-2);
    min-width: 0;
    flex: 1;
  }
  .fk-ac-state,
  .fk-ac-foot {
    padding: 6px 10px;
    font-size: 0.7857rem;
  }
  .fk-ac-state.err {
    color: var(--red);
    background: var(--red-bg);
  }
  .fk-ac-foot {
    background: var(--bg);
    border-top: 1px solid var(--border);
    flex: none;
  }
</style>
