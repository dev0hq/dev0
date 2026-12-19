<script lang="ts">
  import { DropdownMenu } from 'bits-ui';
  import Icon from '../Icon.svelte';

  export interface UiMenuItem {
    id: string;
    label: string;
    disabled?: boolean;
    danger?: boolean;
    onSelect: () => void;
  }

  interface Props {
    label: string;
    items: UiMenuItem[];
    align?: 'start' | 'center' | 'end';
    sideOffset?: number;
    triggerClass?: string;
    showChevron?: boolean;
    ariaLabel?: string;
  }

  let {
    label,
    items,
    align = 'start',
    sideOffset = 4,
    triggerClass = 'menu-item',
    showChevron = false,
    ariaLabel,
  }: Props = $props();
</script>

<DropdownMenu.Root>
  <DropdownMenu.Trigger class={triggerClass} aria-label={ariaLabel}>
    <span>{label}</span>
    {#if showChevron}
      <Icon name="chevron-down" size={12} />
    {/if}
  </DropdownMenu.Trigger>
  <DropdownMenu.Portal>
    <DropdownMenu.Content class="ui-floating ui-dropdown-content" {align} {sideOffset}>
      {#each items as item (item.id)}
        <DropdownMenu.Item
          class="ui-floating-item {item.danger ? 'ui-item-danger' : ''}"
          disabled={item.disabled}
          onSelect={item.onSelect}
        >
          {item.label}
        </DropdownMenu.Item>
      {/each}
    </DropdownMenu.Content>
  </DropdownMenu.Portal>
</DropdownMenu.Root>

<style>
  :global(.ui-dropdown-content) {
    min-width: 156px;
    display: flex;
    flex-direction: column;
  }
  :global(.ui-floating-item.ui-item-danger) {
    color: var(--red);
  }
  :global(.ui-floating-item.ui-item-danger[data-highlighted]) {
    background: var(--red-bg);
    color: var(--red);
  }
</style>
