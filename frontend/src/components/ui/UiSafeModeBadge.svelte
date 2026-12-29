<script lang="ts">
  import Icon from '../Icon.svelte';
  import UiTooltip from './UiTooltip.svelte';

  interface Props {
    enabled: boolean;
    detail?: string;
    side?: 'top' | 'right' | 'bottom' | 'left';
    compact?: boolean;
    ariaLabel?: string;
    onclick?: (e: MouseEvent) => void;
  }

  let { enabled, detail, side = 'bottom', compact = true, ariaLabel, onclick }: Props = $props();

  const statusText = $derived(enabled ? 'Safe Mode ON' : 'Safe Mode OFF');
  const tooltipText = $derived(detail ? `${statusText}: ${detail}` : statusText);
  const resolvedAriaLabel = $derived(ariaLabel ?? tooltipText);
</script>

<UiTooltip content={tooltipText} {side}>
  {#snippet child({ props })}
    <button
      {...props}
      type="button"
      class={[
        'ui-safe-badge',
        { compact: Boolean(compact), 'safe-on': Boolean(enabled), 'safe-off': Boolean(!enabled) },
      ]}
      aria-label={resolvedAriaLabel}
      {onclick}
    >
      <Icon name={enabled ? 'shield' : 'alert-triangle'} size={14} />
      {#if !compact}
        <span class="ui-safe-label">{statusText}</span>
      {/if}
    </button>
  {/snippet}
</UiTooltip>

<style>
  .ui-safe-badge {
    min-width: 28px;
    min-height: 28px;
    padding: 0 8px;
    border-radius: var(--radius-sm);
    border: 1px solid transparent;
    background: transparent;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 5px;
    flex: none;
    font-size: 0.8571rem;
    font-weight: 600;
    line-height: 1;
    white-space: nowrap;
  }

  .ui-safe-badge.compact {
    width: 28px;
    padding: 0;
  }

  .ui-safe-badge.safe-on {
    color: var(--teal);
  }

  .ui-safe-badge.safe-on:hover,
  .ui-safe-badge.safe-on:focus-visible {
    background: var(--surface-2);
  }

  .ui-safe-badge.safe-off {
    color: var(--red);
    background: var(--red-bg);
    border-color: var(--red-border);
  }

  .ui-safe-badge.safe-off:hover,
  .ui-safe-badge.safe-off:focus-visible {
    background: color-mix(in srgb, var(--red-bg) 86%, var(--red));
    border-color: var(--red);
  }

  .ui-safe-label {
    font-family: var(--font-ui);
  }
</style>
