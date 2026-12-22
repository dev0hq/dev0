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

<section class="ws-doctor">
  <div class="ws-doctor-head">
    <UiStatusDot tone={doctor.ok ? 'ok' : 'warn'} />
    <strong class="ws-doctor-title">Doctor Report</strong>
    <span class={doctor.ok ? 'badge ok' : 'badge warn'}>{doctor.ok ? 'Healthy' : 'Attention'}</span>
    <span class="badge mono">
      {doctor.drift.inSync ? 'Lock in sync' : doctor.drift.lockExists ? 'Drift detected' : 'No lockfile'}
    </span>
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
    <div class="ws-drift-scroll">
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
        <span class="badge err mono">missing: {k}</span>
      {/each}
      {#each doctor.extraEnvKeys ?? [] as k (k)}
        <span class="badge warn mono">extra: {k}</span>
      {/each}
    </div>
  {/if}
</section>

<style>
  .ws-doctor {
    padding: 10px 14px;
    border-bottom: 1px solid var(--border);
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .ws-doctor-head {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px;
  }
  .ws-doctor-title {
    font-size: 0.8571rem;
    font-weight: 600;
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
    margin-top: 2px;
  }
  .ws-meta-row {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
  .ws-drift-scroll {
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
