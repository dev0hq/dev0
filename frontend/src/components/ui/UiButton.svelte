<script lang="ts">
  import type { Snippet } from 'svelte';
  import Icon from '../Icon.svelte';

  interface Props {
    variant?: 'default' | 'primary' | 'ghost' | 'danger' | 'icon';
    size?: 'md' | 'sm';
    type?: 'button' | 'submit' | 'reset';
    icon?: string;
    iconRight?: string;
    iconSize?: number;
    active?: boolean;
    disabled?: boolean;
    loading?: boolean;
    title?: string;
    ariaLabel?: string;
    ariaPressed?: boolean;
    className?: string;
    onclick?: (e: MouseEvent) => void;
    children?: Snippet;
  }

  let {
    variant = 'default',
    size = 'md',
    type = 'button',
    icon,
    iconRight,
    iconSize,
    active = false,
    disabled = false,
    loading = false,
    title,
    ariaLabel,
    ariaPressed,
    className = '',
    onclick,
    children,
  }: Props = $props();

  const resolvedIconSize = $derived(
    iconSize ?? (variant === 'icon' ? (size === 'sm' ? 13 : 15) : size === 'sm' ? 13 : 14),
  );

  const classes = $derived(
    variant === 'icon'
      ? `btn-icon ${size === 'sm' ? 'sm' : ''} ${active ? 'active' : ''} ${className}`
      : `btn ${variant === 'primary' ? 'btn-primary' : variant === 'ghost' ? 'btn-ghost' : variant === 'danger' ? 'btn-danger' : ''} ${size === 'sm' ? 'btn-sm' : ''} ${className}`,
  );
</script>

<button
  {type}
  class={classes}
  disabled={disabled || loading}
  aria-label={ariaLabel}
  aria-pressed={ariaPressed}
  aria-busy={loading || undefined}
  {title}
  {onclick}
>
  {#if loading}
    <span class="ui-btn-spin" aria-hidden="true"></span>
  {:else if icon}
    <Icon name={icon} size={resolvedIconSize} />
  {/if}
  {#if children && variant !== 'icon'}
    {@render children()}
  {/if}
  {#if iconRight && variant !== 'icon' && !loading}
    <Icon name={iconRight} size={resolvedIconSize} />
  {/if}
</button>

<style>
  .ui-btn-spin {
    width: 12px;
    height: 12px;
    border-radius: var(--radius-full);
    border: 1.75px solid currentColor;
    border-top-color: transparent;
    flex: none;
  }
  @media (prefers-reduced-motion: no-preference) {
    @keyframes uiBtnSpin {
      to {
        transform: rotate(360deg);
      }
    }
    .ui-btn-spin {
      animation: uiBtnSpin 0.7s linear infinite;
    }
  }
</style>
