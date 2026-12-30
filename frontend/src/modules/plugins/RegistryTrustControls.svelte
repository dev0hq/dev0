<script lang="ts">
  import { UiButton, UiSelect } from '../../components/ui';
  import type { RegistryBookmark, RegistrySignatureMode, RegistryTrustSummary } from './api';

  const verifyModeItems = [
    { value: 'any', label: 'Any signed (Ed25519 / Cosign)' },
    { value: 'ed25519', label: 'Ed25519 only' },
    { value: 'cosign', label: 'Cosign / Sigstore only' },
  ];

  let {
    indexUrl = $bindable(''),
    pinnedKey = $bindable(''),
    verifyMode = $bindable<RegistrySignatureMode>('any'),
    cosignPem = $bindable(''),
    cosignBundleUrl = $bindable(''),
    cosignBundleJson = $bindable(''),
    trustSummary = null,
    bookmarks = [],
    officialPreset = null,
    loading = false,
    onLoad,
    onSelectPreset,
    onSaveBookmark,
    onDeleteBookmark,
    onRequestResetPin,
  }: {
    indexUrl: string;
    pinnedKey: string;
    verifyMode: RegistrySignatureMode;
    cosignPem: string;
    cosignBundleUrl: string;
    cosignBundleJson: string;
    trustSummary: RegistryTrustSummary | null;
    bookmarks: RegistryBookmark[];
    officialPreset: RegistryBookmark | null;
    loading: boolean;
    onLoad: () => void;
    onSelectPreset: (url: string) => void;
    onSaveBookmark: (name: string, url: string) => void;
    onDeleteBookmark: (id: string) => void;
    onRequestResetPin: (bookmark: RegistryBookmark) => void;
  } = $props();

  let bookmarkName = $state('');
  let showBookmarkForm = $state(false);
  let showCosignFields = $state(false);

  function shortHash(sha?: string): string {
    if (!sha) return '—';
    return sha.length > 16 ? `${sha.slice(0, 12)}…${sha.slice(-4)}` : sha;
  }

  function submitBookmark() {
    const cleanUrl = indexUrl.trim();
    if (!cleanUrl) return;
    let fallback = 'Custom registry';
    try {
      fallback = new URL(cleanUrl).hostname || fallback;
    } catch {
      // keep fallback
    }
    onSaveBookmark(bookmarkName.trim() || fallback, cleanUrl);
    bookmarkName = '';
    showBookmarkForm = false;
  }
</script>

<div class="rtc-toolbar">
  <input
    class="rtc-input mono"
    type="url"
    placeholder="https://registry.example.com/index.json or file:///path/to/index.json"
    aria-label="Registry index URL"
    bind:value={indexUrl}
    onkeydown={(e) => {
      if (e.key === 'Enter' && indexUrl.trim()) onLoad();
    }}
  />
  <UiButton size="sm" variant="primary" icon="download" {loading} disabled={!indexUrl.trim()} onclick={onLoad}>
    Load index
  </UiButton>
  <UiButton
    size="sm"
    variant="ghost"
    icon="plus"
    disabled={!indexUrl.trim()}
    onclick={() => (showBookmarkForm = !showBookmarkForm)}
  >
    Save
  </UiButton>
</div>

{#if showBookmarkForm}
  <form
    class="rtc-bm-form"
    onsubmit={(e) => {
      e.preventDefault();
      submitBookmark();
    }}
  >
    <input
      class="rtc-input"
      type="text"
      aria-label="Registry bookmark name"
      placeholder="Bookmark name (e.g. Team Registry)"
      bind:value={bookmarkName}
    />
    <UiButton type="submit" size="sm" variant="primary" disabled={!indexUrl.trim()}>Save bookmark</UiButton>
    <UiButton size="sm" variant="ghost" onclick={() => (showBookmarkForm = false)}>Cancel</UiButton>
  </form>
{/if}

<div class="rtc-presets">
  {#if officialPreset}
    <UiButton
      size="sm"
      variant={indexUrl.trim() === officialPreset.url ? 'default' : 'ghost'}
      icon="globe"
      onclick={() => onSelectPreset(officialPreset.url)}
    >
      {officialPreset.name}
    </UiButton>
  {/if}
  {#each bookmarks as bm (bm.id)}
    <div class="rtc-bm-chip">
      <UiButton
        size="sm"
        variant={indexUrl.trim() === bm.url ? 'default' : 'ghost'}
        onclick={() => onSelectPreset(bm.url)}
      >
        {bm.name}
      </UiButton>
      {#if bm.publicKey}
        <span class="badge ok mono" title="TOFU-pinned Ed25519 key: {shortHash(bm.publicKey)}">TOFU</span>
        <UiButton
          size="sm"
          variant="icon"
          icon="refresh"
          ariaLabel="Reset TOFU pin for {bm.name}"
          onclick={() => onRequestResetPin(bm)}
        />
      {/if}
      <UiButton
        size="sm"
        variant="icon"
        icon="close"
        ariaLabel="Remove bookmark {bm.name}"
        onclick={() => onDeleteBookmark(bm.id)}
      />
    </div>
  {/each}
</div>

<div class="rtc-toolbar rtc-trust-row">
  <UiSelect
    items={verifyModeItems}
    value={verifyMode}
    compact={true}
    ariaLabel="Signature verification mode"
    onValueChange={(next) => (verifyMode = next as RegistrySignatureMode)}
  />
  {#if verifyMode !== 'cosign'}
    <input
      class="rtc-input mono"
      type="text"
      placeholder="Optional Ed25519 pinned public key (hex or base64)"
      aria-label="Pinned Ed25519 public key"
      bind:value={pinnedKey}
    />
  {/if}
  {#if verifyMode === 'any'}
    <UiButton size="sm" variant="ghost" onclick={() => (showCosignFields = !showCosignFields)}>
      {showCosignFields ? 'Hide Cosign' : 'Cosign…'}
    </UiButton>
  {/if}
</div>

{#if verifyMode === 'cosign' || (verifyMode === 'any' && showCosignFields)}
  <div class="rtc-cosign-grid">
    <input
      class="rtc-input mono"
      type="url"
      placeholder="Cosign bundle URL (optional if JSON pasted below)"
      aria-label="Cosign bundle URL"
      bind:value={cosignBundleUrl}
    />
    <textarea
      class="rtc-textarea mono"
      rows="2"
      placeholder="Cosign public key PEM (-----BEGIN PUBLIC KEY-----...)"
      aria-label="Cosign public key PEM"
      bind:value={cosignPem}></textarea>
    <textarea
      class="rtc-textarea mono"
      rows="2"
      placeholder="Optional inline Cosign bundle JSON"
      aria-label="Cosign bundle JSON"
      bind:value={cosignBundleJson}></textarea>
  </div>
{/if}

{#if trustSummary}
  <div class="rtc-trust-banner mono" role="status">
    <span class="badge ok">{trustSummary.mode}</span>
    {#if trustSummary.keyFingerprint}
      <span title={trustSummary.keyFingerprint}>{trustSummary.keyFingerprint}</span>
    {/if}
    {#if trustSummary.tofuFirstSeen}
      <span class="badge warn">TOFU first-seen</span>
    {/if}
    {#if trustSummary.cosignRekorIndex}
      <span class="badge off">Rekor #{trustSummary.cosignRekorIndex}</span>
    {/if}
    <span class="muted">{trustSummary.verifiedAt}</span>
  </div>
{/if}

<style>
  .rtc-toolbar,
  .rtc-bm-form {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .rtc-trust-row {
    flex-wrap: wrap;
  }
  .rtc-presets {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
  }
  .rtc-bm-chip {
    display: inline-flex;
    align-items: center;
    gap: 2px;
  }
  .rtc-input,
  .rtc-textarea {
    border-radius: var(--radius-sm);
    border: 1px solid var(--border-strong);
    background: var(--bg-deep);
    color: var(--text);
    font-size: 0.8571rem;
  }
  .rtc-input {
    flex: 1;
    min-width: 180px;
    height: var(--input-h-sm);
    padding: 0 9px;
  }
  .rtc-cosign-grid {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .rtc-textarea {
    padding: 6px 9px;
    resize: vertical;
    min-height: 44px;
    font-size: 0.7857rem;
  }
  .rtc-trust-banner {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px 10px;
    padding: 6px 10px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--teal);
    background: var(--teal-bg);
    font-size: 0.7857rem;
  }
</style>
