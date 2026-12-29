<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiSelect, UiStatusDot } from '../../components/ui';
  import { coreApi } from '../../lib/coreApi';
  import { copyText } from '../../lib/ui';
  import type { ShareProviderStatus, ShareTunnelInfo, Site } from '../../lib/types';
  import { sitesApi } from '../../modules/sites/api';

  interface Props {
    selected: Site;
    shareTunnels: ShareTunnelInfo[];
    shareProvider: string;
    shareProviderStatuses?: ShareProviderStatus[];
    shareStarting?: boolean;
    shareError?: string;
    splitTop?: boolean;
    onShareProviderChange: (v: string) => void;
    onStartShare: () => void;
    onRefresh: () => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  const FALLBACK_PROVIDERS = ['cloudflared', 'ngrok', 'zrok', 'localtunnel'];

  let {
    selected,
    shareTunnels,
    shareProvider,
    shareProviderStatuses = [],
    shareStarting = false,
    shareError = '',
    splitTop = false,
    onShareProviderChange,
    onStartShare,
    onRefresh,
    onLog,
  }: Props = $props();

  const providerItems = $derived(
    shareProviderStatuses.length > 0
      ? shareProviderStatuses.map((s) => ({
          value: s.name,
          label: s.installed ? s.name : `${s.name} (not installed)`,
        }))
      : FALLBACK_PROVIDERS.map((p) => ({ value: p, label: p })),
  );

  const selectedStatus = $derived(shareProviderStatuses.find((s) => s.name === shareProvider) ?? null);
  const providerMissing = $derived(selectedStatus !== null && !selectedStatus.installed);

  function isSafeHttpUrl(raw: string): boolean {
    try {
      const u = new URL(raw);
      return u.protocol === 'https:' || u.protocol === 'http:';
    } catch {
      return false;
    }
  }

  function statusTone(t: ShareTunnelInfo): 'ok' | 'warn' | 'err' | 'idle' {
    if (t.status === 'error' || t.lastError) return 'err';
    if (t.status === 'live') return 'ok';
    if (t.status === 'starting') return 'warn';
    return 'idle';
  }

  async function copyUrl(url: string) {
    const ok = await copyText(url);
    onLog('share', ok ? 'ok' : 'err', ok ? `Copied ${url}` : `Failed to copy ${url}`);
  }
</script>

<section class={['wb-section', splitTop && 'share-split']}>
  <div class="section-head">
    <h2 class="section-title">HTTPS share tunnel</h2>
    <span class="mono muted sec-meta">{selected.domain}</span>
  </div>

  <div class="row-wrap form-row">
    <UiSelect
      items={providerItems}
      value={shareProvider}
      compact={true}
      mono={true}
      disabled={shareStarting}
      ariaLabel="Share tunnel provider"
      onValueChange={onShareProviderChange}
    />
    <button
      class="btn btn-sm btn-primary"
      type="button"
      disabled={shareStarting || providerMissing}
      onclick={onStartShare}
    >
      <Icon name="play" size={12} />
      <span>{shareStarting ? 'Starting…' : 'Start share'}</span>
    </button>
  </div>

  {#if providerMissing && selectedStatus}
    <p class="share-hint mono">
      <code>{selectedStatus.binaryName}</code> is not in PATH.{#if selectedStatus.installHint}
        Install with: {selectedStatus.installHint}{/if}
    </p>
  {/if}

  {#if shareError}
    <div class="share-error mono" role="alert">{shareError}</div>
  {/if}

  {#if shareTunnels.length === 0}
    <p class="empty-hint">No active share tunnels for {selected.domain}.</p>
  {:else}
    <div class="flat-list">
      {#each shareTunnels as t (t.site)}
        <div class="list-row watcher-row">
          <UiStatusDot tone={statusTone(t)} pulse={t.status === 'starting'} />
          <div class="list-row-main">
            {#if t.publicUrl && isSafeHttpUrl(t.publicUrl)}
              <button
                class="link-btn mono"
                type="button"
                title="Open {t.publicUrl}"
                onclick={() => void coreApi.openURL(t.publicUrl).catch((err) => onLog('share', 'err', String(err)))}
              >
                {t.publicUrl}
              </button>
            {:else if t.status === 'starting'}
              <span class="mono list-row-title">Connecting via {t.provider}…</span>
            {:else}
              <span class="mono list-row-title">{t.status}</span>
            {/if}
            <span class="mono muted list-row-sub">
              {t.provider} · {t.localUrl}{t.pid > 0 ? ` · PID ${t.pid}` : ''}
            </span>
            {#if t.lastError}
              <span class="err-hint">{t.lastError}</span>
            {/if}
          </div>
          <div class="row-gap-sm">
            {#if t.publicUrl}
              <button
                class="btn-icon"
                type="button"
                title="Copy URL"
                aria-label="Copy {t.publicUrl}"
                onclick={() => void copyUrl(t.publicUrl)}
              >
                <Icon name="copy" size={13} />
              </button>
            {/if}
            <button
              class="btn-icon"
              type="button"
              title={t.status === 'starting' || t.status === 'live' ? 'Stop tunnel' : 'Dismiss'}
              aria-label="Stop tunnel for {t.site}"
              onclick={() =>
                sitesApi
                  .stopShareTunnel(t.site)
                  .then(onRefresh)
                  .catch((err) => onLog('share', 'err', String(err)))}
            >
              <Icon name="stop" size={13} />
            </button>
          </div>
        </div>
      {/each}
    </div>
  {/if}
</section>

<style>
  .share-hint {
    margin: 0;
    font-size: 0.7857rem;
    color: var(--muted);
    overflow-wrap: anywhere;
  }
  .share-error {
    padding: 8px 10px;
    border-radius: var(--radius-md);
    border: 1px solid var(--red);
    background: var(--bg-deep);
    color: var(--red);
    font-size: 0.7857rem;
    overflow-wrap: anywhere;
  }
</style>
