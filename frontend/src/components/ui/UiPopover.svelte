<script lang="ts">
  import { Popover } from 'bits-ui';
  import type { Snippet } from 'svelte';

  interface Props {
    open?: boolean;
    onOpenChange?: (open: boolean) => void;
    side?: 'top' | 'right' | 'bottom' | 'left';
    align?: 'start' | 'center' | 'end';
    sideOffset?: number;
    ariaLabel?: string;
    contentClass?: string;
    onOpenAutoFocus?: (e: Event) => void;
    onCloseAutoFocus?: (e: Event) => void;
    trigger: Snippet<[{ props: Record<string, unknown> }]>;
    children: Snippet;
  }

  let {
    open = false,
    onOpenChange,
    side = 'bottom',
    align = 'start',
    sideOffset = 6,
    ariaLabel,
    contentClass = '',
    onOpenAutoFocus,
    onCloseAutoFocus,
    trigger,
    children,
  }: Props = $props();
</script>

<Popover.Root {open} {onOpenChange}>
  <Popover.Trigger>
    {#snippet child({ props })}
      {@render trigger({ props })}
    {/snippet}
  </Popover.Trigger>
  <Popover.Portal>
    <Popover.Content
      class="ui-floating ui-popover-content {contentClass}"
      {side}
      {align}
      {sideOffset}
      collisionPadding={8}
      aria-label={ariaLabel}
      {onOpenAutoFocus}
      {onCloseAutoFocus}
    >
      {@render children()}
    </Popover.Content>
  </Popover.Portal>
</Popover.Root>

<style>
  :global(.ui-popover-content) {
    padding: 8px;
    box-shadow: var(--shadow-sm);
  }
</style>
