<script lang="ts">
  import { UiButton, UiStatusDot } from '../../components/ui';
  import type { WorkspaceInspection } from './api';

  interface Props {
    inspection: WorkspaceInspection;
    isActive: boolean;
    busyAction: string;
    onLifecycle: (action: 'up' | 'down' | 'switch') => void;
    onConfirm: (action: 'trust' | 'revoke' | 'migrate') => void;
    onDoctor: () => void;
    onGenerateLock: () => void;
  }

  let { inspection, isActive, busyAction, onLifecycle, onConfirm, onDoctor, onGenerateLock }: Props = $props();

  const trustTone = $derived<'ok' | 'warn' | 'err' | 'off'>(
    !inspection.hasManifest
      ? 'off'
      : inspection.trust.trusted
        ? 'ok'
        : inspection.trust.approvedSha256
          ? 'err'
          : 'warn',
  );

  const trustLabel = $derived(
    !inspection.hasManifest
      ? 'No manifest'
      : inspection.trust.trusted
        ? 'Trusted'
        : inspection.trust.approvedSha256
          ? 'Digest changed'
          : 'Untrusted',
  );

  const runtimeEntries = $derived.by(() => {
    const rt = inspection.manifest?.runtimes;
    if (!rt) return [];
    return Object.entries(rt).filter(([, v]) => Boolean(v)) as [string, string][];
  });

  function shortHash(sha?: string): string {
    if (!sha) return '—';
    return sha.length > 16 ? `${sha.slice(0, 12)}…${sha.slice(-4)}` : sha;
  }
</script>

<section class="ws-card">
  <div class="ws-card-head">
    <div class="row-gap">
      <UiStatusDot tone={trustTone} />
      <strong class="ws-title">{inspection.manifest?.name || 'Workspace'}</strong>
      <span class="ws-badge">{trustLabel}</span>
      {#if isActive}
        <span class="ws-badge active">Active</span>
      {/if}
      {#if inspection.migratedFromV1}
        <span class="ws-badge warn">v1 manifest</span>
      {:else if inspection.manifest?.schemaVersion}
        <span class="ws-badge mono">v{inspection.manifest.schemaVersion}</span>
      {/if}
    </div>
    <div class="row-gap-sm">
      {#if inspection.hasManifest}
        <UiButton
          size="sm"
          variant="primary"
          icon="play"
          disabled={Boolean(busyAction) || !inspection.trust.trusted}
          loading={busyAction === 'up'}
          onclick={() => onLifecycle('up')}
        >
          Up
        </UiButton>
        <UiButton
          size="sm"
          icon="layers"
          disabled={Boolean(busyAction) || !inspection.trust.trusted || isActive}
          loading={busyAction === 'switch'}
          onclick={() => onLifecycle('switch')}
        >
          Switch
        </UiButton>
        <UiButton
          size="sm"
          icon="stop"
          disabled={Boolean(busyAction)}
          loading={busyAction === 'down'}
          onclick={() => onLifecycle('down')}
        >
          Down
        </UiButton>
        <UiButton
          size="sm"
          variant={inspection.trust.trusted ? 'default' : 'primary'}
          icon="shield"
          disabled={Boolean(busyAction) || inspection.trust.trusted}
          onclick={() => onConfirm('trust')}
        >
          {inspection.trust.trusted ? 'Trusted' : 'Approve trust'}
        </UiButton>
        {#if inspection.trust.approvedSha256 || inspection.trust.trusted}
          <UiButton size="sm" variant="danger" disabled={Boolean(busyAction)} onclick={() => onConfirm('revoke')}>
            Revoke
          </UiButton>
        {/if}
        <UiButton
          size="sm"
          icon="check-circle"
          disabled={Boolean(busyAction)}
          loading={busyAction === 'doctor'}
          onclick={onDoctor}
        >
          Doctor
        </UiButton>
        <UiButton
          size="sm"
          icon="lock"
          disabled={Boolean(busyAction)}
          loading={busyAction === 'lock'}
          onclick={onGenerateLock}
        >
          Generate .dev0.lock
        </UiButton>
        {#if inspection.migratedFromV1}
          <UiButton
            size="sm"
            disabled={Boolean(busyAction)}
            loading={busyAction === 'migrate'}
            onclick={() => onConfirm('migrate')}
          >
            Migrate v1 → v2
          </UiButton>
        {/if}
      {/if}
    </div>
  </div>

  <div class="ws-kv-grid">
    <div class="ws-kv">
      <span class="ws-k">Path</span>
      <span class="ws-v mono truncate" title={inspection.path}>{inspection.path}</span>
    </div>
    <div class="ws-kv">
      <span class="ws-k">Manifest SHA-256</span>
      <span class="ws-v mono" title={inspection.manifestSha256 || ''}>
        {shortHash(inspection.manifestSha256)}
      </span>
    </div>
    <div class="ws-kv">
      <span class="ws-k">Approved SHA-256</span>
      <span class="ws-v mono" title={inspection.trust.approvedSha256 || ''}>
        {shortHash(inspection.trust.approvedSha256)}
      </span>
    </div>
    <div class="ws-kv">
      <span class="ws-k">Lockfile</span>
      <span class="ws-v mono">
        {inspection.lockExists ? `.dev0.lock (${inspection.lock?.generatedAt ?? 'present'})` : 'Missing'}
      </span>
    </div>
  </div>

  {#if inspection.trust.reason}
    <div class="ws-note">{inspection.trust.reason}</div>
  {/if}

  {#if runtimeEntries.length > 0 || (inspection.manifest?.services?.length ?? 0) > 0 || (inspection.manifest?.tasks?.length ?? 0) > 0}
    <div class="ws-meta-row">
      {#each runtimeEntries as [name, ver] (name)}
        <span class="ws-badge mono">{name}: {ver}</span>
      {/each}
      {#each inspection.manifest?.services ?? [] as svc (svc)}
        <span class="ws-badge">svc: {svc}</span>
      {/each}
      {#if (inspection.manifest?.tasks?.length ?? 0) > 0}
        <span class="ws-badge">{inspection.manifest?.tasks?.length} tasks</span>
      {/if}
      {#if (inspection.manifest?.routes?.length ?? 0) > 0}
        <span class="ws-badge">{inspection.manifest?.routes?.length} routes</span>
      {/if}
    </div>
  {/if}
</section>

<style>
  .ws-meta-row {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
  .ws-card {
    border: 1px solid var(--border);
    border-radius: var(--radius-lg);
    background: var(--surface);
    padding: var(--panel-pad);
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .ws-card-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 8px;
  }
  .ws-title {
    font-size: 1rem;
    font-weight: 600;
  }
  .ws-badge {
    font-size: 0.7857rem;
    padding: 2px 7px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border);
    background: var(--surface-2);
    color: var(--text-2);
  }
  .ws-badge.warn {
    border-color: var(--accent-border);
    background: var(--accent-bg);
    color: var(--banner-warn-fg);
  }
  .ws-badge.active {
    border-color: var(--teal);
    color: var(--teal);
  }
  .ws-kv-grid {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(220px, 1fr));
    gap: 8px 14px;
  }
  .ws-kv {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  }
  .ws-k {
    font-size: 0.7857rem;
    color: var(--muted);
  }
  .ws-v {
    font-size: 0.8571rem;
    color: var(--text);
  }
  .ws-note {
    font-size: 0.8571rem;
    color: var(--text-2);
    padding: 6px 10px;
    border-radius: var(--radius-sm);
    background: var(--surface-2);
  }
</style>
