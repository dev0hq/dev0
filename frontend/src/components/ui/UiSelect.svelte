<script lang="ts">
  import { Select } from 'bits-ui';
  import Icon from '../Icon.svelte';

  export interface UiSelectItem {
    value: string;
    label: string;
    disabled?: boolean;
  }

  interface Props {
    items: UiSelectItem[];
    value: string;
    onValueChange: (val: string) => void;
    ariaLabel?: string;
    placeholder?: string;
    disabled?: boolean;
    compact?: boolean;
    maxWidth?: string;
  }

  let {
    items,
    value,
    onValueChange,
    ariaLabel,
    placeholder = 'Select…',
    disabled = false,
    compact = false,
    maxWidth,
  }: Props = $props();

  const selectedLabel = $derived(items.find((i) => i.value === value)?.label ?? placeholder);
</script>

<Select.Root
  type="single"
  {value}
  {items}
  {disabled}
  onValueChange={(next) => {
    if (next !== value) onValueChange(next);
  }}
>
  <Select.Trigger
    class="ui-select-trigger {compact ? 'compact' : ''}"
    style={maxWidth ? `max-width: ${maxWidth};` : undefined}
    aria-label={ariaLabel}
  >
    <span class="ui-select-label">{selectedLabel}</span>
    <span class="ui-select-chev" aria-hidden="true">
      <Icon name="chevron-down" size={12} />
    </span>
  </Select.Trigger>
  <Select.Portal>
    <Select.Content class="ui-floating ui-select-content" sideOffset={4} align="end" collisionPadding={8}>
      <Select.Viewport class="ui-select-viewport">
        {#each items as item (item.value)}
          <Select.Item
            class="ui-floating-item ui-select-item"
            value={item.value}
            label={item.label}
            disabled={item.disabled}
          >
            {#snippet children({ selected })}
              <span class="ui-select-item-label">{item.label}</span>
              {#if selected}
                <span class="ui-select-check" aria-hidden="true">
                  <Icon name="check" size={12} />
                </span>
              {/if}
            {/snippet}
          </Select.Item>
        {/each}
      </Select.Viewport>
    </Select.Content>
  </Select.Portal>
</Select.Root>

<style>
  :global(.ui-select-trigger) {
    height: var(--input-h);
    padding: 0 8px 0 10px;
    border-radius: var(--radius-md);
    border: 1px solid var(--border-strong);
    background: var(--bg-deep);
    color: var(--text);
    font-size: 0.9286rem;
    display: inline-flex;
    align-items: center;
    justify-content: space-between;
    gap: 6px;
    min-width: 0;
  }
  :global(.ui-select-trigger.compact) {
    height: var(--input-h-sm);
    padding: 0 7px 0 8px;
    border-radius: var(--radius-sm);
    font-size: 0.8571rem;
  }
  :global(.ui-select-trigger:hover:not([data-disabled])) {
    border-color: color-mix(in srgb, var(--border-strong) 72%, var(--text));
    background: var(--surface);
  }
  :global(.ui-select-trigger:focus-visible) {
    outline: none;
    border-color: var(--accent);
    box-shadow: var(--focus-ring);
  }
  :global(.ui-select-trigger[data-disabled]) {
    opacity: 0.45;
    cursor: not-allowed;
  }
  .ui-select-label {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .ui-select-chev {
    color: var(--muted);
    display: inline-flex;
    flex: none;
  }
  :global(.ui-select-content) {
    min-width: var(--bits-select-anchor-width);
    max-width: min(360px, calc(100vw - 24px));
    max-height: 260px;
    overflow: hidden;
  }
  :global(.ui-select-viewport) {
    max-height: 252px;
    overflow-y: auto;
  }
  :global(.ui-select-item) {
    font-size: 0.8571rem;
    padding: 6px 8px;
  }
  :global(.ui-select-item[data-selected]) {
    color: var(--text);
    font-weight: 600;
  }
  .ui-select-item-label {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .ui-select-check {
    color: var(--accent);
    display: inline-flex;
    flex: none;
  }
</style>
