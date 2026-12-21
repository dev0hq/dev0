<script lang="ts">
  interface Props {
    headers: Array<[string, string]>;
    emptyText?: string;
  }

  let { headers, emptyText = '' }: Props = $props();
</script>

<div class="http-hdr-scroll">
  {#if headers.length === 0 && emptyText}
    <div class="empty-note muted">{emptyText}</div>
  {:else}
    {#each headers as [k, v] (k)}
      <div class="kv-row mono hdr-line">
        <span class="hdr-key">{k}</span>
        <span class="hdr-val">{v}</span>
      </div>
    {/each}
  {/if}
</div>

<style>
  .http-hdr-scroll {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
    padding: 4px 14px;
    background: var(--bg-deep);
  }
  .hdr-line {
    display: grid;
    grid-template-columns: minmax(110px, 32%) minmax(0, 1fr);
    gap: 10px;
    align-items: start;
    font-size: 0.8571rem;
    overflow-wrap: anywhere;
  }
  .hdr-key {
    color: var(--muted);
    font-weight: 600;
  }
  .hdr-val {
    color: var(--term-text);
  }
  .empty-note {
    padding: 12px 0;
    font-size: 0.8571rem;
  }
</style>
