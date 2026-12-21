<script lang="ts">
  import { UiButton, UiEmptyState } from '../../components/ui';
  import type { DBConnection, RedisKeyDetail } from '../../lib/types';
  import { VIEWER_PREVIEW_LIMIT } from './redisHelpers';

  interface Props {
    activeConn: DBConnection | null;
    detail: RedisKeyDetail | null;
    inspecting: boolean;
    renameVal: string;
    ttlVal: string;
    onRenameValChange: (val: string) => void;
    onTtlValChange: (val: string) => void;
    onRename: () => void;
    onUpdateTTL: () => void;
  }

  let {
    activeConn,
    detail,
    inspecting,
    renameVal,
    ttlVal,
    onRenameValChange,
    onTtlValChange,
    onRename,
    onUpdateTTL,
  }: Props = $props();

  const detailPreview = $derived.by(() => {
    if (!detail) return 'Select a key from SCAN results to preview its formatted value.';
    if (detail.value.length <= VIEWER_PREVIEW_LIMIT) return detail.value;
    return `${detail.value.slice(0, VIEWER_PREVIEW_LIMIT)}\n\n… (preview truncated at 64 KiB of ${detail.value.length} chars; use Copy for full value)`;
  });
</script>

{#if detail}
  <div class="key-meta-bar">
    <span class="mono key-meta-name" title={detail.key}>{detail.key}</span>
    {#if activeConn && !activeConn.readOnly}
      <div class="meta-controls">
        <form
          class="inline-ctl"
          onsubmit={(e) => {
            e.preventDefault();
            onRename();
          }}
        >
          <input
            class="ui-input mono meta-in rename-in"
            aria-label="Rename key"
            placeholder="Rename to…"
            value={renameVal}
            oninput={(e) => onRenameValChange((e.currentTarget as HTMLInputElement).value)}
          />
          <UiButton
            variant="icon"
            size="sm"
            type="submit"
            icon="check"
            disabled={!renameVal.trim() || renameVal.trim() === detail.key}
            title="Apply rename"
            ariaLabel="Rename key"
          />
        </form>
        <form
          class="inline-ctl"
          onsubmit={(e) => {
            e.preventDefault();
            onUpdateTTL();
          }}
        >
          <input
            class="ui-input mono meta-in ttl-in"
            type="number"
            aria-label="TTL seconds"
            placeholder="TTL (s)"
            value={ttlVal}
            oninput={(e) => onTtlValChange((e.currentTarget as HTMLInputElement).value)}
          />
          <UiButton
            variant="icon"
            size="sm"
            type="submit"
            icon="check"
            disabled={ttlVal.trim() === ''}
            title="Set TTL (-1 to persist)"
            ariaLabel="Set TTL"
          />
        </form>
      </div>
    {/if}
  </div>
{/if}

{#if inspecting && !detail}
  <div class="viewer-skel-wrap">
    <div class="skel viewer-skel"></div>
  </div>
{:else if !detail}
  <UiEmptyState
    centered
    icon="key"
    title="No key selected"
    description="Run SCAN and select a key from the sidebar to inspect its value."
  />
{:else}
  <pre class="redis-viewer">{detailPreview}</pre>
{/if}

<style>
  .key-meta-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    padding: 6px 12px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-ctx);
    flex: none;
    min-width: 0;
  }
  .key-meta-name {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-size: 0.8571rem;
    color: var(--text);
  }
  .meta-controls {
    display: flex;
    align-items: center;
    gap: 8px;
    flex: none;
  }
  .inline-ctl {
    display: inline-flex;
    align-items: center;
    gap: 3px;
  }
  .meta-in {
    height: var(--input-h-sm);
    font-size: 0.8571rem;
    padding: 0 7px;
  }
  .rename-in {
    width: 140px;
  }
  .ttl-in {
    width: 82px;
  }
  .viewer-skel-wrap {
    padding: 14px;
  }
  .viewer-skel {
    height: 160px;
    width: 100%;
  }
  .redis-viewer {
    margin: 0;
    padding: 12px 14px;
    flex: 1;
    min-height: 0;
    background: var(--bg-deep);
    color: var(--term-text);
    font-family: var(--font-mono);
    font-size: 0.8571rem;
    line-height: 1.5;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
    overflow: auto;
  }
</style>
