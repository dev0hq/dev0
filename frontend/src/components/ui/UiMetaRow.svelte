<script lang="ts">
  import type { Snippet } from 'svelte';

  export interface UiMetaItem {
    label: string;
    tone?: 'default' | 'muted' | 'ok' | 'warn' | 'err';
    mono?: boolean;
    title?: string;
  }

  type RawMetaItem = string | UiMetaItem | null | undefined | false;

  interface Props {
    items?: RawMetaItem[];
    gap?: 'sm' | 'md';
    mono?: boolean;
    wrap?: boolean;
    className?: string;
    children?: Snippet;
  }

  let { items = [], gap = 'sm', mono = false, wrap = false, className = '', children }: Props = $props();

  const normalized = $derived<UiMetaItem[]>(
    items
      .filter((item): item is string | UiMetaItem => Boolean(item))
      .map((item) => (typeof item === 'string' ? { label: item } : item))
      .filter((item) => item.label.trim().length > 0),
  );
</script>

<span class={[`ui-meta-row gap-${gap} ${className}`, { mono: Boolean(mono), wrap: Boolean(wrap) }]}>
  {#if children}
    {@render children()}
  {:else}
    {#each normalized as item, i (`${i}-${item.label}`)}
      <span
        class={[
          'ui-meta-item',
          {
            mono: Boolean(item.mono),
            'tone-default': Boolean(item.tone === 'default'),
            'tone-ok': Boolean(item.tone === 'ok'),
            'tone-warn': Boolean(item.tone === 'warn'),
            'tone-err': Boolean(item.tone === 'err'),
          },
        ]}
        title={item.title}
      >
        {item.label}
      </span>
    {/each}
  {/if}
</span>

<style>
  .ui-meta-row {
    display: inline-flex;
    align-items: center;
    min-width: 0;
    font-size: 0.8571rem;
    color: var(--muted);
    line-height: 1.3;
  }

  .ui-meta-row.gap-sm {
    gap: 8px;
  }

  .ui-meta-row.gap-md {
    gap: 12px;
  }

  .ui-meta-row.wrap {
    flex-wrap: wrap;
    row-gap: 4px;
  }

  .ui-meta-item {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .ui-meta-item.tone-default {
    color: var(--text-2);
  }

  .ui-meta-item.tone-ok {
    color: var(--teal);
  }

  .ui-meta-item.tone-warn {
    color: var(--accent);
  }

  .ui-meta-item.tone-err {
    color: var(--red);
  }
</style>
