<script lang="ts">
  import { UiButton, UiDialog, UiEmptyState, UiStatusDot } from '../../components/ui';
  import { servicesApi } from '../../modules/services/api';
  import type { ScheduledJob, ScheduledJobRun } from '../../lib/types';

  interface Props {
    open: boolean;
    onClose: () => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { open, onClose, onLog }: Props = $props();

  let jobs = $state.raw<ScheduledJob[]>([]);
  let runs = $state.raw<ScheduledJobRun[]>([]);
  let name = $state('');
  let command = $state('');
  let workDir = $state('');
  let schedule = $state('@hourly');
  let busy = $state('');
  let errMsg = $state('');

  async function refresh() {
    errMsg = '';
    try {
      const [j, r] = await Promise.all([servicesApi.listScheduledJobs(), servicesApi.listScheduledJobRuns('', 15)]);
      jobs = j;
      runs = r;
    } catch (err) {
      errMsg = String(err);
    }
  }

  $effect(() => {
    if (open) void refresh();
  });

  async function addJob() {
    if (!name.trim() || !command.trim() || !schedule.trim()) return;
    busy = 'save';
    errMsg = '';
    try {
      await servicesApi.saveScheduledJob({
        id: '',
        name: name.trim(),
        command: command.trim(),
        workDir: workDir.trim(),
        schedule: schedule.trim(),
        timeoutSec: 120,
        enabled: true,
      });
      name = '';
      command = '';
      await refresh();
      onLog('scheduler', 'ok', 'Saved scheduled job');
    } catch (err) {
      errMsg = String(err);
    } finally {
      busy = '';
    }
  }

  async function runNow(id: string) {
    busy = `run-${id}`;
    errMsg = '';
    try {
      const r = await servicesApi.runScheduledJobNow(id);
      await refresh();
      onLog('scheduler', r.status === 'ok' ? 'ok' : 'warn', `Job finished (${r.status}, exit ${r.exitCode})`);
    } catch (err) {
      errMsg = String(err);
    } finally {
      busy = '';
    }
  }

  async function toggleEnabled(job: ScheduledJob) {
    busy = `toggle-${job.id}`;
    errMsg = '';
    try {
      await servicesApi.saveScheduledJob({ ...job, enabled: !job.enabled });
      await refresh();
    } catch (err) {
      errMsg = String(err);
    } finally {
      busy = '';
    }
  }

  async function removeJob(id: string) {
    busy = `delete-${id}`;
    errMsg = '';
    try {
      await servicesApi.deleteScheduledJob(id);
      await refresh();
    } catch (err) {
      errMsg = String(err);
    } finally {
      busy = '';
    }
  }
</script>

<UiDialog {open} {onClose} title="Scheduled Jobs" width="700px">
  <div class="sj-stack">
    <div class="sj-form">
      <input
        class="ui-input"
        type="text"
        aria-label="Job name"
        placeholder="Name (e.g. Cache warm)"
        bind:value={name}
      />
      <input
        class="ui-input mono"
        type="text"
        aria-label="Cron schedule"
        placeholder="@hourly or */15 * * * *"
        bind:value={schedule}
      />
      <input class="ui-input mono" type="text" aria-label="Command" placeholder="Command" bind:value={command} />
      <input
        class="ui-input mono"
        type="text"
        aria-label="Working directory (optional)"
        placeholder="Work dir (optional)"
        bind:value={workDir}
      />
      <UiButton variant="primary" size="sm" disabled={busy !== '' || !name.trim() || !command.trim()} onclick={addJob}>
        Add
      </UiButton>
    </div>
    {#if errMsg}
      <div class="field-error" role="alert">{errMsg}</div>
    {/if}
    {#if jobs.length === 0}
      {#if errMsg}
        <UiEmptyState
          icon="alert-circle"
          title="Could not load scheduled jobs"
          description="Check the error above and retry."
          centered
        >
          {#snippet action()}
            <UiButton size="sm" icon="refresh" onclick={() => void refresh()}>Retry</UiButton>
          {/snippet}
        </UiEmptyState>
      {:else}
        <UiEmptyState
          icon="clock"
          title="No scheduled jobs"
          description="Add a local cron command supervised inside a Job Object."
          centered
        />
      {/if}
    {:else}
      <div class="sj-list">
        {#each jobs as job (job.id)}
          <div class="sj-row">
            <UiStatusDot
              tone={!job.enabled ? 'off' : job.lastStatus === 'ok' ? 'ok' : job.lastStatus ? 'err' : 'idle'}
            />
            <div class="sj-meta">
              <strong>{job.name}</strong>
              <span class="mono muted">{job.schedule} · {job.command}</span>
            </div>
            <UiButton size="sm" variant="ghost" disabled={busy !== ''} onclick={() => void toggleEnabled(job)}>
              {job.enabled ? 'Disable' : 'Enable'}
            </UiButton>
            <UiButton size="sm" disabled={busy !== ''} onclick={() => void runNow(job.id)}>Run</UiButton>
            <UiButton size="sm" variant="ghost" disabled={busy !== ''} onclick={() => void removeJob(job.id)}>
              Delete
            </UiButton>
          </div>
        {/each}
      </div>
    {/if}
    {#if runs.length > 0}
      <div class="sj-runs">
        <div class="sj-cap mono muted">Recent runs</div>
        {#each runs.slice(0, 8) as r (r.id)}
          <div class="sj-run mono">
            <span class="badge {r.status === 'ok' ? 'ok' : 'red'}">{r.status}</span>
            <span class="muted">{r.finishedAt}</span>
            <span>exit {r.exitCode}</span>
          </div>
        {/each}
      </div>
    {/if}
  </div>
</UiDialog>

<style>
  .sj-stack {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .sj-form {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 8px;
  }
  .sj-list,
  .sj-runs {
    display: flex;
    flex-direction: column;
    gap: 4px;
    border-top: 1px solid var(--border);
    padding-top: 8px;
    max-height: 220px;
    overflow-y: auto;
  }
  .sj-row {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 4px 0;
    border-bottom: 1px solid var(--border);
  }
  .sj-meta {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    font-size: 0.7857rem;
  }
  .sj-cap {
    font-size: 0.7857rem;
  }
  .sj-run {
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: 0.7857rem;
  }
</style>
