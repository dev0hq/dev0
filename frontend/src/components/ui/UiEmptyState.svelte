<script lang="ts">
  import type { Snippet } from 'svelte';
  import Icon from '../Icon.svelte';

  interface Props {
    icon?: string;
    title: string;
    description?: string;
    centered?: boolean;
    action?: Snippet;
  }

  let { icon, title, description, centered = false, action }: Props = $props();
</script>

<div class={['wb-empty', { centered: Boolean(centered) }]}>
  {#if icon}
    <span class="wb-empty-icon" aria-hidden="true">
      <Icon name={icon} size={20} />
    </span>
  {/if}
  <p class="wb-empty-title">{title}</p>
  {#if description}
    <p class="wb-empty-desc">{description}</p>
  {/if}
  {#if action}
    <div class="wb-empty-act">
      {@render action()}
    </div>
  {/if}
</div>

<style>
  .wb-empty-icon {
    width: 34px;
    height: 34px;
    border-radius: var(--radius-md);
    border: 1px solid var(--border);
    background: var(--surface);
    color: var(--muted);
    display: grid;
    place-items: center;
  }
  .wb-empty-act {
    margin-top: 2px;
  }
</style>
