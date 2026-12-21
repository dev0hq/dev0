<script lang="ts">
  import { UiButton, UiStatusDot } from '../../components/ui';
  import type { WorkspaceActionResult } from './api';

  interface Props {
    result: WorkspaceActionResult;
    onDismiss: () => void;
  }

  let { result, onDismiss }: Props = $props();

  const hasErrors = $derived((result.errors?.length ?? 0) > 0);
  const label = $derived(
    result.action === 'switch' ? 'Switched workspace' : result.action === 'down' ? 'Stopped workspace' : 'Workspace up',
  );
  const summary = $derived.by(() => {
    const parts: string[] = [];
    if (result.servicesStarted?.length) parts.push(`${result.servicesStarted.length} service(s) started`);
    if (result.watchersStarted?.length) parts.push(`${result.watchersStarted.length} watcher(s) started`);
    if (result.watchersStopped?.length) parts.push(`${result.watchersStopped.length} watcher(s) stopped`);
    if (result.hooksRun?.length) parts.push(`${result.hooksRun.length} hook(s) ran`);
    if (parts.length === 0 && !hasErrors) parts.push('No service or watcher changes needed');
    return parts.join(' · ');
  });
</script>

<section class="ws-action-card" class:err={hasErrors} role="status">
  <div class="ws-action-head">
    <div class="row-gap">
      <UiStatusDot tone={hasErrors ? 'warn' : 'ok'} />
      <strong>{label}</strong>
      <span class="muted">{summary}</span>
    </div>
    <UiButton variant="icon" size="sm" icon="close" ariaLabel="Dismiss action summary" onclick={onDismiss} />
  </div>
  {#if result.servicesStarted?.length || result.watchersStarted?.length || result.watchersStopped?.length || result.hooksRun?.length}
    <div class="ws-action-chips">
      {#each result.servicesStarted ?? [] as id (`s:${id}`)}
        <span class="ws-chip mono">svc +{id}</span>
      {/each}
      {#each result.watchersStarted ?? [] as id (`w+:${id}`)}
        <span class="ws-chip mono">watch +{id}</span>
      {/each}
      {#each result.watchersStopped ?? [] as id (`w-:${id}`)}
        <span class="ws-chip mono">watch -{id}</span>
      {/each}
      {#each result.hooksRun ?? [] as hk (`h:${hk}`)}
        <span class="ws-chip mono">hook {hk}</span>
      {/each}
    </div>
  {/if}
  {#if hasErrors}
    <ul class="ws-action-errs">
      {#each result.errors as item, i (`${i}:${item}`)}
        <li class="mono">{item}</li>
      {/each}
    </ul>
  {/if}
</section>

<style>
  .ws-action-card {
    border: 1px solid var(--border);
    border-radius: var(--radius-lg);
    background: var(--surface);
    padding: 8px 12px;
    display: flex;
    flex-direction: column;
    gap: 6px;
    font-size: 0.8571rem;
  }
  .ws-action-card.err {
    border-color: var(--accent-border);
  }
  .ws-action-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }
  .ws-action-chips {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
  .ws-chip {
    font-size: 0.7857rem;
    padding: 2px 7px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border);
    background: var(--surface-2);
    color: var(--text-2);
  }
  .ws-action-errs {
    margin: 0;
    padding-left: 18px;
    color: var(--red);
    font-size: 0.7857rem;
    display: flex;
    flex-direction: column;
    gap: 2px;
    overflow-wrap: anywhere;
  }
</style>
