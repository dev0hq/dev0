<script lang="ts">
  import type { Snippet } from 'svelte';

  interface Props {
    title: string;
    titleTag?: 'h1' | 'h2' | 'span';
    className?: string;
    meta?: Snippet;
    center?: Snippet;
    actions?: Snippet;
  }

  let { title, titleTag = 'h1', className = '', meta, center, actions }: Props = $props();
</script>

<header class="wb-toolbar {className}">
  {#if titleTag === 'h1'}
    <h1 class="wb-toolbar-title">{title}</h1>
  {:else if titleTag === 'h2'}
    <h2 class="wb-toolbar-title">{title}</h2>
  {:else}
    <span class="wb-toolbar-title">{title}</span>
  {/if}
  {#if meta}
    <span class="wb-toolbar-sep" aria-hidden="true"></span>
    <div class="wb-toolbar-meta">
      {@render meta()}
    </div>
  {/if}
  {#if center}
    <div class="wb-toolbar-center">
      {@render center()}
    </div>
  {/if}
  <div class="wb-toolbar-spacer"></div>
  {#if actions}
    <div class="wb-toolbar-actions">
      {@render actions()}
    </div>
  {/if}
</header>

<style>
  .wb-toolbar-center {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
  }
</style>
