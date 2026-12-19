<script lang="ts">
  import { Tooltip } from 'bits-ui';
  import type { Snippet } from 'svelte';

  interface Props {
    content: string;
    side?: 'top' | 'right' | 'bottom' | 'left';
    align?: 'start' | 'center' | 'end';
    sideOffset?: number;
    disabled?: boolean;
    child: Snippet<[{ props: Record<string, unknown> }]>;
  }

  let { content, side = 'right', align = 'center', sideOffset = 8, disabled = false, child }: Props = $props();
</script>

<Tooltip.Root {disabled}>
  <Tooltip.Trigger {child} />
  {#if content && !disabled}
    <Tooltip.Portal>
      <Tooltip.Content class="ui-tooltip" {side} {align} {sideOffset} collisionPadding={8}>
        {content}
      </Tooltip.Content>
    </Tooltip.Portal>
  {/if}
</Tooltip.Root>
