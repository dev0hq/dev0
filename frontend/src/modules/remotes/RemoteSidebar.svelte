<script lang="ts">
  import { UiButton, UiStatusDot } from '../../components/ui';
  import type { Devbox, TrustStatus } from './api';

  interface Props {
    devboxes: Devbox[];
    totalCount: number;
    loading: boolean;
    filter: string;
    selectedId: string;
    trustMap: Record<string, TrustStatus>;
    onFilterChange: (v: string) => void;
    onSelect: (id: string) => void;
    onEdit: (box: Devbox) => void;
    onDelete: (box: Devbox) => void;
  }

  let {
    devboxes,
    totalCount,
    loading,
    filter,
    selectedId,
    trustMap,
    onFilterChange,
    onSelect,
    onEdit,
    onDelete,
  }: Props = $props();
</script>

<aside class="wb-sidebar" aria-label="Remote devboxes">
  <div class="wb-sidebar-head">
    <input
      class="ui-input flex-1"
      type="text"
      placeholder="Filter devboxes…"
      aria-label="Filter devboxes"
      value={filter}
      oninput={(e) => onFilterChange((e.currentTarget as HTMLInputElement).value)}
    />
  </div>
  <div class="wb-sidebar-list">
    {#if devboxes.length === 0 && !loading}
      <div class="rm-side-empty muted">
        {totalCount === 0 ? 'No devboxes saved.' : 'No matching devboxes.'}
      </div>
    {:else}
      {#each devboxes as box (box.id)}
        {const t = $derived(trustMap[box.id])}
        <div class={['list-row', { 'sel-row': Boolean(box.id === selectedId) }]}>
          <button class="list-row-main" type="button" onclick={() => onSelect(box.id)}>
            <span class="row-gap-sm">
              <UiStatusDot tone={t?.trusted ? 'ok' : t ? 'err' : 'warn'} />
              <span class="list-row-title">{box.name}</span>
            </span>
            <span class="list-row-sub mono">{box.user}@{box.host}:{box.port} ({box.env || 'dev'})</span>
          </button>
          <div class="row-hover-actions">
            <UiButton variant="icon" size="sm" icon="edit" ariaLabel="Edit {box.name}" onclick={() => onEdit(box)} />
            <UiButton
              variant="icon"
              size="sm"
              icon="trash"
              className="danger"
              ariaLabel="Delete {box.name}"
              onclick={() => onDelete(box)}
            />
          </div>
        </div>
      {/each}
    {/if}
  </div>
</aside>

<style>
  .wb-sidebar {
    width: 100%;
    height: 100%;
    border-right: none;
  }
  .rm-side-empty {
    padding: 18px 12px;
    font-size: 0.8571rem;
  }
</style>
