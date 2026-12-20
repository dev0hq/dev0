<script lang="ts">
  import type { Snippet } from 'svelte';

  interface Props {
    label: string;
    forId?: string;
    hint?: string;
    error?: string;
    required?: boolean;
    className?: string;
    headerRight?: Snippet;
    children: Snippet;
  }

  let { label, forId, hint, error, required = false, className = '', headerRight, children }: Props = $props();
</script>

<div class="form-field {className}">
  <div class="form-field-head">
    {#if forId}
      <label class="form-label" for={forId}>
        {label}{#if required}<span class="form-req" aria-hidden="true">*</span>{/if}
      </label>
    {:else}
      <span class="form-label">
        {label}{#if required}<span class="form-req" aria-hidden="true">*</span>{/if}
      </span>
    {/if}
    {#if headerRight}
      {@render headerRight()}
    {/if}
  </div>
  {@render children()}
  {#if error}
    <span class="field-error" role="alert">{error}</span>
  {:else if hint}
    <span class="form-hint">{hint}</span>
  {/if}
</div>

<style>
  .form-field-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }
  .form-req {
    color: var(--red);
    margin-left: 2px;
  }
</style>
