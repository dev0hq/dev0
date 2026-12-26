<script lang="ts">
  import { UiButton } from '../../components/ui';

  interface Props {
    keyName: string;
    canWrite: boolean;
    renameVal: string;
    ttlVal: string;
    onRenameValChange: (val: string) => void;
    onTtlValChange: (val: string) => void;
    onRename: () => void;
    onUpdateTTL: () => void;
  }

  let { keyName, canWrite, renameVal, ttlVal, onRenameValChange, onTtlValChange, onRename, onUpdateTTL }: Props =
    $props();
</script>

<div class="key-meta-bar">
  <span class="mono key-meta-name" title={keyName}>{keyName}</span>
  {#if canWrite}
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
          disabled={!renameVal.trim() || renameVal.trim() === keyName}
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

<style>
  .key-meta-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    padding: 6px 12px;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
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
</style>
