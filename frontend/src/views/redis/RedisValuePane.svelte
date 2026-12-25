<script lang="ts">
  import { onMount } from 'svelte';
  import { UiButton, UiCodeEditor, UiEmptyState, UiTabs } from '../../components/ui';
  import type { RedisKeyDetail } from '../../lib/types';
  import { pluginsApi, type PluginInfo } from '../../modules/plugins/api';
  import type { RedisConnection } from '../../modules/redis/api';
  import { redisApi } from '../../modules/redis/api';
  import RedisCollectionEditor from './RedisCollectionEditor.svelte';
  import {
    formatStringDisplay,
    isCollectionType,
    STRING_VIEW_TABS,
    VIEWER_PREVIEW_LIMIT,
    type RedisStringViewMode,
  } from './redisHelpers';

  interface Props {
    activeConn: RedisConnection | null;
    detail: RedisKeyDetail | null;
    inspecting: boolean;
    renameVal: string;
    ttlVal: string;
    onRenameValChange: (val: string) => void;
    onTtlValChange: (val: string) => void;
    onRename: () => void;
    onUpdateTTL: () => void;
    onRefreshKey: (key: string) => void;
    onCopy: (text: string, msg: string) => void;
    onLog: (source: string, level: string, message: string) => void;
    onGuardMutation: (
      title: string,
      message: string,
      confirmLabel: string,
      run: (confirmProd: boolean) => Promise<void>,
    ) => void;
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
    onRefreshKey,
    onCopy,
    onLog,
    onGuardMutation,
  }: Props = $props();

  let stringMode = $state<RedisStringViewMode>('raw');
  let draftValue = $state('');
  let dirty = $state(false);
  let saving = $state(false);
  let formatting = $state(false);
  let saveErr = $state('');
  let readonlyFormatted = $state('');
  let redisFormatterPlugin = $state.raw<PluginInfo | null>(null);
  let lastKeySig = '';

  const canWrite = $derived(Boolean(activeConn && !activeConn.readOnly));
  const isTruncatedString = $derived(
    Boolean(detail && detail.type === 'string' && detail.value.length > VIEWER_PREVIEW_LIMIT),
  );

  onMount(async () => {
    try {
      const list = await pluginsApi.listPlugins();
      redisFormatterPlugin =
        list.find(
          (p) =>
            p.approved &&
            p.running &&
            Array.isArray(p.manifest.capabilities) &&
            p.manifest.capabilities.includes('formatter:redis'),
        ) ?? null;
    } catch {
      redisFormatterPlugin = null;
    }
  });

  async function formatWithPlugin() {
    if (!detail || !redisFormatterPlugin || formatting || detail.type !== 'string') return;
    formatting = true;
    saveErr = '';
    try {
      const formatted = await redisApi.formatRedisWithPlugin(
        redisFormatterPlugin.manifest.id,
        dirty ? draftValue : readonlyFormatted || detail.value,
      );
      if (canWrite && !isTruncatedString) {
        draftValue = formatted;
        dirty = formatted !== detail.value;
      } else {
        readonlyFormatted = formatted;
      }
      onLog('redis', 'ok', `Formatted via plugin "${redisFormatterPlugin.manifest.name}"`);
    } catch (err) {
      saveErr = String(err);
      onLog('redis', 'err', saveErr);
    } finally {
      formatting = false;
    }
  }

  $effect(() => {
    const sig = detail ? `${detail.key}|${detail.type}|${detail.value}` : '';
    if (sig !== lastKeySig) {
      lastKeySig = sig;
      dirty = false;
      readonlyFormatted = '';
      saveErr = '';
      if (detail?.type === 'string') {
        const trimmed = detail.value.trim();
        const looksJson =
          (trimmed.startsWith('{') && trimmed.endsWith('}')) || (trimmed.startsWith('[') && trimmed.endsWith(']'));
        if (looksJson) {
          const check = formatStringDisplay(detail.value, 'json');
          stringMode = check.invalidJson ? 'raw' : 'json';
        } else {
          stringMode = 'raw';
        }
        draftValue = detail.value;
      }
    }
  });

  const stringDisplay = $derived.by(() => {
    if (!detail || detail.type !== 'string') {
      return { text: '', lang: 'text' as const, invalidJson: false, truncated: false };
    }
    if ((dirty || readonlyFormatted) && stringMode !== 'hex') {
      return {
        text: dirty ? draftValue : readonlyFormatted,
        lang: stringMode === 'json' ? ('json' as const) : ('text' as const),
        invalidJson: false,
        truncated: false,
      };
    }
    return formatStringDisplay(dirty ? draftValue : detail.value, stringMode);
  });

  function switchStringMode(next: RedisStringViewMode) {
    if (next === stringMode) return;
    if (dirty && next !== 'hex') {
      const formatted = formatStringDisplay(draftValue, next);
      if (!formatted.invalidJson) draftValue = formatted.text;
    }
    stringMode = next;
  }

  function saveStringValue() {
    if (!activeConn || !detail || activeConn.readOnly || !dirty || saving || isTruncatedString) return;
    const connId = activeConn.id;
    const key = detail.key;
    const nextVal = draftValue;
    const ttlSecs = detail.ttlMs > 0 ? Math.ceil(detail.ttlMs / 1000) : 0;
    onGuardMutation(
      `Save string key "${key}"?`,
      `Overwrite "${key}" on "${activeConn.label}" [${activeConn.env}]?`,
      'Save value',
      async (confirmProd) => {
        saving = true;
        saveErr = '';
        try {
          await redisApi.redisSetKey(connId, key, nextVal, ttlSecs, confirmProd);
          dirty = false;
          onLog('redis', 'ok', `Saved string key "${key}"`);
          onRefreshKey(key);
        } catch (err) {
          saveErr = String(err);
        } finally {
          saving = false;
        }
      },
    );
  }
</script>

{#if detail}
  <div class="key-meta-bar">
    <span class="mono key-meta-name" title={detail.key}>{detail.key}</span>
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
{:else if isCollectionType(detail.type)}
  <RedisCollectionEditor
    conn={activeConn}
    keyName={detail.key}
    keyType={detail.type}
    {onCopy}
    {onLog}
    {onGuardMutation}
  />
{:else if detail.type === 'string'}
  <div class="str-bar">
    <UiTabs
      variant="segmented"
      size="sm"
      ariaLabel="String viewer format"
      items={STRING_VIEW_TABS}
      value={stringMode}
      onValueChange={(v) => switchStringMode(v as RedisStringViewMode)}
    />
    <span class="mono muted str-meta">
      {detail.value.length} chars
      {#if stringDisplay.invalidJson}
        · invalid JSON (showing raw)
      {:else if isTruncatedString}
        · preview truncated at 64 KiB
      {/if}
    </span>
    {#if redisFormatterPlugin && !isTruncatedString}
      <UiButton
        size="sm"
        variant="ghost"
        icon="code"
        loading={formatting}
        disabled={formatting}
        title={`Format with ${redisFormatterPlugin.manifest.name}`}
        onclick={() => void formatWithPlugin()}
      >
        Format Redis
      </UiButton>
    {/if}
    {#if canWrite && stringMode !== 'hex' && !isTruncatedString}
      <div class="str-actions">
        {#if dirty}
          <UiButton
            size="sm"
            variant="ghost"
            disabled={saving}
            onclick={() => {
              draftValue = detail.value;
              dirty = false;
              saveErr = '';
            }}
          >
            Revert
          </UiButton>
        {/if}
        <UiButton size="sm" variant="primary" disabled={!dirty || saving} loading={saving} onclick={saveStringValue}>
          Save
        </UiButton>
      </div>
    {/if}
  </div>
  {#if saveErr}
    <div class="inline-banner err" role="alert">
      <span class="err-msg">{saveErr}</span>
      <UiButton variant="icon" size="sm" icon="close" ariaLabel="Dismiss save error" onclick={() => (saveErr = '')} />
    </div>
  {/if}
  <UiCodeEditor
    value={stringDisplay.text}
    lang={stringDisplay.lang}
    readOnly={!canWrite || stringMode === 'hex' || isTruncatedString}
    ariaLabel="Redis string value"
    onSave={saveStringValue}
    onchange={(next) => {
      if (stringMode === 'hex' || !canWrite || isTruncatedString) return;
      draftValue = next;
      dirty = next !== detail.value;
    }}
  />
{:else}
  <UiCodeEditor value={detail.value} lang="json" readOnly ariaLabel="Redis key preview" />
{/if}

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
  .str-bar {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 5px 12px;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
    flex: none;
    flex-wrap: wrap;
  }
  .str-meta {
    font-size: 0.7857rem;
  }
  .str-actions {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    margin-left: auto;
  }
  .err-msg {
    flex: 1;
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .viewer-skel-wrap {
    padding: 14px;
  }
  .viewer-skel {
    height: 160px;
    width: 100%;
  }
</style>
