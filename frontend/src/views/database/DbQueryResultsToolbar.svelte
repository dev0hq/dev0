<script lang="ts">
  import {
    UiButton,
    UiDropdownMenu,
    UiSelect,
    UiTabs,
    type UiMenuItem,
    type UiSelectItem,
    type UiTabItem,
  } from '../../components/ui';
  import { PAGE_SIZE_OPTIONS } from './dbQueryStore.svelte';
  import type { SqlFormatterPlugin } from './sqlFormatterBridge';

  interface PinTab {
    id: string;
    label: string;
    sql: string;
  }

  interface Props {
    tabItems: UiTabItem[];
    activeResultTab: string;
    pinnedResults: PinTab[];
    activePinId: string;
    hasActive: boolean;
    hasSql: boolean;
    running: boolean;
    hasResult: boolean;
    canPin: boolean;
    showingRange: string;
    gridOffset: number;
    hasMoreRows: boolean;
    pageSize: number;
    messageCount: number;
    repoOpen: boolean;
    sqlFormatPlugins: SqlFormatterPlugin[];
    formattingWithPlugin: boolean;
    exportItems: UiMenuItem[];
    onSelectResultTab: (tab: string) => void;
    onSelectPin: (id: string) => void;
    onClosePin: (id: string) => void;
    onRun: () => void;
    onCancel?: () => void;
    onFormatWithPlugin: (plugin: SqlFormatterPlugin) => void;
    onPinResult: () => void;
    onToggleRepo: () => void;
    onPageGrid?: (delta: number) => void;
    onPageSizeChange?: (size: number) => void;
    onClearMessages?: () => void;
  }

  let p: Props = $props();

  const pageSizeItems: UiSelectItem[] = PAGE_SIZE_OPTIONS.map((n) => ({ value: String(n), label: `${n} / page` }));
</script>

<div class="wb-pane-head qw-bar">
  <div class="qw-tabs-wrap">
    <UiTabs
      variant="underline"
      size="sm"
      ariaLabel="Query output tabs"
      items={p.tabItems}
      value={p.activePinId ? '' : p.activeResultTab}
      onValueChange={p.onSelectResultTab}
    />
    {#each p.pinnedResults as pin (pin.id)}
      <div class={['pin-tab', { active: Boolean(p.activePinId === pin.id) }]}>
        <button type="button" class="pin-btn mono" title={pin.sql} onclick={() => p.onSelectPin(pin.id)}>
          {pin.label}
        </button>
        <button type="button" class="pin-x" aria-label={`Unpin ${pin.label}`} onclick={() => p.onClosePin(pin.id)}>
          ×
        </button>
      </div>
    {/each}
  </div>
  <div class="row-gap-sm qw-actions">
    {#if p.running && p.onCancel}
      <UiButton size="sm" variant="danger" icon="stop" onclick={p.onCancel}>Stop</UiButton>
    {:else}
      <UiButton size="sm" variant="primary" icon="play" disabled={!p.hasActive || !p.hasSql} onclick={p.onRun}>
        Run
      </UiButton>
    {/if}
    {#if p.sqlFormatPlugins.length > 0}
      <UiButton
        size="sm"
        variant="ghost"
        icon="code"
        disabled={!p.hasSql || p.formattingWithPlugin}
        loading={p.formattingWithPlugin}
        title={`Format SQL with plugin "${p.sqlFormatPlugins[0].name}"`}
        onclick={() => p.onFormatWithPlugin(p.sqlFormatPlugins[0])}
      >
        Format SQL
      </UiButton>
    {/if}
    {#if !p.activePinId && p.activeResultTab === 'results' && p.canPin}
      <UiButton size="sm" variant="ghost" icon="bookmark" title="Pin current result snapshot" onclick={p.onPinResult}>
        Pin
      </UiButton>
    {/if}
    <UiButton
      size="sm"
      variant={p.repoOpen ? 'default' : 'ghost'}
      icon="file-text"
      ariaPressed={p.repoOpen}
      onclick={p.onToggleRepo}
    >
      Repo SQL
    </UiButton>
    {#if !p.activePinId && p.activeResultTab === 'results' && p.hasResult}
      {#if p.showingRange}<span class="mono muted qw-sub">{p.showingRange}</span>{/if}
      {#if p.onPageSizeChange}
        <UiSelect
          ariaLabel="Rows per page"
          items={pageSizeItems}
          value={String(p.pageSize)}
          onValueChange={(v) => p.onPageSizeChange?.(Number(v) || 50)}
        />
      {/if}
      {#if p.onPageGrid}
        <UiButton
          variant="icon"
          size="sm"
          icon="chevron-left"
          disabled={p.gridOffset === 0 || p.running}
          ariaLabel="Previous page"
          onclick={() => p.onPageGrid?.(-1)}
        />
        <UiButton
          variant="icon"
          size="sm"
          icon="chevron-right"
          disabled={!p.hasMoreRows || p.running}
          ariaLabel="Next page"
          onclick={() => p.onPageGrid?.(1)}
        />
      {/if}
    {/if}
    {#if !p.activePinId && p.activeResultTab === 'messages' && p.messageCount > 0 && p.onClearMessages}
      <UiButton size="sm" variant="ghost" icon="eraser" onclick={p.onClearMessages}>Clear</UiButton>
    {/if}
    {#if p.exportItems.length > 0}
      <UiDropdownMenu
        triggerClass="btn-icon sm"
        triggerIcon="more-horizontal"
        triggerIconSize={14}
        align="end"
        ariaLabel="Export actions"
        items={p.exportItems}
      />
    {/if}
  </div>
</div>

<style>
  .qw-bar {
    min-height: 36px;
    gap: 8px;
    flex-wrap: wrap;
  }
  .qw-tabs-wrap {
    display: flex;
    align-items: center;
    gap: 4px;
    min-width: 0;
    flex: 1;
    overflow-x: auto;
  }
  .pin-tab {
    display: inline-flex;
    align-items: center;
    border-radius: var(--radius-xs);
    border: 1px solid var(--border);
    background: var(--surface);
    flex: none;
  }
  .pin-tab.active {
    background: var(--accent-bg);
    border-color: var(--accent-border);
  }
  .pin-btn,
  .pin-x {
    border: none;
    background: transparent;
    cursor: pointer;
    font-size: 0.7143rem;
  }
  .pin-btn {
    color: var(--text-2);
    padding: 2px 6px;
    white-space: nowrap;
  }
  .pin-tab.active .pin-btn {
    color: var(--text);
    font-weight: 600;
  }
  .pin-x {
    color: var(--muted);
    padding: 0 5px 0 0;
  }
  .pin-x:hover {
    color: var(--text);
  }
  .qw-actions {
    flex: none;
    white-space: nowrap;
  }
  .qw-sub {
    font-size: 0.7857rem;
  }
</style>
