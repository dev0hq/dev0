<script lang="ts">
  import { UiButton } from '../../components/ui';
  import { coreApi } from '../../lib/coreApi';
  import type { UpdateStatus } from '../../lib/types';

  interface UpdateProgressPayload {
    written: number;
    total: number;
    rate: number;
    percent: number;
  }

  interface Props {
    downloadProgress: UpdateProgressPayload | null;
    progressPct: number;
    updateStatus: UpdateStatus | null;
    releasesUrl: string;
  }

  let { downloadProgress, progressPct, updateStatus, releasesUrl }: Props = $props();

  function formatBytesMB(bytes: number): string {
    return `${(Math.max(0, bytes) / (1024 * 1024)).toFixed(1)} MB`;
  }
</script>

{#if downloadProgress}
  <div class="update-progress" role="progressbar" aria-valuenow={progressPct} aria-valuemin={0} aria-valuemax={100}>
    <div class="update-progress-track">
      <div class="update-progress-fill" style={`width:${progressPct}%`}></div>
    </div>
    <div class="update-progress-meta mono muted">
      <span>{progressPct}%</span>
      {#if downloadProgress.total > 0}
        <span>{formatBytesMB(downloadProgress.written)} / {formatBytesMB(downloadProgress.total)}</span>
      {:else}
        <span>{formatBytesMB(downloadProgress.written)}</span>
      {/if}
      {#if downloadProgress.rate > 0}
        <span>{formatBytesMB(downloadProgress.rate)}/s</span>
      {/if}
    </div>
  </div>
{/if}
{#if updateStatus}
  <div class="update-trust-row">
    {#if updateStatus.signed}
      <span class="badge ok">Signed (Ed25519)</span>
      <span class="form-hint">Updates require a valid Ed25519 signature and SHA-512 digest.</span>
    {:else}
      <span class="badge warn">Unsigned (checksum only)</span>
      <span class="form-hint">Updates are verified by SHA-256 checksum only.</span>
    {/if}
  </div>
  {#if updateStatus.signatureFailed}
    <div class="inline-banner err section-note" role="alert">
      <div>
        <strong>Verification failed — do not install this unverified build.</strong>
        <p class="update-recovery-copy">
          {updateStatus.recoveryHint ||
            'Verify the SHA-256/SHA-512 checksum against the official release page or download manually.'}
        </p>
        <UiButton size="sm" variant="ghost" onclick={() => void coreApi.openURL(releasesUrl)}>
          Open official releases
        </UiButton>
      </div>
    </div>
  {:else if updateStatus.error}
    <p class="form-hint section-note update-err">{updateStatus.error}</p>
  {/if}
{/if}

<style>
  .section-note {
    margin: 8px 0 0;
  }
  .update-progress {
    display: flex;
    flex-direction: column;
    gap: 6px;
    margin-top: 10px;
  }
  .update-progress-track {
    width: 100%;
    height: 6px;
    border-radius: var(--radius-sm);
    background: var(--bg-deep);
    border: 1px solid var(--border);
    overflow: hidden;
  }
  .update-progress-fill {
    height: 100%;
    background: var(--accent);
    transition: width 120ms linear;
  }
  .update-progress-meta {
    display: flex;
    gap: 12px;
    font-size: 0.7857rem;
  }
  .update-trust-row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    margin-top: 10px;
  }
  .update-recovery-copy {
    margin: 4px 0 6px;
    font-size: 0.8571rem;
  }
  .update-err {
    color: var(--red);
  }
</style>
