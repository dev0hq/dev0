<script lang="ts">
  import { ContextMenu } from 'bits-ui';
  import type { Snippet } from 'svelte';
  import Icon from '../Icon.svelte';
  import type { UiMenuItem } from './UiDropdownMenu.svelte';

  interface Props {
    items: UiMenuItem[];
    disabled?: boolean;
    children?: Snippet;
    trigger?: Snippet<[{ props: Record<string, unknown> }]>;
  }

  let { items, disabled = false, children, trigger }: Props = $props();
</script>

<ContextMenu.Root>
  {#if trigger}
    <ContextMenu.Trigger {disabled}>
      {#snippet child({ props })}
        {@render trigger({ props })}
      {/snippet}
    </ContextMenu.Trigger>
  {:else if children}
    <ContextMenu.Trigger {disabled} class="ui-ctx-trigger">
      {@render children()}
    </ContextMenu.Trigger>
  {/if}
  {#if items.length > 0 && !disabled}
    <ContextMenu.Portal>
      <ContextMenu.Content class="ui-floating ui-ctx-content" collisionPadding={8}>
        {#each items as item (item.id)}
          {#if item.kind === 'separator'}
            <ContextMenu.Separator class="ui-menu-sep" />
          {:else}
            <ContextMenu.Item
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
            </ContextMenu.Item>
          {/if}
        {/each}
      </ContextMenu.Content>
    </ContextMenu.Portal>
  {/if}
</ContextMenu.Root>

<style>
  :global(.ui-ctx-trigger) {
    display: contents;
  }
  :global(.ui-ctx-content) {
    min-width: 176px;
    display: flex;
    flex-direction: column;
  }
</style>
