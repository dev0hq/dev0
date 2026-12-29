<script lang="ts">
  import { UiButton } from '../../components/ui';
  import { methodBadgeTone } from './httpHelpers';
  import { MAX_HTTP_TABS, type HttpTabSummary } from './httpClientState.svelte';

  interface Props {
    tabs: HttpTabSummary[];
    activeTabId: string;
    onSelect: (id: string) => void;
    onAdd: () => void;
    onClose: (id: string) => void;
  }

  let { tabs, activeTabId, onSelect, onAdd, onClose }: Props = $props();
</script>

<div class="http-tabs-bar" role="tablist" aria-label="HTTP request tabs">
  {#each tabs as tab (tab.id)}
    {const active = $derived(tab.id === activeTabId)}
    <div class={['http-tab', { active: Boolean(active) }]}>
      <button type="button" role="tab" class="http-tab-btn" aria-selected={active} onclick={() => onSelect(tab.id)}>
        <span class="mono tab-method tone-{methodBadgeTone(tab.method)}">{tab.method}</span>
        <span class="tab-title truncate" title={tab.title}>{tab.title}</span>
      </button>
      {#if tabs.length > 1}
        <button
          type="button"
          class="http-tab-close"
          aria-label={`Close tab ${tab.title}`}
          onclick={() => onClose(tab.id)}
        >
          ×
        </button>
      {/if}
    </div>
  {/each}
  {#if tabs.length < MAX_HTTP_TABS}
    <UiButton
      variant="icon"
      size="sm"
      icon="plus"
      title={`New request tab (${tabs.length}/${MAX_HTTP_TABS})`}
      ariaLabel="New request tab"
      onclick={onAdd}
    />
  {/if}
</div>

<style>
  .http-tabs-bar {
    display: flex;
    align-items: center;
    gap: 4px;
    padding: 4px 10px;
    background: var(--bg);
    border-bottom: 1px solid var(--border);
    overflow-x: auto;
    flex: none;
  }
  .http-tab {
    display: inline-flex;
    align-items: center;
    border-radius: var(--radius-sm);
    border: 1px solid transparent;
    background: transparent;
    max-width: 190px;
    flex: none;
  }
  .http-tab.active {
    background: var(--surface-2);
    border-color: var(--border);
  }
  .http-tab-btn {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    border: none;
    background: transparent;
    color: var(--text-2);
    font-size: 0.7857rem;
    padding: 3px 7px;
    cursor: pointer;
    min-width: 0;
  }
  .http-tab.active .http-tab-btn {
    color: var(--text);
    font-weight: 600;
  }
  .tab-method {
    font-size: 0.6786rem;
    font-weight: 700;
    flex: none;
  }
  .tab-title {
    max-width: 118px;
  }
  .http-tab-close {
    border: none;
    background: transparent;
    color: var(--muted);
    padding: 0 5px 0 0;
    font-size: 0.8571rem;
    cursor: pointer;
    line-height: 1;
  }
  .http-tab-close:hover,
  .http-tab-close:focus-visible {
    color: var(--text);
  }
  .tone-ok {
    color: var(--teal);
  }
  .tone-warn {
    color: var(--accent);
  }
  .tone-red {
    color: var(--red);
  }
  .tone-off {
    color: var(--text-2);
  }
</style>
