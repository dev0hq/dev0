<script lang="ts">
  import { DropdownMenu } from 'bits-ui';
  import type { Snippet } from 'svelte';
  import Icon from '../Icon.svelte';

  export interface UiMenuAction {
    kind?: 'item';
    id: string;
    label: string;
    icon?: string;
    shortcut?: string;
    disabled?: boolean;
    danger?: boolean;
    onSelect: () => void;
  }

  export interface UiMenuSeparator {
    kind: 'separator';
    id: string;
  }

  export type UiMenuItem = UiMenuAction | UiMenuSeparator;

  interface Props {
    label?: string;
    items: UiMenuItem[];
    align?: 'start' | 'center' | 'end';
    side?: 'top' | 'right' | 'bottom' | 'left';
    sideOffset?: number;
    triggerClass?: string;
    triggerIcon?: string;
    triggerIconSize?: number;
    showChevron?: boolean;
    ariaLabel?: string;
    title?: string;
    trigger?: Snippet<[{ props: Record<string, unknown> }]>;
  }

  let {
    label = '',
    items,
    align = 'start',
    side = 'bottom',
    sideOffset = 4,
    triggerClass = 'menu-item',
    triggerIcon,
    triggerIconSize = 15,
    showChevron = false,
    ariaLabel,
    title,
    trigger,
  }: Props = $props();
</script>

<DropdownMenu.Root>
  {#if trigger}
    <DropdownMenu.Trigger>
      {#snippet child({ props })}
        {@render trigger({ props })}
      {/snippet}
    </DropdownMenu.Trigger>
  {:else}
    <DropdownMenu.Trigger class={triggerClass} aria-label={ariaLabel || label || 'More actions'} {title}>
      {#if triggerIcon}
        <Icon name={triggerIcon} size={triggerIconSize} />
      {/if}
      {#if label}
        <span>{label}</span>
      {/if}
      {#if showChevron}
        <Icon name="chevron-down" size={12} />
      {/if}
    </DropdownMenu.Trigger>
  {/if}
  <DropdownMenu.Portal>
    <DropdownMenu.Content class="ui-floating ui-dropdown-content" {side} {align} {sideOffset} collisionPadding={8}>
      {#each items as item (item.id)}
        {#if item.kind === 'separator'}
          <DropdownMenu.Separator class="ui-menu-sep" />
        {:else}
          <DropdownMenu.Item
            class="ui-floating-item {item.danger ? 'ui-item-danger' : ''}"
            disabled={item.disabled}
            onSelect={item.onSelect}
          >
            <span class="ui-menu-lead">
              {#if item.icon}
                <Icon name={item.icon} size={13} />
              {/if}
              <span>{item.label}</span>
            </span>
            {#if item.shortcut}
              <span class="ui-menu-shortcut">{item.shortcut}</span>
            {/if}
          </DropdownMenu.Item>
        {/if}
      {/each}
    </DropdownMenu.Content>
  </DropdownMenu.Portal>
</DropdownMenu.Root>

<style>
  :global(.ui-dropdown-content) {
    min-width: 168px;
    display: flex;
    flex-direction: column;
  }
</style>
