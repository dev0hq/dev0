<script lang="ts">
  import { UiStatusDot } from '../../components/ui';
  import type { WorkspaceDoctorReport } from './api';

  interface Props {
    doctor: WorkspaceDoctorReport;
  }

  let { doctor }: Props = $props();

  function checkTone(status: string): 'ok' | 'warn' | 'err' | 'off' {
    if (status === 'ok') return 'ok';
    if (status === 'warn') return 'warn';
    if (status === 'error') return 'err';
    return 'off';
  }
</script>

<section class="ws-card">
  <div class="ws-card-head">
    <div class="row-gap">
      <UiStatusDot tone={doctor.ok ? 'ok' : 'warn'} />
      <strong class="ws-title">Doctor Report</strong>
      <span class="ws-badge">{doctor.ok ? 'Healthy' : 'Attention'}</span>
      <span class="ws-badge mono">
        {doctor.drift.inSync ? 'Lock in sync' : doctor.drift.lockExists ? 'Drift detected' : 'No lockfile'}
      </span>
    </div>
  </div>
  <div class="ws-checks">
    {#each doctor.checks as chk (chk.id)}
      <div class="ws-check-row">
        <UiStatusDot tone={checkTone(chk.status)} label={chk.status} />
        <span class="mono ws-check-id">{chk.id}</span>
        <span class="ws-check-msg">{chk.message}</span>
      </div>
    {/each}
  </div>
  {#if doctor.drift.items && doctor.drift.items.length > 0}
    <div class="ws-subhead">Lockfile Drift</div>
    <div class="ws-table-wrap">
      <table class="ws-table">
        <thead>
          <tr><th>Field</th><th>Expected</th><th>Actual</th><th>Reason</th></tr>
        </thead>
        <tbody>
          {#each doctor.drift.items as item (`${item.field}-${item.reason}`)}
            <tr>
              <td class="mono">{item.field}</td>
              <td class="mono">{item.expected || '—'}</td>
              <td class="mono">{item.actual || '—'}</td>
              <td>{item.reason}</td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}
  {#if (doctor.missingEnvKeys?.length ?? 0) > 0 || (doctor.extraEnvKeys?.length ?? 0) > 0}
    <div class="ws-subhead">.env vs .env.example</div>
    <div class="ws-meta-row">
      {#each doctor.missingEnvKeys ?? [] as k (k)}
        <span class="ws-badge err mono">missing: {k}</span>
      {/each}
      {#each doctor.extraEnvKeys ?? [] as k (k)}
        <span class="ws-badge warn mono">extra: {k}</span>
      {/each}
    </div>
  {/if}
</section>

<style>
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
  .ws-badge.err {
    border-color: var(--red-border);
    background: var(--red-bg);
    color: var(--red);
  }
  .ws-checks {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .ws-check-row {
    display: flex;
    align-items: flex-start;
    flex-wrap: wrap;
    gap: 6px 8px;
    font-size: 0.8571rem;
  }
  .ws-check-id {
    color: var(--text-2);
    min-width: 120px;
  }
  .ws-check-msg {
    color: var(--text);
    min-width: 0;
    overflow-wrap: anywhere;
    flex: 1 1 200px;
  }
  .ws-subhead {
    font-size: 0.7857rem;
    font-weight: 600;
    color: var(--muted);
    margin-top: 4px;
  }
  .ws-meta-row {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
  .ws-table-wrap {
    overflow-x: auto;
  }
  .ws-table {
    width: 100%;
    border-collapse: collapse;
    font-size: 0.8571rem;
  }
  .ws-table th,
  .ws-table td {
    text-align: left;
    padding: 6px 8px;
    border-bottom: 1px solid var(--border);
  }
  .ws-table th {
    color: var(--muted);
    font-weight: 600;
  }
</style>
