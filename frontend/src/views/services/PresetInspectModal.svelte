<script lang="ts">
  import { UiButton, UiCodeEditor, UiDialog, UiTabs } from '../../components/ui';
  import { servicesApi } from '../../modules/services/api';
  import type { MeiliIndex, MeiliSearchResult, S3Bucket, S3Object } from '../../lib/types';

  interface Props {
    open: boolean;
    initialTab?: 'minio' | 'meili';
    onClose: () => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { open, initialTab = 'minio', onClose, onLog }: Props = $props();
  let tab = $state<'minio' | 'meili'>('minio');

  let s3Endpoint = $state('http://127.0.0.1:9100');
  let s3Access = $state('minioadmin');
  let s3Secret = $state('');
  let s3Buckets = $state.raw<S3Bucket[]>([]);
  let s3ActiveBucket = $state('');
  let s3Objects = $state.raw<S3Object[]>([]);

  let meiliEndpoint = $state('http://127.0.0.1:7700');
  let meiliKey = $state('');
  let meiliIndexes = $state.raw<MeiliIndex[]>([]);
  let meiliActiveIdx = $state('');
  let meiliQuery = $state('');
  let meiliResult = $state.raw<MeiliSearchResult | null>(null);

  let busy = $state(false);
  let errMsg = $state('');

  $effect(() => {
    if (open) {
      tab = initialTab;
      errMsg = '';
    }
  });

  async function loadBuckets() {
    busy = true;
    errMsg = '';
    try {
      s3Buckets = await servicesApi.inspectMinIOBuckets(s3Endpoint.trim(), s3Access.trim(), s3Secret);
      onLog('minio', 'ok', `Listed ${s3Buckets.length} bucket(s)`);
    } catch (err) {
      s3Buckets = [];
      s3Objects = [];
      s3ActiveBucket = '';
      errMsg = String(err);
    } finally {
      busy = false;
    }
  }

  async function loadObjects(bucket: string) {
    s3ActiveBucket = bucket;
    busy = true;
    errMsg = '';
    try {
      s3Objects = await servicesApi.inspectMinIOObjects(s3Endpoint.trim(), bucket, '', s3Access.trim(), s3Secret);
    } catch (err) {
      s3Objects = [];
      errMsg = String(err);
    } finally {
      busy = false;
    }
  }

  async function loadIndexes() {
    busy = true;
    errMsg = '';
    try {
      meiliIndexes = await servicesApi.inspectMeilisearchIndexes(meiliEndpoint.trim(), meiliKey);
      if (meiliIndexes.length > 0 && !meiliIndexes.some((idx) => idx.uid === meiliActiveIdx)) {
        meiliActiveIdx = meiliIndexes[0].uid;
      }
      onLog('meilisearch', 'ok', `Listed ${meiliIndexes.length} index(es)`);
    } catch (err) {
      meiliIndexes = [];
      meiliActiveIdx = '';
      meiliResult = null;
      errMsg = String(err);
    } finally {
      busy = false;
    }
  }

  async function runSearch() {
    if (!meiliActiveIdx) return;
    busy = true;
    errMsg = '';
    try {
      meiliResult = await servicesApi.searchMeilisearchIndex(
        meiliEndpoint.trim(),
        meiliActiveIdx,
        meiliQuery,
        meiliKey,
      );
    } catch (err) {
      meiliResult = null;
      errMsg = String(err);
    } finally {
      busy = false;
    }
  }
</script>

<UiDialog {open} {onClose} title="Preset Inspectors (Loopback)" width="680px">
  <div class="pi-stack">
    <UiTabs
      variant="segmented"
      size="sm"
      ariaLabel="Preset inspector type"
      items={[
        { id: 'minio', label: 'MinIO / S3' },
        { id: 'meili', label: 'Meilisearch' },
      ]}
      value={tab}
      onValueChange={(v) => {
        tab = v === 'meili' ? 'meili' : 'minio';
        errMsg = '';
      }}
    />

    {#if tab === 'minio'}
      <div class="pi-row">
        <input
          class="ui-input mono"
          type="text"
          aria-label="S3 endpoint URL"
          placeholder="http://127.0.0.1:9100"
          bind:value={s3Endpoint}
        />
        <input
          class="ui-input mono"
          type="text"
          aria-label="S3 access key"
          placeholder="Access key"
          bind:value={s3Access}
        />
        <input
          class="ui-input mono"
          type="password"
          aria-label="S3 secret key (session only)"
          placeholder="Secret key (session only)"
          bind:value={s3Secret}
        />
        <UiButton variant="primary" size="sm" disabled={busy} onclick={loadBuckets}>List</UiButton>
      </div>
      {#if s3Buckets.length > 0}
        <div class="pi-pills">
          {#each s3Buckets as b (b.name)}
            <UiButton
              size="sm"
              variant={s3ActiveBucket === b.name ? 'primary' : 'default'}
              onclick={() => void loadObjects(b.name)}
            >
              {b.name}
            </UiButton>
          {/each}
        </div>
      {/if}
      {#if s3Objects.length > 0}
        <div class="pi-list mono">
          {#each s3Objects as o (o.key)}
            <div class="pi-obj">
              <span class="truncate">{o.key}</span>
              <span class="muted">{o.size} B</span>
            </div>
          {/each}
        </div>
      {/if}
    {:else}
      <div class="pi-row">
        <input
          class="ui-input mono"
          type="text"
          aria-label="Meilisearch endpoint URL"
          placeholder="http://127.0.0.1:7700"
          bind:value={meiliEndpoint}
        />
        <input
          class="ui-input mono"
          type="password"
          aria-label="Meilisearch API key (optional, session only)"
          placeholder="API key (optional, session only)"
          bind:value={meiliKey}
        />
        <UiButton variant="primary" size="sm" disabled={busy} onclick={loadIndexes}>Indexes</UiButton>
      </div>
      {#if meiliIndexes.length > 0}
        <div class="pi-pills">
          {#each meiliIndexes as idx (idx.uid)}
            <UiButton
              size="sm"
              variant={meiliActiveIdx === idx.uid ? 'primary' : 'default'}
              onclick={() => (meiliActiveIdx = idx.uid)}
            >
              {idx.uid}
            </UiButton>
          {/each}
        </div>
        <div class="pi-row">
          <input
            class="ui-input"
            type="text"
            aria-label="Meilisearch search query"
            placeholder="Search query…"
            bind:value={meiliQuery}
          />
          <UiButton size="sm" disabled={busy || !meiliActiveIdx} onclick={runSearch}>Search</UiButton>
        </div>
      {/if}
      {#if meiliResult}
        <div class="mono muted pi-meta">
          {meiliResult.estimatedTotalHits} hit(s) · {meiliResult.processingTimeMs} ms
        </div>
        <UiCodeEditor
          ariaLabel="Meilisearch search hits"
          lang="json"
          readOnly={true}
          maxHeight="240px"
          value={JSON.stringify(meiliResult.hits, null, 2)}
        />
      {/if}
    {/if}

    {#if errMsg}
      <div class="field-error" role="alert">{errMsg}</div>
    {/if}
  </div>
</UiDialog>

<style>
  .pi-stack {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .pi-row {
    display: flex;
    gap: 8px;
    align-items: center;
  }
  .pi-row input {
    flex: 1;
    min-width: 0;
  }
  .pi-pills {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
  .pi-list {
    max-height: 220px;
    overflow-y: auto;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    padding: 4px 8px;
    font-size: 0.7857rem;
  }
  .pi-obj {
    display: flex;
    justify-content: space-between;
    gap: 10px;
    padding: 3px 0;
    border-bottom: 1px solid var(--border);
  }
  .pi-meta {
    font-size: 0.7857rem;
  }
</style>
