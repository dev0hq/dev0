<script lang="ts">
  import { Tabs } from 'bits-ui';
  import Icon from '../Icon.svelte';

  export interface UiTabItem {
    id: string;
    label: string;
    icon?: string;
    count?: number | string;
    disabled?: boolean;
    title?: string;
  }

  interface Props {
    items: UiTabItem[];
    value: string;
    onValueChange: (val: string) => void;
    variant?: 'underline' | 'segmented';
    size?: 'md' | 'sm';
    ariaLabel?: string;
    className?: string;
  }

  let {
    items,
    value,
    onValueChange,
    variant = 'underline',
    size = 'md',
    ariaLabel = 'Tabs',
    className = '',
  }: Props = $props();
</script>

<Tabs.Root {value} onValueChange={(next) => next && onValueChange(next)} class="ui-tabs-root {className}">
  <Tabs.List class="ui-tabs-list variant-{variant} size-{size}" aria-label={ariaLabel}>
    {#each items as item (item.id)}
      <Tabs.Trigger class="ui-tab-trigger" value={item.id} disabled={item.disabled} title={item.title}>
        {#if item.icon}
          <Icon name={item.icon} size={size === 'sm' ? 13 : 14} />
        {/if}
        <span>{item.label}</span>
        {#if item.count !== undefined && item.count !== ''}
          <span class="ui-tab-count mono">{item.count}</span>
        {/if}
      </Tabs.Trigger>
    {/each}
  </Tabs.List>
</Tabs.Root>

<style>
  :global(.ui-tabs-root) {
    display: inline-flex;
    min-width: 0;
  }
  :global(.ui-tabs-list.variant-underline) {
    display: flex;
    align-items: stretch;
    gap: 2px;
    border-bottom: 1px solid var(--border);
    min-width: 0;
    overflow-x: auto;
    scrollbar-width: none;
  }
  :global(.ui-tabs-list.variant-underline .ui-tab-trigger) {
    position: relative;
    display: inline-flex;
    align-items: center;
    gap: 6px;
    height: 36px;
    padding: 0 12px;
    font-size: 0.9286rem;
    font-weight: 500;
    color: var(--muted);
    white-space: nowrap;
    flex: none;
    background: transparent;
    border: none;
  }
  :global(.ui-tabs-list.variant-underline.size-sm .ui-tab-trigger) {
    height: 32px;
    padding: 0 10px;
    font-size: 0.8571rem;
  }
  :global(.ui-tabs-list.variant-underline .ui-tab-trigger:hover:not([data-disabled])),
  :global(.ui-tabs-list.variant-underline .ui-tab-trigger:focus-visible:not([data-disabled])) {
    color: var(--text);
  }
  :global(.ui-tabs-list.variant-underline .ui-tab-trigger[data-state='active']) {
    color: var(--text);
    font-weight: 600;
  }
  :global(.ui-tabs-list.variant-underline .ui-tab-trigger[data-state='active']::after) {
    content: '';
    position: absolute;
    left: 0;
    right: 0;
    bottom: 0;
    height: var(--indicator-w);
    background: var(--accent);
  }
  :global(.ui-tabs-list.variant-segmented) {
    display: inline-flex;
    align-items: center;
    background: var(--bg-deep);
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    padding: 2px;
    gap: 1px;
  }
  :global(.ui-tabs-list.variant-segmented .ui-tab-trigger) {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    height: 26px;
    padding: 0 10px;
    border-radius: var(--radius-xs);
    font-size: 0.8571rem;
    font-weight: 500;
    color: var(--muted);
    white-space: nowrap;
    flex: none;
    background: transparent;
    border: none;
  }
  :global(.ui-tabs-list.variant-segmented.size-sm .ui-tab-trigger) {
    height: 22px;
    padding: 0 8px;
    font-size: 0.7857rem;
  }
  :global(.ui-tabs-list.variant-segmented .ui-tab-trigger:hover:not([data-disabled])) {
    color: var(--text);
  }
  :global(.ui-tabs-list.variant-segmented .ui-tab-trigger[data-state='active']) {
    background: var(--surface-2);
    color: var(--text);
    font-weight: 600;
  }
  :global(.ui-tab-trigger[data-disabled]) {
    opacity: 0.4;
    cursor: not-allowed;
  }
  .ui-tab-count {
    font-size: 0.7857rem;
    color: var(--muted);
  }
  :global(.ui-tab-trigger[data-state='active']) .ui-tab-count {
    color: var(--text-2);
  }
  @media (prefers-reduced-motion: no-preference) {
    :global(.ui-tab-trigger) {
      transition:
        background-color 120ms ease,
        color 120ms ease;
    }
  }
</style>
